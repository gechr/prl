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

const reviewTestComparison = `{"head":{"sha":"reviewed"},"base":{"sha":"parent","ref":"main"}}`

func reviewTestBase() diffBase {
	return diffBase{Ref: "main", SHA: "parent"}
}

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
			require.True(t, m.toasts.latest().isErr)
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
		case req.Method == http.MethodGet:
			return jsonResponse(req, http.StatusOK, reviewTestComparison), nil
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
	_, _, err = approveAndMerge(actions, pr, &reviewedRevision{head: head, base: reviewTestBase()})
	require.NoError(t, err)
	require.Equal(t, []string{"approve", "merge", "queue", "automerge"}, writes)
}

func TestReviewWaitsForMissingComparisonMetadata(t *testing.T) {
	for _, field := range []string{"head", "base"} {
		t.Run(field, func(t *testing.T) {
			fresh := approvalTestPR(1)
			fresh.HeadSHA, fresh.BaseRefName = "reviewed", "main"
			legacy := fresh
			if field == "head" {
				legacy.HeadSHA = ""
			} else {
				legacy.BaseRefName = ""
			}
			m := diffTestModel(legacy)
			m.cfg = &Config{}
			m.cfg.TUI.Diff.ReviewComments = new(false)
			m.gql = eventTestClient(t, "", eventStatusAndReviews)
			key := m.diffKey
			m.diffCache = map[prKey]diffFetchedMsg{key: {
				key:              key,
				visited:          true,
				requestedHeadSHA: legacy.HeadSHA,
				baseRef:          legacy.BaseRefName,
				fetchedAt:        time.Now(),
				patchDigest:      hashString("unchanged patch"),
			}}
			_, err := m.reviewedRevision().resolve(m.actions, legacy)
			require.ErrorIs(t, err, errReviewChanged)
			m, _ = pressKey(t, m, tuiKeybindApprove)
			require.Zero(t, m.actionsInFlight)
			require.Equal(t, tuiViewDiff, m.view)
			require.True(t, m.reviewOutdated())
			stamp, ok := m.diffStatus[key]
			require.True(t, ok)
			m, _ = updateModel(t, m, prStatusMsg{key: key, stamp: stamp, pr: fresh})
			require.True(t, m.diffInFlight[key])
			m, _ = updateModel(t, m, diffFetchedMsg{
				key: key, requestedHeadSHA: fresh.HeadSHA, baseRef: fresh.BaseRefName,
				diff: "unchanged patch", patchDigest: hashString("unchanged patch"),
			})
			require.False(t, m.reviewOutdated())
		})
	}
}

func TestReviewWithoutCommentMetadataVerifiesDiff(t *testing.T) {
	pr := approvalTestPR(1)
	const raw = "+displayed"
	revision := &reviewedRevision{
		head:        "revision",
		base:        diffBase{Ref: "main"},
		patchDigest: hashString(raw),
		verifyDiff:  true,
	}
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
		err := revision.approve(actions, pr).err
		if current == raw {
			require.NoError(t, err)
			require.True(t, written)
		} else {
			require.ErrorIs(t, err, errReviewChanged)
			require.False(t, written)
		}
	}
}

func TestRetargetBetweenReviewWrites(t *testing.T) {
	const retarget = `{"head":{"sha":"reviewed"},"base":{"sha":"parent","ref":"release"}}`
	for _, tc := range []struct {
		name    string
		changed int
		writes  []string
	}{
		{"before approval", 0, nil},
		{"before merge", 1, []string{"approve"}},
		{"before queue", 2, []string{"approve", "merge"}},
		{"before enabling auto-merge", 3, []string{"approve", "merge", "queue"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := approvalTestPR(1)
			var writes []string
			transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				switch {
				case req.Method == http.MethodGet:
					if len(writes) >= tc.changed {
						return jsonResponse(req, http.StatusOK, retarget), nil
					}
					return jsonResponse(req, http.StatusOK, reviewTestComparison), nil
				case strings.HasSuffix(req.URL.Path, "/reviews"):
					writes = append(writes, "approve")
					return jsonResponse(req, http.StatusCreated, "{}"), nil
				case strings.HasSuffix(req.URL.Path, "/merge"):
					writes = append(writes, "merge")
					return jsonResponse(req, http.StatusMethodNotAllowed, "{}"), nil
				default:
					request := decodeGraphQLBody(t, readBody(t, req.Body))
					if strings.HasPrefix(request.Query, "query") {
						return jsonResponse(req, http.StatusOK, `{"data":{"nodes":[]}}`), nil
					}
					writes = append(writes, "queue")
					return jsonResponse(
						req,
						http.StatusOK,
						`{"errors":[{"message":"queue unavailable"}]}`,
					), nil
				}
			})
			actions := testActionRunner(t, transport)
			var err error
			actions.gql, err = api.NewGraphQLClient(testClientOptions(transport))
			require.NoError(t, err)
			m := diffTestModel(pr)
			m.cacheDiffForTest(m.diffKey, "reviewed")
			_, approval, err := approveAndMerge(actions, pr, m.reviewedRevision())
			require.ErrorIs(t, err, errReviewChanged)
			if tc.changed == 0 {
				require.ErrorIs(t, approval.err, errReviewChanged)
			} else {
				require.NoError(t, approval.err)
			}
			require.Equal(t, tc.writes, writes)
		})
	}
}

func TestDiffReviewRechecksPatchOnBaseAdvance(t *testing.T) {
	const displayed = "+original"
	for _, tc := range []struct {
		name    string
		current string
	}{
		{"unchanged patch", displayed},
		{"changed patch", "+different"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := approvalTestPR(1)
			m := diffTestModel(pr)
			cached := diffFetchedMsg{
				key: m.diffKey, headSHA: "reviewed", base: reviewTestBase(), diff: displayed,
				patchDigest: hashString(displayed),
			}
			m.diffCache = map[prKey]diffFetchedMsg{m.diffKey: cached}
			m.diff = displayed
			written := false
			actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					return jsonResponse(
						req,
						http.StatusOK,
						`{"head":{"sha":"reviewed"},"base":{"sha":"newer","ref":"main"}}`,
					), nil
				}
				written = true
				return jsonResponse(req, http.StatusCreated, "{}"), nil
			})
			reads := 0
			actions.diffClient = testActionRunner(
				t,
				func(req *http.Request) (*http.Response, error) {
					reads++
					return jsonResponse(req, http.StatusOK, tc.current), nil
				},
			).rest
			err := m.reviewedRevision().approve(actions, pr).err
			require.Equal(t, 1, reads)
			if tc.current == displayed {
				require.NoError(t, err)
				require.True(t, written)
			} else {
				require.ErrorIs(t, err, errReviewChanged)
				require.False(t, written)
			}
		})
	}
}

func TestDetailReviewChecksBaseRef(t *testing.T) {
	for _, tc := range []struct {
		name    string
		current string
		approve bool
	}{
		{"same target", reviewTestComparison, true},
		{"advanced target", `{"head":{"sha":"reviewed"},"base":{"sha":"newer","ref":"main"}}`, true},
		{"different target", `{"head":{"sha":"reviewed"},"base":{"sha":"parent","ref":"release"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := approvalTestPR(1)
			m := listTUIModel(pr)
			m.view, m.detailKey = tuiViewDetail, makePRKey(pr)
			m.detail = PRDetail{headSHA: "reviewed", baseRef: "main"}
			written := false
			actions := testActionRunner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet {
					return jsonResponse(req, http.StatusOK, tc.current), nil
				}
				written = true
				return jsonResponse(req, http.StatusCreated, "{}"), nil
			})
			err := m.reviewedRevision().approve(actions, pr).err
			if tc.approve {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, errReviewChanged)
			}
			require.Equal(t, tc.approve, written)
		})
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
