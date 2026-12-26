package provider

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

const (
	userType = "mlflow_user"

	// The user and the password of the recorded answers, and the user the
	// scripted server takes the provider for.
	probeUser     = "probe-user"
	probePassword = "probe-password-1234"
	providersUser = "admin"

	userCreateRoute   = "POST /api/2.0/mlflow/users/create"
	userGetRoute      = "GET /api/2.0/mlflow/users/get"
	userPasswordRoute = "PATCH /api/2.0/mlflow/users/update-password"
	userAdminRoute    = "PATCH /api/2.0/mlflow/users/update-admin"
	userDeleteRoute   = "DELETE /api/2.0/mlflow/users/delete"
	userRolesRoute    = "GET /api/3.0/mlflow/users/roles/list"

	userCreate      = `POST users/create {"password":"probe-password-1234","username":"probe-user"}`
	userRead        = "users/get?username=probe-user"
	userPromote     = `PATCH users/update-admin {"username":"probe-user","is_admin":true}`
	userDemote      = `PATCH users/update-admin {"username":"probe-user","is_admin":false}`
	userNewPassword = `PATCH users/update-password {"password":"probe-password-1234","username":"probe-user"}`
	userDelete      = `DELETE users/delete {"username":"probe-user"}`
	userRoles       = "3.0:users/roles/list?username=probe-user"
	// otherRead is the read of the name that a replacement gives a user.
	otherRead = "users/get?username=probe-other"
)

// userConfig is a configuration with the password of the recorded answers
// under the version 1.
func userConfig(changes attributes) attributes {
	config := attributes{"username": probeUser, "password_wo": probePassword, "password_wo_version": int64(1)}
	maps.Copy(config, changes)
	return config
}

// withoutPasswordConfig is the configuration of a user that is managed
// without its password, as after an import.
func withoutPasswordConfig(changes attributes) attributes {
	config := attributes{"username": probeUser}
	maps.Copy(config, changes)
	return config
}

// userProbe is the state of user-get.json, for a user whose password was
// sent under the version 1.
func userProbe(changes attributes) attributes {
	state := attributes{
		"id": int64(2), "username": probeUser, "password_wo": nil, "password_wo_version": int64(1), "is_admin": false,
	}
	maps.Copy(state, changes)
	return state
}

// ownUser is the state of the user the provider logs in as, imported: an
// administrator, without a version of its password.
func ownUser(changes attributes) attributes {
	return userProbe(merged(attributes{"id": int64(1), "username": providersUser, "is_admin": true, "password_wo_version": nil}, changes))
}

func userFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "user-get.json"))
}

func userFoundAsAdmin(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "user-get-admin.json"))
}

func userGone(t *testing.T) answer {
	t.Helper()
	return answer{
		status: http.StatusNotFound,
		body:   strings.ReplaceAll(recorded(t, "user-not-found.json"), "probe-nobody", probeUser),
	}
}

// noRoles is the answer for a user that holds nothing.
func noRoles(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "user-roles-list-empty.json"))
}

func refusedToUser(t *testing.T) answer {
	t.Helper()
	return refusedWith(t, http.StatusForbidden, "forbidden.txt")
}

// No tested server repeats the password it was sent. These two answers do:
// an error of MLflow that quotes the value it refuses, and a proxy that
// gives up and quotes the request, after which nobody knows what the server
// did with it.
var (
	quotesPassword = answer{
		status: http.StatusBadRequest,
		body:   `{"error_code":"INVALID_PARAMETER_VALUE","message":"Invalid value 'probe-password-1234' for 'password'"}`,
	}
	lostAndQuotesPassword = answer{
		status: http.StatusBadGateway,
		body:   "no answer from the upstream server to password=probe-password-1234",
	}
)

// hiddenPassword is what a diagnostic has in the place of a password that
// the server quoted.
const hiddenPassword = "Invalid value '(the password)' for 'password'"

// hiddenLostPassword is the same for the proxy that gave up.
const hiddenLostPassword = "no answer from the upstream server to password=(the password)"

// noPassword fails when the password of the tests, or a hash of one, is in
// a diagnostic.
func noPassword(t *testing.T, diagnostics []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, secret := range []string{probePassword, "scrypt"} {
		if strings.Contains(texts(diagnostics), secret) {
			t.Errorf("the diagnostics hold %q:\n%s", secret, texts(diagnostics))
		}
	}
}

func TestUserValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		config    attributes
		wantError string // empty: valid
	}{
		{name: "a name and a password", config: userConfig(nil)},
		{name: "an administrator", config: userConfig(attributes{"is_admin": true})},
		// A user that was imported; a plan refuses a new one like this.
		{name: "a name alone", config: withoutPasswordConfig(nil)},
		{name: "values that are not known yet", config: attributes{
			"username": unknown{}, "password_wo": unknown{}, "password_wo_version": unknown{}, "is_admin": unknown{},
		}},
		{name: "a slash, a colon and white space", config: userConfig(attributes{"username": " team a/data:science "})},
		{name: "white space alone", config: userConfig(attributes{"username": " "})},
		{name: "letters in upper case", config: userConfig(attributes{"username": "Alice"})},
		// The server counts characters, in both.
		{name: "the longest name", config: userConfig(attributes{"username": strings.Repeat("ü", 255)})},
		{name: "the shortest password", config: userConfig(attributes{"password_wo": strings.Repeat("ü", 12)})},
		{name: "a password of white space", config: userConfig(attributes{"password_wo": strings.Repeat(" ", 12)})},
		{
			name: "an empty name", config: userConfig(attributes{"username": ""}),
			wantError: "Attribute username UTF-8 character count must be between 1 and 255",
		},
		{
			name: "a name of 256 characters", config: userConfig(attributes{"username": strings.Repeat("n", 256)}),
			wantError: "Attribute username UTF-8 character count must be between 1 and 255",
		},
		{
			name: "a password of eleven characters", config: userConfig(attributes{"password_wo": "elevenchars"}),
			wantError: "Attribute password_wo UTF-8 character count must be at least 12",
		},
		{
			// Twelve bytes, and six characters.
			name: "a password of six characters of two bytes", config: userConfig(attributes{"password_wo": "üüüüüü"}),
			wantError: "Attribute password_wo UTF-8 character count must be at least 12",
		},
		{
			// Eleven characters that are 22 units of UTF-16.
			name: "a password of eleven characters beyond the basic plane", config: userConfig(attributes{"password_wo": strings.Repeat("😀", 11)}),
			wantError: "Attribute password_wo UTF-8 character count must be at least 12",
		},
		{name: "an empty password", config: userConfig(attributes{"password_wo": ""}), wantError: "password_wo"},
		{
			// The newest tested release refuses it, and on the older ones
			// PostgreSQL does, with a fault of the server.
			name: "a name with a NUL character", config: userConfig(attributes{"username": "probe\x00user"}),
			wantError: "Attribute username must not have a NUL character in it",
		},
		{
			name: "a password without a version", config: attributes{"username": probeUser, "password_wo": probePassword},
			wantError: `Attribute "password_wo_version" must be specified when "password_wo" is specified`,
		},
		{
			name: "a version without a password", config: attributes{"username": probeUser, "password_wo_version": int64(1)},
			wantError: `Attribute "password_wo" must be specified when "password_wo_version" is specified`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diagnostics := newProtocol(t).validateResource(userType, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			if !hasError(diagnostics) {
				t.Fatalf("the configuration is valid, want an error with %q", tc.wantError)
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
			// The value of a password that is refused is in no sentence.
			if password, _ := tc.config["password_wo"].(string); len(password) > 3 && strings.Contains(texts(diagnostics), password) {
				t.Errorf("the diagnostics hold the password:\n%s", texts(diagnostics))
			}
		})
	}
}

func TestUserPlan(t *testing.T) {
	const (
		adminNeeded = `Users: the provider's user must be an administrator; this server reports user "admin" without ` +
			`the admin flag`
		byName = `AttributeName("username")`
	)
	planned := func(changes attributes) attributes { return userProbe(merged(attributes{"id": unknown{}}, changes)) }
	// emptied is what the server keeps of a user whose last permission of
	// its own was revoked: the role it kept them in, with nothing in it.
	emptied := ok(`{"roles":[{"id":6,"name":"__user_2__","workspace":"default","permissions":[]}]}`)
	tests := []struct {
		name string
		// nonAdmin makes the provider's user one who is no administrator.
		nonAdmin bool
		// noAuth makes the server one that runs without the basic-auth app.
		noAuth bool
		// unnamed makes the server one that does not say who the provider is.
		unnamed bool
		// down makes the server one that does not answer.
		down bool
		// script sets what the server answers the questions of a plan that
		// deletes a user: what the user holds, and who has the new name.
		script       func(t *testing.T, server *scripted)
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantWarning  string
		wantErrors   []string
		wantAbsent   []string
		// wantRequests is what the plan asks the server about users. Most
		// plans ask nothing: the read before them has done that.
		wantRequests []string
	}{
		{name: "created: no administrator unless the configuration says so", config: userConfig(nil), want: planned(nil)},
		{name: "created as an administrator", config: userConfig(attributes{"is_admin": true}), want: planned(attributes{"is_admin": true})},
		{
			// The server makes no user without one, and the provider invents
			// none: said before anything is sent.
			name: "created without a password", config: withoutPasswordConfig(nil),
			wantErrors: []string{
				"A new user needs a password", "the configuration has no password_wo. Nothing was sent to the server.",
				"Only a user that was imported is managed without them",
			},
		},
		{
			name: "created with a password that is not known yet", config: userConfig(attributes{"password_wo": unknown{}}),
			want: planned(nil),
		},
		{name: "nothing changes: nothing is asked", nonAdmin: true, state: userProbe(nil), config: userConfig(nil), want: userProbe(nil)},
		{
			// Terraform does not see the value, and neither does the plan.
			name: "another password under the same version: nothing changes", state: userProbe(nil),
			config: userConfig(attributes{"password_wo": "another-password-9"}), want: userProbe(nil),
		},
		{
			name: "made an administrator: an update", state: userProbe(nil), config: userConfig(attributes{"is_admin": true}),
			want: userProbe(attributes{"is_admin": true}),
		},
		{
			name: "another version of the password: an update", state: userProbe(nil), config: userConfig(attributes{"password_wo_version": int64(2)}),
			want: userProbe(attributes{"password_wo_version": int64(2)}),
		},
		{
			// After an import the state has no version: the password of the
			// configuration is planned, and the apply sends it.
			name: "a password for a user that was imported: an update", state: userProbe(attributes{"password_wo_version": nil}),
			config: userConfig(nil), want: userProbe(nil),
		},
		{
			name: "a user that was imported, without a password: nothing changes", state: userProbe(attributes{"password_wo_version": nil}),
			config: withoutPasswordConfig(nil), want: userProbe(attributes{"password_wo_version": nil}),
		},
		{
			// Nothing takes a password away: the version goes from the state
			// and nothing is sent.
			name: "the password leaves the configuration: an update that says what stays", state: userProbe(nil),
			config: withoutPasswordConfig(nil), want: userProbe(attributes{"password_wo_version": nil}),
			wantWarning: `password_wo_version leaves the configuration of the user "probe-user". Nothing takes a password ` +
				`away from a user of MLflow, so nothing is sent: the user keeps the password it has`,
		},
		{
			// The id of this answer is the one of the state: Terraform
			// plans the create of a replacement once more, from no state.
			//
			// A replacement deletes first. So the plan asks whether the new
			// name is free, whether the user of the state is still the
			// account it was, and what goes with it: here, nothing.
			name: "another name: a replacement", state: userProbe(nil), config: userConfig(attributes{"username": "probe-other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t), userFound(t)).on(userRolesRoute, noRoles(t))
			},
			want: userProbe(attributes{"username": "probe-other"}), wantReplaces: []string{byName},
			wantRequests: []string{otherRead, userRead, userRoles},
		},
		{
			// What the destroy of every mlflow_user_permission of a
			// configuration leaves: nothing goes with such a role.
			name:   "another name for a user whose one role is an empty one of the server's own: nothing to say",
			state:  userProbe(nil),
			config: userConfig(attributes{"username": "probe-other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t), userFound(t)).on(userRolesRoute, emptied)
			},
			want: userProbe(attributes{"username": "probe-other"}), wantReplaces: []string{byName},
			wantRequests: []string{otherRead, userRead, userRoles},
		},
		{
			// The roles and the permissions of the user go with it, and the
			// new user has none of them: said while there is still a choice.
			name: "another name for a user that holds something: the plan says what goes", state: userProbe(nil),
			config: userConfig(attributes{"username": "probe-other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t), userFound(t)).on(userRolesRoute, ok(recorded(t, "user-roles-list.json")))
			},
			want: userProbe(attributes{"username": "probe-other"}), wantReplaces: []string{byName},
			wantWarning: `The roles and permissions of the user will be deleted with it: Another username replaces the user ` +
				`"probe-user", which deletes it first, and with it what it holds on the server: 1 role ("user"); 2 permissions of ` +
				`its own (MANAGE on the experiment "42", MANAGE on the registered model "probe-model"). The user of the new ` +
				`name gets none of it.` + managedBeforeTheUser,
			wantRequests: []string{otherRead, userRead, userRoles},
		},
		{
			name: "another name, and the provider cannot ask what goes: the plan says so", state: userProbe(nil),
			config: userConfig(attributes{"username": "probe-other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t), userFound(t)).on(userRolesRoute, badGateway)
			},
			want: userProbe(attributes{"username": "probe-other"}), wantReplaces: []string{byName},
			wantWarning: `Another username replaces the user "probe-user", which deletes it first, and with it the roles it was ` +
				`given and the permissions it holds directly. The user of the new name gets none of it. What those are is not ` +
				`known, because the provider could not ask`,
			wantRequests: []string{otherRead, userRead, userRoles},
		},
		{
			// Terraform destroys before it creates: the user of the state
			// would be gone, and the create after it would find the name
			// taken. Refused where nothing is deleted yet.
			name: "another name that a user of the server has: refused before anything is deleted", state: userProbe(nil),
			config: userConfig(attributes{"username": "probe-other"}),
			script: func(_ *testing.T, server *scripted) {
				server.on(userGetRoute, ok(`{"user":{"id":3,"is_admin":false,"username":"probe-other"}}`))
			},
			wantReplaces: []string{byName},
			wantErrors: []string{
				"The user already exists", `Another username replaces the user "probe-user", which deletes it before the user ` +
					`"probe-other" is created, and a user named "probe-other" already exists on the server: the create would ` +
					`fail after the delete. Nothing was deleted.`,
				"The provider does not take over a user it did not create.",
				"terraform import mlflow_user.<name> probe-other", "`tofu import`",
			},
			wantRequests: []string{otherRead},
		},
		{
			// The user the provider logs in as is a user of the server like
			// any other: the server answered the question about it.
			name: "another name that is the provider's own: refused before anything is deleted", state: userProbe(nil),
			config: userConfig(attributes{"username": providersUser}),
			script: func(_ *testing.T, server *scripted) {
				server.on(userGetRoute, ok(`{"user":{"id":1,"is_admin":true,"username":"admin"}}`))
			},
			wantReplaces: []string{byName},
			wantErrors:   []string{"The user already exists", "terraform import mlflow_user.<name> admin"},
			wantRequests: []string{"users/get?username=admin"},
		},
		{
			// No plan deletes a user on a guess about the name after it.
			name: "another name, and the provider cannot tell whether it is free: an error", state: userProbe(nil),
			config: userConfig(attributes{"username": "probe-other"}),
			script: func(_ *testing.T, server *scripted) {
				server.on(userGetRoute, badGateway)
			},
			wantReplaces: []string{byName},
			wantErrors: []string{
				"Cannot read the user", "Whether that name is free is not known, because reading it failed", "Nothing was deleted.",
			},
			wantAbsent:   []string{"terraform import"},
			wantRequests: []string{otherRead},
		},
		{
			// Nobody can be asked about a name that is not known yet: it is
			// left to the create, which comes after the delete.
			name: "another name that is not known yet: only what goes is asked", state: userProbe(nil),
			config: userConfig(attributes{"username": unknown{}}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, noRoles(t))
			},
			want: userProbe(attributes{"username": unknown{}}), wantReplaces: []string{byName},
			wantRequests: []string{userRead, userRoles},
		},
		{
			name: "another name for a user without a password: the new one needs one", state: userProbe(attributes{"password_wo_version": nil}),
			config: withoutPasswordConfig(attributes{"username": "probe-other"}), wantReplaces: []string{byName},
			wantErrors: []string{
				"A new user needs a password", "Another username replaces the user, and the MLflow server creates no user " +
					"without a password",
			},
		},
		{
			name: "created by a user who is not an administrator", nonAdmin: true, config: userConfig(nil),
			wantErrors: []string{"The MLflow server does not support this", adminNeeded},
		},
		{
			name: "changed by a user who is not an administrator", nonAdmin: true, state: userProbe(nil),
			config: userConfig(attributes{"is_admin": true}), wantErrors: []string{adminNeeded},
		},
		{
			name: "a server without the basic-auth app", noAuth: true, config: userConfig(nil),
			wantErrors: []string{
				"The MLflow server does not support this",
				"Users: the server must run the basic-auth app; this server reports no auth app",
			},
		},
		{
			// The provider cannot tell who it is, and so not whether a user
			// of the configuration is its own.
			name: "a server that does not say who the provider is", unnamed: true, config: userConfig(nil),
			wantErrors: []string{
				"Users: the provider's user must be an administrator; this server reports nothing about who the provider's user is",
			},
		},
		{
			// The destroy itself says that it needs an administrator: its
			// plan asks nothing of a server that would refuse the answer.
			name: "destroyed by a user who is not an administrator: nothing to say", nonAdmin: true, state: userProbe(nil),
		},
		{name: "destroyed on a server without the basic-auth app: nothing to say", noAuth: true, state: userProbe(nil)},
		{
			name: "destroyed, a user that holds nothing: nothing to say", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, noRoles(t))
			},
			wantRequests: []string{userRead, userRoles},
		},
		{
			name:  "destroyed, a user whose one role is an empty one of the server's own: nothing to say",
			state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, emptied)
			},
			wantRequests: []string{userRead, userRoles},
		},
		{
			// The server deletes them with the user, and the warning of the
			// destroy comes when they are gone.
			name: "destroyed, a user with a role and permissions of its own: the plan says what goes", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, ok(recorded(t, "user-roles-list.json")))
			},
			wantWarning: `The roles and permissions of the user will be deleted with it: This plan deletes the user "probe-user", ` +
				`and with it what it holds on the server: 1 role ("user"); 2 permissions of its own (MANAGE on the experiment ` +
				`"42", MANAGE on the registered model "probe-model").` + managedBeforeTheUser,
			wantAbsent:   []string{"Another username", "gets none of it"},
			wantRequests: []string{userRead, userRoles},
		},
		{
			name: "destroyed, and the provider cannot ask what goes: the plan says so", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, badGateway)
			},
			wantWarning: `This plan deletes the user "probe-user", and with it the roles it was given and the permissions it ` +
				`holds directly. What those are is not known, because the provider could not ask`,
			wantRequests: []string{userRead, userRoles},
		},
		{
			name: "destroyed, a user that somebody deleted since the read: nothing to say", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t))
			},
			wantRequests: []string{userRead},
		},
		{
			name: "destroyed, a user that somebody deleted between the two questions: nothing to say", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, userGone(t))
			},
			wantRequests: []string{userRead, userRoles},
		},
		{
			// A plan that no read precedes, of a state whose user somebody
			// deleted and created again. The destroy deletes nothing of the
			// account of today, which holds a role and two permissions: the
			// plan says nothing of them, and does not ask for them.
			name: "destroyed, a user whose name belongs to another account: nothing to say", state: userProbe(attributes{"id": int64(7)}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, ok(recorded(t, "user-roles-list.json")))
			},
			wantRequests: []string{userRead},
		},
		{
			name: "another name for a user whose name belongs to another account: nothing to say", state: userProbe(attributes{"id": int64(7)}),
			config: userConfig(attributes{"username": "probe-other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t), userFound(t)).on(userRolesRoute, ok(recorded(t, "user-roles-list.json")))
			},
			want: userProbe(attributes{"id": int64(7), "username": "probe-other"}), wantReplaces: []string{byName},
			wantRequests: []string{otherRead, userRead},
		},
		{
			// The look is no condition: a read that fails decides nothing,
			// and the plan says what the user of the name holds.
			name: "destroyed, and the user cannot be read: the plan says what the user of the name holds", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, badGateway).on(userRolesRoute, ok(recorded(t, "user-roles-list.json")))
			},
			wantWarning: `This plan deletes the user "probe-user", and with it what it holds on the server: 1 role ("user"); 2 ` +
				`permissions of its own`,
			wantRequests: []string{userRead, userRoles},
		},
		{
			name: "created while the server does not answer: left to the apply", down: true, config: userConfig(nil),
			want: planned(nil), wantWarning: "The MLflow server does not answer yet",
		},
		{
			name: "created without a password while the server does not answer", down: true, config: withoutPasswordConfig(nil),
			wantErrors: []string{"A new user needs a password"},
		},
		{
			name: "changed while the server does not answer: an error", down: true, state: userProbe(nil),
			config: userConfig(attributes{"is_admin": true}), wantErrors: []string{"Cannot identify the MLflow server"},
		},
		{
			// The plan of a destroy is also made for a resource whose
			// server is gone. Whose user it is, the destroy itself asks.
			name: "destroyed while the server does not answer: nothing to say", down: true, state: ownUser(nil),
		},

		// The user the provider logs in as.
		{
			name: "the provider's own user, imported as the administrator it is: nothing changes", state: ownUser(nil),
			config: attributes{"username": providersUser, "is_admin": true}, want: ownUser(nil),
		},
		{
			name: "the provider's own user, created", config: userConfig(attributes{"username": providersUser}),
			wantErrors: []string{
				"The user exists already", `The provider logs in to the MLflow server as "admin", so that user exists`,
				"terraform import mlflow_user.<name> admin", "`tofu import`",
				"Leave password_wo and password_wo_version out of that resource",
			},
		},
		{
			name: "the provider's own user, with a password after the import", state: ownUser(nil),
			config: userConfig(attributes{"username": providersUser, "is_admin": true}),
			wantErrors: []string{
				"The provider cannot change the password of the user it logs in as",
				`The provider logs in to the MLflow server as "admin", and this change would send a new password for that user.`,
				"Nothing was sent to the server.", "take password_wo and password_wo_version out of this resource",
			},
		},
		{
			name: "the provider's own user, with another version of its password", state: ownUser(attributes{"password_wo_version": int64(1)}),
			config:     userConfig(attributes{"username": providersUser, "is_admin": true, "password_wo_version": int64(2)}),
			wantErrors: []string{"The provider cannot change the password of the user it logs in as"},
		},
		{
			// Nothing is sent for it, so it is no change of the password.
			name: "the provider's own user, whose password leaves the configuration", state: ownUser(attributes{"password_wo_version": int64(1)}),
			config: attributes{"username": providersUser, "is_admin": true}, want: ownUser(nil),
			wantWarning: "The user keeps its password",
		},
		{
			// The default of is_admin: what a configuration without the
			// attribute means for an administrator that was imported.
			name: "the provider's own user, no administrator any more", state: ownUser(nil),
			config: attributes{"username": providersUser},
			wantErrors: []string{
				"The provider cannot take the administrator rights from the user it logs in as",
				`The provider logs in to the MLflow server as "admin", and is_admin = false would take the administrator rights`,
				"Nothing was sent to the server.", "Set is_admin = true on this resource.",
			},
		},
		{
			name: "the provider's own user, destroyed", state: ownUser(nil),
			wantErrors: []string{
				"The provider cannot delete the user it logs in as",
				`The provider logs in to the MLflow server as "admin", and the server lets no user delete its own account.`,
				"Nothing was sent to the server.", "`terraform state rm <address>`", "`removed` block", "destroy = false",
			},
		},
		{
			name: "the provider's own user, replaced by another name", state: ownUser(nil),
			config: userConfig(attributes{"username": "probe-other", "is_admin": true}), wantReplaces: []string{byName},
			wantErrors: []string{
				"The provider cannot delete the user it logs in as", "Another username replaces the user, which deletes it first.",
			},
		},
		{
			// Whether a version that is not known yet is another one than the
			// state has, and whether a flag that is not known yet is false,
			// only the apply can tell: it asks again, and the plan refuses
			// nothing that may turn out to be no change.
			name: "the provider's own user, with a version of its password that is not known yet", state: ownUser(attributes{"password_wo_version": int64(1)}),
			config: userConfig(attributes{"username": providersUser, "is_admin": true, "password_wo_version": unknown{}}),
			want:   ownUser(attributes{"password_wo_version": unknown{}}),
		},
		{
			name: "the provider's own user, with administrator rights that are not known yet", state: ownUser(nil),
			config: attributes{"username": providersUser, "is_admin": unknown{}}, want: ownUser(attributes{"is_admin": unknown{}}),
		},
		{
			// A name is compared as the server compares it: exactly.
			name: "a user whose name differs from the provider's in its case", state: ownUser(attributes{"username": "Admin"}),
			config: attributes{"username": "Admin"}, want: ownUser(attributes{"username": "Admin", "is_admin": false}),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: !tc.noAuth, nonAdmin: tc.nonAdmin, unnamed: tc.unnamed}
			if tc.script != nil {
				tc.script(t, server)
			}
			mlflow := server.configured(nil)
			if tc.down {
				mlflow = newProtocol(t)
				if diagnostics := mlflow.configure(map[string]any{"tracking_uri": "http://127.0.0.1:1", "max_retries": int64(0)}); len(diagnostics) > 0 {
					t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
				}
			}
			plan, diagnostics := mlflow.plan(userType, tc.state, tc.config)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the plan succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			case tc.wantWarning != "":
				wantDiagnostics(t, diagnostics, tc.wantWarning)
			default:
				wantDiagnostics(t, diagnostics)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			noPassword(t, diagnostics)
			if tc.want != nil && plan.state.String() != tc.want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, tc.want)
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces for %v, want %v", plan.replaces, tc.wantReplaces)
			}
			// A plan asks the server what it is, and about a user only what
			// the read before it could not know, or what no read may have
			// preceded: whether a user that the plan deletes is still the
			// account of the state, what goes with it, and who has the name
			// of a replacement.
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// A provider block that waits for values of the same apply has no client
// yet. The plan of a user then asks nobody, and still says what needs no
// server: that a new user needs a password.
func TestUserPlanWhileTheProviderWaits(t *testing.T) {
	tests := []struct {
		name      string
		state     attributes
		config    attributes
		want      attributes
		wantError string
	}{
		{name: "created", config: userConfig(nil), want: userProbe(attributes{"id": unknown{}})},
		{name: "created without a password", config: withoutPasswordConfig(nil), wantError: "A new user needs a password"},
		{
			name: "changed", state: userProbe(nil), config: userConfig(attributes{"is_admin": true}),
			want: userProbe(attributes{"is_admin": true}),
		},
		// Whether the user is the provider's own is left to the apply.
		{name: "destroyed", state: ownUser(nil)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearEnvironment(t)
			mlflow := newProtocol(t)
			if diagnostics := mlflow.configure(map[string]any{"tracking_uri": unknown{}}); len(diagnostics) > 0 {
				t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
			}
			plan, diagnostics := mlflow.plan(userType, tc.state, tc.config)
			if tc.wantError == "" {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the plan succeeded, want an error with %q", tc.wantError)
				}
				wantDiagnostics(t, diagnostics, tc.wantError)
			}
			if tc.want != nil && plan.state.String() != tc.want.String() {
				t.Errorf("the plan =\n  %s\nwant\n  %s", plan.state, tc.want)
			}
		})
	}
}

func TestUserCreate(t *testing.T) {
	created := func(t *testing.T) answer { return ok(recorded(t, "user-create.json")) }
	admin := userConfig(attributes{"is_admin": true})
	const importCommand = "terraform import mlflow_user.<name> probe-user"
	tests := []struct {
		name string
		// workspace is the workspace of the provider block.
		workspace    string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the state is what the server returns", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userCreate, userRead},
		},
		{
			// A user is in no workspace: no request carries the header,
			// whatever workspace the provider works in.
			name: "created by a provider that works in a workspace", workspace: "team-a", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userCreate, userRead},
		},
		{
			// The server ignores the flag in the create, so it is a request
			// of its own, after the user exists.
			name: "an administrator: two requests", config: admin,
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userAdminRoute, emptyObject(t)).on(userGetRoute, userFoundAsAdmin(t))
			},
			wantState: userProbe(attributes{"is_admin": true}), wantRequests: []string{userCreate, userPromote, userRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: admin,
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userAdminRoute, emptyObject(t)).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userCreate, userPromote, userRead},
		},
		{
			// The user exists after the first request, and is in the state
			// whatever becomes of the second.
			name: "an administrator whose second request is refused: in the state, as what it is", config: admin,
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userAdminRoute, refusedToUser(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userCreate, userPromote},
			wantErrors: []string{
				"The user was created and is no administrator yet",
				`The user "probe-user" was created, and the request that makes it an administrator failed`,
				"It is in the Terraform state, as a user who is no administrator.", "tainted",
			},
		},
		{
			// A lost answer is resolved by a read before anything is said.
			name: "an administrator whose second answer was lost, and who is one", config: admin,
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userAdminRoute, badGateway).on(userGetRoute, userFoundAsAdmin(t))
			},
			wantState: userProbe(attributes{"is_admin": true}), wantRequests: []string{userCreate, userPromote, userRead, userRead},
		},
		{
			name: "an administrator whose second answer was lost, and who is none", config: admin,
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userAdminRoute, badGateway).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userCreate, userPromote, userRead},
			wantErrors: []string{
				"The user was created and is no administrator yet", "The user is no administrator: the request was not applied.",
			},
		},
		{
			name: "an administrator whose second answer was lost, and who cannot be read", config: admin,
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userAdminRoute, badGateway).on(userGetRoute, badGateway)
			},
			wantState: userProbe(nil), wantRequests: []string{userCreate, userPromote, userRead},
			wantErrors: []string{
				"The user was created and is no administrator yet",
				"Whether the user is an administrator is not known, because reading it failed too",
			},
		},
		{
			name: "created and not read back: in the state all the same, with what the create answered", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userGetRoute, badGateway)
			},
			wantState: userProbe(nil), wantRequests: []string{userCreate, userRead},
			wantErrors: []string{"The user was created and could not be read", "It is in the Terraform state.", "tainted"},
		},
		{
			// What the requests confirmed, where the read cannot say.
			name: "an administrator that was not read back", config: admin,
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, created(t)).on(userAdminRoute, emptyObject(t)).on(userGetRoute, badGateway)
			},
			wantState: userProbe(attributes{"is_admin": true}), wantRequests: []string{userCreate, userPromote, userRead},
			wantErrors: []string{"The user was created and could not be read"},
		},
		{
			name: "the name is taken: the import command, and nothing taken over", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-already-exists.json")).on(userGetRoute, userFound(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors: []string{
				"The user already exists", `A user named "probe-user" already exists on the server.`,
				"The provider does not take over a user it did not create.", importCommand, "`tofu import`",
				"After an import the user keeps its password for as long as the configuration has no password_wo",
			},
		},
		{
			// The two older tested releases end their sentence with the
			// statement of the database, whose parameters are the hash of
			// the password that was sent. Nothing of it is repeated.
			name: "the name is taken, as SQLite says it on the two older releases", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-already-exists-3.14.0.json")).
					on(userGetRoute, userFound(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"The user already exists", importCommand},
			wantAbsent:   []string{"sqlite3", "users.username", "Error:"},
		},
		{
			name: "the name is taken, as PostgreSQL says it on the two older releases", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-already-exists-postgres-3.15.2.json")).
					on(userGetRoute, userFound(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"The user already exists", importCommand},
			wantAbsent:   []string{"psycopg2", "users_username_key", "DETAIL", "Error:"},
		},
		{
			name: "the name is taken, and nobody has it when asked", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-already-exists-3.14.0.json")).
					on(userGetRoute, userGone(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"Cannot create the user", "has none of that name when it is asked for it", "Apply again."},
			wantAbsent:   []string{"terraform import", "sqlite3"},
		},
		{
			name: "the name is taken, and the read fails", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-already-exists-3.14.0.json")).
					on(userGetRoute, badGateway)
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"Cannot create the user", "The provider then read it, to say how to import it, and that failed"},
			wantAbsent:   []string{"sqlite3"},
		},
		{
			// A write whose fate is not known is resolved, not reported: the
			// name is looked up, and nothing is taken over on a guess.
			name: "the answer was lost, and the user is there", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, badGateway).on(userGetRoute, userFound(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors: []string{
				"The creation of the user was not confirmed", `The server has a user named "probe-user" now.`,
				"takes over nothing on a guess", importCommand,
			},
		},
		{
			name: "the answer was lost, and there is no such user", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, badGateway).on(userGetRoute, userGone(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"Cannot create the user", "so the request was not applied. Apply again."},
			wantAbsent:   []string{"terraform import"},
		},
		{
			name: "the answer was lost, and the read fails too", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, badGateway).on(userGetRoute, badGateway)
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors: []string{
				"Cannot create the user", "to see whether the request was applied, and that failed too",
				"If the user exists, import it before the next apply", importCommand,
			},
		},
		{
			// A success in other words than MLflow's says nothing about what
			// the server did.
			name: "a success without a user", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, ok(`{}`)).on(userGetRoute, userGone(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"Cannot create the user", "so the request was not applied. Apply again."},
		},
		{
			// What PostgreSQL said to a name of 256 characters on the two
			// older tested releases, with the hash in its statement: the
			// words of the database are no part of the error.
			name: "the database refuses the user", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-name-too-long-postgres-3.15.2.json")).
					on(userGetRoute, userGone(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors: []string{
				"Cannot create the user", "The database of the MLflow server refused to store the user.",
				"The server has no user of that name.",
			},
			wantAbsent: []string{"psycopg2", "character varying", "value too long"},
		},
		{
			// MLflow's own sentence, which says what to do.
			name: "the server refuses the password", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-password-too-short.json"))
			},
			wantRequests: []string{userCreate},
			wantErrors:   []string{"Cannot create the user", "Password must be at least 12 characters."},
		},
		{
			// No tested server repeats a password. An error that quotes the
			// request it refuses would put one into a diagnostic, which is
			// printed and logged.
			name: "the server refuses the password and quotes it", config: userConfig(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(userCreateRoute, quotesPassword)
			},
			wantRequests: []string{userCreate},
			wantErrors:   []string{"Cannot create the user", hiddenPassword},
		},
		{
			name: "the answer was lost, with the password in what came instead, and the user is there", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, lostAndQuotesPassword).on(userGetRoute, userFound(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"The creation of the user was not confirmed", hiddenLostPassword, importCommand},
		},
		{
			name: "the answer was lost, with the password in what came instead, and there is no such user", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, lostAndQuotesPassword).on(userGetRoute, userGone(t))
			},
			wantRequests: []string{userCreate, userRead},
			wantErrors:   []string{"Cannot create the user", hiddenLostPassword, "so the request was not applied. Apply again."},
		},
		{
			name: "refused: no administrator any more", config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userCreateRoute, refusedToUser(t))
			},
			wantRequests: []string{userCreate},
			wantErrors: []string{
				"Cannot create the user", "Permission denied",
				"MLflow's basic-auth app lets only an administrator read, create, change or delete users.",
				"Every other user reads itself alone", "The provider's user was an administrator when the provider first asked",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: tc.workspace != ""}
			tc.script(t, server)
			var provider map[string]any
			if tc.workspace != "" {
				provider = map[string]any{"workspace": tc.workspace}
			}
			state, diagnostics := server.configured(provider).apply(userType, nil, tc.config)
			if len(tc.wantErrors) == 0 {
				wantDiagnostics(t, diagnostics)
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the create succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			}
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			noPassword(t, diagnostics)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// What a plan could not know is refused by the apply, before anything is
// sent: a user of the configuration that turns out to be the provider's
// own, a password that turns out to be null or too short, and a provider
// whose block waited for values and whose user is no administrator.
func TestUserApplyRefusesWhatNoPlanKnew(t *testing.T) {
	tests := []struct {
		name     string
		nonAdmin bool
		prior    attributes
		planned  attributes
		// password is the password_wo of the configuration; nil for none.
		password  any
		wantError string
	}{
		{
			name: "a create of the provider's own user", planned: userProbe(attributes{"id": unknown{}, "username": providersUser}),
			password: probePassword, wantError: "The user exists already",
		},
		{
			name: "a create without a password", planned: userProbe(attributes{"id": unknown{}}),
			wantError: "password_wo turned out to be null, and the server is to be sent a password. Nothing was sent",
		},
		{
			name: "a create with a password of eleven characters", planned: userProbe(attributes{"id": unknown{}}), password: "elevenchars",
			wantError: "password_wo turned out to have fewer than 12 characters. Nothing was sent to the server.",
		},
		{
			// Twelve bytes are not twelve characters: the server counts the
			// characters, and so does the apply.
			name: "a create with a password of six characters of two bytes", planned: userProbe(attributes{"id": unknown{}}),
			password: "üüüüüü", wantError: "password_wo turned out to have fewer than 12 characters. Nothing was sent to the server.",
		},
		{
			name: "a create with a NUL character in the name", password: probePassword,
			planned: userProbe(attributes{"id": unknown{}, "username": "probe\x00user"}),
			wantError: "username turned out to have a NUL character in it, which the name of a user of MLflow must not have. " +
				"Nothing was sent to the server.",
		},
		{
			name: "a create with a name of 256 characters", password: probePassword,
			planned:   userProbe(attributes{"id": unknown{}, "username": strings.Repeat("n", 256)}),
			wantError: "username turned out to have 256 characters, and a name has 1 to 255. Nothing was sent to the server.",
		},
		{
			name: "a create by a user who is not an administrator", nonAdmin: true, planned: userProbe(attributes{"id": unknown{}}),
			password: probePassword, wantError: "Users: the provider's user must be an administrator",
		},
		{
			// The two older tested releases would store it.
			name: "a new password of eleven characters", prior: userProbe(nil), planned: userProbe(attributes{"password_wo_version": int64(2)}),
			password: "elevenchars", wantError: "password_wo turned out to have fewer than 12 characters.",
		},
		{
			name: "a new password of six characters of two bytes", prior: userProbe(nil), planned: userProbe(attributes{"password_wo_version": int64(2)}),
			password: "üüüüüü", wantError: "password_wo turned out to have fewer than 12 characters.",
		},
		{
			// And an empty one too.
			name: "a new version without a password", prior: userProbe(nil), planned: userProbe(attributes{"password_wo_version": int64(2)}),
			wantError: "The password is missing",
		},
		{
			name: "a new password for the provider's own user", prior: ownUser(nil), planned: ownUser(attributes{"password_wo_version": int64(1)}),
			password: probePassword, wantError: "The provider cannot change the password of the user it logs in as",
		},
		{
			name: "the provider's own user, no administrator any more", prior: ownUser(nil), planned: ownUser(attributes{"is_admin": false}),
			wantError: "The provider cannot take the administrator rights from the user it logs in as",
		},
		{
			name: "an update by a user who is not an administrator", nonAdmin: true, prior: userProbe(nil),
			planned: userProbe(attributes{"is_admin": true}), password: probePassword,
			wantError: "Users: the provider's user must be an administrator",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, nonAdmin: tc.nonAdmin}
			config := attributes{
				"username": tc.planned["username"], "password_wo": tc.password, "password_wo_version": tc.planned["password_wo_version"],
				"is_admin": tc.planned["is_admin"],
			}
			state, diagnostics := server.configured(nil).applyPlanned(userType, tc.prior, tc.planned, config)
			if !hasError(diagnostics) {
				t.Fatalf("the apply succeeded, want an error with %q", tc.wantError)
			}
			wantDiagnostics(t, diagnostics, tc.wantError)
			for _, secret := range []string{probePassword, "elevenchars", "üüüüüü"} {
				if strings.Contains(texts(diagnostics), secret) {
					t.Errorf("the diagnostics hold a password:\n%s", texts(diagnostics))
				}
			}
			// What was refused is not in the state: it stays the one before.
			if got, want := state.String(), tc.prior.String(); got != want {
				t.Errorf("state =\n  %s\nwant\n  %s", got, want)
			}
			wantRequests(t, server)
		})
	}
}

func TestUserRead(t *testing.T) {
	tests := []struct {
		name      string
		nonAdmin  bool
		workspace string
		state     attributes
		answer    func(t *testing.T) answer
		// wantState is nil when the user leaves the state.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarning  string
	}{
		{
			name: "as it is", state: userProbe(nil), answer: userFound, wantState: userProbe(nil),
			wantRequests: []string{userRead},
		},
		{
			name: "made an administrator behind Terraform's back", state: userProbe(nil), answer: userFoundAsAdmin,
			wantState: userProbe(attributes{"is_admin": true}), wantRequests: []string{userRead},
		},
		{
			// The read that completes an import: the state has the name and
			// nothing else, and gets no version of a password it never sent.
			name: "after an import", state: attributes{"username": probeUser}, answer: userFound,
			wantState: userProbe(attributes{"password_wo_version": nil}), wantRequests: []string{userRead},
		},
		{
			name: "by a provider that works in a workspace", workspace: "team-a", state: userProbe(nil), answer: userFound,
			wantState: userProbe(nil), wantRequests: []string{userRead},
		},
		{
			name: "gone: it leaves the state", state: userProbe(nil), answer: userGone, wantRequests: []string{userRead},
		},
		{
			// An id is the server's, and SQLite gives the one of the newest
			// user away when that user is deleted: then nothing tells the
			// two accounts apart, and this read sees one user.
			name: "deleted and created again under the same id: not to be told apart", state: userProbe(nil), answer: userFound,
			wantState: userProbe(nil), wantRequests: []string{userRead},
		},
		{
			// PostgreSQL gives no id twice. The account of today is another
			// one, with a password this resource never sent.
			name: "deleted and created again under another id: it leaves the state, with a warning", state: userProbe(attributes{"id": int64(7)}),
			answer: userFound, wantRequests: []string{userRead},
			wantWarning: `The server has a user named "probe-user" with the id 2, and the Terraform state has the id 7 for that ` +
				`name: somebody deleted the user and created it again.`,
		},
		{
			// What the app answers a user who is not an administrator for
			// every user but itself, one that does not exist included.
			name: "refused: never gone", state: userProbe(nil), answer: refusedToUser, wantState: userProbe(nil),
			wantRequests: []string{userRead},
			wantErrors: []string{
				"Cannot read the user", "Permission denied", "answers in the same words for a user that does not exist",
			},
		},
		{
			name: "a page instead of an answer: never gone", state: userProbe(nil),
			answer: func(t *testing.T) answer {
				return refusedWith(t, http.StatusNotFound, "missing-route.html")
			},
			wantState: userProbe(nil), wantRequests: []string{userRead}, wantErrors: []string{"Cannot read the user"},
		},
		{
			name: "by a user who is not an administrator: nothing is sent", nonAdmin: true, state: userProbe(nil), answer: userFound,
			wantState: userProbe(nil), wantErrors: []string{"Users: the provider's user must be an administrator"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, auth: true, nonAdmin: tc.nonAdmin, workspaces: tc.workspace != ""}).on(userGetRoute, tc.answer(t))
			var provider map[string]any
			if tc.workspace != "" {
				provider = map[string]any{"workspace": tc.workspace}
			}
			state, diagnostics := server.configured(provider).refresh(userType, tc.state)
			switch {
			case len(tc.wantErrors) > 0:
				if !hasError(diagnostics) {
					t.Fatalf("the read succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			case tc.wantWarning != "":
				wantDiagnostics(t, diagnostics, tc.wantWarning, "The resource leaves the state.",
					"The plan now shows a create, which will find the name taken", "terraform import mlflow_user.<name> probe-user")
				if hasError(diagnostics) {
					t.Errorf("the read failed, want a warning: %s", texts(diagnostics))
				}
			default:
				wantDiagnostics(t, diagnostics)
			}
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestUserUpdate(t *testing.T) {
	rotated := userConfig(attributes{"password_wo_version": int64(2)})
	// A change of everything an update sends.
	both := userConfig(attributes{"is_admin": true, "password_wo_version": int64(2)})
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
			name: "made an administrator", state: userProbe(nil), config: userConfig(attributes{"is_admin": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(userAdminRoute, emptyObject(t)).on(userGetRoute, userFound(t), userFoundAsAdmin(t))
			},
			wantState: userProbe(attributes{"is_admin": true}), wantRequests: []string{userRead, userPromote, userRead},
		},
		{
			// What the server holds after the update, and not what the plan
			// asked for: here a request that the server answered with a
			// success and did not act on.
			name: "every attribute of the state is the server's, and none the plan's", state: userProbe(nil),
			config: userConfig(attributes{"is_admin": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(userAdminRoute, emptyObject(t)).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userPromote, userRead},
		},
		{
			name: "no administrator any more", state: userProbe(attributes{"is_admin": true}), config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userAdminRoute, emptyObject(t)).on(userGetRoute, userFoundAsAdmin(t), userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userDemote, userRead},
		},
		{
			name: "another version: the password is sent", state: userProbe(nil), config: rotated,
			script: func(t *testing.T, server *scripted) {
				server.on(userPasswordRoute, emptyObject(t)).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(attributes{"password_wo_version": int64(2)}), wantRequests: []string{userRead, userNewPassword, userRead},
		},
		{
			// The password of the configuration replaces the one the
			// account had: what the page says an import with one does.
			name: "a password for a user that was imported", state: userProbe(attributes{"password_wo_version": nil}), config: userConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userPasswordRoute, emptyObject(t)).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userNewPassword, userRead},
		},
		{
			// No request names the password of a user that is managed
			// without one.
			name: "a user that was imported is made an administrator: nothing about its password", state: userProbe(attributes{"password_wo_version": nil}),
			config: withoutPasswordConfig(attributes{"is_admin": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(userAdminRoute, emptyObject(t)).on(userGetRoute, userFound(t), userFoundAsAdmin(t))
			},
			wantState:    userProbe(attributes{"password_wo_version": nil, "is_admin": true}),
			wantRequests: []string{userRead, userPromote, userRead},
		},
		{
			name: "the password leaves the configuration: nothing is written", state: userProbe(nil), config: withoutPasswordConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t))
			},
			wantState: userProbe(attributes{"password_wo_version": nil}), wantRequests: []string{userRead, userRead},
		},
		{
			name: "both: the rights first", state: userProbe(nil), config: both,
			script: func(t *testing.T, server *scripted) {
				server.on(userAdminRoute, emptyObject(t)).on(userPasswordRoute, emptyObject(t)).
					on(userGetRoute, userFound(t), userFoundAsAdmin(t))
			},
			wantState:    userProbe(attributes{"is_admin": true, "password_wo_version": int64(2)}),
			wantRequests: []string{userRead, userPromote, userNewPassword, userRead},
		},
		{
			// The state keeps the version from before: the next apply sends
			// the password again.
			name: "the password is refused after the rights were changed", state: userProbe(nil), config: both,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userAdminRoute, emptyObject(t)).
					on(userPasswordRoute, refusedWith(t, http.StatusBadRequest, "user-password-too-short.json"))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userPromote, userNewPassword},
			wantErrors: []string{"Cannot change the user", "Password must be at least 12 characters."},
		},
		{
			// No tested server repeats a password. An error that quotes the
			// request it refuses would put one into a diagnostic.
			name: "the server refuses the password and quotes it", state: userProbe(nil), config: rotated,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userPasswordRoute, quotesPassword)
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userNewPassword},
			wantErrors: []string{"Cannot change the user", hiddenPassword},
		},
		{
			name: "the answer was lost, with the password in what came instead", state: userProbe(nil), config: rotated,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userPasswordRoute, lostAndQuotesPassword)
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userNewPassword},
			wantErrors: []string{"The change of the user was not confirmed", hiddenLostPassword},
		},
		{
			name: "the answer was lost: the state stays", state: userProbe(nil), config: rotated,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userPasswordRoute, badGateway)
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userNewPassword},
			wantErrors: []string{
				"The change of the user was not confirmed", "The Terraform state was not changed. Apply again",
			},
		},
		{
			name: "changed and not read back: the state stays, the version too", state: userProbe(nil), config: rotated,
			script: func(t *testing.T, server *scripted) {
				server.on(userPasswordRoute, emptyObject(t)).on(userGetRoute, userFound(t), badGateway)
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userNewPassword, userRead},
			wantErrors: []string{"The user was changed and could not be read"},
		},
		{
			name: "deleted since the plan: nothing is sent", state: userProbe(nil), config: both,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead},
			wantErrors: []string{
				"Cannot change the user", "The user was deleted on the server since the plan was made. Plan again",
			},
		},
		{
			name: "deleted between the read and the change", state: userProbe(nil), config: userConfig(attributes{"is_admin": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userAdminRoute, userGone(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userPromote},
			wantErrors: []string{
				"Cannot change the user", "The user was deleted on the server since the plan was made. Plan again",
			},
		},
		{
			// PostgreSQL gives no id twice. A plan that was made without a
			// refresh, or before somebody deleted the user and created it
			// again, is about the account of before: the one of today is
			// neither made an administrator nor given the password, and the
			// state does not take its id.
			name: "the name belongs to another account: nothing is sent", state: userProbe(attributes{"id": int64(7)}), config: both,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t))
			},
			wantState: userProbe(attributes{"id": int64(7)}), wantRequests: []string{userRead},
			wantErrors: []string{
				"The user is another account than the one in the state",
				`The server has a user named "probe-user" with the id 2, and the Terraform state has the id 7 for that ` +
					`name: somebody deleted the user and created it again.`,
				"Nothing was changed. Plan again: the resource leaves the state, and the plan shows a create, which will " +
					"find the name taken.",
			},
		},
		{
			// Whose account the name is nobody knows then.
			name: "the user cannot be read: nothing is sent", state: userProbe(nil), config: both,
			script: func(_ *testing.T, server *scripted) {
				server.on(userGetRoute, badGateway)
			},
			wantState: userProbe(nil), wantRequests: []string{userRead},
			wantErrors: []string{
				"Cannot change the user", "The provider reads a user before it changes it, and that failed", "HTTP 502",
				"Nothing was changed.",
			},
		},
		{
			// Also the answer for a user that does not exist, to a user who is
			// no administrator any more: never "the user is gone".
			name: "the read is refused: nothing is sent", state: userProbe(nil), config: both,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, refusedToUser(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead},
			wantErrors: []string{
				"Cannot change the user", "The provider reads a user before it changes it, and that failed",
				"Permission denied", "the app answers in the same words for a user that does not exist",
				"Nothing was changed.",
			},
		},
		{
			name: "refused: no administrator any more", state: userProbe(nil), config: rotated,
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userPasswordRoute, refusedToUser(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userNewPassword},
			wantErrors: []string{"Cannot change the user", "Permission denied"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(userType, tc.state, tc.config)
			if len(tc.wantErrors) == 0 {
				// The warning of the plan about a password that stays is no
				// part of what the apply says.
				if hasError(diagnostics) {
					t.Fatalf("the update failed: %s", texts(diagnostics))
				}
			} else {
				if !hasError(diagnostics) {
					t.Fatalf("the update succeeded, want an error with %q", tc.wantErrors)
				}
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
			}
			noPassword(t, diagnostics)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestUserDelete(t *testing.T) {
	const (
		lost      = "The roles and permissions of the user were deleted with it"
		whatStays = "What the user created stays on the server."
	)
	tests := []struct {
		name string
		// workspaces makes the server one that runs with workspaces.
		workspaces bool
		// nonAdmin makes the provider's user one who is no administrator.
		nonAdmin bool
		state    attributes
		script   func(t *testing.T, server *scripted)
		// wantState is nil when the destroy went through.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantWarnings []string
	}{
		{
			name: "a user that holds nothing: nothing to say", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, noRoles(t)).on(userDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{userRead, userRoles, userDelete},
		},
		{
			// Asked before the delete: the server no longer knows afterwards.
			name: "a user with a role and permissions of its own: the warning says what went", workspaces: true, state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, ok(recorded(t, "user-roles-list.json"))).
					on(userDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{userRead, userRoles, userDelete},
			wantWarnings: []string{
				lost, `The user "probe-user" is deleted, and with it what it held on the server: 1 role ("user" in the workspace ` +
					`"probe-ws"); 2 permissions of its own (MANAGE on the experiment "42" in the workspace "probe-ws", MANAGE on ` +
					`the registered model "probe-model" in the workspace "probe-ws").`,
				whatStays, "an administrator can still change it, and whoever a role lets",
			},
		},
		{
			// A server without workspaces has one, which goes without saying.
			name: "the same on a server without workspaces", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, ok(recorded(t, "user-roles-list.json"))).
					on(userDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{userRead, userRoles, userDelete},
			wantWarnings: []string{
				`1 role ("user"); 2 permissions of its own (MANAGE on the experiment "42", MANAGE on the registered model "probe-model").`,
			},
		},
		{
			// The delete is what the configuration asked for.
			name: "the question fails: deleted all the same, and the warning says that nobody knows", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, badGateway).on(userDeleteRoute, emptyObject(t))
			},
			wantRequests: []string{userRead, userRoles, userDelete},
			wantWarnings: []string{lost, "What those were is not known, because the provider could not ask before the delete", whatStays},
		},
		{
			name: "gone before the destroy: nothing is deleted", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userGone(t))
			},
			wantRequests: []string{userRead},
		},
		{
			name: "gone between the read and the question: nothing is deleted", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, userGone(t))
			},
			wantRequests: []string{userRead, userRoles},
		},
		{
			name: "gone between the question and the delete", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, noRoles(t)).on(userDeleteRoute, userGone(t))
			},
			wantRequests: []string{userRead, userRoles, userDelete},
		},
		{
			// PostgreSQL gives no id twice. Somebody deleted the user and
			// created it again, and a destroy that no refresh came before,
			// or whose plan was made earlier, names the account of today by
			// its name: it is not deleted, with the roles it was given since.
			name: "the name belongs to another account: nothing is deleted", state: userProbe(attributes{"id": int64(7)}),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t))
			},
			wantRequests: []string{userRead},
			wantWarnings: []string{
				"The user was gone already",
				`The server has a user named "probe-user" with the id 2, and the Terraform state has the id 7 for that ` +
					`name: somebody deleted the user and created it again.`,
				"Nothing was deleted: the account of today was not created by this resource, and it keeps what it holds.",
			},
		},
		{
			// Whose account the name is nobody knows then.
			name: "the user cannot be read: nothing is sent", state: userProbe(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(userGetRoute, badGateway)
			},
			wantState: userProbe(nil), wantRequests: []string{userRead},
			wantErrors: []string{
				"Cannot delete the user", "The provider reads a user before it deletes it, and that failed", "HTTP 502",
				"Nothing was deleted.",
			},
		},
		{
			// Also the answer for a user that does not exist, to a user who is
			// no administrator any more: never "the user is gone".
			name: "the read is refused: nothing is sent", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, refusedToUser(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead},
			wantErrors: []string{
				"Cannot delete the user", "The provider reads a user before it deletes it, and that failed",
				"Permission denied", "the app answers in the same words for a user that does not exist",
				"Nothing was deleted.",
			},
		},
		{
			// No diagnostic states what the server was not asked.
			name: "the answer was lost, and the user is gone", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, noRoles(t)).on(userDeleteRoute, badGateway).on(userGetRoute, userFound(t), userGone(t))
			},
			wantRequests: []string{userRead, userRoles, userDelete, userRead},
		},
		{
			name: "the answer was lost, and the user is still there", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, noRoles(t)).on(userDeleteRoute, badGateway).on(userGetRoute, userFound(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userRoles, userDelete, userRead},
			wantErrors: []string{"Cannot delete the user", "The user is still there."},
		},
		{
			name: "the answer was lost, and the read fails too", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userRolesRoute, noRoles(t)).on(userDeleteRoute, badGateway).on(userGetRoute, userFound(t), badGateway)
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userRoles, userDelete, userRead},
			wantErrors: []string{"Cannot delete the user", "Whether the user is deleted is not known, because reading it failed too"},
		},
		{
			name: "refused: no administrator any more", state: userProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(userGetRoute, userFound(t)).on(userRolesRoute, refusedToUser(t)).on(userDeleteRoute, refusedToUser(t))
			},
			wantState: userProbe(nil), wantRequests: []string{userRead, userRoles, userDelete},
			wantErrors: []string{"Cannot delete the user", "Permission denied"},
		},
		{
			name: "by a user who is not an administrator: nothing is sent", nonAdmin: true, state: userProbe(nil),
			script:    func(*testing.T, *scripted) {},
			wantState: userProbe(nil), wantErrors: []string{"Users: the provider's user must be an administrator"},
		},
		{
			// The plan says it too; a destroy that no plan of this provider
			// made gets here.
			name: "the provider's own user: nothing is sent", state: ownUser(nil),
			script:    func(*testing.T, *scripted) {},
			wantState: ownUser(nil),
			wantErrors: []string{
				"The provider cannot delete the user it logs in as", "Nothing was sent to the server.", "`terraform state rm <address>`",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: tc.workspaces, nonAdmin: tc.nonAdmin}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).destroy(userType, tc.state)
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
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestUserImport(t *testing.T) {
	tests := []struct {
		name      string
		id        string
		wantError string // empty: imported under the id
	}{
		{name: "a name", id: "alice"},
		// All of the id is the name: a user is in no workspace, and a name
		// may hold a slash.
		{name: "a slash", id: "team-a/alice"},
		{name: "white space and a colon", id: " data science:alice "},
		// The server compares a name exactly, and so the import takes it.
		{name: "letters in upper case", id: "Alice"},
		{name: "the longest name", id: strings.Repeat("ü", 255)},
		{name: "nothing", id: "", wantError: "got a text of 0 characters, and a name has 1 to 255"},
		{name: "256 characters", id: strings.Repeat("n", 256), wantError: "got a text of 256 characters"},
		{
			name: "a NUL character", id: "ali\x00ce",
			wantError: "got a text with a NUL character in it, which the name of a user of MLflow must not have.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true, workspaces: true}
			state, diagnostics := server.configured(nil).importing(userType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, "Invalid import ID", tc.wantError)
				if state != nil {
					t.Errorf("the import returns the state %s, want none", state)
				}
				return
			}
			wantDiagnostics(t, diagnostics)
			// Nothing but the name: the read that follows has the rest, and
			// no import knows a password.
			want := attributes{"id": nil, "username": tc.id, "password_wo": nil, "password_wo_version": nil, "is_admin": nil}
			if state.String() != want.String() {
				t.Errorf("the import returns\n  %s\nwant\n  %s", state, want)
			}
			if got := server.requests(); len(got) > 0 {
				t.Errorf("the import sent %q, want nothing: the read that follows asks the server", got)
			}
		})
	}
}

// What a destroy says a user held, for the lists a server can give.
func TestHeldByUser(t *testing.T) {
	many := make([]string, 25)
	for i := range many {
		many[i] = fmt.Sprintf(`{"permission":"MANAGE","resource_pattern":"%d","resource_type":"experiment"}`, i)
	}
	tests := []struct {
		name       string
		roles      string
		workspaces bool
		want       []string
		wantAbsent []string
	}{
		{
			name:       "two roles of two workspaces",
			roles:      `[{"id":5,"name":"user","workspace":"team-a"},{"id":9,"name":"readers","workspace":"team-b"}]`,
			workspaces: true, want: []string{`2 roles ("user" in the workspace "team-a", "readers" in the workspace "team-b")`},
			wantAbsent: []string{"of its own"},
		},
		{
			name: "a permission alone",
			roles: `[{"id":6,"name":"__user_2__","workspace":"default","permissions":[` +
				`{"permission":"READ","resource_pattern":"*","resource_type":"gateway_secret"}]}]`,
			want: []string{`on the server: 1 permission of its own (READ on the gateway secret "*")`}, wantAbsent: []string{"role ("},
		},
		{
			// One for everything the user ever created.
			name:  "more permissions than a warning lists",
			roles: `[{"id":6,"name":"__user_2__","workspace":"default","permissions":[` + strings.Join(many, ",") + `]}]`,
			want:  []string{"25 permissions of its own", `MANAGE on the experiment "19", and 5 more)`},
			wantAbsent: []string{
				`"20"`,
			},
		},
		{
			// What the server keeps when the last permission of a user is
			// revoked: nothing goes with it.
			name:       "a role of the server's own that holds nothing",
			roles:      `[{"id":6,"name":"__user_2__","workspace":"default","permissions":[]}]`,
			wantAbsent: []string{"were deleted with it"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, auth: true, workspaces: tc.workspaces}).on(userGetRoute, userFound(t)).
				on(userRolesRoute, ok(`{"roles":`+tc.roles+`}`)).on(userDeleteRoute, emptyObject(t))
			_, diagnostics := server.configured(nil).destroy(userType, userProbe(nil))
			if hasError(diagnostics) {
				t.Fatalf("the destroy failed: %s", texts(diagnostics))
			}
			wantDiagnostics(t, diagnostics, tc.want...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
		})
	}
}

// managedBeforeTheUser is how the warning of a plan that deletes a user goes
// on after what the user holds: Terraform destroys what the configuration
// manages of it first, and what the user created stays.
const managedBeforeTheUser = "\n\nWhat of this the same configuration manages, Terraform destroys before the user, each " +
	"as a resource of its own. Whatever is left then goes with the user, and the server does not say so.\n\nWhat the " +
	"user created stays on the server."

func TestShellWord(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"alice":             "alice",
		"alice@example.com": "alice@example.com",
		"team-a/alice":      "team-a/alice",
		"data science":      "'data science'",
		" ":                 "' '",
		"o'brien":           `'o'\''brien'`,
		"$HOME":             "'$HOME'",
		"a;b":               "'a;b'",
		"*":                 "'*'",
	} {
		if got := shellWord(text); got != want {
			t.Errorf("shellWord(%q) = %s, want %s", text, got, want)
		}
	}
}

// The import command of an error is there to be copied, also for a name
// that a shell would take apart.
func TestUserImportCommandQuotesTheName(t *testing.T) {
	const name = "data science/o'brien"
	server := (&scripted{t: t, auth: true}).
		on(userCreateRoute, refusedWith(t, http.StatusBadRequest, "user-already-exists.json")).
		on(userGetRoute, ok(fmt.Sprintf(`{"user":{"id":3,"is_admin":false,"username":%q}}`, name)))
	_, diagnostics := server.configured(nil).apply(userType, nil, userConfig(attributes{"username": name}))
	wantDiagnostics(t, diagnostics, "The user already exists", `terraform import mlflow_user.<name> 'data science/o'\''brien'`)
}
