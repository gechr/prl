package main

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	ghconfig "github.com/cli/go-gh/v2/pkg/config"
	"github.com/stretchr/testify/require"
)

// blockedOrgDetail is the shape of explanation GitHub returns when a search
// names an organization the token may not reach.
const blockedOrgDetail = "Access to the requested organization (example-org) is blocked."

// blockedOrgBody is the 422 body GitHub sends for such a search.
const blockedOrgBody = `{
	"message": "Validation Failed",
	"errors": [{
		"resource": "Search",
		"field": "q",
		"code": "invalid",
		"message": "` + blockedOrgDetail + `"
	}]
}`

const searchIssuesURL = "https://api.github.com/search/issues"

// blockedOrgHTTPError is that response as go-gh parses it: the explanation
// survives on Errors but never reaches Message.
func blockedOrgHTTPError() *api.HTTPError {
	return &api.HTTPError{
		StatusCode: http.StatusUnprocessableEntity,
		Message:    "Validation Failed\nSearch.q is invalid",
		RequestURL: &url.URL{Scheme: "https", Host: "api.github.com", Path: "/search/issues"},
		Errors: []api.HTTPErrorItem{{
			Resource: "Search",
			Field:    "q",
			Code:     "invalid",
			Message:  blockedOrgDetail,
		}},
	}
}

// TestGoGHDropsErrorItemMessages pins the upstream behaviour githubErrorDetail
// works around: HandleHTTPError keeps the item's message on Errors but replaces
// it with a generic summary in Message, the only field HTTPError.Error prints.
func TestGoGHDropsErrorItemMessages(t *testing.T) {
	resp := jsonResponse(
		&http.Request{
			Method: http.MethodGet,
			URL:    &url.URL{Scheme: "https", Host: "api.github.com", Path: "/search/issues"},
		},
		http.StatusUnprocessableEntity,
		blockedOrgBody,
	)

	httpErr, ok := errors.AsType[*api.HTTPError](api.HandleHTTPError(resp))
	require.True(t, ok)
	require.Equal(
		t,
		"HTTP 422: Validation Failed ("+searchIssuesURL+")\nSearch.q is invalid",
		httpErr.Error(),
	)

	require.Equal(t, []string{blockedOrgDetail}, githubErrorDetail(httpErr))
	require.Equal(
		t,
		"HTTP 422: Validation Failed ("+searchIssuesURL+")\nSearch.q is invalid\n"+
			blockedOrgDetail,
		withGitHubErrorDetail(httpErr).Error(),
	)
}

func TestGitHubErrorDetailRecoversDroppedMessage(t *testing.T) {
	detail := githubErrorDetail(fmt.Errorf("search failed: %w", blockedOrgHTTPError()))

	require.Equal(t, []string{blockedOrgDetail}, detail)
}

func TestGitHubErrorDetailSkipsMessagesAlreadyShown(t *testing.T) {
	httpErr := &api.HTTPError{
		StatusCode: http.StatusUnprocessableEntity,
		Message:    "Validation Failed\nNo commits between main and topic",
		Errors: []api.HTTPErrorItem{{
			Resource: "PullRequest",
			Field:    "base",
			Code:     "custom",
			Message:  "No commits between main and topic",
		}},
	}

	require.Empty(t, githubErrorDetail(httpErr))
}

func TestGitHubErrorDetailDeduplicatesAndIgnoresEmpty(t *testing.T) {
	httpErr := &api.HTTPError{
		StatusCode: http.StatusUnprocessableEntity,
		Message:    "Validation Failed",
		Errors: []api.HTTPErrorItem{
			{Code: "invalid", Message: "same reason"},
			{Code: "invalid", Message: "  same reason  "},
			{Code: "invalid", Message: "   "},
		},
	}

	require.Equal(t, []string{"same reason"}, githubErrorDetail(httpErr))
}

func TestGitHubErrorDetailIgnoresNonHTTPErrors(t *testing.T) {
	require.Empty(t, githubErrorDetail(nil))
	require.Empty(t, githubErrorDetail(errors.New("boom")))
	require.Empty(t, githubErrorDetail(&api.GraphQLError{
		Errors: []api.GraphQLErrorItem{{Message: "field does not exist"}},
	}))
}

func TestWithGitHubErrorDetailAppendsDetailAndPreservesChain(t *testing.T) {
	httpErr := blockedOrgHTTPError()
	wrapped := withGitHubErrorDetail(fmt.Errorf("search failed: %w", httpErr))

	require.Equal(
		t,
		"search failed: HTTP 422: Validation Failed ("+searchIssuesURL+")\n"+
			"Search.q is invalid\n"+blockedOrgDetail,
		wrapped.Error(),
	)

	var unwrapped *api.HTTPError
	require.ErrorAs(t, wrapped, &unwrapped)
	require.Same(t, httpErr, unwrapped)
}

func TestWithGitHubErrorDetailReturnsErrorUnchangedWithoutDetail(t *testing.T) {
	err := errors.New("boom")

	require.Same(t, err, withGitHubErrorDetail(err))
	require.NoError(t, withGitHubErrorDetail(nil))
}

func TestCredentialStoreRemainsLiveAfterStartup(t *testing.T) {
	for _, key := range tokenEnvKeys {
		t.Setenv(key, "")
	}
	cfg := ghconfig.ReadFromString("")
	path := []string{"hosts", githubHost, "oauth_token"}
	cfg.Set(path, t.Name())
	read, store := ghconfig.Read, storedGitHubCredential
	t.Cleanup(func() { ghconfig.Read, storedGitHubCredential = read, store })
	storedGitHubCredential = new(githubCredentialStore)
	var lookups int
	ghconfig.Read = func(*ghconfig.Config) (*ghconfig.Config, error) {
		lookups++
		return cfg, nil
	}

	require.NoError(t, ensureGHAuth())
	promoted := os.Getenv("GH_TOKEN") != ""
	require.False(t, promoted)
	next := t.Name() + "-renewed"
	cfg.Set(path, next)
	for range 5 {
		cached := githubToken() == t.Name()
		require.True(t, cached)
	}
	require.Equal(t, 1, lookups)
	renewed := storedGitHubCredential.resolve(true) == next && githubToken() == next
	require.True(t, renewed)
	require.Equal(t, 2, lookups)
}

func TestGitHubRequestsRenewAuthenticationOnce(t *testing.T) {
	for _, operation := range []string{"subscribe", "stream", "graphql", "diff", "unchanged", "forbidden"} {
		t.Run(operation, func(t *testing.T) {
			t.Setenv("GH_HOST", "github.com")
			t.Setenv("GH_CONFIG_DIR", t.TempDir())
			t.Setenv("GH_TOKEN", t.Name())
			t.Setenv("GITHUB_TOKEN", "")
			t.Setenv(envKeyGitHubToken, "")
			t.Setenv("GH_DEBUG", "")
			next := t.Name() + "-renewed"
			var attempts int
			var firstBody []byte
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			http.DefaultTransport = roundTripFunc(func(req *http.Request) (*http.Response, error) {
				attempts++
				if operation == "diff" {
					require.Equal(t, mediaTypeGitHubDiff, req.Header.Get("Accept"))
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
						return jsonResponse(req, http.StatusForbidden, "{}"), nil
					}
					if operation != "unchanged" {
						t.Setenv("GH_TOKEN", next)
					}
					return jsonResponse(req, http.StatusUnauthorized, "{}"), nil
				}
				authenticated := req.Header.Get("Authorization") == "token "+next
				require.True(t, authenticated)
				if operation == "stream" {
					resp := jsonResponse(req, http.StatusOK, "")
					resp.Header.Set("Content-Type", "text/event-stream")
					return resp, nil
				}
				return jsonResponse(req, http.StatusOK, `{"id":"sub","data":{}}`), nil
			})

			clients, err := newGitHubClients(false)
			require.NoError(t, err)
			streams, err := clients.events()
			require.NoError(t, err)
			switch operation {
			case "diff":
				actions := NewActionRunner(clients.rest, nil)
				_, _, err = actions.fetchDiff("owner", "repo", 1, false)
			case "graphql":
				gql, gqlErr := clients.graphQL()
				require.NoError(t, gqlErr)
				err = gql.Do("query { viewer { login } }", nil, &struct{}{})
			case "stream":
				body, openErr := streams.OpenStream(t.Context(), "sub")
				require.NoError(t, openErr)
				require.NoError(t, body.Close())
			default:
				_, _, err = streams.CreateSubscription(
					t.Context(),
					approvalTestPR(1).URL,
					pullRequestEvents,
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

func TestCommandSharesClientsWithActions(t *testing.T) {
	t.Setenv("GH_HOST", "github.com")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "test")
	clients, err := newGitHubClients(false)
	require.NoError(t, err)
	gql, err := clients.graphQL()
	require.NoError(t, err)
	actions, err := clients.actionRunner(&CLI{Approve: true})
	require.NoError(t, err)
	require.Same(t, clients.rest, actions.rest)
	require.Same(t, gql, actions.gql)
	first, err := clients.events()
	require.NoError(t, err)
	second, err := clients.events()
	require.NoError(t, err)
	require.Same(t, first, second)
}

func TestActionRunnerGraphQLOnlyWhenNeeded(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cli     CLI
		wantGQL bool
	}{
		{name: "close", cli: CLI{Close: true}},
		// Deleting a branch first checks for other PRs that use it over GraphQL.
		{name: "close and delete branch", cli: CLI{Close: true, DeleteBranch: true}, wantGQL: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := &githubClients{graphQL: func() (*api.GraphQLClient, error) {
				return api.NewGraphQLClient(testClientOptions(nil))
			}}
			actions, err := clients.actionRunner(&tc.cli)
			require.NoError(t, err)
			require.Equal(t, tc.wantGQL, actions.gql != nil)
		})
	}
}
