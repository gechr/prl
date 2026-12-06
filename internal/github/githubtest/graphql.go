package githubtest

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

var ErrUnexpectedGraphQLCall = errors.New("unexpected GraphQL call")

// GraphQLRequest is the JSON envelope go-gh serializes each GraphQL request
// into: the operation document plus its variables.
type GraphQLRequest struct {
	Query     string         `json:"query"`
	Variables map[string]any `json:"variables"`
}

// DecodeGraphQLBody parses a serialized GraphQL POST body so tests can assert
// exact equality on the operation and its variables rather than matching
// substrings of the whitespace-formatted query document.
func DecodeGraphQLBody(t *testing.T, body string) GraphQLRequest {
	t.Helper()

	var req GraphQLRequest
	require.NoError(t, json.Unmarshal([]byte(body), &req))
	return req
}
