package search //nolint:testpackage // exercises list metadata hydration

import (
	"net/http"
	"strings"
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

func TestHydrateConversationBlockers(t *testing.T) {
	ids := []string{"classic", "ruleset", "optional", "resolved"}
	var prs []github.PullRequest
	for _, id := range ids {
		prs = append(prs, github.PullRequest{NodeID: id, State: constant.ValueOpen})
	}
	gql, err := api.NewGraphQLClient(
		githubtest.ClientOptions(func(req *http.Request) (*http.Response, error) {
			call := githubtest.DecodeGraphQLBody(t, githubtest.ReadBody(t, req.Body))
			var body string
			switch {
			case strings.Contains(call.Query, "query ListMetadata"):
				var nodes []string
				for _, id := range ids {
					nodes = append(
						nodes,
						`{"id":"`+id+`","mergeStateStatus":"BLOCKED","reviewDecision":"APPROVED","commits":{"nodes":[{"commit":{"statusCheckRollup":{"state":"SUCCESS","contexts":{"totalCount":1}}}}]}}`,
					)
				}
				body = `{"data":{"mergeNodes":[` + strings.Join(nodes, ",") + `]}}`
			case strings.Contains(call.Query, "query OpenReviewThreads") && call.Variables["cursor"] == nil:
				body = `{"data":{"nodes":[
				{"id":"classic","reviewThreads":{"nodes":[{"isResolved":false}]}},
				{"id":"ruleset","reviewThreads":{"nodes":[{"isResolved":true}],"pageInfo":{"hasNextPage":true,"endCursor":"threads"}}},
				{"id":"optional","reviewThreads":{"nodes":[{"isResolved":false}]}},
				{"id":"resolved","reviewThreads":{"nodes":[{"isResolved":true}]}}
			]}}`
			case strings.Contains(call.Query, "query OpenReviewThreads"):
				require.Equal(t, []any{"ruleset"}, call.Variables["prIDs"])
				require.Equal(t, "threads", call.Variables["cursor"])
				body = `{"data":{"nodes":[{"id":"ruleset","reviewThreads":{"nodes":[{"isResolved":false}]}}]}}`
			case strings.Contains(call.Query, "query ConversationRules") && call.Variables["cursor"] == nil:
				require.ElementsMatch(
					t,
					[]any{"classic", "optional", "ruleset"},
					call.Variables["prIDs"],
				)
				body = `{"data":{"nodes":[
				{"id":"classic","baseRef":{"refUpdateRule":{"requiresConversationResolution":true}}},
				{"id":"optional","baseRef":{"rules":{"nodes":[{"type":"PULL_REQUEST","parameters":{"requiredReviewThreadResolution":false}}]}}},
				{"id":"ruleset","baseRef":{"rules":{"pageInfo":{"hasNextPage":true,"endCursor":"rules"}}}}
			]}}`
			case strings.Contains(call.Query, "query ConversationRules"):
				require.Equal(t, []any{"ruleset"}, call.Variables["prIDs"])
				require.Equal(t, "rules", call.Variables["cursor"])
				body = `{"data":{"nodes":[{"id":"ruleset","baseRef":{"rules":{"nodes":[{"type":"PULL_REQUEST","parameters":{"requiredReviewThreadResolution":true}}]}}}]}}`
			default:
				return nil, githubtest.ErrUnexpectedGraphQLCall
			}
			return githubtest.JSONResponse(req, http.StatusOK, body), nil
		}),
	)
	require.NoError(t, err)
	_, err = HydrateMetadata(gql, prs, MetadataRequest{MergeStatus: true})
	require.NoError(t, err)
	for _, pr := range prs {
		require.True(t, github.MatchesCI(pr, github.CISuccess))
		require.Equal(t, constant.ReviewFilterApproved, github.ReviewStatus(pr))
		if pr.NodeID == "classic" || pr.NodeID == "ruleset" {
			require.Equal(t, github.MergeStatusConversations, pr.MergeStatus)
			require.Equal(t, constant.ValueUnresolvedConversations, github.MergeReason(pr))
		} else {
			require.Equal(t, github.MergeStatusApprovedBlocked, pr.MergeStatus)
			require.Equal(t, constant.ValueBlocked, github.MergeReason(pr))
		}
	}
	require.Empty(t, filterReady(prs))
}
