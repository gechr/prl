package github

import (
	"fmt"
)

type (
	PRKey  string
	PRKeys map[PRKey]bool
)

// MakePRKey returns a unique identifier for a PR (repo + number).
func MakePRKey(pr PullRequest) PRKey {
	return PRKey(fmt.Sprintf("%s#%d", pr.Repository.NameWithOwner, pr.Number))
}
