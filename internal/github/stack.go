package github

// Stack is GitHub's native stack identity; position increases towards the top.
type Stack struct {
	ID          string `json:"id"`
	BaseRefName string `json:"baseRefName"`
}
