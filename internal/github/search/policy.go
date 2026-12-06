package search

import (
	"time"

	"github.com/gechr/prl/internal/github"
)

const (
	VisibleStatusInterval = time.Minute
	QuietStatusInterval   = 3 * time.Minute
)

// RefreshPolicy controls when periodic enrichment is due. Retained display
// state keeps its original timestamp, even when it is older than the normal
// metadata cache lifetime. Explicit reads still use the normal cache policy.
type RefreshPolicy struct {
	Now     time.Time     `json:"-"`
	Visible github.PRKeys `json:"-"`
}

func (p RefreshPolicy) MaxAge(pr github.PullRequest, status github.MergeStatus) time.Duration {
	if status == github.MergeStatusCIPending || status == github.MergeStatusUnknown {
		return 0
	}
	if p.Visible[github.MakePRKey(pr)] {
		return VisibleStatusInterval
	}
	return QuietStatusInterval
}

// CloneForRows retains only current identities outside the invalidated set.
// In-flight fetches still write to the old cache, preserving the isolation of
// whole-cache replacement without discarding unrelated fresh entries.
func (c *MetadataCache) CloneForRows(
	prs []github.PullRequest,
	invalid github.PRKeys,
) *MetadataCache {
	cloned := NewMetadataCache()
	if c == nil {
		return cloned
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, pr := range prs {
		if invalid[github.MakePRKey(pr)] {
			continue
		}
		key, ok := MetadataKey(pr)
		if !ok {
			continue
		}
		if entry, found := c.Entries[key]; found {
			cloned.Entries[key] = entry
		}
	}
	return cloned
}
