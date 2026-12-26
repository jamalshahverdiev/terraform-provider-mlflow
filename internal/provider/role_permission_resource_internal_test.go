package provider

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

const (
	rolePermissionType = "mlflow_role_permission"

	permissionAddRoute    = "POST /api/3.0/mlflow/roles/permissions/add"
	permissionUpdateRoute = "PATCH /api/3.0/mlflow/roles/permissions/update"
	permissionRemoveRoute = "DELETE /api/3.0/mlflow/roles/permissions/remove"

	permissionAdd = `POST 3.0:roles/permissions/add {"role_id":3,"resource_type":"experiment","resource_pattern":"*",` +
		`"permission":"READ"}`
	permissionUpdate = `PATCH 3.0:roles/permissions/update {"role_permission_id":3,"permission":"MANAGE"}`
	permissionRemove = `DELETE 3.0:roles/permissions/remove {"role_permission_id":3}`

	// What is said of a role that has the id of the role of the state and
	// is in another workspace.
	anotherRole     = "The role of the permission is another one than the one in the state"
	anotherRoleSaid = `The server has a role with the id 3 in the workspace "probe-other", named "newcomer", and the ` +
		`Terraform state has a permission for every experiment of the role with that id in the workspace "probe-ws".`

	// What is said of a role of the server's own that has that id, in the
	// workspace of the state.
	serversOwnRoleSaid = `The server has a role with the id 3 in the workspace "probe-ws", named "__user_2__", and the ` +
		`Terraform state has a permission for every experiment of the role with that id in the workspace "probe-ws". ` +
		serversOwnSaid + ", which deleted this permission with it, and its id was given to a role that the server made " +
		"afterwards"

	permissionImportCommand = "terraform import mlflow_role_permission.<name> '3/experiment/*'"
)

// permissionConfig is the configuration of the first permission of
// role-get.json: every experiment may be read.
func permissionConfig(changes attributes) attributes {
	return merged(attributes{
		"role_id": int64(3), "resource_type": "experiment", "resource_pattern": "*", "permission": "READ",
	}, changes)
}

// permissionProbe is its state, in the workspace of the role of
// role-get.json.
func permissionProbe(changes attributes) attributes {
	return permissionConfig(merged(attributes{"id": int64(3), "role_workspace": probeWorkspace}, changes))
}

// newcomerRole is a role that got the id of the role of role-get.json
// after that one was deleted: it is in another workspace, and it has a
// permission of its own for every experiment, under the id of the
// permission of the state.
func newcomerRole(t *testing.T) answer {
	t.Helper()
	return roleWith(t, probeWorkspace, "probe-other", probeRole, "newcomer", `"permission":"READ"`, `"permission":"MANAGE"`)
}

func permissionAdded(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "role-permission-add.json"))
}

// serversOwn is a role in which the server keeps what one user holds.
func serversOwn(t *testing.T) answer {
	t.Helper()
	return roleWith(t, probeRole, "__user_2__")
}

func TestRolePermissionValidate(t *testing.T) {
	tests := []struct {
		name      string
		config    attributes
		wantError string // empty: valid
		// wantAbsent is what the error must not say.
		wantAbsent string
	}{
		{name: "every experiment", config: permissionConfig(nil)},
		{name: "one experiment", config: permissionConfig(attributes{"resource_pattern": "12"})},
		{name: "the experiment 0", config: permissionConfig(attributes{"resource_pattern": "0"})},
		{
			name:   "a registered model by its name, whatever is in it",
			config: permissionConfig(attributes{"resource_type": "registered_model", "resource_pattern": "fraud-* / v2"}),
		},
		{
			name:   "the workspace of the role, to use",
			config: permissionConfig(attributes{"resource_type": "workspace", "permission": "USE"}),
		},
		{
			name:   "the workspace of the role, to manage",
			config: permissionConfig(attributes{"resource_type": "workspace", "permission": "MANAGE"}),
		},
		{name: "one scorer", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/relevance"})},
		{name: "one skill", config: permissionConfig(attributes{"resource_type": "skill", "resource_pattern": "summarize"})},
		{
			name:   "one skill of an organization",
			config: permissionConfig(attributes{"resource_type": "skill", "resource_pattern": "@acme/summarize"}),
		},
		{name: "the longest pattern", config: permissionConfig(attributes{"resource_type": "prompt", "resource_pattern": strings.Repeat("ü", 255)})},
		// Which types and which words there are is for the plan, which knows
		// the release of the server. The spelling is for every release.
		{name: "a type no tested release has", config: permissionConfig(attributes{"resource_type": "dataset"})},
		{name: "a permission no tested release has", config: permissionConfig(attributes{"permission": "OWN"})},
		{
			name: "values that are not known yet",
			config: attributes{
				"role_id": unknown{}, "resource_type": unknown{}, "resource_pattern": unknown{}, "permission": unknown{},
			},
		},
		{
			// The type is not known, so nothing is said of the pattern.
			name:   "a pattern for a type that is not known yet",
			config: permissionConfig(attributes{"resource_type": unknown{}, "resource_pattern": "077"}),
		},
		{
			name: "a type in upper case", config: permissionConfig(attributes{"resource_type": "Experiment"}),
			wantError: `The value "Experiment" must be in lower case, with underscores between words, such as registered_model.`,
		},
		{
			name: "a permission in lower case", config: permissionConfig(attributes{"permission": "read"}),
			wantError: `The value "read" must be in upper case, with underscores between words, such as READ.`,
		},
		{
			name: "no permission", config: permissionConfig(attributes{"permission": "NO_PERMISSIONS"}),
			wantError: "NO_PERMISSIONS is a word MLflow knows and stores for no role",
		},
		{
			name: "a workspace by its name", config: permissionConfig(attributes{"resource_type": "workspace", "resource_pattern": "team-a", "permission": "USE"}),
			wantError: `A permission of the type workspace is for the workspace of its role, and its pattern is "*" and ` +
				`nothing else; got "team-a".`,
		},
		{
			name: "a workspace to read", config: permissionConfig(attributes{"resource_type": "workspace"}),
			wantError: "A permission of the type workspace is USE, which lets its holders into the workspace, or MANAGE, " +
				"which lets them manage it; got READ.",
		},
		{
			// The newest tested release stores it as 77, which no plan could
			// follow, and the older ones as a permission for nothing.
			name: "an experiment with a zero in front", config: permissionConfig(attributes{"resource_pattern": "077"}),
			wantError: `a number, in digits only and without leading zeros; got "077". For every experiment it is "*".`,
		},
		{name: "an experiment with a space in front", config: permissionConfig(attributes{"resource_pattern": " 78"}), wantError: `got " 78"`},
		{name: "an experiment by a name", config: permissionConfig(attributes{"resource_pattern": "fraud-*"}), wantError: `got "fraud-*"`},
		{
			name: "a scorer without its experiment", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "relevance"}),
			wantError: `The pattern of a permission for one scorer is the id of its experiment, as the server gives it ` +
				`out, a slash and the name of the scorer, such as 12/relevance; got "relevance".`,
		},
		{
			name: "a scorer whose experiment has a zero in front", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "07/relevance"}),
			wantError: `got "07/relevance"`,
		},
		{
			// The way that the error shows for a name is a pattern with the
			// id of the experiment as it was written, which is refused here:
			// nothing is said of the name.
			name: "a scorer whose experiment has a zero in front and whose name is not written as a URL has it", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "012/my scorer"}),
			wantError:  `got "012/my scorer". For every scorer it is "*".`,
			wantAbsent: "The server compares the name as a URL has it",
		},
		{
			// Seen on the oldest and the newest tested release: the server
			// stores this pattern, and it gives nothing for the scorer of
			// that name, which the pattern with the name as a URL has it does.
			name: "a scorer whose name is not written as a URL has it", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/my scorer/v2"}),
			wantError: `got "12/my scorer/v2". For every scorer it is "*". The server compares the name as a URL has it: ` +
				`every character but letters, digits, "-", ".", "_" and "~" as a % and two hexadecimal digits in upper ` +
				`case. For the scorer "my scorer/v2" of the experiment 12 that is "12/my%20scorer%2Fv2".`,
		},
		{
			name:   "a scorer whose name is written as a URL has it",
			config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/my%20scorer%2Fv2"}),
		},
		{
			name:   "a scorer with every character that stays as it is",
			config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/Az09_.~-"}),
		},
		{
			name:   "a scorer with a letter of two bytes, and one with a percent sign in its name",
			config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/qualit%C3%A9%2050%25"}),
		},
		{
			// The server writes the digits in upper case and compares exactly.
			// What was meant is open, and the error has the pattern of both.
			name: "a scorer with hexadecimal digits in lower case", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/a%2fb"}),
			wantError: `got "12/a%2fb". For every scorer it is "*". The server compares the name as a URL has it: every ` +
				`character but letters, digits, "-", ".", "_" and "~" as a % and two hexadecimal digits in upper case. What ` +
				`was written has sequences of that form, and is not what the server writes for any name. For the scorer ` +
				`"a/b" of the experiment 12, which is how those sequences read, the pattern is "12/a%2Fb"; for a scorer ` +
				`whose name is "a%2fb", with each % as a part of it, it is "12/a%252fb".`,
		},
		{
			// A name has one spelling. The server writes a letter as it is, so
			// it stores this pattern for nothing: the scorer "Abc" is
			// compared with "12/Abc".
			name: "a scorer with a sequence for a character that stays as it is", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/%41bc"}),
			wantError: `For the scorer "Abc" of the experiment 12, which is how those sequences read, the pattern is ` +
				`"12/Abc"; for a scorer whose name is "%41bc", with each % as a part of it, it is "12/%2541bc".`,
		},
		{
			name: "a scorer with sequences beside a character that the server writes as one", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/my%20scorer v2"}),
			wantError: `For the scorer "my scorer v2" of the experiment 12, which is how those sequences read, the pattern ` +
				`is "12/my%20scorer%20v2"; for a scorer whose name is "my%20scorer v2", with each % as a part of it, it is ` +
				`"12/my%2520scorer%20v2".`,
		},
		{
			// The server writes a name from its bytes in UTF-8, and no name
			// has this one.
			name: "a scorer with a sequence that is no text", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/%FF"}),
			wantError: `The sequences of that form in what was written are not the bytes of a text in UTF-8, which is what ` +
				`the server writes a name from. For a scorer whose name is "%FF", with each % as a part of it, the pattern ` +
				`is "12/%25FF".`,
		},
		{
			name: "a scorer with half of a letter of two bytes", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/qualit%C3"}),
			wantError: `For a scorer whose name is "qualit%C3", with each % as a part of it, the pattern is "12/qualit%25C3".`,
		},
		{
			name: "a scorer with a percent sign that starts no sequence", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/50%"}),
			wantError: `in upper case. For the scorer "50%" of the experiment 12 that is "12/50%25".`,
		},
		{
			// The server writes a space as %20, and a plus sign is a character
			// of a name like any other.
			name: "a scorer with a plus sign in its name", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/a+b"}),
			wantError: `in upper case. For the scorer "a+b" of the experiment 12 that is "12/a%2Bb".`,
		},
		{
			name:   "a scorer with a plus sign as the server writes it",
			config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/a%2Bb"}),
		},
		{
			name: "a scorer without a name", config: permissionConfig(attributes{"resource_type": "scorer", "resource_pattern": "12/"}),
			wantError: `such as 12/relevance; got "12/". For every scorer it is "*".`,
		},
		{
			name: "a skill of an organization without the sign", config: permissionConfig(attributes{"resource_type": "skill", "resource_pattern": "acme/summarize"}),
			wantError: `The pattern of a permission for one skill is its name, which has no slash, or @organization/name; ` +
				`got "acme/summarize".`,
		},
		{
			// Every tested release stores it, for nothing: no object has an
			// empty id or name.
			name: "an empty pattern", config: permissionConfig(attributes{"resource_type": "registered_model", "resource_pattern": ""}),
			wantError: "The value must not be empty or only white space.",
		},
		{
			name: "a pattern of white space", config: permissionConfig(attributes{"resource_type": "registered_model", "resource_pattern": " "}),
			wantError: "The value must not be empty or only white space.",
		},
		{
			name: "a pattern of 256 characters", config: permissionConfig(attributes{"resource_type": "prompt", "resource_pattern": strings.Repeat("p", 256)}),
			wantError: "character count must be at most 255",
		},
		{
			// A name of a skill has no slash, with an organization in front
			// too.
			name: "a skill of an organization with a slash in its name", config: permissionConfig(attributes{"resource_type": "skill", "resource_pattern": "@acme/a/b"}),
			wantError: `got "@acme/a/b". For every skill it is "*".`,
		},
		{
			name: "a skill of an organization without a name", config: permissionConfig(attributes{"resource_type": "skill", "resource_pattern": "@acme/"}),
			wantError: `got "@acme/"`,
		},
		{
			name: "a skill of no organization", config: permissionConfig(attributes{"resource_type": "skill", "resource_pattern": "@/summarize"}),
			wantError: `got "@/summarize"`,
		},
		{name: "no role", config: permissionConfig(attributes{"role_id": int64(0)}), wantError: "value must be at least 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateResource(rolePermissionType, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
			if tc.wantAbsent != "" {
				wantAbsent(t, diagnostics, tc.wantAbsent)
			}
		})
	}
}

// What a release has is read off the capability table, and what a server
// newer than the tested ones may have more of is left to that server.
func TestRolePermissionPlan(t *testing.T) {
	const (
		oldTypes = "It has: experiment, gateway_endpoint, gateway_model_definition, gateway_secret, prompt, " +
			"registered_model, scorer, workspace."
		newest = "3.18.1"
	)
	// The workspace of the role is read when the permission is created.
	planned := func(changes attributes) attributes {
		return permissionProbe(merged(attributes{"id": unknown{}, "role_workspace": unknown{}}, changes))
	}
	typed := func(resourceType string) attributes {
		return permissionConfig(attributes{"resource_type": resourceType})
	}
	tests := []struct {
		name         string
		version      string
		noAuth       bool
		nonAdmin     bool
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantErrors   []string
	}{
		{name: "a new permission", version: newest, config: permissionConfig(nil), want: planned(nil)},
		{name: "a provider that is no administrator plans a permission", version: newest, nonAdmin: true, config: permissionConfig(nil)},
		{
			name: "a server without the basic-auth app has no roles", version: newest, noAuth: true, config: permissionConfig(nil),
			wantErrors: []string{"Roles, their permissions and assignments, and the permissions of single users: the server must run the basic-auth app"},
		},
		{name: "DENY on the newest tested release", version: newest, config: permissionConfig(attributes{"permission": "DENY"})},
		{name: "DENY on the first release that has it", version: "3.17.0", config: permissionConfig(attributes{"permission": "DENY"})},
		{
			name: "DENY before that release", version: "3.16.1", config: permissionConfig(attributes{"permission": "DENY"}),
			wantErrors: []string{
				"The server does not have this permission",
				"MLflow 3.16.1, which the server runs, does not have the permission DENY. It has: READ, USE, EDIT, MANAGE.",
			},
		},
		{name: "a skill on the newest tested release", version: newest, config: typed("skill")},
		{
			name: "a skill before the release that has skills", version: "3.17.0", config: typed("skill"),
			wantErrors: []string{
				"The server does not have this resource type", "MLflow 3.17.0, which the server runs, does not have the " +
					"resource type skill. It has: assessment, experiment,",
			},
		},
		{name: "the runs of an experiment on the first release that has the type", version: "3.17.0", config: typed("run")},
		{
			name: "the runs of an experiment before that release", version: "3.15.2", config: typed("run"),
			wantErrors: []string{
				"MLflow 3.15.2, which the server runs, does not have the resource type run. It has: experiment, " +
					"gateway_endpoint, gateway_model_definition, gateway_secret, mcp_server, prompt, registered_model, scorer, " +
					"workspace.",
			},
		},
		{name: "an MCP server on the first release that has them", version: "3.15.0", config: typed("mcp_server")},
		{
			name: "an MCP server on the oldest supported release", version: "3.14.0", config: typed("mcp_server"),
			wantErrors: []string{"MLflow 3.14.0, which the server runs, does not have the resource type mcp_server. " + oldTypes},
		},
		{
			name: "a type no tested release has", version: newest, config: typed("webhook"),
			wantErrors: []string{"MLflow 3.18.1, which the server runs, does not have the resource type webhook. It has: assessment,"},
		},
		{
			name: "a permission no tested release has", version: newest, config: permissionConfig(attributes{"permission": "OWN"}),
			wantErrors: []string{"does not have the permission OWN. It has: READ, USE, EDIT, MANAGE, DENY."},
		},
		// A server newer than the tested releases may have more of both, and
		// says itself what it takes.
		{name: "a type no tested release has, for a newer server", version: "3.19.0", config: typed("webhook")},
		{
			name: "a permission no tested release has, for a newer server", version: "3.19.0",
			config: permissionConfig(attributes{"permission": "OWN"}),
		},
		{
			// The role stays the one it is, and so does its workspace.
			name: "another permission is an update in place", version: newest, state: permissionProbe(nil),
			config: permissionConfig(attributes{"permission": "MANAGE"}), want: permissionProbe(attributes{"permission": "MANAGE"}),
		},
		{
			name: "another pattern replaces the permission", version: newest, state: permissionProbe(nil),
			config: permissionConfig(attributes{"resource_pattern": "12"}), wantReplaces: []string{`AttributeName("resource_pattern")`},
		},
		{
			name: "another type replaces the permission", version: newest, state: permissionProbe(nil),
			config: typed("registered_model"), wantReplaces: []string{`AttributeName("resource_type")`},
		},
		{
			// The id of the permission and the workspace of its role follow
			// from the role, and are what the server gives for the new one.
			name: "another role is an update in place, and what follows from the role is open", version: newest,
			state: permissionProbe(nil), config: permissionConfig(attributes{"role_id": int64(4)}),
			want: planned(attributes{"role_id": int64(4)}),
		},
		{
			// The id of a role that a data source looks up during the apply.
			name: "a role that is not known yet is an update in place too", version: newest,
			state: permissionProbe(nil), config: permissionConfig(attributes{"role_id": unknown{}}),
			want: planned(attributes{"role_id": unknown{}}),
		},
		{
			name: "another role and another permission are one update", version: newest, state: permissionProbe(nil),
			config: permissionConfig(attributes{"role_id": int64(4), "permission": "MANAGE"}),
			want:   planned(attributes{"role_id": int64(4), "permission": "MANAGE"}),
		},
		{
			// What an update is refused is said by its plan too.
			name: "an update to a permission the release does not have", version: "3.14.0", state: permissionProbe(nil),
			config:     permissionConfig(attributes{"permission": "DENY"}),
			wantErrors: []string{"MLflow 3.14.0, which the server runs, does not have the permission DENY."},
		},
		{name: "a destroy plans nothing and asks nothing", version: "3.14.0", state: permissionProbe(attributes{"permission": "DENY"})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: !tc.noAuth, workspaces: true, version: tc.version, nonAdmin: tc.nonAdmin}
			plan, diagnostics := server.configured(nil).plan(rolePermissionType, tc.state, tc.config)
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
			// A plan asks the server what it is, and nothing about roles.
			wantRequests(t, server)
		})
	}
}

// What the release of a server has, by the rows of the capability table.
func TestReleasedOn(t *testing.T) {
	old := []string{
		"experiment", "gateway_endpoint", "gateway_model_definition", "gateway_secret", "prompt", "registered_model",
		"scorer", "workspace",
	}
	parts := []string{
		"assessment", "logged_model", "mcp_server_version", "prompt_version", "registered_model_version", "review_queue",
		"run", "scorer_version", "trace",
	}
	sorted := func(names ...[]string) []string {
		all := slices.Concat(names...)
		slices.Sort(all)
		return all
	}
	everything := sorted(old, parts, []string{"mcp_server", "skill"})
	for _, tc := range []struct {
		version         capability.Version
		wantTypes       []string
		wantPermissions string
	}{
		{capability.Version{Major: 3, Minor: 14}, old, "READ USE EDIT MANAGE"},
		{capability.Version{Major: 3, Minor: 15}, sorted(old, []string{"mcp_server"}), "READ USE EDIT MANAGE"},
		{capability.Version{Major: 3, Minor: 16, Patch: 1}, sorted(old, []string{"mcp_server"}), "READ USE EDIT MANAGE"},
		{capability.Version{Major: 3, Minor: 17}, sorted(old, parts, []string{"mcp_server"}), "READ USE EDIT MANAGE DENY"},
		{capability.Version{Major: 3, Minor: 18}, everything, "READ USE EDIT MANAGE DENY"},
		{capability.Newest(), everything, "READ USE EDIT MANAGE DENY"},
		// A server that does not tell its release answers for itself.
		{capability.Version{}, everything, "READ USE EDIT MANAGE DENY"},
	} {
		info := capability.ServerInfo{Version: tc.version}
		if got := releasedOn(info, roleResourceTypes); !slices.Equal(got, tc.wantTypes) {
			t.Errorf("the types of MLflow %s are %v, want %v", tc.version, got, tc.wantTypes)
		}
		if got := strings.Join(releasedOn(info, rolePermissions), " "); got != tc.wantPermissions {
			t.Errorf("the permissions of MLflow %s are %s, want %s", tc.version, got, tc.wantPermissions)
		}
	}
	// The server lists its types in the order of the alphabet, and so does
	// the table, so that the two can be held side by side.
	if names := releasedOn(capability.ServerInfo{}, roleResourceTypes); !slices.IsSorted(names) {
		t.Errorf("the types are not in the order of the alphabet: %v", names)
	}
}

func TestRolePermissionCreate(t *testing.T) {
	const taken = "role-permission-already-exists.json"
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
			name: "created: the role is read first, and the state is what the server returns", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleFound(t)).on(permissionAddRoute, permissionAdded(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionAdd, roleRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleWith(t, `"permission":"READ"`, `"permission":"USE"`)).
					on(permissionAddRoute, permissionAdded(t))
			},
			wantState: permissionProbe(attributes{"permission": "USE"}), wantRequests: []string{roleRead, permissionAdd, roleRead},
		},
		{
			name: "the role does not exist: nothing is sent", config: permissionConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantRequests: []string{roleRead},
			wantErrors: []string{
				"The role does not exist", "The server has no role with the id 3, which is what role_id names. Nothing was created.",
			},
		},
		{
			// The server would add it. What one user holds directly is not
			// managed as the permission of a role.
			name: "a role of the server's own: nothing is sent", config: permissionConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, serversOwn(t)) },
			wantRequests: []string{roleRead},
			wantErrors: []string{
				"The role is one of the server's own", `The role "__user_2__" with the id 3 is one of the server's own`,
				"Nothing was created.",
			},
		},
		{
			name: "the role cannot be read: nothing is sent", nonAdmin: true, config: permissionConfig(nil),
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, refusedToUser(t)) },
			wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot create the role permission", "The provider reads the role of a permission before it adds the " +
					"permission, and that failed", "Permission denied", managersOnly, "Nothing was created.",
			},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "the role has such a permission: its import command, and nothing taken over", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleWith(t, `"permission":"READ"`, `"permission":"MANAGE"`)).
					on(permissionAddRoute, refusedWith(t, http.StatusBadRequest, taken))
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors: []string{
				"The role permission already exists",
				`The role "probe-role", with the id 3, already has a permission for every experiment: MANAGE, with the id 3.`,
				"A role has one permission for a type and a pattern, whatever it lets.",
				"The provider does not take over a permission it did not create.", permissionImportCommand, "`tofu import`",
			},
		},
		{
			// The two older tested releases end their sentence with the words
			// of their database, none of which reaches the error.
			name: "the role has such a permission, an older release", version: "3.14.0", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleFound(t)).
					on(permissionAddRoute, refusedWith(t, http.StatusBadRequest, "role-permission-already-exists-3.14.0.json"))
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors:   []string{"The role permission already exists", permissionImportCommand},
			wantAbsent:   []string{"sqlite3", "IntegrityError", "UNIQUE constraint", "role_permissions."},
		},
		{
			name: "the server says that there is one, and the role has none", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(permissionAddRoute, refusedWith(t, http.StatusBadRequest, taken))
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors:   []string{"Cannot create the role permission", "it may have been removed in between. Apply again."},
		},
		{
			// Nobody knows whether the request arrived. The role tells.
			name: "a lost answer, and the permission is there: nothing is taken over on a guess", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleFound(t)).on(permissionAddRoute, badGateway)
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors: []string{
				"The creation of the role permission was not confirmed",
				`The role "probe-role", with the id 3, has a permission for every experiment now: READ, with the id 3.`,
				"takes over nothing on a guess", permissionImportCommand,
			},
		},
		{
			name: "a lost answer, and the permission is not there", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(permissionAddRoute, badGateway)
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors: []string{
				"Cannot create the role permission", `The role "probe-role" has no permission for every experiment, so the ` +
					`request was not applied. Apply again.`,
			},
		},
		{
			name: "a lost answer, and the role cannot be read", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), badGateway).on(permissionAddRoute, badGateway)
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors: []string{
				"The provider then read the role with the id 3, to see whether the request was applied, and that failed too",
				permissionImportCommand,
			},
		},
		{
			name: "the server says that there is one, and the role cannot be read", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), badGateway).on(permissionAddRoute, refusedWith(t, http.StatusBadRequest, taken))
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors: []string{
				"Cannot create the role permission", "The server answered that the role with the id 3 already has a " +
					"permission for every experiment. The provider then read the role, to say how to import that " +
					"permission, and that failed",
			},
		},
		{
			name: "a lost answer, and the role is gone", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleGone(t)).on(permissionAddRoute, badGateway)
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors:   []string{"The role does not exist", "The server has no role with the id 3"},
		},
		{
			// The role can be read and not changed by a user with a role in
			// its workspace who may not manage the workspace.
			name: "refused: who may manage the permissions of a role", nonAdmin: true, config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(permissionAddRoute, refusedToUser(t))
			},
			wantRequests: []string{roleRead, permissionAdd},
			wantErrors:   []string{"Cannot create the role permission", "Permission denied", managersOnly},
			wantAbsent:   []string{"state rm"},
		},
		{
			name: "the role went between the read and the add", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).on(permissionAddRoute, roleGone(t))
			},
			wantRequests: []string{roleRead, permissionAdd},
			wantErrors:   []string{"The role does not exist"},
		},
		{
			// MLflow's own sentence, which lists what the release takes.
			name: "the server refuses the pattern for the type", config: permissionConfig(attributes{"resource_type": "run", "resource_pattern": "probe-run"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).
					on(permissionAddRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-pattern.json"))
			},
			wantRequests: []string{
				roleRead, `POST 3.0:roles/permissions/add {"role_id":3,"resource_type":"run","resource_pattern":"probe-run",` +
					`"permission":"READ"}`,
			},
			wantErrors: []string{
				"Cannot create the role permission",
				"Invalid resource_pattern 'probe-run' for resource_type='run'. This resource type supports only wildcard ('*') grants.",
			},
		},
		{
			// Only a server newer than the tested releases is sent a type
			// that none of them has, and its refusal is followed by what the
			// tested ones have.
			name: "a newer server refuses a type", version: "3.19.0", config: permissionConfig(attributes{"resource_type": "webhook"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).
					on(permissionAddRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-type.json"))
			},
			wantRequests: []string{
				roleRead, `POST 3.0:roles/permissions/add {"role_id":3,"resource_type":"webhook","resource_pattern":"*",` +
					`"permission":"READ"}`,
			},
			wantErrors: []string{
				"Invalid resource type 'webhook'. Valid resource types are:", "resource_type is webhook.",
				"The MLflow releases this provider is tested with have these for the resource type: assessment, experiment,",
			},
		},
		{
			// What PostgreSQL says to a pattern that does not fit its column.
			name: "the database refuses a value", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t)).
					on(permissionAddRoute, refusedWith(t, http.StatusBadRequest, "role-permission-pattern-too-long-postgres.json"))
			},
			wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors: []string{
				"Cannot create the role permission", "The database of the MLflow server refused to store the permission.",
				"The role has no such permission.",
			},
			wantAbsent: []string{"psycopg", "StringDataRightTruncation", "character varying"},
		},
		{
			name: "created and not read back: in the state all the same, with what the add answered", config: permissionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), badGateway).on(permissionAddRoute, permissionAdded(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionAdd, roleRead},
			wantErrors: []string{
				"The role permission was created and could not be read", "It is in the Terraform state.", "tainted",
			},
		},
		{
			// No tested release does this to a pattern the validators let
			// through. A release that came to store one in another form
			// would otherwise end the apply with an error of Terraform about
			// a provider that does not keep its plan.
			name: "the server stores another pattern than it was sent", config: permissionConfig(attributes{"resource_pattern": "12"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, plainRole(t), roleFound(t)).on(permissionAddRoute, permissionAdded(t))
			},
			wantState: permissionProbe(nil),
			wantRequests: []string{
				roleRead, `POST 3.0:roles/permissions/add {"role_id":3,"resource_type":"experiment","resource_pattern":"12",` +
					`"permission":"READ"}`, roleRead,
			},
			wantErrors: []string{
				"The server stored another pattern", `The permission was added with the pattern "12", and the server stored ` +
					`it as "*". The Terraform state has what the server holds.`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, version: tc.version, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(rolePermissionType, nil, tc.config)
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

// A value that no plan knew and that turns out to break a rule is not
// sent: an older release would store a pattern that names nothing.
func TestRolePermissionApplyRefusesWhatNoPlanKnew(t *testing.T) {
	tests := []struct {
		name      string
		prior     attributes
		planned   attributes
		wantError string
	}{
		{
			name:      "an experiment with a zero in front",
			planned:   permissionProbe(attributes{"id": unknown{}, "role_workspace": unknown{}, "resource_pattern": "077"}),
			wantError: `got "077". For every experiment it is "*". Nothing was sent to the server.`,
		},
		{
			name: "a workspace by its name",
			planned: permissionProbe(attributes{
				"id": unknown{}, "role_workspace": unknown{}, "resource_type": "workspace", "resource_pattern": "team-a",
				"permission": "USE",
			}),
			wantError: `got "team-a". Nothing was sent to the server.`,
		},
		{
			name: "an update to no permission", prior: permissionProbe(nil), planned: permissionProbe(attributes{"permission": "NO_PERMISSIONS"}),
			wantError: "NO_PERMISSIONS is a word MLflow knows and stores for no role",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			state, diagnostics := server.configured(nil).applyPlanned(rolePermissionType, tc.prior, tc.planned,
				permissionConfig(attributes{"resource_pattern": unknown{}, "permission": unknown{}}))
			wantDiagnostics(t, diagnostics, tc.wantError)
			wantState(t, state, tc.prior)
			wantRequests(t, server)
		})
	}
}

func TestRolePermissionRead(t *testing.T) {
	// The state after an import: the role, the type and the pattern.
	imported := attributes{"role_id": int64(3), "resource_type": "experiment", "resource_pattern": "*"}
	tests := []struct {
		name     string
		nonAdmin bool
		state    attributes
		answer   func(t *testing.T) answer
		// wantState is nil when the resource leaves the state.
		wantState    attributes
		wantErrors   []string
		wantWarnings []string
		wantAbsent   []string
	}{
		{name: "found among the permissions of its role", state: permissionProbe(nil), answer: roleFound, wantState: permissionProbe(nil)},
		{
			// SQLite gives the id of a role that was deleted to the next one,
			// and every workspace the server creates gets roles with a
			// permission for the workspace. What such a role holds for the
			// type and the pattern, here under the id of the state too, is not
			// the permission of the state.
			name:  "the role_id belongs to a role of another workspace: the resource leaves the state",
			state: permissionProbe(nil), answer: newcomerRole,
			wantWarnings: []string{
				anotherRole, anotherRoleSaid, "Nothing moves a role to another workspace",
				"which deleted this permission with it", "The resource leaves the state, and the plan shows a create",
				"and for the role that has the id now where the configuration has the number written out.",
			},
			wantAbsent: []string{"the apply refuses it"},
		},
		{
			// The role that took the id is one in which the server keeps what
			// one user holds directly, in the workspace of the state, and it
			// has a permission for the type and the pattern, which the user
			// holds and no role of the configuration gives.
			name:  "the role_id belongs to a role of the server's own: the resource leaves the state",
			state: permissionProbe(nil), answer: serversOwn,
			wantWarnings: []string{
				anotherRole, serversOwnRoleSaid, "The resource leaves the state, and the plan shows a create",
				"Where the configuration has the number written out, the create is for the role that has the id now, and " +
					"the apply refuses it, because that role is one of the server's own.",
			},
			wantAbsent: []string{"Nothing moves a role", "The role is one of the server's own"},
		},
		{
			// A state from before the read that completes an import has no
			// workspace to hold the role to.
			name:  "a state without the workspace of its role takes the one the server names",
			state: permissionProbe(attributes{"role_workspace": nil}), answer: roleFound, wantState: permissionProbe(nil),
		},
		{
			name: "what somebody changed on the server is in the state", state: permissionProbe(nil),
			answer:    func(t *testing.T) answer { return roleWith(t, `"permission":"READ"`, `"permission":"MANAGE"`) },
			wantState: permissionProbe(attributes{"permission": "MANAGE"}),
		},
		{name: "the role has no such permission any more: the resource leaves the state", state: permissionProbe(nil), answer: plainRole},
		{
			// The server deletes a role with its permissions.
			name: "the role is gone: the resource leaves the state", state: permissionProbe(nil), answer: roleGone,
		},
		{
			// Also the answer for a role that does not exist, to everybody
			// but an administrator: never "the permission is gone".
			name: "refused: an error, and the permission stays in the state", nonAdmin: true, state: permissionProbe(nil),
			answer: refusedToUser, wantState: permissionProbe(nil),
			wantErrors: []string{
				"Cannot read the role permission", "Permission denied", managersOnly,
				"If its role is gone, the plans of this resource keep failing with this refusal", "`terraform state rm <address>`",
			},
		},
		{
			// On SQLite the next permission gets the id of one that was
			// removed. No update changes a type or a pattern, so this is
			// another permission, and the one of the state is gone.
			name: "the role has the id for another type: the resource leaves the state", state: permissionProbe(nil),
			answer: func(t *testing.T) answer {
				return roleWith(t, `"resource_type":"experiment"`, `"resource_type":"prompt"`)
			},
		},
		{
			name: "the role has the id for another pattern: the resource leaves the state", state: permissionProbe(nil),
			answer: func(t *testing.T) answer { return roleWith(t, `"resource_pattern":"*"`, `"resource_pattern":"12"`) },
		},
		{
			// Somebody removed the permission and added one for the same
			// type and pattern: all a role can have one of. It is the
			// permission the state means, under its new id.
			name: "the type and the pattern are there under another id", state: permissionProbe(attributes{"id": int64(9)}),
			answer:    func(t *testing.T) answer { return roleWith(t, `"permission":"READ"`, `"permission":"USE"`) },
			wantState: permissionProbe(attributes{"permission": "USE"}),
		},
		{
			name:  "the id went to another permission, and the type and the pattern are there under another",
			state: permissionProbe(attributes{"id": int64(4)}), answer: roleFound, wantState: permissionProbe(nil),
		},
		{name: "after an import, by the type and the pattern", state: imported, answer: roleFound, wantState: permissionProbe(nil)},
		{
			name:   "after an import of a permission with a slash in its pattern",
			state:  merged(imported, attributes{"resource_type": "registered_model", "resource_pattern": "team/model"}),
			answer: func(t *testing.T) answer { return roleWith(t, "probe-model", "team/model") },
			wantState: attributes{
				"id": int64(4), "role_id": int64(3), "role_workspace": probeWorkspace, "resource_type": "registered_model",
				"resource_pattern": "team/model", "permission": "EDIT",
			},
		},
		{name: "an import of a permission the role does not have", state: imported, answer: plainRole},
		{
			name: "an import of a permission of a role of the server's own", state: imported, answer: serversOwn,
			wantState:  merged(imported, attributes{"id": nil, "role_workspace": nil, "permission": nil}),
			wantErrors: []string{"The role is one of the server's own", "Nothing was imported."},
		},
		{
			name: "an import that is refused says nothing of the state", nonAdmin: true, state: imported, answer: refusedToUser,
			wantState:  merged(imported, attributes{"id": nil, "role_workspace": nil, "permission": nil}),
			wantErrors: []string{"Cannot read the role permission", managersOnly}, wantAbsent: []string{"state rm"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}).on(roleGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(rolePermissionType, tc.state)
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
			// One request: the role, which has its permissions.
			wantRequests(t, server, roleRead)
		})
	}
}

func TestRolePermissionUpdate(t *testing.T) {
	manage := permissionConfig(attributes{"permission": "MANAGE"})
	managed := func(t *testing.T) answer { return roleWith(t, `"permission":"READ"`, `"permission":"MANAGE"`) }
	updated := func(t *testing.T) answer { return ok(recorded(t, "role-permission-update.json")) }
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
			name: "another permission: the role is read first, and the permission keeps its id", config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), managed(t)).on(permissionUpdateRoute, updated(t))
			},
			wantState:    permissionProbe(attributes{"permission": "MANAGE"}),
			wantRequests: []string{roleRead, permissionUpdate, roleRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), roleWith(t, `"permission":"READ"`, `"permission":"USE"`)).
					on(permissionUpdateRoute, updated(t))
			},
			wantState:    permissionProbe(attributes{"permission": "USE"}),
			wantRequests: []string{roleRead, permissionUpdate, roleRead},
		},
		{
			// Somebody changed the permission on the server to what the
			// configuration asks for, behind a plan that no read preceded.
			name: "the role has the permission as the plan says already: nothing is sent", config: manage,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, managed(t)) },
			wantState: permissionProbe(attributes{"permission": "MANAGE"}), wantRequests: []string{roleRead},
		},
		{
			// The role of the state was deleted, and its id went to a role of
			// another workspace, which has a permission of its own for the
			// type and the pattern, here under the id of the state too.
			name: "the role_id belongs to a role of another workspace: nothing is sent", config: manage,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, newcomerRole(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{anotherRole, anotherRoleSaid, "Nothing was changed. Plan again: the resource leaves the state."},
		},
		{
			// In the workspace of the state, with a permission for the type
			// and the pattern under the id of the state: what a user holds
			// directly is not changed.
			name: "the role_id belongs to a role of the server's own: nothing is sent", config: manage,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, serversOwn(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				anotherRole, serversOwnRoleSaid, "Nothing was changed. Plan again: the resource leaves the state.",
			},
		},
		{
			// Somebody removed the permission and added it again since the
			// state was read. The plan has the id of the state, and a state
			// with the id of today is none that either CLI takes from an
			// apply: nothing is sent, and the read before the next plan has
			// the id.
			name: "the permission has another id by now: nothing is sent", config: manage,
			state:     permissionProbe(attributes{"id": int64(4)}),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleFound(t)) },
			wantState: permissionProbe(attributes{"id": int64(4)}), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission",
				`The permission of the role "probe-role" for every experiment has the id 3 on the server, and the Terraform ` +
					"state has the id 4 for it: it was removed and added again since the state was read. Nothing was changed. " +
					"Plan again, with the refresh that a plan has unless it is given `-refresh=false`: the read before that " +
					"plan finds the permission under the id it has, and the change goes to that one.",
			},
		},
		{
			// The plan of such a state has no id either.
			name: "a state without the id of the permission: nothing is sent", config: manage,
			state:     permissionProbe(attributes{"id": nil}),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleFound(t)) },
			wantState: permissionProbe(attributes{"id": nil}), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission",
				`The permission of the role "probe-role" for every experiment has the id 3 on the server, and the Terraform ` +
					"state has no id for it: it was not read since it was created. Nothing was changed. Plan again",
			},
		},
		{
			name: "the role is gone: nothing is sent", config: manage,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission", "The role was deleted on the server since the plan was made, and its " +
					"permissions with it.",
			},
		},
		{
			name: "the role cannot be read: nothing is sent", nonAdmin: true, config: manage,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, refusedToUser(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission", "The provider reads the role of a permission before it changes the " +
					"permission, and that failed", "Permission denied", managersOnly, "Nothing was changed.",
			},
		},
		{
			name: "the role no longer has the permission: nothing is sent", config: manage,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, plainRole(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission", `The role "probe-role" has no permission for every experiment any more.`,
				"The permission was removed on the server since the plan was made.",
			},
		},
		{
			name: "the permission went between the read and the update", config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).
					on(permissionUpdateRoute, refusedWith(t, http.StatusNotFound, "role-permission-not-found.json"))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionUpdate},
			wantErrors: []string{
				"Cannot change the role permission", "The permission was removed on the server since the plan was made.",
			},
		},
		{
			name: "a lost answer: the state stays, and the update can be sent again", config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(permissionUpdateRoute, badGateway)
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionUpdate},
			wantErrors: []string{
				"The change of the role permission was not confirmed", "The Terraform state was not changed. Apply again",
			},
		},
		{
			// MLflow's own sentence, which lists what the type takes.
			name: "the server refuses the permission for the type", config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).
					on(permissionUpdateRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-permission.json"))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionUpdate},
			wantErrors: []string{
				"Cannot change the role permission", "Workspace-wide grants accept only: ('MANAGE', 'USE').",
			},
		},
		{
			// Only a server newer than the tested releases is sent a
			// permission that none of them has, and its refusal is followed
			// by what the tested ones have.
			name: "a newer server refuses a permission", version: "3.19.0", config: permissionConfig(attributes{"permission": "OWN"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).
					on(permissionUpdateRoute, refusedWith(t, http.StatusBadRequest, "role-permission-deny-3.14.0.json"))
			},
			wantState: permissionProbe(nil),
			wantRequests: []string{
				roleRead, `PATCH 3.0:roles/permissions/update {"role_permission_id":3,"permission":"OWN"}`,
			},
			wantErrors: []string{
				"Cannot change the role permission", "Valid permissions are:", "permission is OWN.",
				"The MLflow releases this provider is tested with have these for the permission: READ, USE, EDIT, MANAGE, DENY.",
			},
		},
		{
			// A user with a role in the workspace who may not manage it reads
			// the role and changes nothing of it.
			name: "refused", nonAdmin: true, config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(permissionUpdateRoute, refusedToUser(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionUpdate},
			wantErrors: []string{"Cannot change the role permission", "Permission denied", managersOnly},
		},
		{
			name: "changed and not read back: the state stays what it was", config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), badGateway).on(permissionUpdateRoute, updated(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionUpdate, roleRead},
			wantErrors: []string{"The role permission was changed and could not be read"},
		},
		{
			name: "changed, and gone when its role is read", config: manage,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), plainRole(t)).on(permissionUpdateRoute, updated(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionUpdate, roleRead},
			wantErrors: []string{`the role "probe-role" does not have it when it is read`, "Plan again"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, version: tc.version, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			prior := tc.state
			if prior == nil {
				prior = permissionProbe(nil)
			}
			state, diagnostics := server.configured(nil).apply(rolePermissionType, prior, tc.config)
			if len(tc.wantErrors) == 0 {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the update succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			}
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// What an apply is asked for when the role_id of a permission was not known
// to the plan and turned out to be the one of the state: the id of a role
// that a data source looked up after a resource of the same plan had
// changed. Both CLIs plan the permission once more when they know the id,
// and ask for an apply only where something else changes, with a plan that
// has the id of the state again. This is what the provider owes to the
// protocol: the role is read, nothing is sent for a permission that is as
// the plan says, and the state is what the server holds.
func TestRolePermissionUpdateWithTheSameRole(t *testing.T) {
	managed := func(t *testing.T) answer { return roleWith(t, `"permission":"READ"`, `"permission":"MANAGE"`) }
	tests := []struct {
		name         string
		state        attributes
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
	}{
		{
			name: "the role has the permission as the plan says: the role is read, and nothing is sent", config: permissionConfig(nil),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleFound(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
		},
		{
			name:   "another permission for the same role: the update that it always was",
			config: permissionConfig(attributes{"permission": "MANAGE"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), managed(t)).
					on(permissionUpdateRoute, ok(recorded(t, "role-permission-update.json")))
			},
			wantState:    permissionProbe(attributes{"permission": "MANAGE"}),
			wantRequests: []string{roleRead, permissionUpdate, roleRead},
		},
		{
			name: "the role no longer has the permission: an error, and still in the state", config: permissionConfig(nil),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, plainRole(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission", `The role "probe-role" has no permission for every experiment any more.`,
				"The permission was removed on the server since the plan was made. Plan again: it will be planned to be created.",
			},
		},
		{
			name: "the role is gone: an error, and still in the state", config: permissionConfig(nil),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission", "The role was deleted on the server since the plan was made, and its " +
					"permissions with it. Plan again: the permission will be planned to be created.",
			},
		},
		{
			name: "the role under the id is another one: an error, and still in the state", config: permissionConfig(nil),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, newcomerRole(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{anotherRole, anotherRoleSaid, "Nothing was changed. Plan again: the resource leaves the state."},
		},
		{
			name: "the permission has another id by now: an error, and still in the state", config: permissionConfig(nil),
			state:     permissionProbe(attributes{"id": int64(4)}),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleFound(t)) },
			wantState: permissionProbe(attributes{"id": int64(4)}), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot change the role permission", "it was removed and added again since the state was read. Nothing was " +
					"changed. Plan again, with the refresh that a plan has unless it is given `-refresh=false`",
			},
		},
		{
			name: "the role cannot be read: an error, and still in the state", config: permissionConfig(nil),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, badGateway) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{"Cannot change the role permission", "HTTP 502", "Nothing was changed."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			tc.script(t, server)
			prior := tc.state
			if prior == nil {
				prior = permissionProbe(nil)
			}
			// The plan had left open what follows from a role it did not know.
			planned := merged(prior, merged(tc.config, attributes{"id": unknown{}, "role_workspace": unknown{}}))
			state, diagnostics := server.configured(nil).applyPlanned(rolePermissionType, prior, planned, tc.config)
			if len(tc.wantErrors) == 0 {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the update succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			}
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// Another role_id moves the permission: it is added to the role of the plan
// first, with what the plan says it lets, and removed from the role of the
// state after that, so that nobody holds less in between than before or
// after. Before anything is sent, the new role is asked for as a create
// asks, and the role of the state is read: a user who cannot read it could
// not remove what it has. Once the new role has the permission, the state
// is the new permission, whatever becomes of the rest, and the old one is
// removed as a destroy removes it: under the id that a second read of its
// role gives, which comes after the add.
func TestRolePermissionMove(t *testing.T) {
	const (
		newRead = "3.0:roles/get?role_id=4"
		newAdd  = `POST 3.0:roles/permissions/add {"role_id":4,"resource_type":"experiment","resource_pattern":"*",` +
			`"permission":"READ"}`
		removeOld = `DELETE /api/3.0/mlflow/roles/permissions/remove with the body {"role_permission_id":3}`
		keeps     = "Nothing else was sent, and the Terraform state keeps the role it had."
		cannot    = "Cannot change the role permission"
		left      = "The permission was added to the role, and the role that had it before still has it"
		leftSaid  = "The permission for every experiment was added to the role with the id 4, which is the permission that " +
			"the Terraform state has now. It was to be removed from the role with the id 3 after that. The next plan is " +
			"empty and nothing else will say this, so unless that role is to keep the permission, remove it on the server:"
	)
	// The role that the permission moves to, as role-get-minimal.json has
	// it: with the id 4, in the workspace of the role of the state, and
	// without a permission.
	target := func(t *testing.T, pairs ...string) answer {
		t.Helper()
		return ok(strings.NewReplacer(pairs...).Replace(recorded(t, "role-get-minimal.json")))
	}
	// The permission as that role has it once it was added, under the id 9.
	const added = `{"id":9,"permission":"READ","resource_pattern":"*","resource_type":"experiment","role_id":4}`
	answered := func(pairs ...string) answer {
		return ok(strings.NewReplacer(pairs...).Replace(`{"role_permission":` + added + `}`))
	}
	holding := func(t *testing.T, pairs ...string) answer {
		t.Helper()
		with := strings.Replace(recorded(t, "role-get-minimal.json"), `"permissions":[]`, `"permissions":[`+added+`]`, 1)
		return ok(strings.NewReplacer(pairs...).Replace(with))
	}
	taken := func(t *testing.T) answer {
		return refusedWith(t, http.StatusBadRequest, "role-permission-already-exists.json")
	}
	moved := permissionProbe(attributes{"id": int64(9), "role_id": int64(4)})
	another := permissionConfig(attributes{"role_id": int64(4)})
	tests := []struct {
		name     string
		nonAdmin bool
		// state is the state before the update; that of the probe when nil.
		state attributes
		// config is the configuration; the permission of the probe for the
		// role with the id 4 when nil.
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
		wantAbsent   []string
	}{
		{
			name: "moved: added to the new role before it is removed from the old one",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleFound(t)).on(permissionAddRoute, answered()).
					on(permissionRemoveRoute, emptyObject(t))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove},
		},
		{
			name:   "moved together with another permission: the new one is added with what the plan says",
			config: permissionConfig(attributes{"role_id": int64(4), "permission": "MANAGE"}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t, `"permission":"READ"`, `"permission":"MANAGE"`), roleFound(t)).
					on(permissionAddRoute, answered(`"permission":"READ"`, `"permission":"MANAGE"`)).
					on(permissionRemoveRoute, emptyObject(t))
			},
			wantState: permissionProbe(attributes{"id": int64(9), "role_id": int64(4), "permission": "MANAGE"}),
			wantRequests: []string{
				newRead, roleRead, `POST 3.0:roles/permissions/add {"role_id":4,"resource_type":"experiment",` +
					`"resource_pattern":"*","permission":"MANAGE"}`, newRead, roleRead, permissionRemove,
			},
		},
		{
			// The id is the one under which the role lists the permission,
			// and the workspace the one that the server names for the role.
			name: "every attribute of the state is the server's",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t, `"id":9`, `"id":12`, probeWorkspace, "probe-read"),
					roleFound(t)).
					on(permissionAddRoute, answered()).on(permissionRemoveRoute, emptyObject(t))
			},
			wantState: permissionProbe(attributes{"id": int64(12), "role_id": int64(4), "role_workspace": "probe-read"}),
		},
		{
			name:      "the new role does not exist: nothing is sent",
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{newRead},
			wantErrors: []string{
				"The role does not exist", "The server has no role with the id 4, which is what role_id names. Nothing was changed.",
			},
		},
		{
			name: "the new role is one of the server's own: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t, "probe-plain", "__user_2__"))
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead},
			wantErrors: []string{
				"The role is one of the server's own", `The role "__user_2__" with the id 4 is one of the server's own`,
				"Nothing was changed.",
			},
		},
		{
			name: "the new role cannot be read: nothing is sent", nonAdmin: true,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, refusedToUser(t)) },
			wantState: permissionProbe(nil), wantRequests: []string{newRead},
			wantErrors: []string{
				cannot, "The provider reads the role of a permission before it adds the permission, and that failed",
				"Permission denied", managersOnly, "Nothing was changed.",
			},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "the new role has such a permission already: nothing is taken over, and nothing is removed",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t, `"permission":"READ"`, `"permission":"EDIT"`)).
					on(permissionAddRoute, taken(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead, newAdd, newRead},
			wantErrors: []string{
				"The role permission already exists",
				`The role "probe-plain", with the id 4, already has a permission for every experiment: EDIT, with the id 9.`,
				"The provider does not take over a permission it did not create.", keeps,
				"To have this resource add the permission, remove the one that is there on the server and apply again",
				`DELETE /api/3.0/mlflow/roles/permissions/remove with the body {"role_permission_id":9}`,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the new role is said to have such a permission, and cannot be read",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), badGateway).on(permissionAddRoute, taken(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead, newAdd, newRead},
			wantErrors: []string{
				cannot, "The provider then read the role, to say which permission that is, and that failed", "HTTP 502", keeps,
				"To have this resource add the permission, remove the one that is there on the server and apply again.",
			},
			wantAbsent: []string{"import"},
		},
		{
			name: "the answer to the add is lost and the new role has the permission: nothing is taken over on a guess",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t)).on(permissionAddRoute, badGateway)
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead, newAdd, newRead},
			wantErrors: []string{
				"The change of the role permission was not confirmed",
				`The role "probe-plain", with the id 4, has a permission for every experiment now: READ, with the id 9.`,
				"takes over nothing on a guess", keeps, "Remove it on the server before the next apply, which adds it again",
				`DELETE /api/3.0/mlflow/roles/permissions/remove with the body {"role_permission_id":9}`,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the answer to the add is lost and the new role has no such permission",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), target(t)).on(permissionAddRoute, badGateway)
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead, newAdd, newRead},
			wantErrors: []string{
				cannot, `The role "probe-plain" has no permission for every experiment, so the request was not applied. ` +
					"Apply again.",
			},
		},
		{
			name: "the answer to the add is lost and the new role cannot be read",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), badGateway).on(permissionAddRoute, badGateway)
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead, newAdd, newRead},
			wantErrors: []string{
				cannot, "to see whether the request was applied, and that failed too", keeps,
				"If the role has a permission for every experiment now, remove it on the server before the next apply, which " +
					"adds it again.",
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the add is refused", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(permissionAddRoute, refusedToUser(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead, newAdd},
			wantErrors: []string{cannot, "Permission denied", managersOnly},
			wantAbsent: []string{"state rm"},
		},
		{
			// The new role has the permission, so the state is that
			// permission as the server confirmed it, and the old one goes.
			name: "added and not read back: the state is the new permission, and the old one is removed",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), badGateway, roleFound(t)).on(permissionAddRoute, answered()).
					on(permissionRemoveRoute, emptyObject(t))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove},
			wantErrors: []string{
				"The role permission was changed and could not be read", "The permission for every experiment was added to " +
					"the role with the id 4, and reading it back failed", "The Terraform state has the permission as the " +
					"server confirmed it. Plan again: the read before that plan has what the server holds.",
			},
			wantAbsent: []string{"tainted"},
		},
		{
			// What both CLIs make of an mlflow_role that is replaced: the old
			// role is destroyed first, which takes its permissions along.
			name: "the role of the state is gone: nothing is left to remove, and it is not asked for again",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleGone(t), holding(t)).on(permissionAddRoute, answered())
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead},
		},
		{
			name: "the role of the state is deleted while the permission is added: nothing is left to remove",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleGone(t)).on(permissionAddRoute, answered())
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead},
		},
		{
			// To a user who manages the workspace a role that is gone is
			// refused, and the list of its workspace tells.
			name: "the read of the role of the state is refused, and the list of its workspace does not have it", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), refusedToUser(t), holding(t)).on(permissionAddRoute, answered()).
					on(roleListRoute, rolesWith(t, "another"))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, roleListed, newAdd, newRead},
		},
		{
			// A user who manages the workspace of the new role and not the one
			// of the role of the state could add the permission, and could not
			// remove the one that the other role has.
			name: "the read of the role of the state is refused, and so is the list of its workspace: nothing is sent", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), refusedToUser(t)).on(roleListRoute, refusedToUser(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead, roleListed},
			wantErrors: []string{
				cannot, "The provider reads the role that has a permission before it adds the permission to another role, and " +
					"that failed", "Permission denied", managersOnly, "Nothing was changed.",
			},
			wantAbsent: []string{left},
		},
		{
			name: "the role of the state cannot be read: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), badGateway)
			},
			wantState: permissionProbe(nil), wantRequests: []string{newRead, roleRead},
			wantErrors: []string{
				cannot, "The provider reads the role that has a permission before it adds the permission to another role, and " +
					"that failed", "HTTP 502", "Nothing was changed.",
			},
		},
		{
			name: "the role of the state has no such permission any more: nothing is left to remove",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), plainRole(t), holding(t), plainRole(t)).on(permissionAddRoute, answered())
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead},
		},
		{
			// What that role has for the type and the pattern is a permission
			// of somebody else, and the role is not asked for again.
			name: "the role under the id of the state is another one: its permission is left alone",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), newcomerRole(t), holding(t)).on(permissionAddRoute, answered())
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead},
			wantWarnings: []string{"The role permission was gone already", anotherRoleSaid, "Nothing was removed."},
		},
		{
			// The id of the state is that of another permission of the role by
			// now, which is not the one to remove.
			name:  "the permission of the old role has another id by now: the remove names the one the role has",
			state: permissionProbe(attributes{"id": int64(4)}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleFound(t)).on(permissionAddRoute, answered()).
					on(permissionRemoveRoute, emptyObject(t))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove},
		},
		{
			name: "the old permission is gone between the read and the remove: done",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleFound(t)).on(permissionAddRoute, answered()).
					on(permissionRemoveRoute, refusedWith(t, http.StatusNotFound, "role-permission-not-found.json"))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove},
		},
		{
			name: "the answer to the remove is lost, and the old role no longer has the permission: done",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleFound(t), plainRole(t)).
					on(permissionAddRoute, answered()).on(permissionRemoveRoute, badGateway)
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove, roleRead},
		},
		{
			// The next plan is empty, so this error is all that says what is
			// left, and how to remove it.
			name: "the role of the state cannot be read after the add: the state is the new permission, and the error names what is left",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), badGateway).on(permissionAddRoute, answered())
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead},
			wantErrors: []string{
				left, "The provider reads the role of a permission before it removes the permission, and that failed",
				"HTTP 502", "Nothing was removed.", leftSaid,
				`DELETE /api/3.0/mlflow/roles/permissions/remove with the body {"role_permission_id":<id>}, where <id> is the ` +
					"id that the role with the id 3 lists for the permission",
			},
			wantAbsent: []string{"Cannot delete"},
		},
		{
			name: "the remove is refused, and the old role still has the permission: the error names what is left", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleFound(t)).on(permissionAddRoute, answered()).
					on(permissionRemoveRoute, refusedToUser(t))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove, roleRead},
			wantErrors: []string{left, "Permission denied", managersOnly, "The permission is still there.", leftSaid, removeOld},
			wantAbsent: []string{"state rm", "Cannot delete"},
		},
		{
			name: "the answer to the remove is lost, and the old role cannot be read: the error names what may be left",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleFound(t), badGateway).
					on(permissionAddRoute, answered()).on(permissionRemoveRoute, badGateway)
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove, roleRead},
			wantErrors: []string{
				left, "Whether the permission is removed is not known, because reading its role failed too", leftSaid, removeOld,
			},
		},
		{
			// No tested server answers a remove like this. Whatever the
			// answer, the old permission is left and the error says so.
			name: "the remove fails for another reason: the error names what is left",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t), roleFound(t)).on(permissionAddRoute, answered()).
					on(permissionRemoveRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-type.json"))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove},
			wantErrors: []string{left, leftSaid, removeOld},
			wantAbsent: []string{"The permission is still there."},
		},
		{
			// A pattern that the server rewrites is another permission than
			// the plan was for. The state says what the server holds, the
			// error says so, and the old permission goes all the same.
			name: "the server stored another pattern: an error, and the state is what the server holds",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t), holding(t, `"resource_pattern":"*"`, `"resource_pattern":"all"`),
					roleFound(t)).
					on(permissionAddRoute, answered(`"resource_pattern":"*"`, `"resource_pattern":"all"`)).
					on(permissionRemoveRoute, emptyObject(t))
			},
			wantState:    permissionProbe(attributes{"id": int64(9), "role_id": int64(4), "resource_pattern": "all"}),
			wantRequests: []string{newRead, roleRead, newAdd, newRead, roleRead, permissionRemove},
			wantErrors: []string{
				"The server stored another pattern", `The permission was added with the pattern "*", and the server stored it ` +
					`as "all".`, "The next plan shows the difference.",
			},
			wantAbsent: []string{"tainted"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			prior, config := tc.state, tc.config
			if prior == nil {
				prior = permissionProbe(nil)
			}
			if config == nil {
				config = another
			}
			state, diagnostics := server.configured(nil).apply(rolePermissionType, prior, config)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the update succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			case len(tc.wantWarnings) > 0:
				if hasError(diagnostics) {
					t.Fatalf("the update failed: %s", texts(diagnostics))
				}
				wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			default:
				wantDiagnostics(t, diagnostics)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			if tc.wantRequests != nil {
				wantRequests(t, server, tc.wantRequests...)
			}
		})
	}
}

// roleListedAlone is the list of a workspace whose one role is the role of
// role-get.json, with its permissions.
func roleListedAlone(t *testing.T) answer {
	t.Helper()
	role := strings.TrimSpace(recorded(t, "role-get.json"))
	return ok(`{"roles":[` + strings.TrimSuffix(strings.TrimPrefix(role, `{"role":`), "}") + `]}`)
}

func TestRolePermissionDelete(t *testing.T) {
	gone := func(t *testing.T) answer {
		return refusedWith(t, http.StatusNotFound, "role-permission-not-found.json")
	}
	// A list of the workspace of the role that does not have the role.
	notListed := func(t *testing.T) answer { return rolesWith(t, "another") }
	tests := []struct {
		name     string
		nonAdmin bool
		// state is the state before the destroy; that of the probe when nil.
		state  attributes
		script func(t *testing.T, server *scripted)
		// wantState is nil when the destroy went through.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
	}{
		{
			name: "removed: the role is read first",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(permissionRemoveRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, permissionRemove},
		},
		{
			// The role of the state was deleted, and its id went to a role of
			// another workspace, which has a permission of its own for the
			// type and the pattern, here under the id of the state too.
			name:         "the role_id belongs to a role of another workspace: nothing is removed",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, newcomerRole(t)) },
			wantRequests: []string{roleRead},
			wantWarnings: []string{"The role permission was gone already", anotherRoleSaid, "Nothing was removed."},
		},
		{
			// What a user holds directly is not revoked by the destroy of a
			// permission of a role that is gone.
			name:         "the role_id belongs to a role of the server's own: nothing is removed",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, serversOwn(t)) },
			wantRequests: []string{roleRead},
			wantWarnings: []string{"The role permission was gone already", serversOwnRoleSaid, "Nothing was removed."},
		},
		{
			// The id of the state is that of another permission of the role by
			// now, which is not the one to remove.
			name:  "the permission has another id by now: the remove names the one the role has",
			state: permissionProbe(attributes{"id": int64(4)}),
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(permissionRemoveRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, permissionRemove},
		},
		{
			// The server deletes a role with its permissions.
			name:         "the role is gone: nothing is sent",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantRequests: []string{roleRead},
		},
		{
			name:         "the role has no such permission any more: nothing is sent",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, plainRole(t)) },
			wantRequests: []string{roleRead},
		},
		{
			name: "gone between the read and the remove",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(permissionRemoveRoute, gone(t))
			},
			wantRequests: []string{roleRead, permissionRemove},
		},
		{
			name:      "the role cannot be read: nothing is sent",
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, badGateway) },
			wantState: permissionProbe(nil), wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot delete the role permission", "The provider reads the role of a permission before it removes the " +
					"permission, and that failed", "Nothing was removed.",
			},
		},
		{
			// The refusal of the read is also the answer for a role that is
			// gone, to everybody but an administrator. The list of the
			// workspace, which such a user may read, tells.
			name: "the read of the role is refused, and the list of its workspace does not have it", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, refusedToUser(t)).on(roleListRoute, notListed(t))
			},
			wantRequests: []string{roleRead, roleListed},
		},
		{
			name: "the read of the role is refused, and the list of its workspace has it", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, refusedToUser(t)).on(roleListRoute, roleListedAlone(t)).
					on(permissionRemoveRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, roleListed, permissionRemove},
		},
		{
			name: "the read of the role is refused, and so is the list: nothing is sent", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, refusedToUser(t)).on(roleListRoute, refusedToUser(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, roleListed},
			wantErrors: []string{
				"Cannot delete the role permission", "The provider reads the role of a permission before it removes the " +
					"permission, and that failed", "Permission denied", managersOnly, "Nothing was removed.",
			},
		},
		{
			// A state that does not say which workspace the role is in has no
			// list to ask.
			name: "the read of the role is refused, and the state has no workspace for it", nonAdmin: true,
			state:     permissionProbe(attributes{"role_workspace": nil}),
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, refusedToUser(t)) },
			wantState: permissionProbe(attributes{"role_workspace": nil}), wantRequests: []string{roleRead},
			wantErrors: []string{"Cannot delete the role permission", "Permission denied", "Nothing was removed."},
		},
		{
			// The remove may have been applied. A read of the role tells.
			name: "a lost answer, and the role no longer has the permission",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), plainRole(t)).on(permissionRemoveRoute, badGateway)
			},
			wantRequests: []string{roleRead, permissionRemove, roleRead},
		},
		{
			name: "a lost answer, and the role is gone",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), roleGone(t)).on(permissionRemoveRoute, badGateway)
			},
			wantRequests: []string{roleRead, permissionRemove, roleRead},
		},
		{
			name: "a lost answer, and the id of the role belongs to a role of another workspace by now",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), newcomerRole(t)).on(permissionRemoveRoute, badGateway)
			},
			wantRequests: []string{roleRead, permissionRemove, roleRead},
		},
		{
			name: "a lost answer, and the permission is still there",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(permissionRemoveRoute, badGateway)
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionRemove, roleRead},
			wantErrors: []string{"Cannot delete the role permission", "The permission is still there."},
		},
		{
			// The refusal is also the answer for a permission that is gone.
			name: "refused, and the role no longer has the permission", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), plainRole(t)).on(permissionRemoveRoute, refusedToUser(t))
			},
			wantRequests: []string{roleRead, permissionRemove, roleRead},
		},
		{
			name: "refused, and the role still has the permission", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(permissionRemoveRoute, refusedToUser(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionRemove, roleRead},
			wantErrors: []string{
				"Cannot delete the role permission", "Permission denied", managersOnly, "The permission is still there.",
			},
		},
		{
			// A role that went while the permission was removed took the
			// permission along. Its read is refused as the remove was, and the
			// list of its workspace says that it is gone.
			name: "refused, the read of the role is refused too, and the list does not have the role", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), refusedToUser(t)).on(permissionRemoveRoute, refusedToUser(t)).
					on(roleListRoute, notListed(t))
			},
			wantRequests: []string{roleRead, permissionRemove, roleRead, roleListed},
		},
		{
			name: "refused, and the read of the role and the list are refused too", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), refusedToUser(t)).on(permissionRemoveRoute, refusedToUser(t)).
					on(roleListRoute, refusedToUser(t))
			},
			wantState: permissionProbe(nil), wantRequests: []string{roleRead, permissionRemove, roleRead, roleListed},
			wantErrors: []string{
				"Cannot delete the role permission", "Permission denied", managersOnly,
				"Whether the permission is removed is not known, because reading its role failed too",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			prior := tc.state
			if prior == nil {
				prior = permissionProbe(nil)
			}
			state, diagnostics := server.configured(nil).destroy(rolePermissionType, prior)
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
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRolePermissionImport(t *testing.T) {
	tests := []struct {
		name      string
		id        string
		want      attributes
		wantError string // empty: imported
	}{
		{name: "every object of a type", id: "5/experiment/*", want: attributes{"role_id": int64(5), "resource_type": "experiment", "resource_pattern": "*"}},
		{
			name: "one object", id: "5/registered_model/fraud-detector",
			want: attributes{"role_id": int64(5), "resource_type": "registered_model", "resource_pattern": "fraud-detector"},
		},
		{
			// The pattern comes last and is taken whole.
			name: "a pattern with slashes in it", id: "5/scorer/12/relevance/v2",
			want: attributes{"role_id": int64(5), "resource_type": "scorer", "resource_pattern": "12/relevance/v2"},
		},
		{
			name: "a type no tested release has", id: "5/dataset/*",
			want: attributes{"role_id": int64(5), "resource_type": "dataset", "resource_pattern": "*"},
		},
		{
			// A permission is in the workspace of its role: the id of a role
			// is a number, and the name of a workspace in its place is none.
			name: "a workspace in front", id: "team-a/5/experiment/*",
			wantError: "Expected <role_id>/<resource_type>/<resource_pattern>, such as 5/registered_model/fraud-detector " +
				`or '5/experiment/*'; got "team-a/5/experiment/*".`,
		},
		{name: "no pattern", id: "5/experiment", wantError: "Invalid import ID"},
		{name: "an empty pattern", id: "5/experiment/", wantError: "Invalid import ID"},
		{name: "a type in upper case", id: "5/Experiment/*", wantError: "the type is in lower case"},
		{name: "the id of no role", id: "0/experiment/*", wantError: "The id of the role comes first and is a number"},
		{name: "a number that no id can be", id: "99999999999999999999/experiment/*", wantError: "Invalid import ID"},
		{name: "the id of the permission", id: "7", wantError: "its import ID has no workspace in front"},
		{name: "nothing", id: "", wantError: "Invalid import ID"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			state, diagnostics := server.configured(nil).importing(rolePermissionType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, "Invalid import ID", tc.wantError)
				if state != nil {
					t.Errorf("the import returns the state %s, want none", state)
				}
				return
			}
			wantDiagnostics(t, diagnostics)
			// The read that follows finds the permission by these three.
			wantState(t, state, merged(attributes{"id": nil, "role_workspace": nil, "permission": nil}, tc.want))
			wantRequests(t, server)
		})
	}
}

// The import command of an error is one word of a shell, whatever the
// pattern holds: a "*" that a shell would take for the files of a directory.
func TestRolePermissionImportCommandQuotesThePattern(t *testing.T) {
	for _, tc := range []struct {
		resourceType, pattern, want string
	}{
		{"experiment", "*", "'3/experiment/*'"},
		{"experiment", "12", "3/experiment/12"},
		{"registered_model", "team model", "'3/registered_model/team model'"},
		{"registered_model", "o'brien", `'3/registered_model/o'\''brien'`},
	} {
		model := rolePermissionModel{
			RoleID: types.Int64Value(3), ResourceType: types.StringValue(tc.resourceType),
			ResourcePattern: types.StringValue(tc.pattern),
		}
		if got := shellWord(model.importID()); got != tc.want {
			t.Errorf("the import ID of %s %q is written %s, want %s", tc.resourceType, tc.pattern, got, tc.want)
		}
	}
}

// The descriptions of the two attributes that are a choice say which
// release each name needs that came after the oldest supported one, from
// the table the plan reads, the oldest release first.
func TestLaterNames(t *testing.T) {
	for _, tc := range []struct {
		what string
		all  []datedName
		want string
	}{
		{"the permissions", rolePermissions, "`DENY` needs MLflow 3.17.0 or newer"},
		{
			"the types", roleResourceTypes,
			"`mcp_server` needs MLflow 3.15.0 or newer; `assessment`, `logged_model`, `mcp_server_version`, " +
				"`prompt_version`, `registered_model_version`, `review_queue`, `run`, `scorer_version`, `trace` need " +
				"MLflow 3.17.0 or newer; `skill` needs MLflow 3.18.0 or newer",
		},
	} {
		if got := laterNames(tc.all); got != tc.want {
			t.Errorf("of %s the description says\n  %s\nwant\n  %s", tc.what, got, tc.want)
		}
	}
}

// The name of a scorer as the pattern of a permission has it: what Python
// makes of it when it quotes a text for a URL and keeps no character safe.
func TestScorerNameAsStored(t *testing.T) {
	for name, want := range map[string]string{
		"relevance":      "relevance",
		"Az09_.~-":       "Az09_.~-",
		"my scorer/v2":   "my%20scorer%2Fv2",
		"a+b=c&d":        "a%2Bb%3Dc%26d",
		"qualit\u00e9":   "qualit%C3%A9",
		"my%20scorer/v2": "my%2520scorer%2Fv2",
		"%41bc":          "%2541bc",
		"50%":            "50%25",
		"a%2fb":          "a%252fb",
		"":               "",
	} {
		if got := scorerNameAsStored(name); got != want {
			t.Errorf("scorerNameAsStored(%q) = %q, want %q", name, got, want)
		}
	}
}
