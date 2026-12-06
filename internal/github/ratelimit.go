package github

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gechr/prl/internal/constant"
	xstrings "github.com/gechr/x/strings"
)

// SharedRateLimiter paces every GitHub request prl makes. Reintroduce
// mutating-request spacing here if GitHub secondary rate limiting becomes an
// issue.
var SharedRateLimiter = NewRateLimiter()

type RateLimiter struct {
	mu          sync.Mutex
	retryUntil  time.Time
	Conditional map[string]ConditionalResponse `json:"-"`
}

type ConditionalResponse struct {
	body         []byte
	header       http.Header
	etag         string
	lastModified string
}

type githubRateLimitTransport struct {
	base    http.RoundTripper
	limiter *RateLimiter
}

func NewRateLimiter() *RateLimiter {
	return &RateLimiter{
		Conditional: map[string]ConditionalResponse{},
	}
}

func (l *RateLimiter) wrap(base http.RoundTripper) http.RoundTripper {
	if base == nil {
		base = http.DefaultTransport
	}
	return githubRateLimitTransport{base: base, limiter: l}
}

func (l *RateLimiter) wait(ctx context.Context, _ *http.Request) error {
	for {
		l.mu.Lock()
		now := time.Now()
		next := l.retryUntil
		if !next.After(now) {
			l.mu.Unlock()
			return nil
		}
		wait := next.Sub(now)
		l.mu.Unlock()

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func (l *RateLimiter) NoteRetryAfter(wait time.Duration) {
	if wait <= 0 {
		return
	}
	until := time.Now().Add(wait)
	l.mu.Lock()
	if until.After(l.retryUntil) {
		l.retryUntil = until
	}
	l.mu.Unlock()
}

func (l *RateLimiter) NoteSuccess(req *http.Request) {
	if !isMutatingMethod(req.Method) || readOnlyGraphQL(req) {
		return
	}
	l.mu.Lock()
	clear(l.Conditional)
	l.mu.Unlock()
}

func (l *RateLimiter) cooldownRemaining() time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.retryUntil.After(time.Now()) {
		return 0
	}
	return time.Until(l.retryUntil)
}

func (l *RateLimiter) cachedConditional(req *http.Request) (ConditionalResponse, bool) {
	if req.Method != http.MethodGet {
		return ConditionalResponse{}, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	cached, ok := l.Conditional[conditionalCacheKey(req.URL)]
	return cached, ok
}

func (l *RateLimiter) storeConditional(req *http.Request, resp *http.Response) {
	if req.Method != http.MethodGet || resp == nil || resp.StatusCode != http.StatusOK {
		return
	}

	body, err := readAndReplaceBody(resp)
	if err != nil {
		return
	}
	etag := resp.Header.Get("ETag")
	lastModified := resp.Header.Get("Last-Modified")
	if etag == "" && lastModified == "" {
		return
	}

	l.mu.Lock()
	l.Conditional[conditionalCacheKey(req.URL)] = ConditionalResponse{
		body:         bytes.Clone(body),
		header:       resp.Header.Clone(),
		etag:         etag,
		lastModified: lastModified,
	}
	l.mu.Unlock()
}

func (l *RateLimiter) synthesizeCachedResponse(
	req *http.Request,
	resp *http.Response,
	cached ConditionalResponse,
) *http.Response {
	headers := cached.header.Clone()
	for k, vals := range resp.Header {
		headers[k] = append([]string(nil), vals...)
	}
	return &http.Response{
		Status:        "200 OK",
		StatusCode:    http.StatusOK,
		Header:        headers,
		Body:          io.NopCloser(bytes.NewReader(cached.body)),
		ContentLength: int64(len(cached.body)),
		Request:       req,
	}
}

func (t githubRateLimitTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := t.limiter.wait(req.Context(), req); err != nil {
		return nil, err
	}

	cached, ok := t.limiter.cachedConditional(req)
	if ok {
		if cached.etag != "" {
			req.Header.Set("If-None-Match", cached.etag)
		}
		if cached.etag == "" && cached.lastModified != "" {
			req.Header.Set("If-Modified-Since", cached.lastModified)
		}
	}

	resp, err := t.base.RoundTrip(req)
	if err != nil || resp == nil {
		return resp, err
	}

	if resp.StatusCode == http.StatusNotModified && ok {
		t.limiter.NoteSuccess(req)
		return t.limiter.synthesizeCachedResponse(req, resp, cached), nil
	}

	if wait, ok := secondaryRateLimitRetry(resp); ok {
		t.limiter.NoteRetryAfter(wait)
		return resp, nil
	}

	t.limiter.NoteSuccess(req)
	t.limiter.storeConditional(req, resp)
	return resp, nil
}

func secondaryRateLimitRetry(resp *http.Response) (time.Duration, bool) {
	if resp == nil {
		return 0, false
	}
	if resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
		return 0, false
	}

	body, err := readAndReplaceBody(resp)
	if err != nil {
		return 0, false
	}

	if !isSecondaryRateLimit(resp.StatusCode, resp.Header, body) {
		return 0, false
	}
	if wait, ok := ParseRetryAfter(resp.Header.Get(constant.HeaderRetryAfter)); ok {
		return wait, true
	}
	if wait, ok := ParseRateLimitReset(resp.Header); ok {
		return wait, true
	}
	return githubSecondaryRetryFallback, true
}

func readAndReplaceBody(resp *http.Response) ([]byte, error) {
	if resp.Body == nil {
		return nil, nil
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if closeErr := resp.Body.Close(); closeErr != nil {
		return nil, closeErr
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return body, nil
}

func isSecondaryRateLimit(status int, headers http.Header, body []byte) bool {
	if status == http.StatusTooManyRequests {
		return true
	}
	if headers.Get(constant.HeaderRetryAfter) != "" {
		return true
	}
	if strings.TrimSpace(headers.Get(headerRateLimitRemaining)) == "0" {
		return true
	}

	var payload struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return false
	}
	msg := strings.ToLower(payload.Message)
	return xstrings.ContainsAny(msg, "rate limit", "abuse detection")
}

func ParseRetryAfter(value string) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	if seconds, err := strconv.Atoi(value); err == nil {
		return time.Duration(seconds) * time.Second, true
	}
	if ts, err := http.ParseTime(value); err == nil {
		if wait := time.Until(ts); wait > 0 {
			return wait, true
		}
		return 0, true
	}
	return 0, false
}

func ParseRateLimitReset(headers http.Header) (time.Duration, bool) {
	if strings.TrimSpace(headers.Get(headerRateLimitRemaining)) != "0" {
		return 0, false
	}
	reset := strings.TrimSpace(headers.Get(headerRateLimitReset))
	if reset == "" {
		return 0, false
	}
	epoch, err := strconv.ParseInt(reset, 10, 64)
	if err != nil {
		return 0, false
	}
	wait := time.Until(time.Unix(epoch, 0).Add(githubRateLimitResetSkew))
	if wait < 0 {
		return 0, true
	}
	return wait, true
}

func conditionalCacheKey(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.String()
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func githubAPICooldown() time.Duration {
	return SharedRateLimiter.cooldownRemaining()
}

func RefreshCooldownDelay(base time.Duration) time.Duration {
	return max(base, githubAPICooldown())
}
