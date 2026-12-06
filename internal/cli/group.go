package cli

import (
	"strings"

	"github.com/gechr/prl/internal/constant"
)

const (
	GroupAuthor GroupKey = iota
	GroupRepo
	GroupOwner
	GroupState
	GroupDraft
	GroupLabel
)

// GroupKey identifies a field that a --group breakdown buckets on.
type GroupKey int

func (k GroupKey) String() string {
	switch k {
	case GroupAuthor:
		return constant.ColAuthor
	case GroupRepo:
		return constant.ValueRepo
	case GroupOwner:
		return constant.ColOwner
	case GroupState:
		return constant.ColState
	case GroupDraft:
		return constant.ValueDraft
	case GroupLabel:
		return constant.ValueLabel
	default:
		return "?"
	}
}

// ParseGroupKey resolves a --group token to a GroupKey.
func ParseGroupKey(s string) (GroupKey, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case constant.ColAuthor, "a":
		return GroupAuthor, true
	case constant.ValueRepo, "repository", "r":
		return GroupRepo, true
	case constant.ColOwner, "org", "o":
		return GroupOwner, true
	case constant.ColState, "s":
		return GroupState, true
	case constant.ValueDraft, "d":
		return GroupDraft, true
	case constant.ValueLabel, constant.ColLabels, "l":
		return GroupLabel, true
	default:
		return 0, false
	}
}
