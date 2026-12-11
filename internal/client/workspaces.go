package client

import (
	"context"
	"net/http"
	"net/url"
)

// WorkspaceDeleteMode says what becomes of the experiments and registered
// models of a workspace that is deleted.
type WorkspaceDeleteMode string

// The modes the server knows, spelt as it wants them.
const (
	// WorkspaceRestrict refuses to delete a workspace that holds anything,
	// with an error that IsInvalidState recognises. An experiment that was
	// deleted and not removed for good still counts.
	WorkspaceRestrict WorkspaceDeleteMode = "RESTRICT"
	// WorkspaceCascade removes what the workspace holds, for good.
	WorkspaceCascade WorkspaceDeleteMode = "CASCADE"
	// WorkspaceSetDefault moves what the workspace holds to the default
	// workspace.
	WorkspaceSetDefault WorkspaceDeleteMode = "SET_DEFAULT"
)

// CreateWorkspace adds a workspace to a server that runs with workspaces.
// Like every call about workspaces themselves it belongs to no workspace
// and is sent without one. A server without workspaces answers with an
// error that IsFeatureDisabled recognises.
func (c *Client) CreateWorkspace(ctx context.Context, name string) error {
	return c.call(ctx, request{
		method: http.MethodPost,
		path:   api3 + "/workspaces",
		body:   map[string]string{"name": name},
		bare:   true,
	}, nil)
}

// DeleteWorkspace removes a workspace together with its roles. The mode
// decides about the experiments and registered models it holds.
func (c *Client) DeleteWorkspace(ctx context.Context, name string, mode WorkspaceDeleteMode) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       api3 + "/workspaces/" + url.PathEscape(name),
		query:      url.Values{"mode": {string(mode)}},
		bare:       true,
		idempotent: true,
	}, nil)
}

// PingWorkspace asks the server whether it has the workspace the client
// sends its calls to, with the cheapest request there is. The server
// resolves the workspace of every request before it looks at the call, the
// version route included, and answers one it does not have with an error
// that IsWorkspaceMissing recognises. It does so for every user, where the
// route about a workspace itself is refused to a user who has no role in
// it. Any other error leaves the question open.
func (c *Client) PingWorkspace(ctx context.Context) error {
	return c.call(ctx, request{method: http.MethodGet, path: "/version"}, nil)
}
