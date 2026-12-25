package provider

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

const (
	roleDataType       = "mlflow_role"
	userDataType       = "mlflow_user"
	workspaceDataType  = "mlflow_workspace"
	workspacesDataType = "mlflow_workspaces"

	workspacesListRoute = "GET /api/3.0/mlflow/workspaces"
	workspacesListed    = "3.0:workspaces"

	// The sentences of the capability check for a server that has not what a
	// data source needs.
	notSupported      = "The MLflow server does not support this"
	withoutAuthApp    = "the server must run the basic-auth app; this server reports no auth app"
	noWorkspacesAtAll = "Workspaces: the server must run with workspaces; this server reports workspaces_enabled = false"
)

// serverFault is an answer of a server that cannot say anything: a page of
// the web framework.
func serverFault() answer {
	return answer{status: http.StatusInternalServerError, body: "<html><title>500 Internal Server Error</title></html>"}
}

// permission is one entry of the list of a role's permissions in a state.
func permission(id int64, resourceType, pattern, permission string) map[string]any {
	return map[string]any{"id": id, "resource_type": resourceType, "resource_pattern": pattern, "permission": permission}
}

// Where the errors of a data source point: at its attribute workspace, or at
// its block.
const (
	atTheWorkspace = `AttributeName("workspace")`
	atTheBlock     = "the block"
)

// wantAt fails the test unless every error points where it should: the CLI
// prints the line of the configuration that an error names.
func wantAt(t *testing.T, diagnostics []*tfprotov6.Diagnostic, want string) {
	t.Helper()
	for _, diagnostic := range diagnostics {
		got := atTheBlock
		if diagnostic.Attribute != nil {
			got = diagnostic.Attribute.String()
		}
		if got != want {
			t.Errorf("the error %q points at %s, want %s", diagnostic.Summary, got, want)
		}
	}
}

// workspaceMissing is the answer of every route to a request that carries
// the header of a workspace the server does not have.
func workspaceMissing(t *testing.T) answer {
	t.Helper()
	return refusedWith(t, http.StatusNotFound, "workspace-not-found.json")
}

func TestRoleDataSourceRead(t *testing.T) {
	const (
		managerDescription = "Full MANAGE authority over the workspace."
		listOfDefault      = "3.0:roles/list?workspace=default"
		listOfTeamA        = "3.0:roles/list?workspace=team-a"
		askedForTeamA      = "/version [in team-a]"
		ownSentence        = "is not read as a role. What it holds are `mlflow_user_permission` resources"
		shownTo            = "shows the roles of a workspace to an administrator and to every user who holds a role in that " +
			"workspace"
	)
	listed := func(t *testing.T) answer { return ok(recorded(t, "roles-list.json")) }
	// The roles of the recorded list, as the server has them for another
	// workspace.
	listedIn := func(workspace string) func(t *testing.T) answer {
		return func(t *testing.T) answer {
			return ok(strings.ReplaceAll(recorded(t, "roles-list.json"), `"workspace":"probe-ws"`, `"workspace":"`+workspace+`"`))
		}
	}
	manager := func(workspace string) attributes {
		return attributes{
			"id": int64(1), "name": "admin", "workspace": workspace, "description": managerDescription,
			"permissions": []map[string]any{permission(1, "workspace", "*", "MANAGE")},
		}
	}
	// A role without a description and without a permission, and a role
	// whose permissions the server returns in the order of its database.
	plain := func(t *testing.T) answer {
		role := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(recorded(t, "role-get-minimal.json")), `{"role":`), "}")
		return ok(`{"roles":[` + role + `]}`)
	}
	unordered := func(*testing.T) answer {
		return ok(`{"roles":[{"description":"","id":7,"name":"probe-unordered","permissions":[` +
			`{"id":31,"permission":"READ","resource_pattern":"zeta","resource_type":"registered_model","role_id":7},` +
			`{"id":32,"permission":"USE","resource_pattern":"*","resource_type":"workspace","role_id":7},` +
			`{"id":33,"permission":"EDIT","resource_pattern":"12","resource_type":"experiment","role_id":7},` +
			`{"id":34,"permission":"READ","resource_pattern":"*","resource_type":"registered_model","role_id":7},` +
			`{"id":30,"permission":"MANAGE","resource_pattern":"alpha","resource_type":"registered_model","role_id":7}],` +
			`"workspace":"probe-ws"}]}`)
	}
	tests := []struct {
		name         string
		noWorkspaces bool
		noAuth       bool
		nonAdmin     bool
		// provider is the workspace of the provider block.
		provider string
		config   attributes
		// list and ping are the answers to the list of the roles and to the
		// question whether the server has the workspace; nil: as a server
		// that has nothing to say against it.
		list, ping   func(t *testing.T) answer
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
		// wantAt is where the errors point; not looked at when empty.
		wantAt string
	}{
		{
			name: "a role the server made with its workspace", config: attributes{"name": "admin", "workspace": probeWorkspace},
			list: listed, wantState: manager(probeWorkspace), wantRequests: []string{roleListed},
		},
		{
			// The workspace is a parameter of the request, and no header
			// carries it.
			name: "in the workspace of the provider", provider: probeWorkspace, config: attributes{"name": "admin"},
			list: listed, wantState: manager(probeWorkspace), wantRequests: []string{roleListed},
		},
		{
			name: "in the default workspace, which nobody names", config: attributes{"name": "admin"},
			list: listedIn("default"), wantState: manager("default"), wantRequests: []string{listOfDefault},
		},
		{
			name: "on a server without workspaces", noWorkspaces: true, config: attributes{"name": "admin"},
			list: listedIn("default"), wantState: manager("default"), wantRequests: []string{listOfDefault},
		},
		{
			name: "the default workspace on a server without workspaces", noWorkspaces: true,
			config: attributes{"name": "admin", "workspace": "default"},
			list:   listedIn("default"), wantState: manager("default"), wantRequests: []string{listOfDefault},
		},
		{
			name: "as a user who is not an administrator and holds a role there", nonAdmin: true,
			config: attributes{"name": "user", "workspace": probeWorkspace}, list: listed,
			wantState: attributes{
				"id": int64(2), "name": "user", "workspace": probeWorkspace,
				"description": "Read every resource in the workspace and create new experiments and registered models; the " +
					"creator-as-owner mechanism grants MANAGE on what you create, with no write or delete access to resources " +
					"owned by other users.",
				"permissions": []map[string]any{permission(2, "workspace", "*", "USE")},
			},
			wantRequests: []string{roleListed},
		},
		{
			name:   "without a description and without a permission: null, and an empty list",
			config: attributes{"name": "probe-plain", "workspace": probeWorkspace}, list: plain,
			wantState: attributes{
				"id": int64(4), "name": "probe-plain", "workspace": probeWorkspace, "description": nil,
				"permissions": []map[string]any{},
			},
			wantRequests: []string{roleListed},
		},
		{
			// By the type and then by the pattern, whatever the database
			// returned first. An empty description is none.
			name:   "the permissions in an order that no database decides",
			config: attributes{"name": "probe-unordered", "workspace": probeWorkspace}, list: unordered,
			wantState: attributes{
				"id": int64(7), "name": "probe-unordered", "workspace": probeWorkspace, "description": nil,
				"permissions": []map[string]any{
					permission(33, "experiment", "12", "EDIT"),
					permission(34, "registered_model", "*", "READ"),
					permission(30, "registered_model", "alpha", "MANAGE"),
					permission(31, "registered_model", "zeta", "READ"),
					permission(32, "workspace", "*", "USE"),
				},
			},
			wantRequests: []string{roleListed},
		},
		{
			name:   "no role of that name, in a workspace the server has",
			config: attributes{"name": "probe-nobody", "workspace": probeWorkspace}, list: listed,
			wantRequests: []string{roleListed, workspaceAsked},
			wantErrors:   []string{"No such role", `has no role named "probe-nobody" in the workspace "probe-ws".`},
			wantAbsent:   []string{noSuchWorkspaceSummary},
		},
		{
			// The server compares a name exactly, and so does the lookup.
			name: "a name in another case is another name", config: attributes{"name": "Admin", "workspace": probeWorkspace},
			list: listed, wantRequests: []string{roleListed, workspaceAsked},
			wantErrors: []string{"No such role", `has no role named "Admin" in the workspace "probe-ws".`},
			wantAbsent: []string{"the provider asked the server whether it has the workspace"},
		},
		{
			// A refusal of the question leaves open whether the server has
			// the workspace: no error says that it does not, and none speaks
			// as if the question had been answered.
			name: "no role of that name, and the question about the workspace is refused", nonAdmin: true,
			config: attributes{"name": "probe-nobody", "workspace": probeWorkspace}, list: listed, ping: refusedToUser,
			wantRequests: []string{roleListed, workspaceAsked},
			wantErrors: []string{
				"No such role", `has no role named "probe-nobody" in the workspace "probe-ws".`,
				`A workspace that the server does not have has no such role either, so the provider asked the server ` +
					`whether it has the workspace "probe-ws", and that failed: GET /version: HTTP 403`,
				"is not an MLflow error: Permission denied.",
			},
			wantAbsent: []string{noSuchWorkspaceSummary, "Correct the name"}, wantAt: atTheBlock,
		},
		{
			// What a server answers for a name that it takes for no name of a
			// workspace: its sentence is passed on.
			name:   "no role of that name, and the server refuses the name of the workspace",
			config: attributes{"name": "probe-nobody", "workspace": "UPPER"}, list: emptyRoles,
			ping: func(t *testing.T) answer {
				return refusedWith(t, http.StatusBadRequest, "workspace-invalid-name.json")
			},
			wantRequests: []string{"3.0:roles/list?workspace=UPPER", "/version [in UPPER]"},
			wantErrors: []string{
				"No such role", `whether it has the workspace "UPPER", and that failed: GET /version: HTTP 400 INVALID_PARAMETER_VALUE: ` +
					`Workspace name 'UPPER' must`,
			},
			wantAbsent: []string{noSuchWorkspaceSummary},
		},
		{
			name:   "no role of that name, and the question about the workspace fails",
			config: attributes{"name": "probe-nobody", "workspace": probeWorkspace}, list: listed,
			ping:         func(*testing.T) answer { return serverFault() },
			wantRequests: []string{roleListed, workspaceAsked},
			wantErrors: []string{
				"No such role", `whether it has the workspace "probe-ws", and that failed: GET /version: HTTP 500`,
			},
			wantAbsent: []string{noSuchWorkspaceSummary},
		},
		{
			// What an administrator is answered for a workspace that does
			// not exist: no roles, and no error.
			name:   "no roles at all, because the server does not have the workspace",
			config: attributes{"name": "admin", "workspace": "team-a"}, list: emptyRoles, ping: workspaceMissing,
			wantRequests: []string{listOfTeamA, askedForTeamA},
			wantErrors: []string{
				noSuchWorkspaceSummary, `has no workspace "team-a", so it has no role named "admin" there.`,
				"The workspace is the one the workspace attribute of this data source names.",
				// What orders the lookup after a workspace of the same configuration.
				"when the attribute refers to the `mlflow_workspace` resource itself",
				"looked up during the apply, after the workspace was created. The page of this data source says what " +
					"that reference costs on later changes of the workspace, and how a `terraform_data` resource in between " +
					"avoids it.",
			},
			wantAbsent: []string{"No such role", "terraform state rm"}, wantAt: atTheWorkspace,
		},
		{
			name: "the workspace of the provider, which the server does not have", provider: "team-a",
			config: attributes{"name": "admin"}, list: emptyRoles, ping: workspaceMissing,
			wantRequests: []string{listOfTeamA, askedForTeamA},
			wantErrors:   []string{noSuchWorkspaceSummary, "The workspace is the one of the provider configuration"},
			// The data source did not give the name: no line of it is named.
			wantAbsent: []string{"when the attribute refers to", "The page of this data source"}, wantAt: atTheBlock,
		},
		{
			// Before MLflow 3.18.0 a server stores a role for a workspace it
			// does not have: a list that has roles proves no workspace.
			name:   "roles of a workspace the server does not have, and none of the name",
			config: attributes{"name": "probe-nobody", "workspace": "team-a"}, list: listedIn("team-a"), ping: workspaceMissing,
			wantRequests: []string{listOfTeamA, askedForTeamA}, wantErrors: []string{noSuchWorkspaceSummary},
		},
		{
			// The scripted server writes down a question about a workspace
			// also when it carries no header.
			name: "no role of that name on a server without workspaces: nothing to ask for", noWorkspaces: true,
			config: attributes{"name": "probe-nobody"}, list: listedIn("default"), wantRequests: []string{listOfDefault},
			wantErrors: []string{"No such role", `has no role named "probe-nobody".`}, wantAbsent: []string{"in the workspace"},
		},
		{
			name: "the list is refused, and the server has the workspace", nonAdmin: true,
			config: attributes{"name": "admin", "workspace": probeWorkspace}, list: refusedToUser,
			wantRequests: []string{roleListed, workspaceAsked},
			wantErrors: []string{
				"The roles of the workspace are not shown to the provider's user", "Permission denied", shownTo,
				`The server has the workspace "probe-ws", so the provider's user "admin" holds no role in it.`,
			},
			wantAbsent: []string{"No such role", noSuchWorkspaceSummary, "terraform state rm"},
		},
		{
			// The app refuses in the same words for a workspace it does not
			// have. The request that every user may send tells.
			name: "the list is refused, and the server does not have the workspace", nonAdmin: true,
			config: attributes{"name": "admin", "workspace": "team-a"}, list: refusedToUser, ping: workspaceMissing,
			wantRequests: []string{listOfTeamA, askedForTeamA},
			wantErrors: []string{
				noSuchWorkspaceSummary, shownTo, `has no workspace "team-a".`,
				"The workspace is the one the workspace attribute of this data source names.",
				// What orders the lookup, as for a list that was answered.
				"when the attribute refers to the `mlflow_workspace` resource itself",
				"The page of this data source says what that reference costs on later changes of the workspace",
			},
			wantAbsent: []string{"holds no role in it"},
		},
		{
			// One release refuses that request too, to a user who is not an
			// administrator: both readings, and why nobody can tell.
			name: "the list is refused, and so is the question about the workspace", nonAdmin: true,
			config: attributes{"name": "admin", "workspace": probeWorkspace}, list: refusedToUser, ping: refusedToUser,
			wantRequests: []string{roleListed, workspaceAsked},
			wantErrors: []string{
				"The roles of the workspace are not shown to the provider's user",
				`So the server has no workspace "probe-ws", or the provider's user "admin" holds no role in it.`,
				"The provider asked the server which of the two it is, and that failed: GET /version: HTTP 403",
				"that failed: GET /version: HTTP 403, and the body is not an MLflow error: Permission denied.",
			},
			wantAbsent: []string{noSuchWorkspaceSummary, "The server has the workspace"},
		},
		{
			name: "the list is refused on a server without workspaces", noWorkspaces: true, nonAdmin: true,
			config: attributes{"name": "admin"}, list: refusedToUser, wantRequests: []string{listOfDefault},
			wantErrors: []string{
				"The roles of the workspace are not shown to the provider's user",
				`keeps its roles in the workspace "default", where the provider's user "admin" holds none.`,
			},
		},
		{
			name: "a role of the server's own: nothing is sent", config: attributes{"name": "__user_3__", "workspace": probeWorkspace},
			wantErrors: []string{"The role is one of the server's own", `The name "__user_3__" starts with __user_`, ownSentence},
		},
		{
			name: "a workspace on a server without them", noWorkspaces: true, config: attributes{"name": "admin", "workspace": "team-a"},
			wantErrors: []string{"The server runs without workspaces"},
		},
		{
			name: "a server without the basic-auth app: nothing is sent", noAuth: true,
			config:     attributes{"name": "admin", "workspace": probeWorkspace},
			wantErrors: []string{notSupported, "Roles, their permissions and assignments, and the permissions of single users: " + withoutAuthApp},
		},
		{
			name: "a server that cannot say", config: attributes{"name": "admin", "workspace": probeWorkspace},
			list: func(*testing.T) answer { return serverFault() }, wantRequests: []string{roleListed},
			wantErrors: []string{"Cannot list the roles of the workspace", "HTTP 500"}, wantAbsent: []string{"No such role"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: !tc.noWorkspaces, auth: !tc.noAuth, nonAdmin: tc.nonAdmin}
			if tc.list != nil {
				server.on(roleListRoute, tc.list(t))
			}
			if tc.ping != nil {
				server.on(versionRoute, tc.ping(t))
			}
			var more map[string]any
			if tc.provider != "" {
				more = map[string]any{"workspace": tc.provider}
			}
			state, diagnostics := server.configured(more).data(roleDataType, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if tc.wantAt != "" {
				wantAt(t, diagnostics, tc.wantAt)
			}
			if len(tc.wantErrors) == 0 {
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// emptyRoles is what the server answers an administrator who asks for the
// roles of a workspace it does not have.
func emptyRoles(*testing.T) answer {
	return ok(`{"roles":[]}`)
}

func TestRoleDataSourceValidate(t *testing.T) {
	tests := []struct {
		name    string
		config  attributes
		wantErr string
	}{
		{name: "a name", config: attributes{"name": "admin"}},
		{name: "a name and a workspace", config: attributes{"name": "admin", "workspace": "team-a"}},
		{name: "a name that is not known yet", config: attributes{"name": unknown{}}},
		{name: "a workspace that is not known yet", config: attributes{"name": "admin", "workspace": unknown{}}},
		// What a name may be is for the server to say, which has stored
		// names that the resource refuses.
		{name: "a name of white space", config: attributes{"name": "  "}},
		{name: "a name longer than the resource takes", config: attributes{"name": strings.Repeat("n", maxRoleNameLength+1)}},
		{name: "no name", config: attributes{"workspace": "team-a"}, wantErr: "Missing Configuration for Required Attribute"},
		{name: "an empty name", config: attributes{"name": ""}, wantErr: "The name is empty, and every role has a name."},
		{
			name: "a role of the server's own", config: attributes{"name": "__user_3__"},
			wantErr: "is not read as a role. What it holds are `mlflow_user_permission` resources",
		},
		{name: "an empty workspace", config: attributes{"name": "admin", "workspace": ""}, wantErr: "string length must be at least 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateDataSource(roleDataType, tc.config)
			if tc.wantErr == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantErr)
		})
	}
}

func TestUserDataSourceRead(t *testing.T) {
	const shown = "MLflow's basic-auth app shows every user to an administrator and every other user itself alone, and " +
		"it refuses in the same words for a user that does not exist."
	found := func(t *testing.T) answer { return ok(recorded(t, "user-get.json")) }
	tests := []struct {
		name       string
		workspaces bool
		noAuth     bool
		nonAdmin   bool
		// unnamed makes the server one that does not say who the provider's
		// user is.
		unnamed bool
		// provider is the workspace of the provider block.
		provider     string
		username     string
		answer       func(t *testing.T) answer
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "a user", username: probeUser, answer: found,
			wantState: attributes{"id": int64(2), "username": probeUser, "is_admin": false}, wantRequests: []string{userRead},
		},
		{
			name: "an administrator", username: probeUser,
			answer:    func(t *testing.T) answer { return ok(recorded(t, "user-get-admin.json")) },
			wantState: attributes{"id": int64(2), "username": probeUser, "is_admin": true}, wantRequests: []string{userRead},
		},
		{
			// No administrator is asked for: the app shows every user itself.
			name: "as a user who is not an administrator", nonAdmin: true, username: probeUser, answer: found,
			wantState: attributes{"id": int64(2), "username": probeUser, "is_admin": false}, wantRequests: []string{userRead},
		},
		{
			// A user is in no workspace: the request carries no header.
			name: "with a provider that works in a workspace", workspaces: true, provider: probeWorkspace,
			username: probeUser, answer: found,
			wantState: attributes{"id": int64(2), "username": probeUser, "is_admin": false}, wantRequests: []string{userRead},
		},
		{
			name: "no user of that name", username: "probe-nobody",
			answer:       func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "user-not-found.json") },
			wantRequests: []string{"users/get?username=probe-nobody"},
			wantErrors:   []string{"No such user", `has no user named "probe-nobody".`},
			wantAbsent:   []string{"Permission denied"},
		},
		{
			// The answer for another user and for a user that does not
			// exist, to everybody but an administrator: it is called neither.
			name: "refused", nonAdmin: true, username: probeUser, answer: refusedToUser, wantRequests: []string{userRead},
			wantErrors: []string{
				"The user is not shown to the provider's user", "Permission denied",
				`The server refuses this to the provider's user "admin".`, shown,
			},
			wantAbsent: []string{"No such user", "terraform state rm", "was an administrator"},
		},
		{
			// Such a server has no name for the user: the sentence has none,
			// and no empty one.
			name: "refused by a server that does not say who the provider's user is", unnamed: true, username: probeUser,
			answer: refusedToUser, wantRequests: []string{userRead},
			wantErrors: []string{
				"The user is not shown to the provider's user", "The server refuses this to the provider's user. MLflow's",
			},
			wantAbsent: []string{`the provider's user "`},
		},
		{
			name: "a server without the basic-auth app: nothing is sent", noAuth: true, username: probeUser,
			wantErrors: []string{notSupported, "Reading a user: " + withoutAuthApp},
		},
		{
			name: "a server that cannot say", username: probeUser, answer: func(*testing.T) answer { return serverFault() },
			wantRequests: []string{userRead}, wantErrors: []string{"Cannot read the user", "HTTP 500"},
			wantAbsent: []string{"No such user"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, auth: !tc.noAuth, nonAdmin: tc.nonAdmin, unnamed: tc.unnamed}
			if tc.answer != nil {
				server.on(userGetRoute, tc.answer(t))
			}
			var more map[string]any
			if tc.provider != "" {
				more = map[string]any{"workspace": tc.provider}
			}
			state, diagnostics := server.configured(more).data(userDataType, attributes{"username": tc.username})
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if len(tc.wantErrors) == 0 {
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestUserDataSourceValidate(t *testing.T) {
	tests := []struct {
		name    string
		config  attributes
		wantErr string
	}{
		{name: "a name", config: attributes{"username": probeUser}},
		{name: "a name with a slash and white space", config: attributes{"username": "team a/alice "}},
		{name: "the longest name", config: attributes{"username": strings.Repeat("n", maxUsernameLength)}},
		{name: "a name that is not known yet", config: attributes{"username": unknown{}}},
		{name: "no name", config: attributes{}, wantErr: "Missing Configuration for Required Attribute"},
		// What a name may be is for the server to say: the two older tested
		// releases leave its length to their database, and SQLite stores a
		// name that the resource refuses.
		{name: "a name longer than the resource takes", config: attributes{"username": strings.Repeat("n", maxUsernameLength+1)}},
		{name: "an empty name", config: attributes{"username": ""}, wantErr: "UTF-8 character count must be at least 1"},
		{name: "a NUL character", config: attributes{"username": "al\x00ice"}, wantErr: "must not have a NUL character in it"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateDataSource(userDataType, tc.config)
			if tc.wantErr == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantErr)
		})
	}
}

// The workspaces of the recorded list, as a data source says them.
func listedWorkspaces() []map[string]any {
	return []map[string]any{
		{"name": "default", "description": "Default workspace for legacy resources", "default_artifact_root": nil},
		{"name": "probe-bare", "description": nil, "default_artifact_root": nil},
		// An empty description is none.
		{"name": "probe-cleared", "description": nil, "default_artifact_root": nil},
		{"name": probeWorkspace, "description": "Team A", "default_artifact_root": "s3://probe-bucket/team-a"},
	}
}

func TestWorkspaceDataSourceRead(t *testing.T) {
	const (
		notShown = "The workspace is not shown to the provider's user"
		lists    = "MLflow's basic-auth app lists every workspace for an administrator, and for every other user the " +
			"workspaces in which the user was given a role."
		askedForTeamA = "/version [in team-a]"
	)
	listed := func(t *testing.T) answer { return ok(recorded(t, "workspaces-list.json")) }
	one := func(name string) attributes {
		for _, workspace := range listedWorkspaces() {
			if workspace["name"] == name {
				return attributes(workspace)
			}
		}
		t.Fatalf("the recorded list has no workspace %q", name)
		return nil
	}
	tests := []struct {
		name         string
		noWorkspaces bool
		noAuth       bool
		nonAdmin     bool
		// provider is the workspace of the provider block.
		provider     string
		lookedUp     string
		list, ping   func(t *testing.T) answer
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "with a description and an artifact root", lookedUp: probeWorkspace, list: listed,
			wantState: one(probeWorkspace), wantRequests: []string{workspacesListed},
		},
		{
			name: "with nothing: nulls", lookedUp: "probe-bare", list: listed,
			wantState: one("probe-bare"), wantRequests: []string{workspacesListed},
		},
		{
			name: "with an empty description, which is none", lookedUp: "probe-cleared", list: listed,
			wantState: one("probe-cleared"), wantRequests: []string{workspacesListed},
		},
		{
			name: "the default workspace, like any other", lookedUp: "default", list: listed,
			wantState: one("default"), wantRequests: []string{workspacesListed},
		},
		{
			// A workspace is in no workspace: the request carries no header,
			// whatever the provider works in.
			name: "with a provider that works in a workspace", provider: "probe-bare", lookedUp: probeWorkspace, list: listed,
			wantState: one(probeWorkspace), wantRequests: []string{workspacesListed},
		},
		{
			name: "as a user who is not an administrator and has a role in it", nonAdmin: true, lookedUp: probeWorkspace,
			list: listed, wantState: one(probeWorkspace), wantRequests: []string{workspacesListed},
		},
		{
			name: "on a server without the basic-auth app", noAuth: true, lookedUp: probeWorkspace, list: listed,
			wantState: one(probeWorkspace), wantRequests: []string{workspacesListed},
		},
		{
			// The list of an administrator has every workspace: there is
			// nothing left to ask.
			name: "not in the list of an administrator", lookedUp: "team-a", list: listed, wantRequests: []string{workspacesListed},
			wantErrors: []string{"No such workspace", `has no workspace named "team-a".`}, wantAbsent: []string{notShown},
		},
		{
			name: "not in the list of a server without the basic-auth app", noAuth: true, lookedUp: "team-a", list: listed,
			wantRequests: []string{workspacesListed}, wantErrors: []string{"No such workspace"}, wantAbsent: []string{notShown},
		},
		{
			name: "not in the list of another user, and the server does not have it", nonAdmin: true, lookedUp: "team-a",
			list: listed, ping: workspaceMissing, wantRequests: []string{workspacesListed, askedForTeamA},
			wantErrors: []string{"No such workspace", `has no workspace named "team-a".`}, wantAbsent: []string{notShown},
		},
		{
			name: "not in the list of another user, and the server has it", nonAdmin: true, lookedUp: "team-a",
			list: listed, wantRequests: []string{workspacesListed, askedForTeamA},
			wantErrors: []string{
				notShown, `has a workspace named "team-a" and does not list it for the provider's user "admin".`, lists,
				"The user has no role in this one",
			},
			wantAbsent: []string{"No such workspace"},
		},
		{
			// A user who was given no role anywhere is answered without a
			// list.
			name: "nothing is listed, and the server has the workspace", nonAdmin: true, lookedUp: "team-a",
			list: emptyObject, wantRequests: []string{workspacesListed, askedForTeamA}, wantErrors: []string{notShown},
		},
		{
			// One release refuses the question about a workspace to a user
			// who is not an administrator: both readings.
			name: "not in the list of another user, and nobody can tell why", nonAdmin: true, lookedUp: "team-a",
			list: listed, ping: refusedToUser, wantRequests: []string{workspacesListed, askedForTeamA},
			wantErrors: []string{
				notShown, `lists no workspace named "team-a" for the provider's user "admin".`, lists,
				"So the workspace does not exist, or the user has no role in it.",
				"The provider asked the server which of the two it is, and that failed: GET /version: HTTP 403, and the body " +
					"is not an MLflow error: Permission denied.",
			},
			wantAbsent: []string{"No such workspace", "has a workspace named"},
		},
		{
			name: "a server without workspaces: nothing is sent", noWorkspaces: true, lookedUp: "default",
			wantErrors: []string{notSupported, noWorkspacesAtAll},
		},
		{
			name: "a server that cannot say", lookedUp: probeWorkspace, list: func(*testing.T) answer { return serverFault() },
			wantRequests: []string{workspacesListed}, wantErrors: []string{"Cannot list the workspaces", "HTTP 500"},
			wantAbsent: []string{"No such workspace"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: !tc.noWorkspaces, auth: !tc.noAuth, nonAdmin: tc.nonAdmin}
			if tc.list != nil {
				server.on(workspacesListRoute, tc.list(t))
			}
			if tc.ping != nil {
				server.on(versionRoute, tc.ping(t))
			}
			var more map[string]any
			if tc.provider != "" {
				more = map[string]any{"workspace": tc.provider}
			}
			state, diagnostics := server.configured(more).data(workspaceDataType, attributes{"name": tc.lookedUp})
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if len(tc.wantErrors) == 0 {
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestWorkspaceDataSourceValidate(t *testing.T) {
	tests := []struct {
		name    string
		config  attributes
		wantErr string
	}{
		{name: "a name", config: attributes{"name": "team-a"}},
		{name: "the default workspace", config: attributes{"name": "default"}},
		{name: "a name that is not known yet", config: attributes{"name": unknown{}}},
		{name: "no name", config: attributes{}, wantErr: "Missing Configuration for Required Attribute"},
		{name: "an empty name", config: attributes{"name": ""}, wantErr: "Invalid workspace name"},
		{name: "a name in upper case", config: attributes{"name": "Team-A"}, wantErr: "Invalid workspace name"},
		{name: "a name the server keeps for itself", config: attributes{"name": "api"}, wantErr: "Invalid workspace name"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateDataSource(workspaceDataType, tc.config)
			if tc.wantErr == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantErr)
		})
	}
}

func TestWorkspacesDataSourceRead(t *testing.T) {
	tests := []struct {
		name         string
		noWorkspaces bool
		noAuth       bool
		nonAdmin     bool
		// provider is the workspace of the provider block.
		provider     string
		list         func(t *testing.T) answer
		want         []map[string]any
		wantRequests []string
		wantErrors   []string
	}{
		{
			name: "every workspace of the server", list: func(t *testing.T) answer { return ok(recorded(t, "workspaces-list.json")) },
			want: listedWorkspaces(), wantRequests: []string{workspacesListed},
		},
		{
			name: "on a server without the basic-auth app", noAuth: true,
			list: func(t *testing.T) answer { return ok(recorded(t, "workspaces-list.json")) },
			want: listedWorkspaces(), wantRequests: []string{workspacesListed},
		},
		{
			// The order is a promise of the schema, whatever a server does.
			name: "sorted by name, whatever the order of the server", provider: "zulu",
			list: func(*testing.T) answer {
				return ok(`{"workspaces":[{"name":"zulu"},{"name":"default","description":"d"},{"name":"alpha-2"},{"name":"alpha"}]}`)
			},
			want: []map[string]any{
				{"name": "alpha", "description": nil, "default_artifact_root": nil},
				{"name": "alpha-2", "description": nil, "default_artifact_root": nil},
				{"name": "default", "description": "d", "default_artifact_root": nil},
				{"name": "zulu", "description": nil, "default_artifact_root": nil},
			},
			wantRequests: []string{workspacesListed},
		},
		{
			// A user who was given no role in any workspace: an empty list,
			// which is not null.
			name: "a user who is shown none", nonAdmin: true, list: emptyObject, want: []map[string]any{},
			wantRequests: []string{workspacesListed},
		},
		{
			name: "a server without workspaces: nothing is sent", noWorkspaces: true,
			wantErrors: []string{notSupported, noWorkspacesAtAll},
		},
		{
			name: "a server that cannot say", list: func(*testing.T) answer { return serverFault() },
			wantRequests: []string{workspacesListed}, wantErrors: []string{"Cannot list the workspaces", "HTTP 500"},
		},
		{
			// JSON that is not MLflow's is no list, and no workspace is made
			// of it.
			name: "an answer that is no list of workspaces", list: func(*testing.T) answer { return ok(`{"workspaces":[{}]}`) },
			wantRequests: []string{workspacesListed},
			wantErrors:   []string{"Cannot list the workspaces", "the answer has a workspace without a name"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: !tc.noWorkspaces, auth: !tc.noAuth, nonAdmin: tc.nonAdmin}
			if tc.list != nil {
				server.on(workspacesListRoute, tc.list(t))
			}
			var more map[string]any
			if tc.provider != "" {
				more = map[string]any{"workspace": tc.provider}
			}
			state, diagnostics := server.configured(more).data(workspacesDataType, attributes{})
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			if len(tc.wantErrors) == 0 {
				wantState(t, state, attributes{"workspaces": tc.want})
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// What a data source says of an object is what its resource says of it: a
// configuration takes a value from either. The names and the types of the
// attributes they share are the same, read off the schemas.
func TestAccessDataSourcesAgreeWithTheirResources(t *testing.T) {
	mlflow := newProtocol(t)
	for typeName, shared := range map[string][]string{
		roleDataType:      {"id", "name", "workspace", "description"},
		userDataType:      {"id", "username", "is_admin"},
		workspaceDataType: {"name", "description", "default_artifact_root"},
	} {
		source, managed := mlflow.schema.DataSourceSchemas[typeName], mlflow.schema.ResourceSchemas[typeName]
		if source == nil || managed == nil {
			t.Fatalf("%s is a data source: %t, and a resource: %t", typeName, source != nil, managed != nil)
		}
		types := map[string]string{}
		for _, attribute := range managed.Block.Attributes {
			types[attribute.Name] = fmt.Sprint(attribute.Type)
		}
		found := 0
		for _, attribute := range source.Block.Attributes {
			want, inResource := types[attribute.Name]
			if !inResource {
				continue
			}
			found++
			if got := fmt.Sprint(attribute.Type); got != want {
				t.Errorf("%s: the data source has %s as %s, and the resource as %s", typeName, attribute.Name, got, want)
			}
		}
		if found != len(shared) {
			t.Errorf("%s: the data source and the resource share %d attributes, want %v", typeName, found, shared)
		}
	}
}
