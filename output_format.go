package main

import "github.com/gechr/prl/internal/constant"

// OutputFormat determines how results are rendered.
type OutputFormat int

func parseOutputFormat(s string) (OutputFormat, bool) {
	switch s {
	case valueTable, "t":
		return OutputTable, true
	case valueURL, "u":
		return OutputURL, true
	case valueBullet, "b":
		return OutputBullet, true
	case outputJSON, "j":
		return OutputJSON, true
	case valueRepo, "r":
		return OutputRepo, true
	default:
		return 0, false
	}
}

func (f OutputFormat) String() string {
	switch f {
	case OutputTable:
		return valueTable
	case OutputURL:
		return valueURL
	case OutputBullet:
		return "bullet"
	case OutputJSON:
		return outputJSON
	case OutputRepo:
		return valueRepo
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
