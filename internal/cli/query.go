package cli

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gechr/prl/internal/constant"
	xslices "github.com/gechr/x/slices"
)

// ParseDrift parses a drift duration specification into operator and seconds.
// It supports compound durations like "5y2m" or "1w3d" where units must be
// in descending order. A bare integer with no unit is treated as raw seconds
// but only as a standalone value.
func ParseDrift(input string) (string, int64, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", 0, fmt.Errorf("empty drift specification")
	}

	s := strings.ToLower(input)

	// Strip optional operator prefix.
	op := "<=" // default
	if m := driftOpRe.FindString(s); m != "" {
		op = m
		s = s[len(m):]
	}

	if s == "" {
		return "", 0, fmt.Errorf("invalid drift specification: %s", input)
	}

	// Try bare integer (raw seconds) - only valid as standalone value.
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n < 0 {
			return "", 0, fmt.Errorf("invalid drift specification: negative value: %s", input)
		}
		return op, n, nil
	}

	// Loop-based compound segment parsing.
	var total int64
	var prevMultiplier int64
	parsed := false

	for len(s) > 0 {
		m := DriftSegmentRe.FindStringSubmatch(s)
		if m == nil {
			return "", 0, fmt.Errorf("invalid drift specification: %s", input)
		}

		n, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return "", 0, fmt.Errorf("invalid drift number: %s", m[1])
		}

		mult := DriftUnitMultiplier(m[2])

		if parsed && mult >= prevMultiplier {
			return "", 0, fmt.Errorf(
				"invalid drift specification: units must be in descending order: %s",
				input,
			)
		}

		total += n * mult
		prevMultiplier = mult
		parsed = true
		s = s[len(m[0]):]
	}

	if !parsed {
		return "", 0, fmt.Errorf("invalid drift specification: %s", input)
	}

	return op, total, nil
}

// hasNegatedValue reports whether any value has a leading "-" or "!" negation prefix.
func hasNegatedValue(values []string) bool {
	for _, v := range values {
		if rest := strings.TrimLeft(v, "-!"); rest != "" && rest != v {
			return true
		}
	}
	return false
}

// SplitNegated partitions values into positive and negated groups. A value with
// a leading "-" or "!" is negated, with the prefix stripped from the result.
// Values present in both groups cancel each other.
func SplitNegated(values []string) ([]string, []string) {
	var positive, negative []string
	for _, v := range values {
		if rest := strings.TrimLeft(v, "-!"); rest != "" && rest != v {
			negative = append(negative, rest)
		} else {
			positive = append(positive, v)
		}
	}
	return RemoveOpposingValues(positive, negative)
}

var (
	driftOpRe      = regexp.MustCompile(`^([<>]=?|={1,2})`)
	DriftSegmentRe = regexp.MustCompile(
		`^(\d+)\s*(years|year|y|months|month|mo|weeks|week|w|days|day|d|hours|hour|hrs|hr|h|minutes|minute|mins|min|m|seconds|second|secs|sec|s)`,
	)
)

// DriftUnitMultiplier returns the multiplier in seconds for a drift unit.
func DriftUnitMultiplier(unit string) int64 {
	switch unit {
	case "y", constant.UnitYear, constant.UnitYears:
		return constant.SecsPerYear
	case "mo", constant.UnitMonth, constant.UnitMonths:
		return constant.SecsPerMonth
	case "w", constant.UnitWeek, constant.UnitWeeks:
		return constant.SecsPerWeek
	case "d", constant.UnitDay, constant.UnitDays:
		return constant.SecsPerDay
	case "h", "hr", "hrs", constant.UnitHour, constant.UnitHours:
		return constant.SecsPerHour
	case "m", "min", "mins", constant.UnitMinute, constant.UnitMinutes:
		return constant.SecsPerMinute
	case "s", "sec", "secs", constant.UnitSecond, constant.UnitSeconds:
		return 1
	default:
		return 0
	}
}

// RemoveOpposingValues removes values present in both groups. An explicit
// positive and negative occurrence cancel each other before qualifiers are built.
func RemoveOpposingValues(positive, negative []string) ([]string, []string) {
	positive = xslices.UniqueFold(positive)
	negative = xslices.UniqueFold(negative)
	if len(positive) == 0 || len(negative) == 0 {
		return positive, negative
	}

	positiveSet := make(map[string]bool, len(positive))
	for _, value := range positive {
		positiveSet[strings.ToLower(value)] = true
	}
	negativeSet := make(map[string]bool, len(negative))
	for _, value := range negative {
		negativeSet[strings.ToLower(value)] = true
	}

	positive = xslices.Filter(positive, func(value string) bool {
		return !negativeSet[strings.ToLower(value)]
	})
	negative = xslices.Filter(negative, func(value string) bool {
		return !positiveSet[strings.ToLower(value)]
	})
	return positive, negative
}
