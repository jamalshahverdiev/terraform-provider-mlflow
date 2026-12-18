package provider

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
)

// gatewayLookupCase is one of the three data sources of the gateway, with an
// object of the recorded answers that can be found by its id and by its
// name.
type gatewayLookupCase struct {
	typeName, noun, keeper string
	id, name               string
	getRoute, listRoute    string
	read, list             string
	found, listed          string // recorded answers
	notFound               string
	// want is the state for the object, in the default workspace.
	want attributes
}

func gatewayLookupCases() []gatewayLookupCase {
	return []gatewayLookupCase{
		{
			typeName: "mlflow_gateway_endpoint", noun: "endpoint", keeper: "an endpoint",
			id: probeGatewayEndpoint, name: "probe-endpoint",
			getRoute: endpointGetRoute, listRoute: endpointListRoute, read: endpointRead, list: endpointList,
			found: "gateway-endpoint-get.json", listed: "gateway-endpoint-list.json", notFound: "gateway-endpoint-not-found.json",
			// Every tag, and the models as the server returns them.
			want: endpointTagged(nil),
		},
		{
			typeName: "mlflow_gateway_model_definition", noun: "model definition", keeper: "a model definition",
			id: probeDefinition, name: "probe-model-renamed",
			getRoute: definitionGetRoute, listRoute: definitionListRoute, read: definitionRead, list: definitionList,
			found: "gateway-model-definition-update.json", listed: "gateway-model-definition-list.json",
			notFound: "gateway-model-definition-not-found.json", want: definitionUpdated(nil),
		},
		{
			typeName: "mlflow_gateway_secret", noun: "gateway secret", keeper: "a gateway secret",
			id: probeGatewaySecret, name: "probe-bedrock",
			getRoute: secretGetRoute, listRoute: secretListRoute, read: secretRead, list: secretList,
			found: "gateway-secret-create.json", listed: "gateway-secret-list.json", notFound: "gateway-secret-not-found.json",
			// The keys of the value, which are names, and nothing else of it.
			want: attributes{
				"id": probeGatewaySecret, "name": "probe-bedrock", "llm_provider": "bedrock", "workspace": "default",
				"auth_config":       map[string]string{"auth_mode": "access_keys", "aws_region_name": "us-east-1"},
				"secret_value_keys": []string{"aws_access_key_id", "aws_secret_access_key"}, "created_at": int64(1797584278750),
			},
		},
	}
}

func TestGatewayDataSourcesRead(t *testing.T) {
	for _, source := range gatewayLookupCases() {
		inWorkspace := func(workspace string) attributes {
			state := maps.Clone(source.want)
			state["workspace"] = workspace
			return state
		}
		found := func(t *testing.T) answer { return ok(recorded(t, source.found)) }
		listed := func(t *testing.T) answer { return ok(recorded(t, source.listed)) }
		gone := func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, source.notFound) }
		refused := func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") }
		const elsewhere = "x-00000000000000000000000000000000"
		tests := []struct {
			name       string
			workspaces bool
			gatewayOff bool
			config     attributes
			get, list  func(t *testing.T) answer // nil: not asked for
			wantState  attributes
			// wantRequests is what is sent after the server is known.
			wantRequests []string
			wantErrors   []string
			wantAbsent   []string
		}{
			{
				name: "by its id", config: attributes{"id": source.id}, get: found,
				wantState: source.want, wantRequests: []string{source.read},
			},
			{
				// The server reads an object of the gateway by its id, so the
				// name is looked for in the list and the object read then.
				name: "by its name: through the list", config: attributes{"name": source.name}, get: found, list: listed,
				wantState: source.want, wantRequests: []string{source.list, source.read},
			},
			{
				name: "in a workspace the data source names", workspaces: true,
				config: attributes{"name": source.name, "workspace": "team-a"}, get: found, list: listed,
				wantState:    inWorkspace("team-a"),
				wantRequests: []string{source.list + " [in team-a]", source.read + " [in team-a]"},
			},
			{
				name: "no object has the id", config: attributes{"id": source.id}, get: gone, wantRequests: []string{source.read},
				wantErrors: []string{"No such " + source.noun, fmt.Sprintf("has no %s with the id %q.", source.noun, source.id)},
			},
			{
				name: "no object has the name", workspaces: true, config: attributes{"name": "nobody-has-this"}, list: listed,
				wantRequests: []string{source.list},
				wantErrors: []string{
					"No such " + source.noun, fmt.Sprintf(`has no %s named "nobody-has-this" in the workspace "default".`, source.noun),
				},
			},
			{
				name: "no object at all", config: attributes{"name": source.name}, list: emptyObject, wantRequests: []string{source.list},
				wantErrors: []string{"No such " + source.noun},
			},
			{
				name: "listed, and gone when it is read", config: attributes{"name": source.name}, get: gone, list: listed,
				wantRequests: []string{source.list, source.read}, wantErrors: []string{"No such " + source.noun},
			},
			{
				// Under the basic-auth app on a server with workspaces the
				// lists show what the user may not read. It is there, and the
				// data source does not hand it out.
				name: "listed, and the read is refused: said as that, and not as missing", workspaces: true,
				config: attributes{"name": source.name, "workspace": "team-a"}, get: refused, list: listed,
				wantRequests: []string{source.list + " [in team-a]", source.read + " [in team-a]"},
				wantErrors: []string{
					"The " + source.noun + " cannot be read",
					fmt.Sprintf(`The server lists %s named %q in the workspace "team-a", with the id %s, and refuses the provider's `+
						"user to read it", source.keeper, source.name, source.id),
					"An administrator can grant access to it.",
				},
				wantAbsent: []string{"No such", "has no " + source.noun},
			},
			{
				// The answer for what belongs to somebody else and for what
				// does not exist, on a server with workspaces.
				name: "by its id, and refused: not called missing", config: attributes{"id": source.id}, get: refused,
				wantRequests: []string{source.read},
				wantErrors: []string{
					"Cannot read the " + source.noun, "Permission denied", "answers in the same words for " + source.keeper + " that no longer exists",
				},
				wantAbsent: []string{"No such", "state rm"},
			},
			{
				name: "the list is refused", config: attributes{"name": source.name}, list: refused, wantRequests: []string{source.list},
				wantErrors: []string{"Cannot list the ", "Permission denied"},
			},
			{
				name: "a workspace the server does not have", workspaces: true, config: attributes{"id": source.id, "workspace": "team-a"},
				get:          func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
				wantRequests: []string{source.read + " [in team-a]"},
				wantErrors:   []string{"Cannot read the " + source.noun, "The workspace is the one the workspace attribute of this data source names."},
				wantAbsent:   []string{"No such"},
			},
			{
				name: "a workspace on a server without them", config: attributes{"id": source.id, "workspace": "team-a"},
				wantErrors: []string{"The server runs without workspaces"},
			},
			{
				name: "the default workspace on a server without them", config: attributes{"id": source.id, "workspace": "default"}, get: found,
				wantState: source.want, wantRequests: []string{source.read},
			},
			{
				name: "an id of another form is the server's to judge", config: attributes{"id": elsewhere}, get: gone,
				wantRequests: []string{strings.Replace(source.read, source.id, elsewhere, 1)},
				wantErrors:   []string{"No such " + source.noun},
			},
			{
				name: "a gateway that is switched off, as the server says of itself: nothing is sent", gatewayOff: true,
				config: attributes{"name": source.name}, wantErrors: []string{"The MLflow server does not support this", gatewayOffByInfo},
			},
			{
				// A server that does not report the switch, and has it.
				name: "a gateway that is switched off, as the answer to the list says", config: attributes{"name": source.name},
				list: gatewayOff, wantRequests: []string{source.list},
				wantErrors: []string{"Cannot list the ", gatewayOffByAnswer}, wantAbsent: []string{"No such", "NOT_IMPLEMENTED"},
			},
			{
				name: "a gateway that is switched off, as the answer to the read says", config: attributes{"id": source.id},
				get: gatewayOff, wantRequests: []string{source.read},
				wantErrors: []string{"Cannot read the " + source.noun, gatewayOffByAnswer}, wantAbsent: []string{"No such"},
			},
		}
		for _, tc := range tests {
			t.Run(source.noun+": "+tc.name, func(t *testing.T) {
				server := &scripted{t: t, workspaces: tc.workspaces, gatewayOff: tc.gatewayOff}
				if tc.get != nil {
					server.on(source.getRoute, tc.get(t))
				}
				if tc.list != nil {
					server.on(source.listRoute, tc.list(t))
				}
				state, diagnostics := server.configured(nil).data(source.typeName, tc.config)
				wantDiagnostics(t, diagnostics, tc.wantErrors...)
				wantAbsent(t, diagnostics, tc.wantAbsent...)
				if len(tc.wantErrors) == 0 {
					wantState(t, state, tc.wantState)
				}
				wantRequests(t, server, tc.wantRequests...)
				// What the server shows in the place of a value of a secret is
				// most of a short one, and is in no state.
				for _, mask := range []string{"acc...robe", "sec...robe", "masked"} {
					if strings.Contains(state.String(), mask) || strings.Contains(texts(diagnostics), mask) {
						t.Errorf("%q is in the state or in a diagnostic:\n%s\n%s", mask, state, texts(diagnostics))
					}
				}
			})
		}
	}
}

// The data source of an endpoint has every tag, which a resource has not: a
// resource leaves the tags of MLflow's own namespace alone unless the
// configuration names them, and has null where the configuration has no
// tags. A data source has no configuration to go by.
func TestGatewayEndpointDataSourceHasEveryTag(t *testing.T) {
	const recordedKey, ownKey = `"key": "team"`, `"key": "mlflow.note"`
	tests := []struct {
		name     string
		recorded string
		// renamed gives the tag of the recorded answer a key of MLflow's own
		// namespace: a real server returns such a tag in the list of the
		// tags, like any other.
		renamed bool
		want    attributes
	}{
		{
			name: "a tag of MLflow's own namespace", recorded: "gateway-endpoint-get.json", renamed: true,
			want: endpointTagged(attributes{"tags": map[string]string{"mlflow.note": "ml", "empty": ""}}),
		},
		{
			name: "no tag: an empty map, and not null", recorded: "gateway-endpoint-create.json",
			want: endpointProbe(attributes{"tags": map[string]string{}}),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t}
			answer := recorded(t, tc.recorded)
			if tc.renamed {
				if !strings.Contains(answer, recordedKey) {
					t.Fatalf("%s has no tag with %s to rename", tc.recorded, recordedKey)
				}
				answer = strings.Replace(answer, recordedKey, ownKey, 1)
			}
			server.on(endpointGetRoute, ok(answer))
			state, diagnostics := server.configured(nil).data(gatewayEndpointType, attributes{"id": probeGatewayEndpoint})
			wantDiagnostics(t, diagnostics)
			wantState(t, state, tc.want)
			wantRequests(t, server, endpointRead)
		})
	}
}

func TestGatewayDataSourcesValidate(t *testing.T) {
	for _, source := range gatewayLookupCases() {
		tests := []struct {
			name    string
			config  attributes
			wantErr string
		}{
			{name: "an id", config: attributes{"id": source.id}},
			{name: "a name", config: attributes{"name": source.name}},
			{name: "a name and a workspace", config: attributes{"name": source.name, "workspace": "team-a"}},
			{name: "an id that is not known yet", config: attributes{"id": unknown{}}},
			{name: "both", config: attributes{"id": source.id, "name": source.name}, wantErr: "Exactly one of these attributes must be configured: [id,name]"},
			{name: "neither", config: attributes{}, wantErr: "Exactly one of these attributes must be configured: [id,name]"},
			{name: "an empty name", config: attributes{"name": ""}, wantErr: "string length must be at least 1"},
			{name: "an empty id", config: attributes{"id": ""}, wantErr: "string length must be at least 1"},
			{name: "an empty workspace", config: attributes{"id": source.id, "workspace": ""}, wantErr: "string length must be at least 1"},
		}
		for _, tc := range tests {
			t.Run(source.noun+": "+tc.name, func(t *testing.T) {
				diagnostics := newProtocol(t).validateDataSource(source.typeName, tc.config)
				if tc.wantErr == "" {
					wantDiagnostics(t, diagnostics)
					return
				}
				wantDiagnostics(t, diagnostics, tc.wantErr)
			})
		}
	}
}
