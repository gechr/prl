package action_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/search"
	"github.com/stretchr/testify/require"
)

func TestPaginatedCheckSuites(t *testing.T) {
	const pass = `{"conclusion":"SUCCESS","checkRuns":{"totalCount":1}}`
	passes := strings.Repeat(pass+",", 49) + pass
	firstPage := fmt.Sprintf(
		`{"id":"request","state":"OPEN","updatedAt":"2026-01-01T00:00:00Z","headRefOid":"first-head","mergeStateStatus":"CLEAN","commits":{"nodes":[{"commit":{"id":"first-commit","statusCheckRollup":{"state":"SUCCESS","contexts":{"totalCount":50}},"checkSuites":{"totalCount":51,"pageInfo":{"hasNextPage":true,"endCursor":"page-one"},"nodes":[%s]}}}]}}`,
		passes,
	)

	for _, tc := range []struct {
		name      string
		lastSuite string
		want      github.MergeStatus
	}{
		{"startup failure", `{"conclusion":"STARTUP_FAILURE","checkRuns":{"totalCount":0}}`, github.MergeStatusCIError},
		{"all green", pass, github.MergeStatusReady},
		{"unreadable suite", "null", github.MergeStatusReady},
	} {
		for _, view := range []string{"list", "events", "detail"} {
			t.Run(tc.name+"/"+view, func(t *testing.T) {
				calls := 0
				gql, err := api.NewGraphQLClient(api.ClientOptions{
					Host:      github.Host,
					AuthToken: t.Name(),
					Transport: githubtest.RoundTripFunc(
						func(req *http.Request) (*http.Response, error) {
							calls++
							body := githubtest.DecodeGraphQLBody(
								t,
								githubtest.ReadBody(t, req.Body),
							)
							switch calls {
							case 1:
								if view == "detail" {
									return githubtest.JSONResponse(
										req,
										http.StatusOK,
										`{"data":{"node":`+firstPage+`}}`,
									), nil
								}
								return githubtest.JSONResponse(
									req,
									http.StatusOK,
									`{"data":{"mergeNodes":[`+firstPage+`]}}`,
								), nil
							case 2:
								// The PR may already point at a new head. The cursor belongs
								// to the immutable commit returned by the first response.
								require.Equal(
									t,
									map[string]any{"id0": "first-commit", "after0": "page-one"},
									body.Variables,
								)
								require.Equal(
									t,
									"query CheckSuitePages($id0:ID!,$after0:String!){c0:node(id:$id0){... on Commit{checkSuites(first:100,after:$after0){totalCount pageInfo{hasNextPage endCursor} nodes{conclusion checkRuns(first:1){totalCount}}}}}}",
									body.Query,
								)
								resp := `{"data":{"c0":{"checkSuites":{"totalCount":51,"nodes":[` + tc.lastSuite + `]}}}`
								if tc.lastSuite == "null" {
									resp += `,"errors":[{"type":"FORBIDDEN","path":["c0","checkSuites","nodes",0]}]`
								}
								return githubtest.JSONResponse(req, http.StatusOK, resp+"}"), nil
							default:
								return nil, githubtest.ErrUnexpectedGraphQLCall
							}
						},
					),
				})
				require.NoError(t, err)
				var status github.MergeStatus
				if view == "detail" {
					detail, detailErr := (&action.Runner{GQL: gql}).FetchPRDetailFirstPage(
						"request",
					)
					require.NoError(t, detailErr)
					status = detail.MergeStatus
				} else {
					prs := []github.PullRequest{{NodeID: "request", State: constant.ValueOpen}}
					req := search.MetadataRequest{MergeStatus: true}
					if view == "events" {
						err = search.RefreshEventFields(
							gql,
							prs,
							event.Changes{github.MakePRKey(prs[0]): event.ScopeStatus},
							req,
						)
					} else {
						_, err = search.HydrateMetadata(gql, prs, req)
					}
					require.NoError(t, err)
					status = prs[0].MergeStatus
				}
				require.Equal(t, tc.want, status)
				require.Equal(t, 2, calls)
			})
		}
	}
}
