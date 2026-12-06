package event_test

import (
	"context"
	"io"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/cli/cli/v2/pkg/cmd/event/client"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

type observedStream struct {
	io.ReadCloser

	closed chan struct{}
}

func (r observedStream) Close() error {
	defer close(r.closed)
	return r.ReadCloser.Close()
}

func TestDetachReleasesOnlyOwnedSubscriptionsBeforeReattachment(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		closed := make(chan struct{})
		deleting := make(chan struct{})
		released := make(chan struct{})
		creates := 0
		mock := &client.EventClientMock{
			CreateSubscriptionFunc: func(context.Context, string, []string) (*client.Subscription, bool, error) {
				creates++
				if creates == 1 {
					return &client.Subscription{ID: "created"}, true, nil
				}
				return &client.Subscription{ID: "reused"}, false, nil
			},
			OpenStreamFunc: func(ctx context.Context, id string) (io.ReadCloser, error) {
				reader, writer := io.Pipe()
				context.AfterFunc(ctx, func() { _ = writer.Close() })
				if id == "created" {
					return observedStream{reader, closed}, nil
				}
				return reader, nil
			},
			DeleteSubscriptionFunc: func(ctx context.Context, id string) error {
				require.Equal(t, "created", id)
				select {
				case <-closed:
				default:
					t.Error("deleted subscription before closing stream")
				}
				close(deleting)
				select {
				case <-released:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		}
		s := event.NewStreams(
			true,
			event.PullRequestEvents,
			func() (client.EventClient, error) { return mock, nil },
		)
		prs := []github.PullRequest{prtest.PR(1)}
		s.Sync(prs)
		synctest.Wait()
		s.Sync(nil)
		<-deleting
		s.Sync(prs)
		s.Sync(nil)
		s.Sync(prs)
		synctest.Wait()
		require.Len(t, mock.CreateSubscriptionCalls(), 1)
		close(released)
		synctest.Wait()
		s.Close()
		require.Len(t, mock.CreateSubscriptionCalls(), 2)
		require.Len(t, mock.OpenStreamCalls(), 2)
		require.Len(t, mock.DeleteSubscriptionCalls(), 1)
	})
}

func TestDetachDuringCreationReleasesReturnedID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		complete := make(chan struct{})
		mock := &client.EventClientMock{
			CreateSubscriptionFunc: func(ctx context.Context, _ string, _ []string) (*client.Subscription, bool, error) {
				select {
				case <-ctx.Done():
					return nil, false, ctx.Err()
				case <-complete:
					return &client.Subscription{ID: "late"}, true, nil
				}
			},
			DeleteSubscriptionFunc: func(_ context.Context, id string) error {
				require.Equal(t, "late", id)
				return nil
			},
		}
		s := event.NewStreams(
			true,
			event.PullRequestEvents,
			func() (client.EventClient, error) { return mock, nil },
		)
		s.Sync([]github.PullRequest{prtest.PR(1)})
		synctest.Wait()
		s.Sync(nil)
		synctest.Wait()
		close(complete)
		s.Close()
		require.Empty(t, mock.OpenStreamCalls())
		require.Len(t, mock.DeleteSubscriptionCalls(), 1)
	})
}

func TestSharedSubscriptionSurvivesOwnerExit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		deleted := make(chan struct{})
		idle := func(ctx context.Context, _ string) (io.ReadCloser, error) {
			r, w := io.Pipe()
			context.AfterFunc(ctx, func() { _ = w.Close() })
			return r, nil
		}
		owner := &client.EventClientMock{
			CreateSubscriptionFunc: func(context.Context, string, []string) (*client.Subscription, bool, error) {
				return &client.Subscription{ID: "shared"}, true, nil
			},
			OpenStreamFunc: idle,
			DeleteSubscriptionFunc: func(_ context.Context, id string) error {
				require.Equal(t, "shared", id)
				close(deleted)
				return nil
			},
		}
		borrower := &client.EventClientMock{
			CreateSubscriptionFunc: func(context.Context, string, []string) (*client.Subscription, bool, error) {
				select {
				case <-deleted:
					return &client.Subscription{ID: "replacement"}, true, nil
				default:
					return &client.Subscription{ID: "shared"}, false, nil
				}
			},
			OpenStreamFunc: func(ctx context.Context, id string) (io.ReadCloser, error) {
				if id != "shared" {
					return idle(ctx, id)
				}
				r, w := io.Pipe()
				go func() {
					defer w.Close()
					select {
					case <-ctx.Done():
					case <-deleted:
						_, _ = io.WriteString(
							w,
							"event: github.stream.end\ndata: "+`{"outcome":"subscription_ended","reason":"deleted"}`+"\n\n",
						)
					}
				}()
				return r, nil
			},
			DeleteSubscriptionFunc: func(_ context.Context, id string) error {
				require.Equal(t, "replacement", id)
				return nil
			},
		}
		first := event.NewStreams(
			true,
			event.PullRequestEvents,
			func() (client.EventClient, error) { return owner, nil },
		)
		second := event.NewStreams(
			true,
			event.PullRequestEvents,
			func() (client.EventClient, error) { return borrower, nil },
		)
		prs := []github.PullRequest{prtest.PR(1)}
		first.Sync(prs)
		second.Sync(prs)
		synctest.Wait()
		require.Len(t, borrower.OpenStreamCalls(), 1)
		first.Close()
		synctest.Wait()
		opens := borrower.OpenStreamCalls()
		require.Len(t, opens, 2)
		require.Equal(t, "replacement", opens[1].ID)
		second.Close()
		require.Len(t, borrower.DeleteSubscriptionCalls(), 1)
	})
}

func TestEventSubscriptionDeletionSendsDeadline(t *testing.T) {
	t.Setenv(github.EnvKeyToken, t.Name())
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		previous := http.DefaultTransport
		defer func() { http.DefaultTransport = previous }()
		http.DefaultTransport = githubtest.RoundTripFunc(
			func(req *http.Request) (*http.Response, error) {
				require.Equal(t, http.MethodDelete, req.Method)
				require.Equal(t, "/event-subscriptions/created", req.URL.Path)
				_, ok := req.Context().Deadline()
				require.True(t, ok)
				<-req.Context().Done()
				return nil, req.Context().Err()
			},
		)
		c, err := github.NewEventClient()
		require.NoError(t, err)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		require.ErrorIs(t, c.DeleteSubscription(ctx, "created"), context.DeadlineExceeded)
	})
}
