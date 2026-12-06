package github

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	cliapi "github.com/cli/cli/v2/api"
	"github.com/cli/cli/v2/pkg/cmd/event/client"
	"github.com/cli/go-gh/v2/pkg/api"
)

func NewEventClient() (client.EventClient, error) {
	// Event streams are long-lived. The ordinary REST transport buffers GETs for conditional reads.
	httpClient, err := newGitHubHTTPClient(
		api.ClientOptions{Host: Host, LogIgnoreEnv: true},
	)
	if err != nil {
		return nil, err
	}
	return &githubEventClient{
		EventClient: client.NewEventClient(httpClient, Host),
		api:         cliapi.NewClientFromHTTP(httpClient),
	}, nil
}

type githubEventClient struct {
	client.EventClient

	api *cliapi.Client
}

// The CLI client's DeleteSubscription currently drops ctx. Pass the cleanup
// deadline through to the HTTP request so detaching cannot hang shutdown.
func (c *githubEventClient) DeleteSubscription(ctx context.Context, id string) error {
	if id == "" || id == "." || id == ".." {
		return errors.New("invalid event subscription ID")
	}
	resp, err := c.api.RequestWithContext(ctx, Host, http.MethodDelete,
		"event-subscriptions/"+url.PathEscape(id), nil, cliapi.WithoutFollowingRedirects())
	if err != nil {
		if e, ok := errors.AsType[cliapi.HTTPError](
			err,
		); ok &&
			e.StatusCode == http.StatusNotFound {
			return nil
		}
		return err
	}
	return resp.Body.Close()
}
