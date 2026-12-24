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
