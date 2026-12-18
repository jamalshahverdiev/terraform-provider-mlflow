package client

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The ids of the recorded answers about endpoints.
const (
	probeEndpoint        = "e-26de4026fc9943249e5b5996aa37af82"
	probeMinimalEndpoint = "e-53dc981f5c0443e3bb66c0785fba3c3a"
	probePrimary         = "d-167d1d5548bb4dee8dcb56cc515c2f21"
	probeSecond          = "d-a57be3b6ab1e4c44a31c907d4dc63715"
	probeFallback        = "d-fa5e194d245140cdab8b05a9222c70bd"
	noEndpoint           = "e-00000000000000000000000000000000"
)

// probeEndpointSettings are the settings gateway-endpoint-create.json was
// recorded with: two primary models that share the calls, a fallback, and
// usage tracking into an experiment of the probe's own.
func probeEndpointSettings() GatewayEndpointSettings {
	return GatewayEndpointSettings{
		Name: "probe-endpoint",
		Models: []GatewayEndpointModel{
			{ModelDefinitionID: probePrimary, LinkageType: GatewayPrimary, Weight: 0.7},
			{ModelDefinitionID: probeSecond, LinkageType: GatewayPrimary, Weight: 0.3},
			{ModelDefinitionID: probeFallback, LinkageType: GatewayFallback, Weight: 1, FallbackOrder: new(int64(1))},
		},
		RoutingStrategy: GatewayTrafficSplit,
		Fallback:        &GatewayFallbackConfig{Strategy: GatewaySequential, MaxAttempts: new(int64(2))},
		ExperimentID:    "1", UsageTracking: true,
	}
}

// probeEndpointJSON is how those settings travel. A weight is written as
// the shortest number that is the same 32-bit float: 0.7, and not the
// 0.699999988079071 that a 64-bit float makes of it.
const probeEndpointJSON = `"name":"probe-endpoint","model_configs":[` +
	`{"model_definition_id":"` + probePrimary + `","linkage_type":"PRIMARY","weight":0.7},` +
	`{"model_definition_id":"` + probeSecond + `","linkage_type":"PRIMARY","weight":0.3},` +
	`{"model_definition_id":"` + probeFallback + `","linkage_type":"FALLBACK","weight":1,"fallback_order":1}],` +
	`"routing_strategy":"REQUEST_BASED_TRAFFIC_SPLIT","fallback_config":{"strategy":"SEQUENTIAL","max_attempts":2},` +
	`"experiment_id":"1","usage_tracking":true`

func endpointCalls(t *testing.T) []apiCall {
	t.Helper()
	endpoints := gatewayRoute + "endpoints/"
	empty, endpoint := testdata(t, "empty.json"), testdata(t, "gateway-endpoint-create.json")
	update := func(change GatewayEndpointChange) func(context.Context, *Client) error {
		return func(ctx context.Context, c *Client) error {
			return c.UpdateGatewayEndpoint(ctx, probeEndpoint, change)
		}
	}
	return []apiCall{
		{
			name: "CreateGatewayEndpoint", route: "POST" + endpoints + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewayEndpoint(ctx, probeEndpointSettings())
				return err
			},
			wantBody: "{" + probeEndpointJSON + "}", success: endpoint,
		},
		{
			// Usage tracking is named also when it is off: left out, the
			// server takes it for on and makes an experiment of its own.
			name: "CreateGatewayEndpoint with nothing but a model", route: "POST" + endpoints + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewayEndpoint(ctx, GatewayEndpointSettings{
					Name: "probe-minimal", Models: []GatewayEndpointModel{{ModelDefinitionID: probePrimary, LinkageType: GatewayPrimary, Weight: 1}},
				})
				return err
			},
			wantBody: `{"name":"probe-minimal","model_configs":[{"model_definition_id":"` + probePrimary +
				`","linkage_type":"PRIMARY","weight":1}],"usage_tracking":false}`,
			success: testdata(t, "gateway-endpoint-get-minimal.json"),
		},
		{
			// Zero is a weight and a place among the fallbacks. Neither is
			// left out: the server takes a weight that is not named for 1.
			name: "CreateGatewayEndpoint with a weight and a fallback order of zero", route: "POST" + endpoints + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewayEndpoint(ctx, GatewayEndpointSettings{
					Name: "probe-minimal", Models: []GatewayEndpointModel{
						{ModelDefinitionID: probePrimary, LinkageType: GatewayPrimary},
						{ModelDefinitionID: probeFallback, LinkageType: GatewayFallback, FallbackOrder: new(int64(0))},
					},
				})
				return err
			},
			wantBody: `{"name":"probe-minimal","model_configs":[{"model_definition_id":"` + probePrimary +
				`","linkage_type":"PRIMARY","weight":0},{"model_definition_id":"` + probeFallback +
				`","linkage_type":"FALLBACK","weight":0,"fallback_order":0}],"usage_tracking":false}`,
			success: testdata(t, "gateway-endpoint-get-minimal.json"),
		},
		{
			name: "GetGatewayEndpoint", route: "GET" + endpoints + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetGatewayEndpoint(ctx, probeEndpoint)
				return err
			},
			wantQuery: "endpoint_id=" + probeEndpoint, success: endpoint, repeated: true,
		},
		{
			// Only the name: nothing else is in the request, and the server
			// keeps the models with their mapping ids.
			name: "UpdateGatewayEndpoint to another name", route: "POST" + endpoints + "update",
			invoke:   update(GatewayEndpointChange{Name: new("probe-endpoint-renamed")}),
			wantBody: `{"endpoint_id":"` + probeEndpoint + `","name":"probe-endpoint-renamed"}`,
			success:  testdata(t, "gateway-endpoint-update.json"), repeated: true,
		},
		{
			// The models together with the fallback configuration, here the
			// empty one that takes it away: without it in the request the
			// server would do the same without being asked.
			name: "UpdateGatewayEndpoint with other models", route: "POST" + endpoints + "update",
			invoke: update(GatewayEndpointChange{
				Models:   []GatewayEndpointModel{{ModelDefinitionID: probeSecond, LinkageType: GatewayPrimary, Weight: 1.0 / 3}},
				Fallback: &GatewayFallbackConfig{},
			}),
			wantBody: `{"endpoint_id":"` + probeEndpoint + `","model_configs":[{"model_definition_id":"` + probeSecond +
				`","linkage_type":"PRIMARY","weight":0.33333334}],"fallback_config":{}}`,
			success: testdata(t, "gateway-endpoint-update.json"), repeated: true,
		},
		{
			name: "UpdateGatewayEndpoint with everything else", route: "POST" + endpoints + "update",
			invoke: update(GatewayEndpointChange{
				RoutingStrategy: new(GatewayTrafficSplit), Fallback: &GatewayFallbackConfig{Strategy: GatewaySequential},
				ExperimentID: new("2"), UsageTracking: new(true),
			}),
			wantBody: `{"endpoint_id":"` + probeEndpoint + `","routing_strategy":"REQUEST_BASED_TRAFFIC_SPLIT",` +
				`"fallback_config":{"strategy":"SEQUENTIAL"},"experiment_id":"2","usage_tracking":true}`,
			success: endpoint, repeated: true,
		},
		{
			// Switched off, usage tracking needs no experiment, and false is
			// sent as what it is.
			name: "UpdateGatewayEndpoint to no usage tracking", route: "POST" + endpoints + "update",
			invoke:   update(GatewayEndpointChange{UsageTracking: new(false)}),
			wantBody: `{"endpoint_id":"` + probeEndpoint + `","usage_tracking":false}`,
			success:  endpoint, repeated: true,
		},
		{
			// In a body: the server answers an id in the query as missing.
			name: "DeleteGatewayEndpoint", route: "DELETE" + endpoints + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteGatewayEndpoint(ctx, probeEndpoint)
			},
			wantBody: `{"endpoint_id":"` + probeEndpoint + `"}`, success: empty, repeated: true,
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
			name: "SetGatewayEndpointTag", route: "POST" + endpoints + "set-tag",
			invoke: func(ctx context.Context, c *Client) error {
				return c.SetGatewayEndpointTag(ctx, probeEndpoint, "team", "")
			},
			// An empty value is a value, and is sent.
			wantBody: `{"endpoint_id":"` + probeEndpoint + `","key":"team","value":""}`, success: empty, repeated: true,
		},
		{
			name: "DeleteGatewayEndpointTag", route: "DELETE" + endpoints + "delete-tag",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteGatewayEndpointTag(ctx, probeEndpoint, "team")
			},
			wantBody: `{"endpoint_id":"` + probeEndpoint + `","key":"team"}`, success: empty, repeated: true,
		},
		{
			// Not safe to send twice: the second one would be answered as if
			// the endpoint were gone.
			name: "DetachGatewayEndpointModel", route: "POST" + endpoints + "models/detach",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DetachGatewayEndpointModel(ctx, probeEndpoint, probePrimary)
			},
			wantBody: `{"endpoint_id":"` + probeEndpoint + `","model_definition_id":"` + probePrimary + `"}`, success: empty,
		},
		{
			// Under the tracking URI, static prefix included, and outside
			// the API: it is the route an application calls.
			name: "InvokeGatewayEndpoint", route: "POST /gateway/probe-minimal/mlflow/invocations",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.InvokeGatewayEndpoint(ctx, "probe-minimal")
				return err
			},
			wantBody: `{"messages":[{"role":"user","content":"ping"}]}`,
			success:  testdata(t, "gateway-endpoint-invocation.json"),
		},
	}
}

func TestGatewayEndpointRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, endpointCalls(t))
}

func TestGatewayEndpointFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, endpointCalls(t))
}

// What the calls that return an endpoint make of an answer. They read the
// same body, so one table serves the create and the read.
func TestGatewayEndpointAnswers(t *testing.T) {
	t.Parallel()
	type test struct {
		name   string
		answer reply
		want   GatewayEndpoint
		gatewayFailure
	}
	full := GatewayEndpoint{
		ID: probeEndpoint, Name: "probe-endpoint", Models: probeEndpointSettings().Models,
		RoutingStrategy: GatewayTrafficSplit,
		Fallback:        GatewayFallbackConfig{Strategy: GatewaySequential, MaxAttempts: new(int64(2))},
		ExperimentID:    "1", UsageTracking: true, Tags: map[string]string{}, CreatedAt: 1797597085920,
	}
	tagged := full
	tagged.Tags = map[string]string{"team": "ml", "empty": ""}
	tests := []test{
		{name: "every field", answer: reply{status: 200, body: testdata(t, "gateway-endpoint-create.json")}, want: full},
		{
			// A tag without a value is a tag.
			name: "with tags", answer: reply{status: 200, body: testdata(t, "gateway-endpoint-get.json")}, want: tagged,
		},
		{
			// The weight nobody named is 1, and what an endpoint does not
			// have is not in the answer at all.
			name:   "nothing but a model",
			answer: reply{status: 200, body: testdata(t, "gateway-endpoint-get-minimal.json")},
			want: GatewayEndpoint{
				ID: probeMinimalEndpoint, Name: "probe-minimal", Tags: map[string]string{}, CreatedAt: 1797597085953,
				Models: []GatewayEndpointModel{{ModelDefinitionID: probePrimary, LinkageType: GatewayPrimary, Weight: 1}},
			},
		},
		{
			// A weight of a third comes back as the 32-bit float it was
			// stored as, and the fallback configuration that the update
			// took away as an empty object.
			name:   "after an update of the models",
			answer: reply{status: 200, body: testdata(t, "gateway-endpoint-update.json")},
			want: GatewayEndpoint{
				ID: probeEndpoint, Name: "probe-endpoint-renamed", RoutingStrategy: GatewayTrafficSplit,
				Models:       []GatewayEndpointModel{{ModelDefinitionID: probeSecond, LinkageType: GatewayPrimary, Weight: 0.33333334}},
				ExperimentID: "1", UsageTracking: true, Tags: map[string]string{"team": "ml", "empty": ""},
				CreatedAt: 1797597085920,
			},
		},
		{
			// The last model was detached: the endpoint is there, and has
			// none.
			name:   "without a model",
			answer: reply{status: 200, body: testdata(t, "gateway-endpoint-get-detached.json")},
			want:   GatewayEndpoint{ID: probeMinimalEndpoint, Name: "probe-minimal", Tags: map[string]string{}, CreatedAt: 1797597085953},
		},
	}
	database := func(name, file, wantErr string) gatewayFailure {
		return gatewayFailure{
			name: name, answer: reply{status: 400, body: testdata(t, file)}, wantErr: "HTTP 400 BAD_REQUEST: " + wantErr,
			is: IsBadRequest, isNot: IsAlreadyExists,
		}
	}
	failures := slices.Concat(gatewayFailures(t, "endpoint"), []gatewayFailure{
		{
			name:    "the endpoint does not exist",
			answer:  reply{status: 404, body: testdata(t, "gateway-endpoint-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: GatewayEndpoint not found (endpoint_id='" + noEndpoint + "')",
			is:      IsNotFound,
		},
		{
			// The same code as for the endpoint itself, in the words of a
			// create.
			name:    "a model definition does not exist",
			answer:  reply{status: 404, body: testdata(t, "gateway-endpoint-model-definition-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: Model definitions not found: d-00000000000000000000000000000000",
			is:      IsNotFound,
		},
		{
			name:    "a name the server does not take",
			answer:  reply{status: 400, body: testdata(t, "gateway-endpoint-invalid-name.json")},
			wantErr: "HTTP 400 INVALID_PARAMETER_VALUE: Invalid endpoint name 'probe endpoint'.", is: IsInvalidParameter,
		},
		// What only the database refuses. None of it is "already exists" to
		// the server, the name that is taken included.
		database("the name is taken", "gateway-endpoint-name-taken.json",
			"(sqlite3.IntegrityError) UNIQUE constraint failed: endpoints.workspace, endpoints.name"),
		database("the name is taken, on PostgreSQL", "gateway-endpoint-name-taken-postgres.json",
			`(psycopg.errors.UniqueViolation) duplicate key value violates unique constraint "uq_endpoints_workspace_name"`),
		database("the name is taken, on PostgreSQL and the driver of the older releases",
			"gateway-endpoint-name-taken-postgres-3.14.0.json",
			`(psycopg2.errors.UniqueViolation) duplicate key value violates unique constraint "uq_endpoints_workspace_name"`),
		database("a name longer than its column, on PostgreSQL", "gateway-endpoint-name-too-long-postgres.json",
			"(psycopg.errors.StringDataRightTruncation) value too long for type character varying(255)"),
		database("an experiment the server does not have", "gateway-endpoint-experiment-not-found.json",
			"(sqlite3.IntegrityError) FOREIGN KEY constraint failed"),
		database("an experiment the server does not have, on PostgreSQL", "gateway-endpoint-experiment-not-found-postgres.json",
			`(psycopg.errors.ForeignKeyViolation) insert or update on table "endpoints" violates foreign key constraint`),
		database("a model definition twice with one linkage type", "gateway-endpoint-model-twice.json",
			"(sqlite3.IntegrityError) UNIQUE constraint failed: endpoint_model_mappings.endpoint_id"),
	})
	tests = slices.Grow(tests, len(failures))
	for _, failed := range failures {
		tests = append(tests, test{name: failed.name, answer: failed.answer, gatewayFailure: failed})
	}
	calls := map[string]func(ctx context.Context, c *Client) (GatewayEndpoint, error){
		"POST" + gatewayRoute + "endpoints/create": func(ctx context.Context, c *Client) (GatewayEndpoint, error) {
			return c.CreateGatewayEndpoint(ctx, probeEndpointSettings())
		},
		"GET" + gatewayRoute + "endpoints/get": func(ctx context.Context, c *Client) (GatewayEndpoint, error) {
			return c.GetGatewayEndpoint(ctx, probeEndpoint)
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
				method, path, _ := strings.Cut(route, " ")
				if sent := server.count(method, path); sent != 1 {
					t.Errorf("the call was sent %d times, want once", sent)
				}
			})
		}
	}
}

// What the server answers to an update, a tag and a detach that it does not
// apply: each is the error of its class, without a word of the database.
func TestGatewayEndpointWritesRefused(t *testing.T) {
	t.Parallel()
	endpoints := gatewayRoute + "endpoints/"
	rename := func(ctx context.Context, c *Client) error {
		return c.UpdateGatewayEndpoint(ctx, probeMinimalEndpoint, GatewayEndpointChange{Name: new("probe-endpoint")})
	}
	tests := []struct {
		name, route string
		answer      reply
		call        func(ctx context.Context, c *Client) error
		is          func(error) bool
		wantErr     string
	}{
		{
			name: "a rename onto a name that is taken", route: "POST" + endpoints + "update", call: rename,
			answer: reply{status: 400, body: testdata(t, "gateway-endpoint-rename-taken.json")}, is: IsBadRequest,
			wantErr: "HTTP 400 BAD_REQUEST: (sqlite3.IntegrityError) UNIQUE constraint failed: endpoints.workspace, endpoints.name",
		},
		{
			name: "a rename onto a name that is taken, on PostgreSQL", route: "POST" + endpoints + "update", call: rename,
			answer: reply{status: 400, body: testdata(t, "gateway-endpoint-rename-taken-postgres.json")}, is: IsBadRequest,
			wantErr: `HTTP 400 BAD_REQUEST: (psycopg.errors.UniqueViolation) duplicate key value violates unique constraint`,
		},
		{
			// In other words than a create has for the same thing.
			name: "an update with a model definition the server does not have", route: "POST" + endpoints + "update",
			call: func(ctx context.Context, c *Client) error {
				return c.UpdateGatewayEndpoint(ctx, probeMinimalEndpoint, GatewayEndpointChange{
					Models:   []GatewayEndpointModel{{ModelDefinitionID: "d-00000000000000000000000000000000", LinkageType: GatewayPrimary, Weight: 1}},
					Fallback: &GatewayFallbackConfig{},
				})
			},
			answer: reply{status: 404, body: testdata(t, "gateway-endpoint-update-model-definition-not-found.json")}, is: IsNotFound,
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: GatewayModelDefinition not found " +
				"(model_definition_id='d-00000000000000000000000000000000')",
		},
		{
			name: "a tag longer than its column, on PostgreSQL", route: "POST" + endpoints + "set-tag",
			call: func(ctx context.Context, c *Client) error {
				return c.SetGatewayEndpointTag(ctx, probeMinimalEndpoint, strings.Repeat("k", 251), "v")
			},
			answer: reply{status: 400, body: testdata(t, "gateway-endpoint-tag-too-long-postgres.json")}, is: IsBadRequest,
			wantErr: "HTTP 400 BAD_REQUEST: (psycopg.errors.StringDataRightTruncation) value too long for type character varying(250)",
		},
		{
			// In the code of an endpoint that is gone, and the endpoint is
			// there.
			name: "a detach of a model definition that is not attached", route: "POST" + endpoints + "models/detach",
			call: func(ctx context.Context, c *Client) error {
				return c.DetachGatewayEndpointModel(ctx, probeMinimalEndpoint, probePrimary)
			},
			answer: reply{status: 404, body: testdata(t, "gateway-endpoint-model-not-attached.json")}, is: IsNotFound,
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: Model definition '" + probePrimary + "' is not attached to endpoint '" +
				probeMinimalEndpoint + "'",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[tc.route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			err := tc.call(t.Context(), c)
			if err == nil || !tc.is(err) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("the call = %v, want an error of its class with %q", err, tc.wantErr)
			}
			if IsAmbiguousWrite(err) || IsAlreadyExists(err) {
				t.Errorf("%v is taken for a write whose fate is open, or for a name that is taken", err)
			}
			for _, statement := range []string{"[SQL", "parameters"} {
				if strings.Contains(err.Error(), statement) {
					t.Errorf("the error holds %q of the statement of the database: %v", statement, err)
				}
			}
			method, path, _ := strings.Cut(tc.route, " ")
			if sent := server.count(method, path); sent != 1 {
				t.Errorf("the call was sent %d times, want once", sent)
			}
		})
	}
}

// Two requests would make the server do what nobody asked for, and neither
// is ever sent: usage tracking without an experiment, for which the server
// makes one of its own, and the models without the fallback configuration,
// which the server then resets.
func TestGatewayEndpointRequestsThatAreNotSent(t *testing.T) {
	t.Parallel()
	models := []GatewayEndpointModel{{ModelDefinitionID: probePrimary, LinkageType: GatewayPrimary, Weight: 1}}
	tests := []struct {
		name string
		call func(ctx context.Context, c *Client) error
		want error
	}{
		{
			name: "a create with usage tracking and no experiment", want: errUntrackedUsage,
			call: func(ctx context.Context, c *Client) error {
				_, err := c.CreateGatewayEndpoint(ctx, GatewayEndpointSettings{Name: "probe", Models: models, UsageTracking: true})
				return err
			},
		},
		{
			name: "an update that switches usage tracking on and names no experiment", want: errUntrackedUsage,
			call: func(ctx context.Context, c *Client) error {
				return c.UpdateGatewayEndpoint(ctx, probeEndpoint, GatewayEndpointChange{UsageTracking: new(true)})
			},
		},
		{
			name: "an update that switches usage tracking on with an empty experiment", want: errUntrackedUsage,
			call: func(ctx context.Context, c *Client) error {
				return c.UpdateGatewayEndpoint(ctx, probeEndpoint, GatewayEndpointChange{UsageTracking: new(true), ExperimentID: new("")})
			},
		},
		{
			name: "an update of the models without the fallback configuration", want: errFallbackReset,
			call: func(ctx context.Context, c *Client) error {
				return c.UpdateGatewayEndpoint(ctx, probeEndpoint, GatewayEndpointChange{Models: models})
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := newFake(t, plainServer(t))
			c, _ := newTestClient(t, server.URL)
			if err := tc.call(t.Context(), c); !errors.Is(err, tc.want) {
				t.Errorf("the call = %v, want %v", err, tc.want)
			}
			for _, sent := range server.seenRequests() {
				if strings.Contains(sent.path, "/gateway/") {
					t.Errorf("the request was sent all the same: %s %s %s", sent.method, sent.path, sent.body)
				}
			}
		})
	}
}

// The list is one answer, an empty object when there is nothing, and each
// endpoint comes with its models and its tags.
func TestListGatewayEndpoints(t *testing.T) {
	t.Parallel()
	serve := func(t *testing.T, body string) *Client {
		t.Helper()
		routes := plainServer(t)
		routes["GET"+gatewayRoute+"endpoints/list"] = reply{status: 200, body: body}
		c, _ := newTestClient(t, newFake(t, routes).URL)
		return c
	}
	got, err := serve(t, testdata(t, "gateway-endpoint-list.json")).ListGatewayEndpoints(t.Context())
	if err != nil || len(got) != 2 {
		t.Fatalf("ListGatewayEndpoints() = %+v, %v; want two endpoints", got, err)
	}
	full, minimal := got[0], got[1]
	if full.ID != probeEndpoint || full.Name != "probe-endpoint" || !reflect.DeepEqual(full.Models, probeEndpointSettings().Models) ||
		!reflect.DeepEqual(full.Tags, map[string]string{"team": "ml", "empty": ""}) || !full.Uses(probeFallback) {
		t.Errorf("ListGatewayEndpoints() = %+v first, want the endpoint with three models and two tags", full)
	}
	if minimal.ID != probeMinimalEndpoint || !minimal.Uses(probePrimary) || minimal.Uses(probeSecond) {
		t.Errorf("ListGatewayEndpoints() = %+v second, want the endpoint that uses %s and no other model definition", minimal, probePrimary)
	}
	if got, err := serve(t, testdata(t, "empty.json")).ListGatewayEndpoints(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("ListGatewayEndpoints() of a server without endpoints = %+v, %v", got, err)
	}
}

// A fallback configuration is none when it has neither member, however the
// server spells that.
func TestGatewayFallbackConfigIsZero(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		config GatewayFallbackConfig
		want   bool
	}{
		{name: "nothing", want: true},
		{name: "a strategy", config: GatewayFallbackConfig{Strategy: GatewaySequential}},
		{name: "a number of attempts alone", config: GatewayFallbackConfig{MaxAttempts: new(int64(3))}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.config.IsZero(); got != tc.want {
				t.Errorf("IsZero() = %t, want %t", got, tc.want)
			}
		})
	}
}

// The call of a model: the answer names the model that answered, and
// anything else is no success.
func TestInvokeGatewayEndpoint(t *testing.T) {
	t.Parallel()
	const route = "POST /gateway/probe-minimal/mlflow/invocations"
	tests := []struct {
		name    string
		answer  reply
		want    string
		wantErr string
	}{
		{name: "answered", answer: reply{status: 200, body: testdata(t, "gateway-endpoint-invocation.json")}, want: "receiver"},
		{name: "an answer without a model", answer: reply{status: 200, body: "{}"}, wantErr: `the answer names no "model"`},
		{
			// The gateway answers in a shape of its own, which is not the
			// one of MLflow's API.
			name:    "no endpoint of that name",
			answer:  reply{status: http.StatusNotFound, body: testdata(t, "gateway-endpoint-invocation-not-found.json")},
			wantErr: "HTTP 404",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[route] = tc.answer
			c, _ := newTestClient(t, newFake(t, routes).URL)
			got, err := c.InvokeGatewayEndpoint(t.Context(), "probe-minimal")
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || IsNotFound(err) {
					t.Errorf("InvokeGatewayEndpoint() = %q, %v; want an error with %q that is not \"the object is gone\"", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Errorf("InvokeGatewayEndpoint() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}
