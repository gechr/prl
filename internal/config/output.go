package config

import "github.com/gechr/prl/internal/constant"

// OutputFormat determines how results are rendered.
type OutputFormat int

func ParseOutputFormat(s string) (OutputFormat, bool) {
	switch s {
	case constant.ValueTable, "t":
		return OutputTable, true
	case constant.ValueURL, "u":
		return OutputURL, true
	case constant.ValueBullet, "b":
		return OutputBullet, true
	case constant.OutputJSON, "j":
		return OutputJSON, true
	case constant.ValueRepo, "r":
		return OutputRepo, true
	default:
		return 0, false
	}
}

func (f OutputFormat) String() string {
	switch f {
	case OutputTable:
		return constant.ValueTable
	case OutputURL:
		return constant.ValueURL
	case OutputBullet:
		return "bullet"
	case OutputJSON:
		return constant.OutputJSON
	case OutputRepo:
		return constant.ValueRepo
	default:
		return constant.ValueUnknown
	}
}

const (
	OutputTable OutputFormat = iota
	OutputBullet
	OutputJSON
	OutputRepo
	OutputURL
)
