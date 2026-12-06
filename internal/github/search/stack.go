package search

import (
	"fmt"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/github"
)

// hydrateStackMetadata supplies the cheap branch/stack fields REST search lacks.
// GraphQL search already returns these, so the normal list path needs no extra call.
func hydrateStackMetadata(gql *api.GraphQLClient, prs []github.PullRequest) error {
	var missing []int
	for i, pr := range prs {
		if pr.HeadRefName == "" && pr.NodeID != "" {
			missing = append(missing, i)
		}
	}
	for start := 0; start < len(missing); start += hydrateChunkSize {
		chunk := missing[start:min(start+hydrateChunkSize, len(missing))]
		ids := make([]string, len(chunk))
		for i, idx := range chunk {
			ids[i] = prs[idx].NodeID
		}
		var result struct {
			Nodes []graphQLSearchPRNode `json:"nodes"`
		}
		if err := gql.Do(`query StackMetadata($ids: [ID!]!) {
			nodes(ids: $ids) { ... on PullRequest {
				id headRefName baseRefName headRepository { name nameWithOwner }
				stack { id baseRefName } stackEntry { position }
			} }
		}`, map[string]any{"ids": ids}, &result); err != nil {
			return fmt.Errorf("querying stack metadata: %w", err)
		}
		byID := make(map[string]graphQLSearchPRNode, len(result.Nodes))
		for _, node := range result.Nodes {
			byID[node.ID] = node
		}
		for _, idx := range chunk {
			if node, ok := byID[prs[idx].NodeID]; ok {
				prs[idx].HeadRefName = node.HeadRefName
				prs[idx].BaseRefName = node.BaseRefName
				if node.HeadRepository != nil {
					prs[idx].HeadRepoNWO = node.HeadRepository.NameWithOwner
				}
				prs[idx].Stack = node.Stack
				if node.StackEntry != nil {
					prs[idx].StackPosition = node.StackEntry.Position
				}
			}
		}
	}
	return nil
}
