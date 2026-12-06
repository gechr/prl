package action

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/search"
)

type DiffBase struct {
	Ref string `json:"ref"`
	SHA string `json:"sha,omitempty"`
}

type DiffComparison struct {
	Head struct{ SHA string }
	Base DiffBase

	patchDigest string // empty for a review of PR details only
	headOnly    bool   // CLI and list approvals have no displayed patch
}

func NewDiffComparison(head string, base DiffBase, patchDigest string) *DiffComparison {
	c := &DiffComparison{Base: base, patchDigest: patchDigest}
	c.Head.SHA = head
	return c
}

// GitHub's three-dot diff can stay identical as the base tip advances. Recheck
// the reviewed patch only when the branch tip no longer proves its identity.
func (c *DiffComparison) checkedHead(a *Runner, path string, changed error) (string, error) {
	if c == nil {
		return "", nil
	}
	if !c.headOnly && (c.Head.SHA == "" || c.Base.Ref == "") {
		return "", changed
	}
	var current DiffComparison
	if err := a.REST.Get(path, &current); err != nil {
		return "", err
	}
	if current.Head.SHA == "" || (c.Head.SHA != "" && current.Head.SHA != c.Head.SHA) {
		return "", changed
	}
	if c.headOnly {
		c.Head.SHA = current.Head.SHA
		return c.Head.SHA, nil
	}
	if current.Base.Ref != c.Base.Ref {
		return "", changed
	}
	if c.patchDigest == "" || (c.Base.SHA != "" && current.Base.SHA == c.Base.SHA) {
		return c.Head.SHA, nil
	}
	raw, actual, err := a.readComparedDiff(path, current)
	if err != nil {
		return "", err
	}
	if actual.Head.SHA != c.Head.SHA || actual.Base.Ref != c.Base.Ref ||
		search.HashString(raw) != c.patchDigest {
		return "", changed
	}
	c.Base = actual.Base
	return c.Head.SHA, nil
}

func (a *Runner) FetchDiff(
	owner, repo string,
	number int,
	withComparison bool,
) (string, DiffComparison, error) {
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, number)
	var pr DiffComparison
	if !withComparison {
		raw, err := a.readPullDiff(path)
		return raw, pr, err
	}
	if err := a.REST.Get(path, &pr); err != nil {
		return "", pr, err
	}
	return a.readComparedDiff(path, pr)
}

func (a *Runner) readComparedDiff(
	path string,
	before DiffComparison,
) (string, DiffComparison, error) {
	for range 2 {
		raw, err := a.readPullDiff(path)
		if err != nil {
			return "", before, err
		}
		var after DiffComparison
		if err := a.REST.Get(path, &after); err != nil {
			return "", after, err
		}
		if after.Head.SHA == "" {
			return "", after, errors.New("missing pull request head")
		}
		if before == after {
			return raw, after, nil
		}
		before = after
	}
	return "", DiffComparison{}, errors.New("pull request changed while fetching its diff")
}

func (a *Runner) readPullDiff(path string) (string, error) {
	client, err := a.diffRESTClient()
	if err != nil {
		return "", err
	}
	resp, err := client.Request(http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return string(b), err
}

func SelectedPRHead(pr github.PullRequest) *DiffComparison {
	c := &DiffComparison{headOnly: true}
	c.Head.SHA = pr.HeadSHA
	return c
}
