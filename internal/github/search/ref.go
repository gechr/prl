package search

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/github"
)

const (
	// prRefBatchSize caps how many pull requests one GraphQL request fetches.
	prRefBatchSize = 50
	// prRefVars is the number of GraphQL variables per pull request
	// (owner, repo and number).
	prRefVars = 3
)

// prFieldsFragment selects the same fields as the GraphQL search query so
// fetched pull requests go through the same conversion and enrichment.
const prFieldsFragment = `fragment prFields on PullRequest {
	id
	number
	title
	url
	state
	isDraft
	createdAt
	updatedAt
	mergedAt
	headRefOid
	headRefName
	baseRefName
	headRepository { name nameWithOwner }
	stack { id baseRefName }
	stackEntry { position }
	autoMergeRequest { enabledAt }
	author { login }
	repository { name nameWithOwner }
	labels(first: 100) { nodes { name } }
}`

// FetchPRsByRef fetches the given pull requests directly, bypassing search.
func FetchPRsByRef(gql *api.GraphQLClient, refs []github.Ref) ([]github.PullRequest, error) {
	prs := make([]github.PullRequest, 0, len(refs))
	for start := 0; start < len(refs); start += prRefBatchSize {
		batch := refs[start:min(start+prRefBatchSize, len(refs))]
		fetched, err := fetchPRRefBatch(gql, batch)
		if err != nil {
			return nil, err
		}
		prs = append(prs, fetched...)
	}
	clog.Debug().Int("results", len(prs)).Msg("Fetched pull requests by reference")
	return prs, nil
}

func fetchPRRefBatch(gql *api.GraphQLClient, refs []github.Ref) ([]github.PullRequest, error) {
	var params, fields strings.Builder
	vars := make(map[string]any, len(refs)*prRefVars)
	for i, ref := range refs {
		fmt.Fprintf(&params, "$o%d: String!, $r%d: String!, $n%d: Int!, ", i, i, i)
		fmt.Fprintf(
			&fields,
			"pr%d: repository(owner: $o%d, name: $r%d) { pullRequest(number: $n%d) { ...prFields } }\n",
			i,
			i,
			i,
			i,
		)
		vars["o"+strconv.Itoa(i)] = ref.Owner
		vars["r"+strconv.Itoa(i)] = ref.Repo
		vars["n"+strconv.Itoa(i)] = ref.Number
	}
	query := "query PullRequestsByRef(" + strings.TrimSuffix(params.String(), ", ") + ") {\n" +
		fields.String() + "}\n" + prFieldsFragment

	var resp map[string]*struct {
		PullRequest *graphQLSearchPRNode `json:"pullRequest"`
	}
	if err := gql.Do(query, vars, &resp); err != nil {
		return nil, fmt.Errorf("fetching pull requests: %w", err)
	}

	prs := make([]github.PullRequest, 0, len(refs))
	for i, ref := range refs {
		repo := resp["pr"+strconv.Itoa(i)]
		if repo == nil || repo.PullRequest == nil {
			return nil, fmt.Errorf("pull request not found: %s", ref)
		}
		pr := toPullRequestGraphQL(*repo.PullRequest)
		if key := ref.String(); !strings.EqualFold(key, string(github.MakePRKey(pr))) {
			pr.RequestedRef = key
		}
		prs = append(prs, pr)
	}
	return prs, nil
}
