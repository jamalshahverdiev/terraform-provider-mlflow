package client

import (
	"context"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The ids of the recorded answers.
const (
	gatewayRoute         = " /api/3.0/mlflow/gateway/"
	probeSecret          = "s-5c91f4aca74c46a2aa4b3941065e8262"
	probeModelDefinition = "d-31d3bfcc91c94976a106546c48f9ef35"
	probeEndpoint        = "e-2fe2fc03c87b41769b27c258e5937b61"
)

// probeSecretSettings are the settings gateway-secret-create.json was
// recorded with, and probeSecretValue its value: nothing that a provider of
// models would take.
func probeSecretSettings() GatewaySecretSettings {
	return GatewaySecretSettings{
		Name: "probe-bedrock", Provider: "bedrock",
		AuthConfig: map[string]string{"auth_mode": "access_keys", "aws_region_name": "us-east-1"},
	}
}

func probeSecretValue() map[string]string {
	return map[string]string{
		"aws_secret_access_key": "secret-access-key-of-the-probe", "aws_access_key_id": "access-key-id-of-the-probe",
	}
}

// probeSecretJSON is how the secret travels: the keys of a map in their
// order, whatever order the map gave them in.
const probeSecretJSON = `"secret_name":"probe-bedrock","provider":"bedrock",` +
	`"auth_config":{"auth_mode":"access_keys","aws_region_name":"us-east-1"},` +
	`"secret_value":{"aws_access_key_id":"access-key-id-of-the-probe","aws_secret_access_key":"secret-access-key-of-the-probe"}`

func probeModelDefinitionSettings() GatewayModelDefinitionSettings {
	return GatewayModelDefinitionSettings{
		Name: "probe-model", SecretID: probeSecret, Provider: "bedrock", ModelName: "probe-model-name",
	}
}

func gatewayCalls(t *testing.T) []apiCall {
	t.Helper()
	secrets, definitions, endpoints := gatewayRoute+"secrets/", gatewayRoute+"model-definitions/", gatewayRoute+"endpoints/"
	empty := testdata(t, "empty.json")
	secret, definition := testdata(t, "gateway-secret-create.json"), testdata(t, "gateway-model-definition-create.json")
	updateSecret := func(change GatewaySecretChange) func(context.Context, *Client) error {
		return func(ctx context.Context, c *Client) error {
			return c.UpdateGatewaySecret(ctx, probeSecret, change)
		}
	}
	updateDefinition := func(change GatewayModelDefinitionChange) func(context.Context, *Client) error {
		return func(ctx context.Context, c *Client) error {
			return c.UpdateGatewayModelDefinition(ctx, probeModelDefinition, change)
		}
	}
	return []apiCall{
		{
			name: "CreateGatewaySecret", route: "POST" + secrets + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewaySecret(ctx, probeSecretSettings(), probeSecretValue())
				return err
			},
			wantBody: "{" + probeSecretJSON + "}", success: secret,
		},
		{
			// A secret without a provider and without an auth_config names
			// neither: the server would store an empty provider as none, and
			// takes an empty map for none.
			name: "CreateGatewaySecret with nothing but its value", route: "POST" + secrets + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewaySecret(ctx, GatewaySecretSettings{Name: "probe-minimal"}, map[string]string{"api_key": ""})
				return err
			},
			wantBody: `{"secret_name":"probe-minimal","secret_value":{"api_key":""}}`,
			success:  testdata(t, "gateway-secret-get-minimal.json"),
		},
		{
			name: "GetGatewaySecret", route: "GET" + secrets + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetGatewaySecret(ctx, probeSecret)
				return err
			},
			wantQuery: "secret_id=" + probeSecret, success: secret, repeated: true,
		},
		{
			// The auth_config alone: no secret_value, which the server would
			// take for the whole new value.
			name: "UpdateGatewaySecret with another auth_config", route: "POST" + secrets + "update",
			invoke:   updateSecret(GatewaySecretChange{AuthConfig: map[string]string{"aws_region_name": "eu-west-1"}}),
			wantBody: `{"secret_id":"` + probeSecret + `","auth_config":{"aws_region_name":"eu-west-1"}}`,
			success:  testdata(t, "gateway-secret-update.json"), repeated: true,
		},
		{
			name: "UpdateGatewaySecret with another value", route: "POST" + secrets + "update",
			invoke:   updateSecret(GatewaySecretChange{Value: map[string]string{"api_key": "another-key-of-the-probe"}}),
			wantBody: `{"secret_id":"` + probeSecret + `","secret_value":{"api_key":"another-key-of-the-probe"}}`,
			success:  testdata(t, "gateway-secret-update.json"), repeated: true,
		},
		{
			name: "UpdateGatewaySecret to no auth_config", route: "POST" + secrets + "update",
			invoke:   updateSecret(GatewaySecretChange{AuthConfig: ClearAuthConfig()}),
			wantBody: `{"secret_id":"` + probeSecret + `","auth_config":{"api_base":""}}`,
			success:  testdata(t, "gateway-secret-get-minimal.json"), repeated: true,
		},
		{
			// In a body: the server answers an id in the query as missing.
			name: "DeleteGatewaySecret", route: "DELETE" + secrets + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteGatewaySecret(ctx, probeSecret)
			},
			wantBody: `{"secret_id":"` + probeSecret + `"}`, success: empty, repeated: true,
		},
		{
			name: "ListGatewaySecrets", route: "GET" + secrets + "list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListGatewaySecrets(ctx)
				return err
			},
			success: testdata(t, "gateway-secret-list.json"), repeated: true,
		},
		{
			name: "CreateGatewayModelDefinition", route: "POST" + definitions + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewayModelDefinition(ctx, probeModelDefinitionSettings())
				return err
			},
			wantBody: `{"name":"probe-model","secret_id":"` + probeSecret + `","provider":"bedrock",` +
				`"model_name":"probe-model-name"}`,
			success: definition,
		},
		{
			name: "GetGatewayModelDefinition", route: "GET" + definitions + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetGatewayModelDefinition(ctx, probeModelDefinition)
				return err
			},
			wantQuery: "model_definition_id=" + probeModelDefinition, success: definition, repeated: true,
		},
		{
			// Only what changes: an empty text would be no change to the
			// server, and is never sent in the place of one.
			name: "UpdateGatewayModelDefinition to another model", route: "POST" + definitions + "update",
			invoke:   updateDefinition(GatewayModelDefinitionChange{ModelName: new("probe-other-model-name")}),
			wantBody: `{"model_definition_id":"` + probeModelDefinition + `","model_name":"probe-other-model-name"}`,
			success:  testdata(t, "gateway-model-definition-update.json"), repeated: true,
		},
		{
			name: "UpdateGatewayModelDefinition with everything", route: "POST" + definitions + "update",
			invoke: updateDefinition(GatewayModelDefinitionChange{
				Name: new("probe-model-renamed"), SecretID: new("s-2f152b669e8c4d0085c6d15b68a6cb5b"),
				Provider: new("openai"), ModelName: new("probe-other-model-name"),
			}),
			wantBody: `{"model_definition_id":"` + probeModelDefinition + `","name":"probe-model-renamed",` +
				`"secret_id":"s-2f152b669e8c4d0085c6d15b68a6cb5b","provider":"openai","model_name":"probe-other-model-name"}`,
			success: testdata(t, "gateway-model-definition-update.json"), repeated: true,
		},
		{
			name: "DeleteGatewayModelDefinition", route: "DELETE" + definitions + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteGatewayModelDefinition(ctx, probeModelDefinition)
			},
			wantBody: `{"model_definition_id":"` + probeModelDefinition + `"}`, success: empty, repeated: true,
		},
		{
			name: "ListGatewayModelDefinitions", route: "GET" + definitions + "list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListGatewayModelDefinitions(ctx, "")
				return err
			},
			success: testdata(t, "gateway-model-definition-list.json"), repeated: true,
		},
		{
			name: "ListGatewayModelDefinitions of a secret", route: "GET" + definitions + "list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListGatewayModelDefinitions(ctx, probeSecret)
				return err
			},
			wantQuery: "secret_id=" + probeSecret, success: testdata(t, "gateway-model-definition-list.json"), repeated: true,
		},
		{
			// With the linkage type, and with usage tracking switched off: see
			// CreateGatewayEndpoint for what the server does without either.
			name: "CreateGatewayEndpoint", route: "POST" + endpoints + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewayEndpoint(ctx, "probe-endpoint", probeModelDefinition)
				return err
			},
			wantBody: `{"name":"probe-endpoint","model_configs":[{"model_definition_id":"` + probeModelDefinition +
				`","linkage_type":"PRIMARY"}],"usage_tracking":false}`,
			success: testdata(t, "gateway-endpoint-create.json"),
		},
		{
			name: "ListGatewayEndpoints", route: "GET" + endpoints + "list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListGatewayEndpoints(ctx)
				return err
			},
			success: testdata(t, "gateway-endpoint-list.json"), repeated: true,
		},
		{
			name: "DeleteGatewayEndpoint", route: "DELETE" + endpoints + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteGatewayEndpoint(ctx, probeEndpoint)
			},
			wantBody: `{"endpoint_id":"` + probeEndpoint + `"}`, success: empty, repeated: true,
		},
	}
}

func TestGatewayRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, gatewayCalls(t))
}

func TestGatewayFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, gatewayCalls(t))
}

// gatewayFailure is an answer of a real server to a call about the gateway
// that is no success, and what the client has to make of it.
type gatewayFailure struct {
	name    string
	answer  reply
	wantErr string
	is      func(error) bool
	isNot   func(error) bool
	// lost says that the answer does not tell what became of a write.
	lost bool
}

// gatewayFailures are the failures every call that returns an object of the
// gateway is tested against, whatever the object.
func gatewayFailures(t *testing.T, object string) []gatewayFailure {
	t.Helper()
	return []gatewayFailure{
		{
			// A refusal of a server that could serve the route and is told
			// not to: final, and nothing like a fault of the server.
			name:    "the gateway is switched off",
			answer:  reply{status: 501, body: testdata(t, "gateway-disabled.json")},
			wantErr: "HTTP 501 NOT_IMPLEMENTED: The AI Gateway feature is disabled. Set MLFLOW_ENABLE_AI_GATEWAY=true to enable it.",
			is:      IsNotImplemented, isNot: IsNotFound,
		},
		{
			name:    "the auth app refuses the user",
			answer:  reply{status: 403, body: testdata(t, "forbidden.txt")},
			wantErr: "HTTP 403, and the body is not an MLflow error: Permission denied",
			is:      IsPermissionDenied, isNot: IsNotFound,
		},
		{
			name:    "the route does not exist",
			answer:  reply{status: 404, body: testdata(t, "missing-route.html")},
			wantErr: "HTTP 404, and the body is not an MLflow error", is: IsRouteMissing, isNot: IsNotFound,
		},
		{
			name:    "an answer without the object",
			answer:  reply{status: 200, body: "{}"},
			wantErr: `the answer has no "` + object + `" with an id`, lost: true,
		},
		{
			// It must not reach a state as an object with an empty id.
			name:    "an object without an id",
			answer:  reply{status: 200, body: `{"` + object + `": {"name": "x"}}`},
			wantErr: `the answer has no "` + object + `" with an id`, lost: true,
		},
		{
			name:    "an answer that is not JSON",
			answer:  reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantErr: "the answer is not the JSON MLflow sends", lost: true,
		},
	}
}

// check holds one failed call to what is expected of it.
func (f gatewayFailure) check(t *testing.T, route, id string, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), f.wantErr) {
		t.Fatalf("the call = %q, %v; want an error with %q", id, err, f.wantErr)
	}
	if f.is != nil && !f.is(err) {
		t.Errorf("%v is not of the class the caller looks for", err)
	}
	if f.isNot != nil && f.isNot(err) {
		t.Errorf("%v must not be taken for the other class", err)
	}
	if ambiguous := IsAmbiguousWrite(err); ambiguous != (f.lost && strings.HasPrefix(route, "POST")) {
		t.Errorf("IsAmbiguousWrite(%v) = %t", err, ambiguous)
	}
	if id != "" {
		t.Errorf("the call returns the object %q with an error", id)
	}
	for _, secret := range slices.Concat([]string{"[SQL", "parameters"}, slices.Collect(maps.Values(probeSecretValue()))) {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the error holds %q: %v", secret, err)
		}
	}
}

// What the calls that return a secret make of an answer. They read the same
// body, so one table serves the create and the read.
func TestGatewaySecretAnswers(t *testing.T) {
	t.Parallel()
	type test struct {
		name   string
		answer reply
		want   GatewaySecret
		gatewayFailure
	}
	tests := []test{
		{
			name:   "every field",
			answer: reply{status: 200, body: testdata(t, "gateway-secret-create.json")},
			want: GatewaySecret{
				ID: probeSecret, GatewaySecretSettings: probeSecretSettings(), CreatedAt: 1797584278750,
				MaskedValues: map[string]string{"aws_access_key_id": "acc...robe", "aws_secret_access_key": "sec...robe"},
			},
		},
		{
			name:   "without a provider and an auth_config",
			answer: reply{status: 200, body: testdata(t, "gateway-secret-get-minimal.json")},
			want: GatewaySecret{
				ID: "s-963fb5c3e37247dbb194af255234ae62", CreatedAt: 1797584279026,
				GatewaySecretSettings: GatewaySecretSettings{Name: "probe-minimal"},
				MaskedValues:          map[string]string{"api_key": "***"},
			},
		},
	}
	failures := slices.Concat(gatewayFailures(t, "secret"), []gatewayFailure{
		{
			name:    "the secret does not exist",
			answer:  reply{status: 404, body: testdata(t, "gateway-secret-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: GatewaySecret not found (secret_id='s-00000000000000000000000000000000')",
			is:      IsNotFound,
		},
		{
			name:    "the name is taken",
			answer:  reply{status: 400, body: testdata(t, "gateway-secret-already-exists.json")},
			wantErr: "HTTP 400 RESOURCE_ALREADY_EXISTS: Secret with name 'probe-minimal' already exists",
			is:      IsAlreadyExists,
		},
		{
			name:    "an address the server does not call",
			answer:  reply{status: 400, body: testdata(t, "gateway-secret-api-base-refused.json")},
			wantErr: "HTTP 400 INVALID_PARAMETER_VALUE: Invalid Gateway secret api_base scheme: 'http'. Allowed schemes are: 'https'.",
			is:      IsInvalidParameter,
		},
		{
			name:    "a name longer than its column, on PostgreSQL",
			answer:  reply{status: 400, body: testdata(t, "gateway-secret-name-too-long-postgres.json")},
			wantErr: "HTTP 400 BAD_REQUEST: (psycopg.errors.StringDataRightTruncation) value too long for type character varying(255)",
			is:      IsBadRequest, isNot: IsAlreadyExists,
		},
	})
	tests = slices.Grow(tests, len(failures))
	for _, failed := range failures {
		tests = append(tests, test{name: failed.name, answer: failed.answer, gatewayFailure: failed})
	}
	calls := map[string]func(ctx context.Context, c *Client) (GatewaySecret, error){
		"POST" + gatewayRoute + "secrets/create": func(ctx context.Context, c *Client) (GatewaySecret, error) {
			return c.CreateGatewaySecret(ctx, probeSecretSettings(), probeSecretValue())
		},
		"GET" + gatewayRoute + "secrets/get": func(ctx context.Context, c *Client) (GatewaySecret, error) {
			return c.GetGatewaySecret(ctx, probeSecret)
		},
	}
	for _, tc := range tests {
		for route, call := range calls {
			t.Run(tc.name+": "+strings.Fields(route)[0], func(t *testing.T) {
				t.Parallel()
				routes := plainServer(t)
				routes[route] = tc.answer
				server := newFake(t, routes)
				c, _ := newTestClient(t, server.URL)

				got, err := call(t.Context(), c)
				if tc.wantErr == "" {
					if err != nil || !reflect.DeepEqual(got, tc.want) {
						t.Errorf("the call = %+v, %v\nwant %+v", got, err, tc.want)
					}
					return
				}
				tc.check(t, route, got.ID, err)
				// A refusal is final, the one of a gateway that is switched
				// off included: the status of a fault of the server does not
				// make it one.
				method, path, _ := strings.Cut(route, " ")
				if sent := server.count(method, path); sent != 1 {
					t.Errorf("the call was sent %d times, want once", sent)
				}
			})
		}
	}
}

func TestGatewaySecretKeys(t *testing.T) {
	t.Parallel()
	secret := GatewaySecret{MaskedValues: map[string]string{"b": "***", "a": "abc...defg", "": "***"}}
	if got, want := secret.Keys(), []string{"", "a", "b"}; !slices.Equal(got, want) {
		t.Errorf("Keys() = %q, want %q", got, want)
	}
	if got := (GatewaySecret{}).Keys(); len(got) != 0 {
		t.Errorf("Keys() of a secret without a value = %q, want none", got)
	}
}

func TestGatewayModelDefinitionAnswers(t *testing.T) {
	t.Parallel()
	type test struct {
		name   string
		answer reply
		want   GatewayModelDefinition
		gatewayFailure
	}
	tests := []test{
		{
			name:   "every field",
			answer: reply{status: 200, body: testdata(t, "gateway-model-definition-create.json")},
			want: GatewayModelDefinition{
				ID: probeModelDefinition, GatewayModelDefinitionSettings: probeModelDefinitionSettings(), CreatedAt: 1797584279879,
			},
		},
		{
			// The secret was deleted: the server names none.
			name:   "without a secret",
			answer: reply{status: 200, body: testdata(t, "gateway-model-definition-get-without-secret.json")},
			want: GatewayModelDefinition{
				ID: probeModelDefinition, CreatedAt: 1797584279879,
				GatewayModelDefinitionSettings: GatewayModelDefinitionSettings{
					Name: "probe-model-renamed", Provider: "openai", ModelName: "probe-other-model-name",
				},
			},
		},
	}
	failures := slices.Concat(gatewayFailures(t, "model_definition"), []gatewayFailure{
		{
			name:   "the model definition does not exist",
			answer: reply{status: 404, body: testdata(t, "gateway-model-definition-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: GatewayModelDefinition not found " +
				"(model_definition_id='d-00000000000000000000000000000000')",
			is: IsNotFound,
		},
		{
			// The same code as for the model definition itself.
			name:    "the secret does not exist",
			answer:  reply{status: 404, body: testdata(t, "gateway-secret-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: GatewaySecret not found (secret_id='s-00000000000000000000000000000000')",
			is:      IsNotFound,
		},
		{
			name:    "the name is taken",
			answer:  reply{status: 400, body: testdata(t, "gateway-model-definition-already-exists.json")},
			wantErr: "HTTP 400 RESOURCE_ALREADY_EXISTS: Model definition with name 'probe-second' already exists",
			is:      IsAlreadyExists,
		},
		{
			name:    "a name longer than its column, on PostgreSQL",
			answer:  reply{status: 400, body: testdata(t, "gateway-model-definition-name-too-long-postgres.json")},
			wantErr: "HTTP 400 BAD_REQUEST: (psycopg.errors.StringDataRightTruncation) value too long for type character varying(255)",
			is:      IsBadRequest, isNot: IsAlreadyExists,
		},
	})
	tests = slices.Grow(tests, len(failures))
	for _, failed := range failures {
		tests = append(tests, test{name: failed.name, answer: failed.answer, gatewayFailure: failed})
	}
	calls := map[string]func(ctx context.Context, c *Client) (GatewayModelDefinition, error){
		"POST" + gatewayRoute + "model-definitions/create": func(ctx context.Context, c *Client) (GatewayModelDefinition, error) {
			return c.CreateGatewayModelDefinition(ctx, probeModelDefinitionSettings())
		},
		"GET" + gatewayRoute + "model-definitions/get": func(ctx context.Context, c *Client) (GatewayModelDefinition, error) {
			return c.GetGatewayModelDefinition(ctx, probeModelDefinition)
		},
	}
	for _, tc := range tests {
		for route, call := range calls {
			t.Run(tc.name+": "+strings.Fields(route)[0], func(t *testing.T) {
				t.Parallel()
				routes := plainServer(t)
				routes[route] = tc.answer
				c, _ := newTestClient(t, newFake(t, routes).URL)

				got, err := call(t.Context(), c)
				if tc.wantErr == "" {
					if err != nil || !reflect.DeepEqual(got, tc.want) {
						t.Errorf("the call = %+v, %v\nwant %+v", got, err, tc.want)
					}
					return
				}
				tc.check(t, route, got.ID, err)
			})
		}
	}
}

// The delete of a model definition that an endpoint uses is answered with
// the status of a fault of the server. It is a refusal: sent once, and
// nothing that may have been applied.
func TestDeleteGatewayModelDefinitionInUse(t *testing.T) {
	t.Parallel()
	const route = "/api/3.0/mlflow/gateway/model-definitions/delete"
	routes := plainServer(t)
	routes["DELETE "+route] = reply{status: 500, body: testdata(t, "gateway-model-definition-in-use.json")}
	server := newFake(t, routes)
	c, _ := newTestClient(t, server.URL)

	err := c.DeleteGatewayModelDefinition(t.Context(), probeModelDefinition)
	if !IsInvalidState(err) || IsAmbiguousWrite(err) || IsNotFound(err) {
		t.Errorf("DeleteGatewayModelDefinition() = %v, want the refusal for a model definition that is in use", err)
	}
	const want = "HTTP 500 INVALID_STATE: Cannot delete model definition that is currently in use by endpoints. " +
		"Detach it from all endpoints first."
	if err == nil || !strings.HasSuffix(err.Error(), want) {
		t.Errorf("DeleteGatewayModelDefinition() = %v, want it to end with %q", err, want)
	}
	if sent := server.count(http.MethodDelete, route); sent != 1 {
		t.Errorf("the delete was sent %d times, want once", sent)
	}
}

// The lists are one answer each, and an empty object when there is nothing.
func TestGatewayLists(t *testing.T) {
	t.Parallel()
	serve := func(t *testing.T, route, body string) *Client {
		t.Helper()
		routes := plainServer(t)
		routes["GET"+gatewayRoute+route] = reply{status: 200, body: body}
		c, _ := newTestClient(t, newFake(t, routes).URL)
		return c
	}
	empty := testdata(t, "empty.json")

	t.Run("secrets", func(t *testing.T) {
		t.Parallel()
		got, err := serve(t, "secrets/list", testdata(t, "gateway-secret-list.json")).ListGatewaySecrets(t.Context())
		if err != nil || len(got) != 2 {
			t.Fatalf("ListGatewaySecrets() = %+v, %v; want two secrets", got, err)
		}
		if got[0].ID != probeSecret || got[0].Name != "probe-bedrock" || got[1].Name != "probe-minimal" ||
			!slices.Equal(got[0].Keys(), []string{"api_key"}) {
			t.Errorf("ListGatewaySecrets() = %+v", got)
		}
		if got, err := serve(t, "secrets/list", empty).ListGatewaySecrets(t.Context()); err != nil || len(got) != 0 {
			t.Errorf("ListGatewaySecrets() of a server without secrets = %+v, %v", got, err)
		}
	})
	t.Run("model definitions", func(t *testing.T) {
		t.Parallel()
		listed := testdata(t, "gateway-model-definition-list.json")
		got, err := serve(t, "model-definitions/list", listed).ListGatewayModelDefinitions(t.Context(), "")
		if err != nil || len(got) != 2 {
			t.Fatalf("ListGatewayModelDefinitions() = %+v, %v; want two model definitions", got, err)
		}
		if got[0].ID != probeModelDefinition || got[0].Name != "probe-model-renamed" || got[1].Name != "probe-second" ||
			got[1].SecretID != "s-2f152b669e8c4d0085c6d15b68a6cb5b" {
			t.Errorf("ListGatewayModelDefinitions() = %+v", got)
		}
		none, err := serve(t, "model-definitions/list", empty).ListGatewayModelDefinitions(t.Context(), probeSecret)
		if err != nil || len(none) != 0 {
			t.Errorf("ListGatewayModelDefinitions() of a secret nothing uses = %+v, %v", none, err)
		}
	})
	t.Run("endpoints", func(t *testing.T) {
		t.Parallel()
		got, err := serve(t, "endpoints/list", testdata(t, "gateway-endpoint-list.json")).ListGatewayEndpoints(t.Context())
		if err != nil || len(got) != 1 {
			t.Fatalf("ListGatewayEndpoints() = %+v, %v; want one endpoint", got, err)
		}
		const used = "d-fa8a4681a913415aba442ed50a241f26"
		if got[0].ID != probeEndpoint || got[0].Name != "probe-endpoint" || !got[0].Uses(used) || got[0].Uses(probeModelDefinition) {
			t.Errorf("ListGatewayEndpoints() = %+v, want the endpoint that uses %s and no other model definition", got, used)
		}
		if got, err := serve(t, "endpoints/list", empty).ListGatewayEndpoints(t.Context()); err != nil || len(got) != 0 {
			t.Errorf("ListGatewayEndpoints() of a server without endpoints = %+v, %v", got, err)
		}
	})
}

func TestCreateGatewayEndpoint(t *testing.T) {
	t.Parallel()
	const route = "POST" + gatewayRoute + "endpoints/create"
	tests := []struct {
		name    string
		answer  reply
		wantErr string
		is      func(error) bool
	}{
		{name: "created", answer: reply{status: 200, body: testdata(t, "gateway-endpoint-create.json")}},
		{name: "no endpoint", answer: reply{status: 200, body: "{}"}, wantErr: `the answer has no "endpoint" with an id`, is: IsAmbiguousWrite},
		{
			name:    "the model definition does not exist",
			answer:  reply{status: 404, body: testdata(t, "gateway-model-definition-not-found.json")},
			wantErr: "RESOURCE_DOES_NOT_EXIST", is: IsNotFound,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[route] = tc.answer
			c, _ := newTestClient(t, newFake(t, routes).URL)
			got, err := c.CreateGatewayEndpoint(t.Context(), "probe-endpoint", "d-fa8a4681a913415aba442ed50a241f26")
			if tc.wantErr == "" {
				if err != nil || got.ID != probeEndpoint || got.Name != "probe-endpoint" ||
					!got.Uses("d-fa8a4681a913415aba442ed50a241f26") {
					t.Errorf("CreateGatewayEndpoint() = %+v, %v", got, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !tc.is(err) {
				t.Errorf("CreateGatewayEndpoint() = %+v, %v; want an error with %q", got, err, tc.wantErr)
			}
		})
	}
}

// An endpoint that is gone is "not found" to the delete, as for every other
// object.
func TestDeleteGatewayEndpointNotFound(t *testing.T) {
	t.Parallel()
	routes := plainServer(t)
	routes["DELETE"+gatewayRoute+"endpoints/delete"] = reply{status: 404, body: testdata(t, "gateway-endpoint-not-found.json")}
	c, _ := newTestClient(t, newFake(t, routes).URL)
	if err := c.DeleteGatewayEndpoint(t.Context(), probeEndpoint); !IsNotFound(err) {
		t.Errorf("DeleteGatewayEndpoint() = %v, want the error for an endpoint that does not exist", err)
	}
}
