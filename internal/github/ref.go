package github

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/gechr/forge"
)

// Ref identifies a single pull request by repository and number.
type Ref struct {
	Owner  string
	Repo   string
	Number int
}

func (r Ref) String() string {
	return r.Owner + "/" + r.Repo + "#" + strconv.Itoa(r.Number)
}

// URL returns the GitHub web URL of the pull request.
func (r Ref) URL() string {
	return "https://" + forge.HostGitHub + "/" + r.Owner + "/" + r.Repo + "/pull/" +
		strconv.Itoa(r.Number)
}

// ParseRefs returns the pull requests named by the positional arguments.
// Arguments may hold several references separated by whitespace or commas,
// so a pasted list works whether or not it is quoted. It returns nil when
// none of the arguments is a pull request reference, and an error when pull
// request references are mixed with free-text search terms.
func ParseRefs(args []string) ([]Ref, error) {
	var refs []Ref
	var terms []string
	seen := make(map[Ref]bool)
	for _, arg := range args {
		for field := range strings.FieldsFuncSeq(arg, isRefSeparator) {
			ref, ok, err := parseRef(field)
			if err != nil {
				return nil, err
			}
			if !ok {
				terms = append(terms, field)
				continue
			}
			if !seen[ref] {
				seen[ref] = true
				refs = append(refs, ref)
			}
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}
	if len(terms) > 0 {
		return nil, fmt.Errorf(
			"cannot mix pull request URLs with search terms: %s",
			strings.Join(terms, " "),
		)
	}
	return refs, nil
}

// parseRef parses a pull request URL (https://github.com/owner/repo/pull/1)
// or shorthand (owner/repo#1, owner/repo/pull/1). It reports false when value
// does not name a pull request.
func parseRef(value string) (Ref, bool, error) {
	ref, err := forge.Parse(value)
	if err != nil || ref.PullRequest == "" || ref.Owner == "" || ref.Name == "" {
		return Ref{}, false, nil //nolint:nilerr // not a pull request reference
	}
	if ref.Host != "" && ref.Host != forge.HostGitHub {
		return Ref{}, false, fmt.Errorf("pull request URL must refer to GitHub: %s", value)
	}
	number, err := strconv.Atoi(ref.PullRequest)
	if err != nil || number <= 0 {
		return Ref{}, false, fmt.Errorf("invalid pull request number: %s", value)
	}
	return Ref{Owner: ref.Owner, Repo: ref.Name, Number: number}, true, nil
}

func isRefSeparator(r rune) bool {
	return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
}
