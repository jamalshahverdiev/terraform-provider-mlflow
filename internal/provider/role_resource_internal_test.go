package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	roleType = "mlflow_role"

	// The role of the recorded answers, which is in the workspace of the
	// recorded answers, probeWorkspace.
	probeRole            = "probe-role"
	probeRoleDescription = "Reads the experiments of the team"

	roleCreateRoute  = "POST /api/3.0/mlflow/roles/create"
	roleGetRoute     = "GET /api/3.0/mlflow/roles/get"
	roleListRoute    = "GET /api/3.0/mlflow/roles/list"
	roleUpdateRoute  = "PATCH /api/3.0/mlflow/roles/update"
	roleDeleteRoute  = "DELETE /api/3.0/mlflow/roles/delete"
	roleHoldersRoute = "GET /api/3.0/mlflow/roles/users/list"

	// The requests about a role carry no workspace header: the one request
	// that does is the question whether the server has the workspace.
	workspaceAsked = "/version [in probe-ws]"
	roleCreate     = `POST 3.0:roles/create {"name":"probe-role","workspace":"probe-ws",` +
		`"description":"Reads the experiments of the team"}`
	roleRead    = "3.0:roles/get?role_id=3"
	roleListed  = "3.0:roles/list?workspace=probe-ws"
	roleHolders = "3.0:roles/users/list?role_id=3"
	roleDelete  = `DELETE 3.0:roles/delete {"role_id":3}`
)

// roleConfig is the configuration of the role of the recorded answers.
func roleConfig(changes attributes) attributes {
	return merged(attributes{"name": probeRole, "workspace": probeWorkspace, "description": probeRoleDescription}, changes)
}

// roleProbe is the state of role-get.json.
func roleProbe(changes attributes) attributes {
	return merged(attributes{
		"id": int64(3), "name": probeRole, "workspace": probeWorkspace, "description": probeRoleDescription,
	}, changes)
}

func roleFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "role-get.json"))
}

// roleWith is the role of role-get.json with some of its texts replaced.
func roleWith(t *testing.T, pairs ...string) answer {
	t.Helper()
	return ok(strings.NewReplacer(pairs...).Replace(recorded(t, "role-get.json")))
}

// plainRole is a role that has no permissions, under the id of the probe.
func plainRole(t *testing.T) answer {
	t.Helper()
	return ok(strings.NewReplacer(`"id":4`, `"id":3`, "probe-plain", probeRole).Replace(recorded(t, "role-get-minimal.json")))
}

func roleGone(t *testing.T) answer {
	t.Helper()
	return refusedWith(t, http.StatusNotFound, "role-not-found.json")
}

// rolesWith is the list of a workspace in which one role has the name of
// the probe, under the id 1.
func rolesWith(t *testing.T, name string) answer {
	t.Helper()
	return ok(strings.Replace(recorded(t, "roles-list.json"), `"name":"admin"`, `"name":"`+name+`"`, 1))
}

// roleWithPermissions is the role of the probe with a number of
// permissions, each for a prompt of its own.
func roleWithPermissions(count int) answer {
	permissions := make([]string, count)
	for i := range permissions {
		permissions[i] = fmt.Sprintf(`{"id":%d,"permission":"READ","resource_pattern":"p-%d","resource_type":"prompt","role_id":3}`,
			i+1, i+1)
	}
	return ok(fmt.Sprintf(`{"role":{"description":null,"id":3,"name":%q,"permissions":[%s],"workspace":%q}}`,
		probeRole, strings.Join(permissions, ","), probeWorkspace))
}

func holders(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "role-assignments-list.json"))
}

func noHolders(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "role-assignments-list-empty.json"))
}

// serversOwnSaid is what is said of a role of the server's own that has the
// id of the role of a state: how the role of the state is known to be gone.
const serversOwnSaid = "A name that starts with __user_ is that of a role of the server's own, in which MLflow keeps " +
	"the permissions that a single user holds directly, and nobody can rename a role into one: the role of the state " +
	"was deleted"

// managersOnly is what the explanation of a refusal says about roles.
const managersOnly = "MLflow's basic-auth app lets an administrator manage every role and its permissions, and a user " +
	"who holds MANAGE on a workspace through a role those of that workspace."

func TestRoleValidate(t *testing.T) {
	tests := []struct {
		name      string
		config    attributes
		wantError string // empty: valid
	}{
		{name: "a name and nothing else", config: attributes{"name": probeRole}},
		{name: "everything", config: roleConfig(nil)},
		{name: "any text is a name", config: attributes{"name": "Data Science / lead: β"}},
		{name: "the longest name", config: attributes{"name": strings.Repeat("ü", 255)}},
		{name: "a name that is not known yet", config: attributes{"name": unknown{}}},
		{name: "a description of white space", config: roleConfig(attributes{"description": " "})},
		{name: "the longest description", config: roleConfig(attributes{"description": strings.Repeat("ü", 1024)})},
		{name: "no name", config: attributes{"name": ""}, wantError: "The name has 0 characters."},
		{
			name: "256 characters", config: attributes{"name": strings.Repeat("n", 256)},
			wantError: "The name has 256 characters. A name must have 1 to 255 characters",
		},
		{name: "white space alone", config: attributes{"name": " \t"}, wantError: "The name is only white space."},
		{name: "a NUL character", config: attributes{"name": "ro\x00le"}, wantError: "The name has a NUL character in it."},
		{
			// The server keeps what one user holds directly in such a role.
			name: "the prefix of the server's own roles", config: attributes{"name": "__user_7__"},
			wantError: "The name starts with __user_. A name must have 1 to 255 characters, not only white space, no NUL " +
				"character, and must not start with __user_, which the server keeps for roles of its own.",
		},
		{name: "the prefix in upper case is a name", config: attributes{"name": "__USER_7__"}},
		{
			name: "an empty description", config: roleConfig(attributes{"description": ""}),
			wantError: "character count must be between 1 and 1024",
		},
		{
			name: "a description of 1025 characters", config: roleConfig(attributes{"description": strings.Repeat("d", 1025)}),
			wantError: "character count must be between 1 and 1024",
		},
		{name: "an empty workspace", config: roleConfig(attributes{"workspace": ""}), wantError: "string length must be at least 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateResource(roleType, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
		})
	}
}

func TestRolePlan(t *testing.T) {
	const (
		goes      = "The permissions of the role will be deleted with it, and its holders lose it"
		managed   = "What of this the same configuration manages, Terraform destroys before the role"
		byPlace   = `AttributeName("workspace")`
		elsewhere = "probe-other"
	)
	planned := func(changes attributes) attributes { return roleProbe(merged(attributes{"id": unknown{}}, changes)) }
	tests := []struct {
		name string
		// noWorkspaces makes the server one that runs without workspaces.
		noWorkspaces bool
		// noAuth makes the server one that runs without the basic-auth app.
		noAuth bool
		// nonAdmin makes the provider's user one who is no administrator.
		nonAdmin     bool
		script       func(t *testing.T, server *scripted)
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantWarnings []string
		wantErrors   []string
		wantAbsent   []string
		// wantRequests is what the plan asks the server about roles. A plan
		// that deletes nothing asks nothing: not even for the workspace of a
		// new role, which the same apply may create.
		wantRequests []string
	}{
		{name: "a new role in the workspace it names", config: roleConfig(nil), want: planned(nil)},
		{
			name: "a new role without a workspace is planned for the one of the provider", config: attributes{"name": probeRole},
			want: planned(attributes{"workspace": "default", "description": nil}),
		},
		{
			// Who may manage a role is for the server to say: it lets a user
			// who manages a workspace manage the roles there.
			name: "a provider that is no administrator plans a role", nonAdmin: true, config: roleConfig(nil), want: planned(nil),
		},
		{
			name: "a server without the basic-auth app has no roles", noAuth: true, config: roleConfig(nil),
			wantErrors: []string{
				"The MLflow server does not support this",
				"Roles, their permissions and assignments, and the permissions of single users: the server must run the basic-auth app; this server reports no auth app",
			},
		},
		{
			name: "a server without workspaces takes no workspace but the default one", noWorkspaces: true,
			config:     roleConfig(nil),
			wantErrors: []string{"The server runs without workspaces", `workspace is set to "probe-ws"`},
		},
		{
			name: "a server without workspaces, and the one name it has", noWorkspaces: true,
			config: roleConfig(attributes{"workspace": "default"}), want: planned(attributes{"workspace": "default"}),
		},
		{
			name: "another name is an update in place", state: roleProbe(nil), config: roleConfig(attributes{"name": "probe-renamed"}),
			want: roleProbe(attributes{"name": "probe-renamed"}),
		},
		{
			name: "a description that goes is an update in place", state: roleProbe(nil),
			config: attributes{"name": probeRole, "workspace": probeWorkspace},
			want:   roleProbe(attributes{"description": nil}),
		},
		{
			name: "another workspace replaces the role, and the plan says what goes with it", state: roleProbe(nil),
			config: roleConfig(attributes{"workspace": elsewhere}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t))
			},
			// Terraform makes of the id what a new role has; the provider
			// names the attribute that asks for the replacement.
			want: roleProbe(attributes{"workspace": elsewhere}), wantReplaces: []string{byPlace},
			wantWarnings: []string{
				goes, `Another workspace replaces the role "probe-role" in the workspace "probe-ws", which deletes it, ` +
					`and with it 2 permissions (READ on every experiment, EDIT on the registered model "probe-model"), and ` +
					`the assignments of the 2 users who hold it.`,
				`The role that is created in the workspace "probe-other" has none of it.`,
				"A permission and an assignment of the same configuration that take their role_id from this resource are " +
					"updated in place to the new role: the permission is added to it, and the user is given it. Whatever " +
					"else the old role has goes with it, and the server does not say so.",
			},
			// Nothing is destroyed before a role that is replaced, and the
			// sentences name no order: with create_before_destroy on the role,
			// which no provider is told of, the old role is destroyed last.
			wantAbsent:   []string{managed, "another id", "deletes it first", "after the replacement"},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			name: "a destroy says what goes with the role", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t))
			},
			wantWarnings: []string{
				goes, `This plan deletes the role "probe-role" in the workspace "probe-ws", and with it 2 permissions (READ ` +
					`on every experiment, EDIT on the registered model "probe-model"), and the assignments of the 2 users ` +
					`who hold it.`, managed,
			},
			wantAbsent:   []string{"has none of it"},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			name: "a destroy on a server without workspaces names no workspace", noWorkspaces: true,
			state: roleProbe(attributes{"workspace": "default"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleWith(t, probeWorkspace, "default")).on(roleHoldersRoute, noHolders(t))
			},
			wantWarnings: []string{goes, `This plan deletes the role "probe-role", and with it 2 permissions`},
			wantAbsent:   []string{"in the workspace", "users who hold"},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			name: "a destroy of a role that holds nothing says nothing", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(roleHoldersRoute, noHolders(t))
			},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			name: "a destroy of a role that one user holds", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).
					on(roleHoldersRoute, ok(`{"assignments":[{"id":1,"role_id":3,"user_id":2}]}`))
			},
			wantWarnings: []string{goes, "and with it the assignment of the 1 user who holds it."},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			// A warning names twenty permissions and counts the rest.
			name: "a destroy of a role with more permissions than a warning names", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleWithPermissions(23)).on(roleHoldersRoute, noHolders(t))
			},
			wantWarnings: []string{
				goes, `23 permissions (READ on the prompt "p-1", `, `READ on the prompt "p-20", and 3 more).`,
			},
			wantAbsent:   []string{`"p-21"`},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			// The server answers the holders of a role to fewer users than
			// the role itself.
			name: "a destroy by a user who may not ask who holds the role", state: roleProbe(nil), nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, refusedToUser(t))
			},
			wantWarnings: []string{
				goes, "2 permissions", "the assignments of whoever holds it, which the provider could not ask for",
				"Permission denied", managersOnly,
			},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			// Nothing is known to go with the role, and nothing is known not
			// to: the warning is about the holders alone.
			name: "a destroy of a role without permissions by a user who may not ask who holds it", state: roleProbe(nil),
			nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(roleHoldersRoute, refusedToUser(t))
			},
			wantWarnings: []string{
				goes, "and with it the assignments of whoever holds it, which the provider could not ask for", "Permission denied",
			},
			wantAbsent:   []string{"permission ("},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			name: "a destroy of a role that cannot be read: the plan goes on and says so", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) { server.on(roleGetRoute, badGateway) },
			wantWarnings: []string{
				goes, "and with it its permissions and the assignments of the users who hold it. What those are is not " +
					"known, because the provider could not ask",
			},
			wantRequests: []string{roleRead},
		},
		{
			name: "a destroy of a role that is gone already says nothing", state: roleProbe(nil),
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantRequests: []string{roleRead},
		},
		{
			// A plan without a refresh. The destroy deletes nothing of such a
			// role, so what it holds is not what the plan deletes.
			name: "a destroy of a role whose id belongs to a role of another workspace says nothing", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleWith(t, probeWorkspace, elsewhere)).on(roleHoldersRoute, holders(t))
			},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			name: "a destroy of a role whose id belongs to a role of the server's own says nothing", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, serversOwn(t)).on(roleHoldersRoute, holders(t))
			},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			// The plan of a destroy is also made for a resource whose server
			// lost its auth app, and the destroy says what is wrong then.
			name: "a destroy on a server without the basic-auth app", noAuth: true, state: roleProbe(nil),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: !tc.noAuth, workspaces: !tc.noWorkspaces, nonAdmin: tc.nonAdmin}
			if tc.script != nil {
				tc.script(t, server)
			}
			plan, diagnostics := server.configured(nil).plan(roleType, tc.state, tc.config)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the plan succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			default:
				if hasError(diagnostics) {
					t.Fatalf("the plan failed: %s", texts(diagnostics))
				}
				wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if tc.want != nil && plan.state.String() != tc.want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, tc.want)
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces for %v, want %v", plan.replaces, tc.wantReplaces)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// A role that is yet to be created may belong to a server that the same
// apply starts. Its plan goes on without the server, with a warning, and
// so do the plan of a permission and that of an assignment; a role and an
// assignment that are in the state need their server.
func TestRolePlanWhileTheServerIsDown(t *testing.T) {
	clearEnvironment(t)
	mlflow := newProtocol(t)
	if diagnostics := mlflow.configure(map[string]any{"tracking_uri": "http://127.0.0.1:1", "max_retries": int64(0)}); len(diagnostics) > 0 {
		t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
	}
	const later = "The plan goes on without the server, which may be one that this apply starts"
	plan, diagnostics := mlflow.plan(roleType, nil, attributes{"name": probeRole})
	if hasError(diagnostics) {
		t.Fatalf("the plan of a new role failed: %s", texts(diagnostics))
	}
	wantDiagnostics(t, diagnostics, "The MLflow server does not answer yet", later, "the workspace of the role is known after the apply")
	if want := (attributes{"id": unknown{}, "name": probeRole, "workspace": unknown{}, "description": nil}); plan.state.String() != want.String() {
		t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, want)
	}
	_, diagnostics = mlflow.plan(rolePermissionType, nil, permissionConfig(nil))
	if hasError(diagnostics) {
		t.Fatalf("the plan of a new permission failed: %s", texts(diagnostics))
	}
	wantDiagnostics(t, diagnostics, "The MLflow server does not answer yet", later,
		"what the server refuses of this configuration is reported when the role permission is created")
	if _, diagnostics = mlflow.plan(roleType, roleProbe(nil), roleConfig(attributes{"name": "probe-renamed"})); !hasError(diagnostics) {
		t.Error("the plan of a role that is in the state succeeded without its server")
	}
	plan, diagnostics = mlflow.plan(roleAssignmentType, nil, assignmentConfig(nil))
	if hasError(diagnostics) {
		t.Fatalf("the plan of a new assignment failed: %s", texts(diagnostics))
	}
	wantDiagnostics(t, diagnostics, "The MLflow server does not answer yet", later,
		"what the server refuses of this configuration is reported when the role assignment is created")
	if want := assignmentProbe(attributes{"role_workspace": unknown{}, "user_id": unknown{}}); plan.state.String() != want.String() {
		t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, want)
	}
	if _, diagnostics = mlflow.plan(roleAssignmentType, assignmentProbe(nil), assignmentConfig(nil)); !hasError(diagnostics) {
		t.Error("the plan of an assignment that is in the state succeeded without its server")
	}
}

// A role that an apply replaces comes back under the id it had, on a server
// whose database is SQLite, and so do the roles that the server makes for a
// workspace that an apply replaces. The server deleted the permissions and
// the assignments of the old role with it, and a resource that takes its
// role_id from the new one has the id of its state again. Both CLIs plan
// such a resource once more during the apply, and leave out the apply of
// one whose plan is its state. So the plan of a permission and of an
// assignment leaves open what follows from a role that the same provider
// deleted since it was configured, and the update makes on the role under
// the id what went with the old one. Nothing is asked of the role of the
// state, and nothing is removed: what the role under its id holds is what
// this apply gave it.
func TestRoleDeletedByTheSameApply(t *testing.T) {
	// byRole is a provider that destroyed the role with the id 3, and
	// byWorkspace one that destroyed the workspace of that role. With each
	// comes the number of requests it had sent by then.
	byRole := func(t *testing.T, server *scripted) (*protocol, int) {
		t.Helper()
		server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t)).on(roleDeleteRoute, emptyObject(t))
		mlflow := server.configured(nil)
		state, diagnostics := mlflow.destroy(roleType, roleProbe(nil))
		if hasError(diagnostics) || state != nil {
			t.Fatalf("the destroy of the role left %s: %s", state, texts(diagnostics))
		}
		return mlflow, len(server.requests())
	}
	byWorkspace := func(t *testing.T, server *scripted) (*protocol, int) {
		t.Helper()
		server.on(workspaceDeleteRoute, noContent)
		mlflow := server.configured(nil)
		state, diagnostics := mlflow.destroy(workspaceType, workspaceFull(nil))
		wantDiagnostics(t, diagnostics)
		wantState(t, state, nil)
		return mlflow, len(server.requests())
	}
	since := func(t *testing.T, server *scripted, before int, want ...string) {
		t.Helper()
		if got := server.requests()[before:]; !slices.Equal(got, want) {
			t.Errorf("the provider sent\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
		}
	}
	target := func(t *testing.T) answer { return ok(recorded(t, "role-get-minimal.json")) }
	const newRead = "3.0:roles/get?role_id=4"

	for name, deleted := range map[string]func(*testing.T, *scripted) (*protocol, int){
		"by the destroy of the role": byRole, "by the destroy of its workspace": byWorkspace,
	} {
		t.Run("an assignment of the role under its id is given again, "+name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			mlflow, before := deleted(t, server)
			plan, diagnostics := mlflow.plan(roleAssignmentType, assignmentProbe(nil), assignmentConfig(nil))
			wantDiagnostics(t, diagnostics)
			want := assignmentProbe(attributes{"role_workspace": unknown{}, "user_id": unknown{}})
			if plan.state.String() != want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, want)
			}
			// The role that has the id now is in another workspace, and the
			// new account of a user that the same apply replaced has another
			// id.
			server.on(roleGetRoute, roleWith(t, probeWorkspace, "probe-new")).
				on(roleAssignRoute, ok(`{"assignment":{"id":9,"role_id":3,"user_id":7}}`)).
				on(userRolesRoute, rolesHeld(t, probeWorkspace, "probe-new"))
			state, diagnostics := mlflow.apply(roleAssignmentType, assignmentProbe(nil), assignmentConfig(nil))
			wantDiagnostics(t, diagnostics)
			wantState(t, state, assignmentProbe(attributes{"role_workspace": "probe-new", "user_id": int64(7)}))
			since(t, server, before, roleRead, roleAssign, userRoles)
		})
		t.Run("a permission of the role under its id is added again, "+name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			mlflow, before := deleted(t, server)
			plan, diagnostics := mlflow.plan(rolePermissionType, permissionProbe(nil), permissionConfig(nil))
			wantDiagnostics(t, diagnostics)
			want := permissionProbe(attributes{"id": unknown{}, "role_workspace": unknown{}})
			if plan.state.String() != want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, want)
			}
			server.on(roleGetRoute, plainRole(t), roleFound(t)).on(permissionAddRoute, permissionAdded(t))
			state, diagnostics := mlflow.apply(rolePermissionType, permissionProbe(attributes{"id": int64(1)}), permissionConfig(nil))
			wantDiagnostics(t, diagnostics)
			wantState(t, state, permissionProbe(nil))
			since(t, server, before, roleRead, permissionAdd, roleRead)
		})
	}
	// Two roles that an apply replaces can come back under each other's ids.
	// What the role under the id of the state holds by then is what another
	// resource of the same apply gave it.
	t.Run("an assignment that moves away from its id takes nothing from the role under it", func(t *testing.T) {
		server := &scripted{t: t, auth: true, workspaces: true}
		mlflow, before := byRole(t, server)
		server.on(roleGetRoute, target(t)).
			on(roleAssignRoute, ok(`{"assignment":{"id":9,"role_id":4,"user_id":2}}`)).
			on(userRolesRoute, rolesHeld(t, `"id":3,"name"`, `"id":4,"name"`))
		state, diagnostics := mlflow.apply(roleAssignmentType, assignmentProbe(nil), assignmentConfig(attributes{"role_id": int64(4)}))
		wantDiagnostics(t, diagnostics)
		wantState(t, state, assignmentProbe(attributes{"role_id": int64(4)}))
		since(t, server, before, newRead, `POST 3.0:roles/assign {"username":"probe-user","role_id":4}`, userRoles)
	})
	t.Run("a permission that moves away from its id removes nothing from the role under it", func(t *testing.T) {
		server := &scripted{t: t, auth: true, workspaces: true}
		mlflow, before := byRole(t, server)
		const added = `{"id":9,"permission":"READ","resource_pattern":"*","resource_type":"experiment","role_id":4}`
		server.on(roleGetRoute, target(t),
			ok(strings.Replace(recorded(t, "role-get-minimal.json"), `"permissions":[]`, `"permissions":[`+added+`]`, 1))).
			on(permissionAddRoute, ok(`{"role_permission":`+added+`}`))
		state, diagnostics := mlflow.apply(rolePermissionType, permissionProbe(nil), permissionConfig(attributes{"role_id": int64(4)}))
		wantDiagnostics(t, diagnostics)
		wantState(t, state, permissionProbe(attributes{"id": int64(9), "role_id": int64(4)}))
		since(t, server, before, newRead, `POST 3.0:roles/permissions/add {"role_id":4,"resource_type":"experiment",`+
			`"resource_pattern":"*","permission":"READ"}`, newRead)
	})
	// A plan from before the delete promised the values of the state, and an
	// apply can return no others: it reads, and says to plan again. Neither
	// CLI asks for this update. Both plan again after the delete, and end the
	// apply themselves where that plan leaves open what the first one kept.
	t.Run("an update whose plan kept the values of the state gives nothing on a guess", func(t *testing.T) {
		server := &scripted{t: t, auth: true, workspaces: true}
		mlflow, before := byRole(t, server)
		server.on(userRolesRoute, noRoles(t))
		state, diagnostics := mlflow.applyPlanned(roleAssignmentType, assignmentProbe(nil), assignmentProbe(nil), assignmentConfig(nil))
		wantDiagnostics(t, diagnostics, "Cannot change the role assignment", "is not there any more: the user does not hold the role.",
			"Plan again")
		wantState(t, state, assignmentProbe(nil))
		since(t, server, before, userRoles)
	})
	// A role that somebody else deleted first is gone to the destroy as well,
	// and the id is free for the next role all the same.
	t.Run("a role that the destroy found gone is one that went", func(t *testing.T) {
		server := (&scripted{t: t, auth: true, workspaces: true}).on(roleGetRoute, roleGone(t))
		mlflow := server.configured(nil)
		_, diagnostics := mlflow.destroy(roleType, roleProbe(nil))
		wantDiagnostics(t, diagnostics)
		plan, diagnostics := mlflow.plan(rolePermissionType, permissionProbe(nil), permissionConfig(nil))
		wantDiagnostics(t, diagnostics)
		if want := permissionProbe(attributes{"id": unknown{}, "role_workspace": unknown{}}); plan.state.String() != want.String() {
			t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, want)
		}
	})
	// The role under the id is alive there, and belongs to somebody else:
	// what refers to it by that id is left as it is.
	t.Run("a destroy that found another role under the id deleted nothing", func(t *testing.T) {
		server := (&scripted{t: t, auth: true, workspaces: true}).on(roleGetRoute, newcomerRole(t)).
			on(roleHoldersRoute, noHolders(t))
		mlflow := server.configured(nil)
		_, diagnostics := mlflow.destroy(roleType, roleProbe(nil))
		wantDiagnostics(t, diagnostics, "The role was gone already", "Nothing was deleted.")
		kept := permissionProbe(attributes{"role_workspace": "probe-other"})
		plan, diagnostics := mlflow.plan(rolePermissionType, kept, permissionConfig(nil))
		wantDiagnostics(t, diagnostics)
		if plan.state.String() != kept.String() {
			t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, kept)
		}
	})
	// A destroy that failed deleted nothing.
	t.Run("a destroy of the role that failed leaves the plan as it was", func(t *testing.T) {
		server := (&scripted{t: t, auth: true, workspaces: true}).on(roleGetRoute, roleFound(t)).
			on(roleHoldersRoute, holders(t)).on(roleDeleteRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-type.json"))
		mlflow := server.configured(nil)
		if _, diagnostics := mlflow.destroy(roleType, roleProbe(nil)); !hasError(diagnostics) {
			t.Fatal("the destroy of the role succeeded, and the case needs one that fails")
		}
		plan, diagnostics := mlflow.plan(roleAssignmentType, assignmentProbe(nil), assignmentConfig(nil))
		wantDiagnostics(t, diagnostics)
		if plan.state.String() != assignmentProbe(nil).String() {
			t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, assignmentProbe(nil))
		}
	})
	// Neither did the destroy of a workspace that failed: its roles are there,
	// with their permissions and their holders.
	t.Run("a destroy of the workspace that failed leaves the plans as they were", func(t *testing.T) {
		server := (&scripted{t: t, auth: true, workspaces: true}).on(workspaceDeleteRoute, badGateway).
			on(workspaceGetRoute, workspaceFound(t))
		mlflow := server.configured(nil)
		if left, diagnostics := mlflow.destroy(workspaceType, workspaceFull(nil)); !hasError(diagnostics) || left == nil {
			t.Fatalf("the destroy of the workspace left %s and said %q, and the case needs one that fails", left, texts(diagnostics))
		}
		for typeName, probe := range map[string][2]attributes{
			roleAssignmentType: {assignmentProbe(nil), assignmentConfig(nil)},
			rolePermissionType: {permissionProbe(nil), permissionConfig(nil)},
		} {
			plan, diagnostics := mlflow.plan(typeName, probe[0], probe[1])
			wantDiagnostics(t, diagnostics)
			if plan.state.String() != probe[0].String() {
				t.Errorf("the plan of %s =\n  %s\nwant\n  %s", typeName, plan.state, probe[0])
			}
		}
	})
	// Only what this provider deleted itself is taken for gone.
	t.Run("the plan of a provider that deleted nothing keeps what follows from the role", func(t *testing.T) {
		server := &scripted{t: t, auth: true, workspaces: true}
		mlflow := server.configured(nil)
		for typeName, probe := range map[string][2]attributes{
			roleAssignmentType: {assignmentProbe(nil), assignmentConfig(nil)},
			rolePermissionType: {permissionProbe(nil), permissionConfig(nil)},
		} {
			plan, diagnostics := mlflow.plan(typeName, probe[0], probe[1])
			wantDiagnostics(t, diagnostics)
			if plan.state.String() != probe[0].String() {
				t.Errorf("the plan of %s =\n  %s\nwant\n  %s", typeName, plan.state, probe[0])
			}
		}
		wantRequests(t, server)
	})
}

// The error of a move that could not take the old role away, or remove the
// old permission, leaves one request to its reader. It is the request that
// the provider sends for it itself: the method, the path and the body, as a
// destroy of the same state sends them.
func TestRequestsThatAMoveNamesAreTheOnesItSends(t *testing.T) {
	sent := func(t *testing.T, typeName string, state attributes, script func(server *scripted)) string {
		t.Helper()
		server := &scripted{t: t, auth: true, workspaces: true}
		script(server)
		_, diagnostics := server.configured(nil).destroy(typeName, state)
		wantDiagnostics(t, diagnostics)
		requests := server.requests()
		last := requests[len(requests)-1]
		method, rest, _ := strings.Cut(last, " 3.0:")
		path, body, _ := strings.Cut(rest, " ")
		return method + " /api/3.0/mlflow/" + path + " with the body " + body
	}
	t.Run("the role of an assignment", func(t *testing.T) {
		want := sent(t, roleAssignmentType, assignmentProbe(nil), func(server *scripted) {
			server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t)).on(roleUnassignRoute, emptyObject(t))
		})
		if got := unassignRequest(probeUser, 3); got != want {
			t.Errorf("the error names %q, and the provider sends %q", got, want)
		}
	})
	t.Run("the permission of a role", func(t *testing.T) {
		want := sent(t, rolePermissionType, permissionProbe(nil), func(server *scripted) {
			server.on(roleGetRoute, roleFound(t)).on(permissionRemoveRoute, emptyObject(t))
		})
		if got := removeRequest(3); got != want {
			t.Errorf("the error names %q, and the provider sends %q", got, want)
		}
	})
}

// A provider block that waits for values of the same apply has no client
// yet. The plan of a role then asks nobody, and leaves its workspace open.
func TestRolePlanWhileTheProviderWaits(t *testing.T) {
	clearEnvironment(t)
	mlflow := newProtocol(t)
	if diagnostics := mlflow.configure(map[string]any{"tracking_uri": unknown{}}); len(diagnostics) > 0 {
		t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
	}
	plan, diagnostics := mlflow.plan(roleType, nil, attributes{"name": probeRole})
	wantDiagnostics(t, diagnostics)
	want := attributes{"id": unknown{}, "name": probeRole, "workspace": unknown{}, "description": nil}
	if plan.state.String() != want.String() {
		t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, want)
	}
	_, diagnostics = mlflow.plan(roleType, roleProbe(nil), nil)
	wantDiagnostics(t, diagnostics)
	// A permission of such a provider is planned without a word of what the
	// release of its server has.
	_, diagnostics = mlflow.plan(rolePermissionType, nil, permissionConfig(attributes{"resource_type": "webhook"}))
	wantDiagnostics(t, diagnostics)
	// What follows from the role is left open by such a plan too, for a
	// role that it does not know: no server has to say so.
	plan, diagnostics = mlflow.plan(rolePermissionType, permissionProbe(nil), permissionConfig(attributes{"role_id": unknown{}}))
	wantDiagnostics(t, diagnostics)
	want = permissionProbe(attributes{"role_id": unknown{}, "id": unknown{}, "role_workspace": unknown{}})
	if plan.state.String() != want.String() {
		t.Errorf("the plan of a permission =\n  %s\nwant\n  %s", plan.state, want)
	}
	plan, diagnostics = mlflow.plan(roleAssignmentType, assignmentProbe(nil), assignmentConfig(attributes{"role_id": unknown{}}))
	wantDiagnostics(t, diagnostics)
	want = assignmentProbe(attributes{"role_id": unknown{}, "role_workspace": unknown{}, "user_id": unknown{}})
	if plan.state.String() != want.String() {
		t.Errorf("the plan of an assignment =\n  %s\nwant\n  %s", plan.state, want)
	}
}

func TestRoleCreate(t *testing.T) {
	created := func(t *testing.T) answer { return ok(recorded(t, "role-create.json")) }
	const (
		importCommand = "terraform import mlflow_role.<name> probe-ws/1"
		refusedByDB   = "The database of the MLflow server refused to store the role."
	)
	tests := []struct {
		name string
		// noWorkspaces makes the server one that runs without workspaces.
		noWorkspaces bool
		// version is the release of the server; the newest tested one when
		// empty.
		version      string
		nonAdmin     bool
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the workspace is asked for first, and the state is what the server returns", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, created(t)).on(roleGetRoute, roleFound(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{workspaceAsked, roleCreate, roleRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, created(t)).on(roleGetRoute, roleWith(t, probeRole, "probe-stored",
					probeRoleDescription, "Stored"))
			},
			wantState:    roleProbe(attributes{"name": "probe-stored", "description": "Stored"}),
			wantRequests: []string{workspaceAsked, roleCreate, roleRead},
		},
		{
			// No description in the request: an empty one would be stored as
			// an empty text.
			name: "without a description", config: attributes{"name": probeRole, "workspace": probeWorkspace},
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, created(t)).on(roleGetRoute, plainRole(t))
			},
			wantState: roleProbe(attributes{"description": nil}),
			wantRequests: []string{
				workspaceAsked, `POST 3.0:roles/create {"name":"probe-role","workspace":"probe-ws"}`, roleRead,
			},
		},
		{
			// Such a server has one workspace, which no request selects and
			// which the role is created in.
			name: "on a server without workspaces", noWorkspaces: true, config: attributes{"name": probeRole},
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, created(t)).on(roleGetRoute, roleWith(t, probeWorkspace, "default"))
			},
			wantState: roleProbe(attributes{"workspace": "default"}),
			wantRequests: []string{
				`POST 3.0:roles/create {"name":"probe-role","workspace":"default"}`, roleRead,
			},
		},
		{
			// An older release stores a role for a workspace it does not
			// have, so the provider asks every server before it sends one.
			name: "a workspace the server does not have: nothing is sent", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on("GET /version", answer{
					status: http.StatusNotFound,
					body:   strings.Replace(recorded(t, "workspace-not-found.json"), "team-a", probeWorkspace, 1),
				})
			},
			wantRequests: []string{workspaceAsked},
			wantErrors: []string{
				"The workspace does not exist", `has no workspace "probe-ws", and a role is created in a workspace that exists`,
				"Nothing was created.", "The workspace is the one the workspace attribute of this resource names.",
			},
		},
		{
			name: "the workspace cannot be asked for: nothing is sent", config: roleConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on("GET /version", badGateway) },
			wantRequests: []string{workspaceAsked},
			wantErrors: []string{
				"Cannot create the role", `The provider asks the server for the workspace "probe-ws" before it creates a role ` +
					`in it, and that failed`, "Nothing was created.",
			},
		},
		{
			// One release refuses the question about a workspace it has to
			// everybody but an administrator. That is no answer about the
			// workspace, and the server holds the create to what the user may
			// do there.
			name: "the question about the workspace is refused: the create is sent", nonAdmin: true, config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(versionRoute, refusedToUser(t)).on(roleCreateRoute, created(t)).on(roleGetRoute, roleFound(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{workspaceAsked, roleCreate, roleRead},
		},
		{
			name: "the question about the workspace is refused, and so is the create", nonAdmin: true, config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(versionRoute, refusedToUser(t)).on(roleCreateRoute, refusedToUser(t))
			},
			wantRequests: []string{workspaceAsked, roleCreate},
			wantErrors:   []string{"Cannot create the role", "Permission denied", managersOnly},
			wantAbsent:   []string{"The provider asks the server for the workspace"},
		},
		{
			name: "the name is taken: the import command of the holder, and nothing taken over", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, refusedWith(t, http.StatusBadRequest, "role-already-exists.json")).
					on(roleListRoute, rolesWith(t, probeRole)).on(roleGetRoute, roleFound(t))
			},
			wantRequests: []string{workspaceAsked, roleCreate, roleListed, "3.0:roles/get?role_id=1"},
			wantErrors: []string{
				"The role already exists", `A role named "probe-role" already exists in the workspace "probe-ws", with the id 1.`,
				"The provider does not take over a role it did not create.", importCommand, "`tofu import`",
			},
		},
		{
			// The two older tested releases end their sentence with the words
			// of their database, none of which reaches the error.
			name: "the name is taken, an older release", version: "3.14.0", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, refusedWith(t, http.StatusBadRequest, "role-already-exists-postgres-3.14.0.json")).
					on(roleListRoute, rolesWith(t, probeRole)).on(roleGetRoute, roleFound(t))
			},
			wantRequests: []string{workspaceAsked, roleCreate, roleListed, "3.0:roles/get?role_id=1"},
			wantErrors:   []string{"The role already exists", importCommand},
			wantAbsent:   []string{"psycopg2", "UniqueViolation", "unique_workspace_role_name", "DETAIL"},
		},
		{
			name: "the name is taken, and the list has no such role", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, refusedWith(t, http.StatusBadRequest, "role-already-exists.json")).
					on(roleListRoute, rolesWith(t, "another"))
			},
			wantRequests: []string{workspaceAsked, roleCreate, roleListed},
			wantErrors: []string{
				"Cannot create the role", `The server answered that a role named "probe-role" already exists, and holds none ` +
					`of that name when it is asked for it`, "Apply again.",
			},
		},
		{
			name: "the name is taken, and the list is refused", config: roleConfig(nil), nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, refusedWith(t, http.StatusBadRequest, "role-already-exists.json")).
					on(roleListRoute, refusedToUser(t))
			},
			wantRequests: []string{workspaceAsked, roleCreate, roleListed},
			wantErrors: []string{
				"Cannot create the role", "The provider then looked for it, to say how to import it, and that failed",
				"Permission denied", managersOnly,
			},
		},
		{
			// Nobody knows whether the request arrived. The list tells.
			name: "a lost answer, and the role is there: nothing is taken over on a guess", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, badGateway).on(roleListRoute, rolesWith(t, probeRole)).on(roleGetRoute, roleFound(t))
			},
			wantRequests: []string{workspaceAsked, roleCreate, roleListed, "3.0:roles/get?role_id=1"},
			wantErrors: []string{
				"The creation of the role was not confirmed", `The server now holds a role named "probe-role", with the id 1.`,
				"takes over nothing on a guess", importCommand,
			},
		},
		{
			name: "a lost answer, and the role is not there", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, badGateway).on(roleListRoute, rolesWith(t, "another"))
			},
			wantRequests: []string{workspaceAsked, roleCreate, roleListed},
			wantErrors: []string{
				"Cannot create the role", `The server holds no role named "probe-role" in the workspace "probe-ws", so the ` +
					`request was not applied. Apply again.`,
			},
		},
		{
			// What PostgreSQL says to a value that does not fit its column,
			// on a release that has no limit of its own.
			name: "the database refuses a value", version: "3.14.0", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, refusedWith(t, http.StatusBadRequest, "role-name-too-long-postgres-3.14.0.json")).
					on(roleListRoute, rolesWith(t, "another"))
			},
			wantRequests: []string{workspaceAsked, roleCreate, roleListed},
			wantErrors:   []string{"Cannot create the role", refusedByDB, "too long for its column"},
			wantAbsent:   []string{"psycopg2", "StringDataRightTruncation", "character varying"},
		},
		{
			name: "refused: who may manage roles", nonAdmin: true, config: roleConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on(roleCreateRoute, refusedToUser(t)) },
			wantRequests: []string{workspaceAsked, roleCreate},
			wantErrors:   []string{"Cannot create the role", "Permission denied", managersOnly},
			wantAbsent:   []string{"state rm"},
		},
		{
			name: "created and not read back: in the state all the same, with what the create answered", config: roleConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleCreateRoute, created(t)).on(roleGetRoute, badGateway)
			},
			wantState: roleProbe(nil), wantRequests: []string{workspaceAsked, roleCreate, roleRead},
			wantErrors: []string{
				"The role was created and could not be read", `The role "probe-role" was created with the id 3`,
				"It is in the Terraform state.", "tainted",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: !tc.noWorkspaces, version: tc.version, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(roleType, nil, tc.config)
			if len(tc.wantErrors) == 0 {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the create succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// A value that no plan knew and that turns out to be one the validators
// refuse is not sent: an older release would store a role under the prefix
// of the server's own roles, or one with an empty description.
func TestRoleApplyRefusesWhatNoPlanKnew(t *testing.T) {
	tests := []struct {
		name      string
		prior     attributes
		planned   attributes
		wantError string
	}{
		{
			name: "a name of the server's own roles", planned: roleProbe(attributes{"id": unknown{}, "name": "__user_7__"}),
			wantError: "name turned out to be a name that starts with __user_. Nothing was sent to the server.",
		},
		{
			name: "an empty description", planned: roleProbe(attributes{"id": unknown{}, "description": ""}),
			wantError: "description turned out to have 0 characters, and a description has 1 to 1024. Nothing was sent",
		},
		{
			name: "a rename to a name of white space", prior: roleProbe(nil), planned: roleProbe(attributes{"name": " "}),
			wantError: "name turned out to be a name that is only white space. Nothing was sent to the server.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			state, diagnostics := server.configured(nil).applyPlanned(roleType, tc.prior, tc.planned, roleConfig(attributes{
				"name": unknown{}, "description": unknown{},
			}))
			wantDiagnostics(t, diagnostics, tc.wantError)
			wantState(t, state, tc.prior)
			wantRequests(t, server)
		})
	}
}

func TestRoleRead(t *testing.T) {
	tests := []struct {
		name         string
		nonAdmin     bool
		noWorkspaces bool
		state        attributes
		answer       func(t *testing.T) answer
		// wantState is nil when the resource leaves the state.
		wantState    attributes
		wantErrors   []string
		wantWarnings []string
		wantAbsent   []string
	}{
		{name: "found", state: roleProbe(nil), answer: roleFound, wantState: roleProbe(nil)},
		{
			name: "a role without a description has none in the state", state: roleProbe(nil), answer: plainRole,
			wantState: roleProbe(attributes{"description": nil}),
		},
		{
			// The server keeps a description that was taken away as an empty
			// text, which is none to the configuration.
			name: "a description that was taken away is none", state: roleProbe(nil),
			answer: func(t *testing.T) answer {
				return ok(strings.Replace(recorded(t, "role-update-cleared.json"), "probe-renamed", probeRole, 1))
			},
			wantState: roleProbe(attributes{"description": nil}),
		},
		{
			name: "what somebody changed on the server is in the state", state: roleProbe(nil),
			answer:    func(t *testing.T) answer { return roleWith(t, probeRoleDescription, "Changed") },
			wantState: roleProbe(attributes{"description": "Changed"}),
		},
		{name: "gone: the resource leaves the state", state: roleProbe(nil), answer: roleGone},
		{
			// Also the answer for a role that does not exist, to everybody
			// but an administrator: never "the role is gone".
			name: "refused: an error, and the role stays in the state", nonAdmin: true, state: roleProbe(nil),
			answer: refusedToUser, wantState: roleProbe(nil),
			wantErrors: []string{
				"Cannot read the role", "Permission denied", managersOnly,
				"the app answers in the same words for a role that does not exist",
				"If the role is gone, the plans of this resource keep failing with this refusal", "`terraform state rm <address>`",
			},
		},
		{
			name: "a page of a proxy is not the role being gone", state: roleProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "missing-route.html") },
			wantState: roleProbe(nil), wantErrors: []string{"Cannot read the role"},
		},
		{
			// Nothing moves a role: this one got the id after the role of the
			// state was deleted, as SQLite gives ids out.
			name: "the id belongs to a role of another workspace: the resource leaves the state", state: roleProbe(nil),
			answer: func(t *testing.T) answer { return roleWith(t, probeWorkspace, "probe-other", probeRole, "newcomer") },
			wantWarnings: []string{
				"The role is another one than the one in the state",
				`The server has a role with the id 3 in the workspace "probe-other", named "newcomer", and the Terraform ` +
					`state has that id for the role "probe-role" in the workspace "probe-ws".`,
				"Nothing moves a role to another workspace", "The resource leaves the state, and the plan now shows a create.",
			},
		},
		{
			// The server makes such a role whenever a user creates something,
			// and on SQLite it gets the id of a role that was deleted. No
			// state has one and no rename makes one, so this is no rename of
			// the role of the state, in whatever workspace it is.
			name:  "the id belongs to a role of the server's own in the same workspace: the resource leaves the state",
			state: roleProbe(nil), answer: serversOwn,
			wantWarnings: []string{
				"The role is another one than the one in the state",
				`The server has a role with the id 3 in the workspace "probe-ws", named "__user_2__", and the Terraform ` +
					`state has that id for the role "probe-role" in the workspace "probe-ws".`,
				serversOwnSaid + ", and its id was given to a role that the server made afterwards, as a server does whose " +
					"database is SQLite.",
				"The resource leaves the state, and the plan now shows a create.",
			},
			wantAbsent: []string{"Somebody renamed the role", "Nothing moves a role", "The role is one of the server's own"},
		},
		{
			// A rename, or another role that took the id in the same
			// workspace: nothing tells the two apart, and the warning says so.
			name: "the id has another name in the same workspace: in the state, with a warning", state: roleProbe(nil),
			answer:    func(t *testing.T) answer { return roleWith(t, probeRole, "newcomer") },
			wantState: roleProbe(attributes{"name": "newcomer"}),
			wantWarnings: []string{
				"The role has another name on the server",
				`The Terraform state has the role with the id 3 in the workspace "probe-ws" as "probe-role", and the server ` +
					`has "newcomer" under that id.`,
				"Somebody renamed the role, and an apply gives it the name of the configuration again.",
				"as SQLite does", "`terraform state rm <address>` before the next apply",
			},
		},
		{
			name: "after an import by the id alone, the workspace is the one of the role", state: attributes{"id": int64(3)},
			answer: roleFound, wantState: roleProbe(nil),
		},
		{
			name: "after an import with the workspace of the role in front", answer: roleFound, wantState: roleProbe(nil),
			state: attributes{"id": int64(3), "workspace": probeWorkspace},
		},
		{
			name: "after an import with another workspace in front: an error that names both", answer: roleFound,
			state:     attributes{"id": int64(3), "workspace": "probe-other"},
			wantState: attributes{"id": int64(3), "workspace": "probe-other", "name": nil, "description": nil},
			wantErrors: []string{
				"The role is in another workspace",
				`The import ID names the workspace "probe-other", and the role with the id 3, "probe-role", is in the ` +
					`workspace "probe-ws". Nothing was imported. Import it as probe-ws/3, or by its id alone.`,
			},
		},
		{
			// The server keeps what one user holds directly in such a role.
			name: "an import of a role of the server's own", state: attributes{"id": int64(3)},
			answer:    func(t *testing.T) answer { return roleWith(t, probeRole, "__user_2__") },
			wantState: attributes{"id": int64(3), "workspace": nil, "name": nil, "description": nil},
			wantErrors: []string{
				"The role is one of the server's own",
				`The role "__user_2__" with the id 3 is one of the server's own`, "Nothing was imported.",
			},
		},
		{
			name: "an import that is refused says nothing of the state", nonAdmin: true, state: attributes{"id": int64(3)},
			answer: refusedToUser, wantState: attributes{"id": int64(3), "workspace": nil, "name": nil, "description": nil},
			wantErrors: []string{"Cannot read the role", "Permission denied", managersOnly},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "on a server without workspaces", noWorkspaces: true, state: roleProbe(attributes{"workspace": "default"}),
			answer:    func(t *testing.T) answer { return roleWith(t, probeWorkspace, "default") },
			wantState: roleProbe(attributes{"workspace": "default"}),
		},
		{
			name: "an import on a server without workspaces", noWorkspaces: true, state: attributes{"id": int64(3)},
			answer:    func(t *testing.T) answer { return roleWith(t, probeWorkspace, "default") },
			wantState: roleProbe(attributes{"workspace": "default"}),
		},
		{
			// A server without workspaces stores whatever text a role was
			// given for its workspace, and uses the roles of the default one
			// alone. In the state such a role would have a workspace that the
			// plan refuses in every configuration for this server.
			name: "an import of a role for another workspace, on a server without workspaces", noWorkspaces: true,
			state: attributes{"id": int64(3)}, answer: roleFound,
			wantState: attributes{"id": int64(3), "workspace": nil, "name": nil, "description": nil},
			wantErrors: []string{
				"The role is for a workspace the server does not have",
				`The role with the id 3, "probe-role", was stored for the workspace "probe-ws", and the MLflow server at`,
				`runs without workspaces. Such a server keeps the roles it uses in the workspace "default"`,
				"Nothing was imported.",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, auth: true, workspaces: !tc.noWorkspaces, nonAdmin: tc.nonAdmin}).
				on(roleGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(roleType, tc.state)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the read succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			default:
				if hasError(diagnostics) {
					t.Fatalf("the read failed: %s", texts(diagnostics))
				}
				wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			// One request, and no header: a role names its workspace itself.
			wantRequests(t, server, roleRead)
		})
	}
}

func TestRoleUpdate(t *testing.T) {
	const (
		renamed = "probe-renamed"
		rename  = `PATCH 3.0:roles/update {"role_id":3,"name":"probe-renamed"}`
	)
	afterRename := func(t *testing.T) answer { return roleWith(t, probeRole, renamed) }
	tests := []struct {
		name         string
		version      string
		nonAdmin     bool
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "another name: the role is read first, and it keeps its id", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, ok(recorded(t, "role-update.json"))).on(roleGetRoute, roleFound(t), afterRename(t))
			},
			wantState: roleProbe(attributes{"name": renamed}), wantRequests: []string{roleRead, rename, roleRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, ok(recorded(t, "role-update.json"))).
					on(roleGetRoute, roleFound(t), roleWith(t, probeRole, "probe-stored", probeRoleDescription, "Stored"))
			},
			wantState:    roleProbe(attributes{"name": "probe-stored", "description": "Stored"}),
			wantRequests: []string{roleRead, rename, roleRead},
		},
		{
			// The role of the state was deleted, and its id went to a role of
			// another workspace: a plan that was made before, or without a
			// refresh, does not rename that one.
			name: "the id belongs to a role of another workspace: nothing is sent", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleWith(t, probeWorkspace, "probe-other", probeRole, "newcomer"))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"The role is another one than the one in the state",
				`The server has a role with the id 3 in the workspace "probe-other", named "newcomer", and the Terraform ` +
					`state has that id for the role "probe-role" in the workspace "probe-ws".`,
				"Nothing was changed. Plan again: the resource leaves the state, and the plan shows a create.",
			},
		},
		{
			// A plan that took such a role for a rename, or that was made
			// before the id went to it, does not give the role of a user the
			// name of the configuration.
			name:      "the id belongs to a role of the server's own: nothing is sent",
			config:    roleConfig(attributes{"name": renamed}),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, serversOwn(t)) },
			wantState: roleProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"The role is another one than the one in the state",
				`The server has a role with the id 3 in the workspace "probe-ws", named "__user_2__"`, serversOwnSaid,
				"Nothing was changed. Plan again: the resource leaves the state, and the plan shows a create.",
			},
			wantAbsent: []string{"Nothing moves a role"},
		},
		{
			name: "the role is gone: nothing is sent", config: roleConfig(attributes{"name": renamed}),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantState: roleProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role", "The role was removed on the server since the plan was made. Plan again",
			},
		},
		{
			name: "the role cannot be read: nothing is sent", nonAdmin: true, config: roleConfig(attributes{"name": renamed}),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, refusedToUser(t)) },
			wantState: roleProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role", "The provider reads a role before it changes it, and that failed",
				"Permission denied", managersOnly, "Nothing was changed.",
			},
		},
		{
			name: "another description", config: roleConfig(attributes{"description": "Reads and edits"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, ok(recorded(t, "role-update.json"))).
					on(roleGetRoute, roleFound(t), roleWith(t, probeRoleDescription, "Reads and edits"))
			},
			wantState:    roleProbe(attributes{"description": "Reads and edits"}),
			wantRequests: []string{roleRead, `PATCH 3.0:roles/update {"role_id":3,"description":"Reads and edits"}`, roleRead},
		},
		{
			// Sent as an empty text, which is all the server has for none,
			// and none in the state.
			name: "a description that goes", config: attributes{"name": probeRole, "workspace": probeWorkspace},
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, ok(recorded(t, "role-update-cleared.json"))).
					on(roleGetRoute, roleFound(t), ok(strings.Replace(recorded(t, "role-update-cleared.json"), renamed, probeRole, 1)))
			},
			wantState:    roleProbe(attributes{"description": nil}),
			wantRequests: []string{roleRead, `PATCH 3.0:roles/update {"role_id":3,"description":""}`, roleRead},
		},
		{
			name: "both in one request", config: roleConfig(attributes{"name": renamed, "description": "Reads and edits"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, ok(recorded(t, "role-update.json"))).
					on(roleGetRoute, roleFound(t), roleWith(t, probeRole, renamed, probeRoleDescription, "Reads and edits"))
			},
			wantState: roleProbe(attributes{"name": renamed, "description": "Reads and edits"}),
			wantRequests: []string{
				roleRead, `PATCH 3.0:roles/update {"role_id":3,"name":"probe-renamed","description":"Reads and edits"}`, roleRead,
			},
		},
		{
			name: "the new name is taken: the holder and its import command", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, refusedWith(t, http.StatusBadRequest, "role-rename-taken.json")).
					on(roleListRoute, rolesWith(t, renamed)).on(roleGetRoute, roleFound(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename, roleListed},
			wantErrors: []string{
				"The name is in use", `The role "probe-role" cannot be renamed to "probe-renamed": that name belongs to ` +
					`another role in the workspace "probe-ws", with the id 1.`,
				"Nothing was changed, and the Terraform state keeps the old name.",
				"terraform import mlflow_role.<name> probe-ws/1", "`tofu import`",
			},
		},
		{
			name: "the new name is taken, and the list has no such role", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, refusedWith(t, http.StatusBadRequest, "role-rename-taken.json")).
					on(roleListRoute, rolesWith(t, "another")).on(roleGetRoute, roleFound(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename, roleListed},
			wantErrors: []string{"Cannot change the role", "the holder may have been removed in between. Apply again."},
		},
		{
			name: "the new name is taken, and the list is refused", nonAdmin: true, config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, refusedWith(t, http.StatusBadRequest, "role-rename-taken.json")).
					on(roleListRoute, refusedToUser(t)).on(roleGetRoute, roleFound(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename, roleListed},
			wantErrors: []string{
				"Cannot change the role", `The server refused to rename the role "probe-role" to "probe-renamed" because ` +
					`the name is taken. The provider then looked for the holder of the name, and that failed`, managersOnly,
			},
		},
		{
			name: "the role went between the read and the update", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleUpdateRoute, roleGone(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename},
			wantErrors: []string{
				"Cannot change the role", "The role was removed on the server while it was changed. Plan again",
			},
		},
		{
			name: "a lost answer: the state stays, and the update can be sent again", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleUpdateRoute, badGateway)
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename},
			wantErrors: []string{
				"The change of the role was not confirmed", "The Terraform state was not changed. Apply again",
			},
		},
		{
			name: "the database refuses a value", version: "3.14.0", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).
					on(roleUpdateRoute, refusedWith(t, http.StatusBadRequest, "role-rename-too-long-postgres-3.14.0.json"))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename},
			wantErrors: []string{"Cannot change the role", "The database of the MLflow server refused to store the role."},
			wantAbsent: []string{"psycopg2", "autoflush", "character varying"},
		},
		{
			// A user with a role in the workspace who may not manage it reads
			// the role and changes nothing of it.
			name: "refused", nonAdmin: true, config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleUpdateRoute, refusedToUser(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename},
			wantErrors: []string{"Cannot change the role", "Permission denied", managersOnly, "`terraform state rm <address>`"},
		},
		{
			name: "changed and not read back: the state stays what it was", config: roleConfig(attributes{"name": renamed}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleUpdateRoute, ok(recorded(t, "role-update.json"))).on(roleGetRoute, roleFound(t), badGateway)
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, rename, roleRead},
			wantErrors: []string{"The role was changed and could not be read"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, version: tc.version, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(roleType, roleProbe(nil), tc.config)
			if len(tc.wantErrors) == 0 {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the update succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRoleDelete(t *testing.T) {
	const went = "The permissions of the role were deleted with it, and its holders lost it"
	tests := []struct {
		name         string
		nonAdmin     bool
		noWorkspaces bool
		state        attributes
		script       func(t *testing.T, server *scripted)
		// wantState is nil when the destroy went through.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
		wantAbsent   []string
	}{
		{
			name: "a role that holds nothing: nothing to say", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(roleHoldersRoute, noHolders(t)).on(roleDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete},
		},
		{
			// Asked before the delete: the server no longer knows afterwards.
			name: "a role with permissions and holders: the destroy says what went", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t)).on(roleDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete},
			wantWarnings: []string{
				went, `The role "probe-role" in the workspace "probe-ws" is deleted, and with it 2 permissions (READ on every ` +
					`experiment, EDIT on the registered model "probe-model"), and the assignments of the 2 users who held it.`,
			},
		},
		{
			name: "on a server without workspaces the warning names none", noWorkspaces: true,
			state: roleProbe(attributes{"workspace": "default"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleWith(t, probeWorkspace, "default")).on(roleHoldersRoute, noHolders(t)).
					on(roleDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete},
			wantWarnings: []string{went, `The role "probe-role" is deleted, and with it 2 permissions`},
			wantAbsent:   []string{"in the workspace", "users who held"},
		},
		{
			// The delete names the role by its id alone, and the look is what
			// holds it to the role of the state: whose id it is nobody knows
			// then.
			name: "the look fails: nothing is sent", state: roleProbe(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(roleGetRoute, badGateway)
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot delete the role", "The provider reads a role before it deletes it, and that failed", "HTTP 502",
				"Nothing was deleted.",
			},
		},
		{
			name: "gone already: nothing is sent, and nothing is said", state: roleProbe(nil),
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantRequests: []string{roleRead},
		},
		{
			// The role of the state is gone, and the one that has its id now
			// is not deleted.
			name: "the id belongs to a role of another workspace: nothing is deleted", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleWith(t, probeWorkspace, "probe-other")).on(roleHoldersRoute, noHolders(t))
			},
			wantRequests: []string{roleRead, roleHolders},
			wantWarnings: []string{
				"The role was gone already", `in the workspace "probe-other"`, "Nothing was deleted.",
			},
		},
		{
			// In the same workspace too: what one user holds directly is not
			// deleted with a role that is gone.
			name: "the id belongs to a role of the server's own: nothing is deleted", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, serversOwn(t)).on(roleHoldersRoute, holders(t))
			},
			wantRequests: []string{roleRead, roleHolders},
			wantWarnings: []string{
				"The role was gone already", `in the workspace "probe-ws", named "__user_2__"`, serversOwnSaid,
				"Nothing was deleted.",
			},
			wantAbsent: []string{"Nothing moves a role", "is deleted, and with it"},
		},
		{
			name: "gone between the look and the delete", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(roleHoldersRoute, noHolders(t)).on(roleDeleteRoute, roleGone(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete},
		},
		{
			// An answer that says for certain that nothing was deleted is
			// reported as it is, without another question.
			name: "the server fails the delete", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(roleHoldersRoute, noHolders(t)).
					on(roleDeleteRoute, refusedWith(t, http.StatusBadRequest, "bad-parameter.json"))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, roleHolders, roleDelete},
			wantErrors: []string{"Cannot delete the role", "INVALID_PARAMETER_VALUE"},
			wantAbsent: []string{"The role is still there.", "not known"},
		},
		{
			// The delete may have been applied. A read tells.
			name: "a lost answer, and the role is gone", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleGone(t)).on(roleHoldersRoute, noHolders(t)).
					on(roleDeleteRoute, badGateway)
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete, roleRead},
		},
		{
			name: "a lost answer, and the role is still there", state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(roleHoldersRoute, noHolders(t)).on(roleDeleteRoute, badGateway)
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, roleHolders, roleDelete, roleRead},
			wantErrors: []string{"Cannot delete the role", "The role is still there."},
		},
		{
			// The refusal is also the answer for a role that is gone, and so
			// is the refusal of the read that follows, and of the list after
			// it: nothing is said of what the server holds.
			name: "refused, and the read and the list are refused too", nonAdmin: true, state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), refusedToUser(t)).on(roleHoldersRoute, refusedToUser(t)).
					on(roleDeleteRoute, refusedToUser(t)).on(roleListRoute, refusedToUser(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, roleHolders, roleDelete, roleRead, roleListed},
			wantErrors: []string{
				"Cannot delete the role", "Permission denied", managersOnly,
				"Whether the role is deleted is not known, because reading it failed too",
			},
		},
		{
			// What a user who manages the workspace gets when MLflow answers a
			// delete that it applied with its 503: the client sends the delete
			// again, which is refused because the role is gone, and so is the
			// read. The list of the workspace, which that user may read, no
			// longer has the role: the destroy is done, and says what went.
			name: "refused, the read is refused too, and the list of the workspace does not have the role", nonAdmin: true,
			state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), refusedToUser(t)).on(roleHoldersRoute, holders(t)).
					on(roleDeleteRoute, refusedToUser(t)).on(roleListRoute, rolesWith(t, "another"))
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete, roleRead, roleListed},
			wantWarnings: []string{went, "is deleted, and with it 2 permissions", "the assignments of the 2 users who held it"},
		},
		{
			name: "refused, the read is refused too, and the list of the workspace has the role", nonAdmin: true,
			state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), refusedToUser(t)).on(roleHoldersRoute, refusedToUser(t)).
					on(roleDeleteRoute, refusedToUser(t)).on(roleListRoute, roleListedAlone(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, roleHolders, roleDelete, roleRead, roleListed},
			wantErrors: []string{"Cannot delete the role", "Permission denied", managersOnly, "The role is still there."},
		},
		{
			// A refusal of the look is not the role being gone: the delete is
			// sent, and what it leaves open is asked for.
			name: "the look is refused, and so are the delete, the read and the list", nonAdmin: true, state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, refusedToUser(t)).on(roleDeleteRoute, refusedToUser(t)).
					on(roleListRoute, refusedToUser(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, roleDelete, roleRead, roleListed},
			wantErrors: []string{
				"Cannot delete the role", "Permission denied", managersOnly,
				"Whether the role is deleted is not known, because reading it failed too",
			},
		},
		{
			name: "the look is refused, and the list of the workspace has the role", nonAdmin: true, state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, refusedToUser(t)).on(roleDeleteRoute, refusedToUser(t)).
					on(roleListRoute, roleListedAlone(t))
			},
			wantState: roleProbe(nil), wantRequests: []string{roleRead, roleDelete, roleRead, roleListed},
			wantErrors: []string{"Cannot delete the role", "Permission denied", "The role is still there."},
		},
		{
			// The list of the workspace tells what the refusals leave open:
			// the role is gone, and nobody could ask what went with it.
			name: "the look is refused, and the list of the workspace does not have the role", nonAdmin: true,
			state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, refusedToUser(t)).on(roleDeleteRoute, refusedToUser(t)).
					on(roleListRoute, rolesWith(t, "another"))
			},
			wantRequests: []string{roleRead, roleDelete, roleRead, roleListed},
			wantWarnings: []string{
				went, "What those were is not known, because the provider could not ask before the delete",
			},
		},
		{
			// Without permissions, all that may have gone with the role are
			// its holders, and nobody could ask for them.
			name: "a role without permissions whose holders cannot be asked for", nonAdmin: true, state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(roleHoldersRoute, refusedToUser(t)).on(roleDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete},
			wantWarnings: []string{
				went, "is deleted, and with it the assignments of whoever held it, which the provider could not ask for",
			},
		},
		{
			name: "refused, and the role is gone", nonAdmin: true, state: roleProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleGone(t)).on(roleHoldersRoute, noHolders(t)).
					on(roleDeleteRoute, refusedToUser(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleDelete, roleRead},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: !tc.noWorkspaces, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).destroy(roleType, tc.state)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the destroy succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			default:
				if hasError(diagnostics) {
					t.Fatalf("the destroy failed: %s", texts(diagnostics))
				}
				wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRoleImport(t *testing.T) {
	tests := []struct {
		name         string
		noWorkspaces bool
		id           string
		want         attributes
		wantErrors   []string
	}{
		{name: "the id", id: "5", want: attributes{"id": int64(5), "workspace": nil}},
		{name: "the id on a server without workspaces", noWorkspaces: true, id: "5", want: attributes{"id": int64(5), "workspace": nil}},
		{name: "a workspace in front", id: "team-a/5", want: attributes{"id": int64(5), "workspace": "team-a"}},
		{
			name: "a workspace in front, for a server without workspaces", noWorkspaces: true, id: "team-a/5",
			wantErrors: []string{
				"The server runs without workspaces", `The import ID "team-a/5" names the workspace "team-a"`,
				"Import the role by its id alone: 5.",
			},
		},
		{
			// A name may be any text, digits alone included: an id that could
			// also be a name would mean two things.
			name: "a name", id: "readers",
			wantErrors: []string{
				"Invalid import ID", `Expected the id of the role, a number such as 5, or on a server with workspaces ` +
					`<workspace>/<id>; got "readers".`, "A role cannot be imported by its name",
				"The data source mlflow_role finds the id of a role by its workspace and its name",
				"/api/3.0/mlflow/roles/list?workspace=<workspace>",
			},
		},
		{name: "a workspace and a name", id: "team-a/readers", wantErrors: []string{"Invalid import ID"}},
		{name: "zero", id: "0", wantErrors: []string{"Invalid import ID"}},
		{name: "a number with a zero in front", id: "05", wantErrors: []string{"Invalid import ID"}},
		{name: "a number that no id can be", id: "99999999999999999999", wantErrors: []string{"Invalid import ID"}},
		{name: "three parts", id: "team-a/5/6", wantErrors: []string{"Invalid import ID"}},
		{name: "nothing", id: "", wantErrors: []string{"Invalid import ID"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: !tc.noWorkspaces}
			state, diagnostics := server.configured(nil).importing(roleType, tc.id)
			if len(tc.wantErrors) > 0 {
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
				if state != nil {
					t.Errorf("the import returns the state %s, want none", state)
				}
				return
			}
			wantDiagnostics(t, diagnostics)
			// Nothing but the id and the workspace the id named: the read
			// that follows has the rest, and holds the workspace to the role.
			wantState(t, state, merged(attributes{"name": nil, "description": nil}, tc.want))
			wantRequests(t, server)
		})
	}
}

// What a warning says of one permission of a role.
func TestRolePermissionText(t *testing.T) {
	for _, tc := range []struct {
		permission client.RolePermission
		want       string
	}{
		{client.RolePermission{ResourceType: "experiment", ResourcePattern: "*", Permission: "READ"}, "READ on every experiment"},
		{
			client.RolePermission{ResourceType: "registered_model", ResourcePattern: "probe-model", Permission: "EDIT"},
			`EDIT on the registered model "probe-model"`,
		},
		{
			client.RolePermission{ResourceType: "gateway_endpoint", ResourcePattern: "e-1", Permission: "USE"},
			`USE on the gateway endpoint "e-1"`,
		},
		// The pattern of a workspace names nothing: it is the one of the role.
		{client.RolePermission{ResourceType: "workspace", ResourcePattern: "*", Permission: "MANAGE"}, "MANAGE on the workspace"},
	} {
		if got := rolePermissionText(tc.permission); got != tc.want {
			t.Errorf("rolePermissionText(%+v) = %q, want %q", tc.permission, got, tc.want)
		}
	}
}
