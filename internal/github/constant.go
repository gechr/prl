package github

import (
	"time"
)

// MergeStatus display strings. Distinct from the GitHub API check-state enum
// values (constant.ValueCIPending and friends).
const (
	valueMergeCIError   = "ci_error"
	valueMergeCIFailed  = "ci_failed"
	valueMergeCIPending = "ci_pending"
	valueMergeConflict  = "merge_conflict"
)

// Review and status display strings.
const (
	valueCIFail   = "ci_fail"
	valueConflict = "conflict"
	valueRejected = "rejected"
)

// GitHub API pacing and rate-limit backoff.
const (
	headerRateLimitRemaining = "X-Ratelimit-Remaining"
	headerRateLimitReset     = "X-Ratelimit-Reset"

	githubRateLimitResetSkew     = 1 * time.Second
	githubSecondaryRetryFallback = 30 * time.Second
)
