package search

import (
	"errors"
	"slices"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/github"
)

func refineConversationBlocks(gql *api.GraphQLClient, prs []github.PullRequest) {
	var ids []string
	for _, pr := range prs {
		if pr.MergeStatus == github.MergeStatusApprovedBlocked && !pr.IsDraft && pr.NodeID != "" {
			ids = append(ids, pr.NodeID)
		}
	}
	blocked := ConversationBlocks(gql, ids)
	for i := range prs {
		if prs[i].MergeStatus == github.MergeStatusApprovedBlocked &&
			slices.Contains(blocked, prs[i].NodeID) {
			prs[i].MergeStatus = github.MergeStatusConversations
		}
	}
}

// ConversationBlocks identifies approved, blocked PRs with an open review
// thread and a base branch that requires its resolution. Both queries read
// metadata only. They never need review comment bodies.
func ConversationBlocks(gql *api.GraphQLClient, ids []string) []string {
	open := matchingPages(gql, ids, `query OpenReviewThreads($prIDs:[ID!]!,$cursor:String){
		nodes(ids:$prIDs){... on PullRequest{id reviewThreads(first:100,after:$cursor){
			nodes{isResolved} pageInfo{hasNextPage endCursor}
		}}}
	}`, func(node conversationNode) (bool, graphQLPageInfo) {
		return slices.ContainsFunc(
			node.ReviewThreads.Nodes,
			func(thread *struct{ IsResolved bool }) bool {
				return thread != nil && !thread.IsResolved
			},
		), node.ReviewThreads.PageInfo
	})

	return matchingPages(gql, open, `query ConversationRules($prIDs:[ID!]!,$cursor:String){
		nodes(ids:$prIDs){... on PullRequest{id baseRef{
			refUpdateRule{requiresConversationResolution}
			rules(first:100,after:$cursor){nodes{type parameters{... on PullRequestParameters{
				requiredReviewThreadResolution
			}}} pageInfo{hasNextPage endCursor}}
		}}}
	}`, func(node conversationNode) (bool, graphQLPageInfo) {
		base := node.BaseRef
		return base.RefUpdateRule.RequiresConversationResolution ||
			slices.ContainsFunc(base.Rules.Nodes, func(r conversationRule) bool {
				return r.Type == "REQUIRED_REVIEW_THREAD_RESOLUTION" ||
					r.Parameters.RequiredReviewThreadResolution
			}), base.Rules.PageInfo
	})
}

type conversationRule struct {
	Type       string
	Parameters struct{ RequiredReviewThreadResolution bool }
}

type conversationNode struct {
	ID            string
	ReviewThreads struct {
		Nodes    []*struct{ IsResolved bool }
		PageInfo graphQLPageInfo
	}
	BaseRef struct {
		RefUpdateRule struct{ RequiresConversationResolution bool }
		Rules         struct {
			Nodes    []conversationRule
			PageInfo graphQLPageInfo
		}
	}
}

// Read the first page for the batch together. Only connections that have no
// match yet need their own next page. If access is limited, the PR keeps its
// known blocked status unless the available data confirms the reason.
func matchingPages(
	gql *api.GraphQLClient,
	ids []string,
	query string,
	match func(conversationNode) (bool, graphQLPageInfo),
) []string {
	type page struct {
		ids   []string
		after *string
	}
	var matches []string
	if len(ids) == 0 {
		return matches
	}
	pages := []page{{ids: ids}}
	for len(pages) > 0 {
		p := pages[0]
		pages = pages[1:]
		var result struct{ Nodes []conversationNode }
		err := gql.Do(query, map[string]any{"prIDs": p.ids, "cursor": p.after}, &result)
		if err != nil {
			clog.Debug().Msg("Conversation blocker lookup incomplete")
			if _, partial := errors.AsType[*api.GraphQLError](err); !partial {
				continue
			}
		}
		for _, node := range result.Nodes {
			if node.ID == "" {
				continue
			}
			found, info := match(node)
			if found {
				matches = append(matches, node.ID)
			} else if info.HasNextPage && info.EndCursor != "" && (p.after == nil || info.EndCursor != *p.after) {
				pages = append(pages, page{ids: []string{node.ID}, after: &info.EndCursor})
			}
		}
	}
	return matches
}
