package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
)

// WorkspaceDeleteMode says what becomes of what a workspace holds when it
// is deleted.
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

// TraceArchivalConfig is where a workspace archives its traces and for how
// long it keeps them. The provider manages neither: its requests leave the
// configuration as somebody set it. The tests set one, to see that.
type TraceArchivalConfig struct {
	Location  string `json:"location,omitempty"`
	Retention string `json:"retention,omitempty"`
}

// WorkspaceSettings is what a create says about a workspace.
type WorkspaceSettings struct {
	// Name is the identity of the workspace. Nothing changes it later: an
	// update ignores a name.
	Name string `json:"name"`
	// Description is none when it is empty. The server keeps an empty one
	// as an empty text, which reads the same.
	Description string `json:"description,omitempty"`
	// DefaultArtifactRoot is where the experiments of the workspace keep
	// their artifacts unless they say otherwise. Empty leaves that to the
	// server. The server cuts the white space around it.
	DefaultArtifactRoot string `json:"default_artifact_root,omitempty"`
}

// Workspace is a workspace as the server returns it. It has no id and no
// time of creation: its name is all that identifies it.
type Workspace struct {
	WorkspaceSettings
	// TraceArchival is nil for a workspace without the configuration.
	TraceArchival *TraceArchivalConfig `json:"trace_archival_config"`
}

// workspaceAnswer is the body of the calls that return a workspace.
type workspaceAnswer struct {
	Workspace *Workspace `json:"workspace"`
}

// workspace checks that the answer holds a workspace. A body that is JSON
// and is not this would otherwise read as a workspace without a name.
func (a workspaceAnswer) workspace(r request) (Workspace, error) {
	if a.Workspace == nil || a.Workspace.Name == "" {
		return Workspace{}, unexpected(r, errors.New(`the answer has no "workspace" with a name`))
	}
	return *a.Workspace, nil
}

const workspacesPath = api3 + "/workspaces"

func workspacePath(name string) string {
	return workspacesPath + "/" + url.PathEscape(name)
}

// CreateWorkspace adds a workspace to a server that runs with workspaces
// and returns it as the server answered. Like every call about workspaces
// themselves it belongs to no workspace and is sent without one. A name
// that is taken is refused with an error that IsAlreadyExists recognises,
// and a server without workspaces answers with one that IsFeatureDisabled
// recognises.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the workspace may exist: read it by its name before reporting.
func (c *Client) CreateWorkspace(ctx context.Context, settings WorkspaceSettings) (Workspace, error) {
	r := request{method: http.MethodPost, path: workspacesPath, body: settings, bare: true}
	var out workspaceAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return Workspace{}, err
	}
	return out.workspace(r)
}

// GetWorkspace reads a workspace by its name. One that does not exist is
// answered with an error that IsNotFound recognises: the call is about the
// workspace itself and is sent to none, so it is never the error of a
// request that went to a workspace the server does not have.
func (c *Client) GetWorkspace(ctx context.Context, name string) (Workspace, error) {
	r := request{method: http.MethodGet, path: workspacePath(name), bare: true}
	var out workspaceAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return Workspace{}, err
	}
	return out.workspace(r)
}

// ListWorkspaces returns the workspaces the server shows the user of the
// client, in one answer: the list is not paged. Under the basic-auth app
// that is every workspace for an administrator, and for every other user
// the workspaces in which somebody gave the user a role, on every tested
// release: also on those that refuse such a user the read of one of them.
// A workspace in which a user holds nothing but permissions of its own is
// not among them. A server without workspaces answers with an error that
// IsFeatureDisabled recognises.
//
// So a workspace that is not in the list of a user who is not an
// administrator may exist all the same: PingWorkspace tells.
func (c *Client) ListWorkspaces(ctx context.Context) ([]Workspace, error) {
	r := request{method: http.MethodGet, path: workspacesPath, bare: true}
	var out struct {
		Workspaces []Workspace `json:"workspaces"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return nil, err
	}
	for _, workspace := range out.Workspaces {
		if workspace.Name == "" {
			return nil, unexpected(r, errors.New(`the answer has a workspace without a name`))
		}
	}
	return out.Workspaces, nil
}

// WorkspaceChange is what an update sets. A field that is nil is left out
// of the request, and the server keeps what it has: the description, the
// artifact root and the trace archival configuration each stay as they are
// unless the request names them. The server refuses a request that names
// none.
type WorkspaceChange struct {
	// Description is kept as an empty text when it is empty. No request
	// makes the server forget that a workspace ever had one.
	Description *string `json:"description,omitempty"`
	// DefaultArtifactRoot takes the root away when it is empty.
	DefaultArtifactRoot *string `json:"default_artifact_root,omitempty"`
	// TraceArchival is for the tests: the provider never sets it.
	TraceArchival *TraceArchivalConfig `json:"trace_archival_config,omitempty"`
}

// UpdateWorkspace changes a workspace. Its name cannot change.
func (c *Client) UpdateWorkspace(ctx context.Context, name string, change WorkspaceChange) error {
	return c.call(ctx, request{
		method: http.MethodPatch, path: workspacePath(name), body: change, bare: true, idempotent: true,
	}, nil)
}

// DeleteWorkspace removes a workspace together with its roles. The mode
// decides about what it holds: experiments, registered models and prompts,
// evaluation datasets, webhooks, the objects of the AI Gateway and whatever
// else a release keeps in a workspace. A workspace that is not there is
// answered with an error that IsNotFound recognises, and what a mode cannot
// do, such as moving an object to a name that is taken in the default
// workspace, with one that IsInvalidState recognises.
//
// The request is never sent twice, unlike the other deletes. Sent again
// after a delete that was applied, it is answered as for a workspace that
// never was there, and the caller could no longer tell a workspace that
// this delete took, with what it held, from one that somebody else had
// deleted before. After an error that IsAmbiguousWrite recognises the
// workspace may be gone: read it by its name before reporting.
func (c *Client) DeleteWorkspace(ctx context.Context, name string, mode WorkspaceDeleteMode) error {
	return c.call(ctx, request{
		method: http.MethodDelete,
		path:   workspacePath(name),
		query:  url.Values{"mode": {string(mode)}},
		bare:   true,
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

// nonEmptyTable matches the table in the server's refusal to delete a
// workspace that is not empty.
var nonEmptyTable = regexp.MustCompile(`table '([A-Za-z0-9_]+)' still contains`)

// TableOfDeletedWebhooks is the table the server keeps webhooks in, the
// deleted ones included.
const TableOfDeletedWebhooks = "webhooks"

// NonEmptyTable returns the table that the server's refusal to delete a
// workspace names: the first one, in an order of the server's own, that
// has a row for the workspace. It is empty for any other error, and for a
// refusal in other words than those of the tested releases.
//
// The name of a table is no way to tell a user what a workspace holds, and
// the callers list that themselves. It is the one way to learn of what no
// list shows: the server deletes a webhook by marking it, keeps the row,
// and counts it. A refusal that names the table of the webhooks for a
// workspace whose list of webhooks is empty is about those.
func NonEmptyTable(err error) string {
	apiErr, ok := errors.AsType[*APIError](err)
	if !ok || apiErr.Code != codeInvalidState {
		return ""
	}
	if found := nonEmptyTable.FindStringSubmatch(apiErr.Message); found != nil {
		return found[1]
	}
	return ""
}
