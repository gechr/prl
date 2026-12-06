package search

import (
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
)

type Loader struct {
	REST    *api.RESTClient                    `json:"-"`
	GraphQL func() (*api.GraphQLClient, error) `json:"-"`
	Cache   *MetadataCache                     `json:"-"`
	Policy  *RefreshPolicy                     `json:"-"`
	Browse  bool                               `json:"-"` // TUI rows need viewer approval and keep CI filtering local.
}

func (l Loader) Load(cli *cli.CLI, params *Params) (Result, error) {
	needStatus := l.Browse || NeedsMergeStatus(cli)
	prs, err := executeListSearch(l.REST, l.GraphQL, params, needStatus)
	if err != nil {
		return Result{}, err
	}
	result := Result{RawFetched: len(prs)}
	prs, err = applyFilters(cli, prs)
	if err != nil || len(prs) == 0 {
		return result, err
	}
	result.Matched = true

	closed, err := l.timelineLogins(cli.ClosedBy.Values)
	if err != nil {
		return result, err
	}
	merged, err := l.timelineLogins(cli.MergedBy.Values)
	if err != nil {
		return result, err
	}
	req := MetadataRequest{
		MergeStatus:    needStatus,
		ViewerApproval: l.Browse || cli.ReviewSelfRequired(),
		Automerge: !l.Browse && (cli.Merge != nil || !cli.Quick && cli.Send) &&
			!allAutomergeLoaded(prs),
		timelineClosed: len(closed) > 0,
		timelineMerged: len(merged) > 0,
	}
	prs, err = l.enrich(cli, prs, req, closed, merged)
	if err != nil {
		return result, err
	}
	if cli.Quick && !needStatus {
		for i := range prs {
			if prs[i].State == constant.ValueOpen {
				prs[i].MergeStatus = github.MergeStatusBlocked
			}
		}
	}
	if cli.PRState() == github.StateReady {
		prs = filterReady(prs)
	}
	if ci := cli.CIFilter(); !l.Browse && ci.Active() {
		prs = filterByCI(prs, ci)
	}
	result.PRs = prs
	return result, nil
}

func (l Loader) timelineLogins(values []string) (map[string]bool, error) {
	logins, err := resolveTimelineLogins(l.REST, values)
	if err != nil && l.Browse {
		clog.Debug().Err(err).Msg("timeline filters failed")
		return map[string]bool{}, nil
	}
	return logins, err
}

func (l Loader) enrich(
	cli *cli.CLI,
	prs []github.PullRequest,
	req MetadataRequest,
	closed, merged map[string]bool,
) ([]github.PullRequest, error) {
	stacks := l.Browse || cli.IsInteractive()
	if !stacks && req == (MetadataRequest{}) {
		return prs, nil
	}

	gql, err := l.GraphQL()
	var actors TimelineActors
	if err == nil {
		if stacks {
			if stackErr := hydrateStackMetadata(gql, prs); stackErr != nil {
				clog.Debug().Err(stackErr).Msg("skipping stack metadata hydration")
			}
		}
		actors, err = hydrateListMetadataForRefresh(gql, prs, req, l.Cache, l.Policy)
	}
	if err != nil {
		if !l.Browse &&
			(cli.Merge != nil || req.timelineClosed || req.timelineMerged || req.ViewerApproval) {
			return nil, err
		}
		clog.Debug().Err(err).Msg("skipping list metadata hydration")
		return prs, nil
	}
	if !l.Browse && cli.Merge != nil {
		prs = filterByAutomergeState(prs, !*cli.Merge)
	}
	if req.timelineClosed || req.timelineMerged {
		prs = filterByTimelineActorsLoaded(prs, closed, merged, actors)
	}
	if cli.ReviewSelfRequired() {
		prs = filterByViewerApproval(prs)
	}
	return prs, nil
}

type Result struct {
	PRs        []github.PullRequest `json:"-"`
	RawFetched int                  `json:"-"` // before local filters, for the GitHub search cap
	Matched    bool                 `json:"-"` // before enrichment, for the one-shot empty-result exit code
}

// NeedsMergeStatus reports whether listing needs merge status. Grouped output
// uses search fields unless a readiness or CI filter needs enrichment.
func NeedsMergeStatus(cli *cli.CLI) bool {
	needsEnrich := cli.PRState() == github.StateReady || cli.CIFilter().Active()
	return needsEnrich ||
		!cli.Quick && cli.OutputFormat() == config.OutputTable && !cli.GroupActive()
}
