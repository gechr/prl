package action

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/diff"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/search"
)

const (
	inlineLeftSide      = "LEFT"
	inlineRightSide     = "RIGHT"
	inlineCommentFields = `pageInfo { hasNextPage endCursor }
			nodes { fullDatabaseId viewerCanUpdate viewerCanDelete body url createdAt author { login } }`
)

var ErrInlineHeadChanged = errors.New(
	"diff changed, press Esc and select the lines again to use this draft",
)

type threadCommentsPage struct {
	PageInfo search.DetailPageInfo
	Nodes    []struct {
		ViewerCanUpdate, ViewerCanDelete bool
		FullDatabaseID                   json.Number
		Body, URL                        string
		CreatedAt                        time.Time
		Author                           struct{ Login string }
	}
}

func (p threadCommentsPage) appendTo(t *diff.Thread) {
	for _, c := range p.Nodes {
		id, err := c.FullDatabaseID.Int64()
		if err != nil {
			id = 0
		}
		if len(t.Comments) == 0 {
			t.RootID = id
		}
		t.Comments = append(t.Comments, diff.Comment{
			ID: id, CanEdit: c.ViewerCanUpdate && id > 0, CanDelete: c.ViewerCanDelete && id > 0,
			Author: c.Author.Login, Body: c.Body, URL: c.URL, CreatedAt: c.CreatedAt,
		})
	}
}

type ReviewThreadNode struct {
	ID, Path, DiffSide, StartDiffSide                string
	Line, StartLine, OriginalLine, OriginalStartLine int
	IsOutdated, IsResolved, ViewerCanReply           bool
	ViewerCanResolve, ViewerCanUnresolve             bool
	Comments                                         threadCommentsPage
}

func (n ReviewThreadNode) CanChangeResolution() bool {
	if n.IsResolved {
		return n.ViewerCanUnresolve
	}
	return n.ViewerCanResolve
}

func (a *Runner) readThread(n ReviewThreadNode) (diff.Thread, error) {
	start, end := n.StartLine, n.Line
	if n.IsOutdated {
		start, end = n.OriginalStartLine, n.OriginalLine
	}
	last := diff.Anchor{Path: n.Path, Old: n.DiffSide == inlineLeftSide, Line: end}
	first := last
	if start > 0 {
		first.Line, first.Old = start, n.StartDiffSide == inlineLeftSide
	}
	t := diff.Thread{
		ID:                  n.ID,
		Range:               diff.LineRange{Start: first, End: last},
		Outdated:            n.IsOutdated,
		Resolved:            n.IsResolved,
		CanReply:            n.ViewerCanReply,
		CanChangeResolution: n.CanChangeResolution(),
	}
	page := n.Comments
	var after *string
	for {
		page.appendTo(&t)
		if !page.PageInfo.HasNextPage {
			t.CanReply = t.CanReply && t.RootID > 0
			return t, nil
		}
		cursor, err := reviewPageCursor(page.PageInfo, after)
		if err != nil {
			return t, err
		}
		after = cursor
		var more struct {
			Node *struct{ Comments threadCommentsPage }
		}
		const query = `query InlineThreadComments($id: ID!, $after: String!) {
			node(id: $id) {
				... on PullRequestReviewThread { comments(first: 100, after: $after) { ` + inlineCommentFields + ` } }
			}
		}`
		if err := a.GQL.Do(query, map[string]any{"id": n.ID, KeyAfter: after}, &more); err != nil {
			return t, err
		}
		if more.Node == nil {
			return t, fmt.Errorf("review thread no longer available")
		}
		page = more.Node.Comments
	}
}

func (a *Runner) FetchThreads(pr github.PullRequest) ([]diff.Thread, string, error) {
	const query = `query InlineReviewThreads($owner: String!, $repo: String!, $number: Int!, $after: String) {
		repository(owner: $owner, name: $repo) {
			pullRequest(number: $number) {
				headRefOid
				reviewThreads(first: 50, after: $after) {
					pageInfo { hasNextPage endCursor }
					nodes {
						id path diffSide startDiffSide line startLine originalLine originalStartLine
						isOutdated isResolved viewerCanReply viewerCanResolve viewerCanUnresolve
						comments(first: 20) { ` + inlineCommentFields + ` }
					}
				}
			}
		}
	}`
	owner, repo := github.OwnerRepo(pr)
	var threads []diff.Thread
	var head string
	var after *string
	for {
		var page struct {
			Repository struct {
				PullRequest *struct {
					HeadRefOID    string
					ReviewThreads struct {
						PageInfo search.DetailPageInfo
						Nodes    []ReviewThreadNode
					}
				}
			}
		}
		if err := a.GQL.Do(
			query,
			map[string]any{"owner": owner, "repo": repo, "number": pr.Number, KeyAfter: after},
			&page,
		); err != nil {
			return nil, "", err
		}
		pull := page.Repository.PullRequest
		if pull == nil || pull.HeadRefOID == "" {
			return nil, "", fmt.Errorf("pull request unavailable")
		}
		if head != "" && head != pull.HeadRefOID {
			return nil, "", fmt.Errorf("pull request changed during pagination")
		}
		head = pull.HeadRefOID
		for _, node := range pull.ReviewThreads.Nodes {
			thread, err := a.readThread(node)
			if err != nil {
				return nil, "", err
			}
			threads = append(threads, thread)
		}
		info := pull.ReviewThreads.PageInfo
		if !info.HasNextPage {
			return threads, head, nil
		}
		next, err := reviewPageCursor(info, after)
		if err != nil {
			return nil, "", err
		}
		after = next
	}
}

func (a *Runner) PostInline(
	pr github.PullRequest,
	comparison *DiffComparison,
	lines diff.LineRange,
	reply int64,
	body string,
) error {
	owner, repo := github.OwnerRepo(pr)
	path := fmt.Sprintf("repos/%s/%s/pulls/%d", owner, repo, pr.Number)
	if reply > 0 {
		return a.REST.Post(
			fmt.Sprintf("%s/comments/%d/replies", path, reply),
			jsonBody(map[string]string{constant.KeyBody: body}),
			nil,
		)
	}
	if comparison == nil || comparison.patchDigest == "" {
		return ErrInlineHeadChanged
	}
	head, err := comparison.checkedHead(a, path, ErrInlineHeadChanged)
	if err != nil {
		return err
	}
	side := func(a diff.Anchor) string {
		if a.Old {
			return inlineLeftSide
		}
		return inlineRightSide
	}
	payload := map[string]any{
		constant.KeyBody: body,
		"commit_id":      head,
		"path":           lines.End.Path,
		"line":           lines.End.Line,
		"side":           side(lines.End),
	}
	if lines.Start != lines.End {
		payload["start_line"], payload["start_side"] = lines.Start.Line, side(lines.Start)
	}
	return a.REST.Post(path+"/comments", jsonBody(payload), nil)
}

func (a *Runner) EditInlineComment(pr github.PullRequest, id int64, body string) error {
	return a.REST.Patch(
		inlineCommentPath(pr, id),
		jsonBody(map[string]string{constant.KeyBody: body}),
		nil,
	)
}

func (a *Runner) DeleteInlineComment(pr github.PullRequest, id int64) error {
	return a.REST.Delete(inlineCommentPath(pr, id), nil)
}

func (a *Runner) SetThreadResolution(id string, resolved bool) (ReviewThreadNode, error) {
	mutation := "resolveReviewThread"
	if !resolved {
		mutation = "unresolveReviewThread"
	}
	query := `mutation SetThreadResolution($id: ID!) {
		update: ` + mutation + `(input: {threadId: $id}) {
			thread { id isResolved viewerCanResolve viewerCanUnresolve }
		}
	}`
	var result struct {
		Update struct{ Thread ReviewThreadNode }
	}
	err := a.GQL.Do(query, map[string]any{"id": id}, &result)
	thread := result.Update.Thread
	if err == nil && (thread.ID != id || thread.IsResolved != resolved) {
		err = fmt.Errorf("GitHub did not confirm the requested thread state")
	}
	return thread, err
}

func reviewPageCursor(info search.DetailPageInfo, previous *string) (*string, error) {
	if info.EndCursor == nil || *info.EndCursor == "" ||
		(previous != nil && *previous == *info.EndCursor) {
		return nil, fmt.Errorf("review pagination cursor did not advance")
	}
	return info.EndCursor, nil
}

func inlineCommentPath(pr github.PullRequest, id int64) string {
	owner, repo := github.OwnerRepo(pr)
	return fmt.Sprintf("repos/%s/%s/pulls/comments/%d", owner, repo, id)
}
