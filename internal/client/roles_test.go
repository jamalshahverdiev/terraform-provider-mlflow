package client

import (
	"context"
	"slices"
	"testing"
)

func roleCalls(t *testing.T) []apiCall {
	t.Helper()
	return []apiCall{
		{
			name: "ListRoles", route: "GET /api/3.0/mlflow/roles/list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListRoles(ctx, "probe-ws")
				return err
			},
			wantQuery: "workspace=probe-ws", success: testdata(t, "roles-list.json"), repeated: true, bare: true,
		},
		{
			name: "AssignRole", route: "POST /api/3.0/mlflow/roles/assign",
			invoke: func(ctx context.Context, c *Client) error {
				return c.AssignRole(ctx, "probe-user", 2)
			},
			// The id of a role is a number on the wire.
			wantBody: `{"username":"probe-user","role_id":2}`, success: testdata(t, "role-assign.json"), bare: true,
		},
	}
}

// The calls about roles name their workspace in a parameter and are sent
// without the header: with the header of a workspace the server does not
// have, every route answers that the workspace is missing.
func TestRoleRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, roleCalls(t))
}

func TestRoleFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, roleCalls(t))
}

func TestListRoles(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		answer string
		want   []Role
	}{
		{
			// A workspace as the server creates it: with the role of its
			// administrators and the role of its members.
			name: "the roles of a new workspace", answer: testdata(t, "roles-list.json"),
			want: []Role{
				{ID: 1, Name: "admin", Workspace: "probe-ws"},
				{ID: 2, Name: MemberRole, Workspace: "probe-ws"},
			},
		},
		{
			// Also the answer for a workspace the server does not have.
			name: "no roles", answer: `{"roles":[]}` + "\n", want: []Role{},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["GET /api/3.0/mlflow/roles/list"] = reply{status: 200, body: tc.answer}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			got, err := c.ListRoles(t.Context(), "probe-ws")
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("ListRoles() = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func TestAssignRoleAnswers(t *testing.T) {
	t.Parallel()
	const call = "POST /api/3.0/mlflow/roles/assign: HTTP "
	tests := []struct {
		name      string
		status    int
		body      string
		is        func(error) bool
		wantError string
	}{
		{
			name: "the user holds the role already", status: 400, body: "role-assign-already-exists.json",
			is:        IsAlreadyExists,
			wantError: call + "400 RESOURCE_ALREADY_EXISTS: User role assignment (user_id=2, role_id=2) already exists",
		},
		{
			name: "no such user", status: 404, body: "role-assign-user-not-found.json", is: IsNotFound,
			wantError: call + "404 RESOURCE_DOES_NOT_EXIST: User with username=probe-nobody not found",
		},
		{
			name: "no such role", status: 404, body: "role-assign-role-not-found.json", is: IsNotFound,
			wantError: call + "404 RESOURCE_DOES_NOT_EXIST: Role with id=99999 not found",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["POST /api/3.0/mlflow/roles/assign"] = reply{status: tc.status, body: testdata(t, tc.body)}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			err := c.AssignRole(t.Context(), "probe-user", 2)
			if err == nil || !tc.is(err) {
				t.Fatalf("AssignRole() = %v, not the expected class of error", err)
			}
			if err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
			}
		})
	}
}
