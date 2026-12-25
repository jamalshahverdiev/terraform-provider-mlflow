package provider

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	userPermissionType = "mlflow_user_permission"

	grantRoute  = "POST /api/3.0/mlflow/users/permissions/grant"
	revokeRoute = "POST /api/3.0/mlflow/users/permissions/revoke"

	// The two requests about the permission belong to its workspace. The
	// roles of the user are asked for without one.
	granted = `POST 3.0:users/permissions/grant {"username":"probe-user","resource_type":"registered_model",` +
		`"resource_id":"probe-model","permission":"READ"} [in probe-ws]`
	revoked = `POST 3.0:users/permissions/revoke {"username":"probe-user","resource_type":"registered_model",` +
		`"resource_id":"probe-model"} [in probe-ws]`
	grantChanged = `PATCH 3.0:roles/permissions/update {"role_permission_id":4,"permission":"EDIT"}`

	grantImportCommand = "terraform import mlflow_user_permission.<name> probe-ws/probe-user/registered_model/probe-model"

	// What the explanation of a refusal says about the permissions of a
	// single user.
	grantersOnly = "MLflow's basic-auth app lets an administrator grant every permission and read those of every user."
)

// grantConfig is the configuration of the first permission that
// user-roles-list-granted.json has for the user itself: the registered
// model probe-model of the workspace probe-ws may be read.
func grantConfig(changes attributes) attributes {
	return merged(attributes{
		"username": probeUser, "workspace": probeWorkspace, "resource_type": "registered_model",
		"resource_pattern": "probe-model", "permission": "READ",
	}, changes)
}

// grantProbe is its state: the permission has the id 4 in the role of the
// server's own, which is named after the id 2 of the user.
func grantProbe(changes attributes) attributes {
	return grantConfig(merged(attributes{"id": int64(4), "user_id": int64(2)}, changes))
}

// grantNew is what a plan has for a permission that is yet to be granted.
func grantNew(changes attributes) attributes {
	return grantProbe(merged(attributes{"id": unknown{}, "user_id": unknown{}}, changes))
}

// leftOut is what a user who manages another workspace and not the one of
// the permission is shown of the user: its roles, and none in probe-ws.
func leftOut(t *testing.T) answer {
	t.Helper()
	return grantsHeld(t, `"workspace":"probe-ws"`, `"workspace":"probe-kept"`)
}

// anotherAccounts is what the user holds when it is another account than
// the one of the state: the same permissions, in roles that the server
// named after the id 5.
func anotherAccounts(t *testing.T) answer {
	t.Helper()
	return grantsHeld(t, "__user_2__", "__user_5__")
}

// notShown is what the explanation of an answer says that leaves out the
// workspace of the permission.
const notShown = `The server answered the provider's user with the roles of the user "probe-user", and with none in the ` +
	`workspace "probe-ws".`

// Two roles of the server's own in the workspace of the permission, each
// with a permission for the model: the one of the user of user-get.json,
// and the one in which the server keeps what the user with the id 5 holds
// directly.
const (
	ownRole = `{"id":4,"name":"__user_2__","workspace":"probe-ws","description":null,"permissions":[{"id":4,` +
		`"role_id":4,"resource_type":"registered_model","resource_pattern":"probe-model","permission":"READ"}]}`
	anothersRole = `{"id":9,"name":"__user_5__","workspace":"probe-ws","description":null,"permissions":[{"id":14,` +
		`"role_id":9,"resource_type":"registered_model","resource_pattern":"probe-model","permission":"MANAGE"}]}`
)

// rolesOf is an answer with the roles of a user, in the order they are
// given in.
func rolesOf(roles ...string) answer {
	return ok(`{"roles":[` + strings.Join(roles, ",") + `]}`)
}

// grantsHeld is what the user of the recorded answers holds: a role of the
// workspace, the two permissions of its own there, and one in the default
// workspace. Some of its texts can be replaced.
func grantsHeld(t *testing.T, pairs ...string) answer {
	t.Helper()
	return ok(strings.NewReplacer(pairs...).Replace(recorded(t, "user-roles-list-granted.json")))
}

func TestUserPermissionValidate(t *testing.T) {
	tests := []struct {
		name      string
		config    attributes
		wantError string // empty: valid
	}{
		{name: "one registered model", config: grantConfig(nil)},
		{name: "no workspace", config: grantConfig(attributes{"workspace": nil})},
		{name: "every experiment", config: grantConfig(attributes{"resource_type": "experiment", "resource_pattern": "*"})},
		{name: "one experiment", config: grantConfig(attributes{"resource_type": "experiment", "resource_pattern": "12"})},
		{name: "one scorer", config: grantConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/relevance"})},
		{name: "a type no tested release has", config: grantConfig(attributes{"resource_type": "dataset"})},
		{
			name:   "values that are not known yet",
			config: attributes{"username": unknown{}, "resource_type": unknown{}, "resource_pattern": unknown{}, "permission": unknown{}},
		},
		{
			// The server refuses it for a single user in every request.
			name: "a workspace", config: grantConfig(attributes{"resource_type": "workspace", "resource_pattern": "*", "permission": "USE"}),
			wantError: "MLflow keeps the permission for a workspace in a role, and refuses one for a single user. Give the " +
				`user a role that has it: an mlflow_role with an mlflow_role_permission whose resource_type is "workspace", ` +
				"and an mlflow_role_assignment of that role to the user.",
		},
		{
			name: "no permission", config: grantConfig(attributes{"permission": "NO_PERMISSIONS"}),
			wantError: "NO_PERMISSIONS is a word MLflow knows and stores for nobody",
		},
		{
			// The forms of a pattern are those of a permission of a role.
			name: "an experiment with a zero in front", config: grantConfig(attributes{"resource_type": "experiment", "resource_pattern": "077"}),
			wantError: `a number, in digits only and without leading zeros; got "077". For every experiment it is "*".`,
		},
		{
			name: "a scorer whose name is not written as a URL has it", config: grantConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/my scorer"}),
			wantError: `For the scorer "my scorer" of the experiment 12 that is "12/my%20scorer".`,
		},
		{
			// A name has one spelling, for a single user as for a role.
			name: "a scorer with a sequence for a character that stays as it is", config: grantConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/%41bc"}),
			wantError: `For the scorer "Abc" of the experiment 12, which is how those sequences read, the pattern is ` +
				`"12/Abc"; for a scorer whose name is "%41bc", with each % as a part of it, it is "12/%2541bc".`,
		},
		{
			name: "a scorer with a sequence that is no text", config: grantConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/%FF"}),
			wantError: `For a scorer whose name is "%FF", with each % as a part of it, the pattern is "12/%25FF".`,
		},
		{
			name:   "a scorer whose name is written as a URL has it",
			config: grantConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/my%20scorer%2Fv2"}),
		},
		{
			name: "a skill of an organization without the sign", config: grantConfig(attributes{"resource_type": "skill", "resource_pattern": "acme/summarize"}),
			wantError: `got "acme/summarize"`,
		},
		{
			name: "a type in upper case", config: grantConfig(attributes{"resource_type": "Experiment"}),
			wantError: `The value "Experiment" must be in lower case`,
		},
		{
			name: "a permission in lower case", config: grantConfig(attributes{"permission": "read"}),
			wantError: `The value "read" must be in upper case`,
		},
		{
			name: "an empty pattern", config: grantConfig(attributes{"resource_pattern": ""}),
			wantError: "The value must not be empty or only white space.",
		},
		{
			name: "a pattern of 256 characters", config: grantConfig(attributes{"resource_pattern": strings.Repeat("p", 256)}),
			wantError: "character count must be at most 255",
		},
		{name: "no name", config: grantConfig(attributes{"username": ""}), wantError: "character count must be between 1 and 255"},
		{name: "an empty workspace", config: grantConfig(attributes{"workspace": ""}), wantError: "string length must be at least 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateResource(userPermissionType, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
		})
	}
}

// The plan settles the workspace, and refuses what the release of the
// server does not have. It asks the server what it is and nothing else.
func TestUserPermissionPlan(t *testing.T) {
	const newest = "3.18.1"
	tests := []struct {
		name         string
		version      string
		noAuth       bool
		noWorkspaces bool
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantErrors   []string
	}{
		{name: "a new permission", version: newest, config: grantConfig(nil), want: grantNew(nil)},
		{
			name: "without a workspace it is the one of the provider", version: newest, config: grantConfig(attributes{"workspace": nil}),
			want: grantNew(attributes{"workspace": "default"}),
		},
		{
			name: "a server without the basic-auth app", version: newest, noAuth: true, config: grantConfig(nil),
			wantErrors: []string{"the server must run the basic-auth app"},
		},
		{
			name: "a workspace on a server without workspaces", version: newest, noWorkspaces: true, config: grantConfig(nil),
			wantErrors: []string{"The server runs without workspaces", `workspace is set to "probe-ws"`},
		},
		{
			// What the state shows there, and what a reference to the
			// workspace of the object evaluates to.
			name: "the default workspace on a server without workspaces", version: newest, noWorkspaces: true,
			config: grantConfig(attributes{"workspace": "default"}),
			want:   grantNew(attributes{"workspace": "default"}),
		},
		{name: "DENY on the first release that has it", version: "3.17.0", config: grantConfig(attributes{"permission": "DENY"})},
		{
			name: "DENY before that release", version: "3.16.1", config: grantConfig(attributes{"permission": "DENY"}),
			wantErrors: []string{
				"The server does not have this permission",
				"MLflow 3.16.1, which the server runs, does not have the permission DENY. It has: READ, USE, EDIT, MANAGE.",
			},
		},
		{
			// The list of a single user has no workspace in it.
			name: "an MCP server on the oldest supported release", version: "3.14.0", config: grantConfig(attributes{"resource_type": "mcp_server"}),
			wantErrors: []string{
				"MLflow 3.14.0, which the server runs, does not have the resource type mcp_server. It has: experiment, " +
					"gateway_endpoint, gateway_model_definition, gateway_secret, prompt, registered_model, scorer.",
			},
		},
		{
			name: "a type no tested release has, for a newer server", version: "3.19.0",
			config: grantConfig(attributes{"resource_type": "webhook"}),
		},
		{
			name: "another permission is an update in place", version: newest, state: grantProbe(nil),
			config: grantConfig(attributes{"permission": "EDIT"}), want: grantProbe(attributes{"permission": "EDIT"}),
		},
		{
			name: "another pattern replaces the permission", version: newest, state: grantProbe(nil),
			config: grantConfig(attributes{"resource_pattern": "other"}), wantReplaces: []string{`AttributeName("resource_pattern")`},
		},
		{
			name: "another type replaces the permission", version: newest, state: grantProbe(nil),
			config: grantConfig(attributes{"resource_type": "prompt"}), wantReplaces: []string{`AttributeName("resource_type")`},
		},
		{
			name: "another user replaces the permission", version: newest, state: grantProbe(nil),
			config: grantConfig(attributes{"username": "probe-other"}), wantReplaces: []string{`AttributeName("username")`},
		},
		{
			name: "another workspace replaces the permission", version: newest, state: grantProbe(nil),
			config: grantConfig(attributes{"workspace": "probe-other"}), wantReplaces: []string{`AttributeName("workspace")`},
		},
		{name: "a destroy plans nothing and asks nothing", version: "3.14.0", noAuth: true, state: grantProbe(nil)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: !tc.noAuth, workspaces: !tc.noWorkspaces, version: tc.version}
			plan, diagnostics := server.configured(nil).plan(userPermissionType, tc.state, tc.config)
			if len(tc.wantErrors) > 0 {
				if !hasError(diagnostics) {
					t.Fatalf("the plan succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			} else {
				wantDiagnostics(t, diagnostics)
			}
			if tc.want != nil && plan.state.String() != tc.want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, tc.want)
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces for %v, want %v", plan.replaces, tc.wantReplaces)
			}
			wantRequests(t, server)
		})
	}
}

func TestUserPermissionCreate(t *testing.T) {
	taken := func(t *testing.T) answer {
		return refusedWith(t, http.StatusBadRequest, "user-permission-already-exists.json")
	}
	tests := []struct {
		name         string
		version      string
		nonAdmin     bool
		noWorkspaces bool
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "granted in its workspace, and the state is what the roles of the user have", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, grantsHeld(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRead, granted, userRoles},
		},
		{
			// The server gives every role to whoever it is asked to. The
			// user was given the role in which the server keeps what the user
			// with the id 5 holds directly, which has a permission for the
			// model too and comes first. What was granted is in the role that
			// is named after the id of the user.
			name:   "the user also holds the role of another user's own permissions: the state is its own",
			config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, rolesOf(anothersRole, ownRole))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRead, granted, userRoles},
		},
		{
			name:   "granted, and only the role of another user has such a permission: not the one that was granted",
			config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, rolesOf(anothersRole))
			},
			wantRequests: []string{userRead, granted, userRoles},
			wantErrors: []string{
				"Cannot create the user permission", "does not hold that permission when its permissions are read",
			},
		},
		{
			// The server tells the id of a user to an administrator alone.
			name: "by a user who manages the workspace: the user is not read", nonAdmin: true, config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, grantsHeld(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{granted, userRoles},
		},
		{
			// Two roles of the server's own have the permission, and nothing
			// that such a user is shown says which is named after this user.
			name:     "a manager for a user who also holds the role of another user: taken back",
			nonAdmin: true, config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, rolesOf(anothersRole, ownRole)).
					on(revokeRoute, emptyObject(t))
			},
			wantRequests: []string{granted, userRoles, revoked},
			wantErrors: []string{
				"The provider's user cannot tell which permission is the user's own",
				`The user "probe-user" was granted READ on the registered model "probe-model" in the workspace "probe-ws", ` +
					`and holds a permission for it in 2 roles of the server's own now: "__user_5__", "__user_2__".`,
				"Only the id of the user tells them apart, and the server tells the id of a user to an administrator alone.",
				"The provider manages no permission on a guess, so it took the permission back: the user holds what it " +
					"held before.",
				`Take the role of the other user away from the user "probe-user" on the server, with DELETE ` +
					"/api/3.0/mlflow/roles/unassign, and apply again. Or apply as an administrator",
			},
			wantAbsent: []string{"tainted", "state rm"},
		},
		{
			name:     "a manager for such a user, and taking it back fails: in the state, as it was sent",
			nonAdmin: true, config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, rolesOf(anothersRole, ownRole)).
					on(revokeRoute, badGateway)
			},
			wantState: grantProbe(attributes{"id": nil, "user_id": nil}), wantRequests: []string{granted, userRoles, revoked},
			wantErrors: []string{
				"The user permission was created and cannot be told from that of another user",
				"The provider manages no permission on a guess, and taking the permission back failed too",
				"It is in the Terraform state.", "tainted", "Take the role of the other user away",
			},
		},
		{
			name: "no such user: nothing is sent", config: grantConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on(userGetRoute, userGone(t)) },
			wantRequests: []string{userRead},
			wantErrors: []string{
				"The user does not exist", `The server has no user named "probe-user", which is what username names.`,
			},
		},
		{
			name: "the user cannot be read: nothing is sent", config: grantConfig(nil),
			script:       func(_ *testing.T, server *scripted) { server.on(userGetRoute, badGateway) },
			wantRequests: []string{userRead},
			wantErrors: []string{
				"Cannot create the user permission", "The provider reads a user before it grants it a permission",
				"GET /api/2.0/mlflow/users/get: HTTP 502", "Nothing was created.",
			},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).
					on(userRolesRoute, grantsHeld(t, `"id":4,"permission":"READ"`, `"id":4,"permission":"USE"`))
			},
			wantState: grantProbe(attributes{"permission": "USE"}),
		},
		{
			// No header: such a server fails every request that carries one.
			name: "on a server without workspaces the permission is in the default one", noWorkspaces: true,
			config: grantConfig(attributes{"workspace": nil, "resource_type": "experiment", "resource_pattern": "7"}),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, grantsHeld(t))
			},
			wantState: grantProbe(attributes{
				"id": int64(6), "workspace": "default", "resource_type": "experiment", "resource_pattern": "7",
			}),
			wantRequests: []string{
				userRead, `POST 3.0:users/permissions/grant {"username":"probe-user","resource_type":"experiment",` +
					`"resource_id":"7","permission":"READ"}`, userRoles,
			},
		},
		{
			// Whatever it lets, and for the creator of an object. What the
			// user holds in the role of another user, which comes first, is
			// not what the server answered about.
			name: "the user holds one already: its import command, and nothing taken over", config: grantConfig(attributes{"permission": "MANAGE"}),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, taken(t)).on(userRolesRoute, rolesOf(anothersRole, ownRole))
			},
			wantErrors: []string{
				"The user permission already exists",
				`The user "probe-user" already holds a permission for the registered model "probe-model" in the workspace ` +
					`"probe-ws": READ.`,
				"the server gives MANAGE to whoever creates an object",
				"The provider does not take over a permission it did not create.", grantImportCommand, "`tofu import`",
			},
		},
		{
			name: "the user holds one already, and its permissions cannot be read", nonAdmin: true, config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, taken(t)).on(userRolesRoute, refusedToUser(t))
			},
			wantRequests: []string{granted, userRoles},
			wantErrors: []string{
				"The user permission already exists", "to say what that one lets, and that failed", "Permission denied",
				grantImportCommand,
			},
		},
		{
			// Deleted between the read of the user and the grant, or a user
			// that a provider who is no administrator does not read first.
			name: "no such user for the grant: the error is about the username", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, refusedWith(t, http.StatusNotFound, "role-assign-user-not-found.json"))
			},
			wantRequests: []string{userRead, granted},
			wantErrors: []string{
				"The user does not exist", `The server has no user named "probe-user", which is what username names.`,
			},
		},
		{
			name: "a workspace the server does not have", config: grantConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, refusedWith(t, http.StatusNotFound, "workspace-not-found.json"))
			},
			wantErrors: []string{
				"Cannot create the user permission", "Workspace 'team-a' not found",
				"The workspace is the one the workspace attribute of this resource names.",
			},
			wantAbsent: []string{"The user does not exist"},
		},
		{
			// MLflow's own sentence: what it lets only an administrator grant.
			name: "a type the server does not let the provider's user grant", nonAdmin: true,
			config: grantConfig(attributes{"resource_type": "prompt", "resource_pattern": "probe-prompt"}),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, refusedWith(t, http.StatusBadRequest, "user-permission-unsupported-type.json"))
			},
			wantErrors: []string{
				"Cannot create the user permission",
				"resource_type 'prompt' is not supported by the per-user permission convenience APIs.",
			},
		},
		{
			name: "a newer server refuses a type", version: "3.19.0", config: grantConfig(attributes{"resource_type": "webhook"}),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-type.json"))
			},
			wantErrors: []string{
				"Invalid resource type 'webhook'. Valid resource types are:", "resource_type is webhook.",
				"The MLflow releases this provider is tested with have these for the resource type: assessment, experiment,",
			},
		},
		{
			// What PostgreSQL says to a pattern that does not fit its column.
			name: "the database refuses a value", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, refusedWith(t, http.StatusBadRequest, "user-permission-pattern-too-long-postgres.json")).
					on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{userRead, granted, userRoles},
			wantErrors: []string{
				"Cannot create the user permission", "The database of the MLflow server refused to store the permission.",
				"The user holds no such permission.",
			},
			wantAbsent: []string{"psycopg", "StringDataRightTruncation", "character varying", "pppp"},
		},
		{
			// An object that does not exist, to a user who manages the
			// workspace and is no administrator.
			name: "the grant is refused", nonAdmin: true, config: grantConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on(grantRoute, refusedToUser(t)) },
			wantRequests: []string{granted},
			wantErrors: []string{
				"Cannot create the user permission", "Permission denied", grantersOnly,
				"A user who holds MANAGE on a workspace through a role grants there for the objects that exist",
			},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "the answer is lost and the user holds the permission: nothing is taken over on a guess", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, badGateway).on(userRolesRoute, grantsHeld(t))
			},
			wantRequests: []string{userRead, granted, userRoles},
			wantErrors: []string{
				"The creation of the user permission was not confirmed", "takes over nothing on a guess", grantImportCommand,
			},
		},
		{
			name: "the answer is lost and the user holds no such permission", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) { server.on(grantRoute, badGateway).on(userRolesRoute, noRoles(t)) },
			wantErrors: []string{
				"Cannot create the user permission", "so the request was not applied. Apply again.",
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			// A user who manages one object and not its workspace grants, and
			// is not shown what the other user holds. The provider cannot
			// manage what it cannot read, and leaves the server as it was.
			name: "granted, and the provider's user may not read it: taken back", nonAdmin: true, config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, refusedToUser(t)).on(revokeRoute, emptyObject(t))
			},
			wantRequests: []string{granted, userRoles, revoked},
			wantErrors: []string{
				"The provider's user cannot manage this permission",
				`The user "probe-user" was granted READ on the registered model "probe-model" in the workspace "probe-ws"`,
				"A user who holds MANAGE on a single object grants and revokes for that object and reads the permissions " +
					"of nobody else, so it cannot manage this resource.",
				"so it took the permission back: the user holds what it held before.",
			},
			wantAbsent: []string{"state rm", "tainted"},
		},
		{
			name: "granted, not readable, and taking it back fails: in the state, as it was sent", nonAdmin: true, config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, refusedToUser(t)).on(revokeRoute, badGateway)
			},
			wantState: grantProbe(attributes{"id": nil, "user_id": nil}), wantRequests: []string{granted, userRoles, revoked},
			wantErrors: []string{
				"The user permission was created and cannot be read", "taking the permission back failed too",
				"It is in the Terraform state.", "tainted",
			},
		},
		{
			// A user who manages one object, and another workspace in which the
			// user holds something: the server answers with the roles of that
			// workspace, and says nothing of the one the permission is in.
			name: "granted, and the roles of the user leave its workspace out: taken back", nonAdmin: true, config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, leftOut(t)).on(revokeRoute, emptyObject(t))
			},
			wantRequests: []string{granted, userRoles, revoked},
			wantErrors: []string{
				"The provider's user cannot manage this permission", notShown,
				"leaves out the rest without a word. So the answer does not say whether the user holds the permission.",
				"so it took the permission back: the user holds what it held before.",
			},
			wantAbsent: []string{"state rm", "revoked in between"},
		},
		{
			name: "the user holds one already, and is gone when its permissions are read", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, taken(t)).on(userRolesRoute, userGone(t))
			},
			wantRequests: []string{userRead, granted, userRoles},
			wantErrors: []string{
				"The user does not exist", `The server has no user named "probe-user", which is what username names.`,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the user holds one already, and holds none when its permissions are read", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, taken(t)).on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{userRead, granted, userRoles},
			wantErrors: []string{
				"Cannot create the user permission",
				`The server answered that the user "probe-user" already holds a permission for the registered model ` +
					`"probe-model" in the workspace "probe-ws", and the user holds none when its permissions are read: it ` +
					"may have been revoked in between. Apply again.",
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name:   "the user holds one already, and only the role of another user has one when they are read",
			config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, taken(t)).on(userRolesRoute, rolesOf(anothersRole))
			},
			wantErrors: []string{
				"Cannot create the user permission", "the user holds none when its permissions are read",
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "granted and not read back: in the state, as it was sent", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, badGateway)
			},
			wantState: grantProbe(attributes{"id": nil, "user_id": nil}), wantRequests: []string{userRead, granted, userRoles},
			wantErrors: []string{
				"The user permission was created and could not be read", "It is in the Terraform state.", "tainted",
			},
		},
		{
			// No tested release does this to a pattern the validators let
			// through.
			name: "granted, and not among what the user holds", config: grantConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(grantRoute, emptyObject(t)).on(userRolesRoute, noRoles(t))
			},
			wantErrors: []string{
				"Cannot create the user permission", "does not hold that permission when its permissions are read",
				`the server stored the pattern in another form than "probe-model"`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: !tc.noWorkspaces, version: tc.version, nonAdmin: tc.nonAdmin}
			// An administrator reads the user before the grant, for its id.
			server.on(userGetRoute, userFound(t))
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(userPermissionType, nil, tc.config)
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
			if tc.wantRequests != nil {
				wantRequests(t, server, tc.wantRequests...)
			}
		})
	}
}

// A value that no plan knew and that turns out to break a rule is not
// sent.
func TestUserPermissionApplyRefusesWhatNoPlanKnew(t *testing.T) {
	tests := []struct {
		name      string
		prior     attributes
		planned   attributes
		wantError string
	}{
		{
			name:      "an experiment with a zero in front",
			planned:   grantNew(attributes{"resource_type": "experiment", "resource_pattern": "077"}),
			wantError: `got "077". For every experiment it is "*". Nothing was sent to the server.`,
		},
		{
			name:      "a workspace",
			planned:   grantNew(attributes{"resource_type": "workspace", "resource_pattern": "*"}),
			wantError: "refuses one for a single user",
		},
		{
			name: "an update to no permission", prior: grantProbe(nil), planned: grantProbe(attributes{"permission": "NO_PERMISSIONS"}),
			wantError: "NO_PERMISSIONS is a word MLflow knows and stores for nobody",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			state, diagnostics := server.configured(nil).applyPlanned(userPermissionType, tc.prior, tc.planned,
				grantConfig(attributes{"resource_type": unknown{}, "resource_pattern": unknown{}, "permission": unknown{}}))
			wantDiagnostics(t, diagnostics, tc.wantError)
			wantState(t, state, tc.prior)
			wantRequests(t, server)
		})
	}
}

func TestUserPermissionRead(t *testing.T) {
	// The state after an import with a workspace in front.
	imported := grantProbe(attributes{"id": nil, "user_id": nil, "permission": nil})
	tests := []struct {
		name         string
		nonAdmin     bool
		noWorkspaces bool
		state        attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
	}{
		{
			name: "found among the roles of the user", state: grantProbe(nil),
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, grantsHeld(t)) },
			wantState: grantProbe(nil), wantRequests: []string{userRoles},
		},
		{
			name: "what somebody changed shows in the state", state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t, `"id":4,"permission":"READ"`, `"id":9,"permission":"MANAGE"`))
			},
			wantState: grantProbe(attributes{"id": int64(9), "permission": "MANAGE"}),
		},
		{
			name: "the user is gone: out of the state", state: grantProbe(nil),
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, userGone(t)) },
			wantRequests: []string{userRoles},
		},
		{
			name: "the user holds no such permission: out of the state", state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) { server.on(userRolesRoute, noRoles(t)) },
		},
		{
			// The user holds it in the default workspace, and the state is
			// about another one.
			name:   "the same permission in another workspace is not it",
			state:  grantProbe(attributes{"id": int64(6), "resource_type": "experiment", "resource_pattern": "7"}),
			script: func(t *testing.T, server *scripted) { server.on(userRolesRoute, grantsHeld(t)) },
		},
		{
			// The role of role-get.json lets its holders edit the model: that
			// is no permission of the user's own.
			name: "what a role gives is not it", state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) { server.on(userRolesRoute, rolesHeld(t)) },
		},
		{
			// Also the answer for a user that does not exist, to a user who
			// is not an administrator: never "gone" by itself. The roles of
			// the workspace are asked for, and refused to a user without a
			// role there.
			name:     "refused, and so are the roles of the workspace: an error, and still in the state",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, refusedToUser(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, roleListed},
			wantErrors: []string{
				"Cannot read the user permission", "GET /api/3.0/mlflow/users/roles/list: HTTP 403", grantersOnly,
				"The app answers in the same words for a user that does not exist.",
				"Where the refusal is for a user that is gone, the provider learns that from the roles of the workspace",
				"While the provider's user has no role in the workspace of this permission, the plans of this resource " +
					"keep failing with this refusal: give it one, or take the resource out of the state with `terraform " +
					"state rm <address>`.",
			},
		},
		{
			// What an administrator leaves of a user it deleted, to a user
			// who manages the workspace: the server keeps a permission in the
			// role that is named after its user, and nowhere else.
			name:     "refused, and the workspace has no role of the user: out of the state",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, ok(recorded(t, "roles-list.json")))
			},
			wantRequests: []string{userRoles, roleListed},
		},
		{
			name:     "refused, and the role of the user in the workspace lacks the permission: out of the state",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, grantsHeld(t, "probe-model", "probe-other"))
			},
			wantRequests: []string{userRoles, roleListed},
		},
		{
			// The role is named after an id, which a database may have given
			// to another user since: whose account the name is, the refusal
			// does not tell, and what that role holds is not read as the
			// permission of the state.
			name:     "refused, and the workspace has the permission in a role of that id: the refusal stands",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, grantsHeld(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, roleListed},
			wantErrors: []string{"Cannot read the user permission", "GET /api/3.0/mlflow/users/roles/list: HTTP 403"},
		},
		{
			// An import has no id of the user to look for among the roles of
			// the workspace.
			name: "an import that is refused", nonAdmin: true, state: imported,
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, refusedToUser(t)) },
			wantState: imported, wantRequests: []string{workspaceAsked, userRoles},
			wantErrors: []string{"Cannot read the user permission", "Permission denied", grantersOnly},
		},
		{
			name: "a page of a proxy: an error, and still in the state", state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedWith(t, http.StatusNotFound, "missing-route.html"))
			},
			wantState: grantProbe(nil), wantErrors: []string{"Cannot read the user permission", "HTTP 404"},
		},
		{
			// To a user who is no administrator the server leaves out, without
			// a word, the roles of a workspace that user does not manage. The
			// answer is that of a user who holds nothing there, and is not
			// taken for it: the roles of the workspace are asked for.
			name:     "the roles of the user leave the workspace out, and those of the workspace are refused: an error",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, leftOut(t)).on(roleListRoute, refusedToUser(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, roleListed},
			wantErrors: []string{
				"Cannot read the user permission", notShown,
				"leaves out the rest without a word. So the answer does not say whether the user holds the permission.",
				"The provider then asked for the roles of that workspace, which the app shows to everybody with a role " +
					"there, and that failed: GET /api/3.0/mlflow/roles/list: HTTP 403",
				"Give the provider's user a role that holds MANAGE on the workspace again, or take the resource out of " +
					"the state with `terraform state rm <address>`.",
			},
		},
		{
			// The provider's user has a role in the workspace and does not
			// manage it: the role that is named after the user is there.
			name:     "the roles of the user leave the workspace out, and those of the workspace have the permission",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, leftOut(t)).
					on(roleListRoute, grantsHeld(t, `"id":4,"permission":"READ"`, `"id":4,"permission":"EDIT"`))
			},
			wantState: grantProbe(attributes{"permission": "EDIT"}), wantRequests: []string{userRoles, roleListed},
		},
		{
			name:     "the roles of the user leave the workspace out, and those of the workspace have no role of the user",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, leftOut(t)).on(roleListRoute, ok(recorded(t, "roles-list.json")))
			},
			wantRequests: []string{userRoles, roleListed},
		},
		{
			// The role of another user's own permissions is not the user's.
			name:     "the roles of the user leave the workspace out, and those of the workspace have another user's",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, leftOut(t)).on(roleListRoute, anotherAccounts(t))
			},
			wantRequests: []string{userRoles, roleListed},
		},
		{
			name:     "the roles of the user leave the workspace out, and its role there lacks the permission",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, leftOut(t)).on(roleListRoute, grantsHeld(t, "probe-model", "probe-other"))
			},
			wantRequests: []string{userRoles, roleListed},
		},
		{
			// An answer with a role of the workspace has all of them.
			name:     "the roles of the user have the workspace and not the permission: out of the state",
			nonAdmin: true, state: grantProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t, "probe-model", "probe-other"))
			},
			wantRequests: []string{userRoles},
		},
		{
			// The server shows a user all of its own roles.
			name:     "the provider's own user holds nothing in the workspace: out of the state",
			nonAdmin: true, state: grantProbe(attributes{"username": providersUser, "user_id": int64(1)}),
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, noRoles(t)) },
			wantRequests: []string{"3.0:users/roles/list?username=admin"},
		},
		{
			// Without the id of the user the roles of the workspace tell
			// nothing: they name their users by ids alone.
			name: "an import of what the server does not show", nonAdmin: true, state: imported,
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, leftOut(t)) },
			wantState: imported, wantRequests: []string{workspaceAsked, userRoles},
			wantErrors: []string{"Cannot read the user permission", notShown},
		},
		{
			// Deleted and created again under the name, and granted the same:
			// the server keeps that permission in a role named after another id.
			name: "the user of the name holds it under another id: a warning, and out of the state", state: grantProbe(nil),
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, anotherAccounts(t)) },
			wantRequests: []string{userRoles},
			wantWarnings: []string{
				"The user of the permission is another account than the one in the state",
				`The user "probe-user" holds a permission for the registered model "probe-model" in the workspace "probe-ws" ` +
					`in the role "__user_5__", which the server names after the id of the user whose permissions it keeps ` +
					"there, and the Terraform state has the id 2 for the user",
				"The resource leaves the state.", "The plan now shows a create, which will find that the user holds a permission",
				grantImportCommand,
			},
		},
		{
			// The roles of a user are asked for without a workspace, so the
			// one of the import ID is asked for first. An administrator then
			// reads the user, whose id says which role is its own.
			name: "the first read after an import", state: imported,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, grantsHeld(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{workspaceAsked, userRead, userRoles},
		},
		{
			// The server gives every role to whoever it is asked to. The
			// user was given the role in which the server keeps what the user
			// with the id 5 holds directly, and that one comes first.
			name: "an import for a user who also holds the role of another user's own permissions", state: imported,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, rolesOf(anothersRole, ownRole))
			},
			wantState: grantProbe(nil), wantRequests: []string{workspaceAsked, userRead, userRoles},
		},
		{
			// What the user holds for the type and the pattern is the
			// permission of the user with the id 5, and is imported for
			// nobody else.
			name: "an import of what the user holds in the role of another user alone: an error", state: imported,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, rolesOf(anothersRole))
			},
			wantState: imported, wantRequests: []string{workspaceAsked, userRead, userRoles},
			wantErrors: []string{
				"The permission is the one of another user",
				`The user "probe-user" has the id 2, and holds a permission for the registered model "probe-model" in the ` +
					`workspace "probe-ws" in the role "__user_5__" alone.`,
				`this permission is the one of the user with the id 5: the user "probe-user" holds it because somebody gave ` +
					"it that role, which the server does when it is asked to. Nothing was imported.",
				"To manage the permission, import it for the user it is kept for.",
				`To take it from the user "probe-user", take the role with the id 9 away from that user on the server, with ` +
					"DELETE /api/3.0/mlflow/roles/unassign",
				`A permission of its own for the user "probe-user" is one that this resource creates`,
			},
		},
		{
			// The server tells the id of a user to an administrator alone, so
			// every other import goes by the roles of the user.
			name: "an import by a user who is no administrator: the user is not read", nonAdmin: true, state: imported,
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, grantsHeld(t)) },
			wantState: grantProbe(nil), wantRequests: []string{workspaceAsked, userRoles},
		},
		{
			name: "an import for a user the server does not have: no state", state: imported,
			script:       func(t *testing.T, server *scripted) { server.on(userGetRoute, userGone(t)) },
			wantRequests: []string{workspaceAsked, userRead},
		},
		{
			name: "an import whose read of the user fails: an error", state: imported,
			script:    func(_ *testing.T, server *scripted) { server.on(userGetRoute, badGateway) },
			wantState: imported, wantRequests: []string{workspaceAsked, userRead},
			wantErrors: []string{"Cannot read the user permission", "GET /api/2.0/mlflow/users/get: HTTP 502"},
		},
		{
			name: "an import into a workspace the server does not have", state: imported,
			script: func(t *testing.T, server *scripted) {
				server.on(versionRoute, answer{
					status: http.StatusNotFound,
					body:   strings.ReplaceAll(recorded(t, "workspace-not-found.json"), "team-a", probeWorkspace),
				})
			},
			wantState: imported, wantRequests: []string{workspaceAsked},
			wantErrors: []string{
				"Cannot read the user permission", "Workspace 'probe-ws' not found",
				"The workspace is the one the import ID names, in front of the slash.",
			},
		},
		{
			name: "an import on a server without workspaces", noWorkspaces: true,
			state: attributes{
				"id": nil, "username": probeUser, "user_id": nil, "workspace": nil, "resource_type": "experiment",
				"resource_pattern": "7", "permission": nil,
			},
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, grantsHeld(t))
			},
			wantState: grantProbe(attributes{
				"id": int64(6), "workspace": "default", "resource_type": "experiment", "resource_pattern": "7",
			}),
			wantRequests: []string{userRead, userRoles},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: !tc.noWorkspaces, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).refresh(userPermissionType, tc.state)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the read succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			case len(tc.wantWarnings) > 0:
				if hasError(diagnostics) {
					t.Fatalf("the read failed: %s", texts(diagnostics))
				}
				wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			default:
				wantDiagnostics(t, diagnostics)
			}
			wantState(t, state, tc.wantState)
			if tc.wantRequests != nil {
				wantRequests(t, server, tc.wantRequests...)
			}
		})
	}
}

// What a permission lets changes in place, through the call that changes a
// permission of a role, with the id that a read gave right before.
func TestUserPermissionUpdate(t *testing.T) {
	edit := grantConfig(attributes{"permission": "EDIT"})
	changed := []string{`"id":4,"permission":"READ"`, `"id":4,"permission":"EDIT"`}
	tests := []struct {
		name     string
		version  string
		nonAdmin bool
		// state is the state before the update; that of the probe when nil.
		state        attributes
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
	}{
		{
			name: "changed in place: the permission keeps its id",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), grantsHeld(t, changed...)).
					on(permissionUpdateRoute, ok(recorded(t, "role-permission-update.json")))
			},
			wantState: grantProbe(attributes{"permission": "EDIT"}), wantRequests: []string{userRoles, grantChanged, userRoles},
		},
		{
			// Somebody revoked it and granted it again since the state was
			// read. The plan has the id of the state, and a state with the id
			// of today is none that either CLI takes from an apply: nothing is
			// sent, and the read before the next plan has the id.
			name: "the permission has another id by now: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t, `"id":4,"permission":"READ"`, `"id":9,"permission":"READ"`))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles},
			wantErrors: []string{
				"Cannot change the user permission",
				`The permission of the user "probe-user" for the registered model "probe-model" in the workspace "probe-ws" ` +
					"has the id 9 on the server, and the Terraform state has the id 4 for it: it was revoked and granted " +
					"again since the state was read. Nothing was changed. Plan again, with the refresh that a plan has " +
					"unless it is given `-refresh=false`: the read before that plan finds the permission under the id it " +
					"has, and the change goes to that one.",
			},
		},
		{
			// What a create leaves that could not be read back, in a plan
			// that no read precedes: the plan has no id either.
			name:      "a state without the id of the permission: nothing is sent",
			state:     grantProbe(attributes{"id": nil, "user_id": nil}),
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, grantsHeld(t)) },
			wantState: grantProbe(attributes{"id": nil, "user_id": nil}), wantRequests: []string{userRoles},
			wantErrors: []string{
				"Cannot change the user permission",
				"has the id 4 on the server, and the Terraform state has no id for it: it was not read since it was " +
					"created. Nothing was changed. Plan again",
			},
		},
		{
			// What the server holds after the change, and not what the plan
			// asked for.
			name: "the state after the change is a read of the server, and not the plan",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), grantsHeld(t, `"id":4,"permission":"READ"`, `"id":4,"permission":"MANAGE"`)).
					on(permissionUpdateRoute, ok(recorded(t, "role-permission-update.json")))
			},
			wantState: grantProbe(attributes{"permission": "MANAGE"}), wantRequests: []string{userRoles, grantChanged, userRoles},
		},
		{
			name:      "the user of the name is another account: nothing is changed",
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, anotherAccounts(t)) },
			wantState: grantProbe(nil), wantRequests: []string{userRoles},
			wantErrors: []string{
				"Cannot change the user permission", `in the role "__user_5__"`, "the Terraform state has the id 2 for the user",
				"Nothing was changed: that permission is not the one of the state.",
			},
		},
		{
			name: "the permission is gone when the change arrives",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).
					on(permissionUpdateRoute, refusedWith(t, http.StatusNotFound, "role-permission-not-found.json"))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, grantChanged},
			wantErrors: []string{
				"Cannot change the user permission", "The permission was revoked on the server since the plan was made. Plan " +
					"again: it will be planned to be created.",
			},
		},
		{
			name: "changed, and gone when it is read back: the state stays as it was",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), noRoles(t)).
					on(permissionUpdateRoute, ok(recorded(t, "role-permission-update.json")))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, grantChanged, userRoles},
			wantErrors: []string{
				"Cannot change the user permission",
				`The permission was changed, and the user "probe-user" does not hold it when its permissions are read.`,
				"Plan again: it will be planned to be created.",
			},
		},
		{
			name:         "the user is gone since the plan",
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, userGone(t)) },
			wantState:    grantProbe(nil),
			wantRequests: []string{userRoles},
			wantErrors: []string{
				"Cannot change the user permission", "The user was deleted on the server since the plan was made",
			},
		},
		{
			name:         "the permission is gone since the plan",
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, noRoles(t)) },
			wantState:    grantProbe(nil),
			wantRequests: []string{userRoles},
			wantErrors: []string{
				"Cannot change the user permission",
				`The user "probe-user" holds no permission for the registered model "probe-model" in the workspace "probe-ws" ` +
					"any more.", "Plan again: it will be planned to be created.",
			},
		},
		{
			name: "the roles of the user and of the workspace cannot be read: nothing is changed", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, refusedToUser(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, roleListed},
			wantErrors: []string{
				"Cannot change the user permission", "The provider reads the permissions of a user before it changes one",
				"Nothing was changed.",
			},
		},
		{
			// To a user who is no administrator, that is a user that was
			// deleted since the plan.
			name: "the roles of the user are refused, and the workspace has no role of it: gone", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, ok(recorded(t, "roles-list.json")))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, roleListed},
			wantErrors: []string{
				"Cannot change the user permission",
				`The user "probe-user" holds no permission for the registered model "probe-model" in the workspace "probe-ws" ` +
					"any more.", "Plan again: it will be planned to be created.",
			},
		},
		{
			name: "the change is refused", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).on(permissionUpdateRoute, refusedToUser(t))
			},
			wantState: grantProbe(nil), wantRequests: []string{userRoles, grantChanged},
			wantErrors: []string{"Cannot change the user permission", "Permission denied", grantersOnly},
		},
		{
			name: "the answer is lost: the state stays, and the next apply sends it again",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).on(permissionUpdateRoute, badGateway)
			},
			wantState: grantProbe(nil),
			wantErrors: []string{
				"The change of the user permission was not confirmed", "The Terraform state was not changed. Apply again",
			},
		},
		{
			name: "a newer server refuses a permission", version: "3.19.0", config: grantConfig(attributes{"permission": "OWN"}),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).
					on(permissionUpdateRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-permission.json"))
			},
			wantState: grantProbe(nil),
			wantErrors: []string{
				"Cannot change the user permission", "permission is OWN.",
				"The MLflow releases this provider is tested with have these for the permission: READ, USE, EDIT, MANAGE, DENY.",
			},
		},
		{
			name: "changed and not read back",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), badGateway).
					on(permissionUpdateRoute, ok(recorded(t, "role-permission-update.json")))
			},
			wantState:  grantProbe(nil),
			wantErrors: []string{"The user permission was changed and could not be read"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, version: tc.version, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			config := tc.config
			if config == nil {
				config = edit
			}
			prior := tc.state
			if prior == nil {
				prior = grantProbe(nil)
			}
			state, diagnostics := server.configured(nil).apply(userPermissionType, prior, config)
			if len(tc.wantErrors) == 0 {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the update succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			}
			wantState(t, state, tc.wantState)
			if tc.wantRequests != nil {
				wantRequests(t, server, tc.wantRequests...)
			}
		})
	}
}

func TestUserPermissionDelete(t *testing.T) {
	gone := func(t *testing.T) answer {
		return refusedWith(t, http.StatusNotFound, "user-permission-not-found.json")
	}
	// revokedBySomebody is what the user holds once the permission of the
	// state is gone: its role in the workspace, without it.
	revokedBySomebody := func(t *testing.T) answer { return grantsHeld(t, "probe-model", "probe-other") }
	tests := []struct {
		name         string
		nonAdmin     bool
		script       func(t *testing.T, server *scripted)
		kept         bool
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
	}{
		{
			name: "read, and revoked in its workspace",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).on(revokeRoute, emptyObject(t))
			},
			wantRequests: []string{userRoles, revoked},
		},
		{
			name:         "the user holds it no more: nothing is sent",
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, revokedBySomebody(t)) },
			wantRequests: []string{userRoles},
		},
		{
			// The server deletes a user with what it holds directly.
			name:         "the user is gone: nothing is sent",
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, userGone(t)) },
			wantRequests: []string{userRoles},
		},
		{
			// The request names the user by its name, and the account of that
			// name is not the one that was granted the permission of the state.
			name:         "the user of the name is another account: its permission is left alone",
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, anotherAccounts(t)) },
			wantRequests: []string{userRoles},
			wantWarnings: []string{
				"The user permission was gone already", `in the role "__user_5__"`,
				"the Terraform state has the id 2 for the user", "Nothing was revoked: that permission is not the one of the state.",
			},
		},
		{
			name: "the read fails: nothing is revoked", kept: true,
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, badGateway) },
			wantRequests: []string{userRoles},
			wantErrors: []string{
				"Cannot delete the user permission", "The provider reads the permissions of a user before it revokes one, " +
					"and that failed", "HTTP 502", "Nothing was revoked.",
			},
		},
		{
			// An answer that leaves the workspace out is no permission that is
			// gone.
			name: "the roles of the user leave the workspace out: nothing is revoked", nonAdmin: true, kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, leftOut(t)).on(roleListRoute, refusedToUser(t))
			},
			wantRequests: []string{userRoles, roleListed},
			wantErrors:   []string{"Cannot delete the user permission", notShown, "`terraform state rm <address>`", "Nothing was revoked."},
		},
		{
			// A user that an administrator deleted is refused to everybody
			// else. The roles of the workspace have no role of it any more, so
			// there is nothing left to revoke, and the destroy is not left with
			// a permission that nothing can take away.
			name: "the user is refused, and the workspace has no role of it: nothing is sent", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, ok(recorded(t, "roles-list.json")))
			},
			wantRequests: []string{userRoles, roleListed},
		},
		{
			name: "the user is refused, and so are the roles of the workspace: nothing is revoked", nonAdmin: true, kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, refusedToUser(t))
			},
			wantRequests: []string{userRoles, roleListed},
			wantErrors: []string{
				"Cannot delete the user permission", "GET /api/3.0/mlflow/users/roles/list: HTTP 403", "Nothing was revoked.",
			},
		},
		{
			// The role is there with the permission, and the refusal does not
			// say whose account the name is: nothing is revoked on a guess.
			name: "the user is refused, and the workspace has the permission: nothing is revoked", nonAdmin: true, kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleListRoute, grantsHeld(t))
			},
			wantRequests: []string{userRoles, roleListed},
			wantErrors:   []string{"Cannot delete the user permission", "HTTP 403", "Nothing was revoked."},
		},
		{
			// Deleted with its user between the read and the request.
			name: "refused, and the user is refused then too, without a role in the workspace: done", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), refusedToUser(t)).on(revokeRoute, refusedToUser(t)).
					on(roleListRoute, ok(recorded(t, "roles-list.json")))
			},
			wantRequests: []string{userRoles, revoked, userRoles, roleListed},
		},
		{
			// Revoked between the read and the request, or with a user that
			// is gone by then.
			name: "nothing to revoke when the request arrives: done",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).on(revokeRoute, gone(t))
			},
			wantRequests: []string{userRoles, revoked},
		},
		{
			// The server deletes a workspace with the roles in it.
			name: "the workspace is gone when the request arrives: done",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).on(revokeRoute, answer{
					status: http.StatusNotFound,
					body:   strings.ReplaceAll(recorded(t, "workspace-not-found.json"), "team-a", probeWorkspace),
				})
			},
			wantRequests: []string{userRoles, revoked},
		},
		{
			name: "refused, and the user holds it no more: done", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), revokedBySomebody(t)).on(revokeRoute, refusedToUser(t))
			},
			wantRequests: []string{userRoles, revoked, userRoles},
		},
		{
			name: "refused, and the user still holds it", nonAdmin: true, kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t)).on(revokeRoute, refusedToUser(t))
			},
			wantRequests: []string{userRoles, revoked, userRoles},
			wantErrors: []string{
				"Cannot delete the user permission", "Permission denied", grantersOnly, "The permission is still there.",
			},
		},
		{
			// The provider's user lost the workspace in between: the roles of
			// the user read as if the permission were gone, and those of the
			// workspace still have it.
			name:     "refused, and the roles of the user leave the workspace out: not taken for revoked",
			nonAdmin: true, kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), leftOut(t)).on(revokeRoute, refusedToUser(t)).
					on(roleListRoute, grantsHeld(t))
			},
			wantRequests: []string{userRoles, revoked, userRoles, roleListed},
			wantErrors:   []string{"Cannot delete the user permission", "Permission denied", "The permission is still there."},
		},
		{
			name: "the answer is lost and the user is gone: done",
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), userGone(t)).on(revokeRoute, badGateway)
			},
			wantRequests: []string{userRoles, revoked, userRoles},
		},
		{
			name: "the answer is lost and the permissions cannot be read", kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, grantsHeld(t), badGateway).on(revokeRoute, badGateway)
			},
			wantErrors: []string{
				"Cannot delete the user permission", "Whether the permission is revoked is not known, because reading the " +
					"permissions of the user failed too",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).destroy(userPermissionType, grantProbe(nil))
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the destroy succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			case len(tc.wantWarnings) > 0:
				if hasError(diagnostics) {
					t.Fatalf("the destroy failed: %s", texts(diagnostics))
				}
				wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			default:
				wantDiagnostics(t, diagnostics)
			}
			if tc.kept {
				wantState(t, state, grantProbe(nil))
			} else {
				wantState(t, state, nil)
			}
			if tc.wantRequests != nil {
				wantRequests(t, server, tc.wantRequests...)
			}
		})
	}
}

// The role that is named after the user of the state comes first: the
// server gives every role to whoever it is asked to, the role of another
// user's own permissions included, and what that one holds is not what the
// user was granted.
func TestDirectPermissionPrefersTheAccount(t *testing.T) {
	t.Parallel()
	in := func(name string, id int64, workspace, resourceType string) client.Role {
		return client.Role{
			ID: id, Name: name, Workspace: workspace,
			Permissions: []client.RolePermission{
				{ID: client.Int64(id * 10), ResourceType: resourceType, ResourcePattern: "probe-model", Permission: "READ"},
			},
		}
	}
	roles := []client.Role{
		in("probe-role", 1, probeWorkspace, "registered_model"),
		in("__user_5__", 2, probeWorkspace, "registered_model"),
		in("__user_2__", 3, "default", "registered_model"),
		in("__user_2__", 4, probeWorkspace, "prompt"),
		in("__user_2__", 5, probeWorkspace, "registered_model"),
	}
	tests := []struct {
		name    string
		account types.Int64
		want    int64 // the id of the role; none when zero
	}{
		{name: "the role of the account, behind another user's", account: types.Int64Value(2), want: 5},
		{name: "the role of another user, where the account has none", account: types.Int64Value(9), want: 2},
		{name: "the first one, where the account is not known", account: types.Int64Null(), want: 2},
		{name: "the first one, where the account is yet to be known", account: types.Int64Unknown(), want: 2},
	}
	for _, tc := range tests {
		permission, role, found := directPermission(roles, probeWorkspace, "registered_model", "probe-model", tc.account)
		if !found || role.ID != tc.want || int64(permission.ID) != tc.want*10 {
			t.Errorf("%s: the permission %d of the role %d, found %t; want that of the role %d",
				tc.name, int64(permission.ID), role.ID, found, tc.want)
		}
	}
	if _, role, found := directPermission(roles, "probe-other", "registered_model", "probe-model", types.Int64Value(2)); found {
		t.Errorf("a permission of the role %d was found in a workspace the user holds nothing in", role.ID)
	}
}

// Every import ID has one reading. Three parts are a permission in the
// workspace of the provider, and more than three start with a workspace,
// whatever the parts are called: a workspace and a user may have the name
// of a type, and a pattern may have a slash in it.
func TestUserPermissionImport(t *testing.T) {
	read := func(workspace any, username, resourceType, pattern string) attributes {
		return attributes{
			"id": nil, "username": username, "user_id": nil, "workspace": workspace, "resource_type": resourceType,
			"resource_pattern": pattern, "permission": nil,
		}
	}
	tests := []struct {
		id           string
		noWorkspaces bool
		want         attributes
		wantErrors   []string
	}{
		{id: "alice/experiment/12", want: read(nil, "alice", "experiment", "12")},
		{id: "alice/experiment/*", want: read(nil, "alice", "experiment", "*")},
		{id: "team-a/alice/experiment/12", want: read("team-a", "alice", "experiment", "12")},
		// A pattern with a slash in it comes with its workspace.
		{id: "default/alice/scorer/12/relevance", want: read("default", "alice", "scorer", "12/relevance")},
		{id: "team-a/alice/skill/@acme/summarize", want: read("team-a", "alice", "skill", "@acme/summarize")},
		{id: "team-a/alice/mcp_server/com.example/tools", want: read("team-a", "alice", "mcp_server", "com.example/tools")},
		// The sequences of the pattern of a scorer stay as they are.
		{id: "team-a/alice/scorer/12/my%20scorer%2Fv2", want: read("team-a", "alice", "scorer", "12/my%20scorer%2Fv2")},
		// Names that a workspace, a user and a type can all have.
		{id: "experiment/scorer/prompt/trace", want: read("experiment", "scorer", "prompt", "trace")},
		{id: "run/experiment/scorer/12/relevance", want: read("run", "experiment", "scorer", "12/relevance")},
		{id: "experiment/prompt/run", want: read(nil, "experiment", "prompt", "run")},
		// Without its workspace a pattern with a slash is the pattern of
		// another reading, which here has no type in its place.
		{id: "alice/scorer/12/relevance", wantErrors: []string{"Invalid import ID", "an ID of more than three starts with a workspace"}},
		// And here it has: the ID is read as it is written, and the read
		// that follows looks for that user in that workspace.
		{id: "alice/mcp_server/acme/tools", want: read("alice", "mcp_server", "acme", "tools")},
		// A slash and a percent sign of a name.
		{id: "team-a/data%2Fscience/registered_model/fraud", want: read("team-a", "data/science", "registered_model", "fraud")},
		{id: "50%25 off/experiment/1", want: read(nil, "50% off", "experiment", "1")},
		{id: "a%252Fb/experiment/1", want: read(nil, "a%2Fb", "experiment", "1")},
		{id: "50% off/experiment/1", wantErrors: []string{"Invalid import ID", "a percent sign %25"}},
		{id: "a%2fb/experiment/1", wantErrors: []string{"Invalid import ID"}},
		{id: "alice/experiment", wantErrors: []string{"Invalid import ID", "Expected <username>/<resource_type>/<resource_pattern>"}},
		{id: "alice", wantErrors: []string{"Invalid import ID"}},
		{id: "alice/Experiment/12", wantErrors: []string{"Invalid import ID", "The type is in lower case."}},
		{id: "alice/experiment/", wantErrors: []string{"Invalid import ID"}},
		{id: "/experiment/12", wantErrors: []string{"Invalid import ID"}},
		{id: "/alice/experiment/12", wantErrors: []string{"Invalid import ID"}},
		{id: "alice/experiment/" + strings.Repeat("p", 256), wantErrors: []string{"Invalid import ID"}},
		{id: strings.Repeat("n", 256) + "/experiment/12", wantErrors: []string{"Invalid import ID"}},
		// A server without workspaces has the default one, and a pattern
		// with a slash needs a workspace in front there too.
		{id: "alice/experiment/12", noWorkspaces: true, want: read(nil, "alice", "experiment", "12")},
		{id: "default/alice/scorer/12/relevance", noWorkspaces: true, want: read("default", "alice", "scorer", "12/relevance")},
		{
			id: "team-a/alice/experiment/12", noWorkspaces: true,
			wantErrors: []string{
				"The server runs without workspaces", `names the workspace "team-a"`, `The one workspace such a server has is "default"`,
			},
		},
	}
	for _, tc := range tests {
		name := tc.id
		if len(name) > 60 {
			name = name[:60]
		}
		if tc.noWorkspaces {
			name += " without workspaces"
		}
		t.Run(name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: !tc.noWorkspaces}
			state, diagnostics := server.configured(nil).importing(userPermissionType, tc.id)
			if len(tc.wantErrors) > 0 {
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
				wantState(t, state, nil)
			} else {
				wantDiagnostics(t, diagnostics)
				wantState(t, state, tc.want)
			}
			// The import asks the server what it is at most: the read that
			// follows asks for the permission.
			wantRequests(t, server)
		})
	}
}

// What the provider prints is what it reads: every import ID of an error
// goes back through the import to the same user, type and pattern.
func TestUserPermissionImportIDReadsBack(t *testing.T) {
	tests := []struct {
		name         string
		noWorkspaces bool
		username     string
		resourceType string
		pattern      string
		wantCommand  string
	}{
		{
			name: "a plain name", username: "alice", resourceType: "experiment", pattern: "12",
			wantCommand: "terraform import mlflow_user_permission.<name> probe-ws/alice/experiment/12",
		},
		{
			name: "a name a shell would take apart, with a slash and a percent sign", username: "data science/50%",
			resourceType: "registered_model", pattern: "fraud",
			wantCommand: "terraform import mlflow_user_permission.<name> 'probe-ws/data science%2F50%25/registered_model/fraud'",
		},
		{
			name: "every object of a type", username: "alice", resourceType: "prompt", pattern: "*",
			wantCommand: "terraform import mlflow_user_permission.<name> 'probe-ws/alice/prompt/*'",
		},
		{
			name: "without workspaces: three parts", noWorkspaces: true, username: "alice", resourceType: "experiment", pattern: "12",
			wantCommand: "terraform import mlflow_user_permission.<name> alice/experiment/12",
		},
		{
			name: "without workspaces, a pattern with a slash: the default workspace in front", noWorkspaces: true,
			username: "alice", resourceType: "scorer", pattern: "12/relevance",
			wantCommand: "terraform import mlflow_user_permission.<name> default/alice/scorer/12/relevance",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			config := grantConfig(attributes{
				"username": tc.username, "resource_type": tc.resourceType, "resource_pattern": tc.pattern,
			})
			workspace := any(probeWorkspace)
			if tc.noWorkspaces {
				config["workspace"] = nil
				workspace = "default"
			}
			server := (&scripted{t: t, auth: true, workspaces: !tc.noWorkspaces}).
				on(grantRoute, refusedWith(t, http.StatusBadRequest, "user-permission-already-exists.json")).
				on(userRolesRoute, noRoles(t))
			// The user holds none when it is read, so the error has no
			// command; the one of the answer that is lost has.
			server.on(grantRoute, badGateway).on(userRolesRoute, badGateway).on(userGetRoute, userFound(t))
			mlflow := server.configured(nil)
			_, diagnostics := mlflow.apply(userPermissionType, nil, config)
			wantDiagnostics(t, diagnostics, tc.wantCommand)

			_, id, found := strings.Cut(tc.wantCommand, "<name> ")
			if !found {
				t.Fatalf("the command %q has no import ID", tc.wantCommand)
			}
			id = strings.Trim(id, "'")
			state, diagnostics := mlflow.importing(userPermissionType, id)
			wantDiagnostics(t, diagnostics)
			if tc.noWorkspaces && !strings.Contains(tc.pattern, "/") {
				workspace = nil
			}
			wantState(t, state, attributes{
				"id": nil, "username": tc.username, "user_id": nil, "workspace": workspace, "resource_type": tc.resourceType,
				"resource_pattern": tc.pattern, "permission": nil,
			})
		})
	}
}

func TestEscapedName(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"alice": "alice", "data/science": "data%2Fscience", "50%": "50%25", "a%2Fb": "a%252Fb", "/": "%2F", "%": "%25",
		"a b": "a b", "ünï": "ünï",
	} {
		escaped := escapedName(name)
		if escaped != want {
			t.Errorf("escapedName(%q) = %q, want %q", name, escaped, want)
		}
		if strings.Contains(escaped, "/") {
			t.Errorf("escapedName(%q) = %q, which has a slash", name, escaped)
		}
		if back, ok := unescapedName(escaped); !ok || back != name {
			t.Errorf("unescapedName(%q) = %q, %t; want %q", escaped, back, ok, name)
		}
	}
	for _, part := range []string{"%", "a%", "%2", "%2f", "%20", "%%", "a%b"} {
		if name, ok := unescapedName(part); ok {
			t.Errorf("unescapedName(%q) = %q, want it refused", part, name)
		}
	}
}

// The types a single user can be granted are those of a role without the
// workspace, for every release.
func TestUserResourceTypes(t *testing.T) {
	t.Parallel()
	names := make([]string, 0, len(roleResourceTypes))
	for _, one := range userResourceTypes() {
		names = append(names, one.name)
	}
	if slices.Contains(names, resourceTypeWorkspace) || len(names) != len(roleResourceTypes)-1 {
		t.Errorf("the types of a single user are %v, want those of a role without the workspace", names)
	}
	if roleResourceTypes[len(roleResourceTypes)-1].name != resourceTypeWorkspace {
		t.Error("the types of a role lost the workspace: the list was changed in place")
	}
}
