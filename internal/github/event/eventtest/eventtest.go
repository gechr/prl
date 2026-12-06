package eventtest

import (
	"net/http"

	"github.com/cli/cli/v2/pkg/cmd/event/client"
	"github.com/gechr/prl/internal/github/event"
	"github.com/gechr/prl/internal/github/githubtest"
)

func Streams(createStatus int) *event.Streams {
	return event.NewStreams(true, event.PullRequestEvents, func() (client.EventClient, error) {
		return client.NewEventClient(
			&http.Client{
				Transport: githubtest.RoundTripFunc(
					func(req *http.Request) (*http.Response, error) {
						if req.Method == http.MethodPost {
							return githubtest.JSONResponse(req, createStatus, `{"id":"one"}`), nil
						}
						if req.Method == http.MethodDelete {
							return githubtest.JSONResponse(req, http.StatusNoContent, ""), nil
						}
						resp := githubtest.JSONResponse(
							req,
							http.StatusOK,
							"event: "+event.EventCheckSuite+"\ndata: {}\n\n",
						)
						resp.Header.Set("Content-Type", "text/event-stream")
						return resp, nil
					},
				),
			},
			"github.com",
		), nil
	})
}
