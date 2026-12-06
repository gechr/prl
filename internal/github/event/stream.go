package event

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/cli/cli/v2/pkg/cmd/event/client"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
)

// Each listener holds one open HTTP connection.
const (
	MaxStreams  = 8
	BatchDelay  = 250 * time.Millisecond
	AttachDelay = time.Second
)

const (
	eventReview     = "com.github.pull_request.review.submitted.v1"
	eventState      = "com.github.pull_request.state.changed.v1"
	EventCheckSuite = "com.github.pull_request.check_suite.status.changed.v1"
	eventConflict   = "com.github.pull_request.merge_conflict.v1"
	eventHead       = "com.github.pull_request.head.changed.v1"
)

const (
	ScopeStatus Scope = 1 << iota
	ScopeReviews
	ScopeNewHead
	ScopeFirstHeadProbe

	ScopeStatusAndReviews = ScopeStatus | ScopeReviews
)

var (
	prStatusEvents    = []string{EventCheckSuite, eventHead, eventConflict, eventState}
	PullRequestEvents = slices.Concat(prStatusEvents, []string{eventReview})
)

type Scope uint8

type Changes map[github.PRKey]Scope

type Targets map[github.PRKey]string

func (targets Targets) Add(pr github.PullRequest) {
	if strings.HasPrefix(pr.URL, "https://github.com/") {
		targets[github.MakePRKey(pr)] = pr.URL
	}
}

type Streams struct {
	eventTypes []string
	client     func() (client.EventClient, error)
	Listeners  map[github.PRKey]context.CancelFunc `json:"-"` // owned by the watch or TUI loop
	lastWorker map[github.PRKey]chan struct{}
	Workers    sync.WaitGroup `json:"-"`
	stopped    chan struct{}
	Wake       chan struct{} `json:"-"`
	Failed     chan struct{} `json:"-"`
	warnOnce   sync.Once
	mu         sync.Mutex
	Pending    Changes `json:"-"`
	timer      *time.Timer
	nextRead   time.Time
}

func NewStreams(
	enabled bool,
	eventTypes []string,
	getClient func() (client.EventClient, error),
) *Streams {
	if !enabled {
		return nil
	}
	return &Streams{
		eventTypes: eventTypes,
		client:     getClient,
		Listeners:  make(map[github.PRKey]context.CancelFunc),
		lastWorker: make(map[github.PRKey]chan struct{}),
		stopped:    make(chan struct{}),
		Wake:       make(chan struct{}, 1),
		Failed:     make(chan struct{}, 1),
		Pending:    make(Changes),
	}
}

func (s *Streams) Close() {
	if s == nil {
		return
	}
	close(s.stopped)
	s.Sync(nil)
	s.Workers.Wait()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil {
		s.timer.Stop()
	}
}

func (s *Streams) Sync(prs []github.PullRequest) {
	if s == nil {
		return
	}
	wanted := make(Targets)
	for _, pr := range prs {
		wanted.Add(pr)
		if len(wanted) == MaxStreams {
			break
		}
	}
	s.DetachHidden(wanted)
	s.Attach(wanted)
}

func (s *Streams) DetachHidden(wanted Targets) {
	for key, cancel := range s.Listeners {
		if _, keep := wanted[key]; !keep {
			cancel()
			delete(s.Listeners, key)
			s.mu.Lock()
			delete(s.Pending, key)
			s.mu.Unlock()
		}
	}
}

func (s *Streams) Attach(wanted Targets) {
	for key, done := range s.lastWorker {
		select {
		case <-done:
			delete(s.lastWorker, key)
		default:
		}
	}
	for key, url := range wanted {
		if _, listening := s.Listeners[key]; listening {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		s.Listeners[key] = cancel
		previous := s.lastWorker[key]
		done := make(chan struct{})
		s.lastWorker[key] = done
		s.Workers.Go(func() {
			defer close(done)
			// Reusing a subscription while its previous worker is deleting it
			// would leave the new stream attached to a retired ID.
			if previous != nil {
				<-previous
			}
			if ctx.Err() != nil {
				return
			}
			err := s.listenPREvents(ctx, url, func(scope Scope) {
				s.Queue(ctx, key, scope)
			})
			if ctx.Err() == nil {
				s.warnOnce.Do(func() {
					clog.Warn().Err(err).Msg("GitHub Event Stream unavailable")
					s.Failed <- struct{}{}
				})
			}
		})
	}
}

// Queue records a change for key. It delays the first notification briefly to
// batch simultaneous attachments, and after a read it accumulates new events
// until the normal minimum refresh interval.
func (s *Streams) Queue(ctx context.Context, key github.PRKey, scope Scope) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	s.enqueue(key, scope)
}

// FollowUpHead schedules extra reads after a push, when GitHub may still report
// a conflict or have no checks yet. It uses the batch timer for at most two more
// reads while either condition holds.
func (s *Streams) FollowUpHead(pr github.PullRequest, scope Scope) {
	if pr.State != constant.ValueOpen ||
		(!pr.AwaitingChecks && pr.MergeStatus != github.MergeStatusConflict) {
		return
	}
	key := github.MakePRKey(pr)
	if _, active := s.Listeners[key]; !active {
		return
	}
	next := ScopeStatus
	switch {
	case scope&ScopeNewHead != 0:
		next |= ScopeFirstHeadProbe
	case scope&ScopeFirstHeadProbe == 0:
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.enqueue(key, next)
}

// RetryRead retries a failed watch read alongside any events received while it
// was in flight.
func (s *Streams) RetryRead(changed Changes, err error) time.Time {
	delay := ReadRetryDelay(err)
	if len(changed) == 0 || delay == 0 {
		return time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, scope := range changed {
		if _, active := s.Listeners[key]; active {
			s.enqueue(key, scope)
		}
	}
	return time.Now().Add(delay)
}

func (s *Streams) HasPending(key github.PRKey) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Pending[key] != 0
}

// TakeChanges coalesces bursts and ignores events from PRs that left the list.
func (s *Streams) TakeChanges() Changes {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.timer != nil || len(s.Pending) == 0 {
		return nil
	}
	changed := s.Pending
	s.Pending = make(Changes)
	for key := range changed {
		if _, active := s.Listeners[key]; !active {
			delete(changed, key)
		}
	}
	if len(changed) > 0 {
		s.nextRead = time.Now().Add(constant.WatchMinInterval)
	}
	return changed
}

func (s *Streams) Wait() tea.Msg {
	select {
	case <-s.stopped:
		return nil
	case <-s.Wake:
		return ChangesMsg{}
	case <-s.Failed:
		return FailureMsg{}
	}
}

// Caller holds mu. Combine scopes so pushes and follow-up probes share a single read.
func (s *Streams) enqueue(key github.PRKey, scope Scope) {
	if len(s.Pending) == 0 && s.timer == nil {
		s.timer = time.AfterFunc(max(BatchDelay, time.Until(s.nextRead)), func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.timer = nil
			select {
			case s.Wake <- struct{}{}:
			default:
			}
		})
	}
	s.Pending[key] |= scope
}

type (
	ChangesMsg struct{}
	FailureMsg struct{}
)

func DiffTypes(c config.TUIDiffConfig) []string {
	if c.ReviewCommentsEnabled() {
		return PullRequestEvents
	}
	return prStatusEvents
}

// ReadRetryDelay returns how long to wait before retrying a failed read. Event
// notifications have no replay, so transiently failed reads are retained until
// the API can reconcile them, respecting both the read interval and server
// cooldown.
func ReadRetryDelay(err error) time.Duration {
	if err == nil || errors.Is(err, context.Canceled) {
		return 0
	}
	if e, ok := errors.AsType[*api.HTTPError](err); ok {
		retryAfter, _ := github.ParseRetryAfter(e.Headers.Get(constant.HeaderRetryAfter))
		reset, _ := github.ParseRateLimitReset(e.Headers)
		switch {
		case e.StatusCode >= http.StatusInternalServerError,
			e.StatusCode == http.StatusRequestTimeout, e.StatusCode == http.StatusTooManyRequests,
			e.StatusCode == http.StatusForbidden && (retryAfter > 0 || reset > 0 || strings.Contains(strings.ToLower(e.Message), "rate limit")):
			return max(constant.WatchMinInterval, retryAfter, reset)
		}
		return 0
	}
	if e, ok := errors.AsType[*api.GraphQLError](err); ok {
		for _, item := range e.Errors {
			switch item.Type {
			case "INTERNAL", "RATE_LIMITED", "SERVICE_UNAVAILABLE":
				return github.RefreshCooldownDelay(constant.WatchMinInterval)
			}
		}
	}
	if _, ok := errors.AsType[net.Error](
		err,
	); ok || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.EOF) {
		return constant.WatchMinInterval
	}
	return 0
}
