package provider

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const (
	roleAssignmentType = "mlflow_role_assignment"

	roleAssignRoute   = "POST /api/3.0/mlflow/roles/assign"
	roleUnassignRoute = "DELETE /api/3.0/mlflow/roles/unassign"

	roleAssign   = `POST 3.0:roles/assign {"username":"probe-user","role_id":3}`
	roleUnassign = `DELETE 3.0:roles/unassign {"username":"probe-user","role_id":3}`

	assignmentImportCommand = "terraform import mlflow_role_assignment.<name> 3/probe-user"

	// What the explanation of a refusal says about assignments.
	assignersOnly = "MLflow's basic-auth app lets an administrator give and take every role, and a user who holds " +
		"MANAGE on a workspace through a role the roles of that workspace."
)

// assignmentConfig is the configuration that gives the role of role-get.json
// to the user of user-get.json.
func assignmentConfig(changes attributes) attributes {
	return merged(attributes{"username": probeUser, "role_id": int64(3)}, changes)
}

// assignmentProbe is its state: the role is in the workspace of the
// recorded answers, and the user has the id 2, under which
// role-assignments-list.json has it among the holders of the role.
func assignmentProbe(changes attributes) attributes {
	return assignmentConfig(merged(attributes{"role_workspace": probeWorkspace, "user_id": int64(2)}, changes))
}

// assigned is the answer to the assign of that role to that user.
func assigned(t *testing.T) answer {
	t.Helper()
	return ok(strings.Replace(recorded(t, "role-assign.json"), `"role_id":2`, `"role_id":3`, 1))
}

// heldByAnother is the list of the holders of the role when its one holder
// is another user than the one of the state. The id of that assignment is
// the id that the state has for its user: the two are different numbers of
// the server, and a holder is known by the second.
func heldByAnother() answer {
	return ok(`{"assignments":[{"id":2,"role_id":3,"user_id":5}]}`)
}

// rolesElsewhere is what a user who manages another workspace and not the
// one of the role is shown of the user: its roles, and none in probe-ws.
func rolesElsewhere(t *testing.T) answer {
	t.Helper()
	return ok(strings.ReplaceAll(recorded(t, "user-roles-list.json"), `"workspace":"probe-ws"`, `"workspace":"probe-kept"`))
}

// leavesOut is what the read of an assignment says of such an answer.
const leavesOut = "MLflow's basic-auth app shows what another user holds in the workspaces where the asker holds MANAGE " +
	"through a role, and leaves out the rest without a word."

// rolesHeld is the answer to the question for the roles of the user: the
// role of role-get.json and nothing else, with some of its texts replaced.
func rolesHeld(t *testing.T, pairs ...string) answer {
	t.Helper()
	role := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(recorded(t, "role-get.json")), `{"role":`), "}")
	return ok(strings.NewReplacer(pairs...).Replace(`{"roles":[` + role + `]}`))
}

func TestRoleAssignmentValidate(t *testing.T) {
	tests := []struct {
		name      string
		config    attributes
		wantError string // empty: valid
	}{
		{name: "a user and a role", config: assignmentConfig(nil)},
		{name: "a name with a slash and white space", config: assignmentConfig(attributes{"username": "team a/alice"})},
		{name: "values that are not known yet", config: attributes{"username": unknown{}, "role_id": unknown{}}},
		{name: "no name", config: assignmentConfig(attributes{"username": ""}), wantError: "character count must be between 1 and 255"},
		{
			name: "a name of 256 characters", config: assignmentConfig(attributes{"username": strings.Repeat("n", 256)}),
			wantError: "character count must be between 1 and 255",
		},
		{
			name: "a name with a NUL character", config: assignmentConfig(attributes{"username": "a\x00b"}),
			wantError: "must not have a NUL character in it",
		},
		{name: "no role", config: assignmentConfig(attributes{"role_id": int64(0)}), wantError: "value must be at least 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateResource(roleAssignmentType, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
		})
	}
}

// Another user replaces an assignment and another role changes it in place.
// What the state keeps of the role is kept by the plan while the role is
// the one of the state, and is open for another role and for one that the
// plan does not know: an apply may give an open value whatever the server
// holds, and no other. A plan asks the server what it is and nothing about
// roles or users.
func TestRoleAssignmentPlan(t *testing.T) {
	tests := []struct {
		name         string
		noAuth       bool
		nonAdmin     bool
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantErrors   []string
	}{
		{
			name: "a new assignment", config: assignmentConfig(nil),
			want: assignmentProbe(attributes{"role_workspace": unknown{}, "user_id": unknown{}}),
		},
		{name: "a provider that is no administrator plans an assignment", nonAdmin: true, config: assignmentConfig(nil)},
		{
			name: "a server without the basic-auth app has no roles to give", noAuth: true, config: assignmentConfig(nil),
			wantErrors: []string{
				"Roles, their permissions and assignments, and the permissions of single users: the server must run the " +
					"basic-auth app",
			},
		},
		{
			name: "another user replaces the assignment", state: assignmentProbe(nil),
			config: assignmentConfig(attributes{"username": "probe-other"}), wantReplaces: []string{`AttributeName("username")`},
		},
		{
			name: "another role is an update in place, and what follows from the role is open", state: assignmentProbe(nil),
			config: assignmentConfig(attributes{"role_id": int64(4)}),
			want:   assignmentProbe(attributes{"role_id": int64(4), "role_workspace": unknown{}, "user_id": unknown{}}),
		},
		{
			// The id of a role that a data source looks up during the apply.
			name: "a role that is not known yet is an update in place too", state: assignmentProbe(nil),
			config: assignmentConfig(attributes{"role_id": unknown{}}),
			want:   assignmentProbe(attributes{"role_id": unknown{}, "role_workspace": unknown{}, "user_id": unknown{}}),
		},
		{name: "nothing changes", state: assignmentProbe(nil), config: assignmentConfig(nil), want: assignmentProbe(nil)},
		{name: "a destroy plans nothing and asks nothing", noAuth: true, state: assignmentProbe(nil)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: !tc.noAuth, workspaces: true, nonAdmin: tc.nonAdmin}
			plan, diagnostics := server.configured(nil).plan(roleAssignmentType, tc.state, tc.config)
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

func TestRoleAssignmentCreate(t *testing.T) {
	taken := func(t *testing.T) answer {
		return refusedWith(t, http.StatusBadRequest, "role-assign-already-exists.json")
	}
	tests := []struct {
		name         string
		nonAdmin     bool
		noWorkspaces bool
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the role is read first, and the state is what the server returns",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, assigned(t)).on(userRolesRoute, rolesHeld(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{roleRead, roleAssign, userRoles},
		},
		{
			// The id of the user is the one the server answered the assign
			// with, and the workspace of the role the one the read has.
			name: "every computed attribute of the state is the server's",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).
					on(roleAssignRoute, ok(`{"assignment":{"id":9,"role_id":3,"user_id":7}}`)).
					on(userRolesRoute, rolesHeld(t, probeWorkspace, "probe-read"))
			},
			wantState: assignmentProbe(attributes{"role_workspace": "probe-read", "user_id": int64(7)}),
		},
		{
			name:         "the role does not exist: nothing is sent",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantRequests: []string{roleRead},
			wantErrors: []string{
				"The role does not exist", "The server has no role with the id 3, which is what role_id names. Nothing was created.",
			},
		},
		{
			// The server would give it. What one user holds directly is given
			// to nobody else.
			name:         "a role of the server's own: nothing is sent",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, serversOwn(t)) },
			wantRequests: []string{roleRead},
			wantErrors: []string{
				"The role is one of the server's own", `The role "__user_2__" with the id 3 is one of the server's own`,
				"and nobody is given it", "Nothing was created.",
			},
		},
		{
			// Also the answer for a role that does not exist, to a user who
			// is not an administrator.
			name: "the role cannot be read: nothing is sent", nonAdmin: true,
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, refusedToUser(t)) },
			wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot create the role assignment", "The provider reads a role before it gives it to a user, and that failed",
				"Permission denied", assignersOnly, "Nothing was created.",
			},
			wantAbsent: []string{"state rm"},
		},
		{
			// The server answers a user and a role it does not have in the
			// same code. The role is there when it is asked for again.
			name: "no such user: the error is about the username",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).
					on(roleAssignRoute, refusedWith(t, http.StatusNotFound, "role-assign-user-not-found.json"))
			},
			wantRequests: []string{roleRead, roleAssign, roleRead},
			wantErrors: []string{
				"The user does not exist", `The server has no user named "probe-user", which is what username names. Nothing ` +
					`was created.`,
			},
			wantAbsent: []string{"The role does not exist"},
		},
		{
			name: "the role was deleted in between: the error is about the role",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t), roleGone(t)).
					on(roleAssignRoute, refusedWith(t, http.StatusNotFound, "role-assign-role-not-found.json"))
			},
			wantRequests: []string{roleRead, roleAssign, roleRead},
			wantErrors:   []string{"The role does not exist", "The server has no role with the id 3"},
			wantAbsent:   []string{"The user does not exist"},
		},
		{
			name: "the user holds the role: the import command, and nothing taken over",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, taken(t))
			},
			wantRequests: []string{roleRead, roleAssign},
			wantErrors: []string{
				"The user holds the role already",
				`The user "probe-user" already holds the role "probe-role" of the workspace "probe-ws", which has the id 3.`,
				"The provider does not take over an assignment it did not create.", assignmentImportCommand, "`tofu import`",
			},
			wantAbsent: []string{"needs an administrator", "user_id="},
		},
		{
			name: "the user holds the role, on a server without workspaces", noWorkspaces: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, taken(t))
			},
			wantErrors: []string{`The user "probe-user" already holds the role "probe-role", which has the id 3.`},
			wantAbsent: []string{"of the workspace"},
		},
		{
			name: "the user holds the role, and the provider is no administrator", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, taken(t))
			},
			wantErrors: []string{
				"The user holds the role already", assignmentImportCommand,
				"The import of a role assignment needs an administrator: the provider keeps the id of the user in the state",
			},
		},
		{
			name: "the answer is lost and the user holds the role: nothing is taken over on a guess",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, badGateway).on(userRolesRoute, rolesHeld(t))
			},
			wantRequests: []string{roleRead, roleAssign, userRoles},
			wantErrors: []string{
				"The creation of the role assignment was not confirmed",
				`The user "probe-user" holds the role "probe-role" of the workspace "probe-ws" now.`,
				"takes over nothing on a guess", assignmentImportCommand,
			},
		},
		{
			name: "the answer is lost and the user does not hold the role",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, badGateway).on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{roleRead, roleAssign, userRoles},
			wantErrors: []string{
				"Cannot create the role assignment", `The user "probe-user" does not hold the role "probe-role" of the ` +
					`workspace "probe-ws", so the request was not applied. Apply again.`,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the answer is lost and the roles of the user cannot be asked for",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, badGateway).on(userRolesRoute, badGateway)
			},
			wantRequests: []string{roleRead, roleAssign, userRoles},
			wantErrors: []string{
				"Cannot create the role assignment", "to see whether the request was applied, and that failed too",
				"If the user holds the role now, import the assignment before the next apply", assignmentImportCommand,
			},
		},
		{
			// A success that says nothing of an assignment is no success.
			name: "an answer that is no assignment leaves open what the server did",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, emptyObject(t)).on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{roleRead, roleAssign, userRoles},
			wantErrors:   []string{`the answer has no "assignment" of the role to a user`, "the request was not applied"},
		},
		{
			name: "created and not read back: in the state all the same, with what the server confirmed",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, assigned(t)).on(userRolesRoute, badGateway)
			},
			wantState: assignmentProbe(nil), wantRequests: []string{roleRead, roleAssign, userRoles},
			wantErrors: []string{
				"The role assignment was created and could not be read", "The assignment is in the Terraform state.", "tainted",
			},
		},
		{
			name: "given, and taken away before it was read",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, assigned(t)).on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{roleRead, roleAssign, userRoles},
			wantErrors: []string{
				"Cannot create the role assignment", "and does not hold it when its roles are read", "Apply again.",
			},
		},
		{
			name: "the assign is refused", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleAssignRoute, refusedToUser(t))
			},
			wantRequests: []string{roleRead, roleAssign},
			wantErrors:   []string{"Cannot create the role assignment", "Permission denied", assignersOnly},
			wantAbsent:   []string{"state rm"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: !tc.noWorkspaces, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(roleAssignmentType, nil, assignmentConfig(nil))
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

// A name that no plan knew and that turns out to be none is not sent.
func TestRoleAssignmentApplyRefusesWhatNoPlanKnew(t *testing.T) {
	server := &scripted{t: t, auth: true, workspaces: true}
	planned := assignmentProbe(attributes{"username": "", "role_workspace": unknown{}, "user_id": unknown{}})
	state, diagnostics := server.configured(nil).applyPlanned(roleAssignmentType, nil, planned,
		assignmentConfig(attributes{"username": unknown{}}))
	wantDiagnostics(t, diagnostics, "username turned out to have 0 characters, and a name has 1 to 255. Nothing was sent")
	wantState(t, state, nil)
	wantRequests(t, server)
}

func TestRoleAssignmentRead(t *testing.T) {
	// The state after an import: the role and the user.
	imported := assignmentConfig(attributes{"role_workspace": nil, "user_id": nil})
	const anotherAccount = "The user of the assignment is another account than the one in the state"
	tests := []struct {
		name         string
		nonAdmin     bool
		state        attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
		wantAbsent   []string
	}{
		{
			name: "held: the user has the role, and the role a holder with the id of the user", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, holders(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
		},
		{
			name: "the user is gone: out of the state", state: assignmentProbe(nil),
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, userGone(t)) },
			wantRequests: []string{userRoles},
		},
		{
			// Taken away by somebody, or deleted with the role.
			name: "the user does not hold the role: out of the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, ok(recorded(t, "user-roles-list.json")))
			},
			wantRequests: []string{userRoles},
		},
		{
			// To a user who is no administrator the server leaves out, without
			// a word, the roles of a workspace that user does not manage: the
			// answer of a user who does not hold the role, and not taken for
			// it. The holders of the role are refused to such a user.
			name:     "the roles of the user leave the workspace of the role out, and its holders are refused: an error",
			nonAdmin: true, state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesElsewhere(t)).on(roleHoldersRoute, refusedToUser(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{
				"Cannot read the role assignment",
				`The roles of the user "probe-user" that the server shows the provider's user do not have the role with the id 3.`,
				leavesOut, "So the provider asked who holds the role, and that failed", "Permission denied", assignersOnly,
				"`terraform state rm <address>`",
			},
		},
		{
			// The holders are shown to whoever manages the workspace of the
			// role, and to such a user the first answer had all of it.
			name:     "the roles of the user leave the workspace of the role out, and its holders are shown: out of the state",
			nonAdmin: true, state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesElsewhere(t)).on(roleHoldersRoute, holders(t))
			},
			wantRequests: []string{userRoles, roleHolders},
		},
		{
			name:     "the roles of the user leave the workspace of the role out, and the role is gone: out of the state",
			nonAdmin: true, state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesElsewhere(t)).on(roleHoldersRoute, roleGone(t))
			},
			wantRequests: []string{userRoles, roleHolders},
		},
		{
			// An answer with a role of the workspace has all of them.
			name:     "the roles of the user have the workspace of the role and not the role: out of the state",
			nonAdmin: true, state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, ok(recorded(t, "user-roles-list.json")))
			},
			wantRequests: []string{userRoles},
		},
		{
			// The server shows a user all of its own roles.
			name:     "the provider's own user does not hold the role: out of the state",
			nonAdmin: true, state: assignmentProbe(attributes{"username": providersUser, "user_id": int64(1)}),
			script:       func(t *testing.T, server *scripted) { server.on(userRolesRoute, noRoles(t)) },
			wantRequests: []string{"3.0:users/roles/list?username=admin"},
		},
		{
			// What a user looks like, to a user who manages a workspace,
			// whose one role there was taken away. The refusal says nothing:
			// the list of the holders does.
			name: "the roles of the user are refused, and the role has no such holder: out of the state", nonAdmin: true,
			state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleHoldersRoute, noHolders(t))
			},
			wantRequests: []string{userRoles, roleHolders},
		},
		{
			name: "the roles of the user are refused, and the role has a holder with its id: an error", nonAdmin: true,
			state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleHoldersRoute, holders(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{
				"Cannot read the role assignment", "Permission denied", assignersOnly,
				`The role with the id 3 has a holder with the id 2, which the Terraform state has for the user "probe-user"`,
				"the holder may be another user by now",
			},
		},
		{
			// A refusal is never a role that is gone.
			name: "both questions are refused: an error, and still in the state", nonAdmin: true, state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleHoldersRoute, refusedToUser(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{
				"Cannot read the role assignment", assignersOnly, "answers in the same words for a role and for a user that " +
					"do not exist.", "If the role of this assignment is gone", "`terraform state rm <address>`",
			},
		},
		{
			// Deleted and created again under the name, and given the role
			// again: the server has that user under another id.
			name:  "the user of the name holds the role under another id: a warning, and out of the state",
			state: assignmentProbe(attributes{"user_id": int64(9)}),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, holders(t))
			},
			wantRequests: []string{userRoles, roleHolders},
			wantWarnings: []string{
				anotherAccount, `The user "probe-user" holds the role with the id 3, and that role has no holder with the id 9`,
				"The plan now shows a create. Where that create is for the role with the id 3, it will find that the user " +
					"holds the role", assignmentImportCommand,
			},
		},
		{
			// A holder is known by the id of its user. The assignment of
			// another user has an id of its own, which is here the number that
			// the state has for the user: it is not that user.
			name:  "the one holder of the role is another user: a warning, and out of the state",
			state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, heldByAnother())
			},
			wantRequests: []string{userRoles, roleHolders},
			wantWarnings: []string{
				anotherAccount, `The user "probe-user" holds the role with the id 3, and that role has no holder with the id 2`,
			},
		},
		{
			// SQLite gave the id of the role to one of another workspace, and
			// somebody gave that one to the user.
			name: "the role under the id is in another workspace: a warning, and out of the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t, probeWorkspace, "probe-other", probeRole, "newcomer")).
					on(roleHoldersRoute, holders(t))
			},
			wantRequests: []string{userRoles, roleHolders},
			wantWarnings: []string{
				"The role of the assignment is another one than the one in the state",
				`The server has a role with the id 3 in the workspace "probe-other", named "newcomer", and the Terraform state ` +
					`has the user "probe-user" as a holder of the role with that id in the workspace "probe-ws".`,
				"Nothing moves a role to another workspace: the role of the state was deleted, which took it from its " +
					"holders, and its id was given to another one",
				"and for the role that has the id now where the configuration has the number written out.",
			},
			wantAbsent: []string{"the apply refuses it"},
		},
		{
			// SQLite gave the id of the role to the role in which the server
			// keeps what the user holds directly, in the workspace of the
			// state: the user holds that role, and no assignment gave it.
			name:  "the role under the id is one of the server's own: a warning, and out of the state",
			state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t, probeRole, "__user_2__")).on(roleHoldersRoute, holders(t))
			},
			wantRequests: []string{userRoles, roleHolders},
			wantWarnings: []string{
				"The role of the assignment is another one than the one in the state",
				`The server has a role with the id 3 in the workspace "probe-ws", named "__user_2__", and the Terraform state ` +
					`has the user "probe-user" as a holder of the role with that id in the workspace "probe-ws".`,
				serversOwnSaid + ", which took it from its holders, and its id was given to a role that the server made " +
					"afterwards",
				"The resource leaves the state, and the plan shows a create",
				"Where the configuration has the number written out, the create is for the role that has the id now, and " +
					"the apply refuses it, because that role is one of the server's own.",
			},
			wantAbsent: []string{"Nothing moves a role", "The role is one of the server's own"},
		},
		{
			name: "the role is gone when its holders are asked for: out of the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, roleGone(t))
			},
			wantRequests: []string{userRoles, roleHolders},
		},
		{
			name: "a page of a proxy for the roles: an error, and still in the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedWith(t, http.StatusNotFound, "missing-route.html"))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles},
			wantErrors: []string{"Cannot read the role assignment", "HTTP 404"},
		},
		{
			name: "a failure for the holders: an error, and still in the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, badGateway)
			},
			wantState: assignmentProbe(nil), wantErrors: []string{"Cannot read the role assignment", "HTTP 502"},
		},
		{
			name: "the first read after an import: the user is read for its id", state: imported,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, holders(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRead, userRoles, roleHolders},
		},
		{
			name: "an import by a user who is no administrator", nonAdmin: true, state: imported,
			script:    func(t *testing.T, server *scripted) { server.on(userGetRoute, refusedToUser(t)) },
			wantState: imported, wantRequests: []string{userRead},
			wantErrors: []string{
				"The import needs an administrator", "Permission denied",
				"The import of a role assignment needs an administrator: the provider keeps the id of the user in the state, " +
					"and the server tells the id of a user to an administrator alone. Nothing was imported.",
			},
		},
		{
			name: "an import, and the read of the user fails", state: imported,
			script:    func(t *testing.T, server *scripted) { server.on(userGetRoute, badGateway) },
			wantState: imported, wantRequests: []string{userRead},
			wantErrors: []string{"Cannot read the role assignment", "HTTP 502"},
			wantAbsent: []string{"The import needs an administrator"},
		},
		{
			name: "an import for a user the server does not have", state: imported,
			script:       func(t *testing.T, server *scripted) { server.on(userGetRoute, userGone(t)) },
			wantRequests: []string{userRead},
		},
		{
			name: "an import of a role that the user does not hold", state: imported,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{userRead, userRoles},
		},
		{
			// A user holds the role of its own direct permissions, and that
			// is no assignment to manage.
			name: "an import of a role of the server's own", state: imported,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, rolesHeld(t, probeRole, "__user_2__")).
					on(roleHoldersRoute, holders(t))
			},
			wantState: imported,
			wantErrors: []string{
				"The role is one of the server's own", `The role "__user_2__" with the id 3 is one of the server's own`,
				"Nothing was imported.",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).refresh(roleAssignmentType, tc.state)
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
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			if tc.wantRequests != nil {
				wantRequests(t, server, tc.wantRequests...)
			}
		})
	}
}

// What an apply is asked for when the role_id of an assignment was not
// known to the plan and turned out to be the one of the state: the id of a
// role that a data source looked up after a resource of the same plan had
// changed. Both CLIs plan the assignment once more when they know the id,
// find nothing to change and do not ask for the apply at all, so this is
// what the provider owes to the protocol. Nothing is sent: the assignment
// is read as a Read reads it, and where it is not there any more, the
// update fails and leaves the state as it was, because an update cannot
// take a resource out of the state.
func TestRoleAssignmentUpdateWithTheSameRole(t *testing.T) {
	const planAgain = "Nothing was changed. Plan again: the resource leaves the state."
	tests := []struct {
		name         string
		nonAdmin     bool
		state        attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "held: the assignment is read, and nothing is sent", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, holders(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
		},
		{
			name: "the user does not hold the role any more: an error, and still in the state", state: assignmentProbe(nil),
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, noRoles(t)) },
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles},
			wantErrors: []string{
				"Cannot change the role assignment",
				`The assignment of the role with the id 3 to the user "probe-user" is not there any more: the user does not ` +
					"hold the role. It went since the plan was made, and nothing was sent. Plan again: the assignment will be " +
					"planned to be created.",
			},
		},
		{
			name: "the user is gone: an error, and still in the state", state: assignmentProbe(nil),
			script:    func(t *testing.T, server *scripted) { server.on(userRolesRoute, userGone(t)) },
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles},
			wantErrors: []string{"Cannot change the role assignment", "is not there any more: the user no longer exists."},
		},
		{
			name: "the role is gone: an error, and still in the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, roleGone(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{"Cannot change the role assignment", "is not there any more: the role no longer exists."},
		},
		{
			name:  "the user of the name is another account: an error, and still in the state",
			state: assignmentProbe(attributes{"user_id": int64(9)}),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, holders(t))
			},
			wantState: assignmentProbe(attributes{"user_id": int64(9)}), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{
				"The user of the assignment is another account than the one in the state",
				`The user "probe-user" holds the role with the id 3, and that role has no holder with the id 9`, planAgain,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the role under the id is another one: an error, and still in the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t, probeWorkspace, "probe-other", probeRole, "newcomer")).
					on(roleHoldersRoute, holders(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{
				"The role of the assignment is another one than the one in the state",
				`The server has a role with the id 3 in the workspace "probe-other", named "newcomer"`, planAgain,
			},
		},
		{
			name: "the assignment cannot be read: an error, and still in the state", state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, rolesHeld(t)).on(roleHoldersRoute, badGateway)
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{"Cannot change the role assignment", "HTTP 502"},
		},
		{
			// A refusal is never an assignment that is gone.
			name: "both questions are refused: an error, and still in the state", nonAdmin: true, state: assignmentProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, refusedToUser(t)).on(roleHoldersRoute, refusedToUser(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{userRoles, roleHolders},
			wantErrors: []string{"Cannot change the role assignment", "Permission denied", assignersOnly},
			wantAbsent: []string{"is not there any more"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			// The plan had left open what follows from a role it did not know.
			planned := merged(tc.state, attributes{"role_workspace": unknown{}, "user_id": unknown{}})
			state, diagnostics := server.configured(nil).applyPlanned(roleAssignmentType, tc.state, planned,
				assignmentConfig(nil))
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

// Another role_id moves the assignment: the user is given the role of the
// plan first and the role of the state is taken from it after that, so that
// it never holds less in between than before or after. Before anything is
// sent, the new role is asked for as a create asks, and the old one as a
// destroy asks: where it is there and has no holder with the id of the
// state, the user of the name may be another account, and is given nothing.
// Once the user holds the new role, the state is the new assignment,
// whatever becomes of the rest.
func TestRoleAssignmentMove(t *testing.T) {
	const (
		newRead     = "3.0:roles/get?role_id=4"
		newAssign   = `POST 3.0:roles/assign {"username":"probe-user","role_id":4}`
		unassignOld = `DELETE /api/3.0/mlflow/roles/unassign with the body {"username":"probe-user","role_id":3}`
		unassignNew = `DELETE /api/3.0/mlflow/roles/unassign with the body {"username":"probe-user","role_id":4}`
		keeps       = "Nothing else was sent, and the Terraform state keeps the role it had."
		cannot      = "Cannot change the role assignment"
		// What a move says where the role of the state has no holder with the
		// id of the state, and the user of the name does not hold it either.
		notHeld = `The role with the id 3 has no holder with the id 2, which the Terraform state has for the user ` +
			`"probe-user": the role was taken from the user since the state was read, or somebody deleted the user and ` +
			"created it again under the same name. The provider cannot tell which, and gives no role in the name of an " +
			"account that may be another one. Nothing was changed. Plan again, with the refresh that a plan has unless it " +
			"is given `-refresh=false`: the resource leaves the state, and the plan shows a create for the role of the " +
			"configuration."
	)
	// The role that the user is given: role-get-minimal.json has it, with
	// the id 4, in the workspace of the role of the state.
	target := func(t *testing.T, pairs ...string) answer {
		t.Helper()
		return ok(strings.NewReplacer(pairs...).Replace(recorded(t, "role-get-minimal.json")))
	}
	given := func(t *testing.T) answer {
		t.Helper()
		return ok(strings.Replace(recorded(t, "role-assign.json"), `"role_id":2`, `"role_id":4`, 1))
	}
	// The roles of the user once it holds both: the new one is read from
	// here, with the workspace that the server names for it.
	both := func(t *testing.T, workspace string) answer {
		t.Helper()
		return ok(fmt.Sprintf(`{"roles":[{"description":null,"id":3,"name":"probe-role","permissions":[],"workspace":"probe-ws"},`+
			`{"description":null,"id":4,"name":"probe-plain","permissions":[],"workspace":%q}]}`, workspace))
	}
	moved := assignmentProbe(attributes{"role_id": int64(4)})
	tests := []struct {
		name         string
		nonAdmin     bool
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
		wantAbsent   []string
	}{
		{
			name: "moved: the new role is given before the old one is taken away",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace)).on(roleUnassignRoute, emptyObject(t))
			},
			wantState:    moved,
			wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles, roleUnassign},
		},
		{
			// The id of the user is the one the server answered the assign
			// with, and the workspace of the role the one its roles have.
			name: "every computed attribute of the state is the server's",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, ok(`{"assignment":{"id":9,"role_id":4,"user_id":7}}`)).
					on(userRolesRoute, both(t, "probe-read")).on(roleUnassignRoute, emptyObject(t))
			},
			wantState: assignmentProbe(attributes{"role_id": int64(4), "role_workspace": "probe-read", "user_id": int64(7)}),
		},
		{
			name:      "the new role does not exist: nothing is sent",
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantState: assignmentProbe(nil), wantRequests: []string{newRead},
			wantErrors: []string{
				"The role does not exist", "The server has no role with the id 4, which is what role_id names. Nothing was changed.",
			},
		},
		{
			name: "the new role is one of the server's own: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t, "probe-plain", "__user_2__"))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead},
			wantErrors: []string{
				"The role is one of the server's own", `The role "__user_2__" with the id 4 is one of the server's own`,
				"and nobody is given it", "Nothing was changed.",
			},
		},
		{
			name: "the new role cannot be read: nothing is sent", nonAdmin: true,
			script:    func(t *testing.T, server *scripted) { server.on(roleGetRoute, refusedToUser(t)) },
			wantState: assignmentProbe(nil), wantRequests: []string{newRead},
			wantErrors: []string{
				cannot, "The provider reads a role before it gives it to a user, and that failed", "Permission denied",
				assignersOnly, "Nothing was changed.",
			},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "the role of the state cannot be read: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), badGateway)
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead},
			wantErrors: []string{
				cannot, "The provider reads the role of an assignment before it takes the role from the user, and that failed",
				"HTTP 502", "Nothing was changed.",
			},
		},
		{
			name: "the holders of the role of the state cannot be asked for: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, badGateway)
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders},
			wantErrors: []string{
				cannot, "The provider asks who holds the role of an assignment before it takes the role from the user, and " +
					"that failed", "Nothing was changed.",
			},
		},
		{
			// The user of the name holds the role of the state and is not the
			// user of the state: it is not given another role in the name of
			// the account from before.
			name: "the user of the name is another account: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, heldByAnother()).
					on(userRolesRoute, rolesHeld(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, userRoles},
			wantErrors: []string{
				"The user of the assignment is another account than the one in the state",
				`The user "probe-user" holds the role with the id 3, and that role has no holder with the id 2`,
				"Nothing was changed. The role with the id 4 is not given to the new account in the name of the one before. " +
					"Plan again: the resource leaves the state, and the plan shows a create for the role of the configuration.",
			},
		},
		{
			// Somebody took the role of the state from the user, or the user
			// of the name is an account that was created again and holds
			// nothing yet. Nothing tells the two apart, and a role is given to
			// nobody on a guess.
			name: "the user does not hold the role of the state any more: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, noHolders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, noRoles(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, userRoles},
			wantErrors: []string{cannot, notHeld},
			wantAbsent: []string{"another account than the one in the state"},
		},
		{
			// What a user looks like, to a user who manages the workspace,
			// who holds nothing there.
			name: "the role of the state has no such holder, and the roles of the user are refused: nothing is sent", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, noHolders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, refusedToUser(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, userRoles},
			wantErrors: []string{cannot, notHeld},
		},
		{
			name: "the role of the state has no such holder, and the user is gone: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, noHolders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, userGone(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, userRoles},
			wantErrors: []string{cannot, notHeld},
		},
		{
			name: "the role of the state has no such holder, and the roles of the user cannot be asked for: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, noHolders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, badGateway)
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, userRoles},
			wantErrors: []string{cannot, notHeld},
		},
		{
			// What both CLIs make of an mlflow_role that is replaced: the old
			// role is destroyed first, which takes its assignments along.
			name: "the role of the state is gone: the new one is given, and nothing is taken away",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleGone(t)).on(roleAssignRoute, given(t)).
					on(userRolesRoute, both(t, probeWorkspace))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAssign, userRoles},
		},
		{
			// To a user who manages the workspace a role that is gone is
			// refused, and the list of its workspace tells.
			name: "the read of the role of the state is refused and its workspace does not list it: the new one is given", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), refusedToUser(t)).on(roleListRoute, ok(recorded(t, "roles-list.json"))).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, roleListed, newAssign, userRoles},
		},
		{
			name: "the role deleted before its holders are asked for: the new one is given, and nothing is taken away",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, roleGone(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles},
		},
		{
			// The unassign would take from the user a role that this
			// assignment never gave.
			name: "the role under the id of the state is another one: the new one is given, and that role is left alone",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleWith(t, probeWorkspace, "probe-other", probeRole, "newcomer")).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace))
			},
			wantState: moved, wantRequests: []string{newRead, roleRead, newAssign, userRoles},
			wantWarnings: []string{
				"The role assignment was gone already", `The server has a role with the id 3 in the workspace "probe-other"`,
				"Nothing was removed.",
			},
		},
		{
			name: "the user holds the new role already: nothing is taken over, and nothing is taken away",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, refusedWith(t, http.StatusBadRequest, "role-assign-already-exists.json"))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, newAssign},
			wantErrors: []string{
				"The user holds the role already",
				`The user "probe-user" already holds the role "probe-plain" of the workspace "probe-ws", which has the id 4.`,
				"The provider does not take over an assignment it did not create.", keeps,
				"To have this resource give the role, take it from the user on the server and apply again", unassignNew,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the answer to the assign is lost and the user holds the new role: nothing is taken over on a guess",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, badGateway).on(userRolesRoute, both(t, probeWorkspace))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles},
			wantErrors: []string{
				"The change of the role assignment was not confirmed",
				`The user "probe-user" holds the role "probe-plain" of the workspace "probe-ws" now.`,
				"takes over nothing on a guess", keeps, "Take the role away on the server before the next apply", unassignNew,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the answer to the assign is lost and the user does not hold the new role",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, badGateway).on(userRolesRoute, rolesHeld(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles},
			wantErrors: []string{
				cannot, `The user "probe-user" does not hold the role "probe-plain" of the workspace "probe-ws", so the ` +
					"request was not applied. Apply again.",
			},
		},
		{
			name: "the answer to the assign is lost and the roles of the user cannot be asked for",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, badGateway).on(userRolesRoute, badGateway)
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles},
			wantErrors: []string{
				cannot, "to see whether the request was applied, and that failed too", keeps,
				"If the user holds the role with the id 4 now, take it away on the server before the next apply", unassignNew,
			},
		},
		{
			name: "no such user: the error is about the username",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleGone(t), target(t)).
					on(roleAssignRoute, refusedWith(t, http.StatusNotFound, "role-assign-user-not-found.json"))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, newAssign, newRead},
			wantErrors: []string{
				"The user does not exist", `The server has no user named "probe-user", which is what username names. Nothing ` +
					`was changed.`,
			},
		},
		{
			name: "the assign is refused", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, refusedToUser(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, newAssign},
			wantErrors: []string{cannot, "Permission denied", assignersOnly},
			wantAbsent: []string{"state rm"},
		},
		{
			// The user holds the new role, so the state is the new assignment
			// as the server confirmed it, and the old role is taken away.
			name: "given and not read back: the state is the new assignment, and the old role is taken away",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, badGateway).on(roleUnassignRoute, emptyObject(t))
			},
			wantState:    moved,
			wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles, roleUnassign},
			wantErrors: []string{
				"The role assignment was changed and could not be read",
				`The user "probe-user" was given the role "probe-plain" of the workspace "probe-ws", and reading the roles of ` +
					"the user back failed", "The Terraform state has the assignment as the server confirmed it. Plan again: " +
					"the read before that plan has what the server holds.",
			},
			wantAbsent: []string{"tainted"},
		},
		{
			name: "given, and taken away before it was read: the state keeps the old role, which is not taken away",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, rolesHeld(t))
			},
			wantState: assignmentProbe(nil), wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles},
			wantErrors: []string{
				cannot, "and does not hold it when its roles are read",
				"Nothing was taken from the user after that, and the Terraform state is as it was. Apply again.",
			},
		},
		{
			// Also the answer for a user who does not hold the role any more.
			name: "the old role is not held any more when the unassign arrives: done",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace)).
					on(roleUnassignRoute, refusedWith(t, http.StatusNotFound, "role-unassign-not-found.json"))
			},
			wantState:    moved,
			wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles, roleUnassign},
		},
		{
			name: "the answer to the unassign is lost and the old role has no such holder any more: done",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t), noHolders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace)).on(roleUnassignRoute, badGateway)
			},
			wantState:    moved,
			wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles, roleUnassign, roleHolders},
		},
		{
			// The next plan is empty, so this error is all that says what is
			// left, and how to remove it.
			name: "taking the old role away is refused: the state is the new assignment, and the error names what is left", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace)).on(roleUnassignRoute, refusedToUser(t))
			},
			wantState:    moved,
			wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles, roleUnassign, roleHolders},
			wantErrors: []string{
				"The user was given the role, and the role it held before was not taken from it", "Permission denied",
				"The user still holds the role.",
				`The user "probe-user" was given the role "probe-plain" of the workspace "probe-ws", with the id 4, which is ` +
					"the assignment that the Terraform state has now. The role with the id 3, which the user held before, was " +
					"to be taken from it after that. The next plan is empty and nothing else will say this, so unless the user " +
					"is to keep that role, take it away on the server:", unassignOld,
			},
			wantAbsent: []string{"state rm", "Cannot delete"},
		},
		{
			name: "the answer to the unassign is lost and the holders cannot be asked for: the error names what may be left",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t), badGateway).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace)).on(roleUnassignRoute, badGateway)
			},
			wantState: moved,
			wantErrors: []string{
				"The user was given the role, and the role it held before was not taken from it",
				"Whether the role was taken from the user is not known, because asking who holds it failed too", unassignOld,
			},
		},
		{
			// No tested server answers an unassign like this. Whatever the
			// answer, the old role is left and the error says so.
			name: "taking the old role away fails for another reason: the error names what is left",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, target(t), roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleAssignRoute, given(t)).on(userRolesRoute, both(t, probeWorkspace)).
					on(roleUnassignRoute, refusedWith(t, http.StatusBadRequest, "role-permission-invalid-type.json"))
			},
			wantState:    moved,
			wantRequests: []string{newRead, roleRead, roleHolders, newAssign, userRoles, roleUnassign},
			wantErrors: []string{
				"The user was given the role, and the role it held before was not taken from it", unassignOld,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(roleAssignmentType, assignmentProbe(nil),
				assignmentConfig(attributes{"role_id": int64(4)}))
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

func TestRoleAssignmentDelete(t *testing.T) {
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
			name: "the role and its holders are read, and the role is taken from the user",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t)).on(roleUnassignRoute, emptyObject(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleUnassign},
		},
		{
			// The server deletes a role with its assignments.
			name:         "the role is gone: nothing to do",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, roleGone(t)) },
			wantRequests: []string{roleRead},
		},
		{
			name: "the role under the id is another one: its holders are left alone",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleWith(t, probeWorkspace, "probe-other", probeRole, "newcomer"))
			},
			wantRequests: []string{roleRead},
			wantWarnings: []string{
				"The role assignment was gone already", `The server has a role with the id 3 in the workspace "probe-other"`,
				"Nothing moves a role to another workspace: the role of the state was deleted, which took it from its " +
					"holders", "Nothing was removed.",
			},
		},
		{
			// The unassign would take from the user the role in which the
			// server keeps what it holds directly.
			name:         "the role under the id is one of the server's own: it is not taken from the user",
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, serversOwn(t)) },
			wantRequests: []string{roleRead},
			wantWarnings: []string{
				"The role assignment was gone already",
				`The server has a role with the id 3 in the workspace "probe-ws", named "__user_2__"`, serversOwnSaid,
				"which took it from its holders", "Nothing was removed.",
			},
		},
		{
			name: "the role is deleted before its holders are asked for: nothing to do",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, roleGone(t))
			},
			wantRequests: []string{roleRead, roleHolders},
		},
		{
			name: "the holders cannot be asked for: nothing is removed", kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, badGateway)
			},
			wantRequests: []string{roleRead, roleHolders},
			wantErrors: []string{
				"Cannot delete the role assignment", "The provider asks who holds the role of an assignment before it takes " +
					"the role from the user, and that failed", "HTTP 502", "Nothing was removed.",
			},
		},
		{
			// Taken away by somebody: the roles of the user do not have the
			// role either.
			name: "the role has no holder with the id of the user: nothing to do",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, noHolders(t)).on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{roleRead, roleHolders, userRoles},
		},
		{
			// The request names the user by its name. The user of that name
			// holds the role and is not the user of the state: the role is
			// not taken from it. The id of its assignment is the number that
			// the state has for the user, which makes it no holder of that id.
			name: "the user of the name is another account: the role is not taken from it",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, heldByAnother()).on(userRolesRoute, rolesHeld(t))
			},
			wantRequests: []string{roleRead, roleHolders, userRoles},
			wantWarnings: []string{
				"The role assignment was gone already",
				`The user "probe-user" holds the role with the id 3, and that role has no holder with the id 2`,
				"Nothing was removed: the role that the new account holds was not given by this assignment.",
			},
		},
		{
			name: "the role has no such holder, and the roles of the user cannot be asked for: nothing to do",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, noHolders(t)).on(userRolesRoute, badGateway)
			},
			wantRequests: []string{roleRead, roleHolders, userRoles},
		},
		{
			// Also the answer for a user that is gone.
			name: "the user does not hold the role any more when the request arrives: nothing to do",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t)).
					on(roleUnassignRoute, refusedWith(t, http.StatusNotFound, "role-unassign-not-found.json"))
			},
			wantRequests: []string{roleRead, roleHolders, roleUnassign},
		},
		{
			// To a user who manages the workspace a role that is gone is
			// refused, and the list of its workspace tells.
			name: "the read of the role is refused and the workspace does not list it: nothing to do", nonAdmin: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, refusedToUser(t)).on(roleListRoute, ok(recorded(t, "roles-list.json")))
			},
			wantRequests: []string{roleRead, roleListed},
		},
		{
			name: "the read of the role fails: nothing is removed", kept: true,
			script:       func(t *testing.T, server *scripted) { server.on(roleGetRoute, badGateway) },
			wantRequests: []string{roleRead},
			wantErrors: []string{
				"Cannot delete the role assignment", "The provider reads the role of an assignment before it takes the role " +
					"from the user, and that failed", "Nothing was removed.",
			},
		},
		{
			name: "the answer is lost and the role has no such holder any more: done",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t), noHolders(t)).
					on(roleUnassignRoute, badGateway)
			},
			wantRequests: []string{roleRead, roleHolders, roleUnassign, roleHolders},
		},
		{
			// The server deletes a role with its assignments.
			name: "the answer is lost and the role is gone: done",
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t), roleGone(t)).
					on(roleUnassignRoute, badGateway)
			},
			wantRequests: []string{roleRead, roleHolders, roleUnassign, roleHolders},
		},
		{
			name: "refused, and the user still holds the role", nonAdmin: true, kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t)).on(roleUnassignRoute, refusedToUser(t))
			},
			wantRequests: []string{roleRead, roleHolders, roleUnassign, roleHolders},
			wantErrors:   []string{"Cannot delete the role assignment", "Permission denied", "The user still holds the role."},
		},
		{
			name: "the answer is lost and the holders cannot be asked for", kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(roleGetRoute, roleFound(t)).on(roleHoldersRoute, holders(t), badGateway).
					on(roleUnassignRoute, badGateway)
			},
			wantErrors: []string{
				"Cannot delete the role assignment", "Whether the role was taken from the user is not known, because asking " +
					"who holds it failed too",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).destroy(roleAssignmentType, assignmentProbe(nil))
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
				wantState(t, state, assignmentProbe(nil))
			} else {
				wantState(t, state, nil)
			}
			if tc.wantRequests != nil {
				wantRequests(t, server, tc.wantRequests...)
			}
		})
	}
}

// The id of the role is a number and comes first; everything behind the
// first slash is the name of the user.
func TestRoleAssignmentImport(t *testing.T) {
	tests := []struct {
		id        string
		want      attributes
		wantError bool
	}{
		{id: "3/probe-user", want: attributes{"username": probeUser, "role_id": int64(3), "role_workspace": nil, "user_id": nil}},
		{
			id:   "3/team-a/data science",
			want: attributes{"username": "team-a/data science", "role_id": int64(3), "role_workspace": nil, "user_id": nil},
		},
		{id: "12/a/b/c", want: attributes{"username": "a/b/c", "role_id": int64(12), "role_workspace": nil, "user_id": nil}},
		{id: "probe-user", wantError: true},
		{id: "3", wantError: true},
		{id: "3/", wantError: true},
		{id: "/probe-user", wantError: true},
		{id: "0/probe-user", wantError: true},
		{id: "03/probe-user", wantError: true},
		{id: "probe-role/probe-user", wantError: true},
		// A workspace in front: an assignment is in the workspace of its role.
		{id: "team-a/3/probe-user", wantError: true},
		{id: "3/" + strings.Repeat("n", 256), wantError: true},
		{id: "3/a\x00b", wantError: true},
		{id: "99999999999999999999/probe-user", wantError: true},
	}
	for _, tc := range tests {
		t.Run(tc.id, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			state, diagnostics := server.configured(nil).importing(roleAssignmentType, tc.id)
			if tc.wantError {
				wantDiagnostics(t, diagnostics, "Invalid import ID", "Expected <role_id>/<username>, such as 5/alice",
					"its import ID has no workspace in front")
				wantState(t, state, nil)
			} else {
				wantDiagnostics(t, diagnostics)
				wantState(t, state, tc.want)
			}
			// The import asks the server nothing: the read that follows does.
			wantRequests(t, server)
		})
	}
}

// The import command of an error is there to be copied, also for a name
// that a shell would take apart.
func TestRoleAssignmentImportCommandQuotesTheName(t *testing.T) {
	server := (&scripted{t: t, auth: true}).on(roleGetRoute, roleFound(t)).
		on(roleAssignRoute, refusedWith(t, http.StatusBadRequest, "role-assign-already-exists.json"))
	_, diagnostics := server.configured(nil).apply(roleAssignmentType, nil,
		assignmentConfig(attributes{"username": "data science/o'brien"}))
	wantDiagnostics(t, diagnostics, "The user holds the role already",
		`terraform import mlflow_role_assignment.<name> '3/data science/o'\''brien'`)
}
