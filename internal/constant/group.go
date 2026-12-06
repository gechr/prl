package constant

const (
	ValueDraft = "draft"
	ValueLabel = "label"
	// MaxGroupResults caps how many PRs a --group breakdown fetches when
	// no explicit --limit is given. GitHub's search API returns at most 1000
	// results, so paging beyond this is pointless.
	MaxGroupResults = 1000
)
