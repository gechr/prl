package event //nolint:testpackage // exercises unexported internals

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"testing/synctest"
	"time"

	cliapi "github.com/cli/cli/v2/api"
	"github.com/cli/cli/v2/pkg/cmd/event/client"
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestEventStreamsConfig(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	cfg, err := config.Load()
	require.NoError(t, err)
	require.False(t, cfg.Features.EventStreams)
	require.Contains(t, DiffTypes(cfg.TUI.Diff), eventReview)
	require.Nil(t, NewStreams(cfg.Features.EventStreams, PullRequestEvents, nil))

	path, err := config.Path()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("features:\n  event_streams: true\n"), 0o600))
	cfg, err = config.Load()
	require.NoError(t, err)
	require.True(t, cfg.Features.EventStreams)
}

func TestEventStreamsListenAndReconcile(t *testing.T) {
	streams := testEventStreams(http.StatusCreated)
	t.Cleanup(streams.Close)

	var prs []github.PullRequest
	for i := 1; i <= MaxStreams+1; i++ {
		pr := prtest.PR(i)
		pr.URL = "https://github.com/owner/repo/pull/" + strconv.Itoa(i)
		prs = append(prs, pr)
	}
	streams.Sync(prs)
	require.Len(t, streams.Listeners, MaxStreams)
	require.NotContains(t, streams.Listeners, github.MakePRKey(prs[MaxStreams]))
	seen := make(github.PRKeys)
	require.Eventually(t, func() bool {
		for key := range streams.TakeChanges() {
			seen[key] = true
		}
		return len(seen) == MaxStreams
	}, 2*constant.WatchMinInterval, 10*time.Millisecond)
	streams.Sync(prs[1:])
	require.NotContains(t, streams.Listeners, github.MakePRKey(prs[0]))
	require.Contains(t, streams.Listeners, github.MakePRKey(prs[MaxStreams]))
	streams.Sync(nil)
	require.Empty(t, streams.TakeChanges())
}

func TestWatchRetriesOnlySubscribedPRs(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStreams(true, PullRequestEvents, nil)
		defer s.Close()
		const key github.PRKey = "active"
		s.Listeners[key] = func() {}
		s.Queue(t.Context(), key, ScopeReviews)
		s.Wait()
		before := time.Now()
		s.Pending[key] |= ScopeStatus
		changed := s.TakeChanges()
		require.Equal(t, Changes{key: ScopeStatusAndReviews}, changed)
		changed["detached"] = ScopeStatus
		retry := s.RetryRead(changed, &api.HTTPError{StatusCode: http.StatusBadGateway})
		require.Equal(t, before.Add(constant.WatchMinInterval), retry)
		require.Empty(t, s.TakeChanges())
		s.Wait()
		require.Equal(t, Changes{key: ScopeStatusAndReviews}, s.TakeChanges())
		require.Zero(t, s.RetryRead(changed, &api.HTTPError{StatusCode: http.StatusForbidden}))
		require.Empty(t, s.Pending)
	})
}

func TestEventStreamsBatchBursts(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStreams(true, PullRequestEvents, nil)
		defer s.Close()
		first, second := github.PRKey("one"), github.PRKey("two")
		s.Listeners[first], s.Listeners[second] = func() {}, func() {}
		s.Queue(t.Context(), first, ScopeStatus)
		s.Queue(t.Context(), first, ScopeStatus)
		s.Queue(t.Context(), second, ScopeStatusAndReviews)
		s.Queue(t.Context(), second, ScopeStatus)
		require.Empty(t, s.TakeChanges())
		require.IsType(t, ChangesMsg{}, s.Wait())
		require.Equal(
			t,
			Changes{first: ScopeStatus, second: ScopeStatusAndReviews},
			s.TakeChanges(),
		)

		s.Queue(t.Context(), first, ScopeStatus)
		time.Sleep(constant.WatchMinInterval - time.Millisecond)
		require.Empty(t, s.TakeChanges())
		require.IsType(t, ChangesMsg{}, s.Wait())
		require.Equal(t, Changes{first: ScopeStatus}, s.TakeChanges())
	})
}

func TestHeadEventCIProbes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStreams(true, PullRequestEvents, nil)
		defer s.Close()
		pr := prtest.PR(1)
		pr.AwaitingChecks = true
		key := github.MakePRKey(pr)
		s.Listeners[key] = func() {}
		head := ScopeStatusAndReviews | ScopeNewHead
		s.Queue(t.Context(), key, head)
		s.Wait()
		s.FollowUpHead(pr, s.TakeChanges()[key])

		start := time.Now()
		for range 6 {
			time.Sleep(time.Second)
			s.Queue(t.Context(), key, head)
			require.Empty(t, s.TakeChanges())
		}
		s.Wait()
		require.Equal(t, constant.WatchMinInterval, time.Since(start))
		events := s.TakeChanges()
		require.Equal(t, head|ScopeFirstHeadProbe, events[key])
		s.FollowUpHead(pr, events[key])

		for _, want := range []Scope{ScopeStatus | ScopeFirstHeadProbe, ScopeStatus} {
			s.Wait()
			events = s.TakeChanges()
			require.Equal(t, Changes{key: want}, events)
			s.FollowUpHead(pr, events[key])
		}
		require.Empty(t, s.Pending)

		pr.AwaitingChecks = false
		s.FollowUpHead(pr, head)
		require.Empty(t, s.Pending)
	})
}

func TestHeadEventRechecksPersistentConflict(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStreams(true, PullRequestEvents, nil)
		defer s.Close()
		pr := prtest.PR(1)
		pr.MergeStatus = github.MergeStatusConflict
		key := github.MakePRKey(pr)
		s.Listeners[key] = func() {}

		s.FollowUpHead(pr, ScopeNewHead)
		for _, want := range []Scope{ScopeStatus | ScopeFirstHeadProbe, ScopeStatus} {
			s.Wait()
			events := s.TakeChanges()
			require.Equal(t, Changes{key: want}, events)
			s.FollowUpHead(pr, events[key])
		}
		require.Empty(t, s.Pending)
	})
}

func TestDetachedCIProbeIsDiscarded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewStreams(true, PullRequestEvents, nil)
		defer s.Close()
		pr := prtest.PR(1)
		pr.AwaitingChecks = true
		key := github.MakePRKey(pr)
		s.Listeners[key] = func() {}
		s.nextRead = time.Now().Add(constant.WatchMinInterval)
		s.FollowUpHead(pr, ScopeNewHead)
		timer := s.timer
		s.Sync(nil)

		// The same PR returns before the pending timer fires.
		s.Listeners[key] = func() {}
		s.Queue(t.Context(), key, ScopeStatusAndReviews)
		require.Same(t, timer, s.timer)
		require.Empty(t, s.TakeChanges())
		s.Wait()
		require.True(t, time.Now().Equal(s.nextRead))
		require.Equal(t, Changes{key: ScopeStatusAndReviews}, s.TakeChanges())
	})
}

func testEventStreams(createStatus int) *Streams {
	return NewStreams(true, PullRequestEvents, func() (client.EventClient, error) {
		return client.NewEventClient(
			&http.Client{
				Transport: githubtest.RoundTripFunc(
					func(req *http.Request) (*http.Response, error) {
						if req.Method == http.MethodPost {
							return githubtest.JSONResponse(req, createStatus, `{"id":"one"}`), nil
						}
						if req.Method == http.MethodDelete {
							return githubtest.JSONResponse(req, http.StatusNoContent, ""), nil
						}
						resp := githubtest.JSONResponse(
							req,
							http.StatusOK,
							"event: "+EventCheckSuite+"\ndata: {}\n\n",
						)
						resp.Header.Set("Content-Type", "text/event-stream")
						return resp, nil
					},
				),
			},
			"github.com",
		), nil
	})
}

func TestEventStreamReconnectAndRenew(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const resource = "https://github.com/owner/repo/pull/9"
		const end = "event: github.stream.end\ndata: "
		var requests []string
		start := time.Now()
		var lastAttach time.Time
		transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
			requests = append(requests, req.Method+" "+req.URL.Path)
			if req.Method == http.MethodPost {
				var subscription struct {
					Resource string   `json:"resource_url"`
					Events   []string `json:"event_types"`
				}
				require.NoError(t, json.NewDecoder(req.Body).Decode(&subscription))
				require.Equal(t, resource, subscription.Resource)
				require.ElementsMatch(t, PullRequestEvents, subscription.Events)
			} else {
				require.Equal(t, "text/event-stream", req.Header.Get("Accept"))
			}
			switch len(requests) {
			case 1:
				resp := githubtest.JSONResponse(
					req,
					http.StatusServiceUnavailable,
					`{"message":"retry later"}`,
				)
				resp.Header.Set(constant.HeaderRetryAfter, "10")
				return resp, nil
			case 2:
				require.GreaterOrEqual(t, time.Since(start), 10*time.Second)
				return githubtest.JSONResponse(req, http.StatusCreated, `{"id":"first"}`), nil
			case 7:
				return githubtest.JSONResponse(req, http.StatusOK, `{"id":"second"}`), nil
			}
			var body string
			switch len(requests) {
			case 3:
			case 4:
				// First attach after creation has its own backoff.
				require.Less(t, time.Since(lastAttach), 1500*time.Millisecond)
			case 5:
				require.GreaterOrEqual(t, time.Since(lastAttach), 2*time.Second)
				body = ": heartbeat\n\nevent: " + eventHead + "\ndata: {\"type\":\"" + eventHead + "\"}\n\n" +
					"event: " + eventReview + "\ndata: {\"type\":\"" + eventReview + "\"}\n\n"
			case 6:
				require.Less(t, time.Since(lastAttach), 1500*time.Millisecond)
				body = end + `{"outcome":"subscription_ended","reason":"expired"}` + "\n\n"
			case 8:
				body = "event: " + eventConflict + "\ndata: {}\n\n" + end + `{"outcome":"subscription_ended","reason":"access_revoked"}` + "\n\n"
			default:
				t.Fatalf("unexpected request %d", len(requests))
			}
			lastAttach = time.Now()
			resp := githubtest.JSONResponse(req, http.StatusOK, body)
			resp.Header.Set("Content-Type", "text/event-stream")
			return resp, nil
		})
		streams := NewStreams(true, PullRequestEvents, nil)
		streams.client = func() (client.EventClient, error) {
			return client.NewEventClient(&http.Client{Transport: transport}, "github.com"), nil
		}
		var changes []Scope
		err := streams.listenPREvents(t.Context(), resource, func(scope Scope) {
			changes = append(changes, scope)
		})
		require.EqualError(t, err, "GitHub ended the event subscription (access_revoked)")
		require.Equal(t, []string{
			"POST /event-subscriptions",
			"POST /event-subscriptions",
			"GET /event-subscriptions/first/events",
			"GET /event-subscriptions/first/events",
			"GET /event-subscriptions/first/events",
			"GET /event-subscriptions/first/events",
			"POST /event-subscriptions",
			"GET /event-subscriptions/second/events",
		}, requests)
		require.Equal(t, []Scope{
			ScopeStatusAndReviews, ScopeStatusAndReviews, ScopeStatusAndReviews,
			ScopeStatusAndReviews | ScopeNewHead, ScopeStatusAndReviews,
			ScopeStatusAndReviews, ScopeStatusAndReviews, ScopeStatus,
		}, changes)
	})
}

func TestEventStreamMissingSubscriptionRenewsOnce(t *testing.T) {
	var methods []string
	c := client.NewEventClient(
		&http.Client{
			Transport: githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
				methods = append(methods, req.Method)
				require.LessOrEqual(t, len(methods), 4)
				if req.Method == http.MethodPost {
					var sub struct {
						EventTypes []string `json:"event_types"`
					}
					require.NoError(t, json.NewDecoder(req.Body).Decode(&sub))
					require.ElementsMatch(
						t,
						[]string{eventHead, EventCheckSuite, eventConflict, eventState},
						sub.EventTypes,
					)
					return githubtest.JSONResponse(req, http.StatusCreated, `{"id":"missing"}`), nil
				}
				return githubtest.JSONResponse(
					req,
					http.StatusNotFound,
					`{"message":"not found"}`,
				), nil
			}),
		},
		"github.com",
	)
	cfg := config.TUIDiffConfig{ReviewComments: new(false)}
	streams := NewStreams(
		true,
		DiffTypes(cfg),
		func() (client.EventClient, error) { return c, nil },
	)
	err := streams.listenPREvents(
		t.Context(),
		"https://github.com/owner/repo/pull/9",
		func(Scope) {
			t.Fatal("received a notification before attachment")
		},
	)
	require.ErrorIs(t, err, client.ErrSubscriptionNotFound)
	require.Equal(t, []string{"POST", "GET", "POST", "GET"}, methods)
}

func TestEventStreamEndOutcomes(t *testing.T) {
	require.NoError(t, streamEndError(`{"outcome":"reconnect"}`))
	require.NoError(t, streamEndError("{"))
	require.EqualError(
		t,
		streamEndError(`{"outcome":"unexpected"}`),
		"GitHub returned an unknown event stream outcome",
	)
	require.ErrorIs(t, streamEndError(`{"outcome":"subscription_ended"}`), errRenewSubscription)
	require.ErrorIs(
		t,
		streamEndError(`{"outcome":"subscription_ended","reason":"another_reason"}`),
		errRenewSubscription,
	)
	require.EqualError(
		t,
		streamEndError(`{"outcome":"subscription_ended","reason":"deleted"}`),
		"GitHub ended the event subscription (deleted)",
	)
}

func TestEventStreamIdleReconnectAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var opens int
		mock := &client.EventClientMock{
			CreateSubscriptionFunc: func(context.Context, string, []string) (*client.Subscription, bool, error) {
				return &client.Subscription{ID: "one"}, true, nil
			},
			DeleteSubscriptionFunc: func(ctx context.Context, id string) error {
				require.NoError(t, ctx.Err())
				require.Equal(t, "one", id)
				return nil
			},
			OpenStreamFunc: func(ctx context.Context, _ string) (io.ReadCloser, error) {
				opens++
				r, w := io.Pipe()
				context.AfterFunc(ctx, func() { _ = w.Close() })
				if opens == 1 {
					go func() {
						for range 2 {
							time.Sleep(30 * time.Second)
							if _, err := io.WriteString(w, ": heartbeat\n\n"); err != nil {
								return
							}
						}
					}()
				}
				return r, nil
			},
		}
		streams := NewStreams(true, PullRequestEvents, nil)
		streams.client = func() (client.EventClient, error) { return mock, nil }
		start := time.Now()
		err := streams.listenPREvents(
			ctx,
			"https://github.com/owner/repo/pull/9",
			func(Scope) {
				if opens == 2 {
					cancel()
				}
			},
		)
		require.ErrorIs(t, err, context.Canceled)
		require.Len(t, mock.CreateSubscriptionCalls(), 1)
		require.Len(t, mock.DeleteSubscriptionCalls(), 1)
		require.Equal(t, 2, opens)
		require.GreaterOrEqual(t, time.Since(start), 105*time.Second)
		require.Less(t, time.Since(start), 107*time.Second)
	})
}

func TestEventClientStreamsWithEnvironmentAuthentication(t *testing.T) {
	t.Setenv(github.EnvKeyToken, "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("PATH", t.TempDir())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "test")
	t.Setenv("GH_DEBUG", "api")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	var streamWriter *io.PipeWriter
	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = githubtest.RoundTripFunc(
		func(req *http.Request) (*http.Response, error) {
			authenticated := req.Header.Get("Authorization") == "token test"
			require.True(t, authenticated)
			if req.Method == http.MethodPost {
				return githubtest.JSONResponse(req, http.StatusOK, `{"id":"one"}`), nil
			}
			require.Equal(t, "text/event-stream", req.Header.Get("Accept"))
			resp := githubtest.JSONResponse(req, http.StatusOK, "")
			resp.Header.Set("Content-Type", "text/event-stream")
			reader, writer := io.Pipe()
			resp.Body, streamWriter = reader, writer
			context.AfterFunc(req.Context(), func() { _ = writer.Close() })
			return resp, nil
		},
	)
	c, err := github.NewEventClient()
	require.NoError(t, err)
	sub, _, err := c.CreateSubscription(
		ctx,
		"https://github.com/owner/repo/pull/9",
		PullRequestEvents,
	)
	require.NoError(t, err)
	body, err := c.OpenStream(ctx, sub.ID)
	require.NoError(t, err)
	defer body.Close()
	require.NoError(t, ctx.Err())
	require.NoError(t, streamWriter.Close())
}

func TestEventBackoffRetriesAndCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		backoff := eventBackoff(time.Second)
		start := time.Now()
		err := backoff.wait(t.Context(), cliapi.HTTPError{HTTPError: &api.HTTPError{
			StatusCode: http.StatusTooManyRequests,
			Headers:    http.Header{constant.HeaderRetryAfter: []string{"8"}},
		}})
		require.NoError(t, err)
		require.GreaterOrEqual(t, time.Since(start), 8*time.Second)
		require.Less(t, time.Since(start), 12*time.Second)

		invalid := cliapi.HTTPError{
			HTTPError: &api.HTTPError{StatusCode: http.StatusUnprocessableEntity},
		}
		require.ErrorIs(t, backoff.wait(t.Context(), invalid), invalid)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		time.AfterFunc(time.Second, cancel)
		start = time.Now()
		err = backoff.wait(ctx, &url.Error{Op: "GET", Err: io.ErrUnexpectedEOF})
		require.ErrorIs(t, err, context.Canceled)
		require.Equal(t, time.Second, time.Since(start))
	})
}
