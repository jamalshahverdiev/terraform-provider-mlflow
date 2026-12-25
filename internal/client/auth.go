package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// User is an account of MLflow's basic-auth app. Its name is what every
// call names it by, and nothing changes it. The id is a number the server
// gives it: other objects of the app are named after it, such as the roles
// that hold the permissions the user was given directly. A database may
// give the id of a user that was deleted to the next one, so the id alone
// does not say which account it is.
type User struct {
	ID       Int64  `json:"id"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
}

// userAnswer is the body of the calls that return a user.
type userAnswer struct {
	User *User `json:"user"`
}

// user checks that the answer holds a user. A body that is JSON and is not
// this would otherwise read as a user without a name, and to a create it is
// an answer that does not say whether the user was made.
func (a userAnswer) user(r request) (User, error) {
	if a.User == nil || a.User.Username == "" {
		return User{}, unexpected(r, errors.New(`the answer has no "user" with a name`))
	}
	return *a.User, nil
}

const usersPath = api2 + "/users/"

// fieldUsername is the name of a user in every request that names one.
const fieldUsername = "username"

// CreateUser adds an account that is not an administrator: the server
// ignores an admin flag in this request, and SetUserAdmin sets it
// afterwards. The server accepts passwords of at least twelve characters,
// and a name that is taken is refused with an error that IsAlreadyExists
// recognises.
//
// Like every call about users it belongs to no workspace and is sent
// without one: with the header of a workspace the server does not have,
// every route answers that the workspace is missing.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the user may exist: read it by its name before reporting.
func (c *Client) CreateUser(ctx context.Context, username, password string) (User, error) {
	r := request{
		method: http.MethodPost,
		path:   usersPath + "create",
		body:   map[string]string{fieldUsername: username, "password": password},
		bare:   true,
	}
	var out userAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return User{}, err
	}
	return out.user(r)
}

// GetUser reads an account by its name, which the server compares exactly,
// white space and the case of the letters included. One that does not exist
// is answered with an error that IsNotFound recognises. The basic-auth app
// lets a user who is not an administrator read itself and nobody else: for
// every other name, one that nobody has included, such a user gets an error
// that IsPermissionDenied recognises.
func (c *Client) GetUser(ctx context.Context, username string) (User, error) {
	r := request{
		method: http.MethodGet,
		path:   usersPath + "get",
		query:  url.Values{fieldUsername: {username}},
		bare:   true,
	}
	var out userAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return User{}, err
	}
	return out.user(r)
}

// SetUserPassword gives an account another password. The newest tested
// release holds it to the twelve characters of a create, and the two older
// ones store whatever they are given, an empty one included: the caller
// checks the length.
//
// It is for the password of somebody else. For the user the client logs in
// as, the server asks for the current password as well, and answers this
// request with an error that IsInvalidParameter recognises.
func (c *Client) SetUserPassword(ctx context.Context, username, password string) error {
	return c.call(ctx, request{
		method:     http.MethodPatch,
		path:       usersPath + "update-password",
		body:       map[string]string{fieldUsername: username, "password": password},
		bare:       true,
		idempotent: true,
	}, nil)
}

// SetUserAdmin makes an account an administrator, or takes that away. The
// server does it for every account, the one the client logs in as and the
// last administrator included.
func (c *Client) SetUserAdmin(ctx context.Context, username string, isAdmin bool) error {
	body := struct {
		Username string `json:"username"`
		IsAdmin  bool   `json:"is_admin"`
	}{Username: username, IsAdmin: isAdmin}
	return c.call(ctx, request{
		method:     http.MethodPatch,
		path:       usersPath + "update-admin",
		body:       body,
		bare:       true,
		idempotent: true,
	}, nil)
}

// DeleteUser removes an account, and with it the roles it was given and
// the permissions it held directly. What the user created stays. The server
// refuses the account the client logs in as, with an error that
// IsBadRequest recognises.
func (c *Client) DeleteUser(ctx context.Context, username string) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       usersPath + "delete",
		body:       map[string]string{fieldUsername: username},
		bare:       true,
		idempotent: true,
	}, nil)
}

// userPermissionsPath is where the server takes the permissions that a
// single user holds directly.
const userPermissionsPath = api3 + "/users/permissions/"

// userPermission names what a permission of a single user is for. The
// server calls the pattern of such a permission "resource_id" in these
// requests, and "resource_pattern" wherever it lists what it stored.
type userPermission struct {
	Username     string `json:"username"`
	ResourceType string `json:"resource_type"`
	ResourceID   string `json:"resource_id"`
	Permission   string `json:"permission,omitempty"`
}

// GrantUserPermission gives a single user a permission for the objects of
// a type that a pattern selects: "*" for all of them, or the id or the name
// of one. The server keeps it as a permission of a role of its own, named
// after the id of the user, in the workspace of the request, and makes that
// role when the user has none there: ListUserRoles has it, with the id of
// the permission. The call belongs to a workspace, unlike the other calls
// about users, and a workspace that is not the one of the object gives the
// user nothing.
//
// A user who holds a permission for the type and the pattern already is
// refused with an error that IsAlreadyExists recognises, whatever the two
// permissions say, and so is the creator of an object, who holds one for it
// without anybody's doing. A user that does not exist is answered with an
// error that IsNotFound recognises. A type or a permission that the release
// does not have, the type of a workspace, and what the server does not let
// a user who is not an administrator grant, is one that IsInvalidParameter
// recognises. What a pattern names need not exist.
//
// The answer is empty. The request is never sent twice: after an error that
// IsAmbiguousWrite recognises the user may hold the permission, so ask for
// its roles before reporting.
func (c *Client) GrantUserPermission(
	ctx context.Context, username, resourceType, resourcePattern, permission string,
) error {
	return c.call(ctx, request{
		method: http.MethodPost,
		path:   userPermissionsPath + "grant",
		body: userPermission{
			Username: username, ResourceType: resourceType, ResourceID: resourcePattern, Permission: permission,
		},
	}, nil)
}

// RevokeUserPermission takes away the permission that a single user holds
// directly for a type and a pattern, in the workspace of the request. A
// user who holds none there is answered with an error that IsNotFound
// recognises, and so is a user that does not exist. The role in which the
// server kept the permission stays, also when it holds nothing any more.
//
// The server takes this as a POST. It is sent again after MLflow's 503, as
// a delete is: taking away what is gone changes nothing.
func (c *Client) RevokeUserPermission(ctx context.Context, username, resourceType, resourcePattern string) error {
	return c.call(ctx, request{
		method:     http.MethodPost,
		path:       userPermissionsPath + "revoke",
		body:       userPermission{Username: username, ResourceType: resourceType, ResourceID: resourcePattern},
		idempotent: true,
	}, nil)
}
