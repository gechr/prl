package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/github"
	xos "github.com/gechr/x/os"
	"github.com/gechr/x/shell"
)

const (
	listResultCacheVersion   = 5
	listResultCacheDirPerm   = 0o755
	listResultCacheFilePerm  = 0o600
	tuiListResultCacheMaxAge = 15 * time.Minute
)

type listResultCacheFile struct {
	Version int                 `json:"version"`
	Key     string              `json:"key"`
	SavedAt time.Time           `json:"savedAt"`
	PRs     []cachedPullRequest `json:"prs"`
}

type cachedPullRequest struct {
	Automerge            bool              `json:"automerge"`
	AutomergeLoaded      bool              `json:"automergeLoaded"`
	Behind               bool              `json:"behind"`
	Author               github.Author     `json:"author"`
	CreatedAt            time.Time         `json:"createdAt"`
	HeadSHA              string            `json:"headSha"`
	HeadRefName          string            `json:"headRefName"`
	BaseRefName          string            `json:"baseRefName"`
	HeadRepoNWO          string            `json:"headRepoNWO"`
	Stack                *github.Stack     `json:"stack"`
	StackPosition        int               `json:"stackPosition"`
	IsDraft              bool              `json:"draft"`
	Labels               []github.Label    `json:"labels"`
	MergeStatus          int               `json:"mergeStatus"`
	NodeID               string            `json:"nodeId"`
	Number               int               `json:"number"`
	Repository           github.Repository `json:"repository"`
	RequestedRef         string            `json:"requestedRef,omitempty"`
	ReviewDecision       string            `json:"reviewDecision"`
	ReviewDecisionLoaded bool              `json:"reviewDecisionLoaded"`
	State                string            `json:"state"`
	Title                string            `json:"title"`
	TitleRaw             string            `json:"titleRaw"`
	UpdatedAt            time.Time         `json:"updatedAt"`
	StatusFetchedAt      time.Time         `json:"statusFetchedAt"`
	URL                  string            `json:"url"`
	ViewerApprovalLoaded bool              `json:"viewerApprovalLoaded"`
	ViewerApproved       bool              `json:"viewerApproved"`
	ViewerIsAuthor       bool              `json:"viewerIsAuthor"`
}

type listResultCacheIdentity struct {
	Version int                           `json:"version"`
	Auth    string                        `json:"auth"`
	Search  listResultCacheSearchIdentity `json:"search"`
	Local   listResultCacheLocalIdentity  `json:"local"`
}

type listResultCacheSearchIdentity struct {
	Named      bool   `json:"named,omitempty"`
	Query      string `json:"query"`
	Sort       string `json:"sort"`
	Order      string `json:"order"`
	PerPage    int    `json:"perPage"`
	TotalLimit int    `json:"totalLimit"`
}

type listResultCacheLocalIdentity struct {
	CI          string   `json:"ci"`
	ClosedBy    []string `json:"closedBy"`
	Drift       string   `json:"drift"`
	Draft       string   `json:"draft"`
	Interactive bool     `json:"interactive"`
	MergedBy    []string `json:"mergedBy"`
	NoBot       bool     `json:"noBot"`
	Output      string   `json:"output"`
	Quick       bool     `json:"quick"`
	Review      string   `json:"review"`
	State       string   `json:"state"`
	ViewerNeeds bool     `json:"viewerNeeds"`
}

func cachedPR(pr github.PullRequest) cachedPullRequest {
	return cachedPullRequest{
		Automerge:            pr.Automerge,
		AutomergeLoaded:      pr.AutomergeLoaded,
		Author:               pr.Author,
		Behind:               pr.Behind,
		CreatedAt:            pr.CreatedAt,
		HeadSHA:              pr.HeadSHA,
		HeadRefName:          pr.HeadRefName,
		BaseRefName:          pr.BaseRefName,
		HeadRepoNWO:          pr.HeadRepoNWO,
		Stack:                pr.Stack,
		StackPosition:        pr.StackPosition,
		IsDraft:              pr.IsDraft,
		Labels:               append([]github.Label(nil), pr.Labels...),
		MergeStatus:          int(pr.MergeStatus),
		NodeID:               pr.NodeID,
		Number:               pr.Number,
		Repository:           pr.Repository,
		RequestedRef:         pr.RequestedRef,
		ReviewDecision:       pr.ReviewDecision,
		ReviewDecisionLoaded: pr.ReviewDecisionLoaded,
		State:                pr.State,
		Title:                pr.Title,
		TitleRaw:             pr.TitleRaw,
		UpdatedAt:            pr.UpdatedAt,
		StatusFetchedAt:      pr.StatusFetchedAt,
		URL:                  pr.URL,
		ViewerApprovalLoaded: pr.ViewerApprovalLoaded,
		ViewerApproved:       pr.ViewerApproved,
		ViewerIsAuthor:       pr.ViewerIsAuthor,
	}
}

func (pr cachedPullRequest) pullRequest() github.PullRequest {
	return github.PullRequest{
		Automerge:            pr.Automerge,
		Author:               pr.Author,
		CreatedAt:            pr.CreatedAt,
		HeadSHA:              pr.HeadSHA,
		HeadRefName:          pr.HeadRefName,
		BaseRefName:          pr.BaseRefName,
		HeadRepoNWO:          pr.HeadRepoNWO,
		Stack:                pr.Stack,
		StackPosition:        pr.StackPosition,
		IsDraft:              pr.IsDraft,
		Labels:               append([]github.Label(nil), pr.Labels...),
		MergeStatus:          github.MergeStatus(pr.MergeStatus),
		NodeID:               pr.NodeID,
		Number:               pr.Number,
		Repository:           pr.Repository,
		ReviewDecision:       pr.ReviewDecision,
		State:                pr.State,
		Title:                pr.Title,
		TitleRaw:             pr.TitleRaw,
		UpdatedAt:            pr.UpdatedAt,
		RequestedRef:         pr.RequestedRef,
		StatusFetchedAt:      pr.StatusFetchedAt,
		URL:                  pr.URL,
		AutomergeLoaded:      pr.AutomergeLoaded,
		Behind:               pr.Behind,
		ReviewDecisionLoaded: pr.ReviewDecisionLoaded,
		ViewerApprovalLoaded: pr.ViewerApprovalLoaded,
		ViewerApproved:       pr.ViewerApproved,
		ViewerIsAuthor:       pr.ViewerIsAuthor,
	}
}

func saveListResultCache(cli *cli.CLI, params *SearchParams, prs []github.PullRequest) error {
	return saveListResultCacheAt(cli, params, prs, time.Now())
}

func saveListResultCacheAt(
	cli *cli.CLI,
	params *SearchParams,
	prs []github.PullRequest,
	membershipAt time.Time,
) error {
	path, key, err := listResultCachePath(cli, params)
	if err != nil {
		return err
	}
	if err = xos.EnsureDir(filepath.Dir(path), listResultCacheDirPerm); err != nil {
		return fmt.Errorf("creating list cache directory: %w", err)
	}
	cached := make([]cachedPullRequest, len(prs))
	for i, pr := range prs {
		cached[i] = cachedPR(pr)
	}
	data, err := json.Marshal(listResultCacheFile{
		Version: listResultCacheVersion,
		Key:     key,
		SavedAt: membershipAt,
		PRs:     cached,
	})
	if err != nil {
		return fmt.Errorf("marshalling list cache: %w", err)
	}
	return xos.AtomicWrite(path, data, listResultCacheFilePerm)
}

func loadListResultCache(
	cli *cli.CLI,
	params *SearchParams,
	maxAge time.Duration,
) ([]github.PullRequest, bool, error) {
	prs, checkedAt, err := loadListResultSnapshot(cli, params, maxAge)
	return prs, !checkedAt.IsZero(), err
}

func loadListResultSnapshot(
	cli *cli.CLI,
	params *SearchParams,
	maxAge time.Duration,
) ([]github.PullRequest, time.Time, error) {
	path, key, err := listResultCachePath(cli, params)
	if err != nil {
		return nil, time.Time{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, time.Time{}, nil
		}
		return nil, time.Time{}, fmt.Errorf("reading list cache: %w", err)
	}
	var cache listResultCacheFile
	if err = json.Unmarshal(data, &cache); err != nil {
		return nil, time.Time{}, fmt.Errorf("parsing list cache: %w", err)
	}
	if cache.Version != listResultCacheVersion || cache.Key != key {
		return nil, time.Time{}, nil
	}
	if maxAge > 0 && (cache.SavedAt.IsZero() || time.Since(cache.SavedAt) > maxAge) {
		return nil, time.Time{}, nil
	}
	prs := make([]github.PullRequest, len(cache.PRs))
	for i, pr := range cache.PRs {
		prs[i] = pr.pullRequest()
	}
	return prs, cache.SavedAt, nil
}

func listResultCachePath(cli *cli.CLI, params *SearchParams) (string, string, error) {
	key, err := listResultCacheKey(cli, params)
	if err != nil {
		return "", "", err
	}
	dir, err := shell.CacheDir()
	if err != nil {
		return "", "", err
	}
	return filepath.Join(dir, "prl", "lists", key+".json"), key, nil
}

func listResultCacheKey(cli *cli.CLI, params *SearchParams) (string, error) {
	if cli == nil || params == nil {
		return "", fmt.Errorf("list cache requires cli and search params")
	}
	draft := ""
	if cli.Draft != nil {
		draft = fmt.Sprintf("%t", *cli.Draft)
	}
	output := ""
	if cli.Output != nil {
		output = *cli.Output
	}
	identity := listResultCacheIdentity{
		Version: listResultCacheVersion,
		Auth:    hashString(github.Token()),
		Search: listResultCacheSearchIdentity{
			// Older named snapshots lack the original reference for repository redirects.
			Named:      len(params.PRRefs) > 0,
			Query:      params.Query,
			Sort:       params.Sort,
			Order:      params.Order,
			PerPage:    params.PerPage,
			TotalLimit: params.TotalLimit,
		},
		Local: listResultCacheLocalIdentity{
			CI:          cli.CI,
			ClosedBy:    append([]string(nil), cli.ClosedBy.Values...),
			Drift:       cli.Drift,
			Draft:       draft,
			Interactive: cli.TUIMode() != "",
			MergedBy:    append([]string(nil), cli.MergedBy.Values...),
			NoBot:       cli.NoBot,
			Output:      output,
			Quick:       cli.Quick,
			Review:      cli.Review,
			State:       cli.State,
			ViewerNeeds: cli.ReviewSelfRequired(),
		},
	}
	data, err := json.Marshal(identity)
	if err != nil {
		return "", fmt.Errorf("marshalling list cache key: %w", err)
	}
	return hashString(string(data)), nil
}

func hashString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}
