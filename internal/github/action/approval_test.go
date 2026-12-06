package action //nolint:testpackage // exercises unexported internals

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/app"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApprovalPinsLiveHead(t *testing.T) {
	for _, tc := range []struct {
		name, selected, current string
		status                  int
		wantPost                bool
	}{
		{"selected matches", "one", "one", http.StatusOK, true},
		{"resolve missing selection", "", "two", http.StatusOK, true},
		{"changed selection", "one", "two", http.StatusOK, false},
		{"missing live head", "one", "", http.StatusOK, false},
		{"neither head known", "", "", http.StatusOK, false},
		{"failed lookup", "one", "", http.StatusNotFound, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := prtest.PR(1)
			pr.HeadSHA = tc.selected
			var sent []string
			actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					assert.Equal(t, "/repos/owner/repo/pulls/1", req.URL.Path)
					return githubtest.JSONResponse(
						req,
						tc.status,
						fmt.Sprintf(`{"head":{"sha":%q}}`, tc.current),
					), nil
				}
				assert.Equal(t, http.MethodPost, req.Method)
				assert.Equal(t, "/repos/owner/repo/pulls/1/reviews", req.URL.Path)
				var body map[string]string
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				assert.Equal(t, "APPROVE", body["event"])
				sent = append(sent, body["commit_id"])
				return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
			})
			_, err := actions.approvePR(pr)
			if tc.wantPost {
				require.NoError(t, err)
				require.Equal(t, []string{tc.current}, sent)
			} else {
				require.Error(t, err)
				require.Empty(t, sent)
			}
		})
	}
}

func TestApproveForceMergePinsRevisionAcrossChecks(t *testing.T) {
	for _, tc := range []struct {
		name           string
		viewerApproved bool
		changeDuringCI bool
		changeOnRetry  bool
		wantApprovals  []string
		wantMerges     []string
	}{
		{name: "unchanged", wantApprovals: []string{"one"}, wantMerges: []string{"one"}},
		{name: "push during CI", changeDuringCI: true, wantApprovals: []string{"one"}},
		{name: "previous approval", viewerApproved: true, changeDuringCI: true},
		{name: "push after failed mutation", changeOnRetry: true, wantApprovals: []string{"one"}, wantMerges: []string{"one"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				pr := prtest.PR(1)
				pr.ViewerApproved = tc.viewerApproved
				var approvals, merges, reads []string
				checks := 0
				transport := githubtest.RoundTripFunc(
					func(req *http.Request) (*http.Response, error) {
						if req.Method == http.MethodGet {
							head := "one"
							if (tc.changeDuringCI && checks > 0) ||
								(tc.changeOnRetry && len(merges) > 0) {
								head = "two"
							}
							reads = append(reads, head)
							return githubtest.JSONResponse(
								req,
								http.StatusOK,
								fmt.Sprintf(`{"head":{"sha":%q}}`, head),
							), nil
						}
						if strings.HasSuffix(req.URL.Path, "/reviews") {
							var body map[string]string
							if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
								return nil, err
							}
							approvals = append(approvals, body["commit_id"])
							return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
						}
						var request githubtest.GraphQLRequest
						if err := json.NewDecoder(req.Body).Decode(&request); err != nil {
							return nil, err
						}
						switch {
						case strings.Contains(request.Query, "viewerReviewNodes"):
							return githubtest.JSONResponse(
								req,
								http.StatusOK,
								`{"data":{"nodes":[]}}`,
							), nil
						case strings.Contains(request.Query, "query CheckStates"):
							checks++
							return githubtest.JSONResponse(
								req,
								http.StatusOK,
								`{"data":{"nodes":[{"id":"PR_node","state":"OPEN","mergeStateStatus":"CLEAN","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS"}}}]}}]}}`,
							), nil
						case strings.Contains(request.Query, "mutation ForceMerge"):
							input, ok := request.Variables["input"].(map[string]any)
							if !ok {
								return nil, fmt.Errorf("force-merge has no input object")
							}
							head, _ := input["expectedHeadOid"].(string)
							merges = append(merges, head)
							if tc.changeOnRetry && len(merges) == 1 {
								return githubtest.JSONResponse(
									req,
									http.StatusOK,
									`{"errors":[{"message":"merge temporarily unavailable"}]}`,
								), nil
							}
							return githubtest.JSONResponse(
								req,
								http.StatusOK,
								`{"data":{"mergePullRequest":{}}}`,
							), nil
						default:
							return nil, fmt.Errorf("unexpected GraphQL operation")
						}
					},
				)
				actions := testActionRunner(t, transport)
				var err error
				actions.GQL, err = api.NewGraphQLClient(githubtest.ClientOptions(transport))
				require.NoError(t, err)
				err = actions.Execute(
					&cli.CLI{Approve: true, ForceMerge: true},
					[]github.PullRequest{pr},
				)
				require.Equal(t, tc.wantApprovals, approvals)
				require.Equal(t, tc.wantMerges, merges)
				switch {
				case tc.changeDuringCI:
					require.Equal(t, 1, checks)
					require.Equal(t, []string{"one", "two"}, reads)
					require.ErrorIs(t, err, app.ErrFatal)
				case tc.changeOnRetry:
					require.Equal(t, 2, checks)
					require.Equal(t, []string{"one", "one", "two"}, reads)
					require.ErrorIs(t, err, app.ErrFatal)
				default:
					require.Equal(t, 1, checks)
					require.NoError(t, err)
				}
			})
		})
	}
}
