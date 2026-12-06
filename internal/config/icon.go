package config

import (
	"strings"

	"github.com/gechr/prl/internal/constant"
)

// IconMode determines which icon set is used.
type IconMode int

const (
	IconAuto IconMode = iota
	IconUnicode
	IconNerd
)

func ParseIconMode(s string) (IconMode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case constant.ValueAuto:
		return IconAuto, true
	case valueUnicode:
		return IconUnicode, true
	case valueNerd:
		return IconNerd, true
	default:
		return 0, false
	}
}

func (m IconMode) String() string {
	switch m {
	case IconAuto:
		return constant.ValueAuto
	case IconUnicode:
		return valueUnicode
	case IconNerd:
		return valueNerd
	default:
		return constant.ValueUnknown
	}
}

const (
	valueNerd    = "nerd"
	valueUnicode = "unicode"
)
