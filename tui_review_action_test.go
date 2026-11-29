package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/stretchr/testify/require"
)

func TestDetailReviewWaitsForCurrentContent(t *testing.T) {
	old := approvalTestPR(1)
	old.HeadSHA = "before"
	key := makePRKey(old)
	m := listTUIModel(old)
	m.eventStreams = testEventStreams(http.StatusCreated)
	t.Cleanup(m.eventStreams.close)
	m.openDetail(0, 0)
	m, _ = updateModel(t, m, detailFetchedMsg{
		key: key, reviewVersion: m.reviewVersion(old), fetchedAt: time.Now(),
		detail: PRDetail{Body: "Earlier description", headSHA: old.HeadSHA},
	})
	m.eventStreams.pending[key] = eventNewHead
	m, _ = pressKey(t, m, tuiKeybindApproveNoConfirm)
	require.Zero(t, m.actionsInFlight)
	require.Equal(t, tuiViewDetail, m.view)
	delete(m.eventStreams.pending, key)
	m.prEventGen = map[prKey]int{key: 1}
	m.readingEvents = prEvents{key: eventNewHead | eventReviews}
	next := old
	next.HeadSHA = "after"
	m, _ = updateModel(t, m, changedPRsMsg{
		events: m.readingEvents, items: buildPRRowModels([]PullRequest{next}, "", nil),
	})
	require.False(t, m.eventReadPending(key))
	require.True(t, m.detailInFlight[key])
	m, _ = pressKey(t, m, tuiKeybindApproveNoConfirm)
	require.Zero(t, m.actionsInFlight)
	require.Empty(t, m.confirmAction)
	m, _ = updateModel(t, m, detailFetchedMsg{
		key: key, reviewVersion: m.reviewVersion(next), fetchedAt: time.Now(),
		detail: PRDetail{Body: "Current description", headSHA: next.HeadSHA},
	})
	m, _ = pressKey(t, m, tuiKeybindApproveNoConfirm)
	require.Equal(t, 1, m.actionsInFlight)
}

func TestReviewConfirmationRejectsChanges(t *testing.T) {
	for _, binding := range []string{tuiKeybindApprove, tuiKeybindMerge} {
		for _, buffered := range []bool{true, false} {
			pr := approvalTestPR(1)
			m := listTUIModel(pr)
			key := makePRKey(pr)
			m.view, m.detailKey = tuiViewDetail, key
			m, _ = pressKey(t, m, binding)
			require.NotNil(t, m.confirmReview)
			require.Equal(t, tuiViewList, m.view)
			if buffered {
				m.pendingEvents = prEvents{key: eventNewHead}
			} else {
				m.prEventGen = map[prKey]int{key: 1}
			}
			m, _ = pressKey(t, m, "y")
			require.Zero(t, m.actionsInFlight)
			require.Empty(t, m.confirmAction)
			require.True(t, m.flash.Err)
		}
	}
}

func TestReviewedApprovalAndMergePinEveryWrite(t *testing.T) {
	pr := approvalTestPR(1)
	const head = "reviewed"
	const queue = "mutation EnqueuePR($id: ID!, $head: GitObjectID) { " +
		"enqueuePullRequest(input: {pullRequestId: $id, expectedHeadOid: $head}) { clientMutationId } }"
	const auto = "mutation EnableAutomerge($id: ID!, $head: GitObjectID) { " +
		"enablePullRequestAutoMerge(input: {pullRequestId: $id, mergeMethod: SQUASH, expectedHeadOid: $head}) { clientMutationId } }"
	var writes []string
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/reviews"):
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, head, body["commit_id"])
			writes = append(writes, "approve")
			return jsonResponse(req, http.StatusCreated, "{}"), nil
		case strings.HasSuffix(req.URL.Path, "/merge"):
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, head, body["sha"])
			writes = append(writes, "merge")
			return jsonResponse(req, http.StatusMethodNotAllowed, "{}"), nil
		default:
			var body struct {
				Query     string         `json:"query"`
				Variables map[string]any `json:"variables"`
			}
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			if strings.HasPrefix(body.Query, "query") {
				return jsonResponse(req, http.StatusOK, `{"data":{"nodes":[]}}`), nil
			}
			require.Equal(t, head, body.Variables["head"])
			mutation := strings.Join(strings.Fields(body.Query), " ")
			if mutation == queue {
				writes = append(writes, "queue")
				return jsonResponse(
					req,
					http.StatusOK,
					`{"errors":[{"message":"queue unavailable"}]}`,
				), nil
			}
			require.Equal(t, auto, mutation)
			writes = append(writes, "automerge")
			return jsonResponse(req, http.StatusOK, `{"data":{}}`), nil
		}
	})
	actions := testActionRunner(t, transport)
	var err error
	actions.gql, err = api.NewGraphQLClient(testClientOptions(transport))
	require.NoError(t, err)
	_, _, err = approveAndMerge(actions, pr, &reviewedRevision{head: head})
	require.NoError(t, err)
	require.Equal(t, []string{"approve", "merge", "queue", "automerge"}, writes)
}

func TestReviewWithoutCommentMetadataVerifiesDiff(t *testing.T) {
	pr := approvalTestPR(1)
	const raw = "+displayed"
	revision := &reviewedRevision{diff: raw, verifyDiff: true}
	for _, current := range []string{raw, "+different"} {
		written := false
		actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
			if req.Method == http.MethodGet {
				return jsonResponse(
					req,
					http.StatusOK,
					`{"head":{"sha":"revision"},"base":{"sha":"parent","ref":"main"}}`,
				), nil
			}
			var body map[string]string
			require.NoError(t, json.NewDecoder(req.Body).Decode(&body))
			require.Equal(t, "revision", body["commit_id"])
			written = true
			return jsonResponse(req, http.StatusCreated, "{}"), nil
		})
		actions.diffClient = testActionRunner(t, func(req *http.Request) (*http.Response, error) {
			return jsonResponse(req, http.StatusOK, current), nil
		}).rest
		_, err := revision.approve(actions, pr)
		if current == raw {
			require.NoError(t, err)
			require.True(t, written)
		} else {
			require.ErrorIs(t, err, errReviewChanged)
			require.False(t, written)
		}
	}
}

func TestDirectReopenSupersedesPendingClose(t *testing.T) {
	old := approvalTestPR(1)
	m := approvalTestModel("", old)
	key := makePRKey(old)
	m.applyActionState(key, tuiActionClosed)
	m, _ = updateModel(t, m, refreshResultMsg{items: []PRRowModel{{PR: old}}})
	require.Equal(t, valueClosed, m.prForKey(key).State)
	m, _ = updateModel(
		t,
		m,
		changedPRsMsg{events: prEvents{key: eventStatus}, items: []PRRowModel{{PR: old}}},
	)
	require.Equal(t, valueOpen, m.prForKey(key).State)
	stale := old
	stale.State = valueClosed
	m, _ = updateModel(t, m, refreshResultMsg{items: []PRRowModel{{PR: stale}}})
	require.Equal(t, valueOpen, m.prForKey(key).State)
}
