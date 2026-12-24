package client

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

const usersRoute = " /api/2.0/mlflow/users/"

func userCalls(t *testing.T) []apiCall {
	t.Helper()
	empty := testdata(t, "empty.json")
	return []apiCall{
		{
			name: "CreateUser", route: "POST" + usersRoute + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateUser(ctx, "probe-user", "probe-password-1234")
				return err
			},
			wantBody: `{"password":"probe-password-1234","username":"probe-user"}`,
			success:  testdata(t, "user-create.json"), bare: true,
		},
		{
			name: "GetUser", route: "GET" + usersRoute + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetUser(ctx, "probe-user")
				return err
			},
			wantQuery: "username=probe-user", success: testdata(t, "user-get.json"), repeated: true, bare: true,
		},
		{
			name: "SetUserPassword", route: "PATCH" + usersRoute + "update-password",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetUserPassword(ctx, "probe-user", "probe-password-1234")
			},
			wantBody: `{"password":"probe-password-1234","username":"probe-user"}`,
			success:  empty, repeated: true, bare: true,
		},
		{
			name: "SetUserAdmin", route: "PATCH" + usersRoute + "update-admin",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetUserAdmin(ctx, "probe-user", true)
			},
			// The flag is a boolean on the wire: the server answers a text
			// with the error of its database.
			wantBody: `{"username":"probe-user","is_admin":true}`, success: empty, repeated: true, bare: true,
		},
		{
			name: "DeleteUser", route: "DELETE" + usersRoute + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteUser(ctx, "probe-user")
			},
			wantBody: `{"username":"probe-user"}`, success: empty, repeated: true, bare: true,
		},
	}
}

// The calls about users belong to no workspace and are sent without the
// header: with the header of a workspace the server does not have, every
// route answers that the workspace is missing, the read of a user included.
func TestUserRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, userCalls(t))
}

func TestUserFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, userCalls(t))
}

func TestCreateUser(t *testing.T) {
	t.Parallel()
	const route = "POST" + usersRoute + "create"
	const call = "POST /api/2.0/mlflow/users/create: HTTP "
	tests := []struct {
		name   string
		answer reply
		want   User
		is     func(error) bool // nil: success
		// wantError is the whole text of the error, when it is given.
		wantError string
	}{
		{
			name:   "created",
			answer: reply{status: 200, body: testdata(t, "user-create.json")},
			want:   User{ID: 2, Username: "probe-user"},
		},
		{
			name:   "created, the id as a string",
			answer: reply{status: 200, body: `{"user":{"id":"2","is_admin":true,"username":"probe-user"}}`},
			want:   User{ID: 2, Username: "probe-user", IsAdmin: true},
		},
		{
			name:      "the name is taken",
			answer:    reply{status: 400, body: testdata(t, "user-already-exists.json")},
			is:        IsAlreadyExists,
			wantError: call + "400 RESOURCE_ALREADY_EXISTS: User (username=probe-user) already exists.",
		},
		{
			// The two older tested releases add the statement of the
			// database, whose parameters are the hash of the password that
			// was sent. The client cuts the message before it.
			name:   "the name is taken, with the statement of SQLite",
			answer: reply{status: 400, body: testdata(t, "user-already-exists-3.14.0.json")},
			is:     IsAlreadyExists,
			wantError: call + "400 RESOURCE_ALREADY_EXISTS: User (username=probe-user) already exists. Error: " +
				"(sqlite3.IntegrityError) UNIQUE constraint failed: users.username",
		},
		{
			name:   "the name is taken, with the statement of PostgreSQL",
			answer: reply{status: 400, body: testdata(t, "user-already-exists-postgres-3.15.2.json")},
			is:     IsAlreadyExists,
		},
		{
			name:      "a password of eleven characters",
			answer:    reply{status: 400, body: testdata(t, "user-password-too-short.json")},
			is:        IsInvalidParameter,
			wantError: call + "400 INVALID_PARAMETER_VALUE: Password must be at least 12 characters.",
		},
		{
			name:      "a password of eleven characters, on the oldest tested release",
			answer:    reply{status: 400, body: testdata(t, "user-password-too-short-3.14.0.json")},
			is:        IsInvalidParameter,
			wantError: call + "400 INVALID_PARAMETER_VALUE: Password must be a string longer than 12 characters.",
		},
		{
			// In plain text, not as an MLflow error.
			name:      "an empty name",
			answer:    reply{status: 400, body: testdata(t, "user-name-empty.txt")},
			is:        func(err error) bool { return IsNotMLflow(err) && !IsAmbiguousWrite(err) },
			wantError: call + "400, and the body is not an MLflow error: Username and password cannot be empty.",
		},
		{
			name:      "a name of 256 characters",
			answer:    reply{status: 400, body: testdata(t, "user-name-too-long.json")},
			is:        IsInvalidParameter,
			wantError: call + "400 INVALID_PARAMETER_VALUE: 'Username' exceeds the maximum length of 255 characters",
		},
		{
			// The two older tested releases leave the length to the
			// database, whose statement has the hash as well.
			name:   "a name of 256 characters, PostgreSQL on an older tested release",
			answer: reply{status: 400, body: testdata(t, "user-name-too-long-postgres-3.15.2.json")},
			is:     IsBadRequest,
			wantError: call + "400 BAD_REQUEST: (psycopg2.errors.StringDataRightTruncation) value too long for type " +
				"character varying(255)",
		},
		{
			name:   "not an administrator",
			answer: reply{status: 403, body: testdata(t, "forbidden.txt")},
			is:     IsPermissionDenied,
		},
		{
			name:   "no auth app",
			answer: reply{status: 404, body: testdata(t, "missing-route.html")},
			is:     IsRouteMissing,
		},
		{
			// A success that is not in MLflow's words says nothing about
			// what the server did with the request.
			name:   "a success without a user",
			answer: reply{status: 200, body: `{}`},
			is:     IsAmbiguousWrite,
		},
		{
			// A user without a name is no user that a later call could name.
			name:   "a success with a user that has no name",
			answer: reply{status: 200, body: `{"user":{"id":2,"is_admin":false}}`},
			is:     IsAmbiguousWrite,
		},
		{
			name:   "the login page of a proxy",
			answer: reply{status: 200, body: "<html><title>Sign in</title></html>"},
			is:     IsAmbiguousWrite,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			got, err := c.CreateUser(t.Context(), "probe-user", "probe-password-1234")
			switch {
			case tc.is == nil && (err != nil || got != tc.want):
				t.Fatalf("CreateUser() = %+v, %v; want %+v", got, err, tc.want)
			case tc.is != nil && !tc.is(err):
				t.Fatalf("CreateUser() = %v, not the expected class of error", err)
			}
			if tc.wantError != "" && err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
			}
			if err != nil {
				// Neither the password that was sent nor its hash.
				for _, secret := range []string{"probe-password-1234", "scrypt", "[SQL", "parameters"} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("the error holds %q: %v", secret, err)
					}
				}
			}
			if count := server.count(http.MethodPost, "/api/2.0/mlflow/users/create"); count != 1 {
				t.Errorf("the create was sent %d times, want once", count)
			}
		})
	}
}

func TestGetUser(t *testing.T) {
	t.Parallel()
	const route = "GET" + usersRoute + "get"
	tests := []struct {
		name   string
		answer reply
		want   User
		is     func(error) bool // nil: success
	}{
		{
			name: "a user", answer: reply{status: 200, body: testdata(t, "user-get.json")},
			want: User{ID: 2, Username: "probe-user"},
		},
		{
			name: "an administrator", answer: reply{status: 200, body: testdata(t, "user-get-admin.json")},
			want: User{ID: 2, Username: "probe-user", IsAdmin: true},
		},
		{
			name: "no such user", answer: reply{status: 404, body: testdata(t, "user-not-found.json")},
			is: IsNotFound,
		},
		{
			// What a user who is not an administrator gets for every name
			// but its own, also for one that nobody has: never "gone".
			name: "refused", answer: reply{status: 403, body: testdata(t, "forbidden.txt")},
			is: func(err error) bool { return IsPermissionDenied(err) && !IsNotFound(err) },
		},
		{
			name: "no auth app", answer: reply{status: 404, body: testdata(t, "missing-route.html")},
			is: func(err error) bool { return IsRouteMissing(err) && !IsNotFound(err) },
		},
		{
			name: "an answer without a user", answer: reply{status: 200, body: `{"user":null}`},
			is: func(err error) bool {
				_, unexpected := errors.AsType[*AnswerError](err)
				return unexpected && !IsAmbiguousWrite(err) && !IsNotFound(err)
			},
		},
		{
			name: "an answer with a user that has no name", answer: reply{status: 200, body: `{"user":{"id":2,"is_admin":false}}`},
			is: func(err error) bool {
				_, unexpected := errors.AsType[*AnswerError](err)
				return unexpected && !IsAmbiguousWrite(err) && !IsNotFound(err)
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = tc.answer
			c, _ := newTestClient(t, newFake(t, routes).URL)

			got, err := c.GetUser(t.Context(), "probe-user")
			switch {
			case tc.is == nil && (err != nil || got != tc.want):
				t.Fatalf("GetUser() = %+v, %v; want %+v", got, err, tc.want)
			case tc.is != nil && !tc.is(err):
				t.Fatalf("GetUser() = %v, not the expected class of error", err)
			}
		})
	}
}

// A name is sent as it is: the server compares it exactly, and takes white
// space, a slash and a colon for parts of it.
func TestUserNameIsSentAsItIs(t *testing.T) {
	t.Parallel()
	const name = " team a/data:science "
	routes := authServer(t)
	routes["GET"+usersRoute+"get"] = reply{
		status: 200, body: `{"user":{"id":7,"is_admin":false,"username":" team a/data:science "}}`,
	}
	server := newFake(t, routes)
	c, _ := newTestClient(t, server.URL)

	got, err := c.GetUser(t.Context(), name)
	if err != nil || got.Username != name {
		t.Fatalf("GetUser() = %+v, %v; want the user %q", got, err, name)
	}
	requests := server.seenRequests()
	if sent, want := requests[len(requests)-1].query, "username=+team+a%2Fdata%3Ascience+"; sent != want {
		t.Errorf("query = %q, want %q", sent, want)
	}
}

func TestSetUserPassword(t *testing.T) {
	t.Parallel()
	const route = "PATCH" + usersRoute + "update-password"
	tests := []struct {
		name   string
		answer reply
		is     func(error) bool // nil: success
	}{
		{name: "changed", answer: reply{status: 200, body: testdata(t, "empty.json")}},
		{name: "no such user", answer: reply{status: 404, body: testdata(t, "user-not-found.json")}, is: IsNotFound},
		{
			// From 3.18.1; the two older tested releases store it.
			name: "too short", answer: reply{status: 400, body: testdata(t, "user-password-too-short.json")},
			is: IsInvalidParameter,
		},
		{
			// The user the client logs in as: the server wants the current
			// password too.
			name: "one's own", answer: reply{status: 400, body: testdata(t, "user-own-password.json")},
			is: IsInvalidParameter,
		},
		{name: "not an administrator", answer: reply{status: 403, body: testdata(t, "forbidden.txt")}, is: IsPermissionDenied},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = tc.answer
			c, _ := newTestClient(t, newFake(t, routes).URL)

			err := c.SetUserPassword(t.Context(), "probe-user", "probe-password-1234")
			switch {
			case tc.is == nil && err != nil:
				t.Fatalf("SetUserPassword() = %v", err)
			case tc.is != nil && !tc.is(err):
				t.Fatalf("SetUserPassword() = %v, not the expected class of error", err)
			}
			if err != nil && strings.Contains(err.Error(), "probe-password-1234") {
				t.Errorf("the error holds the password: %v", err)
			}
		})
	}
}

func TestSetUserAdmin(t *testing.T) {
	t.Parallel()
	const route = "PATCH" + usersRoute + "update-admin"
	tests := []struct {
		name     string
		isAdmin  bool
		answer   reply
		wantBody string
		is       func(error) bool // nil: success
	}{
		{
			name: "made an administrator", isAdmin: true, answer: reply{status: 200, body: testdata(t, "empty.json")},
			wantBody: `{"username":"probe-user","is_admin":true}`,
		},
		{
			// A flag that is false is in the request, not left out of it.
			name: "no administrator any more", answer: reply{status: 200, body: testdata(t, "empty.json")},
			wantBody: `{"username":"probe-user","is_admin":false}`,
		},
		{
			name: "no such user", isAdmin: true, answer: reply{status: 404, body: testdata(t, "user-not-found.json")},
			wantBody: `{"username":"probe-user","is_admin":true}`, is: IsNotFound,
		},
		{
			name: "not an administrator", isAdmin: true, answer: reply{status: 403, body: testdata(t, "forbidden.txt")},
			wantBody: `{"username":"probe-user","is_admin":true}`, is: IsPermissionDenied,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			err := c.SetUserAdmin(t.Context(), "probe-user", tc.isAdmin)
			switch {
			case tc.is == nil && err != nil:
				t.Fatalf("SetUserAdmin() = %v", err)
			case tc.is != nil && !tc.is(err):
				t.Fatalf("SetUserAdmin() = %v, not the expected class of error", err)
			}
			requests := server.seenRequests()
			if sent := requests[len(requests)-1].body; sent != tc.wantBody {
				t.Errorf("body = %s, want %s", sent, tc.wantBody)
			}
		})
	}
}

func TestDeleteUser(t *testing.T) {
	t.Parallel()
	const route = "DELETE" + usersRoute + "delete"
	tests := []struct {
		name   string
		answer reply
		is     func(error) bool // nil: success
	}{
		{name: "deleted", answer: reply{status: 200, body: testdata(t, "empty.json")}},
		{name: "already gone", answer: reply{status: 404, body: testdata(t, "user-not-found.json")}, is: IsNotFound},
		{
			// The user the client logs in as.
			name: "oneself", answer: reply{status: 400, body: testdata(t, "user-delete-self.json")},
			is: func(err error) bool { return IsBadRequest(err) && !IsAmbiguousWrite(err) },
		},
		{name: "not an administrator", answer: reply{status: 403, body: testdata(t, "forbidden.txt")}, is: IsPermissionDenied},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			err := c.DeleteUser(t.Context(), "probe-user")
			if tc.is == nil && err != nil {
				t.Fatalf("DeleteUser() = %v", err)
			}
			if tc.is != nil && !tc.is(err) {
				t.Fatalf("DeleteUser() = %v, not the expected class of error", err)
			}
			requests := server.seenRequests()
			sent := requests[len(requests)-1]
			if sent.method != http.MethodDelete || sent.path != "/api/2.0/mlflow/users/delete" {
				t.Errorf("request = %s %s", sent.method, sent.path)
			}
			if want := `{"username":"probe-user"}`; sent.body != want {
				t.Errorf("body = %s, want %s", sent.body, want)
			}
		})
	}
}
