package action_test

import (
	"io"
	"net/http"
	"testing"

	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestGitHubRequestsRenewAuthenticationOnce(t *testing.T) {
	for _, operation := range []string{"subscribe", "stream", "graphql", "diff", "unchanged", "forbidden"} {
		t.Run(operation, func(t *testing.T) {
			t.Setenv("GH_HOST", "github.com")
			t.Setenv("GH_CONFIG_DIR", t.TempDir())
			t.Setenv("GH_TOKEN", t.Name())
			t.Setenv("GITHUB_TOKEN", "")
			t.Setenv(github.EnvKeyToken, "")
			t.Setenv("GH_DEBUG", "")
			next := t.Name() + "-renewed"
			var attempts int
			var firstBody []byte
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			http.DefaultTransport = githubtest.RoundTripFunc(
				func(req *http.Request) (*http.Response, error) {
					attempts++
					if operation == "diff" {
						require.Equal(t, action.MediaTypeGitHubDiff, req.Header.Get("Accept"))
					}
					if req.Body != nil {
						body, err := io.ReadAll(req.Body)
						require.NoError(t, err)
						require.NoError(t, req.Body.Close())
						if attempts == 1 {
							firstBody = body
						} else {
							require.Equal(t, firstBody, body)
						}
					}
					if attempts == 1 || operation == "unchanged" {
						authenticated := req.Header.Get("Authorization") == "token "+t.Name()
						require.True(t, authenticated)
						if operation == "forbidden" {
							return githubtest.JSONResponse(req, http.StatusForbidden, "{}"), nil
						}
						if operation != "unchanged" {
							t.Setenv("GH_TOKEN", next)
						}
						return githubtest.JSONResponse(req, http.StatusUnauthorized, "{}"), nil
					}
					authenticated := req.Header.Get("Authorization") == "token "+next
					require.True(t, authenticated)
					if operation == "stream" {
						resp := githubtest.JSONResponse(req, http.StatusOK, "")
						resp.Header.Set("Content-Type", "text/event-stream")
						return resp, nil
					}
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						`{"id":"sub","data":{}}`,
					), nil
				},
			)

			clients, err := github.NewClients(false)
			require.NoError(t, err)
			streams, err := clients.Events()
			require.NoError(t, err)
			switch operation {
			case "diff":
				actions := action.NewRunner(clients.REST, nil)
				_, _, err = actions.FetchDiff("owner", "repo", 1, false)
			case "graphql":
				gql, gqlErr := clients.GraphQL()
				require.NoError(t, gqlErr)
				err = gql.Do("query { viewer { login } }", nil, &struct{}{})
			case "stream":
				body, openErr := streams.OpenStream(t.Context(), "sub")
				require.NoError(t, openErr)
				require.NoError(t, body.Close())
			default:
				_, _, err = streams.CreateSubscription(
					t.Context(),
					prtest.PR(1).URL,
					event.PullRequestEvents,
				)
			}
			switch operation {
			case "forbidden":
				require.Error(t, err)
				require.Equal(t, 1, attempts)
			case "unchanged":
				require.Error(t, err)
				require.Equal(t, 2, attempts)
			default:
				require.NoError(t, err)
				require.Equal(t, 2, attempts)
				if operation != "stream" && operation != "diff" {
					require.NotEmpty(t, firstBody)
				}
			}
		})
	}
}
