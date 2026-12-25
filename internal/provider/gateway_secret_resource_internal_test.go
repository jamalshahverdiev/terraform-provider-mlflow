package provider

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

const (
	gatewaySecretType = "mlflow_gateway_secret"

	// The secret of gateway-secret-create.json.
	probeGatewaySecret = "s-5c91f4aca74c46a2aa4b3941065e8262"

	gatewayRoute      = " /api/3.0/mlflow/gateway/"
	secretCreateRoute = "POST" + gatewayRoute + "secrets/create"
	secretGetRoute    = "GET" + gatewayRoute + "secrets/get"
	secretUpdateRoute = "POST" + gatewayRoute + "secrets/update"
	secretDeleteRoute = "DELETE" + gatewayRoute + "secrets/delete"
	secretListRoute   = "GET" + gatewayRoute + "secrets/list"

	secretRead       = "3.0:gateway/secrets/get?secret_id=" + probeGatewaySecret
	secretList       = "3.0:gateway/secrets/list"
	secretUsers      = "3.0:gateway/model-definitions/list?secret_id=" + probeGatewaySecret
	secretDeleteLine = `DELETE 3.0:gateway/secrets/delete {"secret_id":"` + probeGatewaySecret + `"}`

	// The two values of the secret of the tests. Neither may be in any
	// diagnostic, in whole or as the server would show it.
	probeAccessKey = "an-access-key-nobody-may-see"
	probeSecretKey = "a-secret-key-nobody-may-see"

	gatewayOffByInfo = "AI Gateway secrets, model definitions and endpoints: the AI Gateway must be switched on, which is the " +
		"setting MLFLOW_ENABLE_AI_GATEWAY of the server; this server reports it switched off"
	gatewayOffByAnswer = "is switched off, which is the setting MLFLOW_ENABLE_AI_GATEWAY of the server."
)

func probeValue() map[string]string {
	return map[string]string{"aws_access_key_id": probeAccessKey, "aws_secret_access_key": probeSecretKey}
}

// secretConfig is a configuration of the secret of gateway-secret-create.json.
func secretConfig(changes attributes) attributes {
	config := attributes{
		"name": "probe-bedrock", "llm_provider": "bedrock", "secret_value_wo": probeValue(), "secret_value_wo_version": int64(7),
		"auth_config": map[string]string{"auth_mode": "access_keys", "aws_region_name": "us-east-1"},
	}
	maps.Copy(config, changes)
	return config
}

// secretProbe is the state of that secret.
func secretProbe(changes attributes) attributes {
	state := attributes{
		"id": probeGatewaySecret, "name": "probe-bedrock", "llm_provider": "bedrock", "secret_value_wo": nil,
		"secret_value_wo_version": int64(7), "secret_value_keys": []string{"aws_access_key_id", "aws_secret_access_key"},
		"auth_config": map[string]string{"auth_mode": "access_keys", "aws_region_name": "us-east-1"},
		"workspace":   "default", "created_at": int64(1797584278750),
	}
	maps.Copy(state, changes)
	return state
}

// imported is the state an import makes of an id, before the read that
// completes it: nothing but the id, and the workspace where one was named.
func imported(probe attributes, id string) attributes {
	state := attributes{}
	for name := range probe {
		state[name] = nil
	}
	state["id"] = id
	return state
}

// secretCreateLine is the request that creates that secret.
const secretCreateLine = `POST 3.0:gateway/secrets/create {"secret_name":"probe-bedrock","provider":"bedrock",` +
	`"auth_config":{"auth_mode":"access_keys","aws_region_name":"us-east-1"},` +
	`"secret_value":{"aws_access_key_id":"` + probeAccessKey + `","aws_secret_access_key":"` + probeSecretKey + `"}}`

// secretUpdateLine is an update of that secret with the members given.
func secretUpdateLine(members ...string) string {
	return `POST 3.0:gateway/secrets/update {` +
		strings.Join(append([]string{`"secret_id":"` + probeGatewaySecret + `"`}, members...), ",") + "}"
}

const probeValueMember = `"secret_value":{"aws_access_key_id":"` + probeAccessKey + `","aws_secret_access_key":"` + probeSecretKey + `"}`

func secretFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-secret-create.json"))
}

func secretNotFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "gateway-secret-not-found.json")}
}

func gatewayOff(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotImplemented, body: recorded(t, "gateway-disabled.json")}
}

func emptyObject(*testing.T) answer {
	return ok("{}")
}

// secretsListed is a list with a secret of each name. Their ids are s-held0,
// s-held1 and so on.
func secretsListed(names ...string) answer {
	listed := make([]string, len(names))
	for i, name := range names {
		listed[i] = fmt.Sprintf(`{"secret_id":"s-held%d","secret_name":%q,"masked_values":{"k":"***"},"created_at":1}`, i, name)
	}
	return ok(`{"secrets":[` + strings.Join(listed, ",") + `]}`)
}

// heldSecretRead is the read of the secret s-held<n> of such a list: what a
// create asks next, before it names the import of a holder.
func heldSecretRead(n int) string {
	return fmt.Sprintf("3.0:gateway/secrets/get?secret_id=s-held%d", n)
}

// noValue fails when a value of the secret of the tests is in a
// diagnostic, as it is or as the server would show it.
func noValue(t *testing.T, diagnostics []*tfprotov6.Diagnostic) {
	t.Helper()
	got := texts(diagnostics)
	for _, value := range probeValue() {
		for _, text := range []string{value, maskOf(value)} {
			if strings.Contains(got, text) {
				t.Errorf("the diagnostics show %q of a value of the secret:\n%s", text, got)
			}
		}
	}
}

func TestGatewaySecretCreate(t *testing.T) {
	tests := []struct {
		name         string
		workspaces   bool
		auth         bool
		gatewayOff   bool
		storeType    string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the state is what the server returns, and of the value its keys and its version", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, secretFound(t)).on(secretGetRoute, secretFound(t))
			},
			wantState: secretProbe(nil), wantRequests: []string{secretCreateLine, secretRead},
		},
		{
			name:   "every attribute of the state is the server's, and none the plan's",
			config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, secretFound(t)).on(secretGetRoute, ok(recorded(t, "gateway-secret-get-minimal.json")))
			},
			wantState: secretProbe(attributes{
				"id": "s-963fb5c3e37247dbb194af255234ae62", "name": "probe-minimal", "llm_provider": nil, "auth_config": nil,
				"secret_value_keys": []string{"api_key"}, "created_at": int64(1797584279026),
			}),
			wantRequests: []string{secretCreateLine, "3.0:gateway/secrets/get?secret_id=" + probeGatewaySecret},
		},
		{
			name:   "without a provider and an auth_config: neither is sent",
			config: attributes{"name": "probe-minimal", "secret_value_wo": map[string]string{"api_key": ""}, "secret_value_wo_version": int64(1)},
			script: func(t *testing.T, server *scripted) {
				minimal := ok(recorded(t, "gateway-secret-get-minimal.json"))
				server.on(secretCreateRoute, minimal).on(secretGetRoute, minimal)
			},
			wantState: secretProbe(attributes{
				"id": "s-963fb5c3e37247dbb194af255234ae62", "name": "probe-minimal", "llm_provider": nil, "auth_config": nil,
				"secret_value_keys": []string{"api_key"}, "created_at": int64(1797584279026), "secret_value_wo_version": int64(1),
			}),
			wantRequests: []string{
				`POST 3.0:gateway/secrets/create {"secret_name":"probe-minimal","secret_value":{"api_key":""}}`,
				"3.0:gateway/secrets/get?secret_id=s-963fb5c3e37247dbb194af255234ae62",
			},
		},
		{
			name: "in a workspace", workspaces: true, config: secretConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, secretFound(t)).on(secretGetRoute, secretFound(t))
			},
			wantState:    secretProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{secretCreateLine + " [in team-a]", secretRead + " [in team-a]"},
		},
		{
			name: "created and not read back: in the state all the same, with what the create answered", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, secretFound(t)).on(secretGetRoute, badGateway)
			},
			wantState: secretProbe(nil), wantRequests: []string{secretCreateLine, secretRead},
			wantErrors: []string{
				"The gateway secret was created and could not be read", "was created with the id " + probeGatewaySecret,
				"It is in the Terraform state.", "tainted",
			},
		},
		{
			name: "the name is taken: the holder is found in the list, and nothing is taken over", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-already-exists.json")).
					on(secretListRoute, secretsListed("another", "probe-bedrock")).on(secretGetRoute, secretFound(t))
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(1)},
			wantErrors: []string{
				"The gateway secret already exists", `A gateway secret named "probe-bedrock" already exists, with the id s-held1.`,
				"terraform import mlflow_gateway_secret.<name> s-held1", "`tofu import`", "Otherwise choose another name.",
			},
			// The name in the server's message is the one of the recording,
			// and the holder is not read out of a message.
			wantAbsent: []string{"probe-minimal", "s-held0"},
		},
		{
			// The basic-auth app lists the secrets of every user of a
			// workspace and refuses the read of those of others: the import
			// would be refused in the same way.
			name: "the name is taken by a secret the user may not read: no import command", workspaces: true,
			config: secretConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-already-exists.json")).
					on(secretListRoute, secretsListed("another", "probe-bedrock")).
					on(secretGetRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{secretCreateLine + " [in team-a]", secretList + " [in team-a]", heldSecretRead(1) + " [in team-a]"},
			wantErrors: []string{
				"The gateway secret already exists",
				`A gateway secret named "probe-bedrock" already exists in the workspace "team-a", with the id s-held1.`,
				"It cannot be imported either: the server lists it and refuses the provider's user to read it",
				"Choose another name.",
			},
			wantAbsent: []string{"terraform import", "tofu import", "To manage it here"},
		},
		{
			name: "the name is taken, and the holder is gone when it is read", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-already-exists.json")).
					on(secretListRoute, secretsListed("probe-bedrock")).on(secretGetRoute, secretNotFound(t))
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(0)},
			wantErrors:   []string{"holds none of that name when it is asked for it", "Apply again."},
			wantAbsent:   []string{"terraform import"},
		},
		{
			name: "the name is taken, and the holder cannot be read for another reason", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-already-exists.json")).
					on(secretListRoute, secretsListed("probe-bedrock")).on(secretGetRoute, badGateway)
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(0)},
			wantErrors:   []string{"Cannot create the gateway secret", "to say how to import it, and that failed", "HTTP 502"},
			wantAbsent:   []string{"terraform import"},
		},
		{
			name: "the name is taken, in a workspace", workspaces: true, config: secretConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-already-exists.json")).
					on(secretListRoute, secretsListed("probe-bedrock")).on(secretGetRoute, secretFound(t))
			},
			wantRequests: []string{secretCreateLine + " [in team-a]", secretList + " [in team-a]", heldSecretRead(0) + " [in team-a]"},
			wantErrors: []string{
				`already exists in the workspace "team-a", with the id s-held0.`,
				"terraform import mlflow_gateway_secret.<name> team-a/s-held0",
			},
		},
		{
			name: "the name is taken, and the holder cannot be looked up", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-already-exists.json")).
					on(secretListRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{secretCreateLine, secretList},
			wantErrors: []string{
				"Cannot create the gateway secret", `The server answered that a gateway secret named "probe-bedrock" already exists.`,
				"to say how to import it, and that failed", "Permission denied",
			},
			wantAbsent: []string{"terraform import"},
		},
		{
			name: "the name is taken, and nothing holds it any more", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-already-exists.json")).
					on(secretListRoute, emptyObject(t))
			},
			wantRequests: []string{secretCreateLine, secretList},
			wantErrors:   []string{"holds none of that name when it is asked for it", "Apply again."},
		},
		{
			name: "the answer is lost, and a secret has the name: named, and not taken over", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, badGateway).on(secretListRoute, secretsListed("probe-bedrock")).
					on(secretGetRoute, secretFound(t))
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(0)},
			wantErrors: []string{
				"The creation of the gateway secret was not confirmed", "the server may have applied the request all the same",
				`The server now holds a gateway secret named "probe-bedrock", with the id s-held0.`,
				"cannot tell whether this request created it", "terraform import mlflow_gateway_secret.<name> s-held0",
			},
		},
		{
			// The auth app stores the secret first and the permission of its
			// creator after it. When that second step fails, the secret is
			// there and its creator may not read it.
			name: "the answer is lost, and the secret that has the name may not be read: no import command", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(secretListRoute, secretsListed("probe-bedrock")).
					on(secretGetRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(0)},
			wantErrors: []string{
				"The creation of the gateway secret was not confirmed",
				`The server now holds a gateway secret named "probe-bedrock", with the id s-held0.`,
				"It cannot be imported either", "An administrator of the server can tell whose it is",
			},
			wantAbsent: []string{"terraform import", "tofu import"},
		},
		{
			name: "MLflow's own 503: never sent twice, and resolved in the same way", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(secretListRoute, secretsListed("probe-bedrock")).on(secretGetRoute, secretFound(t))
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(0)},
			wantErrors:   []string{"The creation of the gateway secret was not confirmed", "terraform import mlflow_gateway_secret.<name> s-held0"},
		},
		{
			name: "a success that is the page of a proxy: the same as an answer that is lost", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, ok("<html><title>Sign in</title></html>")).on(secretListRoute, emptyObject(t))
			},
			wantRequests: []string{secretCreateLine, secretList},
			wantErrors: []string{
				"Cannot create the gateway secret", "the answer is not the JSON MLflow sends",
				`The server holds no gateway secret named "probe-bedrock", so the request was not applied. Apply again.`,
			},
		},
		{
			name: "the answer is lost, and the list too", config: secretConfig(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(secretCreateRoute, badGateway).on(secretListRoute, badGateway)
			},
			wantRequests: []string{secretCreateLine, secretList},
			wantErrors: []string{
				"Cannot create the gateway secret", "the server may have applied the request all the same",
				`The provider then looked for a gateway secret named "probe-bedrock", to see whether the request was applied, and that failed too`,
			},
		},
		{
			name:   "a value the database does not take: without its words, and after a look for what it may have stored",
			config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-name-too-long-postgres.json")).
					on(secretListRoute, emptyObject(t))
			},
			wantRequests: []string{secretCreateLine, secretList},
			wantErrors:   []string{"Cannot create the gateway secret", "The database of the MLflow server refused to store the gateway secret."},
			wantAbsent:   []string{"character varying", "psycopg", "encrypted_value"},
		},
		{
			// With the basic-auth app the database can refuse the step after
			// the secret was stored: what is there is named, without a word of
			// the database, and not taken over.
			name: "a value the database does not take, and a secret has the name: named, and not taken over", auth: true,
			config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-name-too-long-postgres.json")).
					on(secretListRoute, secretsListed("another", "probe-bedrock")).on(secretGetRoute, secretFound(t))
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(1)},
			wantErrors: []string{
				"The creation of the gateway secret was not confirmed", "The database of the MLflow server refused a part of the request.",
				`The server now holds a gateway secret named "probe-bedrock", with the id s-held1.`,
				"terraform import mlflow_gateway_secret.<name> s-held1",
			},
			wantAbsent: []string{"character varying", "psycopg", "encrypted_value", "BAD_REQUEST"},
		},
		{
			// Without the app the refusal is the end of a create that stored
			// nothing: a secret of that name was there before.
			name:   "the same on a server without the basic-auth app: the secret was there before",
			config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-name-too-long-postgres.json")).
					on(secretListRoute, secretsListed("another", "probe-bedrock")).on(secretGetRoute, secretFound(t))
			},
			wantRequests: []string{secretCreateLine, secretList, heldSecretRead(1)},
			wantErrors: []string{
				"The gateway secret already exists", `A gateway secret named "probe-bedrock" already exists, with the id s-held1.`,
				"terraform import mlflow_gateway_secret.<name> s-held1",
			},
			wantAbsent: []string{"not confirmed", "character varying", "psycopg", "encrypted_value", "BAD_REQUEST"},
		},
		{
			name: "a value the database does not take, and the list fails", auth: true, config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-name-too-long-postgres.json")).
					on(secretListRoute, badGateway)
			},
			wantRequests: []string{secretCreateLine, secretList},
			wantErrors: []string{
				"Cannot create the gateway secret", "The database of the MLflow server refused a part of the request.",
				`The provider then looked for a gateway secret named "probe-bedrock", which the server may have stored all the same, and that failed`,
				"HTTP 502",
			},
			wantAbsent: []string{"character varying", "psycopg", "encrypted_value", "terraform import"},
		},
		{
			name: "an address the server does not call: its own sentence", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-secret-api-base-refused.json"))
			},
			wantRequests: []string{secretCreateLine},
			wantErrors: []string{
				"Cannot create the gateway secret",
				"HTTP 400 INVALID_PARAMETER_VALUE: Invalid Gateway secret api_base scheme: 'http'. Allowed schemes are: 'https'.",
			},
		},
		{
			// No tested server does this. An error of MLflow may quote the
			// request it refuses, and a diagnostic is printed.
			name: "a refusal that repeats the value: not in the diagnostic", config: secretConfig(nil),
			script: func(_ *testing.T, server *scripted) {
				server.on(secretCreateRoute, answer{status: http.StatusBadRequest, body: fmt.Sprintf(
					`{"error_code": "INVALID_PARAMETER_VALUE", "message": "Invalid value {'aws_access_key_id': '%s', `+
						`'aws_secret_access_key': '%s'} for parameter 'secret_value' supplied"}`, probeAccessKey, probeSecretKey)})
			},
			wantRequests: []string{secretCreateLine},
			wantErrors: []string{
				"Cannot create the gateway secret",
				"Invalid value {'aws_access_key_id': '(a value of the secret)', 'aws_secret_access_key': '(a value of the secret)'}",
			},
		},
		{
			name: "refused", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{secretCreateLine},
			wantErrors: []string{
				"Cannot create the gateway secret", "The server refuses this to the provider's user.",
				"can change only the gateway secrets it created or was granted access to",
			},
			wantAbsent: []string{"state rm", "needs a role"},
		},
		{
			// The newest tested release refuses the create to a user without
			// a role in the workspace, in the words of every refusal.
			name: "refused on a server with workspaces: the user may have no role there", workspaces: true,
			config: secretConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{secretCreateLine + " [in team-a]"},
			wantErrors: []string{
				"Cannot create the gateway secret", "The server refuses this to the provider's user.",
				`a user who is not an administrator also needs a role in the workspace, which is "team-a" here`,
				"an administrator assigns one, such as `user`, and the guide to access management in the documentation " +
					"of this provider has a configuration that does.",
			},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "a workspace the server does not have", workspaces: true, config: secretConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, refusedWith(t, http.StatusNotFound, "workspace-not-found.json"))
			},
			wantRequests: []string{secretCreateLine + " [in team-a]"},
			wantErrors:   []string{"Cannot create the gateway secret", "The workspace is the one the workspace attribute of this resource names."},
		},
		{
			name: "a gateway that is switched off, as the server says of itself: nothing is sent", gatewayOff: true,
			config: secretConfig(nil), script: func(*testing.T, *scripted) {},
			wantErrors: []string{"The MLflow server does not support this", gatewayOffByInfo},
		},
		{
			// A server that does not report the switch, and has it.
			name: "a gateway that is switched off, as the answer says", config: secretConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(secretCreateRoute, gatewayOff(t))
			},
			wantRequests: []string{secretCreateLine},
			wantErrors:   []string{"Cannot create the gateway secret", "The AI Gateway of the MLflow server at http://127.0.0.1:", gatewayOffByAnswer},
			wantAbsent:   []string{"NOT_IMPLEMENTED", "may have applied"},
		},
		{
			name: "a server on a file store", storeType: "FileStore", config: secretConfig(nil), script: func(*testing.T, *scripted) {},
			wantErrors: []string{"AI Gateway secrets, model definitions and endpoints: a database as the backend store is needed; this server reports FileStore"},
		},
		{
			// What a validator could not see: a value that was not known to
			// it and is null now.
			name: "a value that turned out to be null: nothing is sent", config: secretConfig(attributes{"secret_value_wo": nil}),
			script:     func(*testing.T, *scripted) {},
			wantErrors: []string{"The value of the secret is missing", "Nothing was sent to the server."},
		},
		{
			name: "a value that turned out to be empty: the same", config: secretConfig(attributes{"secret_value_wo": map[string]string{}}),
			script:     func(*testing.T, *scripted) {},
			wantErrors: []string{"The value of the secret is missing", "A secret needs at least one key."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, auth: tc.auth, gatewayOff: tc.gatewayOff, storeType: tc.storeType}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(gatewaySecretType, nil, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			noValue(t, diagnostics)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestGatewaySecretRead(t *testing.T) {
	const wayOut = "take the resource out of the state with `terraform state rm <address>`"
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		answer     func(t *testing.T) answer
		// wantState nil: the secret left the state.
		wantState   attributes
		wantRequest string
		// wantErrors are errors, after which the state is what it was.
		wantErrors []string
		wantAbsent []string
	}{
		{name: "as it was; the version of the value is kept", state: secretProbe(nil), answer: secretFound, wantState: secretProbe(nil)},
		{
			name: "changed on the server: other keys and another auth_config show, and the version stays", state: secretProbe(nil),
			answer: func(t *testing.T) answer { return ok(recorded(t, "gateway-secret-update.json")) },
			wantState: secretProbe(attributes{
				"secret_value_keys": []string{"api_key"}, "auth_config": map[string]string{"aws_region_name": "eu-west-1"},
			}),
		},
		{
			name: "after an import: completed, without a version", state: imported(secretProbe(nil), probeGatewaySecret),
			answer: secretFound, wantState: secretProbe(attributes{"secret_value_wo_version": nil}),
		},
		{
			name: "in the workspace of the state", workspaces: true, state: secretProbe(attributes{"workspace": "team-a"}),
			answer: secretFound, wantState: secretProbe(attributes{"workspace": "team-a"}), wantRequest: secretRead + " [in team-a]",
		},
		{name: "gone", state: secretProbe(nil), answer: secretNotFound},
		{
			name: "the 404 page of a proxy is not gone", state: secretProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "missing-route.html") },
			wantState: secretProbe(nil), wantErrors: []string{"Cannot read the gateway secret", "HTTP 404"},
		},
		{
			name: "refused is not gone", state: secretProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantState: secretProbe(nil),
			wantErrors: []string{
				"Cannot read the gateway secret", "can change only the gateway secrets it created or was granted access to",
				"If the gateway secret is gone", wayOut,
			},
		},
		{
			name: "refused after an import: nothing about a state", state: imported(secretProbe(nil), probeGatewaySecret),
			answer:     func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantState:  imported(secretProbe(nil), probeGatewaySecret),
			wantErrors: []string{"Cannot read the gateway secret", "Permission denied"},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "a workspace that is missing is not gone", workspaces: true, state: secretProbe(attributes{"workspace": "team-a"}),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			wantState: secretProbe(attributes{"workspace": "team-a"}), wantRequest: secretRead + " [in team-a]",
			wantErrors: []string{"Cannot read the gateway secret", "The gateway secret is kept in the Terraform state."},
		},
		{
			name: "a gateway that is switched off is not gone", state: secretProbe(nil), answer: gatewayOff,
			wantState: secretProbe(nil), wantErrors: []string{"Cannot read the gateway secret", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(secretGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(gatewaySecretType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			request := tc.wantRequest
			if request == "" {
				request = secretRead
			}
			wantRequests(t, server, request)
		})
	}
}

// MLflow's own list of providers has ways to log in whose credentials are
// all in the auth_config, and the server stores a secret without a value for
// them. It returns such a secret without the keys of a value. The state then
// has an empty set, in the resource and in the data source: null would be no
// answer to "which keys", and length() of it is an error.
func TestGatewaySecretWithoutAValueHasNoKeys(t *testing.T) {
	const id = "s-34e4201322d14e4db21fa220305750c9"
	found := attributes{
		"id": id, "name": "bedrock-role", "llm_provider": "bedrock", "workspace": "default", "secret_value_keys": []string{},
		"auth_config": map[string]string{
			"aws_region_name": "eu-central-1", "aws_role_name": "arn:aws:iam::123456789012:role/mlflow-gateway",
		},
		"created_at": int64(1797624991411),
	}
	const read = "3.0:gateway/secrets/get?secret_id=" + id
	t.Run("the resource, in the read that completes an import", func(t *testing.T) {
		server := &scripted{t: t}
		server.on(secretGetRoute, ok(recorded(t, "gateway-secret-get-without-value.json")))
		want := maps.Clone(found)
		want["secret_value_wo"], want["secret_value_wo_version"] = nil, nil
		state, diagnostics := server.configured(nil).refresh(gatewaySecretType, imported(want, id))
		wantDiagnostics(t, diagnostics)
		wantState(t, state, want)
		wantRequests(t, server, read)
	})
	t.Run("the data source", func(t *testing.T) {
		server := &scripted{t: t}
		server.on(secretGetRoute, ok(recorded(t, "gateway-secret-get-without-value.json")))
		state, diagnostics := server.configured(nil).data(gatewaySecretType, attributes{"id": id})
		wantDiagnostics(t, diagnostics)
		wantState(t, state, found)
		wantRequests(t, server, read)
	})
}

func TestGatewaySecretUpdate(t *testing.T) {
	otherConfig := map[string]string{"aws_region_name": "eu-west-1"}
	updated := func(t *testing.T) answer { return ok(recorded(t, "gateway-secret-update.json")) }
	afterUpdate := attributes{"secret_value_keys": []string{"api_key"}, "auth_config": otherConfig}
	// No tested server repeats a value it was sent. An error of MLflow may
	// quote the request it refuses, and each diagnostic of an update is
	// printed.
	quoting := func(status int, code string) func(*testing.T) answer {
		return func(*testing.T) answer {
			return answer{status: status, body: fmt.Sprintf(`{"error_code": %q, "message": "Invalid value `+
				`{'aws_access_key_id': '%s', 'aws_secret_access_key': '%s'} for parameter 'secret_value' supplied"}`,
				code, probeAccessKey, probeSecretKey)}
		}
	}
	const hidden = "{'aws_access_key_id': '(a value of the secret)', 'aws_secret_access_key': '(a value of the secret)'}"
	newVersion := attributes{"secret_value_wo_version": int64(6)}
	tests := []struct {
		name       string
		version    string
		workspaces bool
		state      attributes
		config     attributes
		update     func(t *testing.T) answer // nil: no update is sent
		read       func(t *testing.T) answer // nil: not asked for
		// wantState nil: no new state, and Terraform keeps the old one.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "another auth_config: the whole map, and no value", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": otherConfig}), update: updated, read: updated,
			wantState:    secretProbe(afterUpdate),
			wantRequests: []string{secretUpdateLine(`"auth_config":{"aws_region_name":"eu-west-1"}`), secretRead},
		},
		{
			name: "another version: the whole value, and no auth_config", state: secretProbe(attributes{"secret_value_wo_version": int64(6)}),
			config: secretConfig(nil), update: secretFound, read: secretFound,
			wantState: secretProbe(nil), wantRequests: []string{secretUpdateLine(probeValueMember), secretRead},
		},
		{
			name: "after an import: the value of the configuration is sent", state: secretProbe(attributes{"secret_value_wo_version": nil}),
			config: secretConfig(nil), update: secretFound, read: secretFound,
			wantState: secretProbe(nil), wantRequests: []string{secretUpdateLine(probeValueMember), secretRead},
		},
		{
			// The plan has two entries in the auth_config and a version; the
			// server answers the read with another map and another key.
			name: "every attribute of the state is the server's, and none the plan's", state: secretProbe(newVersion),
			config: secretConfig(attributes{"auth_config": map[string]string{"auth_mode": "access_keys", "aws_region_name": "us-west-2"}}),
			update: secretFound, read: updated,
			wantState: secretProbe(afterUpdate),
			wantRequests: []string{
				secretUpdateLine(probeValueMember, `"auth_config":{"auth_mode":"access_keys","aws_region_name":"us-west-2"}`), secretRead,
			},
		},
		{
			name: "both, in the workspace of the state", workspaces: true,
			state:  secretProbe(attributes{"secret_value_wo_version": int64(6), "workspace": "team-a"}),
			config: secretConfig(attributes{"auth_config": otherConfig, "workspace": "team-a"}), update: updated, read: updated,
			wantState: secretProbe(attributes{
				"secret_value_keys": []string{"api_key"}, "auth_config": otherConfig, "workspace": "team-a",
			}),
			wantRequests: []string{
				secretUpdateLine(probeValueMember, `"auth_config":{"aws_region_name":"eu-west-1"}`) + " [in team-a]",
				secretRead + " [in team-a]",
			},
		},
		{
			name: "no auth_config any more, where the server can take it away: an empty api_base", version: "3.17.0",
			state: secretProbe(nil), config: secretConfig(attributes{"auth_config": nil}), update: secretFound,
			read:         func(t *testing.T) answer { return ok(recorded(t, "gateway-secret-get-minimal.json")) },
			wantRequests: []string{secretUpdateLine(`"auth_config":{"api_base":""}`), secretRead},
			wantState: secretProbe(attributes{
				"id": "s-963fb5c3e37247dbb194af255234ae62", "name": "probe-minimal", "llm_provider": nil, "auth_config": nil,
				"secret_value_keys": []string{"api_key"}, "created_at": int64(1797584279026),
			}),
		},
		{
			// The plan replaces the secret for this; an apply gets here when
			// the plan could not know. An older server would store the empty
			// address instead of taking the map away.
			name: "no auth_config any more, where the server cannot: nothing is sent", version: "3.16.1",
			state: secretProbe(nil), config: secretConfig(attributes{"auth_config": nil}),
			wantErrors: []string{
				"The server cannot remove the auth_config", "a server older than MLflow 3.17.0 cannot take the map away",
				"Nothing was sent to the server.", "-replace",
			},
		},
		{
			name: "gone since the plan", state: secretProbe(nil), config: secretConfig(attributes{"auth_config": otherConfig}),
			update:       secretNotFound,
			wantRequests: []string{secretUpdateLine(`"auth_config":{"aws_region_name":"eu-west-1"}`)},
			wantErrors:   []string{"Cannot change the gateway secret", "removed on the server since the plan was made", "Plan again"},
		},
		{
			name: "the answer is lost: the state stays, and with it the old version", state: secretProbe(attributes{"secret_value_wo_version": int64(6)}),
			config: secretConfig(nil), update: func(*testing.T) answer { return badGateway },
			wantRequests: []string{secretUpdateLine(probeValueMember)},
			wantErrors: []string{
				"The change of the gateway secret was not confirmed", "The Terraform state was not changed.", "Apply again",
			},
		},
		{
			name: "a refusal that repeats the value: not in the diagnostic", state: secretProbe(newVersion), config: secretConfig(nil),
			update:       quoting(http.StatusBadRequest, "INVALID_PARAMETER_VALUE"),
			wantRequests: []string{secretUpdateLine(probeValueMember)},
			wantErrors:   []string{"Cannot change the gateway secret", "HTTP 400 INVALID_PARAMETER_VALUE: Invalid value " + hidden},
		},
		{
			name: "gone since the plan, in words that repeat the value: not in the diagnostic", state: secretProbe(newVersion),
			config: secretConfig(nil), update: quoting(http.StatusNotFound, "RESOURCE_DOES_NOT_EXIST"),
			wantRequests: []string{secretUpdateLine(probeValueMember)},
			wantErrors: []string{
				"Cannot change the gateway secret", "RESOURCE_DOES_NOT_EXIST: Invalid value " + hidden,
				"removed on the server since the plan was made",
			},
		},
		{
			name: "MLflow's own 503, in words that repeat the value: not in the diagnostic", state: secretProbe(newVersion),
			config: secretConfig(nil), update: quoting(http.StatusServiceUnavailable, "TEMPORARILY_UNAVAILABLE"),
			wantRequests: []string{secretUpdateLine(probeValueMember)},
			wantErrors: []string{
				"The change of the gateway secret was not confirmed", "TEMPORARILY_UNAVAILABLE: Invalid value " + hidden,
				"The Terraform state was not changed.",
			},
		},
		{
			name: "an address the server does not call: its own sentence", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": map[string]string{"api_base": "http://example.com/v1"}}),
			update: func(t *testing.T) answer {
				return refusedWith(t, http.StatusBadRequest, "gateway-secret-api-base-refused.json")
			},
			wantRequests: []string{secretUpdateLine(`"auth_config":{"api_base":"http://example.com/v1"}`)},
			wantErrors:   []string{"Cannot change the gateway secret", "Invalid Gateway secret api_base scheme: 'http'."},
		},
		{
			name: "refused", state: secretProbe(nil), config: secretConfig(attributes{"auth_config": otherConfig}),
			update:       func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantRequests: []string{secretUpdateLine(`"auth_config":{"aws_region_name":"eu-west-1"}`)},
			wantErrors:   []string{"Cannot change the gateway secret", "Permission denied", "state rm"},
		},
		{
			name: "a gateway that is switched off", state: secretProbe(nil), config: secretConfig(attributes{"auth_config": otherConfig}),
			update:       gatewayOff,
			wantRequests: []string{secretUpdateLine(`"auth_config":{"aws_region_name":"eu-west-1"}`)},
			wantErrors:   []string{"Cannot change the gateway secret", gatewayOffByAnswer},
		},
		{
			name:  "changed and not read back: the state stays, and the next apply sends the value again",
			state: secretProbe(attributes{"secret_value_wo_version": int64(6)}), config: secretConfig(nil),
			update: secretFound, read: func(*testing.T) answer { return badGateway },
			wantRequests: []string{secretUpdateLine(probeValueMember), secretRead},
			wantErrors:   []string{"The gateway secret was changed and could not be read"},
		},
		{
			name: "a value that turned out to be null: nothing is sent", state: secretProbe(attributes{"secret_value_wo_version": int64(6)}),
			config:     secretConfig(attributes{"secret_value_wo": nil}),
			wantErrors: []string{"The value of the secret is missing", "Nothing was sent to the server."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, version: tc.version}
			if tc.update != nil {
				server.on(secretUpdateRoute, tc.update(t))
			}
			if tc.read != nil {
				server.on(secretGetRoute, tc.read(t))
			}
			state, diagnostics := server.configured(nil).apply(gatewaySecretType, tc.state, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			noValue(t, diagnostics)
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

func TestGatewaySecretDelete(t *testing.T) {
	users := func(t *testing.T) answer { return ok(recorded(t, "gateway-model-definition-list.json")) }
	const wayOut = "take the resource out of the state with `terraform state rm <address>`"
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		users      func(t *testing.T) answer
		deleted    func(t *testing.T) answer
		read       func(t *testing.T) answer // nil: not asked for
		// destroyed says that the resource leaves the state, also with
		// warnings.
		destroyed    bool
		wantMessages []string
		wantAbsent   []string
	}{
		{name: "deleted, and nothing used it", state: secretProbe(nil), users: emptyObject, deleted: emptyAnswer, destroyed: true},
		{
			name: "in the workspace of the state", workspaces: true, state: secretProbe(attributes{"workspace": "team-a"}),
			users: emptyObject, deleted: emptyAnswer, destroyed: true,
		},
		{
			name: "deleted, and model definitions used it: they are named", state: secretProbe(nil), users: users,
			deleted: emptyAnswer, destroyed: true,
			wantMessages: []string{
				"Model definitions are left without a secret",
				`The gateway secret "probe-bedrock" (` + probeGatewaySecret + ") is deleted, and these model definitions used it: " +
					`"probe-model-renamed" (d-31d3bfcc91c94976a106546c48f9ef35), "probe-second" (d-fa8a4681a913415aba442ed50a241f26).`,
				"fails until it has a secret again", "create_before_destroy",
			},
		},
		{
			name: "deleted, and the server could not say who used it", state: secretProbe(nil),
			users:   func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			deleted: emptyAnswer, destroyed: true,
			wantMessages: []string{
				"Model definitions may be left without a secret", "asked the server which model definitions use it, and that failed",
				"Permission denied",
			},
		},
		{name: "gone already", state: secretProbe(nil), users: emptyObject, deleted: secretNotFound, destroyed: true},
		{
			name: "refused, and the secret is there", state: secretProbe(nil), users: emptyObject,
			deleted:      func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			read:         secretFound,
			wantMessages: []string{"Cannot delete the gateway secret", "Permission denied", "The secret is still there."},
		},
		{
			// The auth app answers a user who is not an administrator in
			// this way for a secret that is gone as well.
			name: "refused, and the secret is gone", state: secretProbe(nil), users: emptyObject,
			deleted: func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			read:    secretNotFound, destroyed: true,
		},
		{
			name: "refused, and so is the read", state: secretProbe(nil), users: emptyObject,
			deleted: func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			read:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantMessages: []string{
				"Cannot delete the gateway secret", "Whether the secret is deleted is not known, because reading it failed too", wayOut,
			},
			wantAbsent: []string{"still there"},
		},
		{
			name:  "the answer is lost, and the secret is gone: the model definitions that used it are named all the same",
			state: secretProbe(nil), users: users, deleted: func(*testing.T) answer { return badGateway }, read: secretNotFound,
			destroyed: true, wantMessages: []string{"Model definitions are left without a secret"},
		},
		{
			name: "the answer is lost, and the secret is there", state: secretProbe(nil), users: users,
			deleted: func(*testing.T) answer { return badGateway }, read: secretFound,
			wantMessages: []string{"Cannot delete the gateway secret", "The secret is still there."},
			wantAbsent:   []string{"left without a secret"},
		},
		{
			name: "a workspace that is missing", workspaces: true, state: secretProbe(attributes{"workspace": "team-a"}),
			users:        func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			deleted:      func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			wantMessages: []string{"Cannot delete the gateway secret", "The gateway secret is kept in the Terraform state."},
		},
		{
			name: "a gateway that is switched off", state: secretProbe(nil), users: gatewayOff, deleted: gatewayOff,
			wantMessages: []string{"Cannot delete the gateway secret", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on("GET"+gatewayRoute+"model-definitions/list", tc.users(t)).on(secretDeleteRoute, tc.deleted(t))
			suffix := ""
			if tc.workspaces {
				suffix = " [in team-a]"
			}
			// The model definitions are asked for before the delete: after it
			// the server no longer knows which of them used the secret.
			requests := []string{secretUsers + suffix, secretDeleteLine + suffix}
			if tc.read != nil {
				server.on(secretGetRoute, tc.read(t))
				requests = append(requests, secretRead+suffix)
			}
			state, diagnostics := server.configured(nil).destroy(gatewaySecretType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantMessages...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if hasError(diagnostics) == tc.destroyed {
				t.Errorf("the destroy ends with an error: %t, want %t:\n%s", !tc.destroyed, tc.destroyed, texts(diagnostics))
			}
			want := tc.state
			if tc.destroyed {
				want = nil
			}
			wantState(t, state, want)
			wantRequests(t, server, requests...)
		})
	}
}

func TestGatewaySecretImport(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		id         string
		wantState  attributes
		wantError  string
	}{
		{name: "by the id", id: probeGatewaySecret, wantState: attributes{"id": probeGatewaySecret}},
		{
			name: "with a workspace in front", workspaces: true, id: "team-a/" + probeGatewaySecret,
			wantState: attributes{"id": probeGatewaySecret, "workspace": "team-a"},
		},
		{name: "by a name", id: "probe-bedrock", wantError: "A secret cannot be imported by its name."},
		{name: "by the id of a model definition", id: "d-5c91f4aca74c46a2aa4b3941065e8262", wantError: "Expected the id of the gateway secret"},
		{name: "an id that is too short", id: "s-5c91f4", wantError: "Invalid import ID"},
		{name: "upper case", id: strings.ToUpper(probeGatewaySecret), wantError: "Invalid import ID"},
		{name: "a slash too many", workspaces: true, id: "a/b/" + probeGatewaySecret, wantError: "Invalid import ID"},
		{name: "an empty workspace", workspaces: true, id: "/" + probeGatewaySecret, wantError: "Invalid import ID"},
		{
			name: "a workspace on a server without them", id: "team-a/" + probeGatewaySecret,
			wantError: "Import the gateway secret by its id alone: " + probeGatewaySecret,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(gatewaySecretType, tc.id)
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
			// Nothing is read: the import needs no call about the secret.
			wantRequests(t, server)
		})
	}
}

func TestGatewaySecretPlan(t *testing.T) {
	const (
		authConfigPath  = `AttributeName("auth_config")`
		workspacePath   = `AttributeName("workspace")`
		openReplacement = "The apply may need another plan"
	)
	keys := []string{"aws_access_key_id", "aws_secret_access_key"}
	tests := []struct {
		name       string
		version    string
		workspaces bool
		provider   string
		state      attributes
		config     attributes
		// want are the planned values the case is about.
		want         attributes
		wantReplaces []string
		wantRequests []string
		wantWarnings []string
		wantError    string
	}{
		{
			name: "created: the plan has the version and nothing of the value", config: secretConfig(nil),
			want: attributes{
				"secret_value_wo": nil, "secret_value_wo_version": int64(7), "secret_value_keys": unknown{}, "id": unknown{},
				"created_at": unknown{}, "workspace": unknown{},
			},
		},
		{name: "nothing to do", state: secretProbe(nil), config: secretConfig(nil), want: secretProbe(nil)},
		{
			name: "another value under the same version: nothing to do", state: secretProbe(nil),
			config: secretConfig(attributes{"secret_value_wo": map[string]string{"api_key": "another value"}}), want: secretProbe(nil),
		},
		{
			// Somebody replaced the value by one with another key. The keys
			// decide nothing: only the version sends the value again.
			name: "other keys on the server than in the configuration: nothing to do", state: secretProbe(attributes{"secret_value_keys": []string{"token"}}),
			config: secretConfig(nil), want: secretProbe(attributes{"secret_value_keys": []string{"token"}}),
		},
		{
			// A secret that was created without a value, behind Terraform's
			// back. Its keys are an empty set, which the plan keeps as it
			// keeps any other.
			name: "no keys on the server: nothing to do", state: secretProbe(attributes{"secret_value_keys": []string{}}),
			config: secretConfig(nil), want: secretProbe(attributes{"secret_value_keys": []string{}}),
		},
		{
			name: "another auth_config: the keys of the value stay known", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": map[string]string{"aws_region_name": "eu-west-1"}}),
			want: attributes{
				"auth_config": map[string]string{"aws_region_name": "eu-west-1"}, "secret_value_keys": keys, "id": probeGatewaySecret,
				"created_at": int64(1797584278750),
			},
		},
		{
			name: "another version: the keys are known after the apply", state: secretProbe(nil),
			config: secretConfig(attributes{"secret_value_wo_version": int64(8)}),
			want:   attributes{"secret_value_wo_version": int64(8), "secret_value_keys": unknown{}, "id": probeGatewaySecret},
		},
		{
			name:  "after an import: the version is new to the state, and the value will be sent",
			state: secretProbe(attributes{"secret_value_wo_version": nil}), config: secretConfig(nil),
			want: attributes{"secret_value_wo_version": int64(7), "secret_value_keys": unknown{}, "id": probeGatewaySecret},
		},
		{
			name: "a version that is not known yet", state: secretProbe(nil), config: secretConfig(attributes{"secret_value_wo_version": unknown{}}),
			want: attributes{"secret_value_wo_version": unknown{}, "secret_value_keys": unknown{}},
		},
		{
			name: "no auth_config any more, where the server can take it away", version: "3.17.0", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": nil}), want: secretProbe(attributes{"auth_config": nil}),
		},
		{
			name: "no auth_config any more, where the server cannot: a replacement", version: "3.16.1", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": nil}), wantReplaces: []string{authConfigPath},
		},
		{
			name: "no auth_config any more, on a server that does not tell its release: a replacement", version: "unknown",
			state: secretProbe(nil), config: secretConfig(attributes{"auth_config": nil}), wantReplaces: []string{authConfigPath},
		},
		{
			name: "one key less, where the server cannot take the map away: in place all the same", version: "3.14.0", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": map[string]string{"auth_mode": "access_keys"}}),
			want:   attributes{"auth_config": map[string]string{"auth_mode": "access_keys"}, "id": probeGatewaySecret},
		},
		{
			name: "an auth_config that may turn out to be none: no replacement, and a warning", version: "3.15.2", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": unknown{}}), want: attributes{"auth_config": unknown{}, "id": probeGatewaySecret},
			wantWarnings: []string{
				openReplacement, "The value of auth_config is known only during the apply.",
				"the gateway secret has to be replaced, because a server older than MLflow 3.17.0 cannot remove it", "-replace",
			},
		},
		{
			name: "such an auth_config, where the server can take it away", version: "3.18.1", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": unknown{}}), want: attributes{"auth_config": unknown{}, "id": probeGatewaySecret},
		},
		{
			name: "such an auth_config for a secret that has none", version: "3.15.2", state: secretProbe(attributes{"auth_config": nil}),
			config: secretConfig(attributes{"auth_config": unknown{}}), want: attributes{"auth_config": unknown{}, "id": probeGatewaySecret},
		},
		{
			name: "such an auth_config for a secret that is replaced anyway", version: "3.15.2", state: secretProbe(nil),
			config: secretConfig(attributes{"auth_config": unknown{}, "name": "renamed"}), wantReplaces: []string{`AttributeName("name")`},
		},
		{
			name: "another name: a replacement", state: secretProbe(nil), config: secretConfig(attributes{"name": "renamed"}),
			wantReplaces: []string{`AttributeName("name")`},
		},
		{
			name: "another provider: a replacement", state: secretProbe(nil), config: secretConfig(attributes{"llm_provider": "openai"}),
			wantReplaces: []string{`AttributeName("llm_provider")`},
		},
		{
			name: "no provider any more: a replacement", state: secretProbe(nil), config: secretConfig(attributes{"llm_provider": nil}),
			wantReplaces: []string{`AttributeName("llm_provider")`},
		},
		{
			name: "another workspace: a replacement", workspaces: true, state: secretProbe(attributes{"workspace": "team-a"}),
			config: secretConfig(attributes{"workspace": "team-b"}), wantReplaces: []string{workspacePath},
		},
		{
			name: "the provider was pointed at another workspace: a replacement", workspaces: true, provider: "team-b",
			state: secretProbe(attributes{"workspace": "team-a"}), config: secretConfig(nil),
			wantReplaces: []string{workspacePath}, wantRequests: []string{"/version [in team-b]"},
		},
		{
			name: "a workspace on a server without them", config: secretConfig(attributes{"workspace": "team-a"}),
			wantError: "runs without workspaces",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, version: tc.version}
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			plan, diagnostics := server.configured(settings).plan(gatewaySecretType, tc.state, tc.config)
			wantRequests(t, server, tc.wantRequests...)
			noValue(t, diagnostics)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			if hasError(diagnostics) {
				t.Fatalf("the plan fails: %s", texts(diagnostics))
			}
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

// Every operation of both resources of the gateway asks first what the
// server is, and stops there when that cannot work.
func TestGatewayStopsAtAServerItCannotUse(t *testing.T) {
	type operation func(mlflow *protocol) []*tfprotov6.Diagnostic
	of := func(typeName string, config, state attributes, id string) map[string]operation {
		return map[string]operation{
			"plan": func(mlflow *protocol) []*tfprotov6.Diagnostic {
				_, diagnostics := mlflow.plan(typeName, nil, config)
				return diagnostics
			},
			"read": func(mlflow *protocol) []*tfprotov6.Diagnostic {
				_, diagnostics := mlflow.refresh(typeName, state)
				return diagnostics
			},
			"destroy": func(mlflow *protocol) []*tfprotov6.Diagnostic {
				_, diagnostics := mlflow.destroy(typeName, state)
				return diagnostics
			},
			"import with a workspace": func(mlflow *protocol) []*tfprotov6.Diagnostic {
				_, diagnostics := mlflow.importing(typeName, "team-a/"+id)
				return diagnostics
			},
		}
	}
	for typeName, operations := range map[string]map[string]operation{
		gatewaySecretType:     of(gatewaySecretType, secretConfig(nil), secretProbe(nil), probeGatewaySecret),
		gatewayDefinitionType: of(gatewayDefinitionType, definitionConfig(nil), definitionProbe(nil), probeDefinition),
	} {
		for name, operation := range operations {
			t.Run(typeName+": "+name+", a server that is too old", func(t *testing.T) {
				server := &scripted{t: t, version: "3.13.0"}
				wantDiagnostics(t, operation(server.configured(nil)), "runs MLflow 3.13.0, which is older than 3.14.0")
				wantRequests(t, server)
			})
			t.Run(typeName+": "+name+", a server on a file store", func(t *testing.T) {
				server := &scripted{t: t, storeType: "FileStore"}
				wantDiagnostics(t, operation(server.configured(nil)),
					"AI Gateway secrets, model definitions and endpoints: a database as the backend store is needed")
				wantRequests(t, server)
			})
			t.Run(typeName+": "+name+", a gateway that is switched off", func(t *testing.T) {
				server := &scripted{t: t, gatewayOff: true}
				wantDiagnostics(t, operation(server.configured(nil)), "The MLflow server does not support this", gatewayOffByInfo)
				wantRequests(t, server)
			})
			t.Run(typeName+": "+name+", a user who is not an administrator: no reason to stop", func(t *testing.T) {
				server := &scripted{t: t, auth: true, nonAdmin: true, workspaces: true}
				wantAbsent(t, operation(server.configured(nil)), "does not support this", "administrator; this server")
			})
		}
	}
}

func TestGatewaySecretSchema(t *testing.T) {
	t.Parallel()
	var managed resource.SchemaResponse
	newGatewaySecretResource().Schema(t.Context(), resource.SchemaRequest{}, &managed)
	got := map[string]flags{}
	for name, attribute := range managed.Schema.Attributes {
		got[name] = flags{attribute.IsRequired(), attribute.IsOptional(), attribute.IsComputed(), attribute.IsSensitive()}
		// A write-only value never reaches a plan or a state. The value of
		// the secret is the only one, and losing the flag would write it
		// into both.
		if writeOnly := attribute.IsWriteOnly(); writeOnly != (name == "secret_value_wo") {
			t.Errorf("%s is write-only: %t", name, writeOnly)
		}
	}
	// Without masked_values, which show most of a short value; without
	// last_updated_at, which every update moves; and without created_by and
	// last_updated_by, which are whatever a request says.
	want := map[string]flags{
		"id":                      {computed: true},
		"name":                    {required: true},
		"llm_provider":            {optional: true},
		"secret_value_wo":         {required: true, sensitive: true},
		"secret_value_wo_version": {required: true},
		"secret_value_keys":       {computed: true},
		"auth_config":             {optional: true},
		"workspace":               {optional: true, computed: true},
		"created_at":              {computed: true},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the gateway secret has\n  %v\nwant\n  %v", got, want)
	}
}

// What `terraform validate` says about a gateway secret, without a server.
func TestValidateGatewaySecretConfig(t *testing.T) {
	t.Parallel()
	const apiBaseRule = "must not have an api_base that is empty or has white space around it"
	// What the server keeps of these keys is as long as its column, with a
	// value outside ASCII, which Python spells with six characters each.
	fits := map[string]string{"ü": "äöü-and-then-something-last", strings.Repeat("k", 450): "short"}
	tests := []struct {
		name    string
		config  attributes
		wantErr string // empty: valid
	}{
		{name: "the example", config: secretConfig(nil)},
		{name: "nothing but what is required", config: attributes{"name": "n", "secret_value_wo": map[string]string{"k": ""}, "secret_value_wo_version": int64(0)}},
		{name: "a name the server validates nothing of", config: secretConfig(attributes{"name": "  with/a:slash \"ünd\" 日本 "})},
		{name: "the longest name", config: secretConfig(attributes{"name": strings.Repeat("ü", 255)})},
		{
			name: "a name longer than its column", config: secretConfig(attributes{"name": strings.Repeat("n", 256)}),
			wantErr: "Attribute name UTF-8 character count must be between 1 and 255, got: 256",
		},
		{name: "an empty name", config: secretConfig(attributes{"name": ""}), wantErr: "must be between 1 and 255, got: 0"},
		{name: "the longest provider", config: secretConfig(attributes{"llm_provider": strings.Repeat("ü", 64)})},
		{
			name: "a provider longer than its column", config: secretConfig(attributes{"llm_provider": strings.Repeat("p", 65)}),
			wantErr: "Attribute llm_provider UTF-8 character count must be between 1 and 64, got: 65",
		},
		{
			// The server stores an empty provider as none, which the state
			// would show as a difference for ever.
			name: "an empty provider", config: secretConfig(attributes{"llm_provider": ""}), wantErr: "must be between 1 and 64, got: 0",
		},
		{
			name: "a value without a key", config: secretConfig(attributes{"secret_value_wo": map[string]string{}}),
			wantErr: "Attribute secret_value_wo map must contain at least 1 elements, got: 0",
		},
		{
			name: "a value that is null", config: secretConfig(attributes{"secret_value_wo": map[string]any{"api_key": nil}}),
			wantErr: "Null Map Value: This attribute contains a null value.",
		},
		{name: "a value that is not known yet", config: secretConfig(attributes{"secret_value_wo": map[string]any{"api_key": unknown{}}})},
		{name: "a map that is not known yet", config: secretConfig(attributes{"secret_value_wo": unknown{}})},
		{name: "keys that fill the column of the server", config: secretConfig(attributes{"secret_value_wo": fits})},
		{
			name: "keys that do not fit it by one character",
			config: secretConfig(attributes{"secret_value_wo": map[string]string{
				"ü": "äöü-and-then-something-last", strings.Repeat("k", 451): "short",
			}}),
			wantErr: "as one JSON text of at most 500 characters, which is what a server on PostgreSQL takes. The keys of this one need 501.",
		},
		{
			// The mask of a value that is not known has a length nobody can
			// tell.
			name:   "keys that may not fit, with a value that is not known yet",
			config: secretConfig(attributes{"secret_value_wo": map[string]any{strings.Repeat("k", 495): unknown{}}}),
		},
		{
			name: "an auth_config without an entry", config: secretConfig(attributes{"auth_config": map[string]string{}}),
			wantErr: "Attribute auth_config map must contain at least 1 elements, got: 0",
		},
		{
			name: "an auth_config with a value that is null", config: secretConfig(attributes{"auth_config": map[string]any{"a": nil}}),
			wantErr: "Null Map Value: This attribute contains a null value.",
		},
		{name: "an auth_config with an empty value", config: secretConfig(attributes{"auth_config": map[string]string{"a": ""}})},
		{
			name:   "an address as the server keeps it, whatever it thinks of it",
			config: secretConfig(attributes{"auth_config": map[string]string{"api_base": "http://10.0.0.5/v1 x"}}),
		},
		{name: "an address that is not known yet", config: secretConfig(attributes{"auth_config": map[string]any{"api_base": unknown{}}})},
		{name: "an empty address", config: secretConfig(attributes{"auth_config": map[string]string{"api_base": ""}}), wantErr: apiBaseRule},
		{
			name: "an address with a space in front", config: secretConfig(attributes{"auth_config": map[string]string{"api_base": " https://example.com"}}),
			wantErr: apiBaseRule,
		},
		{
			name: "an address with a line break behind", config: secretConfig(attributes{"auth_config": map[string]string{"api_base": "https://example.com\n"}}),
			wantErr: apiBaseRule,
		},
		{name: "a workspace", config: secretConfig(attributes{"workspace": "team-a"})},
		{name: "an empty workspace", config: secretConfig(attributes{"workspace": ""}), wantErr: "string length must be at least 1"},
	}
	mlflow := newProtocol(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			diagnostics := mlflow.validateResource(gatewaySecretType, tc.config)
			noValue(t, diagnostics)
			if tc.wantErr == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantErr)
		})
	}
}

// The length the provider counts is the length of what MLflow stores, as it
// was read out of the database of a server on PostgreSQL.
func TestMaskedValuesLength(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		value map[string]string
		// stored is the text a server kept for the value.
		stored string
	}{
		{name: "one short value", value: map[string]string{"k": "v"}, stored: `{"k": "***"}`},
		{name: "a value of seven characters", value: map[string]string{"k7": "1234567"}, stored: `{"k7": "***"}`},
		{name: "a value of eight characters", value: map[string]string{"k8": "12345678"}, stored: `{"k8": "123...5678"}`},
		{name: "an empty value", value: map[string]string{"api_key": ""}, stored: `{"api_key": "***"}`},
		{
			name:   "three entries, a key and a value outside ASCII",
			value:  map[string]string{"a": "äöüßéèêñçøåæœ", "ü": "x", "bb": "12345678"},
			stored: `{"a": "\u00e4\u00f6\u00fc...\u00f8\u00e5\u00e6\u0153", "\u00fc": "***", "bb": "123...5678"}`,
		},
		{
			name:   "what Python escapes with a short form, and with a long one",
			value:  map[string]string{"q\"b\\n\nt\tc\x01d\x7f": "v"},
			stored: `{"q\"b\\n\nt\tc\u0001d\u007f": "***"}`,
		},
		{name: "a character beyond the Basic Multilingual Plane", value: map[string]string{"😀": "v"}, stored: `{"\ud83d\ude00": "***"}`},
		{name: "no entry", value: map[string]string{}, stored: `{}`},
	}
	for _, tc := range tests {
		if got := maskedValuesLength(tc.value); got != len(tc.stored) {
			t.Errorf("%s: maskedValuesLength(%q) = %d, want %d, the length of %s", tc.name, tc.value, got, len(tc.stored), tc.stored)
		}
	}
	// What the mask shows of a value is why it is in no state.
	for value, want := range map[string]string{
		"": "***", "1234567": "***", "12345678": "123...5678", "äöüßéèêñçøåæœ": "äöü...øåæœ", "0123456789abcdef": "012...cdef",
	} {
		if got := maskOf(value); got != want {
			t.Errorf("maskOf(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestWithoutValues(t *testing.T) {
	t.Parallel()
	value := map[string]string{
		"long": "secret-value-1234", "inner": "value", "short": "abc", "empty": "",
		"start": "abcd-1234", "whole": "abcd-1234-efgh-5678",
	}
	tests := map[string]string{
		"nothing of it at all":                    "nothing of it at all",
		"refused: secret-value-1234 is not valid": "refused: (a value of the secret) is not valid",
		// The longer one goes as a whole, not around the one it holds.
		"secret-value-1234 and value": "(a value of the secret) and (a value of the secret)",
		// A value that starts with another one: taken out after the shorter
		// one, its end would stay.
		"refused: abcd-1234-efgh-5678":  "refused: (a value of the secret)",
		"abcd-1234 and no more":         "(a value of the secret) and no more",
		"abc stays: it could be a word": "abc stays: it could be a word",
	}
	for text, want := range tests {
		if got := withoutValues(text, value); got != want {
			t.Errorf("withoutValues(%q) = %q, want %q", text, got, want)
		}
	}
	if got := withoutValues("the text", nil); got != "the text" {
		t.Errorf("withoutValues without a value = %q", got)
	}
}

func TestClearsAuthConfig(t *testing.T) {
	t.Parallel()
	for version, want := range map[capability.Version]bool{
		{}: false, {Major: 3, Minor: 14}: false, {Major: 3, Minor: 15, Patch: 2}: false, {Major: 3, Minor: 16, Patch: 1}: false,
		{Major: 3, Minor: 17}: true, {Major: 3, Minor: 18, Patch: 1}: true, {Major: 4}: true,
	} {
		info := capability.ServerInfo{Version: version, StoreType: capability.SQLStore, GatewayEnabled: true}
		if got := clearsAuthConfig(info); got != want {
			t.Errorf("clearsAuthConfig(MLflow %q) = %t, want %t", version, got, want)
		}
	}
}

func TestGatewayKinds(t *testing.T) {
	t.Parallel()
	for _, what := range []kind{gatewaySecretKind, gatewayModelDefinitionKind} {
		if got := importedBy(what); got != "its id" {
			t.Errorf("importedBy(%s) = %q, want its id", what.typeName, got)
		}
		want := fmt.Sprintf("The %s is kept in the Terraform state.", what.noun)
		if got := what.originText(workspaceOfState); !strings.HasPrefix(got, want) {
			t.Errorf("originText = %q, want it to start with %q", got, want)
		}
	}
}

// The validators and the plan modifier of the gateway say the same in both
// descriptions, as the framework asks for them.
func TestGatewayDescriptions(t *testing.T) {
	t.Parallel()
	for _, described := range []interface {
		Description(ctx context.Context) string
		MarkdownDescription(ctx context.Context) string
	}{secretValue{}, authConfig{}, keysOfSentValue{}} {
		if got := described.Description(t.Context()); got == "" || got != described.MarkdownDescription(t.Context()) {
			t.Errorf("%T describes itself as %q and as %q", described, got, described.MarkdownDescription(t.Context()))
		}
	}
}
