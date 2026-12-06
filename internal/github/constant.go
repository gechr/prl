package github

import (
	"time"
)

// MergeStatus.String() display strings. Distinct from the GitHub API
// check-state enum values below (valueCIPending, valueCIFailure).
const (
	valueMergeCIError   = "ci_error"
	valueMergeCIFailed  = "ci_failed"
	valueMergeCIPending = "ci_pending"
)

const (
	valueConflict                = "conflict"
	valueRejected                = "rejected"
	valueCIFail                  = "ci_fail"
	valueMergeConflict           = "merge_conflict"
	headerRateLimitRemaining     = "X-Ratelimit-Remaining"
	headerRateLimitReset         = "X-Ratelimit-Reset"
	githubSecondaryRetryFallback = 30 * time.Second
	githubRateLimitResetSkew     = 1 * time.Second
)
