package client

import (
	"context"
	"net/http"
)

// User is an account of MLflow's basic-auth app.
type User struct {
	ID       Int64  `json:"id"`
	Username string `json:"username"`
	IsAdmin  bool   `json:"is_admin"`
}

// CreateUser adds an account that is not an administrator. The server
// accepts passwords of at least twelve characters.
func (c *Client) CreateUser(ctx context.Context, username, password string) (User, error) {
	var out struct {
		User User `json:"user"`
	}
	err := c.call(ctx, request{
		method: http.MethodPost,
		path:   api2 + "/users/create",
		body:   map[string]string{"username": username, "password": password},
	}, &out)
	return out.User, err
}

// DeleteUser removes an account.
func (c *Client) DeleteUser(ctx context.Context, username string) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       api2 + "/users/delete",
		body:       map[string]string{"username": username},
		idempotent: true,
	}, nil)
}
