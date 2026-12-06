package action //nolint:testpackage // exercises unexported internals

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

func TestUnapproveOnlyDismissesOwnApprovalsAcrossPages(t *testing.T) {
	var dismissed []string
	var pages []string
	const message = "Rechecking the revised implementation."
	actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
		switch {
		case req.URL.Path == "/user":
			return githubtest.JSONResponse(req, http.StatusOK, `{"login":"viewer"}`), nil
		case req.Method == http.MethodGet:
			require.Equal(t, "/repos/owner/repo/pulls/42/reviews", req.URL.Path)
			require.Equal(t, "100", req.URL.Query().Get("per_page"))
			page := req.URL.Query().Get("page")
			pages = append(pages, page)
			if page == "1" {
				reviews := []string{`{"id":11,"state":"APPROVED","user":{"login":"VIEWER"}}`}
				for i := range 99 {
					reviews = append(
						reviews,
						fmt.Sprintf(
							`{"id":%d,"state":"APPROVED","user":{"login":"someone-else"}}`,
							i+100,
						),
					)
				}
				return githubtest.JSONResponse(
					req,
					http.StatusOK,
					"["+strings.Join(reviews, ",")+"]",
				), nil
			}
			require.Equal(t, "2", page)
			return githubtest.JSONResponse(req, http.StatusOK, `[
				{"id":12,"state":"APPROVED","user":{"login":"viewer"}},
				{"id":13,"state":"COMMENTED","user":{"login":"viewer"}},
				{"id":14,"state":"CHANGES_REQUESTED","user":{"login":"viewer"}},
				{"id":15,"state":"DISMISSED","user":{"login":"viewer"}},
				{"id":16,"state":"PENDING","user":{"login":"viewer"}},
				{"id":17,"state":"APPROVED","user":null}
			]`), nil
		default:
			require.Equal(t, http.MethodPut, req.Method)
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, message, body["message"])
			dismissed = append(dismissed, req.URL.Path)
			return githubtest.JSONResponse(req, http.StatusOK, `{}`), nil
		}
	})
	require.NoError(t, actions.UnapprovePR(approveTestPR(), message))
	require.Equal(t, []string{"1", "2"}, pages)
	require.Equal(t, []string{
		"/repos/owner/repo/pulls/42/reviews/11/dismissals",
		"/repos/owner/repo/pulls/42/reviews/12/dismissals",
	}, dismissed)
}

func testActionRunner(t *testing.T, transport githubtest.RoundTripFunc) *Runner {
	t.Helper()
	rest, err := api.NewRESTClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	return NewRunner(rest, nil)
}
