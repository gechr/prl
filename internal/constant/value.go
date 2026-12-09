package constant

// Review status strings shown in the PR table.
const (
	ValueUnresolvedConversations = "unresolved_conversations"
	ValueNeedsReview             = "needs_review"
	ValueReadyToMerge            = "ready_to_merge"
)

// Filter, state and sort values shared across commands and the TUI.
const (
	ValueAll     = "all"
	ValueAsc     = "asc"
	ValueAtMe    = "@me"
	ValueAuto    = "auto"
	ValueAny     = "any"
	ValueBehind  = "behind"
	ValueBlocked = "blocked"
	ValueClosed  = "closed"
	ValueCreated = "created"
	ValueMerged  = "merged"
	ValueName    = "name"
	ValueOpen    = "open"
	ValueReady   = "ready"
	ValueRepo    = "repo"
	ValueUnknown = "unknown"
	ValueUpdated = "updated"
)

// KeyBody is the request field that carries a comment or description body.
const KeyBody = "body"

// DefaultLimit is how many pull requests a search returns unless told otherwise.
const DefaultLimit = 30
