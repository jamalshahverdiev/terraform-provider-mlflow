package provider

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

const (
	aliasType = "mlflow_registered_model_alias"

	// What the provider asks about the alias "champion" of the recorded
	// model, which points to version 2 there, and what it writes.
	versionRead    = "model-versions/get?name=probe-model&version=2"
	aliasSet       = `POST registered-models/alias {"alias":"champion","name":"probe-model","version":"2"}`
	aliasRemove    = `DELETE registered-models/alias {"alias":"champion","name":"probe-model"}`
	aliasStateHint = "The alias is kept in the Terraform state."
)

// aliasProbe is the state of the alias "champion" of
// registered-model-get-versions.json.
func aliasProbe(changes attributes) attributes {
	state := attributes{
		"name": probeModel, "alias": "champion", "version": int64(2), "workspace": "default",
		"model_creation_timestamp": probeModelCreated,
	}
	maps.Copy(state, changes)
	return state
}

// withAliases is a read of the model of the recordings with the aliases
// given, as `{"alias":"champion","version":"2"}`, and with three versions.
func withAliases(aliases ...string) answer {
	more := []string{`"latest_versions":[{"name":"probe-model","version":"3","current_stage":"None"}]`}
	if len(aliases) > 0 {
		list := ""
		for i, alias := range aliases {
			if i > 0 {
				list += ","
			}
			list += alias
		}
		more = append(more, `"aliases":[`+list+`]`)
	}
	return ok(modelBody(probeModel, "", probeModelCreated, nil, more...))
}

// ofAnotherModel is a read of a model that took the name of the model of
// the recordings: created at another time, with three versions and the
// alias "champion" for the version given.
func ofAnotherModel(version int) answer {
	return ok(modelBody(probeModel, "", probeModelCreated+5000, nil,
		`"latest_versions":[{"name":"probe-model","version":"3","current_stage":"None"}]`,
		`"aliases":[`+pointsTo("champion", version)+`]`))
}

// replacedWarning is what a read says of an alias whose model is another
// one now.
const replacedWarning = "The registered model of the alias was replaced on the server"

func pointsTo(alias string, version int) string {
	return fmt.Sprintf(`{"alias":%q,"version":"%d"}`, alias, version)
}

func versionFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "model-version-get.json"))
}

func versionNotFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "model-version-not-found.json")}
}

func TestRegisteredModelAliasCreate(t *testing.T) {
	config := attributes{"name": probeModel, "alias": "champion", "version": int64(2)}
	tests := []struct {
		name       string
		workspaces bool
		// provider is the workspace of the provider block.
		provider     string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the model is read first, and the state is what the server holds afterwards",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), withAliases(pointsTo("champion", 2))).
					on(modelAliasRoute, emptyAnswer(t)).on(modelVersionRoute, versionFound(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead, aliasSet, modelRead, versionRead},
		},
		{
			name:       "created in the workspace of the resource, which the state keeps",
			workspaces: true, provider: "elsewhere",
			config: attributes{"name": probeModel, "alias": "champion", "version": int64(2), "workspace": "probe-ws"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), withAliases(pointsTo("champion", 2))).
					on(modelAliasRoute, emptyAnswer(t)).on(modelVersionRoute, versionFound(t))
			},
			wantState: aliasProbe(attributes{"workspace": "probe-ws"}),
			wantRequests: []string{
				modelRead + " [in probe-ws]", aliasSet + " [in probe-ws]", modelRead + " [in probe-ws]", versionRead + " [in probe-ws]",
			},
		},
		{
			// MLflow would move it without a word.
			name: "the alias exists, for another version: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 1))).on(modelVersionRoute, versionFound(t))
			},
			wantRequests: []string{modelRead, "model-versions/get?name=probe-model&version=1"},
			wantErrors: []string{
				"The alias already exists",
				`The registered model "probe-model" already has the alias "champion", which points to version 1.`,
				"does not take over an alias it did not create",
				"terraform import mlflow_registered_model_alias.<name> probe-model/champion\n", tofuNote,
				"An alias moves with its model when the model is renamed.",
			},
		},
		{
			name: "the alias exists, for the same version: nothing is taken over either",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 2))).on(modelVersionRoute, versionFound(t))
			},
			wantRequests: []string{modelRead, versionRead},
			wantErrors:   []string{"The alias already exists", "which points to version 2."},
		},
		{
			name:       "the alias exists, with workspaces: the import ID names the workspace",
			workspaces: true, provider: "team-a",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 1))).on(modelVersionRoute, versionFound(t))
			},
			wantRequests: []string{modelRead + " [in team-a]", "model-versions/get?name=probe-model&version=1 [in team-a]"},
			wantErrors:   []string{"terraform import mlflow_registered_model_alias.<name> team-a/probe-model/champion\n"},
		},
		{
			// The older releases keep an alias whose version was deleted.
			// It reads as gone, so it is not in the way of a create.
			name: "the alias is listed for a version that is gone: it is set like a new one",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 1)), withAliases(pointsTo("champion", 2))).
					on(modelVersionRoute, versionNotFound(t), versionFound(t)).on(modelAliasRoute, emptyAnswer(t))
			},
			wantState: aliasProbe(nil),
			wantRequests: []string{
				modelRead, "model-versions/get?name=probe-model&version=1", aliasSet, modelRead, versionRead,
			},
		},
		{
			name: "the model does not exist: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead},
			wantErrors: []string{
				"The registered model does not exist", `The server has no registered model named "probe-model", so`,
				"name = mlflow_registered_model.<name>.name",
			},
		},
		{
			name: "the name belongs to a prompt: nothing is sent",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-prompt.json")))
			},
			wantRequests: []string{modelRead},
			wantErrors: []string{
				"The name belongs to a prompt",
				`"probe-model" is a prompt, and the alias of a prompt cannot be created as the alias of a registered model.`,
				"This provider manages registered models and leaves prompts alone.",
			},
		},
		{
			// The server answers both in the same words; the read after
			// tells which it is.
			name: "the version does not exist",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases()).
					on(modelAliasRoute, answer{status: 404, body: recorded(t, "registered-model-alias-version-not-found.json")})
			},
			wantRequests: []string{modelRead, aliasSet, modelRead},
			wantErrors: []string{
				"The version does not exist",
				`The alias "champion" cannot point to version 2 of the registered model "probe-model": the model has ` +
					"no such version; its newest is version 3.",
			},
			wantAbsent: []string{"Model Version (name="},
		},
		{
			name: "the version does not exist, and the model has none at all",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).
					on(modelAliasRoute, answer{status: 404, body: recorded(t, "registered-model-alias-version-not-found.json")})
			},
			wantRequests: []string{modelRead, aliasSet, modelRead},
			wantErrors:   []string{"The version does not exist", "the model has no versions at all."},
		},
		{
			name: "the model was deleted between the read and the write",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), modelNotFound(t)).
					on(modelAliasRoute, answer{status: 404, body: recorded(t, "registered-model-alias-model-not-found.json")})
			},
			wantRequests: []string{modelRead, aliasSet, modelRead},
			wantErrors:   []string{"The registered model does not exist"},
			wantAbsent:   []string{"The version does not exist"},
		},
		{
			name: "the server refuses the alias to the provider's user",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases()).on(modelAliasRoute, forbidden(t))
			},
			wantRequests: []string{modelRead, aliasSet},
			wantErrors: []string{
				"Cannot set the alias", "HTTP 403", "The server refuses this to the provider's user.",
				"only the registered models it created or was granted access to",
			},
		},
		{
			name: "the model cannot be read",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, forbidden(t))
			},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the registered model", "HTTP 403"},
		},
		{
			name: "the answer was lost, and the alias is where it was to be",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), withAliases(pointsTo("champion", 2))).
					on(modelAliasRoute, badGateway).on(modelVersionRoute, versionFound(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead, aliasSet, modelRead, versionRead},
		},
		{
			name: "the answer was lost, and the alias is not there",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases()).on(modelAliasRoute, badGateway)
			},
			wantRequests: []string{modelRead, aliasSet, modelRead},
			wantErrors: []string{
				"Cannot set the alias", "HTTP 502",
				`The alias "champion" of the registered model "probe-model" does not point to version 2, so the request ` +
					"was not applied. Apply again.",
			},
		},
		{
			name: "the answer was lost, and the read fails too",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), forbidden(t)).on(modelAliasRoute, badGateway)
			},
			wantRequests: []string{modelRead, aliasSet, modelRead},
			wantErrors:   []string{"Cannot set the alias", "HTTP 502", "and that failed too"},
		},
		{
			// The alias exists. Without it in the state the next apply would
			// be told that its own alias is in the way.
			name: "set, and the read fails: the alias is in the state, as it was sent",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), badGateway).on(modelAliasRoute, emptyAnswer(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead, aliasSet, modelRead},
			wantErrors: []string{
				"The alias was set and could not be read", "HTTP 502",
				`The alias "champion" of the registered model "probe-model" was set to version 2`,
				"It is in the Terraform state as it was sent.", "`terraform untaint` keeps it instead.",
			},
		},
		{
			// Ctrl-C between the write and the read after it.
			name: "set, and the apply is interrupted before the read: the alias is in the state",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), answer{interrupted: true}).on(modelAliasRoute, emptyAnswer(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead, aliasSet, modelRead},
			wantErrors: []string{
				"The alias was set and could not be read", "context canceled", "It is in the Terraform state as it was sent.",
			},
		},
		{
			name:       "set in the workspace of the provider, and the read fails: the state keeps the workspace",
			workspaces: true, provider: "team-a",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), badGateway).on(modelAliasRoute, emptyAnswer(t))
			},
			wantState:    aliasProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{modelRead + " [in team-a]", aliasSet + " [in team-a]", modelRead + " [in team-a]"},
			wantErrors:   []string{"The alias was set and could not be read"},
		},
		{
			name: "set, and the model was deleted and created again at the same moment",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), ofAnotherModel(2)).
					on(modelAliasRoute, emptyAnswer(t)).on(modelVersionRoute, versionFound(t))
			},
			wantRequests: []string{modelRead, aliasSet, modelRead, versionRead},
			wantErrors: []string{
				replacedWarning, "was deleted and another was created under its name",
				"does not take the alias of that model into the state",
			},
		},
		{
			name: "set, and somebody moved it at the same moment",
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(), withAliases(pointsTo("champion", 3))).
					on(modelAliasRoute, emptyAnswer(t)).on(modelVersionRoute, versionFound(t))
			},
			wantRequests: []string{modelRead, aliasSet, modelRead, "model-versions/get?name=probe-model&version=3"},
			wantErrors:   []string{"The alias is not where it was set", "Plan again."},
		},
		{
			name:       "a workspace the server does not have, the resource's",
			workspaces: true,
			config:     attributes{"name": probeModel, "alias": "champion", "version": int64(2), "workspace": "team-a"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{modelRead + " [in team-a]"},
			wantErrors: []string{
				"Cannot read the registered model", "The workspace is the one the workspace attribute of this resource names.",
			},
			wantAbsent: []string{aliasStateHint, "The registered model does not exist"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, interrupt := context.WithCancel(t.Context())
			defer interrupt()
			server := &scripted{t: t, workspaces: tc.workspaces, interrupt: interrupt}
			tc.script(t, server)
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			wanted := tc.config
			if wanted == nil {
				wanted = config
			}
			state, diagnostics := server.configured(settings).applyUntil(ctx, aliasType, nil, wanted)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if got, want := hasError(diagnostics), len(tc.wantErrors) > 0; got != want {
				t.Errorf("the create ended with an error: %t, want %t", got, want)
			}
			// Also after an error: only a write that the server confirmed
			// leaves a state.
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// promptWithAlias scripts a prompt named like the model of the recordings,
// with the alias "champion" for a version that exists.
func promptWithAlias(t *testing.T, server *scripted) {
	t.Helper()
	server.on(modelGetRoute, ok(modelBody(probeModel, "", probeModelCreated, map[string]string{"mlflow.prompt.is_prompt": "true"},
		`"latest_versions":[{"version":"2"}]`, `"aliases":[`+pointsTo("champion", 2)+`]`))).
		on(modelVersionRoute, versionFound(t))
}

func TestRegisteredModelAliasRead(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		script     func(t *testing.T, server *scripted)
		// wantState nil: the resource left the state.
		wantState    attributes
		wantRequests []string
		// wantErrors are errors, after which the state is what it was.
		wantErrors []string
		// wantWarnings come with the state the case wants.
		wantWarnings []string
		wantAbsent   []string
	}{
		{
			name: "as it was: read off the model, never off the route of the alias", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-versions.json"))).on(modelVersionRoute, versionFound(t))
			},
			wantState: aliasProbe(nil), wantRequests: []string{modelRead, versionRead},
		},
		{
			name: "moved on the server", state: aliasProbe(attributes{"version": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-versions.json"))).on(modelVersionRoute, versionFound(t))
			},
			wantState: aliasProbe(nil), wantRequests: []string{modelRead, versionRead},
		},
		{
			name: "the model has no such alias: it leaves the state", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("challenger", 3)))
			},
			wantRequests: []string{modelRead},
		},
		{
			name: "the model does not exist: the alias leaves the state", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead},
		},
		{
			// MLflow 3.14.0 after version 2 was deleted. The newest release
			// removes the alias itself.
			name:  "the alias is listed for a version that is gone: it leaves the state, on every release",
			state: aliasProbe(attributes{"model_creation_timestamp": int64(1797035521526)}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-dangling-alias-3.14.0.json"))).
					on(modelVersionRoute, versionNotFound(t))
			},
			wantRequests: []string{modelRead, versionRead},
		},
		{
			// Deleted, and created again by somebody else, with an alias of
			// the same name: the name finds an alias the provider did not
			// make.
			name:  "a model of the same name with another creation timestamp: the alias leaves the state",
			state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ofAnotherModel(1)).on(modelVersionRoute, versionFound(t))
			},
			wantRequests: []string{modelRead, "model-versions/get?name=probe-model&version=1"},
			wantWarnings: []string{
				replacedWarning,
				`The server holds a registered model named "probe-model" that was created at another time than the model of this alias`,
				"creation_timestamp 1797035286759 on the server, 1797035281759 in the state",
				"does not take over what it did not create", "that create fails and says how to import it",
			},
		},
		{
			name:  "a model of the same name with another creation timestamp and without the alias: a warning too",
			state: aliasProbe(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(modelBody(probeModel, "", probeModelCreated+5000, nil)))
			},
			wantRequests: []string{modelRead},
			wantWarnings: []string{replacedWarning},
		},
		{
			name: "the 404 page of a wrong address is not an alias that is gone", state: aliasProbe(nil),
			script:       func(*testing.T, *scripted) {},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the alias", "HTTP 404, and the body is not an MLflow error"},
		},
		{
			// On a server with workspaces that is also the answer for a
			// model that is gone, to a user who is not an administrator.
			name:  "a refusal to read the model is not an alias that is gone, and says the way out of the state",
			state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, forbidden(t))
			},
			wantRequests: []string{modelRead},
			wantErrors: []string{
				"Cannot read the alias", "HTTP 403", "The server refuses this to the provider's user.",
				"On a server with workspaces it also refuses such a user to read a registered model that no longer exists.",
				"If its registered model is gone, the plans of this resource keep failing with this refusal",
				"`terraform state rm <address>`",
			},
		},
		{
			name: "a refusal to read the version is not an alias that is gone", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-versions.json"))).on(modelVersionRoute, forbidden(t))
			},
			wantRequests: []string{modelRead, versionRead},
			wantErrors:   []string{"Cannot read the alias", "HTTP 403", "The server refuses this to the provider's user."},
		},
		{
			name:       "the workspace of the state does not exist: not an alias that is gone",
			workspaces: true, state: aliasProbe(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{modelRead + " [in team-a]"},
			wantErrors: []string{
				"Cannot read the alias", aliasStateHint, "or its registered model was moved to another one",
			},
		},
		{
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true, state: aliasProbe(attributes{"workspace": "probe-ws"}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-versions.json"))).on(modelVersionRoute, versionFound(t))
			},
			wantState:    aliasProbe(attributes{"workspace": "probe-ws"}),
			wantRequests: []string{modelRead + " [in probe-ws]", versionRead + " [in probe-ws]"},
		},
		{
			name: "an import: the read completes the state", state: attributes{"name": probeModel, "alias": "champion"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-versions.json"))).on(modelVersionRoute, versionFound(t))
			},
			wantState: aliasProbe(nil), wantRequests: []string{modelRead, versionRead},
		},
		{
			name: "an import of the alias of a prompt is refused", state: attributes{"name": probeModel, "alias": "champion"},
			script:       promptWithAlias,
			wantRequests: []string{modelRead, versionRead},
			wantErrors: []string{
				"The name belongs to a prompt", "the alias of a prompt cannot be imported as the alias of a registered model",
			},
		},
		{
			// Somebody set the tag of a prompt on the model since. Reading
			// the alias does no harm, and the resource of the model says
			// what happened.
			name: "an alias in the state whose model became a prompt is read as it is", state: aliasProbe(nil),
			script:    promptWithAlias,
			wantState: aliasProbe(nil), wantRequests: []string{modelRead, versionRead},
		},
		{
			name:       "an import from a workspace the server does not have",
			workspaces: true, state: attributes{"name": probeModel, "alias": "champion", "workspace": "team-a"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{modelRead + " [in team-a]"},
			wantErrors:   []string{"Cannot read the alias", "The workspace is the one the import ID names, in front of the slash."},
			wantAbsent:   []string{aliasStateHint},
		},
		{
			// Nothing is in the state yet that could be taken out of it.
			name: "an import that the server refuses", state: attributes{"name": probeModel, "alias": "champion"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, forbidden(t))
			},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the alias", "The server refuses this to the provider's user."},
			wantAbsent:   []string{"terraform state rm"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			state, diagnostics := server.configured(settings).refresh(aliasType, tc.state)
			wantDiagnostics(t, diagnostics, append(tc.wantErrors, tc.wantWarnings...)...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if got, want := hasError(diagnostics), len(tc.wantErrors) > 0; got != want {
				t.Errorf("the read ended with an error: %t, want %t", got, want)
			}
			if len(tc.wantErrors) == 0 {
				// With an error the framework hands back what it was given.
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// The version is all of an alias that changes in place, and moving the
// alias is the call that created it.
func TestRegisteredModelAliasUpdate(t *testing.T) {
	const move = `POST registered-models/alias {"alias":"champion","name":"probe-model","version":"3"}`
	config := attributes{"name": probeModel, "alias": "champion", "version": int64(3)}
	tests := []struct {
		name         string
		workspaces   bool
		state        attributes
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			// The model is read first: the alias of a model that took the
			// name is not moved.
			name: "moved to another version", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 2)), withAliases(pointsTo("champion", 3))).
					on(modelAliasRoute, emptyAnswer(t)).on(modelVersionRoute, versionFound(t))
			},
			wantState:    aliasProbe(attributes{"version": int64(3)}),
			wantRequests: []string{modelRead, move, modelRead, "model-versions/get?name=probe-model&version=3"},
		},
		{
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true, state: aliasProbe(attributes{"workspace": "probe-ws"}),
			config: attributes{"name": probeModel, "alias": "champion", "version": int64(3), "workspace": "probe-ws"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 2)), withAliases(pointsTo("champion", 3))).
					on(modelAliasRoute, emptyAnswer(t)).on(modelVersionRoute, versionFound(t))
			},
			wantState: aliasProbe(attributes{"version": int64(3), "workspace": "probe-ws"}),
			wantRequests: []string{
				modelRead + " [in probe-ws]", move + " [in probe-ws]", modelRead + " [in probe-ws]",
				"model-versions/get?name=probe-model&version=3 [in probe-ws]",
			},
		},
		{
			name: "the version does not exist: the alias stays where it was", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelAliasRoute, answer{status: 404, body: recorded(t, "registered-model-alias-version-not-found.json")}).
					on(modelGetRoute, ok(modelBody(probeModel, "", probeModelCreated, nil,
						`"latest_versions":[{"version":"2"}]`, `"aliases":[`+pointsTo("champion", 2)+`]`))).
					on(modelVersionRoute, versionFound(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead, move, modelRead, versionRead},
			wantErrors: []string{
				"The version does not exist", "cannot point to version 3", "the model has no such version; its newest is version 2.",
			},
		},
		{
			name: "the model is gone: nothing is sent", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead},
			wantErrors:   []string{"The registered model does not exist"},
		},
		{
			name: "the model went away between the read and the write", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 2)), modelNotFound(t)).
					on(modelAliasRoute, answer{status: 404, body: recorded(t, "registered-model-alias-model-not-found.json")})
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead, move, modelRead},
			wantErrors:   []string{"The registered model does not exist"},
		},
		{
			// Deleted, and created again by somebody else with an alias of
			// the same name: that alias is not this resource's to move.
			name: "the name belongs to another model now: its alias is not moved", state: aliasProbe(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(modelGetRoute, ofAnotherModel(1))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead},
			wantErrors: []string{
				replacedWarning, "creation_timestamp 1797035286759 on the server, 1797035281759 in the state",
				"Nothing was changed. Plan again: the alias will be planned to be created.",
			},
		},
		{
			name: "the model cannot be read: nothing is sent", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, forbidden(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the alias", "HTTP 403", "`terraform state rm <address>`"},
		},
		{
			name: "the server refuses the move to the provider's user", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 2))).on(modelAliasRoute, forbidden(t))
			},
			wantState:    aliasProbe(nil),
			wantRequests: []string{modelRead, move},
			wantErrors:   []string{"Cannot set the alias", "The server refuses this to the provider's user."},
		},
		{
			// The server confirmed the move, so the state says where the
			// alias points, whatever became of the read.
			name: "moved, and the read fails: the state has the version that was sent", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("champion", 2)), badGateway).on(modelAliasRoute, emptyAnswer(t))
			},
			wantState:    aliasProbe(attributes{"version": int64(3)}),
			wantRequests: []string{modelRead, move, modelRead},
			wantErrors: []string{
				"The alias was set and could not be read", "HTTP 502", "It is in the Terraform state as it was sent.",
			},
			// Nothing was created, so nothing is tainted.
			wantAbsent: []string{"terraform untaint"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			wanted := tc.config
			if wanted == nil {
				wanted = config
			}
			state, diagnostics := server.configured(settings).apply(aliasType, tc.state, wanted)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRegisteredModelAliasDelete(t *testing.T) {
	// The model of the state, with the alias of the state.
	listed := withAliases(pointsTo("champion", 2))
	tests := []struct {
		name         string
		workspaces   bool
		state        attributes
		script       func(t *testing.T, server *scripted)
		kept         bool
		wantRequests []string
		wantErrors   []string
	}{
		{
			// The model is read first: an alias of the same name on a model
			// that took the name is not deleted.
			name: "read, and deleted with its names in a JSON body", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, listed).on(modelAliasDeleteRoute, emptyAnswer(t))
			},
			wantRequests: []string{modelRead, aliasRemove},
		},
		{
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true, state: aliasProbe(attributes{"workspace": "probe-ws"}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, listed).on(modelAliasDeleteRoute, emptyAnswer(t))
			},
			wantRequests: []string{modelRead + " [in probe-ws]", aliasRemove + " [in probe-ws]"},
		},
		{
			// What the alias of a model is after the model was renamed:
			// the alias went with it.
			name: "the model does not exist: nothing is sent", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead},
		},
		{
			name: "the model has no such alias: nothing is sent", state: aliasProbe(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(modelGetRoute, withAliases(pointsTo("challenger", 3)))
			},
			wantRequests: []string{modelRead},
		},
		{
			// Deleted, and created again by somebody else with an alias of
			// the same name: the alias the destroy was asked for is gone
			// with its model, and this one is somebody else's.
			name: "the name belongs to another model now: its alias is not deleted", state: aliasProbe(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(modelGetRoute, ofAnotherModel(2))
			},
			wantRequests: []string{modelRead},
		},
		{
			// Listed and pointing at nothing, it is still there to delete.
			name: "the alias is listed for a version that is gone: it is deleted", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, listed).on(modelVersionRoute, versionNotFound(t)).on(modelAliasDeleteRoute, emptyAnswer(t))
			},
			wantRequests: []string{modelRead, aliasRemove},
		},
		{
			name: "the model went away between the read and the delete", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, listed).on(modelAliasDeleteRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead, aliasRemove},
		},
		{
			// The basic-auth app answers a user who is not an administrator
			// in the same words for the model of somebody else and for a
			// model that does not exist.
			name: "refused, and the model does not exist any more: the alias is gone with it", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelAliasDeleteRoute, forbidden(t)).on(modelGetRoute, listed, modelNotFound(t))
			},
			wantRequests: []string{modelRead, aliasRemove, modelRead},
		},
		{
			name: "refused, and the model has no such alias any more", state: aliasProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelAliasDeleteRoute, forbidden(t)).on(modelGetRoute, listed, withAliases())
			},
			wantRequests: []string{modelRead, aliasRemove, modelRead},
		},
		{
			name: "refused, and the alias is there: the user may not change the model", state: aliasProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelAliasDeleteRoute, forbidden(t)).on(modelGetRoute, listed)
			},
			wantRequests: []string{modelRead, aliasRemove, modelRead},
			wantErrors: []string{
				"Cannot delete the alias", "HTTP 403", "The server refuses this to the provider's user.",
				"only the registered models it created or was granted access to",
			},
		},
		{
			name: "refused, and the read fails too", state: aliasProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelAliasDeleteRoute, forbidden(t)).on(modelGetRoute, listed, forbidden(t))
			},
			wantRequests: []string{modelRead, aliasRemove, modelRead},
			wantErrors:   []string{"Cannot delete the alias", "HTTP 403"},
		},
		{
			name: "the answer was lost, and the alias is gone", state: aliasProbe(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(modelAliasDeleteRoute, badGateway).on(modelGetRoute, listed, withAliases())
			},
			wantRequests: []string{modelRead, aliasRemove, modelRead},
		},
		{
			name: "the answer was lost, and the alias is still there", state: aliasProbe(nil), kept: true,
			script: func(_ *testing.T, server *scripted) {
				server.on(modelAliasDeleteRoute, badGateway).on(modelGetRoute, listed)
			},
			wantRequests: []string{modelRead, aliasRemove, modelRead},
			wantErrors:   []string{"Cannot delete the alias", "HTTP 502", "the server may have applied the request all the same"},
		},
		{
			name: "the 404 page of a wrong address is not a model that is gone", state: aliasProbe(nil), kept: true,
			script:       func(*testing.T, *scripted) {},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the alias", "HTTP 404, and the body is not an MLflow error"},
		},
		{
			// On a server with workspaces that is also the answer for a
			// model that is gone, to a user who is not an administrator.
			name:  "the model cannot be read: nothing is sent, and the error says the way out of the state",
			state: aliasProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, forbidden(t))
			},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the alias", "HTTP 403", "`terraform state rm <address>`"},
		},
		{
			name:       "the workspace of the state does not exist: not an alias that is gone",
			workspaces: true, state: aliasProbe(attributes{"workspace": "team-a"}), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{modelRead + " [in team-a]"},
			wantErrors:   []string{"Cannot read the alias", aliasStateHint},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			state, diagnostics := server.configured(settings).destroy(aliasType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			if got, want := hasError(diagnostics), len(tc.wantErrors) > 0; got != want {
				t.Errorf("the destroy ended with an error: %t, want %t", got, want)
			}
			if (state != nil) != tc.kept {
				t.Errorf("the alias is in the state after the destroy: %t, want %t", state != nil, tc.kept)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRegisteredModelAliasImport(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		id         string
		wantState  attributes
		wantError  string
	}{
		{
			name: "a model and an alias", id: "fraud-detection/champion",
			wantState: attributes{"name": "fraud-detection", "alias": "champion"},
		},
		{
			name: "a model and an alias on a server with workspaces", workspaces: true, id: "fraud-detection/champion",
			wantState: attributes{"name": "fraud-detection", "alias": "champion"},
		},
		{
			// A workspace called like a model changes nothing: the number
			// of parts says which form it is.
			name: "a workspace, a model and an alias", workspaces: true, id: "champion/fraud-detection/champion",
			wantState: attributes{"name": "fraud-detection", "alias": "champion", "workspace": "champion"},
		},
		{
			name: "a workspace on a server without workspaces", id: "team-a/fraud-detection/champion",
			wantError: `The import ID "team-a/fraud-detection/champion" names the workspace "team-a", and the MLflow ` +
				"server at",
		},
		{name: "nothing", id: "", wantError: "Expected <name>/<alias>, the name of the registered model and the alias"},
		{name: "only a model", id: "fraud-detection", wantError: `got "fraud-detection"`},
		{name: "a model and no alias", id: "fraud-detection/", wantError: `got "fraud-detection/"`},
		{name: "an alias and no model", id: "/champion", wantError: `got "/champion"`},
		{name: "no workspace in front", workspaces: true, id: "/fraud-detection/champion", wantError: `got "/fraud-detection/champion"`},
		{name: "one part too many", workspaces: true, id: "a/b/c/d", wantError: `got "a/b/c/d"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(aliasType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			want := attributes{"name": nil, "alias": nil, "version": nil, "workspace": nil, "model_creation_timestamp": nil}
			maps.Copy(want, tc.wantState)
			wantState(t, state, want)
			// The alias itself is read by the refresh that follows.
			wantRequests(t, server)
		})
	}
}

// What the plan of a registered model and of an alias settles: the
// workspace, which on a server with workspaces is known before the apply,
// what is a replacement and what is not, and what a server refuses. The
// logic is the one the experiment plans with; these are the cases that
// are the registry's own.
func TestRegistryPlans(t *testing.T) {
	probeTags := map[string]string{"empty": "", "team": "a"}
	modelConfig := attributes{"name": probeModel, "description": probeModelDescription, "tags": probeTags}
	aliasConfig := attributes{"name": probeModel, "alias": "champion", "version": int64(2)}
	tests := []struct {
		name       string
		typeName   string
		workspaces bool
		// provider is the workspace of the provider block.
		provider string
		state    attributes
		config   attributes
		// missing is a workspace the server does not have.
		missing bool
		// want are the planned values the case is about.
		want         attributes
		wantReplaces []string
		// wantRequests is what the plan asks beyond what the server is.
		wantRequests []string
		wantError    string
	}{
		{
			name: "a model, created without workspaces: what the server will say is not known yet", typeName: modelType,
			config: attributes{"name": probeModel},
			want: attributes{
				"workspace": unknown{}, "creation_timestamp": unknown{}, "force_destroy": false, "description": nil, "tags": nil,
			},
		},
		{
			name: "a model, created with workspaces and none named anywhere: the default workspace", typeName: modelType,
			workspaces: true, config: attributes{"name": probeModel}, want: attributes{"workspace": "default"},
		},
		{
			name: "a model, created in the provider's workspace", typeName: modelType, workspaces: true, provider: "team-a",
			config: attributes{"name": probeModel}, want: attributes{"workspace": "team-a"},
		},
		{
			name: "a model: nothing to do", typeName: modelType, state: modelProbe(nil), config: modelConfig,
			want: modelProbe(nil),
		},
		{
			// A replacement would remove every version of the model.
			name:     "a model: a new name is an update in place, and what tells the model apart stays known",
			typeName: modelType, state: modelProbe(nil),
			config: attributes{"name": "renamed", "description": probeModelDescription, "tags": probeTags},
			want:   modelProbe(attributes{"name": "renamed"}),
		},
		{
			name: "a model: the description leaves the configuration, and the plan", typeName: modelType,
			state: modelProbe(nil), config: attributes{"name": probeModel, "tags": probeTags},
			want: modelProbe(attributes{"description": nil}),
		},
		{
			name:     "a model: the provider was pointed at another workspace: a replacement, not a search over there",
			typeName: modelType, workspaces: true, provider: "team-b",
			state: modelProbe(attributes{"workspace": "team-a"}), config: modelConfig,
			want:         attributes{"workspace": "team-b"},
			wantReplaces: []string{`AttributeName("workspace")`},
			wantRequests: []string{"/version [in team-b]"},
		},
		{
			name: "a model: the provider was pointed at a workspace the server does not have: no plan", typeName: modelType,
			workspaces: true, provider: "team-a", missing: true,
			state: modelProbe(attributes{"workspace": "probe-ws"}), config: modelConfig,
			wantRequests: []string{"/version [in team-a]"},
			wantError:    `The provider is configured for the workspace "team-a", which the MLflow server at`,
		},
		{
			name: "a model: the resource names another workspace: a replacement", typeName: modelType, workspaces: true,
			state:        modelProbe(attributes{"workspace": "team-a"}),
			config:       attributes{"name": probeModel, "workspace": "team-b"},
			want:         attributes{"workspace": "team-b"},
			wantReplaces: []string{`AttributeName("workspace")`},
		},
		{
			name: "a model: a workspace for a server without workspaces", typeName: modelType,
			config:    attributes{"name": probeModel, "workspace": "team-a"},
			wantError: `workspace is set to "team-a", and the MLflow server at`,
		},
		{
			name: "an alias, created without workspaces", typeName: aliasType, config: aliasConfig,
			want: attributes{
				"name": probeModel, "alias": "champion", "version": int64(2), "workspace": unknown{},
				"model_creation_timestamp": unknown{},
			},
		},
		{
			name: "an alias, created in the provider's workspace", typeName: aliasType, workspaces: true, provider: "team-a",
			config: aliasConfig, want: attributes{"workspace": "team-a"},
		},
		{
			name: "an alias: nothing to do", typeName: aliasType, state: aliasProbe(nil), config: aliasConfig,
			want: aliasProbe(nil),
		},
		{
			name: "an alias: another version is an update in place", typeName: aliasType, state: aliasProbe(nil),
			config: attributes{"name": probeModel, "alias": "champion", "version": int64(3)},
			want:   aliasProbe(attributes{"version": int64(3)}),
		},
		{
			name: "an alias: another alias is a replacement", typeName: aliasType, state: aliasProbe(nil),
			config:       attributes{"name": probeModel, "alias": "challenger", "version": int64(2)},
			want:         attributes{"alias": "challenger"},
			wantReplaces: []string{`AttributeName("alias")`},
		},
		{
			// Also when it is the model itself that was renamed: the alias
			// cannot tell.
			name: "an alias: another model is a replacement", typeName: aliasType, state: aliasProbe(nil),
			config:       attributes{"name": "renamed", "alias": "champion", "version": int64(2)},
			want:         attributes{"name": "renamed"},
			wantReplaces: []string{`AttributeName("name")`},
		},
		{
			name: "an alias: the provider was pointed at another workspace: a replacement", typeName: aliasType,
			workspaces: true, provider: "team-b",
			state: aliasProbe(attributes{"workspace": "team-a"}), config: aliasConfig,
			want:         attributes{"workspace": "team-b"},
			wantReplaces: []string{`AttributeName("workspace")`},
			wantRequests: []string{"/version [in team-b]"},
		},
		{
			name: "an alias: the provider was pointed at a workspace the server does not have: no plan", typeName: aliasType,
			workspaces: true, provider: "team-a", missing: true,
			state: aliasProbe(attributes{"workspace": "probe-ws"}), config: aliasConfig,
			wantRequests: []string{"/version [in team-a]"},
			wantError:    `This alias lives in the workspace "probe-ws" and names none in its configuration`,
		},
		{
			name: "an alias: a workspace for a server without workspaces", typeName: aliasType,
			config:    attributes{"name": probeModel, "alias": "champion", "version": int64(2), "workspace": "team-a"},
			wantError: `workspace is set to "team-a", and the MLflow server at`,
		},
		{
			// What such a server reports and the state holds: the value of
			// workspace = mlflow_registered_model.<name>.workspace, and what
			// `terraform plan -generate-config-out` writes.
			name: "a model: the default workspace named for a server without workspaces: nothing to do", typeName: modelType,
			state:  modelProbe(nil),
			config: attributes{"name": probeModel, "description": probeModelDescription, "tags": probeTags, "workspace": "default"},
			want:   modelProbe(nil),
		},
		{
			name: "a model, created with the default workspace named for a server without workspaces", typeName: modelType,
			config: attributes{"name": probeModel, "workspace": "default"}, want: attributes{"workspace": "default"},
		},
		{
			name: "an alias: the default workspace named for a server without workspaces: nothing to do", typeName: aliasType,
			state:  aliasProbe(nil),
			config: attributes{"name": probeModel, "alias": "champion", "version": int64(2), "workspace": "default"},
			want:   aliasProbe(nil),
		},
		{
			name: "an alias, created with the default workspace named for a server without workspaces", typeName: aliasType,
			config: attributes{"name": probeModel, "alias": "champion", "version": int64(2), "workspace": "default"},
			want:   attributes{"workspace": "default"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			if tc.missing {
				server.on(versionRoute, answer{status: http.StatusNotFound, body: recorded(t, "workspace-not-found.json")})
			}
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			plan, diagnostics := server.configured(settings).plan(tc.typeName, tc.state, tc.config)
			// A plan asks what the server is, and nothing of the object.
			wantRequests(t, server, tc.wantRequests...)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			for name, want := range tc.want {
				if got := plan.state[name]; fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
					t.Errorf("planned %s = %#v, want %#v", name, got, want)
				}
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces because of %v, want %v", plan.replaces, tc.wantReplaces)
			}
		})
	}
}

// The plan of a destroy has nothing to settle, and asks nothing; and a
// server that does not answer may be one that the apply itself starts, so
// an object that is yet to be created is planned without it, with a
// warning that names it.
func TestRegistryPlansWithoutAServer(t *testing.T) {
	kinds := []struct {
		typeName, noun string
		state, config  attributes
	}{
		{modelType, "registered model", modelProbe(nil), attributes{"name": probeModel}},
		{aliasType, "alias", aliasProbe(nil), attributes{"name": probeModel, "alias": "champion", "version": int64(2)}},
		{webhookType, "webhook", webhookProbe(nil), webhookConfig(nil)},
	}
	for _, kind := range kinds {
		t.Run(kind.typeName+": a destroy", func(t *testing.T) {
			server := &scripted{t: t, workspaces: true, version: "3.13.0"}
			plan, diagnostics := server.configured(map[string]any{"workspace": "elsewhere"}).plan(kind.typeName, kind.state, nil)
			wantDiagnostics(t, diagnostics)
			if plan.state != nil || len(plan.replaces) > 0 {
				t.Errorf("the plan of a destroy is %s, replacing because of %v; want no object", plan.state, plan.replaces)
			}
			wantRequests(t, server)
		})
		t.Run(kind.typeName+": nothing listens", func(t *testing.T) {
			clearEnvironment(t)
			mlflow := newProtocol(t)
			settings := map[string]any{"tracking_uri": "http://127.0.0.1:1", "max_retries": int64(0)}
			if diagnostics := mlflow.configure(settings); len(diagnostics) > 0 {
				t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
			}
			plan, diagnostics := mlflow.plan(kind.typeName, nil, kind.config)
			wantDiagnostics(t, diagnostics, "The MLflow server does not answer yet: GET /version: no answer",
				"the workspace of the "+kind.noun+" is known after the apply",
				"reported when the "+kind.noun+" is created")
			if hasError(diagnostics) {
				t.Errorf("the plan of a new %s failed without a server: %s", kind.noun, texts(diagnostics))
			}
			if got := plan.state["workspace"]; got != (unknown{}) {
				t.Errorf("planned workspace = %#v, want it left open", got)
			}
			// In the state, it needs its server.
			_, diagnostics = mlflow.plan(kind.typeName, kind.state, kind.config)
			wantDiagnostics(t, diagnostics, "Cannot identify the MLflow server: GET /version: no answer from the MLflow server")
		})
		t.Run(kind.typeName+": a provider that is not configured yet", func(t *testing.T) {
			clearEnvironment(t)
			mlflow := newProtocol(t)
			if diagnostics := mlflow.configure(map[string]any{"tracking_uri": unknown{}}); len(diagnostics) > 0 {
				t.Fatalf("ConfigureProvider: %s", texts(diagnostics))
			}
			plan, diagnostics := mlflow.plan(kind.typeName, nil, kind.config)
			wantDiagnostics(t, diagnostics)
			if got := plan.state["workspace"]; got != (unknown{}) {
				t.Errorf("planned workspace = %#v, want it left open", got)
			}
		})
	}
}

// Every operation asks first what the server is, and stops there. The
// registry needs a database behind the server, which the capability table
// says and a file store does not have.
func TestRegistryStopsAtAServerItCannotUse(t *testing.T) {
	const tooOld = "runs MLflow 3.13.0, which is older than 3.14.0"
	operations := map[string]func(mlflow *protocol) []*tfprotov6.Diagnostic{
		"model: plan": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.plan(modelType, nil, attributes{"name": probeModel})
			return diagnostics
		},
		"model: read": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.refresh(modelType, modelProbe(nil))
			return diagnostics
		},
		"model: destroy": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.destroy(modelType, modelProbe(nil))
			return diagnostics
		},
		"model: import with a workspace": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.importing(modelType, "team-a/probe-model")
			return diagnostics
		},
		"alias: plan": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.plan(aliasType, nil, attributes{"name": probeModel, "alias": "champion", "version": int64(2)})
			return diagnostics
		},
		"alias: read": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.refresh(aliasType, aliasProbe(nil))
			return diagnostics
		},
		"alias: destroy": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.destroy(aliasType, aliasProbe(nil))
			return diagnostics
		},
		"alias: import with a workspace": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.importing(aliasType, "team-a/probe-model/champion")
			return diagnostics
		},
		"data source": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.data(modelType, attributes{"name": probeModel})
			return diagnostics
		},
	}
	for name, operation := range operations {
		t.Run(name+", a server that is too old", func(t *testing.T) {
			server := &scripted{t: t, version: "3.13.0"}
			wantDiagnostics(t, operation(server.configured(nil)), "Cannot identify the MLflow server", tooOld)
			wantRequests(t, server)
		})
		t.Run(name+", a server on a file store", func(t *testing.T) {
			server := &scripted{t: t, storeType: "FileStore"}
			wantDiagnostics(t, operation(server.configured(nil)), "The MLflow server does not support this",
				"Registered models and aliases: a database as the backend store is needed; this server reports FileStore")
			wantRequests(t, server)
		})
	}
}

func TestRegisteredModelDataSourceRead(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		// provider is the workspace of the provider block.
		provider     string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name:   "with nothing but its name: nulls and empty maps, not empty strings and zeros",
			config: attributes{"name": "probe-plain"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-minimal.json")))
			},
			wantState: attributes{
				"name": "probe-plain", "workspace": "default", "description": nil, "tags": map[string]string{},
				"aliases": map[string]int64{}, "latest_version": nil,
				"creation_timestamp": int64(1797035281782), "last_updated_timestamp": int64(1797035281782),
			},
			wantRequests: []string{"registered-models/get?name=probe-plain"},
		},
		{
			// One question for each alias, in their order: whether the
			// version it points to is there.
			name: "with versions and aliases", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-versions.json"))).on(modelVersionRoute, versionFound(t))
			},
			wantState: attributes{
				"name": probeModel, "workspace": "default", "description": probeModelDescription,
				"tags":    map[string]string{"empty": "", "team": "a"},
				"aliases": map[string]int64{"challenger": 3, "champion": 2}, "latest_version": int64(3),
				"creation_timestamp": probeModelCreated, "last_updated_timestamp": int64(1797035282270),
			},
			wantRequests: []string{modelRead, "model-versions/get?name=probe-model&version=3", versionRead},
		},
		{
			// latest_versions lists the newest version of each stage; the
			// highest of them is the latest of the model.
			name: "with versions in three stages", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-stages.json"))).on(modelVersionRoute, versionFound(t))
			},
			wantState: attributes{
				"name": probeModel, "workspace": "default", "description": probeModelDescription,
				"tags":    map[string]string{"empty": "", "team": "a"},
				"aliases": map[string]int64{"challenger": 3, "champion": 2}, "latest_version": int64(3),
				"creation_timestamp": probeModelCreated, "last_updated_timestamp": int64(1797035313193),
			},
			wantRequests: []string{modelRead, "model-versions/get?name=probe-model&version=3", versionRead},
		},
		{
			// MLflow 3.14.0 after version 2 was deleted.
			name: "an alias whose version is gone is left out, on every release", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-dangling-alias-3.14.0.json"))).
					on(modelVersionRoute, versionFound(t), versionNotFound(t))
			},
			wantState: attributes{
				"name": probeModel, "workspace": "default", "description": probeModelDescription,
				"tags":    map[string]string{"empty": "", "team": "a"},
				"aliases": map[string]int64{"challenger": 3}, "latest_version": int64(3),
				"creation_timestamp": int64(1797035521526), "last_updated_timestamp": int64(1797035522135),
			},
			wantRequests: []string{modelRead, "model-versions/get?name=probe-model&version=3", versionRead},
		},
		{
			name: "a prompt is returned as what it is, with its tag", config: attributes{"name": "probe-prompt"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-prompt.json")))
			},
			wantState: attributes{
				"name": "probe-prompt", "workspace": "default", "description": nil,
				"tags":    map[string]string{"mlflow.prompt.is_prompt": "true"},
				"aliases": map[string]int64{}, "latest_version": nil,
				"creation_timestamp": int64(1797035313376), "last_updated_timestamp": int64(1797035313376),
			},
			wantRequests: []string{"registered-models/get?name=probe-prompt"},
		},
		{
			name: "in the workspace of the data source", workspaces: true, provider: "elsewhere",
			config: attributes{"name": "probe-plain", "workspace": "probe-ws"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-minimal.json")))
			},
			wantState: attributes{
				"name": "probe-plain", "workspace": "probe-ws", "description": nil, "tags": map[string]string{},
				"aliases": map[string]int64{}, "latest_version": nil,
				"creation_timestamp": int64(1797035281782), "last_updated_timestamp": int64(1797035281782),
			},
			wantRequests: []string{"registered-models/get?name=probe-plain [in probe-ws]"},
		},
		{
			name: "in the workspace of the provider", workspaces: true, provider: "team-a",
			config: attributes{"name": "probe-plain"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-minimal.json")))
			},
			wantState: attributes{
				"name": "probe-plain", "workspace": "team-a", "description": nil, "tags": map[string]string{},
				"aliases": map[string]int64{}, "latest_version": nil,
				"creation_timestamp": int64(1797035281782), "last_updated_timestamp": int64(1797035281782),
			},
			wantRequests: []string{"registered-models/get?name=probe-plain [in team-a]"},
		},
		{
			name: "no such model", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"No such registered model", `has no registered model named "probe-model".`},
			wantAbsent:   []string{"in the workspace"},
		},
		{
			name: "no such model in the workspace", workspaces: true, provider: "team-a", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead + " [in team-a]"},
			wantErrors:   []string{`has no registered model named "probe-model" in the workspace "team-a".`},
		},
		{
			name: "a workspace the server does not have", workspaces: true,
			config: attributes{"name": probeModel, "workspace": "team-a"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{modelRead + " [in team-a]"},
			wantErrors: []string{
				"Cannot read the registered model", "The workspace is the one the workspace attribute of this data source names.",
			},
			wantAbsent: []string{"No such registered model"},
		},
		{
			name:       "a workspace for a server without workspaces: nothing is asked",
			config:     attributes{"name": probeModel, "workspace": "team-a"},
			script:     func(*testing.T, *scripted) {},
			wantErrors: []string{"The server runs without workspaces", `workspace is set to "team-a"`},
		},
		{
			// What workspace = mlflow_registered_model.<name>.workspace is
			// on such a server.
			name:   "the default workspace named for a server without workspaces",
			config: attributes{"name": "probe-plain", "workspace": "default"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-minimal.json")))
			},
			wantState: attributes{
				"name": "probe-plain", "workspace": "default", "description": nil, "tags": map[string]string{},
				"aliases": map[string]int64{}, "latest_version": nil,
				"creation_timestamp": int64(1797035281782), "last_updated_timestamp": int64(1797035281782),
			},
			wantRequests: []string{"registered-models/get?name=probe-plain"},
		},
		{
			name: "the 404 page of a wrong address is not a model that is missing", config: attributes{"name": probeModel},
			script:       func(*testing.T, *scripted) {},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the registered model", "HTTP 404, and the body is not an MLflow error"},
			wantAbsent:   []string{"No such registered model"},
		},
		{
			name: "the version of an alias cannot be read", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-versions.json"))).on(modelVersionRoute, forbidden(t))
			},
			wantRequests: []string{modelRead, "model-versions/get?name=probe-model&version=3"},
			wantErrors:   []string{"Cannot read the versions the aliases point to", "HTTP 403"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			state, diagnostics := server.configured(settings).data(modelType, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if len(tc.wantErrors) == 0 {
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}
