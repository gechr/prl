package actiontest

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

// BranchAPI serves PR close, branch-user GraphQL and ref delete requests,
// recording each as "METHOD escaped-path" (GraphQL adds the queried ref).
type BranchAPI struct {
	mu           sync.Mutex
	got          []string
	Head         string // JSON for the closed PR's head
	headUser     string // open PR node using the branch as its head
	baseUser     string // open PR node stacked on the branch
	refMissing   bool
	checkStatus  int
	DeleteStatus int
}

func (f *BranchAPI) Runner(t *testing.T) *action.Runner {
	t.Helper()
	rest, err := api.NewRESTClient(githubtest.ClientOptions(f.roundTrip))
	require.NoError(t, err)
	gql, err := api.NewGraphQLClient(githubtest.ClientOptions(f.roundTrip))
	require.NoError(t, err)
	return action.NewRunner(rest, gql)
}

func (f *BranchAPI) Requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.got)
}

func (f *BranchAPI) roundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	request := r.Method + " " + r.URL.EscapedPath()
	switch r.Method {
	case http.MethodPatch:
		f.got = append(f.got, request)
		return githubtest.JSONResponse(r, http.StatusOK, `{"head":`+f.Head+`}`), nil
	case http.MethodPost:
		var body struct {
			Variables map[string]string `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			return nil, err
		}
		v := body.Variables
		f.got = append(f.got, fmt.Sprintf("%s %s/%s %s base=%s",
			request, v["owner"], v["name"], v["qualified"], v["ref"]))
		if f.checkStatus != 0 {
			return githubtest.JSONResponse(r, f.checkStatus, `{"message":"Server Error"}`), nil
		}
		nodes := func(node string) string {
			if node == "" {
				return `{"nodes":[]}`
			}
			return `{"nodes":[` + node + `]}`
		}
		ref := `{"associatedPullRequests":` + nodes(f.headUser) + `}`
		if f.refMissing {
			ref = "null"
		}
		return githubtest.JSONResponse(r, http.StatusOK, `{"data":{"repository":{"ref":`+ref+
			`,"pullRequests":`+nodes(f.baseUser)+`}}}`), nil
	case http.MethodDelete:
		f.got = append(f.got, request)
		status := cmp.Or(f.DeleteStatus, http.StatusNoContent)
		return githubtest.JSONResponse(r, status, `{"message":"Reference does not exist"}`), nil
	}
	return nil, fmt.Errorf("unexpected request %s", request)
}

func Runner(t *testing.T, transport githubtest.RoundTripFunc) *action.Runner {
	t.Helper()
	rest, err := api.NewRESTClient(githubtest.ClientOptions(transport))
	require.NoError(t, err)
	return action.NewRunner(rest, nil)
}

// ApproveRunner returns a Runner whose GraphQL viewer-review query
// reports viewerApproved, and counts approval POSTs.
func ApproveRunner(t *testing.T, viewerApproved bool, posts *atomic.Int32) *action.Runner {
	t.Helper()
	state := "COMMENTED"
	if viewerApproved {
		state = constant.ReviewApproved
	}
	transport := githubtest.RoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/graphql":
			body := githubtest.ReadBody(t, req.Body)
			if !strings.Contains(body, "viewerReviewNodes") {
				t.Fatalf("unexpected GraphQL call: %s", body)
				return nil, githubtest.ErrUnexpectedGraphQLCall
			}
			return githubtest.JSONResponse(
				req,
				http.StatusOK,
				`{"data":{"viewer":{"login":"reviewer"},`+
					`"viewerReviewNodes":[{"id":"PR_node","latestOpinionatedReviews":{"nodes":[`+
					`{"author":{"login":"reviewer"},"state":"`+state+`"}]}}]}}`,
			), nil
		case "/repos/owner/repo/pulls/42":
			return githubtest.JSONResponse(req, http.StatusOK, githubtest.ReviewComparison), nil
		case "/repos/owner/repo/pulls/42/reviews":
			posts.Add(1)
			return githubtest.JSONResponse(req, http.StatusOK, `{}`), nil
		default:
			return githubtest.JSONResponse(req, http.StatusNotFound, `{"message":"not found"}`), nil
		}
	})
	opts := api.ClientOptions{AuthToken: "test", Host: "github.com", Transport: transport}
	rest, err := api.NewRESTClient(opts)
	require.NoError(t, err)
	gql, err := api.NewGraphQLClient(opts)
	require.NoError(t, err)
	return action.NewRunner(rest, gql)
}
