package client

import (
	"context"
	"net/http"
	"net/url"
)

// MemberRole is the name of the role that the server creates in every
// workspace it is asked to create, the default one excepted. Its holders
// may use the workspace: they create experiments and registered models
// there and manage the ones they created.
const MemberRole = "user"

// Role is a role of MLflow's basic-auth app, as far as the tests of the
// provider look at one.
type Role struct {
	ID        int64
	Name      string
	Workspace string
}

// ListRoles returns the roles of a workspace, those the server created
// with it included. The provider manages no roles; its tests need a user
// who is not an administrator on a server with workspaces, and such a user
// can do nothing there without a role.
//
// The workspace is a parameter of the call and the header selects nothing,
// so the call is sent without one. A workspace the server does not have is
// answered with no roles.
func (c *Client) ListRoles(ctx context.Context, workspace string) ([]Role, error) {
	var out struct {
		Roles []struct {
			ID        Int64  `json:"id"`
			Name      string `json:"name"`
			Workspace string `json:"workspace"`
		} `json:"roles"`
	}
	err := c.call(ctx, request{
		method: http.MethodGet,
		path:   api3 + "/roles/list",
		query:  url.Values{"workspace": {workspace}},
		bare:   true,
	}, &out)
	if err != nil {
		return nil, err
	}
	roles := make([]Role, 0, len(out.Roles))
	for _, role := range out.Roles {
		roles = append(roles, Role{ID: int64(role.ID), Name: role.Name, Workspace: role.Workspace})
	}
	return roles, nil
}

// AssignRole gives a user a role. Like ListRoles it is for tests. A user
// who holds the role already is answered with an error that
// IsAlreadyExists recognises, a user or a role that does not exist with
// one that IsNotFound recognises. Deleting the user, or the workspace of
// the role, takes the assignment away.
func (c *Client) AssignRole(ctx context.Context, username string, roleID int64) error {
	body := struct {
		Username string `json:"username"`
		RoleID   int64  `json:"role_id"`
	}{Username: username, RoleID: roleID}
	return c.call(ctx, request{method: http.MethodPost, path: api3 + "/roles/assign", body: body, bare: true}, nil)
}
