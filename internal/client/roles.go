package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// MemberRole is the name of the role that the server creates in every
// workspace it is asked to create, the default one excepted. Its holders
// may use the workspace: they create experiments and registered models
// there and manage the ones they created.
const MemberRole = "user"

// ManagerRole is the name of the other role the server creates with such a
// workspace. Its holders may manage the workspace: its roles and their
// permissions among other things.
const ManagerRole = "admin"

// Role is a role of MLflow's basic-auth app: a name in a workspace, with
// permissions, that users are given. The id is a number the server gives
// it, and what every call names it by. A database may give the id of a role
// that was deleted to the next one, and a role has no time of creation: the
// workspace, which nothing changes, is all that tells the two apart.
type Role struct {
	ID        int64
	Name      string
	Workspace string
	// Description is empty for a role that has none, and for one whose
	// description was taken away: the server keeps that as an empty text.
	Description string
	// Permissions are what the role lets its holders do.
	Permissions []RolePermission
}

// DirectPermissionsPrefix starts the name of the roles in which the server
// keeps the permissions that a user holds directly: "__user_<id>__", with
// the id of the user, one such role in each workspace where the user has
// such a permission. The server makes the role itself, when the user
// creates something or is granted something, and refuses the prefix to
// every role that somebody creates or renames.
const DirectPermissionsPrefix = "__user_"

// Direct reports whether the role is one of those: its permissions are the
// ones a user holds directly, and no assignment gave it to anybody.
func (r Role) Direct() bool {
	return strings.HasPrefix(r.Name, DirectPermissionsPrefix)
}

// directPermissionsSuffix ends the name of such a role, behind the id of
// its user.
const directPermissionsSuffix = "__"

// DirectUser returns the id of the user whose permissions the role keeps,
// which the server writes into the name of the role and nowhere else: the
// roles of a user are asked for by its name, and this is all their answer
// tells of the account. It reports false for a role that is none of the
// server's own, and for a name that has no id as the server gives one out
// in that place.
func (r Role) DirectUser() (int64, bool) {
	digits, found := strings.CutPrefix(r.Name, DirectPermissionsPrefix)
	if !found {
		return 0, false
	}
	digits, found = strings.CutSuffix(digits, directPermissionsSuffix)
	if !found || digits == "" || strings.TrimLeft(digits, "0123456789") != "" || digits[0] == '0' {
		return 0, false
	}
	id, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return 0, false
	}
	return id, true
}

// RolePermission is one permission of a role: what its holders may do with
// the objects of a type that a pattern selects, which is "*" for all of
// them, or the id or the name of one. The server compares a pattern
// exactly, and nothing in it but "*" alone stands for more than itself.
//
// The id is a number the server gives the permission, and what its update
// and its delete name. A role has one permission at most for a type and a
// pattern.
type RolePermission struct {
	ID              Int64  `json:"id"`
	RoleID          Int64  `json:"role_id"`
	ResourceType    string `json:"resource_type"`
	ResourcePattern string `json:"resource_pattern"`
	Permission      string `json:"permission"`
}

// wireRole is a role as the server writes it.
type wireRole struct {
	ID          Int64            `json:"id"`
	Name        string           `json:"name"`
	Workspace   string           `json:"workspace"`
	Description string           `json:"description"`
	Permissions []RolePermission `json:"permissions"`
}

func (w wireRole) role() Role {
	return Role{
		ID: int64(w.ID), Name: w.Name, Workspace: w.Workspace, Description: w.Description, Permissions: w.Permissions,
	}
}

// rolesAnswer is the body of the calls that list roles.
type rolesAnswer struct {
	Roles []wireRole `json:"roles"`
}

func (a rolesAnswer) roles() []Role {
	roles := make([]Role, 0, len(a.Roles))
	for _, role := range a.Roles {
		roles = append(roles, role.role())
	}
	return roles
}

// roleAnswer is the body of the calls that return one role.
type roleAnswer struct {
	Role *wireRole `json:"role"`
}

// role checks that the answer holds a role. A body that is JSON and is not
// this would otherwise read as a role without an id, and to a create it is
// an answer that does not say whether the role was made.
func (a roleAnswer) role(r request) (Role, error) {
	if a.Role == nil || a.Role.ID == 0 {
		return Role{}, unexpected(r, errors.New(`the answer has no "role" with an id`))
	}
	return a.Role.role(), nil
}

const rolesPath = api3 + "/roles/"

// The names of the ids in the requests about roles.
const (
	fieldRoleID           = "role_id"
	fieldRolePermissionID = "role_permission_id"
)

// RoleSettings is everything a create says about a role.
type RoleSettings struct {
	Name      string
	Workspace string
	// Description is left out of the request when it is empty: the server
	// would store an empty text, and a role without a description has none.
	Description string
}

// CreateRole adds a role to a workspace. A name that is taken there is
// refused with an error that IsAlreadyExists recognises, which the two
// older tested releases end with the words of their database.
//
// The workspace is a parameter of the request and the header selects
// nothing, so this call, like every call about roles, is sent without one:
// with the header of a workspace the server does not have, every route
// answers that the workspace is missing, and a server without workspaces
// fails every request that carries the header. Such a server stores the
// workspace of a role as any text it is given, and so does a server with
// workspaces before MLflow 3.18.0 for a workspace it does not have: the
// caller asks for the workspace first.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the role may exist: look for its name in the list of the
// workspace before reporting.
func (c *Client) CreateRole(ctx context.Context, settings RoleSettings) (Role, error) {
	body := struct {
		Name        string `json:"name"`
		Workspace   string `json:"workspace"`
		Description string `json:"description,omitempty"`
	}{Name: settings.Name, Workspace: settings.Workspace, Description: settings.Description}
	r := request{method: http.MethodPost, path: rolesPath + "create", body: body, bare: true}
	var out roleAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return Role{}, err
	}
	return out.role(r)
}

// GetRole reads a role by its id, with its permissions. One that does not
// exist is answered with an error that IsNotFound recognises, to an
// administrator. Every other user gets an error that IsPermissionDenied
// recognises for it, as for a role of a workspace it has no role in.
func (c *Client) GetRole(ctx context.Context, id int64) (Role, error) {
	r := request{
		method: http.MethodGet,
		path:   rolesPath + "get",
		query:  url.Values{fieldRoleID: {strconv.FormatInt(id, 10)}},
		bare:   true,
	}
	var out roleAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return Role{}, err
	}
	return out.role(r)
}

// ListRoles returns the roles of a workspace, those the server created
// with it and those of the direct permissions included. There is no call
// that reads a role by its name: this list is how one is found.
//
// A workspace the server does not have is answered with no roles to an
// administrator, and with an error that IsPermissionDenied recognises to
// everybody else, as every workspace is that the user has no role in.
func (c *Client) ListRoles(ctx context.Context, workspace string) ([]Role, error) {
	var out rolesAnswer
	err := c.call(ctx, request{
		method: http.MethodGet,
		path:   rolesPath + "list",
		query:  url.Values{"workspace": {workspace}},
		bare:   true,
	}, &out)
	if err != nil {
		return nil, err
	}
	return out.roles(), nil
}

// RoleChange is an update of a role. A field that is nil stays as it is on
// the server. The server has no way to take a description away: an empty
// one is stored as an empty text. And it refuses a request that names
// neither field.
type RoleChange struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
}

// UpdateRole renames a role or gives it another description. The role
// keeps its id, its permissions and its holders. A name that another role
// of the workspace has is refused with an error that IsAlreadyExists
// recognises, and the two older tested releases answer a value that does
// not fit its column on PostgreSQL with one that IsBadRequest recognises.
// The workspace of a role is not changed by anything: the server ignores
// one in this request.
func (c *Client) UpdateRole(ctx context.Context, id int64, change RoleChange) error {
	body := struct {
		RoleID int64 `json:"role_id"`
		RoleChange
	}{RoleID: id, RoleChange: change}
	return c.call(ctx, request{
		method:     http.MethodPatch,
		path:       rolesPath + "update",
		body:       body,
		bare:       true,
		idempotent: true,
	}, nil)
}

// DeleteRole removes a role, and with it its permissions and the
// assignments of its holders. The server refuses nothing here, and cannot
// be asked afterwards what went with the role.
func (c *Client) DeleteRole(ctx context.Context, id int64) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       rolesPath + "delete",
		body:       map[string]int64{fieldRoleID: id},
		bare:       true,
		idempotent: true,
	}, nil)
}

// RoleAssignment says that a user holds a role. The server names the user
// by its id here, and by its name nowhere in this answer.
type RoleAssignment struct {
	ID     Int64 `json:"id"`
	RoleID Int64 `json:"role_id"`
	UserID Int64 `json:"user_id"`
}

// ListRoleAssignments returns who holds a role: one assignment for each
// user. They are gone when the role is deleted. The server answers an
// administrator and whoever may manage the workspace of the role, and
// nobody else.
func (c *Client) ListRoleAssignments(ctx context.Context, roleID int64) ([]RoleAssignment, error) {
	var out struct {
		Assignments []RoleAssignment `json:"assignments"`
	}
	err := c.call(ctx, request{
		method: http.MethodGet,
		path:   rolesPath + "users/list",
		query:  url.Values{fieldRoleID: {strconv.FormatInt(roleID, 10)}},
		bare:   true,
	}, &out)
	if err != nil {
		return nil, err
	}
	return out.Assignments, nil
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

// AssignRole gives a user a role, which is in force with the next request
// of that user. A user who holds the role already is answered with an error
// that IsAlreadyExists recognises, and a user or a role that does not exist
// with one that IsNotFound recognises: the answer does not say which of the
// two it is in a form to rely on, so a caller that has to know asks for the
// role. To a user who is not an administrator a role that does not exist is
// refused with an error that IsPermissionDenied recognises. Deleting the
// user, the role or the workspace of the role takes the assignment away.
//
// The server lets every role be given, those of its own included, in which
// it keeps the permissions that one user holds directly: a caller that must
// not hand out those reads the role first.
//
// The answer names the user by its id, which is all the server has of the
// user in the list of the holders of a role.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the user may hold the role: ask for its roles before
// reporting.
func (c *Client) AssignRole(ctx context.Context, username string, roleID int64) (RoleAssignment, error) {
	body := struct {
		Username string `json:"username"`
		RoleID   int64  `json:"role_id"`
	}{Username: username, RoleID: roleID}
	r := request{method: http.MethodPost, path: rolesPath + "assign", body: body, bare: true}
	var out struct {
		Assignment *RoleAssignment `json:"assignment"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return RoleAssignment{}, err
	}
	// A body that is JSON and is not this does not say that the user holds
	// the role.
	if out.Assignment == nil || int64(out.Assignment.RoleID) != roleID || out.Assignment.UserID == 0 {
		return RoleAssignment{}, unexpected(r, errors.New(`the answer has no "assignment" of the role to a user`))
	}
	return *out.Assignment, nil
}

// UnassignRole takes a role away from a user. A user who does not hold the
// role is answered with an error that IsNotFound recognises, and so is a
// user that does not exist; the server does not look for the role at all.
func (c *Client) UnassignRole(ctx context.Context, username string, roleID int64) error {
	body := struct {
		Username string `json:"username"`
		RoleID   int64  `json:"role_id"`
	}{Username: username, RoleID: roleID}
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       rolesPath + "unassign",
		body:       body,
		bare:       true,
		idempotent: true,
	}, nil)
}

// rolePermissionAnswer is the body of the calls that return one permission
// of a role.
type rolePermissionAnswer struct {
	Permission *RolePermission `json:"role_permission"`
}

func (a rolePermissionAnswer) permission(r request) (RolePermission, error) {
	if a.Permission == nil || a.Permission.ID == 0 {
		return RolePermission{}, unexpected(r, errors.New(`the answer has no "role_permission" with an id`))
	}
	return *a.Permission, nil
}

// AddRolePermission gives a role a permission, and returns it as the
// server stored it: the newest tested release rewrites the id of an
// experiment in a pattern as the number it is.
//
// A role that has a permission for the type and the pattern already is
// refused with an error that IsAlreadyExists recognises, whatever the two
// permissions say, and the two older tested releases end it with the words
// of their database. A role that does not exist is answered with an error
// that IsNotFound recognises, to an administrator. A type or a permission
// that the release does not have, and a pattern it does not take for the
// type, is one that IsInvalidParameter recognises, with a sentence that
// lists what it has. What a pattern names need not exist.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the permission may exist: read the role before reporting.
func (c *Client) AddRolePermission(
	ctx context.Context, roleID int64, resourceType, resourcePattern, permission string,
) (RolePermission, error) {
	body := struct {
		RoleID          int64  `json:"role_id"`
		ResourceType    string `json:"resource_type"`
		ResourcePattern string `json:"resource_pattern"`
		Permission      string `json:"permission"`
	}{RoleID: roleID, ResourceType: resourceType, ResourcePattern: resourcePattern, Permission: permission}
	r := request{method: http.MethodPost, path: rolesPath + "permissions/add", body: body, bare: true}
	var out rolePermissionAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return RolePermission{}, err
	}
	return out.permission(r)
}

// SetRolePermission changes what a permission of a role lets its holders
// do. Nothing else of a permission changes: the server ignores a type and
// a pattern in this request. A permission that does not exist is answered
// with an error that IsNotFound recognises, to an administrator.
func (c *Client) SetRolePermission(ctx context.Context, id int64, permission string) error {
	body := struct {
		ID         int64  `json:"role_permission_id"`
		Permission string `json:"permission"`
	}{ID: id, Permission: permission}
	return c.call(ctx, request{
		method:     http.MethodPatch,
		path:       rolesPath + "permissions/update",
		body:       body,
		bare:       true,
		idempotent: true,
	}, nil)
}

// RemoveRolePermission takes a permission away from a role.
func (c *Client) RemoveRolePermission(ctx context.Context, id int64) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       rolesPath + "permissions/remove",
		body:       map[string]int64{fieldRolePermissionID: id},
		bare:       true,
		idempotent: true,
	}, nil)
}
