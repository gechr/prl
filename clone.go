package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xhuman "github.com/gechr/x/human"
	xos "github.com/gechr/x/os"
	xslices "github.com/gechr/x/slices"
)

// cloneTarget represents a repository to clone with an optional branch.
type cloneTarget struct {
	NameWithOwner string
	Branch        string // non-empty when exactly one PR exists for this repo
	Number        int    // PR number when exactly one PR exists for this repo
}

// cloneRepos clones unique repositories from the given PRs in parallel.
// It uses the SSH remote format (git@github.com:owner/repo) and the VCS
// configured via PRL_VCS (default: git).
// When a repo has exactly one PR, the PR's head branch is checked out via --branch.
func cloneRepos(clients *github.Clients, prs []github.PullRequest, vcs string) error {
	ctx := context.Background()
	gql, err := clients.GraphQL()
	if err != nil {
		clog.Debug().Err(err).Msg("Skipping GraphQL branch resolution")
	}

	targets := buildCloneTargets(clients.REST, gql, prs)
	if len(targets) == 0 {
		return nil
	}

	// If all repos share the same owner, omit it from display names.
	displayName := func(nwo string) string { return nwo }
	if prefix := commonOwnerPrefix(targets); prefix != "" {
		displayName = func(nwo string) string { return strings.TrimPrefix(nwo, prefix) }
	}

	// prLink returns the clog key, URL, and display label for a target.
	// Single-PR targets render as pr=repo#123 linking to the PR;
	// multi-PR targets render as repo=repo linking to the repo.
	prLink := func(t cloneTarget) (string, string, string) {
		repoURL := "https://github.com/" + t.NameWithOwner
		name := displayName(t.NameWithOwner)
		if t.Number > 0 {
			return "pr", fmt.Sprintf(
					"%s/pull/%d",
					repoURL,
					t.Number,
				), fmt.Sprintf(
					"%s#%d",
					name,
					t.Number,
				)
		}
		return constant.ValueRepo, repoURL, name
	}

	useJJ := strings.EqualFold(vcs, constant.VCSJJ)

	// First pass: determine which targets will actually be cloned (skip existing).
	var toClone []cloneTarget
	for _, t := range targets {
		dir := cloneDir(t)
		if ok, _ := xos.Exists(dir); ok {
			key, url, label := prLink(t)
			clog.Warn().
				Link(key, url, label).
				Msg("Skipping (already exists)")
			continue
		}
		toClone = append(toClone, t)
	}

	total := len(toClone)

	var wg sync.WaitGroup
	var mu sync.Mutex
	var failed []string
	var cloned atomic.Int32

	// Limit concurrent clones to avoid overwhelming the network/system.
	sem := make(chan struct{}, constant.MaxConcurrency)

	for _, t := range toClone {
		key, url, label := prLink(t)
		ev := clog.Info().Link(key, url, label)
		if t.Branch != "" {
			branchURL := "https://github.com/" + t.NameWithOwner + "/tree/" + t.Branch
			ev = ev.Link("branch", branchURL, t.Branch)
		}
		ev.Msg("Cloning")

		wg.Add(1)
		go func(target cloneTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			// SSH-only: uses git@github.com:owner/repo format.
			remote := "git@github.com:" + target.NameWithOwner
			if err := runClone(ctx, remote, target.Branch, cloneDir(target), useJJ); err != nil {
				mu.Lock()
				failed = append(failed, target.NameWithOwner)
				mu.Unlock()
			}
			n := cloned.Add(1)
			key, url, label := prLink(target)
			clog.Success().
				Link(key, url, label).
				Str("progress", fmt.Sprintf("%d/%d", n, total)).
				Msg("Cloned")
		}(t)
	}
	wg.Wait()

	if len(failed) > 0 {
		if total == 1 {
			return fmt.Errorf("clone failed")
		}
		return fmt.Errorf("%d of %d clones failed (%s)",
			len(failed), total, strings.Join(failed, ", "))
	}

	if total > 0 {
		clog.Success().
			Int("count", total).
			Msgf("All %s cloned", xhuman.Plural(total, "repository", "repositories"))
	}
	return nil
}

// cloneDir returns the local directory name for a clone target.
// When the target has a PR number (single-PR repo), the format is "repo#123".
// Otherwise it falls back to just the repo name.
func cloneDir(t cloneTarget) string {
	repo := filepath.Base(t.NameWithOwner)
	if t.Number > 0 {
		return fmt.Sprintf("%s#%d", repo, t.Number)
	}
	return repo
}

// runClone executes the clone command for a single repository.
func runClone(ctx context.Context, remote, branch, dir string, useJJ bool) error {
	var args []string
	if useJJ {
		args = append(args, "git", "clone", "--quiet")
	} else {
		args = append(args, "clone", "--quiet")
	}
	if branch != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, remote, dir)

	bin := "git"
	if useJJ {
		bin = "jj"
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func fetchHeadBranchesGraphQL(
	gql *api.GraphQLClient,
	prs []github.PullRequest,
) (map[string]string, error) {
	if gql == nil || len(prs) == 0 {
		return map[string]string{}, nil
	}

	ids := make([]string, 0, len(prs))
	repoByID := make(map[string]string, len(prs))
	missingIDs := make([]github.PullRequest, 0, len(prs))
	for _, pr := range prs {
		if pr.NodeID == "" {
			missingIDs = append(missingIDs, pr)
			continue
		}
		ids = append(ids, pr.NodeID)
		repoByID[pr.NodeID] = pr.Repository.NameWithOwner
	}

	branches := make(map[string]string, len(prs))

	if len(ids) > 0 {
		var result struct {
			Nodes []struct {
				ID          string `json:"id"`
				HeadRefName string `json:"headRefName"`
			} `json:"nodes"`
		}

		if err := gql.Do(
			`query HeadRefNames($ids: [ID!]!) {
				nodes(ids: $ids) {
					... on PullRequest {
						id
						headRefName
					}
				}
			}`,
			map[string]any{constant.KeyIDs: ids},
			&result,
		); err != nil {
			return nil, fmt.Errorf("querying head branch names by node id: %w", err)
		}

		for _, node := range result.Nodes {
			nwo := repoByID[node.ID]
			if nwo == "" {
				continue
			}
			branches[nwo] = node.HeadRefName
		}
	}

	if len(missingIDs) == 0 {
		return branches, nil
	}

	fallbackBranches, err := fetchHeadBranchesGraphQLByRepoNumber(gql, missingIDs)
	if err != nil {
		return nil, err
	}
	maps.Copy(branches, fallbackBranches)
	return branches, nil
}

func fetchHeadBranchesGraphQLByRepoNumber(
	gql *api.GraphQLClient,
	prs []github.PullRequest,
) (map[string]string, error) {
	if len(prs) == 0 {
		return map[string]string{}, nil
	}

	type repoGroup struct {
		alias string
		nwo   string
		prs   []github.PullRequest
	}

	grouped := make(map[string]*repoGroup)
	var order []string
	for _, pr := range prs {
		nwo := pr.Repository.NameWithOwner
		group := grouped[nwo]
		if group == nil {
			group = &repoGroup{
				alias: fmt.Sprintf("_repo_%d", len(order)),
				nwo:   nwo,
			}
			grouped[nwo] = group
			order = append(order, nwo)
		}
		group.prs = append(group.prs, pr)
	}

	var query strings.Builder
	query.WriteString("query {")
	prAliases := make(map[string]string, len(prs))
	for _, nwo := range order {
		group := grouped[nwo]
		owner, repo, ok := strings.Cut(group.nwo, "/")
		if !ok {
			continue
		}

		fmt.Fprintf(&query, "%s: repository(owner: %q, name: %q) {", group.alias, owner, repo)
		for i, pr := range group.prs {
			prAlias := fmt.Sprintf("_pr_%d_%d", len(prAliases), i)
			prAliases[group.alias+"."+prAlias] = group.nwo
			fmt.Fprintf(&query, "%s: pullRequest(number: %d) { headRefName }", prAlias, pr.Number)
		}
		query.WriteString("}")
	}
	query.WriteString("}")

	var result map[string]json.RawMessage
	if err := gql.Do(query.String(), nil, &result); err != nil {
		return nil, fmt.Errorf("querying head branch names by repo and number: %w", err)
	}

	branches := make(map[string]string, len(prs))
	for _, nwo := range order {
		group := grouped[nwo]
		repoRaw := result[group.alias]
		if len(repoRaw) == 0 || string(repoRaw) == "null" {
			continue
		}

		var repoData map[string]json.RawMessage
		if err := json.Unmarshal(repoRaw, &repoData); err != nil {
			return nil, fmt.Errorf("decoding head branch names for %s: %w", group.nwo, err)
		}

		for key, raw := range repoData {
			if len(raw) == 0 || string(raw) == "null" {
				continue
			}

			var prData struct {
				HeadRefName string `json:"headRefName"`
			}
			if err := json.Unmarshal(raw, &prData); err != nil {
				return nil, fmt.Errorf(
					"decoding head branch name for %s.%s: %w",
					group.nwo,
					key,
					err,
				)
			}
			if prData.HeadRefName != "" {
				branches[group.nwo] = prData.HeadRefName
				break
			}
		}
	}
	return branches, nil
}

func fetchMissingHeadBranchesREST(
	rest *api.RESTClient,
	prs []github.PullRequest,
	branches map[string]string,
) {
	type branchResult struct {
		nwo    string
		branch string
	}

	var missing []github.PullRequest
	for _, pr := range prs {
		if branches[pr.Repository.NameWithOwner] == "" {
			missing = append(missing, pr)
		}
	}
	if len(missing) == 0 {
		return
	}

	var wg sync.WaitGroup
	results := make(chan branchResult, len(missing))

	for _, pr := range missing {
		wg.Add(1)
		go func(pr github.PullRequest) {
			defer wg.Done()
			results <- branchResult{
				nwo:    pr.Repository.NameWithOwner,
				branch: fetchHeadBranch(rest, pr.Repository.NameWithOwner, pr.Number),
			}
		}(pr)
	}

	wg.Wait()
	close(results)

	for result := range results {
		branches[result.nwo] = result.branch
	}
}

// buildCloneTargets groups PRs by repo and resolves branch names for single-PR repos.
func buildCloneTargets(
	rest *api.RESTClient,
	gql *api.GraphQLClient,
	prs []github.PullRequest,
) []cloneTarget {
	// Group PRs by NameWithOwner
	grouped := make(map[string][]github.PullRequest)
	var order []string
	for _, pr := range prs {
		nwo := pr.Repository.NameWithOwner
		if _, ok := grouped[nwo]; !ok {
			order = append(order, nwo)
		}
		grouped[nwo] = append(grouped[nwo], pr)
	}
	xslices.SortNatural(order)

	singlePRs := make([]github.PullRequest, 0, len(order))
	for _, nwo := range order {
		repoPRs := grouped[nwo]
		if len(repoPRs) == 1 {
			singlePRs = append(singlePRs, repoPRs[0])
		}
	}

	branches := make(map[string]string, len(singlePRs))
	if gql != nil {
		resolved, err := fetchHeadBranchesGraphQL(gql, singlePRs)
		if err != nil {
			clog.Debug().Err(err).Msg("Failed to fetch head branches via GraphQL")
		} else {
			branches = resolved
		}
	}

	fetchMissingHeadBranchesREST(rest, singlePRs, branches)

	targets := make([]cloneTarget, 0, len(order))
	for _, nwo := range order {
		t := cloneTarget{
			NameWithOwner: nwo,
			Branch:        branches[nwo],
		}
		if repoPRs := grouped[nwo]; len(repoPRs) == 1 {
			t.Number = repoPRs[0].Number
		}
		targets = append(targets, t)
	}
	return targets
}

// commonOwnerPrefix returns "owner/" if all targets share the same owner, otherwise "".
func commonOwnerPrefix(targets []cloneTarget) string {
	if len(targets) == 0 {
		return ""
	}
	owner, _, _ := strings.Cut(targets[0].NameWithOwner, "/")
	prefix := owner + "/"
	for _, t := range targets[1:] {
		if !strings.HasPrefix(t.NameWithOwner, prefix) {
			return ""
		}
	}
	return prefix
}

// fetchHeadBranch fetches the head branch name for a PR via the GitHub REST API.
func fetchHeadBranch(rest *api.RESTClient, nwo string, number int) string {
	var pr struct {
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
	}
	path := fmt.Sprintf("repos/%s/pulls/%d", nwo, number)
	if err := rest.Get(path, &pr); err != nil {
		return ""
	}
	return pr.Head.Ref
}
