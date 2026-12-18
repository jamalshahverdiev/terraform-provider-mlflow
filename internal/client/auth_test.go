package client

import (
	"context"
	"net/http"
	"testing"
)

func userCalls(t *testing.T) []apiCall {
	t.Helper()
	return []apiCall{
		{
			name: "CreateUser", route: "POST /api/2.0/mlflow/users/create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateUser(ctx, "probe-user", "probe-password-1234")
				return err
			},
			wantBody: `{"password":"probe-password-1234","username":"probe-user"}`,
			success:  `{"user":{"id":2,"is_admin":false,"username":"probe-user"}}`,
		},
		{
			name: "DeleteUser", route: "DELETE /api/2.0/mlflow/users/delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteUser(ctx, "probe-user")
			},
			wantBody: `{"username":"probe-user"}`, success: testdata(t, "empty.json"), repeated: true,
		},
	}
}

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
	const route = "POST /api/2.0/mlflow/users/create"
	tests := []struct {
		name   string
		answer reply
		want   User
		is     func(error) bool // nil: success
	}{
		{
			name:   "created, the id as a number",
			answer: reply{status: 200, body: `{"user":{"id":2,"is_admin":false,"username":"probe-user"}}`},
			want:   User{ID: 2, Username: "probe-user"},
		},
		{
			name:   "created, the id as a string",
			answer: reply{status: 200, body: `{"user":{"id":"2","is_admin":true,"username":"probe-user"}}`},
			want:   User{ID: 2, Username: "probe-user", IsAdmin: true},
		},
		{
			name:   "the name is taken",
			answer: reply{status: 400, body: testdata(t, "user-already-exists-3.14.0.json")},
			is:     IsAlreadyExists,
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
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			got, err := c.CreateUser(t.Context(), "probe-user", "probe-password-1234")
			if tc.is != nil {
				if !tc.is(err) {
					t.Fatalf("CreateUser() = %v, not the expected class of error", err)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("CreateUser() = %+v, %v; want %+v", got, err, tc.want)
			}
			requests := server.seenRequests()
			sent := requests[len(requests)-1]
			if sent.method != http.MethodPost || sent.path != "/api/2.0/mlflow/users/create" {
				t.Errorf("request = %s %s", sent.method, sent.path)
			}
			if want := `{"password":"probe-password-1234","username":"probe-user"}`; sent.body != want {
				t.Errorf("body = %s, want %s", sent.body, want)
			}
		})
	}
}

func TestDeleteUser(t *testing.T) {
	t.Parallel()
	const route = "DELETE /api/2.0/mlflow/users/delete"
	tests := []struct {
		name   string
		answer reply
		is     func(error) bool // nil: success
	}{
		{name: "deleted", answer: reply{status: 200, body: "{}\n"}},
		{
			name: "already gone",
			answer: reply{status: 404, body: `{"error_code": "RESOURCE_DOES_NOT_EXIST", ` +
				`"message": "User with username=probe-user not found"}`},
			is: IsNotFound,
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
