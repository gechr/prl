package main

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/cli/cli/v2/pkg/cmd/event/client"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/cli/go-gh/v2/pkg/auth"
	ghconfig "github.com/cli/go-gh/v2/pkg/config"
	xslices "github.com/gechr/x/slices"
)

const githubHost = "github.com"

const envKeyGitHubToken = "PRL_GITHUB_TOKEN" //nolint:gosec // env var name, not a credential

var tokenEnvKeys = []string{envKeyGitHubToken, "GITHUB_TOKEN", "GH_TOKEN"}

func githubEnvToken() string {
	for _, key := range tokenEnvKeys {
		if token := os.Getenv(key); token != "" {
			return token
		}
	}
	return ""
}

type githubCredentialStore struct {
	mu    sync.Mutex
	value string
}

var storedGitHubCredential = new(githubCredentialStore)

// Looking up a keyring credential may run gh. Reuse a successful lookup for
// API clients and cache identities until GitHub rejects it.
func (s *githubCredentialStore) resolve(refresh bool) string {
	if value := githubEnvToken(); value != "" {
		return value
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.value == "" || refresh {
		value, _ := auth.TokenForHost(githubHost)
		if value == "" {
			return "" // retain the last known identity if the lookup failed
		}
		s.value = value
	}
	return s.value
}

func githubToken() string {
	return storedGitHubCredential.resolve(false)
}

func ensureGHAuth() error {
	if value := githubEnvToken(); value != "" {
		return os.Setenv("GH_TOKEN", value)
	}
	if githubToken() == "" {
		return fmt.Errorf(
			"not authenticated with GitHub (set %s or run 'gh auth login')",
			tokenEnvKeys[0],
		)
	}
	return nil
}

// githubErrorDetail returns the error messages GitHub sent that go-gh dropped
// from err. api.HandleHTTPError swaps an item's own message for a generic
// "<resource>.<field> is invalid" summary whenever the item carries a code
// other than "custom", so a search refused because the token may not reach
// `user:<org>` reports only "Search.q is invalid" and loses GitHub's reason.
// The originals survive on HTTPError.Errors.
func githubErrorDetail(err error) []string {
	httpErr, ok := errors.AsType[*api.HTTPError](err)
	if !ok {
		return nil
	}
	detail := make([]string, 0, len(httpErr.Errors))
	for _, item := range httpErr.Errors {
		msg := strings.TrimSpace(item.Message)
		if msg == "" || strings.Contains(httpErr.Message, msg) {
			continue
		}
		detail = append(detail, msg)
	}
	return xslices.Unique(detail)
}

// githubDetailError appends GitHub's dropped messages to the error it wraps.
// Wrapping happens where errors are displayed, leaving the wrapped error itself
// intact so errors.Is and errors.As keep matching what the caller returned.
type githubDetailError struct {
	err    error
	detail []string
}

func (e *githubDetailError) Error() string {
	return strings.Join(append([]string{e.err.Error()}, e.detail...), "\n")
}

func (e *githubDetailError) Unwrap() error { return e.err }

// withGitHubErrorDetail returns err with GitHub's own messages appended when
// go-gh replaced them with its generic summary, and err untouched otherwise.
func withGitHubErrorDetail(err error) error {
	detail := githubErrorDetail(err)
	if len(detail) == 0 {
		return err
	}
	return &githubDetailError{err: err, detail: detail}
}

// getCurrentLogin returns the login of the authenticated GitHub user.
func getCurrentLogin(rest *api.RESTClient) (string, error) {
	var u struct {
		Login string `json:"login"`
	}
	if err := rest.Get("user", &u); err != nil {
		return "", err
	}
	return u.Login, nil
}

// actionRunner creates an ActionRunner, initializing a GraphQL client
// only when the CLI flags require one.
func (clients *githubClients) actionRunner(cli *CLI) (*ActionRunner, error) {
	var gql *api.GraphQLClient
	if cli.Approve || cli.DeleteBranch || cli.ForceMerge || cli.MarkDraft || cli.MarkReady ||
		cli.Merge != nil || cli.Unsubscribe {
		var err error
		gql, err = clients.graphQL()
		if err != nil {
			return nil, err
		}
	}
	return NewActionRunner(clients.rest, gql), nil
}

type githubClients struct {
	rest    *api.RESTClient
	graphQL func() (*api.GraphQLClient, error)
	events  func() (client.EventClient, error)
}

// go-gh resolves authentication when it builds an HTTP client. Keep a client
// per credential generation so concurrent streams can rotate without closing
// healthy connections, and let go-gh enforce its host restrictions on each try.
type githubAuthTransport struct {
	mu      sync.Mutex
	current *http.Client
	options api.ClientOptions
}

func (t *githubAuthTransport) newClient(refresh bool) (*http.Client, error) {
	opts := t.options
	if strings.EqualFold(opts.Host, githubHost) {
		opts.AuthToken = storedGitHubCredential.resolve(refresh)
		if opts.AuthToken == "" {
			return nil, errors.New("GitHub authentication unavailable")
		}
	}
	return api.NewHTTPClient(opts)
}

func newGitHubHTTPClient(opts api.ClientOptions) (*http.Client, error) {
	t := &githubAuthTransport{options: opts}
	initial, err := t.newClient(false)
	if err != nil {
		return nil, err
	}
	t.current = initial
	return &http.Client{Transport: t}, nil
}

func (t *githubAuthTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	t.mu.Lock()
	current := t.current
	t.mu.Unlock()

	// go-gh adds headers to its input. Keep the original untouched for a replay.
	first := req.Clone(req.Context())
	resp, err := current.Transport.RoundTrip(first)
	if err != nil || resp.StatusCode != http.StatusUnauthorized || req.Context().Err() != nil ||
		first.Header.Get("Authorization") == "" || req.Header.Get("Authorization") != "" ||
		req.Body != nil && req.Body != http.NoBody && req.GetBody == nil {
		return resp, err
	}
	next, err := t.renew(current)
	if err != nil {
		return resp, nil //nolint:nilerr // Preserve the 401 response when authentication cannot be renewed.
	}
	retry := req.Clone(req.Context())
	if req.GetBody != nil {
		retry.Body, err = req.GetBody()
		if err != nil {
			return resp, nil //nolint:nilerr // The original request received a valid 401 response.
		}
	}
	resp.Body.Close()
	return next.Transport.RoundTrip(retry)
}

func (t *githubAuthTransport) renew(previous *http.Client) (*http.Client, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.current == previous {
		if err := ghconfig.Reload(nil); err != nil {
			return nil, err
		}
		next, err := t.newClient(true)
		if err != nil {
			return nil, err
		}
		t.current = next
	}
	return t.current, nil
}

// REST and GraphQL delegate authentication and default headers to the same
// renewing transport. Diff downloads construct one with an unbuffered base.
func githubAPIOptions(opts api.ClientOptions) (api.ClientOptions, error) {
	opts.Host, _ = auth.DefaultHost()
	httpClient, err := newGitHubHTTPClient(opts)
	if err != nil {
		return api.ClientOptions{}, err
	}
	if strings.EqualFold(opts.Host, githubHost) {
		opts.AuthToken = githubToken() // prevent a second keyring lookup by the outer client
	}
	return api.ClientOptions{
		Host:               opts.Host,
		AuthToken:          opts.AuthToken,
		Transport:          httpClient.Transport,
		LogIgnoreEnv:       true,
		Headers:            map[string]string{"Authorization": ""},
		SkipDefaultHeaders: true,
	}, nil
}

func newGitHubClients(debug bool) (*githubClients, error) {
	opts := api.ClientOptions{Transport: sharedGitHubRateLimiter.wrap(nil)}
	if debug {
		opts.Log = os.Stderr
	}
	opts, err := githubAPIOptions(opts)
	if err != nil {
		return nil, fmt.Errorf("creating GitHub client: %w", err)
	}
	rest, err := api.NewRESTClient(opts)
	if err != nil {
		return nil, fmt.Errorf("creating REST client: %w", err)
	}
	getGraphQL := sync.OnceValues(func() (*api.GraphQLClient, error) {
		gql, err := api.NewGraphQLClient(opts)
		if err != nil {
			return nil, fmt.Errorf("creating GraphQL client: %w", err)
		}
		return gql, nil
	})
	return &githubClients{
		rest:    rest,
		graphQL: getGraphQL,
		events:  sync.OnceValues(newEventClient),
	}, nil
}
