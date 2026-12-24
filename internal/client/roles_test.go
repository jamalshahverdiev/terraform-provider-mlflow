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
			name: "ListUserRoles", route: "GET /api/3.0/mlflow/users/roles/list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListUserRoles(ctx, "probe-user")
				return err
			},
			wantQuery: "username=probe-user", success: testdata(t, "user-roles-list.json"), repeated: true, bare: true,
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
				{ID: 1, Name: "admin", Workspace: "probe-ws", Permissions: []RolePermission{
					{ResourceType: "workspace", ResourcePattern: "*", Permission: "MANAGE"},
				}},
				{ID: 2, Name: MemberRole, Workspace: "probe-ws", Permissions: []RolePermission{
					{ResourceType: "workspace", ResourcePattern: "*", Permission: "USE"},
				}},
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
			if err != nil || !slices.EqualFunc(got, tc.want, sameRole) {
				t.Fatalf("ListRoles() = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}

func sameRole(a, b Role) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Workspace == b.Workspace && slices.Equal(a.Permissions, b.Permissions)
}

func TestListUserRoles(t *testing.T) {
	t.Parallel()
	const route = "GET /api/3.0/mlflow/users/roles/list"
	tests := []struct {
		name   string
		answer reply
		want   []Role
		is     func(error) bool // nil: success
	}{
		{
			// A member of a workspace who created an experiment and a
			// registered model there: the role it was given, and the role
			// of its own in which the server keeps what it holds directly.
			name: "a role and direct permissions", answer: reply{status: 200, body: testdata(t, "user-roles-list.json")},
			want: []Role{
				{ID: 5, Name: MemberRole, Workspace: "probe-ws", Permissions: []RolePermission{
					{ResourceType: "workspace", ResourcePattern: "*", Permission: "USE"},
				}},
				{ID: 6, Name: "__user_2__", Workspace: "probe-ws", Permissions: []RolePermission{
					{ResourceType: "experiment", ResourcePattern: "42", Permission: "MANAGE"},
					{ResourceType: "registered_model", ResourcePattern: "probe-model", Permission: "MANAGE"},
				}},
			},
		},
		{name: "nothing", answer: reply{status: 200, body: testdata(t, "user-roles-list-empty.json")}, want: []Role{}},
		{name: "no such user", answer: reply{status: 404, body: testdata(t, "user-not-found.json")}, is: IsNotFound},
		{
			// For every user but oneself, to a user who is not an
			// administrator.
			name: "refused", answer: reply{status: 403, body: testdata(t, "forbidden.txt")},
			is: func(err error) bool { return IsPermissionDenied(err) && !IsNotFound(err) },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = tc.answer
			c, _ := newTestClient(t, newFake(t, routes).URL)

			got, err := c.ListUserRoles(t.Context(), "probe-user")
			switch {
			case tc.is == nil && (err != nil || !slices.EqualFunc(got, tc.want, sameRole)):
				t.Fatalf("ListUserRoles() = %+v, %v; want %+v", got, err, tc.want)
			case tc.is != nil && !tc.is(err):
				t.Fatalf("ListUserRoles() = %v, not the expected class of error", err)
			}
		})
	}
}

// The roles of a user as a real server listed them: the one that an
// assignment gave, and the one of the server's own for what the user holds
// directly.
func TestRoleDirect(t *testing.T) {
	t.Parallel()
	routes := authServer(t)
	routes["GET /api/3.0/mlflow/users/roles/list"] = reply{status: 200, body: testdata(t, "user-roles-list.json")}
	c, _ := newTestClient(t, newFake(t, routes).URL)
	roles, err := c.ListUserRoles(t.Context(), "probe-user")
	if err != nil || len(roles) != 2 {
		t.Fatalf("ListUserRoles() = %+v, %v; want two roles", roles, err)
	}
	if roles[0].Direct() {
		t.Errorf("the role %q is taken for the one of the direct permissions", roles[0].Name)
	}
	if !roles[1].Direct() {
		t.Errorf("the role %q is not taken for the one of the direct permissions", roles[1].Name)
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
