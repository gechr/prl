package render

import (
	"context"

	"github.com/gechr/prl/internal/config"
	"github.com/lrstanley/go-nf"
	"github.com/lrstanley/go-nf/glyphs/cod"
	"github.com/lrstanley/go-nf/glyphs/oct"
	"github.com/lrstanley/go-nf/glyphs/ple"
)

var IconsUnicode = IconSet{
	Approved:          "✅",
	Rejected:          "❌",
	Dismissed:         "🥀",
	Commented:         "💬",
	Copilot:           "🤖",
	CIInProgress:      "🔄",
	CISkipped:         "⏭️",
	CITimedOut:        "⏱️",
	CIActionRequired:  "⚠️",
	CINeutral:         "➖",
	CIStale:           "💤",
	CIUnknown:         "❓",
	Check:             "✔︎",
	Cross:             "✘",
	Warning:           "⚠",
	PillLeft:          "",
	PillRight:         "",
	StackExpanded:     "▾",
	StackCollapsed:    "▸",
	SortAscending:     "▲",
	SortDescending:    "▼",
	StatusMerged:      "",
	StatusDraft:       "",
	StatusClosed:      "",
	StatusReady:       "",
	StatusCIPending:   "",
	StatusCIFailed:    "",
	StatusNeedsReview: "",
	StatusConflict:    "",
	StatusUnknown:     "",
}

var IconsNerd = IconSet{
	Approved:          "✔",
	Rejected:          "✘",
	Dismissed:         string(oct.CircleSlash),
	Commented:         string(oct.Comment),
	Copilot:           string(oct.Copilot),
	CIInProgress:      string(oct.Sync),
	CISkipped:         string(oct.Skip),
	CITimedOut:        string(oct.Clock),
	CIActionRequired:  string(oct.Alert),
	CINeutral:         string(oct.Dash),
	CIStale:           string(oct.Moon),
	CIUnknown:         string(oct.Question),
	Check:             "✔",
	Cross:             "✘",
	Warning:           string(oct.Alert),
	PillLeft:          string(ple.LeftHalfCircleThick),
	PillRight:         string(ple.RightHalfCircleThick),
	StackExpanded:     string(oct.ChevronDown),
	StackCollapsed:    string(oct.ChevronRight),
	SortAscending:     string(cod.ChevronUp),
	SortDescending:    string(cod.ChevronDown),
	StatusMerged:      string(oct.GitMerge),
	StatusDraft:       string(oct.GitPullRequestDraft),
	StatusClosed:      string(oct.GitPullRequestClosed),
	StatusReady:       string(oct.GitPullRequest),
	StatusCIPending:   string(oct.Clock),
	StatusCIFailed:    "✘",
	StatusNeedsReview: string(oct.Eye),
	StatusConflict:    string(oct.Alert),
	StatusUnknown:     string(oct.Question),
}

var ActiveIcons = IconsUnicode

type IconSet struct {
	Approved          string
	Rejected          string
	Dismissed         string
	Commented         string
	Copilot           string
	CIInProgress      string
	CISkipped         string
	CITimedOut        string
	CIActionRequired  string
	CINeutral         string
	CIStale           string
	CIUnknown         string
	Check             string
	Cross             string
	Warning           string
	PillLeft          string
	PillRight         string
	StackExpanded     string
	StackCollapsed    string
	SortAscending     string
	SortDescending    string
	StatusMerged      string
	StatusDraft       string
	StatusClosed      string
	StatusReady       string
	StatusCIPending   string
	StatusCIFailed    string
	StatusNeedsReview string
	StatusConflict    string
	StatusUnknown     string
}

// nerdFontDetectors decide whether auto mode picks Nerd Font icons. They are
// go-nf's defaults minus the font scans, which only show that a Nerd Font is
// installed, not that the terminal renders with it.
var nerdFontDetectors = []nf.InstallDetector{
	nf.DetectorEnvVar("NERD_FONTS"),
	nf.DetectorEnvVar("NERDFONTS"),
	nf.DetectorEnvVar("NERDFONT"),
	nf.DetectorEnvVar("NF_FONTS"),
	nf.DetectorTerminal(),
}

func ResolveIconMode(m config.IconMode) config.IconMode {
	switch m {
	case config.IconAuto:
		// An unparsable env var counts as unset, so the error is ignored.
		status, _ := nf.DetectInstalled(context.Background(), nerdFontDetectors...)
		if status == nf.StatusEnabled {
			return config.IconNerd
		}
		return config.IconUnicode
	case config.IconUnicode, config.IconNerd:
		return m
	default:
		return config.IconUnicode
	}
}

func UseIcons(icons IconSet) {
	ActiveIcons = icons
}

func IconsFor(mode config.IconMode) IconSet {
	switch mode {
	case config.IconAuto:
		return IconsFor(ResolveIconMode(mode))
	case config.IconUnicode:
		return IconsUnicode
	case config.IconNerd:
		return IconsNerd
	default:
		return IconsUnicode
	}
}
