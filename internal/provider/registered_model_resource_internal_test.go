package provider

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const (
	modelType = "mlflow_registered_model"

	modelCreateRoute      = "POST /api/2.0/mlflow/registered-models/create"
	modelGetRoute         = "GET /api/2.0/mlflow/registered-models/get"
	modelUpdateRoute      = "PATCH /api/2.0/mlflow/registered-models/update"
	modelRenameRoute      = "POST /api/2.0/mlflow/registered-models/rename"
	modelDeleteRoute      = "DELETE /api/2.0/mlflow/registered-models/delete"
	modelSetTagRoute      = "POST /api/2.0/mlflow/registered-models/set-tag"
	modelDeleteTagRoute   = "DELETE /api/2.0/mlflow/registered-models/delete-tag"
	modelAliasRoute       = "POST /api/2.0/mlflow/registered-models/alias"
	modelAliasDeleteRoute = "DELETE /api/2.0/mlflow/registered-models/alias"
	modelVersionRoute     = "GET /api/2.0/mlflow/model-versions/get"
)

// The registered model of the recorded answers, as the state holds it.
const (
	probeModel            = "probe-model"
	probeModelDescription = "A model for the probes."
	probeModelCreated     = int64(1797035281759)
	modelRead             = "registered-models/get?name=probe-model"
	modelStateHint        = "The registered model is kept in the Terraform state."
)

// modelProbe is the state of the model of registered-model-get.json.
func modelProbe(changes attributes) attributes {
	state := attributes{
		"name": probeModel, "description": probeModelDescription, "tags": map[string]string{"empty": "", "team": "a"},
		"force_destroy": false, "workspace": "default", "creation_timestamp": probeModelCreated,
	}
	maps.Copy(state, changes)
	return state
}

// modelBody is the answer to a read of a registered model, in the forms
// the tests need and no recording has. more are further members of the
// model, such as its newest versions.
func modelBody(name, description string, created int64, tags map[string]string, more ...string) string {
	members := []string{
		fmt.Sprintf(`"name":%q`, name), fmt.Sprintf(`"creation_timestamp":%d`, created),
		fmt.Sprintf(`"last_updated_timestamp":%d`, created+1),
	}
	if description != "" {
		members = append(members, fmt.Sprintf(`"description":%q`, description))
	}
	if len(tags) > 0 {
		list := make([]string, 0, len(tags))
		for key, value := range tags {
			list = append(list, fmt.Sprintf(`{"key":%q,"value":%q}`, key, value))
		}
		slices.Sort(list)
		members = append(members, `"tags":[`+strings.Join(list, ",")+`]`)
	}
	return `{"registered_model":{` + strings.Join(append(members, more...), ",") + `}}`
}

// becamePromptAnswer is a read of the model of the state after somebody
// set the tag of a prompt on it: the same model, which no recording has.
func becamePromptAnswer(*testing.T) answer {
	return ok(modelBody(probeModel, probeModelDescription, probeModelCreated,
		map[string]string{"empty": "", "team": "a", "mlflow.prompt.is_prompt": "true"}))
}

func modelNotFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "registered-model-not-found.json")}
}

func modelFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "registered-model-get.json"))
}

func emptyAnswer(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "empty.json"))
}

var badGateway = answer{status: http.StatusBadGateway, body: "<html><head><title>502 Bad Gateway</title></head></html>"}

func TestRegisteredModelCreate(t *testing.T) {
	config := attributes{
		"name": probeModel, "description": probeModelDescription, "tags": map[string]string{"team": "a", "empty": ""},
	}
	const createRequest = `POST registered-models/create {"name":"probe-model","description":"A model for the probes.",` +
		`"tags":[{"key":"empty","value":""},{"key":"team","value":"a"}]}`
	created := func(t *testing.T) answer { return ok(recorded(t, "registered-model-create.json")) }
	taken := func(t *testing.T) answer {
		return answer{status: 400, body: recorded(t, "registered-model-already-exists.json")}
	}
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
			name: "created: the state is what the server returns",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, created(t)).on(modelGetRoute, modelFound(t))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{createRequest, modelRead},
		},
		{
			name: "created: every attribute of the state is the server's, and none the plan's",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, created(t)).
					on(modelGetRoute, ok(modelBody("as-the-server-has-it", "As the server has it.", 7, map[string]string{"team": "z"})))
			},
			wantState: modelProbe(attributes{
				"name": "as-the-server-has-it", "description": "As the server has it.",
				"tags": map[string]string{"team": "z"}, "creation_timestamp": int64(7),
			}),
			wantRequests: []string{createRequest, modelRead},
		},
		{
			name:   "created without a description and without tags: both are null, not empty",
			config: attributes{"name": "probe-plain"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, ok(recorded(t, "registered-model-get-minimal.json"))).
					on(modelGetRoute, ok(recorded(t, "registered-model-get-minimal.json")))
			},
			wantState: attributes{
				"name": "probe-plain", "description": nil, "tags": nil, "force_destroy": false,
				"workspace": "default", "creation_timestamp": int64(1797035281782),
			},
			wantRequests: []string{`POST registered-models/create {"name":"probe-plain"}`, "registered-models/get?name=probe-plain"},
		},
		{
			name:       "created in the workspace of the resource, which the state keeps",
			workspaces: true, provider: "elsewhere",
			config: attributes{"name": probeModel, "workspace": "probe-ws"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, created(t)).on(modelGetRoute, modelFound(t))
			},
			wantState: modelProbe(attributes{"workspace": "probe-ws"}),
			wantRequests: []string{
				`POST registered-models/create {"name":"probe-model"} [in probe-ws]`, modelRead + " [in probe-ws]",
			},
		},
		{
			name:       "created in the workspace of the provider, which the state keeps",
			workspaces: true, provider: "team-a", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, created(t)).on(modelGetRoute, modelFound(t))
			},
			wantState:    modelProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{`POST registered-models/create {"name":"probe-model"} [in team-a]`, modelRead + " [in team-a]"},
		},
		{
			name: "the name is held by a registered model",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, taken(t)).on(modelGetRoute, modelFound(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"The registered model already exists",
				`A registered model named "probe-model" already exists. The provider does not take over`,
				"terraform import mlflow_registered_model.<name> probe-model\n", tofuNote,
			},
		},
		{
			name: "the name is held by a prompt: nothing to import",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, answer{status: 400, body: recorded(t, "registered-model-already-exists-prompt.json")}).
					on(modelGetRoute, ok(recorded(t, "registered-model-get-prompt.json")))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"The name belongs to a prompt", `A prompt named "probe-model" exists.`,
				"prompts and registered models share their names", "Choose another name",
			},
			wantAbsent: []string{"terraform import", "Tried to create"},
		},
		{
			// What the server calls a prompt: the tag, whatever it says.
			name: "the name is held by a model whose prompt tag says false",
			script: func(t *testing.T, server *scripted) {
				// The server answers a create under such a name as it
				// answers one under the name of a prompt.
				server.on(modelCreateRoute, answer{status: 400, body: recorded(t, "registered-model-already-exists-prompt.json")}).
					on(modelGetRoute, ok(modelBody(probeModel, "", probeModelCreated,
						map[string]string{"mlflow.prompt.is_prompt": "false"})))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors:   []string{"The name belongs to a prompt"},
			wantAbsent:   []string{"terraform import"},
		},
		{
			name:       "the name is held, with workspaces: the import ID names the workspace",
			workspaces: true, config: attributes{"name": probeModel, "workspace": "probe-ws"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, taken(t)).on(modelGetRoute, modelFound(t))
			},
			wantRequests: []string{`POST registered-models/create {"name":"probe-model"} [in probe-ws]`, modelRead + " [in probe-ws]"},
			wantErrors: []string{
				`A registered model named "probe-model" already exists in the workspace "probe-ws".`,
				"terraform import mlflow_registered_model.<name> probe-ws/probe-model\n",
			},
		},
		{
			name: "the name is said to be held, and nothing holds it",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, taken(t)).on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"Cannot create the registered model",
				`The server answered that a registered model named "probe-model" already exists, and holds none of that name`,
				"Apply again.",
			},
		},
		{
			name: "the name is held by something the provider's user may not read",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, taken(t)).on(modelGetRoute, forbidden(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"Cannot create the registered model", "The provider then looked for it, to say how to import it",
				"GET /api/2.0/mlflow/registered-models/get: HTTP 403", "The server refuses this to the provider's user.",
				"only the registered models it created",
			},
			wantAbsent: []string{"Registered Model (name="},
		},
		{
			name: "the answer was lost, and the server holds the model",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, badGateway).on(modelGetRoute, modelFound(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"The creation of the registered model was not confirmed", "HTTP 502",
				"the server may have applied the request all the same",
				`The server now holds a registered model named "probe-model".`, "takes over nothing on a guess",
				"terraform import mlflow_registered_model.<name> probe-model\n", tofuNote,
			},
		},
		{
			name: "the answer was lost, and the server holds nothing",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, badGateway).on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"Cannot create the registered model", "HTTP 502",
				`The server holds no registered model named "probe-model", so the request was not applied. Apply again.`,
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the answer was lost, and the lookup fails too",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, badGateway).on(modelGetRoute, forbidden(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"Cannot create the registered model", "HTTP 502", "and that failed too",
				"GET /api/2.0/mlflow/registered-models/get: HTTP 403",
			},
		},
		{
			// The basic-auth app stores the model and then writes the
			// creator's permission; when that fails on a busy database, the
			// answer is a 503 for a model that exists.
			name: "MLflow is temporarily unavailable after it stored the model",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, answer{status: 503, body: recorded(t, "temporarily-unavailable.json")}).
					on(modelGetRoute, modelFound(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"The creation of the registered model was not confirmed", "HTTP 503 TEMPORARILY_UNAVAILABLE",
				"terraform import mlflow_registered_model.<name> probe-model\n",
			},
		},
		{
			// The basic-auth app on PostgreSQL, for a name of 256
			// characters: the permission did not fit its column, and the
			// model was stored.
			name: "the database refused the second step, and the server holds the model",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, answer{status: 400, body: recorded(t, "registered-model-name-256-postgres.json")}).
					on(modelGetRoute, modelFound(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"The creation of the registered model was not confirmed",
				"The database of the MLflow server refused a part of the request",
				`The server now holds a registered model named "probe-model".`,
				"terraform import mlflow_registered_model.<name> probe-model\n",
			},
			wantAbsent: []string{"character varying", "role_permissions"},
		},
		{
			name: "the database refused the model, and the server holds nothing",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, answer{status: 400, body: recorded(t, "registered-model-description-too-long-postgres.json")}).
					on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"Cannot create the registered model",
				`The database of the MLflow server refused to store the registered model "probe-model"`,
				"too long for its column",
			},
			wantAbsent: []string{"character varying", "terraform import"},
		},
		{
			name: "the database refused a part of the request, and the lookup fails",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, answer{status: 400, body: recorded(t, "registered-model-name-256-postgres.json")}).
					on(modelGetRoute, forbidden(t))
			},
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"Cannot create the registered model", "The database of the MLflow server refused a part of the request.",
				"which the server may have stored all the same, and that failed", "HTTP 403",
			},
			wantAbsent: []string{"character varying"},
		},
		{
			name: "created, and the read fails: the model is in the state, as the create answered",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, created(t)).on(modelGetRoute, badGateway)
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{createRequest, modelRead},
			wantErrors: []string{
				"The registered model was created and could not be read", "HTTP 502", "It is in the Terraform state.",
			},
		},
		{
			name: "the server refuses the create to the provider's user",
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, forbidden(t))
			},
			wantRequests: []string{createRequest},
			wantErrors: []string{
				"Cannot create the registered model", "HTTP 403", "The server refuses this to the provider's user.",
				"only the registered models it created or was granted access to",
				"for a registered model that no longer exists",
			},
			wantAbsent: []string{"terraform state rm"},
		},
		{
			// A name the validation lets pass and a server refuses is the
			// server's to explain; no permission of a role is in the way
			// of a create.
			name: "the server refuses the name",
			script: func(t *testing.T, server *scripted) {
				server.auth = true
				server.on(modelCreateRoute, answer{status: 400, body: recorded(t, "registered-model-invalid-name.json")})
			},
			wantRequests: []string{createRequest},
			wantErrors:   []string{"Cannot create the registered model", "HTTP 400 INVALID_PARAMETER_VALUE: Invalid model name"},
			wantAbsent:   []string{"a role holds"},
		},
		{
			name:       "a workspace the server does not have, the resource's",
			workspaces: true, config: attributes{"name": probeModel, "workspace": "team-a"},
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{`POST registered-models/create {"name":"probe-model"} [in team-a]`},
			wantErrors: []string{
				"Cannot create the registered model", `the workspace "team-a", which the server does not have`,
				"The workspace is the one the workspace attribute of this resource names.",
			},
			wantAbsent: []string{modelStateHint, "terraform state rm"},
		},
		{
			name:       "a workspace the server does not have, the provider's",
			workspaces: true, provider: "team-a", config: attributes{"name": probeModel},
			script: func(t *testing.T, server *scripted) {
				server.on(modelCreateRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{`POST registered-models/create {"name":"probe-model"} [in team-a]`},
			wantErrors: []string{
				"Cannot create the registered model",
				"The workspace is the one of the provider configuration: its workspace attribute, or the MLFLOW_WORKSPACE",
			},
			wantAbsent: []string{modelStateHint, "terraform state rm"},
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
			wanted := tc.config
			if wanted == nil {
				wanted = config
			}
			state, diagnostics := server.configured(settings).apply(modelType, nil, wanted)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRegisteredModelRead(t *testing.T) {
	imported := attributes{"name": probeModel, "force_destroy": false}
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		answer     func(t *testing.T) answer
		// wantState nil: the resource left the state.
		wantState   attributes
		wantRequest string
		// wantErrors are errors, after which the state is what it was.
		wantErrors []string
		// wantWarnings come with the state the case wants.
		wantWarnings []string
		wantAbsent   []string
	}{
		{
			name: "as it was", state: modelProbe(nil), answer: modelFound,
			wantState: modelProbe(nil), wantRequest: modelRead,
		},
		{
			name:  "changed on the server; the tags of MLflow's namespace are left out",
			state: modelProbe(nil),
			answer: func(*testing.T) answer {
				return ok(modelBody(probeModel, "Changed in the UI.", probeModelCreated, map[string]string{
					"team": "z", "added": "x", "mlflow.note.content": "written in the UI",
				}))
			},
			wantState: modelProbe(attributes{
				"description": "Changed in the UI.", "tags": map[string]string{"team": "z", "added": "x"},
			}),
			wantRequest: modelRead,
		},
		{
			name:  "a tag of MLflow's namespace that the configuration manages",
			state: modelProbe(attributes{"tags": map[string]string{"mlflow.note.content": "from the configuration"}}),
			answer: func(*testing.T) answer {
				return ok(modelBody(probeModel, probeModelDescription, probeModelCreated, map[string]string{
					"mlflow.note.content": "written in the UI", "mlflow.other": "left alone",
				}))
			},
			wantState:   modelProbe(attributes{"tags": map[string]string{"mlflow.note.content": "written in the UI"}}),
			wantRequest: modelRead,
		},
		{
			name:  "the description and the tags are gone: null and an empty map, as they were written",
			state: modelProbe(attributes{"tags": map[string]string{}}),
			answer: func(*testing.T) answer {
				return ok(modelBody(probeModel, "", probeModelCreated, map[string]string{"mlflow.x": "y"}))
			},
			wantState:   modelProbe(attributes{"description": nil, "tags": map[string]string{}}),
			wantRequest: modelRead,
		},
		{
			name: "versions and aliases are none of the resource's business", state: modelProbe(nil),
			answer:    func(t *testing.T) answer { return ok(recorded(t, "registered-model-get-versions.json")) },
			wantState: modelProbe(nil), wantRequest: modelRead,
		},
		{
			name: "the model does not exist: it leaves the state", state: modelProbe(nil), answer: modelNotFound,
			wantRequest: modelRead,
		},
		{
			name: "the 404 page of a wrong address is not a model that is gone", state: modelProbe(nil),
			answer: func(t *testing.T) answer {
				return answer{status: 404, body: recorded(t, "missing-route.html")}
			},
			wantRequest: modelRead,
			wantErrors:  []string{"Cannot read the registered model", "HTTP 404, and the body is not an MLflow error"},
		},
		{
			// On a server with workspaces that is also the answer for a
			// model that is gone, to a user who is not an administrator:
			// the error names the way out of the state.
			name: "a refusal is not a model that is gone", state: modelProbe(nil), answer: forbidden,
			wantRequest: modelRead,
			wantErrors: []string{
				"Cannot read the registered model", "HTTP 403", "Permission denied.\n\nThe server refuses this to the provider's user.",
				"On a server with workspaces it also refuses such a user to read a registered model that no longer exists.",
				"If the registered model is gone, the plans of this resource keep failing with this refusal",
				"`terraform state rm <address>`, and create or import it again",
			},
		},
		{
			// Nothing is in the state yet that could be taken out of it.
			name: "an import that the server refuses", state: imported, answer: forbidden,
			wantRequest: modelRead,
			wantErrors:  []string{"Cannot read the registered model", "The server refuses this to the provider's user."},
			wantAbsent:  []string{"terraform state rm"},
		},
		{
			name:       "the workspace of the state does not exist: not a model that is gone",
			workspaces: true, state: modelProbe(attributes{"workspace": "team-a"}),
			answer: func(t *testing.T) answer {
				return answer{status: 404, body: recorded(t, "workspace-not-found.json")}
			},
			wantRequest: modelRead + " [in team-a]",
			wantErrors: []string{
				"Cannot read the registered model", `the workspace "team-a", which the server does not have`,
				modelStateHint, "or the registered model was moved to another one", "terraform state rm",
			},
		},
		{
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true, state: modelProbe(attributes{"workspace": "probe-ws"}), answer: modelFound,
			wantState: modelProbe(attributes{"workspace": "probe-ws"}), wantRequest: modelRead + " [in probe-ws]",
		},
		{
			name: "somebody set the tag of a prompt: an error, and the model stays in the state", state: modelProbe(nil),
			answer:      becamePromptAnswer,
			wantRequest: modelRead,
			wantErrors: []string{
				"The registered model became a prompt",
				"now carries the tag `mlflow.prompt.is_prompt`, which somebody set on the server",
				`delete_registered_model_tag("probe-model", "mlflow.prompt.is_prompt")`, "terraform state rm",
			},
		},
		{
			// Deleted, and created again by somebody else: the name finds
			// a model the provider did not make.
			name:  "a model of the same name with another creation timestamp: the resource leaves the state",
			state: modelProbe(nil),
			answer: func(*testing.T) answer {
				return ok(modelBody(probeModel, "Made by somebody else.", probeModelCreated+5000, nil))
			},
			wantRequest: modelRead,
			wantWarnings: []string{
				"The registered model was replaced on the server",
				`The server holds a registered model named "probe-model" that was created at another time`,
				"creation_timestamp 1797035286759 on the server, 1797035281759 in the state",
				"does not take over what it did not create",
				"terraform import mlflow_registered_model.<name> probe-model\n", tofuNote,
			},
		},
		{
			// The recorded prompt, created at another time than the model
			// of the state: nobody set a tag on that model, it is gone.
			name:        "a prompt under the name, with another creation timestamp: the resource leaves the state",
			state:       modelProbe(nil),
			answer:      func(t *testing.T) answer { return ok(recorded(t, "registered-model-get-prompt.json")) },
			wantRequest: modelRead,
			wantWarnings: []string{
				"The registered model was replaced on the server", `The server holds a prompt named "probe-prompt"`,
				"Choose another name for the registered model, or remove the prompt.",
			},
			wantAbsent: []string{"terraform import", "somebody set"},
		},
		{
			name: "an import: the read completes the state", state: imported, answer: modelFound,
			wantState: modelProbe(attributes{"tags": map[string]string{"empty": "", "team": "a"}}), wantRequest: modelRead,
		},
		{
			name:       "an import on a server with workspaces: the workspace is the provider's",
			workspaces: true, state: imported, answer: modelFound,
			wantState: modelProbe(attributes{"workspace": "elsewhere"}), wantRequest: modelRead + " [in elsewhere]",
		},
		{
			name: "an import of a prompt is refused", state: imported,
			answer:      func(t *testing.T) answer { return ok(recorded(t, "registered-model-get-prompt.json")) },
			wantRequest: modelRead,
			wantErrors: []string{
				"The name belongs to a prompt", `"probe-model" is a prompt, and cannot be imported as a registered model.`,
				"prompts and registered models share their names",
			},
			wantAbsent: []string{"somebody set"},
		},
		{
			name:       "an import from a workspace the server does not have",
			workspaces: true, state: attributes{"name": probeModel, "workspace": "team-a", "force_destroy": false},
			answer: func(t *testing.T) answer {
				return answer{status: 404, body: recorded(t, "workspace-not-found.json")}
			},
			wantRequest: modelRead + " [in team-a]",
			wantErrors: []string{
				"Cannot read the registered model", "The workspace is the one the import ID names, in front of the slash.",
			},
			wantAbsent: []string{modelStateHint},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := (&scripted{t: t, workspaces: tc.workspaces}).on(modelGetRoute, tc.answer(t))
			// The provider's own workspace is another one: the read has to
			// go where the state says.
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			state, diagnostics := server.configured(settings).refresh(modelType, tc.state)
			wantDiagnostics(t, diagnostics, append(tc.wantErrors, tc.wantWarnings...)...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if got, want := hasError(diagnostics), len(tc.wantErrors) > 0; got != want {
				t.Errorf("the read ended with an error: %t, want %t", got, want)
			}
			if len(tc.wantErrors) == 0 {
				// With an error the framework hands back what it was given.
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequest)
		})
	}
}

func TestRegisteredModelUpdate(t *testing.T) {
	const (
		rename      = `POST registered-models/rename {"name":"probe-model","new_name":"renamed"}`
		readRenamed = "registered-models/get?name=renamed"
	)
	renamed := func(tags map[string]string) answer {
		return ok(modelBody("renamed", probeModelDescription, probeModelCreated, tags))
	}
	probeTags := map[string]string{"empty": "", "team": "a"}
	renameOnly := attributes{"name": "renamed", "description": probeModelDescription, "tags": probeTags}
	tests := []struct {
		name       string
		workspaces bool
		auth       bool
		state      attributes
		config     attributes
		script     func(t *testing.T, server *scripted)
		// wantState is checked also after an error: an update that renamed
		// the model has to say so in the state whatever came after.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true, state: modelProbe(attributes{"workspace": "probe-ws"}),
			config: attributes{"name": "renamed", "workspace": "probe-ws", "description": probeModelDescription, "tags": probeTags},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), renamed(probeTags)).on(modelRenameRoute, ok(recorded(t, "registered-model-rename.json")))
			},
			wantState:    modelProbe(attributes{"name": "renamed", "workspace": "probe-ws"}),
			wantRequests: []string{modelRead + " [in probe-ws]", rename + " [in probe-ws]", readRenamed + " [in probe-ws]"},
		},
		{
			name:  "a new name, another description and other tags: one call for each thing that differs",
			state: modelProbe(nil),
			config: attributes{
				"name": "renamed", "description": "Another description.", "tags": map[string]string{"team": "b", "empty": "", "added": "x"},
			},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(modelBody("renamed", "Another description.", probeModelCreated,
					map[string]string{"team": "b", "empty": "", "added": "x"}))).
					on(modelRenameRoute, ok(recorded(t, "registered-model-rename.json"))).
					on(modelUpdateRoute, ok(recorded(t, "registered-model-update.json"))).on(modelSetTagRoute, emptyAnswer(t))
			},
			wantState: modelProbe(attributes{
				"name": "renamed", "description": "Another description.", "tags": map[string]string{"team": "b", "empty": "", "added": "x"},
			}),
			// The rename first: everything after it goes to the new name.
			wantRequests: []string{
				modelRead, rename,
				`PATCH registered-models/update {"description":"Another description.","name":"renamed"}`,
				`POST registered-models/set-tag {"key":"added","name":"renamed","value":"x"}`,
				`POST registered-models/set-tag {"key":"team","name":"renamed","value":"b"}`,
				readRenamed,
			},
		},
		{
			// What a real server would not do, to tell a state that is read
			// from one that is copied from the plan.
			name:   "changed: every attribute of the state is the server's, and none the plan's",
			state:  modelProbe(nil),
			config: attributes{"name": probeModel, "description": "Another description.", "tags": map[string]string{"team": "b"}},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t),
					ok(modelBody("as-the-server-has-it", "As the server has it.", 7, map[string]string{"team": "z", "more": "m"}))).
					on(modelUpdateRoute, ok(recorded(t, "registered-model-update.json"))).
					on(modelSetTagRoute, emptyAnswer(t)).on(modelDeleteTagRoute, emptyAnswer(t))
			},
			wantState: modelProbe(attributes{
				"name": "as-the-server-has-it", "description": "As the server has it.",
				"tags": map[string]string{"team": "z", "more": "m"}, "creation_timestamp": int64(7),
			}),
			wantRequests: []string{
				modelRead, `PATCH registered-models/update {"description":"Another description.","name":"probe-model"}`,
				`POST registered-models/set-tag {"key":"team","name":"probe-model","value":"b"}`,
				`DELETE registered-models/delete-tag {"key":"empty","name":"probe-model"}`, modelRead,
			},
		},
		{
			name:   "the description leaves the configuration: it is cleared with an empty one, which is sent",
			state:  modelProbe(nil),
			config: attributes{"name": probeModel, "tags": probeTags},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(modelBody(probeModel, "", probeModelCreated, probeTags))).
					on(modelUpdateRoute, ok(recorded(t, "registered-model-get-minimal.json")))
			},
			wantState:    modelProbe(attributes{"description": nil}),
			wantRequests: []string{modelRead, `PATCH registered-models/update {"description":"","name":"probe-model"}`, modelRead},
		},
		{
			name:   "the tags leave the configuration; one that is gone already is no error",
			state:  modelProbe(nil),
			config: attributes{"name": probeModel, "description": probeModelDescription},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(modelBody(probeModel, probeModelDescription, probeModelCreated, nil))).
					on(modelDeleteTagRoute, emptyAnswer(t))
			},
			wantState: modelProbe(attributes{"tags": nil}),
			wantRequests: []string{
				modelRead, `DELETE registered-models/delete-tag {"key":"empty","name":"probe-model"}`,
				`DELETE registered-models/delete-tag {"key":"team","name":"probe-model"}`, modelRead,
			},
		},
		{
			name:   "tags of MLflow's namespace: removed when the state managed it, left alone otherwise",
			state:  modelProbe(attributes{"tags": map[string]string{"mlflow.note.content": "managed", "team": "a"}}),
			config: attributes{"name": probeModel, "description": probeModelDescription, "tags": map[string]string{"team": "a"}},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute,
					ok(modelBody(probeModel, probeModelDescription, probeModelCreated, map[string]string{
						"mlflow.note.content": "managed", "mlflow.other": "left alone", "team": "a", "stray": "s",
					})),
					ok(modelBody(probeModel, probeModelDescription, probeModelCreated, map[string]string{"mlflow.other": "left alone", "team": "a"})),
				).on(modelDeleteTagRoute, emptyAnswer(t))
			},
			wantState: modelProbe(attributes{"tags": map[string]string{"team": "a"}}),
			wantRequests: []string{
				modelRead, `DELETE registered-models/delete-tag {"key":"mlflow.note.content","name":"probe-model"}`,
				`DELETE registered-models/delete-tag {"key":"stray","name":"probe-model"}`, modelRead,
			},
		},
		{
			// The state is behind the server: what the server holds decides
			// what is sent.
			name:   "the server already has what is wanted: nothing is written, and nothing read again",
			state:  modelProbe(attributes{"description": "Stale.", "tags": map[string]string{"team": "stale"}}),
			config: attributes{"name": probeModel, "description": probeModelDescription, "tags": probeTags},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead},
		},
		{
			name: "only force_destroy changes: nothing is sent to change the model", state: modelProbe(nil),
			config: attributes{"name": probeModel, "description": probeModelDescription, "tags": probeTags, "force_destroy": true},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t))
			},
			wantState:    modelProbe(attributes{"force_destroy": true}),
			wantRequests: []string{modelRead},
		},
		{
			name: "a rename onto the name of another registered model", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(modelBody("renamed", "", probeModelCreated+9, nil))).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-taken.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors: []string{
				"The name is in use",
				`The registered model "probe-model" cannot be renamed to "renamed": that name belongs to another registered model.`,
			},
			wantAbsent: []string{"Registered Model (name="},
		},
		{
			name: "a rename onto the name of another registered model, on PostgreSQL", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(modelBody("renamed", "", probeModelCreated+9, nil))).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-taken-postgres-3.14.0.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors:   []string{"The name is in use", "that name belongs to another registered model"},
			wantAbsent:   []string{"registered_model_pk", "DETAIL"},
		},
		{
			name: "a rename onto the name of a prompt", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(recorded(t, "registered-model-get-prompt.json"))).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-taken.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors: []string{
				"The name is in use", `cannot be renamed to "renamed": that name belongs to a prompt.`,
				"prompts and registered models share their names",
			},
		},
		{
			name: "the name is said to be taken, and nothing holds it", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), modelNotFound(t)).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-taken.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors:   []string{"Cannot rename the registered model", `the name "renamed" is taken, and holds no registered model`},
		},
		{
			name: "the name is said to be taken, and the lookup fails", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), forbidden(t)).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-taken.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors: []string{
				"Cannot rename the registered model", "The provider then looked for the holder of the name, and that failed",
				"HTTP 403",
			},
			wantAbsent: []string{"Registered Model (name="},
		},
		{
			// A rename is not sent twice. Whether the lost one arrived is
			// read off the new name: the model there is the one that was
			// renamed when it was created at the same moment.
			name: "the answer to the rename was lost, and the rename was applied", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), renamed(probeTags)).on(modelRenameRoute, badGateway)
			},
			wantState:    modelProbe(attributes{"name": "renamed"}),
			wantRequests: []string{modelRead, rename, readRenamed, readRenamed},
		},
		{
			name: "the answer to the rename was lost, and the rename was not applied", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), modelNotFound(t)).on(modelRenameRoute, badGateway)
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors: []string{
				"Cannot rename the registered model", "HTTP 502",
				`The server holds no registered model named "renamed", so the request was not applied. Apply again.`,
			},
		},
		{
			name: "the answer to the rename was lost, and the name belongs to another model", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(modelBody("renamed", "", probeModelCreated+9, nil))).on(modelRenameRoute, badGateway)
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors:   []string{"The name is in use", "that name belongs to another registered model"},
		},
		{
			name: "the answer to the rename was lost, and the read fails too", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), badGateway).on(modelRenameRoute, badGateway)
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors:   []string{"Cannot rename the registered model", "to see whether the rename was applied, and that failed too"},
		},
		{
			// The basic-auth app renames the model and then rewrites the
			// permissions that name it. A database that refuses the second
			// leaves the first.
			name: "the database refused the second step of the rename: the state has the new name", state: modelProbe(nil),
			config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), renamed(probeTags)).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-256-postgres.json")})
			},
			wantState:    modelProbe(attributes{"name": "renamed"}),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors: []string{
				"The registered model was renamed, and the server reported an error",
				`The registered model "probe-model" is now named "renamed", which is what the Terraform state holds`,
			},
			wantAbsent: []string{"character varying", "role_permissions"},
		},
		{
			name: "the database refused the new name", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), modelNotFound(t)).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-257-postgres.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors: []string{
				"Cannot rename the registered model", "and nothing holds that name", "too long for its column",
			},
			wantAbsent: []string{"character varying"},
		},
		{
			// Read under the old name, the model would be gone: the next
			// plan would create a second one.
			name:  "renamed, and a later step fails: the state has the new name",
			state: modelProbe(nil),
			config: attributes{
				"name": "renamed", "description": probeModelDescription, "tags": map[string]string{"empty": "", "team": "b"},
			},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelRenameRoute, ok(recorded(t, "registered-model-rename.json"))).
					on(modelSetTagRoute, forbidden(t))
			},
			wantState:    modelProbe(attributes{"name": "renamed"}),
			wantRequests: []string{modelRead, rename, `POST registered-models/set-tag {"key":"team","name":"renamed","value":"b"}`},
			wantErrors: []string{
				"Cannot change the tags of the registered model", "HTTP 403", "The server refuses this to the provider's user.",
			},
		},
		{
			name: "a rename while a role holds a permission on the name", auth: true, state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-granted.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename},
			wantErrors: []string{
				"Cannot rename the registered model", "role 'probe-readers-4353' has READ on registered_model 'probe-held'",
				"MLflow's basic-auth app refuses to rename or delete a registered model while a role holds a permission on " +
					"exactly its name, and to rename one to a name that a user holds a permission for directly",
				"That permission has to be removed, or changed to one that does not name this model",
				"The registered model was not changed.",
				// The model cannot tell whether the permission is a resource
				// of the same configuration, so it says when one is no
				// obstacle.
				"Where the permission is an mlflow_role_permission or an mlflow_user_permission of this configuration, " +
					"Terraform takes it away before it renames or destroys the model",
				"when its resource_pattern is a reference to the name of this resource and not the name written out",
				"no create_before_destroy",
				// And when one of the same configuration is an obstacle all
				// the same, with the way on that holds for every role, and
				// the one for a role that is replaced.
				"An mlflow_role_permission whose role_id changes in the apply that destroys or replaces the model is " +
					"the exception: it is updated in place, and not taken away first.",
				"Apply with -replace=mlflow_role_permission.<name>, with the name of the permission, which takes it " +
					"away first.",
				"Where the role it had is an mlflow_role that the same apply replaces, depends_on = " +
					"[mlflow_registered_model.<name>] in that role, with the name of this resource, has the role " +
					"destroyed before the model.",
			},
			// The message of the server ends with a period of its own.
			wantAbsent: []string{"before the rename.."},
		},
		{
			// From the release that guards the names of the models on: a
			// user holds a permission for the new name already.
			name: "a rename to a name that a user holds a permission for", auth: true, state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-rename-user-granted.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename},
			wantErrors: []string{
				"Cannot rename the registered model", "user 'probe-user' has EDIT on registered_model 'probe-renamed'",
				"The message above names the role or the user.", "The registered model was not changed.",
				"an mlflow_user_permission of this configuration", "no create_before_destroy",
			},
		},
		{
			name: "a rename the server calls invalid, without the auth app", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).
					on(modelRenameRoute, answer{status: 400, body: recorded(t, "registered-model-invalid-name.json")})
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename},
			wantErrors:   []string{"Cannot rename the registered model", "HTTP 400 INVALID_PARAMETER_VALUE: Invalid model name"},
			wantAbsent:   []string{"a role holds"},
		},
		{
			name: "the server refuses the rename to the provider's user", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelRenameRoute, forbidden(t))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, rename},
			wantErrors:   []string{"Cannot rename the registered model", "The server refuses this to the provider's user."},
		},
		{
			name: "the model was removed since the plan", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead},
			wantErrors: []string{
				"Cannot read the registered model", "was removed on the server since the plan was made. Plan again",
			},
		},
		{
			name: "the model cannot be read: nothing is changed", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, forbidden(t))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the registered model", "HTTP 403"},
			wantAbsent:   []string{"was removed on the server"},
		},
		{
			name: "the model became a prompt since the plan: nothing is changed", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, becamePromptAnswer(t))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead},
			wantErrors:   []string{"The registered model became a prompt"},
		},
		{
			name: "the name belongs to another model since the plan: nothing is changed", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(modelBody(probeModel, "", probeModelCreated+9, nil)))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead},
			wantErrors: []string{
				"The registered model was replaced on the server",
				`The name "probe-model" now belongs to another object of the model registry`,
			},
		},
		{
			name: "the description cannot be written", state: modelProbe(nil),
			config: attributes{"name": probeModel, "description": "Another description.", "tags": probeTags},
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelUpdateRoute, forbidden(t))
			},
			wantState:    modelProbe(nil),
			wantRequests: []string{modelRead, `PATCH registered-models/update {"description":"Another description.","name":"probe-model"}`},
			wantErrors:   []string{"Cannot change the description of the registered model", "HTTP 403"},
		},
		{
			name: "changed, and the read fails", state: modelProbe(nil), config: renameOnly,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), badGateway).on(modelRenameRoute, ok(recorded(t, "registered-model-rename.json")))
			},
			wantState:    modelProbe(attributes{"name": "renamed"}),
			wantRequests: []string{modelRead, rename, readRenamed},
			wantErrors:   []string{"The registered model was changed and could not be read", "HTTP 502"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, auth: tc.auth}
			tc.script(t, server)
			var settings map[string]any
			if tc.workspaces {
				settings = map[string]any{"workspace": "elsewhere"}
			}
			state, diagnostics := server.configured(settings).apply(modelType, tc.state, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			// The plan asks nothing of the model; every request is the
			// apply's.
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRegisteredModelDelete(t *testing.T) {
	const remove = `DELETE registered-models/delete {"name":"probe-model"}`
	withVersions := func(t *testing.T) answer { return ok(recorded(t, "registered-model-get-versions.json")) }
	tests := []struct {
		name       string
		workspaces bool
		auth       bool
		// retries is how often the client sends a request again; a test
		// with one waits through the pause before it.
		retries      int64
		state        attributes
		script       func(t *testing.T, server *scripted)
		kept         bool
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "a model without versions: read, and deleted with its name in a JSON body", state: modelProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelDeleteRoute, emptyAnswer(t))
			},
			wantRequests: []string{modelRead, remove},
		},
		{
			name:       "in the workspace of the state, whatever the provider works in",
			workspaces: true, state: modelProbe(attributes{"workspace": "probe-ws"}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelDeleteRoute, emptyAnswer(t))
			},
			wantRequests: []string{modelRead + " [in probe-ws]", remove + " [in probe-ws]"},
		},
		{
			name: "a model with versions is not destroyed: nothing is sent", state: modelProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withVersions(t))
			},
			wantRequests: []string{modelRead},
			wantErrors: []string{
				"The registered model has versions",
				`The registered model "probe-model" has at least one version (the newest is version 3) and force_destroy is false.`,
				"The registered model was not changed.", "set force_destroy = true, apply, and destroy again",
			},
		},
		{
			name: "a model with versions and force_destroy", state: modelProbe(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, withVersions(t)).on(modelDeleteRoute, emptyAnswer(t))
			},
			wantRequests: []string{modelRead, remove},
		},
		{
			name: "the model is gone already", state: modelProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead},
		},
		{
			name: "the 404 page of a wrong address is not a model that is gone", state: modelProbe(nil), kept: true,
			script:       func(*testing.T, *scripted) {},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"Cannot read the registered model", "HTTP 404, and the body is not an MLflow error"},
		},
		{
			name:       "the workspace of the state does not exist: not a model that is gone",
			workspaces: true, state: modelProbe(attributes{"workspace": "team-a"}), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, answer{status: 404, body: recorded(t, "workspace-not-found.json")})
			},
			wantRequests: []string{modelRead + " [in team-a]"},
			wantErrors:   []string{"Cannot read the registered model", modelStateHint},
		},
		{
			// With every version it has: the model the destroy was asked
			// for is gone, and this one is somebody else's.
			name: "the name belongs to another model now: it is not deleted", state: modelProbe(attributes{"force_destroy": true}),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, ok(recorded(t, "registered-model-get-dangling-alias-3.14.0.json")))
			},
			wantRequests: []string{modelRead},
		},
		{
			name: "the model became a prompt: it is not deleted", state: modelProbe(attributes{"force_destroy": true}), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, becamePromptAnswer(t))
			},
			wantRequests: []string{modelRead},
			wantErrors:   []string{"The registered model became a prompt"},
		},
		{
			name: "the model went away between the read and the delete", state: modelProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelDeleteRoute, modelNotFound(t))
			},
			wantRequests: []string{modelRead, remove},
		},
		{
			// The basic-auth app refuses in the same words for a model the
			// user may not delete and for one that does not exist: only a
			// read after the refusal says which it is.
			name: "the server refuses the delete to the provider's user, and the model is there", state: modelProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelDeleteRoute, forbidden(t))
			},
			wantRequests: []string{modelRead, remove, modelRead},
			wantErrors: []string{
				"Cannot delete the registered model", "HTTP 403", "The server refuses this to the provider's user.",
				"The registered model is still there.",
			},
		},
		{
			// MLflow's 503 for a busy database can come after the model was
			// removed. A delete is sent again after it, and the second one
			// is refused to a user who is not an administrator, because the
			// model no longer exists.
			name:    "the delete is sent again after a 503 and refused: the first one had removed the model",
			retries: 1, state: modelProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), modelNotFound(t)).
					on(modelDeleteRoute, answer{status: 503, body: recorded(t, "temporarily-unavailable.json")}, forbidden(t))
			},
			wantRequests: []string{modelRead, remove, remove, modelRead},
		},
		{
			name: "the server refuses the delete, and the name belongs to another model now", state: modelProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), ok(modelBody(probeModel, "", probeModelCreated+9, nil))).
					on(modelDeleteRoute, forbidden(t))
			},
			wantRequests: []string{modelRead, remove, modelRead},
		},
		{
			name: "the server refuses the delete, and the read after it fails too", state: modelProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), forbidden(t)).on(modelDeleteRoute, forbidden(t))
			},
			wantRequests: []string{modelRead, remove, modelRead},
			wantErrors: []string{
				"Cannot delete the registered model",
				"Whether the registered model is deleted is not known, because reading it failed too",
			},
			wantAbsent: []string{"The registered model is still there."},
		},
		{
			// The refusal itself says that nothing was changed, and the
			// server was not asked what it holds.
			name: "a delete while a role holds a permission on the name", auth: true, state: modelProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).
					on(modelDeleteRoute, answer{status: 400, body: recorded(t, "registered-model-delete-granted.json")})
			},
			wantRequests: []string{modelRead, remove},
			wantErrors: []string{
				"Cannot delete the registered model", "role 'probe-readers-4353' has READ on registered_model 'probe-held'",
				"MLflow's basic-auth app refuses to rename or delete a registered model while a role holds a permission",
				"The registered model was not changed.",
				// A destroy is where the permission of a role that the same
				// apply replaces is met: it is not taken away first.
				"An mlflow_role_permission whose role_id changes in the apply that destroys or replaces the model is " +
					"the exception",
				"Apply with -replace=mlflow_role_permission.<name>",
				"depends_on = [mlflow_registered_model.<name>] in that role",
			},
			wantAbsent: []string{"The registered model is still there.", "before the delete.."},
		},
		{
			name: "the answer to the delete was lost, and the model is gone", state: modelProbe(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), modelNotFound(t)).on(modelDeleteRoute, badGateway)
			},
			wantRequests: []string{modelRead, remove, modelRead},
		},
		{
			name: "the answer to the delete was lost, and the model is still there", state: modelProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t)).on(modelDeleteRoute, badGateway)
			},
			wantRequests: []string{modelRead, remove, modelRead},
			wantErrors:   []string{"Cannot delete the registered model", "HTTP 502", "The registered model is still there."},
		},
		{
			name: "the answer to the delete was lost, and the read fails too", state: modelProbe(nil), kept: true,
			script: func(t *testing.T, server *scripted) {
				server.on(modelGetRoute, modelFound(t), forbidden(t)).on(modelDeleteRoute, badGateway)
			},
			wantRequests: []string{modelRead, remove, modelRead},
			wantErrors: []string{
				"Cannot delete the registered model",
				"Whether the registered model is deleted is not known, because reading it failed too",
			},
			wantAbsent: []string{"The registered model is still there."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, auth: tc.auth}
			tc.script(t, server)
			settings := map[string]any{"max_retries": tc.retries}
			if tc.workspaces {
				settings["workspace"] = "elsewhere"
			}
			state, diagnostics := server.configured(settings).destroy(modelType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if got, want := hasError(diagnostics), len(tc.wantErrors) > 0; got != want {
				t.Errorf("the destroy ended with an error: %t, want %t", got, want)
			}
			if (state != nil) != tc.kept {
				t.Errorf("the registered model is in the state after the destroy: %t, want %t", state != nil, tc.kept)
			}
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestRegisteredModelImport(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		id         string
		wantState  attributes
		wantError  string
	}{
		{name: "a name", id: "fraud-detection", wantState: attributes{"name": "fraud-detection", "force_destroy": false}},
		{name: "a name with spaces and a quote", id: "fraud 'detection'", wantState: attributes{"name": "fraud 'detection'", "force_destroy": false}},
		{
			name: "a name on a server with workspaces", workspaces: true, id: "fraud-detection",
			wantState: attributes{"name": "fraud-detection", "force_destroy": false},
		},
		{
			name: "a workspace and a name", workspaces: true, id: "team-a/fraud-detection",
			wantState: attributes{"name": "fraud-detection", "workspace": "team-a", "force_destroy": false},
		},
		{
			name: "a workspace on a server without workspaces", id: "team-a/fraud-detection",
			wantError: `The import ID "team-a/fraud-detection" names the workspace "team-a", and the MLflow server at`,
		},
		{name: "nothing", id: "", wantError: "Expected the name of the registered model, such as fraud-detection"},
		{name: "a workspace and no name", id: "team-a/", wantError: `got "team-a/"`},
		{name: "a name and no workspace", id: "/fraud-detection", wantError: `got "/fraud-detection"`},
		{name: "one part too many", workspaces: true, id: "a/b/fraud-detection", wantError: `got "a/b/fraud-detection"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(modelType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			want := attributes{
				"name": nil, "description": nil, "tags": nil, "force_destroy": nil, "workspace": nil, "creation_timestamp": nil,
			}
			maps.Copy(want, tc.wantState)
			wantState(t, state, want)
			// The model itself is read by the refresh that follows.
			wantRequests(t, server)
		})
	}
}
