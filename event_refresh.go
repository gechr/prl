package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
)

// Event notifications have no replay. Retain transiently failed reads until the
// API can reconcile them, respecting both the read interval and server cooldown.
func eventReadRetryDelay(err error) time.Duration {
	if err == nil || errors.Is(err, context.Canceled) {
		return 0
	}
	if e, ok := errors.AsType[*api.HTTPError](err); ok {
		retryAfter, _ := github.ParseRetryAfter(e.Headers.Get(constant.HeaderRetryAfter))
		reset, _ := github.ParseRateLimitReset(e.Headers)
		switch {
		case e.StatusCode >= http.StatusInternalServerError,
			e.StatusCode == http.StatusRequestTimeout, e.StatusCode == http.StatusTooManyRequests,
			e.StatusCode == http.StatusForbidden && (retryAfter > 0 || reset > 0 || strings.Contains(strings.ToLower(e.Message), "rate limit")):
			return max(watchMinInterval, retryAfter, reset)
		}
		return 0
	}
	if e, ok := errors.AsType[*api.GraphQLError](err); ok {
		for _, item := range e.Errors {
			switch item.Type {
			case "INTERNAL", "RATE_LIMITED", "SERVICE_UNAVAILABLE":
				return github.RefreshCooldownDelay(watchMinInterval)
			}
		}
	}
	if _, ok := errors.AsType[net.Error](
		err,
	); ok || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, io.EOF) {
		return watchMinInterval
	}
	return 0
}

// eventPRs copies just the rows that can be updated by this batch.
func eventPRs(previous []github.PullRequest, changed prEvents) []github.PullRequest {
	var prs []github.PullRequest
	for _, pr := range previous {
		if _, ok := changed[github.MakePRKey(pr)]; ok && pr.NodeID != "" {
			prs = append(prs, pr)
		}
	}
	return prs
}

func refreshEventFields(
	gql *api.GraphQLClient,
	prs []github.PullRequest,
	events prEvents,
	req listMetadataRequest,
) error {
	_, err := hydrateListMetadataChunk(gql, prs, req, events)
	return err
}

// Apply current lifecycle fields before computing readiness, including when a
// previously closed PR reopens. A missing node leaves the published list intact.
func applyEventState(prs []github.PullRequest, nodes []listMergeStatusNode) error {
	byID := make(map[string]listMergeStatusNode, len(nodes))
	for _, node := range nodes {
		byID[node.ID] = node
	}
	for i := range prs {
		pr := &prs[i]
		node := byID[pr.NodeID]
		if node.State == "" || node.UpdatedAt.IsZero() {
			return fmt.Errorf("missing event refresh data for %s", github.MakePRKey(*pr))
		}
		pr.State = strings.ToLower(node.State)
		pr.IsDraft = node.IsDraft
		pr.UpdatedAt = node.UpdatedAt
		pr.HeadSHA = node.HeadRefOID
		pr.BaseRefName = node.BaseRefName
		pr.Automerge = node.AutomergeRequest != nil
		pr.AutomergeLoaded = true
		pr.ReviewDecision = ""
		if node.ReviewDecision != nil {
			pr.ReviewDecision = *node.ReviewDecision
		}
		pr.ReviewDecisionLoaded = true
		if pr.State != constant.ValueOpen {
			pr.MergeStatus = github.MergeStatusUnknown
			pr.AwaitingChecks = false
			pr.Behind = false
			pr.HeadValidated = node.HeadRefOID != ""
			pr.StatusFetchedAt = time.Now()
		}
	}
	return nil
}

func refreshWatchEvents(
	gql *api.GraphQLClient,
	cli *cli.CLI,
	params *SearchParams,
	previous []github.PullRequest,
	changed prEvents,
	cache *listMetadataCache,
) ([]github.PullRequest, error) {
	updates := eventPRs(previous, changed)
	req := listMetadataRequest{
		automerge:      true,
		mergeStatus:    needsListMergeStatus(cli),
		viewerApproval: cli.ReviewSelfRequired(),
	}
	if err := refreshEventFields(gql, updates, changed, req); err != nil {
		return nil, err
	}
	byKey := make(map[github.PRKey]github.PullRequest, len(updates))
	for _, pr := range updates {
		key := github.MakePRKey(pr)
		if cli.Quick && !req.mergeStatus && pr.State == constant.ValueOpen {
			pr.MergeStatus = github.MergeStatusBlocked
		}
		byKey[key] = pr
		cache.store(pr, listMetadataRequest{
			automerge: true, mergeStatus: req.mergeStatus,
			viewerApproval: req.viewerApproval && changed[key]&eventReviews != 0,
		}, newTimelineActors())
	}

	prs := make([]github.PullRequest, 0, len(previous))
	for _, pr := range previous {
		if update, ok := byKey[github.MakePRKey(pr)]; ok {
			pr = update
			if !watchEventMatches(cli, params, pr) {
				continue
			}
		}
		prs = append(prs, pr)
	}
	return applyFilters(cli, prs)
}

// The full search reconciles server-only qualifiers. Direct references skip
// search qualifiers, just as they do on a full refresh.
func watchEventMatches(cli *cli.CLI, params *SearchParams, pr github.PullRequest) bool {
	state := cli.PRState()
	if state == github.StateReady && pr.MergeStatus != github.MergeStatusReady ||
		!cli.CIFilter().Matches(pr) ||
		cli.Merge != nil && pr.Automerge == *cli.Merge ||
		cli.ReviewSelfRequired() && (pr.ViewerIsAuthor || github.IsViewerApproved(pr)) {
		return false
	}
	if len(params.PRRefs) > 0 {
		return true
	}
	if cli.Draft != nil && pr.IsDraft != *cli.Draft {
		return false
	}
	switch state {
	case github.StateOpen, github.StateReady:
		if pr.State != constant.ValueOpen {
			return false
		}
	case github.StateClosed:
		if pr.State == constant.ValueOpen {
			return false
		}
	case github.StateMerged:
		if pr.State != constant.ValueMerged {
			return false
		}
	case github.StateAll:
	}
	if (cli.Review == constant.ReviewFilterRequired || cli.ReviewSelfRequired()) &&
		state != github.StateOpen &&
		state != github.StateReady {
		return true
	}
	return github.MatchesReviewDecision(pr, cli.Review)
}
