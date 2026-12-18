package provider

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

const (
	gatewayDefinitionType = "mlflow_gateway_model_definition"

	// The model definition of gateway-model-definition-create.json, which
	// uses the secret of gateway-secret-create.json, and the other secret of
	// gateway-model-definition-update.json.
	probeDefinition  = "d-31d3bfcc91c94976a106546c48f9ef35"
	probeOtherSecret = "s-2f152b669e8c4d0085c6d15b68a6cb5b"
	noSuchSecret     = "s-00000000000000000000000000000000"

	definitionCreateRoute = "POST" + gatewayRoute + "model-definitions/create"
	definitionGetRoute    = "GET" + gatewayRoute + "model-definitions/get"
	definitionUpdateRoute = "POST" + gatewayRoute + "model-definitions/update"
	definitionDeleteRoute = "DELETE" + gatewayRoute + "model-definitions/delete"
	definitionListRoute   = "GET" + gatewayRoute + "model-definitions/list"
	endpointListRoute     = "GET" + gatewayRoute + "endpoints/list"

	definitionRead       = "3.0:gateway/model-definitions/get?model_definition_id=" + probeDefinition
	definitionList       = "3.0:gateway/model-definitions/list"
	endpointList         = "3.0:gateway/endpoints/list"
	definitionDeleteLine = `DELETE 3.0:gateway/model-definitions/delete {"model_definition_id":"` + probeDefinition + `"}`
	definitionCreateLine = `POST 3.0:gateway/model-definitions/create {"name":"probe-model","secret_id":"` +
		probeGatewaySecret + `","provider":"bedrock","model_name":"probe-model-name"}`
)

// definitionConfig is a configuration of the model definition of
// gateway-model-definition-create.json.
func definitionConfig(changes attributes) attributes {
	config := attributes{
		"name": "probe-model", "secret_id": probeGatewaySecret, "llm_provider": "bedrock", "model_name": "probe-model-name",
	}
	maps.Copy(config, changes)
	return config
}

// definitionProbe is the state of that model definition.
func definitionProbe(changes attributes) attributes {
	state := attributes{
		"id": probeDefinition, "name": "probe-model", "secret_id": probeGatewaySecret, "llm_provider": "bedrock",
		"model_name": "probe-model-name", "workspace": "default", "created_at": int64(1797584279879),
	}
	maps.Copy(state, changes)
	return state
}

// definitionUpdated is the state of gateway-model-definition-update.json,
// in which all four arguments are others.
func definitionUpdated(changes attributes) attributes {
	state := definitionProbe(attributes{
		"name": "probe-model-renamed", "secret_id": probeOtherSecret, "llm_provider": "openai", "model_name": "probe-other-model-name",
	})
	maps.Copy(state, changes)
	return state
}

func definitionUpdateLine(members ...string) string {
	return `POST 3.0:gateway/model-definitions/update {` +
		strings.Join(append([]string{`"model_definition_id":"` + probeDefinition + `"`}, members...), ",") + "}"
}

func definitionFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-model-definition-create.json"))
}

func definitionNotFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "gateway-model-definition-not-found.json")}
}

func definitionsListed(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-model-definition-list.json"))
}

func TestGatewayModelDefinitionCreate(t *testing.T) {
	taken := func(t *testing.T) answer {
		return refusedWith(t, http.StatusBadRequest, "gateway-model-definition-already-exists.json")
	}
	// The list has a model definition named probe-second.
	second := definitionConfig(attributes{"name": "probe-second"})
	secondLine := strings.Replace(definitionCreateLine, `"probe-model"`, `"probe-second"`, 1)
	// The read of that holder, which a create asks for before it names the
	// import of it.
	const secondRead = "3.0:gateway/model-definitions/get?model_definition_id=d-fa8a4681a913415aba442ed50a241f26"
	tests := []struct {
		name         string
		workspaces   bool
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the state is what the server returns", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, definitionFound(t)).on(definitionGetRoute, definitionFound(t))
			},
			wantState: definitionProbe(nil), wantRequests: []string{definitionCreateLine, definitionRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, definitionFound(t)).
					on(definitionGetRoute, ok(recorded(t, "gateway-model-definition-update.json")))
			},
			wantState: definitionUpdated(nil), wantRequests: []string{definitionCreateLine, definitionRead},
		},
		{
			name: "in a workspace", workspaces: true, config: definitionConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, definitionFound(t)).on(definitionGetRoute, definitionFound(t))
			},
			wantState:    definitionProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{definitionCreateLine + " [in team-a]", definitionRead + " [in team-a]"},
		},
		{
			name: "created and not read back: in the state all the same, with what the create answered", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, definitionFound(t)).on(definitionGetRoute, badGateway)
			},
			wantState: definitionProbe(nil), wantRequests: []string{definitionCreateLine, definitionRead},
			wantErrors: []string{
				"The model definition was created and could not be read", "was created with the id " + probeDefinition,
				"It is in the Terraform state.", "tainted",
			},
		},
		{
			name: "the name is taken: the holder is found in the list, and nothing is taken over", workspaces: true,
			config: definitionConfig(attributes{"name": "probe-second", "workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, taken(t)).on(definitionListRoute, definitionsListed(t)).
					on(definitionGetRoute, definitionFound(t))
			},
			wantRequests: []string{secondLine + " [in team-a]", definitionList + " [in team-a]", secondRead + " [in team-a]"},
			wantErrors: []string{
				"The model definition already exists",
				`A model definition named "probe-second" already exists in the workspace "team-a", with the id d-fa8a4681a913415aba442ed50a241f26.`,
				"terraform import mlflow_gateway_model_definition.<name> team-a/d-fa8a4681a913415aba442ed50a241f26", "`tofu import`",
			},
		},
		{
			// The basic-auth app lists the model definitions of every user of
			// a workspace and refuses the read of those of others.
			name: "the name is taken by a model definition the user may not read: no import command", workspaces: true,
			config: definitionConfig(attributes{"name": "probe-second", "workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, taken(t)).on(definitionListRoute, definitionsListed(t)).
					on(definitionGetRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{secondLine + " [in team-a]", definitionList + " [in team-a]", secondRead + " [in team-a]"},
			wantErrors: []string{
				"The model definition already exists",
				`A model definition named "probe-second" already exists in the workspace "team-a", with the id d-fa8a4681a913415aba442ed50a241f26.`,
				"It cannot be imported either: the server lists it and refuses the provider's user to read it",
				"Choose another name.",
			},
			wantAbsent: []string{"terraform import", "tofu import", "To manage it here"},
		},
		{
			name: "the name is taken, and nothing holds it any more", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, taken(t)).on(definitionListRoute, definitionsListed(t))
			},
			wantRequests: []string{definitionCreateLine, definitionList},
			wantErrors:   []string{"holds none of that name when it is asked for it", "Apply again."},
			wantAbsent:   []string{"terraform import"},
		},
		{
			name: "the answer is lost, and a model definition has the name: named, and not taken over", config: second,
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, badGateway).on(definitionListRoute, definitionsListed(t)).
					on(definitionGetRoute, definitionFound(t))
			},
			wantRequests: []string{secondLine, definitionList, secondRead},
			wantErrors: []string{
				"The creation of the model definition was not confirmed", "the server may have applied the request all the same",
				`The server now holds a model definition named "probe-second", with the id d-fa8a4681a913415aba442ed50a241f26.`,
				"terraform import mlflow_gateway_model_definition.<name> d-fa8a4681a913415aba442ed50a241f26",
			},
		},
		{
			name: "the answer is lost, and nothing has the name", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(definitionListRoute, emptyObject(t))
			},
			wantRequests: []string{definitionCreateLine, definitionList},
			wantErrors: []string{
				"Cannot create the model definition",
				`The server holds no model definition named "probe-model", so the request was not applied. Apply again.`,
			},
		},
		{
			// The code of an object that is gone, about the secret. Nothing
			// could be gone yet of what the create is for.
			name: "a secret the server does not have: said of the secret", config: definitionConfig(attributes{"secret_id": noSuchSecret}),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, secretNotFound(t))
			},
			wantRequests: []string{strings.Replace(definitionCreateLine, probeGatewaySecret, noSuchSecret, 1)},
			wantErrors: []string{
				"The gateway secret does not exist", `The server has no gateway secret with the id "` + noSuchSecret + `", which is what secret_id names.`,
				"A model definition is called with a secret of its own workspace.", "Nothing was created.",
			},
			wantAbsent: []string{"RESOURCE_DOES_NOT_EXIST"},
		},
		{
			name: "a secret the workspace does not have", workspaces: true, config: definitionConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, secretNotFound(t))
			},
			wantRequests: []string{definitionCreateLine + " [in team-a]"},
			wantErrors:   []string{`The server has no gateway secret with the id "` + probeGatewaySecret + `" in the workspace "team-a"`},
		},
		{
			name: "refused: it may be the secret of somebody else", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{definitionCreateLine},
			wantErrors: []string{
				"Cannot create the model definition", "The server refuses this to the provider's user.",
				"A model definition can also only name a gateway secret that the provider's user may use",
			},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "a value the database does not take: without its words", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-model-definition-name-too-long-postgres.json")).
					on(definitionListRoute, emptyObject(t))
			},
			wantRequests: []string{definitionCreateLine, definitionList},
			wantErrors:   []string{"Cannot create the model definition", "The database of the MLflow server refused to store the model definition."},
			wantAbsent:   []string{"character varying", "psycopg"},
		},
		{
			name: "a workspace the server does not have", workspaces: true, config: definitionConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, refusedWith(t, http.StatusNotFound, "workspace-not-found.json"))
			},
			wantRequests: []string{definitionCreateLine + " [in team-a]"},
			wantErrors:   []string{"Cannot create the model definition", "The workspace is the one the workspace attribute of this resource names."},
			wantAbsent:   []string{"The gateway secret does not exist"},
		},
		{
			name: "a gateway that is switched off, as the answer says", config: definitionConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(definitionCreateRoute, gatewayOff(t))
			},
			wantRequests: []string{definitionCreateLine},
			wantErrors:   []string{"Cannot create the model definition", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(gatewayDefinitionType, nil, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestGatewayModelDefinitionRead(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		answer     func(t *testing.T) answer
		// wantState nil: the model definition left the state.
		wantState   attributes
		wantRequest string
		// wantErrors are errors, after which the state is what it was.
		wantErrors []string
		wantAbsent []string
	}{
		{name: "as it was", state: definitionProbe(nil), answer: definitionFound, wantState: definitionProbe(nil)},
		{
			name: "changed on the server", state: definitionProbe(nil),
			answer:    func(t *testing.T) answer { return ok(recorded(t, "gateway-model-definition-update.json")) },
			wantState: definitionUpdated(nil),
		},
		{
			// Its secret was deleted. That is a change the plan shows, and
			// nothing like a model definition that is gone.
			name: "without a secret: in the state, without one", state: definitionProbe(nil),
			answer: func(t *testing.T) answer {
				return ok(recorded(t, "gateway-model-definition-get-without-secret.json"))
			},
			wantState: definitionUpdated(attributes{"secret_id": nil}),
		},
		{
			name: "after an import: completed", state: imported(definitionProbe(nil), probeDefinition),
			answer: definitionFound, wantState: definitionProbe(nil),
		},
		{
			name: "in the workspace of the state", workspaces: true, state: definitionProbe(attributes{"workspace": "team-a"}),
			answer: definitionFound, wantState: definitionProbe(attributes{"workspace": "team-a"}),
			wantRequest: definitionRead + " [in team-a]",
		},
		{name: "gone", state: definitionProbe(nil), answer: definitionNotFound},
		{
			name: "the 404 page of a proxy is not gone", state: definitionProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "missing-route.html") },
			wantState: definitionProbe(nil), wantErrors: []string{"Cannot read the model definition", "HTTP 404"},
		},
		{
			name: "refused is not gone", state: definitionProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantState: definitionProbe(nil),
			wantErrors: []string{
				"Cannot read the model definition", "can change only the model definitions it created or was granted access to",
				"If the model definition is gone", "terraform state rm <address>",
			},
		},
		{
			// The read that completes an import is about nothing that is in
			// the state yet.
			name: "refused after an import: nothing about a state", state: imported(definitionProbe(nil), probeDefinition),
			answer:     func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantState:  imported(definitionProbe(nil), probeDefinition),
			wantErrors: []string{"Cannot read the model definition", "Permission denied"},
			wantAbsent: []string{"state rm", "If the model definition is gone", "Terraform state"},
		},
		{
			name: "a workspace that is missing is not gone", workspaces: true, state: definitionProbe(attributes{"workspace": "team-a"}),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			wantState: definitionProbe(attributes{"workspace": "team-a"}), wantRequest: definitionRead + " [in team-a]",
			wantErrors: []string{"Cannot read the model definition", "The model definition is kept in the Terraform state."},
		},
		{
			name: "a gateway that is switched off is not gone", state: definitionProbe(nil), answer: gatewayOff,
			wantState: definitionProbe(nil), wantErrors: []string{"Cannot read the model definition", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(definitionGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(gatewayDefinitionType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			request := tc.wantRequest
			if request == "" {
				request = definitionRead
			}
			wantRequests(t, server, request)
		})
	}
}

func TestGatewayModelDefinitionUpdate(t *testing.T) {
	updated := func(t *testing.T) answer { return ok(recorded(t, "gateway-model-definition-update.json")) }
	everything := attributes{
		"name": "probe-model-renamed", "secret_id": probeOtherSecret, "llm_provider": "openai", "model_name": "probe-other-model-name",
	}
	rename := definitionUpdateLine(`"name":"probe-second"`)
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		config     attributes
		update     func(t *testing.T) answer
		// read answers the read that follows; the last one for every later.
		read []func(t *testing.T) answer
		list func(t *testing.T) answer // nil: not asked for
		// wantState is the new state; after an error it is the old one.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "all four arguments, in place", state: definitionProbe(nil), config: definitionConfig(everything),
			update: updated, read: []func(t *testing.T) answer{updated}, wantState: definitionUpdated(nil),
			wantRequests: []string{
				definitionUpdateLine(`"name":"probe-model-renamed"`, `"secret_id":"`+probeOtherSecret+`"`, `"provider":"openai"`,
					`"model_name":"probe-other-model-name"`),
				definitionRead,
			},
		},
		{
			name: "one alone: nothing else is sent", workspaces: true, state: definitionProbe(attributes{"workspace": "team-a"}),
			config: definitionConfig(attributes{"model_name": "probe-other-model-name", "workspace": "team-a"}),
			update: updated, read: []func(t *testing.T) answer{updated}, wantState: definitionUpdated(attributes{"workspace": "team-a"}),
			wantRequests: []string{
				definitionUpdateLine(`"model_name":"probe-other-model-name"`) + " [in team-a]", definitionRead + " [in team-a]",
			},
		},
		{
			// The secret was deleted behind Terraform's back: the state has
			// none, and the one of the configuration is sent.
			name: "a model definition without a secret gets its secret back", state: definitionProbe(attributes{"secret_id": nil}),
			config: definitionConfig(nil), update: definitionFound, read: []func(t *testing.T) answer{definitionFound},
			wantState:    definitionProbe(nil),
			wantRequests: []string{definitionUpdateLine(`"secret_id":"` + probeGatewaySecret + `"`), definitionRead},
		},
		{
			name: "a name that is taken: the holder by its id, and the state keeps the old name", workspaces: true,
			state:  definitionProbe(attributes{"workspace": "team-a"}),
			config: definitionConfig(attributes{"name": "probe-second", "workspace": "team-a"}),
			update: func(t *testing.T) answer {
				return refusedWith(t, http.StatusBadRequest, "gateway-model-definition-already-exists.json")
			},
			list:         definitionsListed,
			wantRequests: []string{rename + " [in team-a]", definitionList + " [in team-a]"},
			wantErrors: []string{
				"The name is in use", `The model definition "probe-model" cannot be renamed to "probe-second"`,
				`that name belongs to another model definition in the workspace "team-a", with the id d-fa8a4681a913415aba442ed50a241f26.`,
				"Nothing was changed, and the Terraform state keeps the old name.",
			},
		},
		{
			name: "a name that is taken, and the holder cannot be looked up", state: definitionProbe(nil),
			config: definitionConfig(attributes{"name": "probe-second"}),
			update: func(t *testing.T) answer {
				return refusedWith(t, http.StatusBadRequest, "gateway-model-definition-already-exists.json")
			},
			list:         func(*testing.T) answer { return badGateway },
			wantRequests: []string{rename, definitionList},
			wantErrors:   []string{"Cannot change the model definition", "because the name is taken", "looked for the holder of the name, and that failed"},
		},
		{
			name: "a name that is taken, and nothing holds it any more", state: definitionProbe(nil),
			config: definitionConfig(attributes{"name": "probe-second"}),
			update: func(t *testing.T) answer {
				return refusedWith(t, http.StatusBadRequest, "gateway-model-definition-already-exists.json")
			},
			list:         emptyObject,
			wantRequests: []string{rename, definitionList},
			wantErrors:   []string{`The server answered that the name "probe-second" is taken`, "Apply again."},
		},
		{
			// "Not found" for a secret: the model definition is read, and is
			// there, so it stays in the state.
			name: "a secret the server does not have: said of the secret", state: definitionProbe(nil),
			config: definitionConfig(attributes{"secret_id": noSuchSecret}), update: secretNotFound,
			read:         []func(t *testing.T) answer{definitionFound},
			wantRequests: []string{definitionUpdateLine(`"secret_id":"` + noSuchSecret + `"`), definitionRead},
			wantErrors: []string{
				"The gateway secret does not exist", `The server has no gateway secret with the id "` + noSuchSecret + `"`,
				"The model definition was not changed.",
			},
			wantAbsent: []string{"Plan again", "removed on the server"},
		},
		{
			name: "gone since the plan: the read says so", state: definitionProbe(nil),
			config: definitionConfig(attributes{"secret_id": probeOtherSecret}), update: definitionNotFound,
			read:         []func(t *testing.T) answer{definitionNotFound},
			wantRequests: []string{definitionUpdateLine(`"secret_id":"` + probeOtherSecret + `"`), definitionRead},
			wantErrors: []string{
				"Cannot change the model definition", "The model definition was removed on the server since the plan was made.", "Plan again",
			},
			wantAbsent: []string{"The gateway secret does not exist"},
		},
		{
			name: "not found, and the read that would tell of what fails", state: definitionProbe(nil),
			config: definitionConfig(attributes{"secret_id": probeOtherSecret}), update: secretNotFound,
			read:         []func(t *testing.T) answer{func(*testing.T) answer { return badGateway }},
			wantRequests: []string{definitionUpdateLine(`"secret_id":"` + probeOtherSecret + `"`), definitionRead},
			wantErrors: []string{
				"Cannot change the model definition",
				"That is the answer for a model definition that is gone and for a secret the server does not have.",
				"to tell which, and that failed",
			},
		},
		{
			name: "the answer is lost: the state stays", state: definitionProbe(nil), config: definitionConfig(everything),
			update: func(*testing.T) answer { return badGateway },
			wantRequests: []string{definitionUpdateLine(`"name":"probe-model-renamed"`, `"secret_id":"`+probeOtherSecret+`"`,
				`"provider":"openai"`, `"model_name":"probe-other-model-name"`)},
			wantErrors: []string{"The change of the model definition was not confirmed", "The Terraform state was not changed.", "Apply again"},
		},
		{
			name: "refused, with another secret: it may be the secret of somebody else", state: definitionProbe(nil),
			config:       definitionConfig(attributes{"secret_id": probeOtherSecret}),
			update:       func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantRequests: []string{definitionUpdateLine(`"secret_id":"` + probeOtherSecret + `"`)},
			wantErrors:   []string{"Cannot change the model definition", "Permission denied", "that the provider's user may use"},
		},
		{
			name: "refused, with the same secret", state: definitionProbe(nil), config: definitionConfig(attributes{"model_name": "other"}),
			update:       func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantRequests: []string{definitionUpdateLine(`"model_name":"other"`)},
			wantErrors:   []string{"Cannot change the model definition", "Permission denied"},
			wantAbsent:   []string{"that the provider's user may use"},
		},
		{
			name: "a gateway that is switched off", state: definitionProbe(nil), config: definitionConfig(attributes{"model_name": "other"}),
			update:       gatewayOff,
			wantRequests: []string{definitionUpdateLine(`"model_name":"other"`)},
			wantErrors:   []string{"Cannot change the model definition", gatewayOffByAnswer},
		},
		{
			name: "changed and not read back", state: definitionProbe(nil), config: definitionConfig(attributes{"model_name": "other"}),
			update: updated, read: []func(t *testing.T) answer{func(*testing.T) answer { return badGateway }},
			wantRequests: []string{definitionUpdateLine(`"model_name":"other"`), definitionRead},
			wantErrors:   []string{"The model definition was changed and could not be read"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(definitionUpdateRoute, tc.update(t))
			answers := make([]answer, len(tc.read))
			for i, read := range tc.read {
				answers[i] = read(t)
			}
			if len(answers) > 0 {
				server.on(definitionGetRoute, answers...)
			}
			if tc.list != nil {
				server.on(definitionListRoute, tc.list(t))
			}
			state, diagnostics := server.configured(nil).apply(gatewayDefinitionType, tc.state, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			want := tc.wantState
			if len(tc.wantErrors) > 0 {
				// An update that fails hands back the state it was given.
				want = tc.state
			}
			wantState(t, state, want)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestGatewayModelDefinitionDelete(t *testing.T) {
	inUse := func(t *testing.T) answer {
		return refusedWith(t, http.StatusInternalServerError, "gateway-model-definition-in-use.json")
	}
	// Both endpoints of gateway-endpoint-list.json use this model definition,
	// and each routes to it once: named once each, whatever the linkage type.
	const used = "d-167d1d5548bb4dee8dcb56cc515c2f21"
	usedState := definitionProbe(attributes{"id": used, "name": "probe-second"})
	usedDelete := strings.Replace(definitionDeleteLine, probeDefinition, used, 1)
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		deleted    func(t *testing.T) answer
		read       func(t *testing.T) answer // nil: not asked for
		endpoints  func(t *testing.T) answer // nil: not asked for
		// wantRequests is what is sent; the delete alone when empty.
		wantRequests []string
		wantErrors   []string // empty: destroyed
		wantAbsent   []string
	}{
		{name: "deleted", state: definitionProbe(nil), deleted: emptyAnswer},
		{
			name: "in the workspace of the state", workspaces: true, state: definitionProbe(attributes{"workspace": "team-a"}),
			deleted: emptyAnswer, wantRequests: []string{definitionDeleteLine + " [in team-a]"},
		},
		{name: "gone already", state: definitionProbe(nil), deleted: definitionNotFound},
		{
			// The status of a fault of the server, and a refusal: sent once,
			// nothing that may have been applied, and the endpoints by name.
			name: "an endpoint uses it: refused, with the endpoint", state: usedState, deleted: inUse,
			endpoints:    func(t *testing.T) answer { return ok(recorded(t, "gateway-endpoint-list.json")) },
			wantRequests: []string{usedDelete, endpointList},
			wantErrors: []string{
				"The model definition is still attached to an endpoint",
				"HTTP 500 INVALID_STATE: Cannot delete model definition that is currently in use by endpoints. Detach it from all endpoints first.",
				`Nothing was changed: the model definition "probe-second" (` + used + ") is as it was.",
				`It is attached to: "probe-endpoint" (e-26de4026fc9943249e5b5996aa37af82), ` +
					`"probe-minimal" (e-53dc981f5c0443e3bb66c0785fba3c3a).`,
			},
			wantAbsent: []string{"may have applied", "Whether the model definition is deleted"},
		},
		{
			name: "an endpoint uses it, and the server lists none that does", state: definitionProbe(nil), deleted: inUse,
			endpoints:    func(t *testing.T) answer { return ok(recorded(t, "gateway-endpoint-list.json")) },
			wantRequests: []string{definitionDeleteLine, endpointList},
			wantErrors: []string{
				"The model definition is still attached to an endpoint", "The server lists no endpoint that uses it now", "Destroy again.",
			},
			wantAbsent: []string{"probe-endpoint"},
		},
		{
			name: "an endpoint uses it, and the list of the endpoints fails", workspaces: true,
			state: definitionProbe(attributes{"workspace": "team-a"}), deleted: inUse,
			endpoints:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantRequests: []string{definitionDeleteLine + " [in team-a]", endpointList + " [in team-a]"},
			wantErrors: []string{
				"The model definition is still attached to an endpoint", "Nothing was changed",
				"asked the server which endpoints use it, and that failed", "Permission denied",
			},
		},
		{
			name: "refused, and the model definition is there", state: definitionProbe(nil),
			deleted:      func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			read:         definitionFound,
			wantRequests: []string{definitionDeleteLine, definitionRead},
			wantErrors:   []string{"Cannot delete the model definition", "Permission denied", "The model definition is still there."},
		},
		{
			// The auth app answers a user who is not an administrator in
			// this way for a model definition that is gone as well.
			name: "refused, and the model definition is gone", state: definitionProbe(nil),
			deleted:      func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			read:         definitionNotFound,
			wantRequests: []string{definitionDeleteLine, definitionRead},
		},
		{
			name: "the answer is lost, and the model definition is gone", state: definitionProbe(nil),
			deleted: func(*testing.T) answer { return badGateway }, read: definitionNotFound,
			wantRequests: []string{definitionDeleteLine, definitionRead},
		},
		{
			name: "the answer is lost, and the read too", state: definitionProbe(nil),
			deleted: func(*testing.T) answer { return badGateway }, read: func(*testing.T) answer { return badGateway },
			wantRequests: []string{definitionDeleteLine, definitionRead},
			wantErrors:   []string{"Whether the model definition is deleted is not known, because reading it failed too"},
			wantAbsent:   []string{"still there"},
		},
		{
			name: "a gateway that is switched off", state: definitionProbe(nil), deleted: gatewayOff,
			wantErrors: []string{"Cannot delete the model definition", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(definitionDeleteRoute, tc.deleted(t))
			if tc.read != nil {
				server.on(definitionGetRoute, tc.read(t))
			}
			if tc.endpoints != nil {
				server.on(endpointListRoute, tc.endpoints(t))
			}
			state, diagnostics := server.configured(nil).destroy(gatewayDefinitionType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			want := tc.state
			if len(tc.wantErrors) == 0 {
				want = nil
			}
			wantState(t, state, want)
			requests := tc.wantRequests
			if len(requests) == 0 {
				requests = []string{definitionDeleteLine}
			}
			wantRequests(t, server, requests...)
		})
	}
}

func TestGatewayModelDefinitionImport(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		id         string
		wantState  attributes
		wantError  string
	}{
		{name: "by the id", id: probeDefinition, wantState: attributes{"id": probeDefinition}},
		{
			name: "with a workspace in front", workspaces: true, id: "team-a/" + probeDefinition,
			wantState: attributes{"id": probeDefinition, "workspace": "team-a"},
		},
		{name: "by a name", id: "probe-model", wantError: "A model definition cannot be imported by its name."},
		{name: "by the id of a secret", id: probeGatewaySecret, wantError: "Expected the id of the model definition"},
		{name: "a slash too many", workspaces: true, id: "a/b/" + probeDefinition, wantError: "Invalid import ID"},
		{
			name: "a workspace on a server without them", id: "team-a/" + probeDefinition,
			wantError: "Import the model definition by its id alone: " + probeDefinition,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(gatewayDefinitionType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			for name, want := range tc.wantState {
				if got := state[name]; got != want {
					t.Errorf("imported %s = %#v, want %#v", name, got, want)
				}
			}
			wantRequests(t, server)
		})
	}
}

func TestGatewayModelDefinitionPlan(t *testing.T) {
	const workspacePath = `AttributeName("workspace")`
	tests := []struct {
		name         string
		workspaces   bool
		provider     string
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantRequests []string
		wantError    string
	}{
		{
			name: "created", config: definitionConfig(nil),
			want: attributes{"name": "probe-model", "id": unknown{}, "created_at": unknown{}, "workspace": unknown{}},
		},
		{name: "nothing to do", state: definitionProbe(nil), config: definitionConfig(nil), want: definitionProbe(nil)},
		{
			name: "all four arguments change in place", state: definitionProbe(nil),
			config: attributes{"name": "other", "secret_id": probeOtherSecret, "llm_provider": "openai", "model_name": "gpt"},
			want:   definitionProbe(attributes{"name": "other", "secret_id": probeOtherSecret, "llm_provider": "openai", "model_name": "gpt"}),
		},
		{
			// Its secret is replaced in the same apply.
			name: "a secret that is not known yet: in place", state: definitionProbe(nil), config: definitionConfig(attributes{"secret_id": unknown{}}),
			want: definitionProbe(attributes{"secret_id": unknown{}}),
		},
		{
			name:  "a model definition without a secret is planned to get the one of the configuration",
			state: definitionProbe(attributes{"secret_id": nil}), config: definitionConfig(nil), want: definitionProbe(nil),
		},
		{
			name: "another workspace: a replacement", workspaces: true, state: definitionProbe(attributes{"workspace": "team-a"}),
			config: definitionConfig(attributes{"workspace": "team-b"}), wantReplaces: []string{workspacePath},
		},
		{
			name: "the provider was pointed at another workspace: a replacement", workspaces: true, provider: "team-b",
			state: definitionProbe(attributes{"workspace": "team-a"}), config: definitionConfig(nil),
			wantReplaces: []string{workspacePath}, wantRequests: []string{"/version [in team-b]"},
		},
		{
			name: "a workspace on a server without them", config: definitionConfig(attributes{"workspace": "team-a"}),
			wantError: "runs without workspaces",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			plan, diagnostics := server.configured(settings).plan(gatewayDefinitionType, tc.state, tc.config)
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
			if fmt.Sprint(plan.replaces) != fmt.Sprint(tc.wantReplaces) {
				t.Errorf("the plan replaces because of %v, want %v", plan.replaces, tc.wantReplaces)
			}
		})
	}
}

func TestGatewayModelDefinitionSchema(t *testing.T) {
	t.Parallel()
	var managed resource.SchemaResponse
	newGatewayModelDefinitionResource().Schema(t.Context(), resource.SchemaRequest{}, &managed)
	got := map[string]flags{}
	for name, attribute := range managed.Schema.Attributes {
		got[name] = flags{attribute.IsRequired(), attribute.IsOptional(), attribute.IsComputed(), attribute.IsSensitive()}
		if attribute.IsWriteOnly() {
			t.Errorf("%s is write-only", name)
		}
	}
	// Without secret_name, which is an attribute of the secret; and without
	// last_updated_at, created_by and last_updated_by, as for the secret.
	want := map[string]flags{
		"id":           {computed: true},
		"name":         {required: true},
		"secret_id":    {required: true},
		"llm_provider": {required: true},
		"model_name":   {required: true},
		"workspace":    {optional: true, computed: true},
		"created_at":   {computed: true},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the model definition has\n  %v\nwant\n  %v", got, want)
	}
}

// What `terraform validate` says about a model definition, without a
// server. An empty text in an update is no change to MLflow, so none of the
// four arguments can be one, or blank.
func TestValidateGatewayModelDefinitionConfig(t *testing.T) {
	t.Parallel()
	const blank = "The value must not be empty or only white space."
	tests := []struct {
		name    string
		config  attributes
		wantErr string // empty: valid
	}{
		{name: "the example", config: definitionConfig(nil)},
		{
			name: "texts the server validates nothing of",
			config: definitionConfig(attributes{
				"name": " md 8 with spaces/slash:* ", "llm_provider": "open ai/ü", "model_name": "gpt 4o/mini:ü 日本", "secret_id": "anything",
			}),
		},
		{
			name: "the longest of each",
			config: definitionConfig(attributes{
				"name": strings.Repeat("ü", 255), "llm_provider": strings.Repeat("ü", 64), "model_name": strings.Repeat("ü", 256),
			}),
		},
		{name: "values that are not known yet", config: attributes{"name": unknown{}, "secret_id": unknown{}, "llm_provider": unknown{}, "model_name": unknown{}}},
		{name: "an empty name", config: definitionConfig(attributes{"name": ""}), wantErr: blank},
		{name: "a blank name", config: definitionConfig(attributes{"name": " \t"}), wantErr: blank},
		{name: "an empty secret_id", config: definitionConfig(attributes{"secret_id": ""}), wantErr: blank},
		{name: "a blank provider", config: definitionConfig(attributes{"llm_provider": "  "}), wantErr: blank},
		{name: "an empty model name", config: definitionConfig(attributes{"model_name": ""}), wantErr: blank},
		{
			name: "a name longer than its column", config: definitionConfig(attributes{"name": strings.Repeat("n", 256)}),
			wantErr: "Attribute name UTF-8 character count must be at most 255, got: 256",
		},
		{
			name: "a provider longer than its column", config: definitionConfig(attributes{"llm_provider": strings.Repeat("p", 65)}),
			wantErr: "Attribute llm_provider UTF-8 character count must be at most 64, got: 65",
		},
		{
			name: "a model name longer than its column", config: definitionConfig(attributes{"model_name": strings.Repeat("m", 257)}),
			wantErr: "Attribute model_name UTF-8 character count must be at most 256, got: 257",
		},
	}
	mlflow := newProtocol(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diagnostics := mlflow.validateResource(gatewayDefinitionType, tc.config)
			if tc.wantErr == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantErr)
		})
	}
}
