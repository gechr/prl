package action_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/gechr/prl/internal/github/prtest"
	"github.com/stretchr/testify/require"
)

func TestApproveUpdatePinsBranchRequest(t *testing.T) {
	type write struct{ action, head string }
	approve, update := write{"approve", "selected"}, write{"update", "selected"}
	for _, tc := range []struct {
		name          string
		selected      string
		already       bool
		afterApproval string
		refuseReview  bool
		refuseUpdate  bool
		updateOnly    bool
		wantWrites    []write
		wantError     bool
	}{
		{name: "approve before updating", selected: "selected", wantWrites: []write{approve, update}},
		{name: "resolve missing head", wantWrites: []write{approve, update}},
		{name: "already approved with missing head", already: true, wantWrites: []write{update}},
		{name: "stale selection", selected: "previous", wantError: true},
		{name: "push after approval", selected: "selected", afterApproval: "replacement", wantWrites: []write{approve}, wantError: true},
		{name: "push races update", selected: "selected", refuseUpdate: true, wantWrites: []write{approve, update}, wantError: true},
		{name: "failed approval", selected: "selected", refuseReview: true, wantWrites: []write{approve}, wantError: true},
		{name: "standalone update", selected: "previous", updateOnly: true, wantWrites: []write{{"update", ""}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := prtest.PR(1)
			pr.HeadSHA, pr.ViewerApproved = tc.selected, tc.already
			var writes []write
			live := "selected"
			const path = "/repos/owner/repo/pulls/1"
			actions := action.TestActionRunner(t, func(req *http.Request) (*http.Response, error) {
				if req.Method == http.MethodGet && req.URL.Path == path {
					if tc.updateOnly {
						return nil, errors.New("unexpected standalone head lookup")
					}
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						fmt.Sprintf("{\"head\":{\"sha\":%q}}", live),
					), nil
				}
				var body map[string]string
				if req.Body != nil {
					err := json.NewDecoder(req.Body).Decode(&body)
					if err != nil && !errors.Is(err, io.EOF) {
						return nil, err
					}
				}
				switch {
				case req.Method == http.MethodPost && req.URL.Path == path+"/reviews":
					writes = append(writes, write{"approve", body["commit_id"]})
					if tc.refuseReview {
						return githubtest.JSONResponse(req, http.StatusForbidden, "{}"), nil
					}
					if tc.afterApproval != "" {
						live = tc.afterApproval
					}
					return githubtest.JSONResponse(req, http.StatusOK, "{}"), nil
				case req.Method == http.MethodPut && req.URL.Path == path+"/update-branch":
					writes = append(writes, write{"update", body["expected_head_sha"]})
					if tc.refuseUpdate {
						return githubtest.JSONResponse(
							req,
							http.StatusUnprocessableEntity,
							"{}",
						), nil
					}
					live = "updated"
					return githubtest.JSONResponse(req, http.StatusAccepted, "{}"), nil
				default:
					return nil, fmt.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
				}
			})
			err := actions.Execute(
				&cli.CLI{Approve: !tc.updateOnly, Update: true},
				[]github.PullRequest{pr},
			)
			if tc.wantError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantWrites, writes)
		})
	}
}

func TestApproveUpdateRequiresSeparateMerge(t *testing.T) {
	const message = "run --update first, then review the updated head before using --approve with --merge or --force-merge"
	for _, cli := range []cli.CLI{
		{Approve: true, Update: true, Merge: new(true)},
		{Approve: true, Update: true, ForceMerge: true},
	} {
		require.EqualError(t, cli.Validate(), message)
		actions := action.TestActionRunner(t, func(*http.Request) (*http.Response, error) {
			return nil, errors.New("unexpected action before validation")
		})
		require.EqualError(
			t,
			actions.Execute(&cli, []github.PullRequest{prtest.PR(1)}),
			message,
		)
	}
	for _, cli := range []cli.CLI{
		{Update: true, Approve: true},
		{Update: true, Approve: true, Merge: new(false)},
		{Update: true, Merge: new(true)},
		{Update: true, ForceMerge: true},
		{Approve: true, Merge: new(true)},
		{Approve: true, ForceMerge: true},
	} {
		require.NoError(t, cli.Validate())
	}
}
