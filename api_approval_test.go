package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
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

func TestBatchApprovalPinsEachParticipatingPR(t *testing.T) {
	for _, mode := range []string{"list", "cli"} {
		t.Run(mode, func(t *testing.T) {
			first, second := prtest.PR(1), prtest.PR(2)
			first.HeadSHA = "one"
			heads := map[string]string{
				"/repos/owner/repo/pulls/1": "one",
				"/repos/owner/repo/pulls/2": "two",
			}
			var mu sync.Mutex
			var sent []string
			actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
				path := strings.TrimSuffix(req.URL.Path, "/reviews")
				head, ok := heads[path]
				if !ok {
					return nil, fmt.Errorf("unexpected PR path %s", req.URL.Path)
				}
				if req.Method == http.MethodGet {
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						fmt.Sprintf(`{"head":{"sha":%q}}`, head),
					), nil
				}
				if req.Method != http.MethodPost || req.URL.Path != path+"/reviews" {
					return nil, fmt.Errorf("unexpected %s request to %s", req.Method, req.URL.Path)
				}
				var body map[string]string
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
					return nil, err
				}
				mu.Lock()
				sent = append(sent, path+"@"+body["commit_id"])
				mu.Unlock()
				return githubtest.JSONResponse(req, http.StatusCreated, "{}"), nil
			})
			if mode == "cli" {
				require.NoError(
					t,
					actions.Execute(&cli.CLI{Approve: true}, []github.PullRequest{first, second}),
				)
			} else {
				result, ok := approveTargetsCmd(actions, []targetPR{{pr: first}, {pr: second}}, nil)().(batchActionMsg)
				require.True(t, ok)
				require.Zero(t, result.failed)
			}
			require.ElementsMatch(
				t,
				[]string{"/repos/owner/repo/pulls/1@one", "/repos/owner/repo/pulls/2@two"},
				sent,
			)
		})
	}
}

func TestApproveMergeKeepsSelectedRevision(t *testing.T) {
	for _, mode := range []string{"list", "cli"} {
		for _, tc := range []struct {
			name, selected, after string
			approveStatus         int
			wantMerge             bool
		}{
			{"selected matched", "one", "one", http.StatusCreated, true},
			{"unchanged after resolving", "", "one", http.StatusCreated, true},
			{"changed after resolving", "", "two", http.StatusCreated, false},
			{"approval refused", "one", "one", http.StatusForbidden, false},
		} {
			t.Run(mode+"/"+tc.name, func(t *testing.T) {
				pr := prtest.PR(1)
				pr.HeadSHA = tc.selected
				var approvals, merges []string
				actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
					switch req.Method {
					case http.MethodGet:
						current := "one"
						if len(approvals) > 0 {
							current = tc.after
						}
						return githubtest.JSONResponse(
							req,
							http.StatusOK,
							fmt.Sprintf(`{"head":{"sha":%q}}`, current),
						), nil
					case http.MethodPost, http.MethodPut:
						var body map[string]string
						if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
							return nil, err
						}
						if req.Method == http.MethodPost {
							approvals = append(approvals, body["commit_id"])
							return githubtest.JSONResponse(req, tc.approveStatus, "{}"), nil
						}
						merges = append(merges, body["sha"])
						return githubtest.JSONResponse(req, http.StatusOK, "{}"), nil
					default:
						return nil, fmt.Errorf("unexpected method %s", req.Method)
					}
				})
				var err error
				if mode == "cli" {
					err = actions.Execute(
						&cli.CLI{Approve: true, Merge: new(true)},
						[]github.PullRequest{pr},
					)
				} else {
					_, _, err = approveAndMerge(actions, pr, nil)
				}
				require.Equal(t, []string{"one"}, approvals)
				if tc.wantMerge {
					require.Equal(t, []string{"one"}, merges)
					require.NoError(t, err)
				} else {
					require.Empty(t, merges)
					require.Error(t, err)
				}
			})
		}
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
				actions.gql, err = api.NewGraphQLClient(githubtest.ClientOptions(transport))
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
