package search

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/constant"
)

// FetchCheckSuitePages loads the remaining check suites for commits. It pages
// by commit ID so a push cannot splice suites from two different heads. Each
// round batches all heads that still need more suites to determine CI.
func FetchCheckSuitePages(gql *api.GraphQLClient, commits []*CheckStatusCommit) error {
	for len(commits) > 0 {
		var pending []*CheckStatusCommit
		var defs, roots []string
		vars := make(map[string]any)
		for _, commit := range commits {
			page := commit.CheckSuites.PageInfo
			if !page.HasNextPage {
				continue
			}
			switch commit.CIState() {
			case constant.ValueCIFailure, constant.ValueCIError:
				continue // More suites cannot change a known failure.
			}
			if commit.ID == "" || page.EndCursor == nil || *page.EndCursor == "" {
				return errors.New("missing commit or cursor for next check suites page")
			}
			n := len(pending)
			pending = append(pending, commit)
			defs = append(defs, fmt.Sprintf("$id%d:ID!,$after%d:String!", n, n))
			roots = append(
				roots,
				fmt.Sprintf(
					"c%d:node(id:$id%d){... on Commit{checkSuites(first:100,after:$after%d){totalCount pageInfo{hasNextPage endCursor} nodes{conclusion checkRuns(first:1){totalCount}}}}}",
					n,
					n,
					n,
				),
			)
			vars[fmt.Sprintf("id%d", n)] = commit.ID
			vars[fmt.Sprintf("after%d", n)] = *page.EndCursor
		}
		if len(pending) == 0 {
			return nil
		}

		query := "query CheckSuitePages(" + strings.Join(
			defs,
			",",
		) + "){" + strings.Join(
			roots,
			" ",
		) + "}"
		var result map[string]*struct {
			CheckSuites *listCheckSuites `json:"checkSuites"`
		}
		err := gql.Do(query, vars, &result)
		denied := DeniedCheckSuites(err)
		if err != nil && len(denied) == 0 {
			return fmt.Errorf("querying check suites: %w", err)
		}
		for i, commit := range pending {
			alias := fmt.Sprintf("c%d", i)
			node := result[alias]
			if node == nil {
				return fmt.Errorf("missing commit %s in check suites response", commit.ID)
			}
			suites := &commit.CheckSuites
			next := node.CheckSuites
			if next == nil {
				if !denied[alias] {
					return fmt.Errorf("missing check suites for commit %s", commit.ID)
				}
				suites.remainingUnreadable = true
				suites.PageInfo = DetailPageInfo{}
				continue
			}
			if next.PageInfo.HasNextPage &&
				(next.PageInfo.EndCursor == nil || *next.PageInfo.EndCursor == *suites.PageInfo.EndCursor) {
				return fmt.Errorf("check suites cursor did not advance for commit %s", commit.ID)
			}
			suites.Nodes = append(suites.Nodes, next.Nodes...)
			suites.TotalCount = next.TotalCount
			suites.PageInfo = next.PageInfo
		}
		commits = pending
	}
	return nil
}

// DeniedCheckSuites returns the suites GitHub refused to show. An inaccessible
// suite can be null even when GitHub returns the rest of the response. Other errors must propagate so incomplete results are not cached.
func DeniedCheckSuites(err error) map[string]bool {
	partial, ok := errors.AsType[*api.GraphQLError](err)
	if !ok {
		return nil
	}
	denied := make(map[string]bool)
	for _, item := range partial.Errors {
		if item.Type != "FORBIDDEN" || !pathInCIRollup(item.Path) {
			return nil
		}
		alias, ok := item.Path[0].(string)
		if !ok {
			return nil
		}
		denied[alias] = true
	}
	return denied
}
