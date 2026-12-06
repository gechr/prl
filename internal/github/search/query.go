package search

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/plugin"
	"github.com/gechr/x/human"
	xslices "github.com/gechr/x/slices"
)

var (
	isoDateRe  = regexp.MustCompile(`^([<>=]{0,2})(\d{4}-\d{2}-\d{2}.*)$`)
	operatorRe = regexp.MustCompile(`^([<>]=?)(.+)$`)
)

// FormatDrift returns a human-readable description of a drift filter.
func FormatDrift(op string, threshold int64) string {
	dur := formatDuration(threshold)
	switch op {
	case "<=":
		return "updated within " + dur + " of creation"
	case "<":
		return "updated less than " + dur + " after creation"
	case ">=":
		return "updated at least " + dur + " after creation"
	case ">":
		return "updated more than " + dur + " after creation"
	case "=", "==":
		if threshold == 0 {
			return "never updated after creation"
		}
		return "updated exactly " + dur + " after creation"
	default:
		return op + " " + dur
	}
}

// flipOperator inverts comparison operators for relative dates.
// "more than 2 weeks ago" (>) means the date is further in the past (<).
func flipOperator(op string) string {
	switch op {
	case ">":
		return "<"
	case "<":
		return ">"
	case ">=":
		return "<="
	case "<=":
		return ">="
	default:
		return op
	}
}

// parseDate converts human-readable durations to ISO 8601 dates for GitHub's search API.
func parseDate(input string) (string, error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", nil
	}

	// Passthrough: already ISO format
	if isoDateRe.MatchString(input) {
		return input, nil
	}

	// Extract operator prefix
	op := ""
	value := input
	if m := operatorRe.FindStringSubmatch(input); m != nil {
		op = m[1]
		value = m[2]
	}

	// Special keywords
	now := time.Now().UTC()
	switch strings.ToLower(value) {
	case "today":
		return ">=" + now.Format("2006-01-02"), nil
	case "yesterday":
		y := now.AddDate(0, 0, -1)
		return op + y.Format("2006-01-02"), nil
	}

	// Compound relative duration parsing (e.g. "2weeks", "1y6mo", "1d12h")
	s := strings.ToLower(value)

	var years, months, days int
	var dur time.Duration
	useDateTime := false
	parsed := false
	var prevMultiplier int64

	for len(s) > 0 {
		seg := cli.DriftSegmentRe.FindStringSubmatch(s)
		if seg == nil {
			return "", fmt.Errorf("invalid date specification: %s", input)
		}

		n, err := strconv.Atoi(seg[1])
		if err != nil {
			return "", fmt.Errorf("invalid date specification: %s", input)
		}

		unit := seg[2]
		mult := cli.DriftUnitMultiplier(unit)

		if parsed && mult >= prevMultiplier {
			return "", fmt.Errorf(
				"invalid date specification: units must be in descending order: %s",
				input,
			)
		}

		switch unit {
		case "y", constant.UnitYear, constant.UnitYears:
			years += n
		case "mo", constant.UnitMonth, constant.UnitMonths:
			months += n
		case "w", constant.UnitWeek, constant.UnitWeeks:
			days += n * constant.DaysPerWeek
		case "d", constant.UnitDay, constant.UnitDays:
			days += n
		case "h", "hr", "hrs", constant.UnitHour, constant.UnitHours:
			dur += time.Duration(n) * time.Hour
			useDateTime = true
		case "m", "min", "mins", constant.UnitMinute, constant.UnitMinutes:
			dur += time.Duration(n) * time.Minute
			useDateTime = true
		case "s", "sec", "secs", constant.UnitSecond, constant.UnitSeconds:
			dur += time.Duration(n) * time.Second
			useDateTime = true
		}

		prevMultiplier = mult
		parsed = true
		s = s[len(seg[0]):]
	}

	if !parsed {
		return "", fmt.Errorf("invalid date specification: %s", input)
	}

	t := now.AddDate(-years, -months, -days)
	if dur > 0 {
		t = t.Add(-dur)
	}

	// Flip operator for relative dates
	if op != "" {
		op = flipOperator(op)
	} else {
		op = ">="
	}

	if useDateTime {
		return op + t.Format("2006-01-02T15:04:05Z"), nil
	}
	return op + t.Format("2006-01-02"), nil
}

// formatDuration converts seconds into the largest fitting human-readable unit.
func formatDuration(seconds int64) string {
	if seconds == 0 {
		return "0 seconds"
	}
	type unit struct {
		divisor int64
		single  string
		plural  string
	}
	units := []unit{
		{constant.SecsPerYear, constant.UnitYear, constant.UnitYears},
		{constant.SecsPerMonth, constant.UnitMonth, constant.UnitMonths},
		{constant.SecsPerWeek, constant.UnitWeek, constant.UnitWeeks},
		{constant.SecsPerDay, constant.UnitDay, constant.UnitDays},
		{constant.SecsPerHour, constant.UnitHour, constant.UnitHours},
		{constant.SecsPerMinute, constant.UnitMinute, constant.UnitMinutes},
		{1, constant.UnitSecond, constant.UnitSeconds},
	}
	for _, u := range units {
		if seconds%u.divisor == 0 {
			return human.Pluralize(int(seconds/u.divisor), u.single, u.plural)
		}
	}
	return fmt.Sprintf("%d seconds", seconds)
}

// resolveTeamMembers resolves each team slug to GitHub usernames via the plugin
// (falling back to config teams), returning an error if any team has no members.
func resolveTeamMembers(plug *plugin.Plugin, cfg *config.Config, teams []string) ([]string, error) {
	var members []string
	for _, team := range teams {
		m, err := plug.ResolveTeam(team, cfg)
		if err != nil {
			return nil, fmt.Errorf("resolving team %q: %w", team, err)
		}
		if len(m) == 0 {
			return nil, fmt.Errorf("no members found for team %q", team)
		}
		members = append(members, m...)
	}
	return members, nil
}

// buildFilterQualifiers builds GitHub search qualifiers for a multi-value filter,
// splitting values (via cli.SplitNegated) into a positive OR-qualifier and individual
// negated "-qualifier:value" qualifiers (e.g. alice,!bob -> qualifier:alice -qualifier:bob).
func buildFilterQualifiers(qualifier string, values []string) []string {
	positive, negative := cli.SplitNegated(values)
	var out []string
	if q := buildORQualifier(qualifier, positive); q != "" {
		out = append(out, q)
	}
	for _, v := range negative {
		out = append(out, "-"+qualifier+":"+v)
	}
	return out
}

// buildORQualifier constructs a GitHub search OR expression for multi-value qualifiers.
// Single value: "qualifier:value"
// Multiple values: "(qualifier:v1 OR qualifier:v2 ... qualifier:vN)"
func buildORQualifier(qualifier string, values []string) string {
	if len(values) == 0 {
		return ""
	}
	if len(values) == 1 {
		return qualifier + ":" + values[0]
	}
	parts := xslices.Map(values, func(v string) string { return qualifier + ":" + v })
	return "(" + strings.Join(parts, " OR ") + ")"
}

// buildOwnerQualifier constructs a GitHub search owner expression.
// GitHub's search API accepts user:<owner> for both personal accounts and orgs.
func buildOwnerQualifier(values []string) string {
	if len(values) == 0 {
		return ""
	}

	parts := make([]string, 0, len(values))
	for _, v := range values {
		parts = append(parts, "user:"+v)
	}
	if len(parts) == 1 {
		return parts[0]
	}
	return "(" + strings.Join(parts, " OR ") + ")"
}

// buildExcludedOwnerQualifiers constructs negated GitHub search qualifiers that
// exclude both organization-owned and user-owned repositories.
func buildExcludedOwnerQualifiers(values []string) []string {
	if len(values) == 0 {
		return nil
	}

	const ownerQualifierKinds = 2

	parts := make([]string, 0, len(values)*ownerQualifierKinds)
	for _, v := range values {
		parts = append(parts, "-org:"+v, "-user:"+v)
	}
	return parts
}
