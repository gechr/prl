package action_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

func TestFetchDiffRechecksComparisonAroundPatch(t *testing.T) {
	for _, changeAgain := range []bool{false, true} {
		t.Run(fmt.Sprintf("changeAgain=%t", changeAgain), func(t *testing.T) {
			var metadataReads, diffReads int
			actions := action.TestActionRunner(t, func(req *http.Request) (*http.Response, error) {
				metadataReads++
				base := "main"
				if metadataReads > 1 {
					base = "release"
				}
				if changeAgain && metadataReads > 2 {
					base = "next"
				}
				data := fmt.Sprintf(`{"head":{"sha":"topic"},"base":{"ref":%q,"sha":"base"}}`, base)
				return githubtest.JSONResponse(req, http.StatusOK, data), nil
			})
			actions.DiffClient = action.TestActionRunner(
				t,
				func(req *http.Request) (*http.Response, error) {
					diffReads++
					return githubtest.JSONResponse(
						req,
						http.StatusOK,
						fmt.Sprintf("patch %d", diffReads),
					), nil
				},
			).REST
			raw, comparison, err := actions.FetchDiff("org", "repo", 2, true)
			require.Equal(t, 3, metadataReads)
			require.Equal(t, 2, diffReads)
			if changeAgain {
				require.EqualError(t, err, "pull request changed while fetching its diff")
				require.Empty(t, raw)
				require.Empty(t, comparison)
			} else {
				require.NoError(t, err)
				require.Equal(t, "patch 2", raw)
				require.Equal(t, "topic", comparison.Head.SHA)
				require.Equal(t, action.DiffBase{Ref: "release", SHA: "base"}, comparison.Base)
			}
		})
	}
}
