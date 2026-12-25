package client

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func roleCalls(t *testing.T) []apiCall {
	t.Helper()
	const roles = " /api/3.0/mlflow/roles/"
	empty := testdata(t, "empty.json")
	description := "Reads and edits"
	return []apiCall{
		{
			name: "CreateRole", route: "POST" + roles + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateRole(ctx, RoleSettings{
					Name: "probe-role", Workspace: "probe-ws", Description: "Reads the experiments of the team",
				})
				return err
			},
			wantBody: `{"name":"probe-role","workspace":"probe-ws","description":"Reads the experiments of the team"}`,
			success:  testdata(t, "role-create.json"), bare: true,
		},
		{
			name: "GetRole", route: "GET" + roles + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetRole(ctx, 3)
				return err
			},
			wantQuery: "role_id=3", success: testdata(t, "role-get.json"), repeated: true, bare: true,
		},
		{
			name: "ListRoles", route: "GET" + roles + "list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListRoles(ctx, "probe-ws")
				return err
			},
			wantQuery: "workspace=probe-ws", success: testdata(t, "roles-list.json"), repeated: true, bare: true,
		},
		{
			name: "UpdateRole", route: "PATCH" + roles + "update",
			invoke: func(ctx context.Context, c *Client) error {
				name := "probe-renamed"
				return c.UpdateRole(ctx, 3, RoleChange{Name: &name, Description: &description})
			},
			// The id of a role is a number on the wire.
			wantBody: `{"role_id":3,"name":"probe-renamed","description":"Reads and edits"}`,
			success:  testdata(t, "role-update.json"), repeated: true, bare: true,
		},
		{
			name: "DeleteRole", route: "DELETE" + roles + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteRole(ctx, 3)
			},
			// In a body: the routes of the app take the parameters of a
			// delete there as well as in the query.
			wantBody: `{"role_id":3}`, success: empty, repeated: true, bare: true,
		},
		{
			name: "ListRoleAssignments", route: "GET" + roles + "users/list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListRoleAssignments(ctx, 3)
				return err
			},
			wantQuery: "role_id=3", success: testdata(t, "role-assignments-list.json"), repeated: true, bare: true,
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
			name: "AssignRole", route: "POST" + roles + "assign",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.AssignRole(ctx, "probe-user", 2)
				return err
			},
			wantBody: `{"username":"probe-user","role_id":2}`, success: testdata(t, "role-assign.json"), bare: true,
		},
		{
			name: "UnassignRole", route: "DELETE" + roles + "unassign",
			invoke: func(ctx context.Context, c *Client) error {
				return c.UnassignRole(ctx, "probe-user", 2)
			},
			wantBody: `{"username":"probe-user","role_id":2}`, success: empty, repeated: true, bare: true,
		},
		{
			name: "AddRolePermission", route: "POST" + roles + "permissions/add",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.AddRolePermission(ctx, 3, "experiment", "*", "READ")
				return err
			},
			wantBody: `{"role_id":3,"resource_type":"experiment","resource_pattern":"*","permission":"READ"}`,
			success:  testdata(t, "role-permission-add.json"), bare: true,
		},
		{
			name: "SetRolePermission", route: "PATCH" + roles + "permissions/update",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetRolePermission(ctx, 3, "MANAGE")
			},
			wantBody: `{"role_permission_id":3,"permission":"MANAGE"}`,
			success:  testdata(t, "role-permission-update.json"), repeated: true, bare: true,
		},
		{
			name: "RemoveRolePermission", route: "DELETE" + roles + "permissions/remove",
			invoke: func(ctx context.Context, c *Client) error {
				return c.RemoveRolePermission(ctx, 3)
			},
			wantBody: `{"role_permission_id":3}`, success: empty, repeated: true, bare: true,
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
				{
					ID: 1, Name: ManagerRole, Workspace: "probe-ws", Description: "Full MANAGE authority over the workspace.",
					Permissions: []RolePermission{
						{ID: 1, RoleID: 1, ResourceType: "workspace", ResourcePattern: "*", Permission: "MANAGE"},
					},
				},
				{
					ID: 2, Name: MemberRole, Workspace: "probe-ws", Description: memberRoleDescription,
					Permissions: []RolePermission{
						{ID: 2, RoleID: 2, ResourceType: "workspace", ResourcePattern: "*", Permission: "USE"},
					},
				},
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

// memberRoleDescription is what the newest tested release says of the role
// it makes for the members of a workspace.
const memberRoleDescription = "Read every resource in the workspace and create new experiments and registered " +
	"models; the creator-as-owner mechanism grants MANAGE on what you create, with no write or delete access to " +
	"resources owned by other users."

func sameRole(a, b Role) bool {
	return a.ID == b.ID && a.Name == b.Name && a.Workspace == b.Workspace && a.Description == b.Description &&
		slices.Equal(a.Permissions, b.Permissions)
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
				{
					ID: 5, Name: MemberRole, Workspace: "probe-ws", Description: memberRoleDescription,
					Permissions: []RolePermission{
						{ID: 196, RoleID: 5, ResourceType: "workspace", ResourcePattern: "*", Permission: "USE"},
					},
				},
				{ID: 6, Name: "__user_2__", Workspace: "probe-ws", Permissions: []RolePermission{
					{ID: 197, RoleID: 6, ResourceType: "experiment", ResourcePattern: "42", Permission: "MANAGE"},
					{ID: 198, RoleID: 6, ResourceType: "registered_model", ResourcePattern: "probe-model", Permission: "MANAGE"},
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
	// The server keeps the start of a name for its own roles, and compares
	// it exactly: the same text further on in a name, or in other letters,
	// is a part of a name like any other.
	for name, want := range map[string]bool{
		"__user_7__": true, "__user_": true, "team__user_7__": false, "__USER_7__": false, "_user_7__": false, "user": false,
	} {
		if got := (Role{Name: name}).Direct(); got != want {
			t.Errorf("Role{Name: %q}.Direct() = %t, want %t", name, got, want)
		}
	}
	// The name of such a role is all that an answer about the roles of a
	// user tells of the account: the id, written as the server gives one out.
	if id, found := roles[1].DirectUser(); !found || id != 2 {
		t.Errorf("the role %q is of the user %d, found %t; want the user 2", roles[1].Name, id, found)
	}
	for name, want := range map[string]int64{
		"__user_7__": 7, "__user_1234567890__": 1234567890, "__user_": 0, "__user___": 0, "__user_7": 0, "__user_07__": 0,
		"__user_0__": 0, "__user_-7__": 0, "__user_+7__": 0, "__user_7_": 0, "__user_7x__": 0, "__user_7____": 0,
		"__user_99999999999999999999__": 0, "team__user_7__": 0, "user": 0,
	} {
		if got, found := (Role{Name: name}).DirectUser(); got != want || found != (want != 0) {
			t.Errorf("Role{Name: %q}.DirectUser() = %d, %t; want %d, %t", name, got, found, want, want != 0)
		}
	}
}

// An answer that has the object and not its id is no answer about a role
// or a permission: read as one, it would put the id 0 into a state. No
// tested server answers so. A proxy may, and to a create it is then an
// answer that does not say whether the object was made.
func TestRoleAnswersWithoutAnID(t *testing.T) {
	t.Parallel()
	const (
		role       = `{"role":{"description":null,"name":"probe-plain","permissions":[],"workspace":"probe-ws"}}`
		permission = `{"role_permission":{"permission":"READ","resource_pattern":"*","resource_type":"experiment","role_id":3}}`
	)
	tests := []struct {
		name, route, body string
		invoke            func(c *Client) error
		// ambiguous is whether the call is a write that may have been
		// applied.
		ambiguous bool
		wantError string
	}{
		{
			name: "a role that was created", route: "POST /api/3.0/mlflow/roles/create", body: role, ambiguous: true,
			invoke: func(c *Client) error {
				_, err := c.CreateRole(t.Context(), RoleSettings{Name: "probe-plain", Workspace: "probe-ws"})
				return err
			},
			wantError: `POST /api/3.0/mlflow/roles/create: the answer has no "role" with an id; the server may have ` +
				`applied the request all the same`,
		},
		{
			name: "a role that was read", route: "GET /api/3.0/mlflow/roles/get", body: role,
			invoke: func(c *Client) error {
				_, err := c.GetRole(t.Context(), 4)
				return err
			},
			wantError: `GET /api/3.0/mlflow/roles/get: the answer has no "role" with an id`,
		},
		{
			name: "a permission that was added", route: "POST /api/3.0/mlflow/roles/permissions/add", body: permission,
			ambiguous: true,
			invoke: func(c *Client) error {
				_, err := c.AddRolePermission(t.Context(), 3, "experiment", "*", "READ")
				return err
			},
			wantError: `POST /api/3.0/mlflow/roles/permissions/add: the answer has no "role_permission" with an id; ` +
				`the server may have applied the request all the same`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[tc.route] = reply{status: 200, body: tc.body}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			err := tc.invoke(c)
			if err == nil || IsAmbiguousWrite(err) != tc.ambiguous || IsNotFound(err) {
				t.Fatalf("the call returned %v, want an error about the answer that is ambiguous: %t", err, tc.ambiguous)
			}
			if err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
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

			_, err := c.AssignRole(t.Context(), "probe-user", 2)
			if err == nil || !tc.is(err) {
				t.Fatalf("AssignRole() = %v, not the expected class of error", err)
			}
			if err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
			}
		})
	}
}

// The answer to an assign names the user by its id, which is how the list
// of the holders of a role names it.
func TestAssignRoleReturnsTheAssignment(t *testing.T) {
	t.Parallel()
	routes := authServer(t)
	routes["POST /api/3.0/mlflow/roles/assign"] = reply{status: 200, body: testdata(t, "role-assign.json")}
	c, _ := newTestClient(t, newFake(t, routes).URL)

	got, err := c.AssignRole(t.Context(), "probe-user", 2)
	if want := (RoleAssignment{ID: 1, RoleID: 2, UserID: 2}); err != nil || got != want {
		t.Fatalf("AssignRole() = %+v, %v; want %+v", got, err, want)
	}
}

// An answer that is JSON and says nothing of an assignment, or of one for
// another role, does not say that the user holds the role: to a create it
// is an answer that leaves that open.
func TestAssignRoleAnswersThatAreNoAssignment(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"an empty object":            `{}`,
		"an assignment of no user":   `{"assignment":{"id":1,"role_id":2}}`,
		"an assignment of a role 3":  `{"assignment":{"id":1,"role_id":3,"user_id":2}}`,
		"the object of another call": `{"role":{"id":2,"name":"probe-role","workspace":"probe-ws","permissions":[]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes["POST /api/3.0/mlflow/roles/assign"] = reply{status: 200, body: body}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			_, err := c.AssignRole(t.Context(), "probe-user", 2)
			if err == nil || !IsAmbiguousWrite(err) || IsNotFound(err) || IsAlreadyExists(err) {
				t.Fatalf("AssignRole() = %v, want an error about the answer that leaves the write open", err)
			}
			const want = `POST /api/3.0/mlflow/roles/assign: the answer has no "assignment" of the role to a user; the ` +
				`server may have applied the request all the same`
			if err.Error() != want {
				t.Errorf("error =\n  %s\nwant\n  %s", err, want)
			}
		})
	}
}

func TestUnassignRoleAnswers(t *testing.T) {
	t.Parallel()
	const route = "DELETE /api/3.0/mlflow/roles/unassign"
	checkRoleFailures(t, route, func(c *Client) error { return c.UnassignRole(t.Context(), "probe-user", 2) }, []roleFailure{
		{
			// Also the answer for a role that does not exist: the server
			// looks for the assignment and for nothing else.
			name: "the user does not hold the role", status: 404, body: "role-unassign-not-found.json", is: IsNotFound,
			wantError: route + ": HTTP 404 RESOURCE_DOES_NOT_EXIST: User role assignment (user_id=2, role_id=2) not found",
		},
		{
			name: "no such user", status: 404, body: "role-assign-user-not-found.json", is: IsNotFound,
			wantError: route + ": HTTP 404 RESOURCE_DOES_NOT_EXIST: User with username=probe-nobody not found",
		},
		{
			// A role of another workspace than the one the user manages,
			// and a role that does not exist, to a user who is no
			// administrator.
			name: "refused", status: 403, body: "forbidden.txt",
			is:        func(err error) bool { return IsPermissionDenied(err) && !IsNotFound(err) },
			wantError: route + ": HTTP 403, and the body is not an MLflow error: Permission denied",
		},
	})
}

// roleFailure is an answer of a real server to a call about a role or one
// of its permissions, and what the client has to make of it.
type roleFailure struct {
	name   string
	status int
	body   string
	is     func(error) bool
	// wantError is the whole text of the error, which must have none of
	// the statement of a database in it.
	wantError string
}

func checkRoleFailures(t *testing.T, route string, invoke func(c *Client) error, tests []roleFailure) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = reply{status: tc.status, body: testdata(t, tc.body)}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			err := invoke(c)
			if err == nil || !tc.is(err) {
				t.Fatalf("the call returned %v, not the expected class of error", err)
			}
			if err.Error() != tc.wantError {
				t.Errorf("error =\n  %s\nwant\n  %s", err, tc.wantError)
			}
			if strings.Contains(err.Error(), "[SQL") || strings.Contains(err.Error(), "parameters") {
				t.Errorf("the error carries the statement of the database: %v", err)
			}
		})
	}
}

func TestCreateRole(t *testing.T) {
	t.Parallel()
	const route = "POST /api/3.0/mlflow/roles/create"
	t.Run("answers", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name     string
			settings RoleSettings
			answer   string
			wantBody string
			want     Role
		}{
			{
				name:     "with a description",
				settings: RoleSettings{Name: "probe-role", Workspace: "probe-ws", Description: "Reads the experiments of the team"},
				answer:   "role-create.json",
				wantBody: `{"name":"probe-role","workspace":"probe-ws","description":"Reads the experiments of the team"}`,
				want: Role{
					ID: 3, Name: "probe-role", Workspace: "probe-ws", Description: "Reads the experiments of the team",
					Permissions: []RolePermission{},
				},
			},
			{
				// No description in the request: the server would store an
				// empty one as an empty text.
				name:     "without a description",
				settings: RoleSettings{Name: "probe-plain", Workspace: "probe-ws"},
				answer:   "role-get-minimal.json",
				wantBody: `{"name":"probe-plain","workspace":"probe-ws"}`,
				want:     Role{ID: 4, Name: "probe-plain", Workspace: "probe-ws", Permissions: []RolePermission{}},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				routes := authServer(t)
				routes[route] = reply{status: 200, body: testdata(t, tc.answer)}
				server := newFake(t, routes)
				c, _ := newTestClient(t, server.URL)

				got, err := c.CreateRole(t.Context(), tc.settings)
				if err != nil || !sameRole(got, tc.want) {
					t.Fatalf("CreateRole() = %+v, %v; want %+v", got, err, tc.want)
				}
				requests := server.seenRequests()
				if sent := requests[len(requests)-1]; sent.body != tc.wantBody {
					t.Errorf("body = %s\nwant   %s", sent.body, tc.wantBody)
				}
			})
		}
	})
	const call = "POST /api/3.0/mlflow/roles/create: HTTP "
	checkRoleFailures(t, route, func(c *Client) error {
		_, err := c.CreateRole(t.Context(), RoleSettings{Name: "probe-plain", Workspace: "probe-ws"})
		return err
	}, []roleFailure{
		{
			name: "the name is taken", status: 400, body: "role-already-exists.json", is: IsAlreadyExists,
			wantError: call + "400 RESOURCE_ALREADY_EXISTS: Role (name=probe-plain, workspace=probe-ws) already exists.",
		},
		{
			// The two older tested releases go on with the words of their
			// database, which the client cuts before the statement.
			name: "the name is taken, an older release", status: 400, body: "role-already-exists-3.14.0.json",
			is: IsAlreadyExists,
			wantError: call + "400 RESOURCE_ALREADY_EXISTS: Role (name=probe-plain, workspace=probe-ws) already exists. " +
				"Error: (sqlite3.IntegrityError) UNIQUE constraint failed: roles.workspace, roles.name",
		},
		{
			name: "the name is taken, an older release on PostgreSQL", status: 400,
			body: "role-already-exists-postgres-3.14.0.json", is: IsAlreadyExists,
			wantError: call + "400 RESOURCE_ALREADY_EXISTS: Role (name=probe-plain, workspace=probe-ws) already exists. " +
				"Error: (psycopg2.errors.UniqueViolation) duplicate key value violates unique constraint " +
				"\"unique_workspace_role_name\"\nDETAIL:  Key (workspace, name)=(probe-ws, probe-plain) already exists.",
		},
		{
			// From MLflow 3.18.0 on. An older release stores the role.
			name: "a workspace the server does not have", status: 400, body: "role-workspace-missing.json",
			is: func(err error) bool {
				return IsInvalidParameter(err) && !IsWorkspaceMissing(err) && !IsNotFound(err)
			},
			wantError: call + "400 INVALID_PARAMETER_VALUE: Workspace 'probe-none' does not exist.",
		},
		{
			name: "a name too long for its column, an older release on PostgreSQL", status: 400,
			body: "role-name-too-long-postgres-3.14.0.json", is: IsBadRequest,
			wantError: call + "400 BAD_REQUEST: (psycopg2.errors.StringDataRightTruncation) value too long for type " +
				"character varying(255)",
		},
		{
			name: "refused", status: 403, body: "forbidden.txt",
			is:        func(err error) bool { return IsPermissionDenied(err) && !IsNotFound(err) },
			wantError: call + "403, and the body is not an MLflow error: Permission denied",
		},
		{
			// JSON without a role does not say whether one was made.
			name: "a success in other words", status: 200, body: "empty.json", is: IsAmbiguousWrite,
			wantError: `POST /api/3.0/mlflow/roles/create: the answer has no "role" with an id; the server may have ` +
				`applied the request all the same`,
		},
	})
}

func TestGetRole(t *testing.T) {
	t.Parallel()
	const route = "GET /api/3.0/mlflow/roles/get"
	t.Run("answers", func(t *testing.T) {
		t.Parallel()
		permissions := []RolePermission{
			{ID: 3, RoleID: 3, ResourceType: "experiment", ResourcePattern: "*", Permission: "READ"},
			{ID: 4, RoleID: 3, ResourceType: "registered_model", ResourcePattern: "probe-model", Permission: "EDIT"},
		}
		tests := []struct {
			name   string
			answer string
			want   Role
		}{
			{
				name: "a role with a description and two permissions", answer: "role-get.json",
				want: Role{
					ID: 3, Name: "probe-role", Workspace: "probe-ws", Description: "Reads the experiments of the team",
					Permissions: permissions,
				},
			},
			{
				// The description is null, and there are no permissions.
				name: "a role with nothing", answer: "role-get-minimal.json",
				want: Role{ID: 4, Name: "probe-plain", Workspace: "probe-ws", Permissions: []RolePermission{}},
			},
			{
				// A description that was taken away stays as an empty text,
				// which reads as no description.
				name: "a role whose description was taken away", answer: "role-update-cleared.json",
				want: Role{ID: 3, Name: "probe-renamed", Workspace: "probe-ws", Permissions: permissions},
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				routes := authServer(t)
				routes[route] = reply{status: 200, body: testdata(t, tc.answer)}
				c, _ := newTestClient(t, newFake(t, routes).URL)

				got, err := c.GetRole(t.Context(), tc.want.ID)
				if err != nil || !sameRole(got, tc.want) {
					t.Fatalf("GetRole() = %+v, %v; want %+v", got, err, tc.want)
				}
			})
		}
	})
	const call = "GET /api/3.0/mlflow/roles/get: HTTP "
	checkRoleFailures(t, route, func(c *Client) error {
		_, err := c.GetRole(t.Context(), 99999)
		return err
	}, []roleFailure{
		{
			name: "no such role", status: 404, body: "role-not-found.json", is: IsNotFound,
			wantError: call + "404 RESOURCE_DOES_NOT_EXIST: Role with id=99999 not found",
		},
		{
			// The answer to everybody but an administrator for a role that
			// does not exist, and for one of a workspace the user has no
			// role in: never "the role is gone".
			name: "refused", status: 403, body: "forbidden.txt",
			is:        func(err error) bool { return IsPermissionDenied(err) && !IsNotFound(err) },
			wantError: call + "403, and the body is not an MLflow error: Permission denied",
		},
		{
			name: "a success in other words", status: 200, body: "empty.json",
			is:        func(err error) bool { return !IsNotFound(err) && !IsAmbiguousWrite(err) },
			wantError: `GET /api/3.0/mlflow/roles/get: the answer has no "role" with an id`,
		},
	})
}

func TestUpdateRole(t *testing.T) {
	t.Parallel()
	const route = "PATCH /api/3.0/mlflow/roles/update"
	t.Run("requests", func(t *testing.T) {
		t.Parallel()
		name, description, none := "probe-renamed", "Reads and edits", ""
		tests := []struct {
			name     string
			change   RoleChange
			wantBody string
		}{
			{name: "another name", change: RoleChange{Name: &name}, wantBody: `{"role_id":3,"name":"probe-renamed"}`},
			{
				name: "another description", change: RoleChange{Description: &description},
				wantBody: `{"role_id":3,"description":"Reads and edits"}`,
			},
			{
				// An empty text is sent as one: it is how a description goes.
				name: "no description", change: RoleChange{Description: &none}, wantBody: `{"role_id":3,"description":""}`,
			},
			{
				name: "both", change: RoleChange{Name: &name, Description: &description},
				wantBody: `{"role_id":3,"name":"probe-renamed","description":"Reads and edits"}`,
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				routes := authServer(t)
				routes[route] = reply{status: 200, body: testdata(t, "role-update.json")}
				server := newFake(t, routes)
				c, _ := newTestClient(t, server.URL)

				if err := c.UpdateRole(t.Context(), 3, tc.change); err != nil {
					t.Fatalf("UpdateRole() = %v", err)
				}
				requests := server.seenRequests()
				if sent := requests[len(requests)-1]; sent.body != tc.wantBody {
					t.Errorf("body = %s\nwant   %s", sent.body, tc.wantBody)
				}
			})
		}
	})
	const call = "PATCH /api/3.0/mlflow/roles/update: HTTP "
	checkRoleFailures(t, route, func(c *Client) error {
		name := "probe-plain"
		return c.UpdateRole(t.Context(), 3, RoleChange{Name: &name})
	}, []roleFailure{
		{
			// In MLflow's own words on every tested release, unlike a create.
			name: "the name is taken", status: 400, body: "role-rename-taken.json", is: IsAlreadyExists,
			wantError: call + "400 RESOURCE_ALREADY_EXISTS: Role with name=probe-plain already exists in workspace=probe-ws",
		},
		{
			name: "no such role", status: 404, body: "role-not-found.json", is: IsNotFound,
			wantError: call + "404 RESOURCE_DOES_NOT_EXIST: Role with id=99999 not found",
		},
		{
			name: "a name too long for its column, an older release on PostgreSQL", status: 400,
			body: "role-rename-too-long-postgres-3.14.0.json", is: IsBadRequest,
			wantError: call + "400 BAD_REQUEST: (raised as a result of Query-invoked autoflush; consider using a " +
				"session.no_autoflush block if this flush is occurring prematurely)\n" +
				"(psycopg2.errors.StringDataRightTruncation) value too long for type character varying(255)",
		},
	})
}

func TestListRoleAssignments(t *testing.T) {
	t.Parallel()
	const route = "GET /api/3.0/mlflow/roles/users/list"
	tests := []struct {
		name   string
		answer string
		want   []RoleAssignment
	}{
		{
			name: "two holders", answer: "role-assignments-list.json",
			want: []RoleAssignment{{ID: 1, RoleID: 3, UserID: 2}, {ID: 2, RoleID: 3, UserID: 3}},
		},
		{name: "nobody", answer: "role-assignments-list-empty.json", want: []RoleAssignment{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := authServer(t)
			routes[route] = reply{status: 200, body: testdata(t, tc.answer)}
			c, _ := newTestClient(t, newFake(t, routes).URL)

			got, err := c.ListRoleAssignments(t.Context(), 3)
			if err != nil || !slices.Equal(got, tc.want) {
				t.Fatalf("ListRoleAssignments() = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
	const call = "GET /api/3.0/mlflow/roles/users/list: HTTP "
	checkRoleFailures(t, route, func(c *Client) error {
		_, err := c.ListRoleAssignments(t.Context(), 99999)
		return err
	}, []roleFailure{
		{
			name: "no such role", status: 404, body: "role-not-found.json", is: IsNotFound,
			wantError: call + "404 RESOURCE_DOES_NOT_EXIST: Role with id=99999 not found",
		},
		{
			// Also for a user with a role in the workspace who may not
			// manage it, and who reads the role itself.
			name: "refused", status: 403, body: "forbidden.txt",
			is:        func(err error) bool { return IsPermissionDenied(err) && !IsNotFound(err) },
			wantError: call + "403, and the body is not an MLflow error: Permission denied",
		},
	})
}

func TestAddRolePermission(t *testing.T) {
	t.Parallel()
	const route = "POST /api/3.0/mlflow/roles/permissions/add"
	t.Run("the permission as the server stored it", func(t *testing.T) {
		t.Parallel()
		routes := authServer(t)
		routes[route] = reply{status: 200, body: testdata(t, "role-permission-add.json")}
		c, _ := newTestClient(t, newFake(t, routes).URL)

		got, err := c.AddRolePermission(t.Context(), 3, "experiment", "*", "READ")
		want := RolePermission{ID: 3, RoleID: 3, ResourceType: "experiment", ResourcePattern: "*", Permission: "READ"}
		if err != nil || got != want {
			t.Fatalf("AddRolePermission() = %+v, %v; want %+v", got, err, want)
		}
	})
	const (
		call  = "POST /api/3.0/mlflow/roles/permissions/add: HTTP "
		taken = "400 RESOURCE_ALREADY_EXISTS: Role permission (role_id=3, resource_type=experiment, resource_pattern=*) " +
			"already exists."
	)
	checkRoleFailures(t, route, func(c *Client) error {
		_, err := c.AddRolePermission(t.Context(), 3, "experiment", "*", "EDIT")
		return err
	}, []roleFailure{
		{
			name: "the role has a permission for the type and the pattern", status: 400,
			body: "role-permission-already-exists.json", is: IsAlreadyExists, wantError: call + taken,
		},
		{
			name: "the same, an older release", status: 400, body: "role-permission-already-exists-3.14.0.json",
			is: IsAlreadyExists,
			wantError: call + taken + " Error: (sqlite3.IntegrityError) UNIQUE constraint failed: " +
				"role_permissions.role_id, role_permissions.resource_type, role_permissions.resource_pattern",
		},
		{
			name: "no such role", status: 404, body: "role-not-found.json", is: IsNotFound,
			wantError: call + "404 RESOURCE_DOES_NOT_EXIST: Role with id=99999 not found",
		},
		{
			name: "a type the release does not have", status: 400, body: "role-permission-invalid-type.json",
			is: IsInvalidParameter,
			wantError: call + "400 INVALID_PARAMETER_VALUE: Invalid resource type 'webhook'. Valid resource types are: " +
				"('assessment', 'experiment', 'gateway_endpoint', 'gateway_model_definition', 'gateway_secret', " +
				"'logged_model', 'mcp_server', 'mcp_server_version', 'prompt', 'prompt_version', 'registered_model', " +
				"'registered_model_version', 'review_queue', 'run', 'scorer', 'scorer_version', 'skill', 'trace', " +
				"'workspace')",
		},
		{
			name: "a permission the type does not take", status: 400, body: "role-permission-invalid-permission.json",
			is: IsInvalidParameter,
			wantError: call + "400 INVALID_PARAMETER_VALUE: Invalid permission 'READ' for resource_type='workspace'. " +
				"Workspace-wide grants accept only: ('MANAGE', 'USE').",
		},
		{
			name: "a pattern the type does not take", status: 400, body: "role-permission-invalid-pattern.json",
			is: IsInvalidParameter,
			wantError: call + "400 INVALID_PARAMETER_VALUE: Invalid resource_pattern 'probe-run' for " +
				"resource_type='run'. This resource type supports only wildcard ('*') grants.",
		},
		{
			// Before MLflow 3.17.0.
			name: "a permission the release does not have", status: 400, body: "role-permission-deny-3.14.0.json",
			is: IsInvalidParameter,
			wantError: call + "400 INVALID_PARAMETER_VALUE: Invalid permission 'DENY'. Valid permissions are: " +
				"('READ', 'USE', 'EDIT', 'MANAGE', 'NO_PERMISSIONS')",
		},
		{
			name: "a pattern too long for its column, PostgreSQL", status: 400,
			body: "role-permission-pattern-too-long-postgres.json", is: IsBadRequest,
			wantError: call + "400 BAD_REQUEST: (psycopg.errors.StringDataRightTruncation) value too long for type " +
				"character varying(255)",
		},
		{
			name: "a success in other words", status: 200, body: "empty.json", is: IsAmbiguousWrite,
			wantError: `POST /api/3.0/mlflow/roles/permissions/add: the answer has no "role_permission" with an id; ` +
				`the server may have applied the request all the same`,
		},
	})
}

// A permission that is gone is answered in the same words to its update
// and to its delete, and both are sent again after MLflow's own 503, which
// can follow a write that was applied.
func TestRolePermissionNotFound(t *testing.T) {
	t.Parallel()
	const permissions = " /api/3.0/mlflow/roles/permissions/"
	tests := []struct {
		name, route string
		invoke      func(c *Client) error
	}{
		{
			name: "update", route: "PATCH" + permissions + "update",
			invoke: func(c *Client) error { return c.SetRolePermission(t.Context(), 99999, "READ") },
		},
		{
			name: "remove", route: "DELETE" + permissions + "remove",
			invoke: func(c *Client) error { return c.RemoveRolePermission(t.Context(), 99999) },
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			checkRoleFailures(t, tc.route, tc.invoke, []roleFailure{{
				name: "no such permission", status: 404, body: "role-permission-not-found.json", is: IsNotFound,
				wantError: tc.route + ": HTTP 404 RESOURCE_DOES_NOT_EXIST: Role permission with id=99999 not found",
			}})
		})
	}
}
