package client

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// MemberRole is the name of the role that the server creates in every
// workspace it is asked to create, the default one excepted. Its holders
// may use the workspace: they create experiments and registered models
// there and manage the ones they created.
const MemberRole = "user"

// Role is a role of MLflow's basic-auth app, as far as the provider reads
// one: to say what a user loses when it is deleted, and, in the tests, to
// give a user who is not an administrator a role.
type Role struct {
	ID        int64
	Name      string
	Workspace string
	// Permissions are what the role lets its holders do.
	Permissions []RolePermission
}

// directPermissionsPrefix starts the name of the roles in which the server
// keeps the permissions that a user holds directly: "__user_<id>__", with
// the id of the user, one such role in each workspace where the user has
// such a permission. The server makes the role itself, when the user
// creates something or is granted something, and refuses the prefix to
// every role that somebody creates.
const directPermissionsPrefix = "__user_"

// Direct reports whether the role is one of those: its permissions are the
// ones a user holds directly, and no assignment gave it to anybody.
func (r Role) Direct() bool {
	return strings.HasPrefix(r.Name, directPermissionsPrefix)
}

// RolePermission is one permission of a role: what its holders may do with
// the objects of a type that a pattern selects, which is "*" for all of
// them, or the id or the name of one.
type RolePermission struct {
	ResourceType    string `json:"resource_type"`
	ResourcePattern string `json:"resource_pattern"`
	Permission      string `json:"permission"`
}

// rolesAnswer is the body of the calls that list roles.
type rolesAnswer struct {
	Roles []struct {
		ID          Int64            `json:"id"`
		Name        string           `json:"name"`
		Workspace   string           `json:"workspace"`
		Permissions []RolePermission `json:"permissions"`
	} `json:"roles"`
}

func (a rolesAnswer) roles() []Role {
	roles := make([]Role, 0, len(a.Roles))
	for _, role := range a.Roles {
		roles = append(roles, Role{
			ID: int64(role.ID), Name: role.Name, Workspace: role.Workspace, Permissions: role.Permissions,
		})
	}
	return roles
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
	var out rolesAnswer
	err := c.call(ctx, request{
		method: http.MethodGet,
		path:   api3 + "/roles/list",
		query:  url.Values{"workspace": {workspace}},
		bare:   true,
	}, &out)
	if err != nil {
		return nil, err
	}
	return out.roles(), nil
}

// ListUserRoles returns the roles a user holds, in every workspace: the
// ones it was given, and the ones for which Direct is true, in which the
// server keeps the permissions the user holds directly. All
// of them are gone when the user is deleted, and the server cannot be
// asked for them afterwards. A user that does not exist is answered with
// an error that IsNotFound recognises.
//
// The header selects nothing here either, so the call is sent without one.
func (c *Client) ListUserRoles(ctx context.Context, username string) ([]Role, error) {
	var out rolesAnswer
	err := c.call(ctx, request{
		method: http.MethodGet,
		path:   api3 + "/users/roles/list",
		query:  url.Values{fieldUsername: {username}},
		bare:   true,
	}, &out)
	if err != nil {
		return nil, err
	}
	return out.roles(), nil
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
