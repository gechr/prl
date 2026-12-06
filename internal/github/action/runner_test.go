package action_test

import (
	"testing"

	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/github/action"
	"github.com/gechr/prl/internal/github/githubtest"
	"github.com/stretchr/testify/require"
)

func TestCommandSharesClientsWithActions(t *testing.T) {
	t.Setenv("GH_HOST", "github.com")
	t.Setenv("GH_CONFIG_DIR", t.TempDir())
	t.Setenv("GH_TOKEN", "test")
	clients, err := github.NewClients(false)
	require.NoError(t, err)
	gql, err := clients.GraphQL()
	require.NoError(t, err)
	actions, err := action.RunnerFor(clients, &cli.CLI{Approve: true})
	require.NoError(t, err)
	require.Same(t, clients.REST, actions.REST)
	require.Same(t, gql, actions.GQL)
	first, err := clients.Events()
	require.NoError(t, err)
	second, err := clients.Events()
	require.NoError(t, err)
	require.Same(t, first, second)
}

func TestActionRunnerGraphQLOnlyWhenNeeded(t *testing.T) {
	for _, tc := range []struct {
		name    string
		cli     cli.CLI
		wantGQL bool
	}{
		{name: "close", cli: cli.CLI{Close: true}},
		// Deleting a branch first checks for other PRs that use it over GraphQL.
		{name: "close and delete branch", cli: cli.CLI{Close: true, DeleteBranch: true}, wantGQL: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clients := &github.Clients{GraphQL: func() (*api.GraphQLClient, error) {
				return api.NewGraphQLClient(githubtest.ClientOptions(nil))
			}}
			actions, err := action.RunnerFor(clients, &tc.cli)
			require.NoError(t, err)
			require.Equal(t, tc.wantGQL, actions.GQL != nil)
		})
	}
}
