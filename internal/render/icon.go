package render

import (
	"os"

	"github.com/gechr/prl/internal/config"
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
	Approved:          "\u2714",
	Rejected:          "\u2718",
	Dismissed:         "\uf468", // nf-oct-circle_slash
	Commented:         "\uf41f", // nf-oct-comment
	Copilot:           "\uf4b8", // nf-oct-copilot
	CIInProgress:      "\uf46a", // nf-oct-sync
	CISkipped:         "\uf517", // nf-oct-skip
	CITimedOut:        "\uf43a", // nf-oct-clock
	CIActionRequired:  "\uf421", // nf-oct-alert
	CINeutral:         "\uf48b", // nf-oct-dash
	CIStale:           "\uf4ee", // nf-oct-moon
	CIUnknown:         "\uf420", // nf-oct-question
	Check:             "\u2714",
	Cross:             "\u2718",
	Warning:           "\uf421", // nf-oct-alert
	PillLeft:          "\ue0b6", // nf-ple-left_half_circle_thick
	PillRight:         "\ue0b4", // nf-ple-right_half_circle_thick
	StackExpanded:     "\uf47c", // nf-oct-chevron_down
	StackCollapsed:    "\uf460", // nf-oct-chevron_right
	SortAscending:     "\ueab7", // nf-cod-chevron_up
	SortDescending:    "\ueab4", // nf-cod-chevron_down
	StatusMerged:      "\uf419", // nf-oct-git_merge
	StatusDraft:       "\uf4dd", // nf-oct-git_pull_request_draft
	StatusClosed:      "\uf4dc", // nf-oct-git_pull_request_closed
	StatusReady:       "\uf407", // nf-oct-git_pull_request
	StatusCIPending:   "\uf43a", // nf-oct-clock
	StatusCIFailed:    "\u2718",
	StatusNeedsReview: "\uf441", // nf-oct-eye
	StatusConflict:    "\uf421", // nf-oct-alert
	StatusUnknown:     "\uf420", // nf-oct-question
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

func ResolveIconMode(m config.IconMode) config.IconMode {
	switch m {
	case config.IconAuto:
		if os.Getenv("NERD_FONTS") != "" {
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
