package action

import (
	"github.com/cli/go-gh/v2/pkg/api"
	"github.com/gechr/prl/internal/cli"
	"github.com/gechr/prl/internal/github"
)

// RunnerFor creates a Runner, initializing a GraphQL client
// only when the CLI flags require one.
func RunnerFor(clients *github.Clients, cli *cli.CLI) (*Runner, error) {
	var gql *api.GraphQLClient
	if cli.Approve || cli.DeleteBranch || cli.ForceMerge || cli.MarkDraft || cli.MarkReady ||
		cli.Merge != nil || cli.Unsubscribe {
		var err error
		gql, err = clients.GraphQL()
		if err != nil {
			return nil, err
		}
	}
	return NewRunner(clients.REST, gql), nil
}
