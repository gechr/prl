package constant

// Review decisions as the GitHub API spells them.
const (
	ReviewApproved  = "APPROVED"
	ReviewChanges   = "CHANGES_REQUESTED"
	ReviewDismissed = "DISMISSED"
	ReviewRequired  = "REVIEW_REQUIRED"
)

// Values accepted by the --review filter.
const (
	ReviewFilterApproved     = "approved"
	ReviewFilterChanges      = "changes_requested"
	ReviewFilterNone         = "none"
	ReviewFilterRequired     = "required"
	ReviewFilterSelfRequired = "self_required"
)
