package provider

import (
	"maps"
	"net/http"
	"strings"
	"testing"
)

const (
	gatewayEndpointType = "mlflow_gateway_endpoint"

	// The endpoints of gateway-endpoint-create.json and
	// gateway-endpoint-get-minimal.json, and the three model definitions the
	// first one routes to.
	probeGatewayEndpoint    = "e-26de4026fc9943249e5b5996aa37af82"
	probeMinimalEndpoint    = "e-53dc981f5c0443e3bb66c0785fba3c3a"
	probePrimaryDefinition  = "d-167d1d5548bb4dee8dcb56cc515c2f21"
	probeSecondDefinition   = "d-a57be3b6ab1e4c44a31c907d4dc63715"
	probeFallbackDefinition = "d-fa5e194d245140cdab8b05a9222c70bd"
	noSuchDefinition        = "d-00000000000000000000000000000000"

	endpointCreateRoute    = "POST" + gatewayRoute + "endpoints/create"
	endpointGetRoute       = "GET" + gatewayRoute + "endpoints/get"
	endpointUpdateRoute    = "POST" + gatewayRoute + "endpoints/update"
	endpointDeleteRoute    = "DELETE" + gatewayRoute + "endpoints/delete"
	endpointSetTagRoute    = "POST" + gatewayRoute + "endpoints/set-tag"
	endpointDeleteTagRoute = "DELETE" + gatewayRoute + "endpoints/delete-tag"
	budgetListRoute        = "GET" + gatewayRoute + "budgets/list"
	experimentGetRoute     = "GET /api/2.0/mlflow/experiments/get"

	endpointRead       = "3.0:gateway/endpoints/get?endpoint_id=" + probeGatewayEndpoint
	budgetList         = "3.0:gateway/budgets/list?max_results=1000"
	endpointDeleteLine = `DELETE 3.0:gateway/endpoints/delete {"endpoint_id":"` + probeGatewayEndpoint + `"}`

	// The models of the probe as a request names them.
	probeModelsJSON = `{"model_definition_id":"` + probePrimaryDefinition + `","linkage_type":"PRIMARY","weight":0.7},` +
		`{"model_definition_id":"` + probeSecondDefinition + `","linkage_type":"PRIMARY","weight":0.3},` +
		`{"model_definition_id":"` + probeFallbackDefinition + `","linkage_type":"FALLBACK","weight":1,"fallback_order":1}`
	probeFallbackJSON  = `"fallback_config":{"strategy":"SEQUENTIAL","max_attempts":2}`
	endpointCreateLine = `POST 3.0:gateway/endpoints/create {"name":"probe-endpoint","model_configs":[` + probeModelsJSON + `],` +
		`"routing_strategy":"REQUEST_BASED_TRAFFIC_SPLIT",` + probeFallbackJSON + `,"experiment_id":"1","usage_tracking":true}`
	trafficSplit         = "REQUEST_BASED_TRAFFIC_SPLIT"
	modelsPath           = `AttributeName("models")`
	routingStrategyPath  = `AttributeName("routing_strategy")`
	experimentIDPath     = `AttributeName("experiment_id")`
	untrackedUsageDetail = "usage_tracking is true and experiment_id is not set. Nothing was sent to the server."
)

// routed is one element of the models attribute. A weight of nil is one the
// configuration leaves to the default, and an order of nil is none.
func routed(definition any, linkage string, weight, order any) map[string]any {
	return map[string]any{"model_definition_id": definition, "linkage_type": linkage, "weight": weight, "fallback_order": order}
}

// probeModels are the models of gateway-endpoint-create.json as a state has
// them, in the order of the request that made them.
func probeModels() []map[string]any {
	return []map[string]any{
		routed(probePrimaryDefinition, "PRIMARY", 0.7, nil),
		routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
		routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)),
	}
}

func sequential(attempts any) map[string]any {
	return map[string]any{"strategy": "SEQUENTIAL", "max_attempts": attempts}
}

// endpointConfig is a configuration of the endpoint of
// gateway-endpoint-create.json. The fallback leaves its weight to the
// default.
func endpointConfig(changes attributes) attributes {
	models := probeModels()
	models[2]["weight"] = nil
	config := attributes{
		"name": "probe-endpoint", "models": models, "routing_strategy": trafficSplit, "fallback": sequential(int64(2)),
		"usage_tracking": true, "experiment_id": "1",
	}
	maps.Copy(config, changes)
	return config
}

// endpointProbe is the state of that endpoint.
func endpointProbe(changes attributes) attributes {
	state := attributes{
		"id": probeGatewayEndpoint, "name": "probe-endpoint", "models": probeModels(), "routing_strategy": trafficSplit,
		"fallback": sequential(int64(2)), "usage_tracking": true, "experiment_id": "1", "tags": nil,
		"workspace": "default", "created_at": int64(1797597085920),
	}
	maps.Copy(state, changes)
	return state
}

// endpointTagged is the state of gateway-endpoint-get.json: the same
// endpoint with two tags.
func endpointTagged(changes attributes) attributes {
	state := endpointProbe(attributes{"tags": map[string]string{"team": "ml", "empty": ""}})
	maps.Copy(state, changes)
	return state
}

// endpointUpdated is the state of gateway-endpoint-update.json: renamed,
// with one model whose weight is a third, and without a fallback
// configuration.
func endpointUpdated() attributes {
	return endpointTagged(attributes{
		"name": "probe-endpoint-renamed", "fallback": nil,
		"models": []map[string]any{routed(probeSecondDefinition, "PRIMARY", 0.33333334, nil)},
	})
}

// endpointMinimal is the state of gateway-endpoint-get-minimal.json: one
// model and nothing else.
func endpointMinimal(changes attributes) attributes {
	state := attributes{
		"id": probeMinimalEndpoint, "name": "probe-minimal", "routing_strategy": nil, "fallback": nil,
		"models":         []map[string]any{routed(probePrimaryDefinition, "PRIMARY", int64(1), nil)},
		"usage_tracking": false, "experiment_id": nil, "tags": nil, "workspace": "default", "created_at": int64(1797597085953),
	}
	maps.Copy(state, changes)
	return state
}

func endpointUpdateLine(members ...string) string {
	return `POST 3.0:gateway/endpoints/update {` +
		strings.Join(append([]string{`"endpoint_id":"` + probeGatewayEndpoint + `"`}, members...), ",") + "}"
}

func endpointTagLine(key, value string) string {
	return `POST 3.0:gateway/endpoints/set-tag {"endpoint_id":"` + probeGatewayEndpoint + `","key":"` + key + `","value":"` + value + `"}`
}

func endpointFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-endpoint-create.json"))
}

func endpointWithTags(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-endpoint-get.json"))
}

func endpointNotFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "gateway-endpoint-not-found.json")}
}

func endpointsListed(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-endpoint-list.json"))
}

func TestGatewayEndpointCreate(t *testing.T) {
	taken := func(t *testing.T) answer {
		return refusedWith(t, http.StatusBadRequest, "gateway-endpoint-name-taken.json")
	}
	tagged := endpointConfig(attributes{"tags": map[string]string{"team": "ml", "empty": ""}})
	tests := []struct {
		name         string
		workspaces   bool
		auth         bool
		nonAdmin     bool
		gatewayOff   bool
		version      string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the state is what the server returns", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState: endpointProbe(nil), wantRequests: []string{endpointCreateLine, endpointRead},
		},
		{
			// The tags travel in calls of their own, after the create and in
			// the order of their keys.
			name: "with tags: each in a call of its own", config: tagged,
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointSetTagRoute, emptyObject(t)).
					on(endpointGetRoute, endpointWithTags(t))
			},
			wantState:    endpointTagged(nil),
			wantRequests: []string{endpointCreateLine, endpointTagLine("empty", ""), endpointTagLine("team", "ml"), endpointRead},
		},
		{
			name: "in a workspace", workspaces: true, config: endpointConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState:    endpointProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{endpointCreateLine + " [in team-a]", endpointRead + " [in team-a]"},
		},
		{
			// Usage tracking is named also when it is off, and a weight
			// nobody wrote is sent as the default.
			name: "nothing but a model: usage tracking is sent as off",
			config: attributes{
				"name": "probe-minimal", "models": []map[string]any{routed(probePrimaryDefinition, "PRIMARY", nil, nil)},
			},
			script: func(t *testing.T, server *scripted) {
				minimal := ok(recorded(t, "gateway-endpoint-get-minimal.json"))
				server.on(endpointCreateRoute, minimal).on(endpointGetRoute, minimal)
			},
			wantState: endpointMinimal(nil),
			wantRequests: []string{
				`POST 3.0:gateway/endpoints/create {"name":"probe-minimal","model_configs":[{"model_definition_id":"` +
					probePrimaryDefinition + `","linkage_type":"PRIMARY","weight":1}],"usage_tracking":false}`,
				"3.0:gateway/endpoints/get?endpoint_id=" + probeMinimalEndpoint,
			},
		},
		{
			// The experiment is kept by the server while usage tracking is
			// off, so it is sent with a create that has it switched off.
			name:   "an experiment and no usage tracking: the experiment is sent all the same",
			config: endpointConfig(attributes{"usage_tracking": false}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState: endpointProbe(nil),
			wantRequests: []string{
				strings.Replace(endpointCreateLine, `"usage_tracking":true`, `"usage_tracking":false`, 1), endpointRead,
			},
		},
		{
			// Zero is a weight and a place among the fallbacks, and neither is
			// left out of the request: the server would take a weight that is
			// not named for one.
			name: "a weight and a fallback order of zero are sent as they are",
			config: attributes{"name": "probe-minimal", "models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", int64(0), nil), routed(probeSecondDefinition, "FALLBACK", int64(0), int64(0)),
			}},
			script: func(t *testing.T, server *scripted) {
				minimal := ok(recorded(t, "gateway-endpoint-get-minimal.json"))
				server.on(endpointCreateRoute, minimal).on(endpointGetRoute, minimal)
			},
			wantState: endpointMinimal(nil),
			wantRequests: []string{
				`POST 3.0:gateway/endpoints/create {"name":"probe-minimal","model_configs":[{"model_definition_id":"` +
					probePrimaryDefinition + `","linkage_type":"PRIMARY","weight":0},{"model_definition_id":"` +
					probeSecondDefinition + `","linkage_type":"FALLBACK","weight":0,"fallback_order":0}],"usage_tracking":false}`,
				"3.0:gateway/endpoints/get?endpoint_id=" + probeMinimalEndpoint,
			},
		},
		{
			// The server answers the read in another order than the request,
			// as it does on PostgreSQL. The state keeps the order of the plan.
			name: "the server returns the models in an order of its own: the state has the one of the plan",
			config: endpointConfig(attributes{"models": []map[string]any{
				routed(probeFallbackDefinition, "FALLBACK", nil, int64(1)), routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
				routed(probePrimaryDefinition, "PRIMARY", 0.7, nil),
			}}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState: endpointProbe(attributes{"models": []map[string]any{
				routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)), routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
				routed(probePrimaryDefinition, "PRIMARY", 0.7, nil),
			}}),
			wantRequests: []string{
				strings.Replace(endpointCreateLine, probeModelsJSON,
					`{"model_definition_id":"`+probeFallbackDefinition+`","linkage_type":"FALLBACK","weight":1,"fallback_order":1},`+
						`{"model_definition_id":"`+probeSecondDefinition+`","linkage_type":"PRIMARY","weight":0.3},`+
						`{"model_definition_id":"`+probePrimaryDefinition+`","linkage_type":"PRIMARY","weight":0.7}`, 1),
				endpointRead,
			},
		},
		{
			name:   "every attribute of the state is the server's, and none the plan's",
			config: tagged,
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointSetTagRoute, emptyObject(t)).
					on(endpointGetRoute, ok(recorded(t, "gateway-endpoint-update.json")))
			},
			wantState:    endpointUpdated(),
			wantRequests: []string{endpointCreateLine, endpointTagLine("empty", ""), endpointTagLine("team", "ml"), endpointRead},
		},
		{
			// A server newer than the tested releases is sent a strategy that
			// none of them has, and drops it with a success, as they do. The
			// state says what it holds, and the error says why.
			name:    "a newer server drops a strategy it does not know: the state is the server's, and the lost strategy is said",
			version: "3.19.0",
			config: attributes{
				"name": "probe-minimal", "models": []map[string]any{routed(probePrimaryDefinition, "PRIMARY", nil, nil)},
				"routing_strategy": "ROUND_ROBIN", "fallback": map[string]any{"strategy": "RANDOM"},
			},
			script: func(t *testing.T, server *scripted) {
				minimal := ok(recorded(t, "gateway-endpoint-get-minimal.json"))
				server.on(endpointCreateRoute, minimal).on(endpointGetRoute, minimal)
			},
			wantState: endpointMinimal(nil),
			wantErrors: []string{
				"The server did not take the routing strategy",
				"The endpoint was written with the routing strategy ROUND_ROBIN, and the server answered with a success and holds none.",
				"The MLflow releases this provider is tested with have these for the routing strategy: REQUEST_BASED_TRAFFIC_SPLIT.",
				"The server did not take the fallback strategy", "holds none", "for the fallback strategy: SEQUENTIAL.",
			},
			wantRequests: []string{
				`POST 3.0:gateway/endpoints/create {"name":"probe-minimal","model_configs":[{"model_definition_id":"` +
					probePrimaryDefinition + `","linkage_type":"PRIMARY","weight":1}],"routing_strategy":"ROUND_ROBIN",` +
					`"fallback_config":{"strategy":"RANDOM"},"usage_tracking":false}`,
				"3.0:gateway/endpoints/get?endpoint_id=" + probeMinimalEndpoint,
			},
		},
		{
			// The endpoint is there, and a tag is not. Without the endpoint in
			// the state the next apply would find its own name taken.
			name: "created, and a tag fails: in the state, with what the server has", config: tagged,
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).
					on(endpointSetTagRoute, emptyObject(t), refusedWith(t, http.StatusForbidden, "forbidden.txt")).
					on(endpointGetRoute, endpointFound(t))
			},
			wantState:    endpointProbe(attributes{"tags": map[string]string{}}),
			wantRequests: []string{endpointCreateLine, endpointTagLine("empty", ""), endpointTagLine("team", "ml"), endpointRead},
			wantErrors: []string{
				"The endpoint was created and its tags could not be written", "was created with the id " + probeGatewayEndpoint,
				"MLflow takes the tags of an endpoint in calls of their own, and one of them failed", "Permission denied",
				"It is in the Terraform state.", "tainted",
			},
		},
		{
			name: "created, a tag fails and so does the read: in the state, with what the create answered", config: tagged,
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointSetTagRoute, badGateway).on(endpointGetRoute, badGateway)
			},
			wantState:    endpointProbe(attributes{"tags": map[string]string{}}),
			wantRequests: []string{endpointCreateLine, endpointTagLine("empty", ""), endpointRead},
			wantErrors:   []string{"The endpoint was created and its tags could not be written", "It is in the Terraform state."},
		},
		{
			name: "created and not read back: in the state all the same, with what the create answered", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, endpointFound(t)).on(endpointGetRoute, badGateway)
			},
			wantState: endpointProbe(nil), wantRequests: []string{endpointCreateLine, endpointRead},
			wantErrors: []string{
				"The endpoint was created and could not be read", "was created with the id " + probeGatewayEndpoint,
				"It is in the Terraform state.", "tainted",
			},
		},
		{
			// MLflow says it in the words of its database, which are not
			// repeated. Without the basic-auth app that refusal is the end of
			// a create that stored nothing: the endpoint was there before.
			name: "the name is taken: the holder is found in the list, and nothing is taken over", workspaces: true,
			config: endpointConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, taken(t)).on(endpointListRoute, endpointsListed(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantRequests: []string{endpointCreateLine + " [in team-a]", endpointList + " [in team-a]", endpointRead + " [in team-a]"},
			wantErrors: []string{
				"The endpoint already exists",
				`An endpoint named "probe-endpoint" already exists in the workspace "team-a", with the id ` + probeGatewayEndpoint + ".",
				"The provider does not take over an endpoint it did not create.",
				"terraform import mlflow_gateway_endpoint.<name> team-a/" + probeGatewayEndpoint, "`tofu import`",
			},
			wantAbsent: []string{"not confirmed", "refused a part of the request", "endpoints.workspace", "sqlite3"},
		},
		{
			name: "the name is taken, on PostgreSQL: the same, without the words of that database", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-name-taken-postgres.json")).
					on(endpointListRoute, endpointsListed(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantRequests: []string{endpointCreateLine, endpointList, endpointRead},
			wantErrors: []string{
				"The endpoint already exists", "terraform import mlflow_gateway_endpoint.<name> " + probeGatewayEndpoint,
			},
			wantAbsent: []string{"not confirmed", "uq_endpoints_workspace_name", "psycopg", "DETAIL", "probe-minimal"},
		},
		{
			// With the basic-auth app a create has a second step, which the
			// database can refuse after the endpoint was stored: the error
			// leaves open whose endpoint it is.
			name: "the name is taken, under the basic-auth app: this request may have stored the endpoint", auth: true,
			config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, taken(t)).on(endpointListRoute, endpointsListed(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantRequests: []string{endpointCreateLine, endpointList, endpointRead},
			wantErrors: []string{
				"The creation of the endpoint was not confirmed", "The database of the MLflow server refused a part of the request.",
				`The server now holds an endpoint named "probe-endpoint", with the id ` + probeGatewayEndpoint + ".",
				"cannot tell whether this request created it or it was there before",
				"terraform import mlflow_gateway_endpoint.<name> " + probeGatewayEndpoint, "`tofu import`",
			},
			wantAbsent: []string{"already exists", "endpoints.workspace", "sqlite3"},
		},
		{
			name: "the name may be taken, and the list fails: said as what was asked", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, taken(t)).on(endpointListRoute, badGateway)
			},
			wantRequests: []string{endpointCreateLine, endpointList},
			wantErrors: []string{
				"Cannot create the endpoint", "The database of the MLflow server refused the request.",
				`The provider then looked for an endpoint named "probe-endpoint", to see whether the name is taken, and that failed`,
				"HTTP 502",
			},
			wantAbsent: []string{"may have stored", "endpoints.workspace", "terraform import"},
		},
		{
			// The basic-auth app lists the endpoints of every user of a
			// workspace and refuses the read of those of others.
			name: "the name is taken by an endpoint the user may not read: no import command", workspaces: true,
			auth: true, nonAdmin: true,
			config: endpointConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, taken(t)).on(endpointListRoute, endpointsListed(t)).
					on(endpointGetRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{endpointCreateLine + " [in team-a]", endpointList + " [in team-a]", endpointRead + " [in team-a]"},
			wantErrors: []string{
				"The creation of the endpoint was not confirmed", "with the id " + probeGatewayEndpoint,
				"It cannot be imported either: the server lists it and refuses the provider's user to read it",
			},
			wantAbsent: []string{"terraform import", "tofu import"},
		},
		{
			// The same answer of the database, for another reason: the name
			// is free, and the server has no such experiment.
			name: "an experiment the server does not have: said as that, after the server was asked", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-experiment-not-found.json")).
					on(endpointListRoute, emptyObject(t)).on(experimentGetRoute, notFound(t))
			},
			wantRequests: []string{endpointCreateLine, endpointList, "experiments/get?experiment_id=1"},
			wantErrors: []string{
				"The experiment does not exist", `The server has no experiment with the id "1", which is what experiment_id names.`,
				"Nothing was created.",
			},
			wantAbsent: []string{"FOREIGN KEY", "The database of the MLflow server"},
		},
		{
			name: "the same on PostgreSQL", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-experiment-not-found-postgres.json")).
					on(endpointListRoute, emptyObject(t)).on(experimentGetRoute, notFound(t))
			},
			wantRequests: []string{endpointCreateLine, endpointList, "experiments/get?experiment_id=1"},
			wantErrors:   []string{"The experiment does not exist", "Nothing was created."},
			wantAbsent:   []string{"fk_endpoints_experiment_id", "ForeignKeyViolation", "987654"},
		},
		{
			// On a server with workspaces the basic-auth app refuses a user
			// the experiment of somebody else, which says nothing of whether
			// the experiment is there.
			name: "the database refuses, and the experiment cannot be read: not called missing", workspaces: true,
			auth: true, nonAdmin: true, config: endpointConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-experiment-not-found.json")).
					on(endpointListRoute, emptyObject(t)).on(experimentGetRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{
				endpointCreateLine + " [in team-a]", endpointList + " [in team-a]", "experiments/get?experiment_id=1 [in team-a]",
			},
			wantErrors: []string{"Cannot create the endpoint", "The database of the MLflow server refused to store the endpoint."},
			wantAbsent: []string{"FOREIGN KEY", "The experiment does not exist"},
		},
		{
			name:   "a value the database does not take, with the name free and the experiment there: without its words",
			config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-name-too-long-postgres.json")).
					on(endpointListRoute, emptyObject(t)).on(experimentGetRoute, ok(recorded(t, "experiment-get.json")))
			},
			wantRequests: []string{endpointCreateLine, endpointList, "experiments/get?experiment_id=1"},
			wantErrors:   []string{"Cannot create the endpoint", "The database of the MLflow server refused to store the endpoint."},
			wantAbsent:   []string{"character varying", "psycopg", "The experiment does not exist"},
		},
		{
			// Answered in the code of an object that is gone, and there is no
			// endpoint yet that could be.
			name: "a model definition the server does not have: said as that", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusNotFound, "gateway-endpoint-model-definition-not-found.json"))
			},
			wantRequests: []string{endpointCreateLine},
			wantErrors: []string{
				"A model definition does not exist", "Model definitions not found: " + noSuchDefinition,
				"That is about model_definition_id of models, and not about the endpoint", "Nothing was created.",
			},
		},
		{
			name: "the answer is lost, and an endpoint has the name: named, and not taken over", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, badGateway).on(endpointListRoute, endpointsListed(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantRequests: []string{endpointCreateLine, endpointList, endpointRead},
			wantErrors: []string{
				"The creation of the endpoint was not confirmed", "the server may have applied the request all the same",
				`The server now holds an endpoint named "probe-endpoint", with the id ` + probeGatewayEndpoint + ".",
				"terraform import mlflow_gateway_endpoint.<name> " + probeGatewayEndpoint,
			},
		},
		{
			name: "the answer is lost, and nothing has the name", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(endpointListRoute, emptyObject(t))
			},
			wantRequests: []string{endpointCreateLine, endpointList},
			wantErrors:   []string{"Cannot create the endpoint", `The server holds no endpoint named "probe-endpoint"`, "Apply again."},
		},
		{
			name: "refused: the two things the auth app refuses a create for", workspaces: true,
			config: endpointConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{endpointCreateLine + " [in team-a]"},
			wantErrors: []string{
				"Cannot create the endpoint", "The server refuses this to the provider's user.",
				"An endpoint can also only route to model definitions that the provider's user may use",
				`also needs a role in the workspace, which is "team-a" here`,
			},
			wantAbsent: []string{"state rm"},
		},
		{
			name: "a workspace the server does not have", workspaces: true, config: endpointConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, refusedWith(t, http.StatusNotFound, "workspace-not-found.json"))
			},
			wantRequests: []string{endpointCreateLine + " [in team-a]"},
			wantErrors:   []string{"Cannot create the endpoint", "The workspace is the one the workspace attribute of this resource names."},
			wantAbsent:   []string{"A model definition does not exist"},
		},
		{
			name: "a gateway that is switched off, as the server says of itself: nothing is sent", gatewayOff: true,
			config: endpointConfig(nil), script: func(*testing.T, *scripted) {},
			wantErrors: []string{"The MLflow server does not support this", gatewayOffByInfo},
		},
		{
			// A server that does not report the switch, and has it.
			name: "a gateway that is switched off, as the answer says", config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointCreateRoute, gatewayOff(t))
			},
			wantRequests: []string{endpointCreateLine},
			wantErrors:   []string{"Cannot create the endpoint", gatewayOffByAnswer},
			wantAbsent:   []string{"NOT_IMPLEMENTED", "may have applied"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{
				t: t, workspaces: tc.workspaces, auth: tc.auth, nonAdmin: tc.nonAdmin, gatewayOff: tc.gatewayOff, version: tc.version,
			}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(gatewayEndpointType, nil, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestGatewayEndpointRead(t *testing.T) {
	reordered := []map[string]any{
		routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)), routed(probePrimaryDefinition, "PRIMARY", 0.7, nil),
		routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
	}
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		answer     func(t *testing.T) answer
		// wantState nil: the endpoint left the state.
		wantState   attributes
		wantRequest string
		// wantErrors are errors, after which the state is what it was.
		wantErrors []string
		wantAbsent []string
	}{
		{name: "as it was", state: endpointProbe(nil), answer: endpointFound, wantState: endpointProbe(nil)},
		{
			// Tags that nobody declared are tags Terraform answers for.
			name: "with tags somebody set", state: endpointProbe(nil), answer: endpointWithTags, wantState: endpointTagged(nil),
		},
		{
			name: "changed on the server", state: endpointProbe(nil),
			answer:    func(t *testing.T) answer { return ok(recorded(t, "gateway-endpoint-update.json")) },
			wantState: endpointUpdated(),
		},
		{
			// Somebody gave the endpoint a routing strategy and another
			// experiment, and switched usage tracking on.
			name:   "a routing strategy, an experiment and usage tracking that the state does not have",
			state:  endpointProbe(attributes{"routing_strategy": nil, "experiment_id": "2", "usage_tracking": false}),
			answer: endpointFound, wantState: endpointProbe(nil),
		},
		{
			name:      "no routing strategy, no experiment and no usage tracking any more",
			state:     endpointMinimal(attributes{"routing_strategy": trafficSplit, "experiment_id": "1", "usage_tracking": true}),
			answer:    func(t *testing.T) answer { return ok(recorded(t, "gateway-endpoint-get-minimal.json")) },
			wantState: endpointMinimal(nil), wantRequest: "3.0:gateway/endpoints/get?endpoint_id=" + probeMinimalEndpoint,
		},
		{
			// The order of the server means nothing. A state in another one
			// stays in its own: an order that changed with every read would be
			// a plan that is never empty.
			name: "the models in the order of the state, whatever order the server has", state: endpointProbe(attributes{"models": reordered}),
			answer: endpointFound, wantState: endpointProbe(attributes{"models": reordered}),
		},
		{
			// A model the state does not know comes after those it knows, and
			// one it knows and the server lacks is gone from its place.
			name: "a model was attached and another detached behind Terraform's back",
			state: endpointProbe(attributes{"models": []map[string]any{
				routed(probeSecondDefinition, "PRIMARY", 0.3, nil), routed(noSuchDefinition, "PRIMARY", int64(1), nil),
				routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)),
			}}),
			answer: endpointFound,
			wantState: endpointProbe(attributes{"models": []map[string]any{
				routed(probeSecondDefinition, "PRIMARY", 0.3, nil), routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)),
				routed(probePrimaryDefinition, "PRIMARY", 0.7, nil),
			}}),
		},
		{
			// The last model was detached. The endpoint is there, without one.
			name: "without a model: in the state, with none", state: endpointMinimal(nil),
			answer:      func(t *testing.T) answer { return ok(recorded(t, "gateway-endpoint-get-detached.json")) },
			wantState:   endpointMinimal(attributes{"models": []map[string]any{}}),
			wantRequest: "3.0:gateway/endpoints/get?endpoint_id=" + probeMinimalEndpoint,
		},
		{
			name:  "after an import: completed, with the models in the order of the server",
			state: imported(endpointProbe(nil), probeGatewayEndpoint), answer: endpointWithTags,
			wantState: endpointTagged(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", 0.7, nil), routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
				routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)),
			}}),
		},
		{
			name: "in the workspace of the state", workspaces: true, state: endpointProbe(attributes{"workspace": "team-a"}),
			answer: endpointFound, wantState: endpointProbe(attributes{"workspace": "team-a"}),
			wantRequest: endpointRead + " [in team-a]",
		},
		{name: "gone", state: endpointProbe(nil), answer: endpointNotFound},
		{
			name: "the 404 page of a proxy is not gone", state: endpointProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "missing-route.html") },
			wantState: endpointProbe(nil), wantErrors: []string{"Cannot read the endpoint", "HTTP 404"},
		},
		{
			name: "refused is not gone", state: endpointProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantState: endpointProbe(nil),
			wantErrors: []string{
				"Cannot read the endpoint", "Permission denied",
				"If the endpoint is gone, the plans of this resource keep failing with this refusal",
				"`terraform state rm <address>`",
			},
		},
		{
			name: "a workspace the server does not have is not gone", workspaces: true,
			state:     endpointProbe(attributes{"workspace": "team-a"}),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			wantState: endpointProbe(attributes{"workspace": "team-a"}), wantRequest: endpointRead + " [in team-a]",
			wantErrors: []string{"Cannot read the endpoint", "The endpoint is kept in the Terraform state."},
		},
		{
			name: "a gateway that is switched off is not gone", state: endpointProbe(nil), answer: gatewayOff,
			wantState: endpointProbe(nil), wantErrors: []string{"Cannot read the endpoint", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(endpointGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(gatewayEndpointType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			request := tc.wantRequest
			if request == "" {
				request = endpointRead
			}
			wantRequests(t, server, request)
		})
	}
}

func TestGatewayEndpointUpdate(t *testing.T) {
	renamed := endpointUpdateLine(`"name":"other"`)
	oneModel := []map[string]any{routed(probeSecondDefinition, "PRIMARY", 0.5, nil)}
	oneModelJSON := `"model_configs":[{"model_definition_id":"` + probeSecondDefinition + `","linkage_type":"PRIMARY","weight":0.5}]`
	updated := func(t *testing.T) answer { return ok(recorded(t, "gateway-endpoint-update.json")) }
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		config     attributes
		script     func(t *testing.T, server *scripted)
		// wantState nil: the state is what it was.
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			// Nothing but the name is in the request: the server keeps the
			// models with their mappings.
			name: "a rename sends the name and nothing else", state: endpointProbe(nil), config: endpointConfig(attributes{"name": "other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			// What the read says, which is the old name here.
			wantState: endpointProbe(nil), wantRequests: []string{renamed, endpointRead},
		},
		{
			// The server resets the fallback configuration in every update
			// that carries models and none. The read answers with other models
			// than the plan has: the one the plan knows first, then the rest.
			name: "other models travel with the fallback configuration, which did not change", state: endpointProbe(nil),
			config: endpointConfig(attributes{"models": oneModel}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState: endpointProbe(attributes{"models": []map[string]any{
				routed(probeSecondDefinition, "PRIMARY", 0.3, nil), routed(probePrimaryDefinition, "PRIMARY", 0.7, nil),
				routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)),
			}}),
			wantRequests: []string{endpointUpdateLine(oneModelJSON, probeFallbackJSON), endpointRead},
		},
		{
			name:   "other models of an endpoint without a fallback configuration: the empty one is sent",
			state:  endpointTagged(attributes{"fallback": nil}),
			config: endpointConfig(attributes{"models": oneModel, "fallback": nil, "tags": map[string]string{"team": "ml", "empty": ""}}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, updated(t)).on(endpointGetRoute, updated(t))
			},
			// The weight the server holds, which is not the one of the plan.
			wantState:    endpointUpdated(),
			wantRequests: []string{endpointUpdateLine(oneModelJSON, `"fallback_config":{}`), endpointRead},
		},
		{
			name: "the fallback configuration alone", state: endpointProbe(nil),
			config: endpointConfig(attributes{"fallback": sequential(nil)}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState:    endpointProbe(nil),
			wantRequests: []string{endpointUpdateLine(`"fallback_config":{"strategy":"SEQUENTIAL"}`), endpointRead},
		},
		{
			name: "no fallback configuration any more: the empty one takes it away", state: endpointProbe(nil),
			config: endpointConfig(attributes{"fallback": nil}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState: endpointProbe(nil), wantRequests: []string{endpointUpdateLine(`"fallback_config":{}`), endpointRead},
		},
		{
			name: "a routing strategy for an endpoint without one", state: endpointProbe(attributes{"routing_strategy": nil}),
			config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState:    endpointProbe(nil),
			wantRequests: []string{endpointUpdateLine(`"routing_strategy":"REQUEST_BASED_TRAFFIC_SPLIT"`), endpointRead},
		},
		{
			// Never without the experiment: the server would make one.
			name:  "usage tracking is switched on together with its experiment",
			state: endpointProbe(attributes{"usage_tracking": false}), config: endpointConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState:    endpointProbe(nil),
			wantRequests: []string{endpointUpdateLine(`"experiment_id":"1"`, `"usage_tracking":true`), endpointRead},
		},
		{
			// The experiment stays in the configuration and on the server.
			name: "usage tracking is switched off, and the experiment stays", state: endpointProbe(nil),
			config: endpointConfig(attributes{"usage_tracking": false}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState: endpointProbe(nil), wantRequests: []string{endpointUpdateLine(`"usage_tracking":false`), endpointRead},
		},
		{
			name: "another experiment", state: endpointProbe(nil), config: endpointConfig(attributes{"experiment_id": "2"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, endpointFound(t))
			},
			wantState: endpointProbe(nil), wantRequests: []string{endpointUpdateLine(`"experiment_id":"2"`), endpointRead},
		},
		{
			// The endpoint itself is as it is to be: no update is sent, and
			// the tags are those the server holds, not those the state had.
			name:   "tags alone: no update, a call for each tag that differs on the server",
			state:  endpointProbe(attributes{"tags": map[string]string{"gone": "x", "team": "old"}}),
			config: endpointConfig(attributes{"tags": map[string]string{"team": "ml", "new": "y"}}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointGetRoute, endpointWithTags(t)).on(endpointSetTagRoute, emptyObject(t)).
					on(endpointDeleteTagRoute, emptyObject(t))
			},
			wantState: endpointTagged(nil),
			wantRequests: []string{
				endpointRead, endpointTagLine("new", "y"),
				`DELETE 3.0:gateway/endpoints/delete-tag {"endpoint_id":"` + probeGatewayEndpoint + `","key":"empty"}`, endpointRead,
			},
		},
		{
			// The update was applied. The state says so, and the tags are
			// what the server has.
			name: "the update is applied and a tag fails: the state is what the server has", state: endpointProbe(nil),
			config: endpointConfig(attributes{"name": "other", "tags": map[string]string{"team": "ml"}}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, updated(t)).on(endpointGetRoute, endpointFound(t), updated(t)).
					on(endpointSetTagRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantState:    endpointUpdated(),
			wantRequests: []string{renamed, endpointRead, endpointTagLine("team", "ml"), endpointRead},
			wantErrors:   []string{"Cannot change the tags of the endpoint", "Permission denied"},
		},
		{
			// The words of the database again. The list tells that it is the
			// name, and whose it is.
			name: "a rename onto a name that is taken: the holder by its id, and nothing changed", workspaces: true,
			state:  endpointMinimal(attributes{"workspace": "team-a", "id": probeMinimalEndpoint}),
			config: attributes{"name": "probe-endpoint", "models": []map[string]any{routed(probePrimaryDefinition, "PRIMARY", nil, nil)}},
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-rename-taken-postgres.json")).
					on(endpointListRoute, endpointsListed(t))
			},
			wantRequests: []string{
				defaultWorkspaceAsked,
				`POST 3.0:gateway/endpoints/update {"endpoint_id":"` + probeMinimalEndpoint + `","name":"probe-endpoint"} [in team-a]`,
				endpointList + " [in team-a]",
			},
			wantErrors: []string{
				"The name is in use", `The endpoint "probe-minimal" cannot be renamed to "probe-endpoint"`,
				`that name belongs to another endpoint in the workspace "team-a", with the id ` + probeGatewayEndpoint + ".",
				"Nothing was changed, and the Terraform state keeps the old name.",
			},
			wantAbsent: []string{"uq_endpoints_workspace_name", "DETAIL", "psycopg"},
		},
		{
			name: "an experiment the server does not have: said as that", state: endpointProbe(nil),
			config: endpointConfig(attributes{"experiment_id": "987654"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-experiment-not-found.json")).
					on(experimentGetRoute, notFound(t))
			},
			wantRequests: []string{endpointUpdateLine(`"experiment_id":"987654"`), "experiments/get?experiment_id=987654"},
			wantErrors: []string{
				"The experiment does not exist", `The server has no experiment with the id "987654"`, "The endpoint was not changed.",
			},
			wantAbsent: []string{"FOREIGN KEY"},
		},
		{
			name: "the database refuses, and the experiment cannot be read: not called missing", state: endpointProbe(nil),
			config: endpointConfig(attributes{"experiment_id": "2"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-experiment-not-found.json")).
					on(experimentGetRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{endpointUpdateLine(`"experiment_id":"2"`), "experiments/get?experiment_id=2"},
			wantErrors:   []string{"Cannot change the endpoint", "The database of the MLflow server refused to store the endpoint."},
			wantAbsent:   []string{"FOREIGN KEY", "The experiment does not exist"},
		},
		{
			name: "the database refuses something else: without its words", state: endpointProbe(nil),
			config: endpointConfig(attributes{"experiment_id": "2"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, refusedWith(t, http.StatusBadRequest, "gateway-endpoint-experiment-not-found.json")).
					on(experimentGetRoute, ok(recorded(t, "experiment-get.json")))
			},
			wantRequests: []string{endpointUpdateLine(`"experiment_id":"2"`), "experiments/get?experiment_id=2"},
			wantErrors:   []string{"Cannot change the endpoint", "The database of the MLflow server refused to store the endpoint."},
			wantAbsent:   []string{"FOREIGN KEY", "The experiment does not exist"},
		},
		{
			// "Not found" for the model definition of the request, in the
			// code of an endpoint that is gone. The read tells which.
			name: "a model definition the server does not have: the endpoint is read, and stays in the state", state: endpointProbe(nil),
			config: endpointConfig(attributes{"models": oneModel}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, refusedWith(t, http.StatusNotFound, "gateway-endpoint-update-model-definition-not-found.json")).
					on(endpointGetRoute, endpointFound(t))
			},
			wantRequests: []string{endpointUpdateLine(oneModelJSON, probeFallbackJSON), endpointRead},
			wantErrors: []string{
				"A model definition does not exist", "GatewayModelDefinition not found (model_definition_id='" + noSuchDefinition + "')",
				"and not about the endpoint", "The endpoint was not changed.",
			},
			wantAbsent: []string{"Plan again"},
		},
		{
			name: "the endpoint is gone: said as that", state: endpointProbe(nil), config: endpointConfig(attributes{"models": oneModel}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointNotFound(t)).on(endpointGetRoute, endpointNotFound(t))
			},
			wantRequests: []string{endpointUpdateLine(oneModelJSON, probeFallbackJSON), endpointRead},
			wantErrors: []string{
				"Cannot change the endpoint", "The endpoint was removed on the server since the plan was made.", "Plan again",
			},
			wantAbsent: []string{"A model definition does not exist"},
		},
		{
			name: "not found, and the read that would tell which fails", state: endpointProbe(nil),
			config: endpointConfig(attributes{"models": oneModel}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointNotFound(t)).on(endpointGetRoute, badGateway)
			},
			wantRequests: []string{endpointUpdateLine(oneModelJSON, probeFallbackJSON), endpointRead},
			wantErrors: []string{
				"That is the answer for an endpoint that is gone and for a model definition the server does not have.",
				"The provider then read the endpoint, to tell which, and that failed",
			},
		},
		{
			name: "the answer is lost: the state stays, and the update can be sent again", state: endpointProbe(nil),
			config: endpointConfig(attributes{"name": "other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, badGateway)
			},
			wantRequests: []string{renamed},
			wantErrors:   []string{"The change of the endpoint was not confirmed", "Apply again"},
		},
		{
			name: "refused, for other models: with what the auth app refuses them for", state: endpointProbe(nil),
			config: endpointConfig(attributes{"models": oneModel}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{endpointUpdateLine(oneModelJSON, probeFallbackJSON)},
			wantErrors: []string{
				"Cannot change the endpoint", "Permission denied",
				"An endpoint can also only route to model definitions that the provider's user may use",
			},
		},
		{
			name: "changed and not read back: the state stays", state: endpointProbe(nil), config: endpointConfig(attributes{"name": "other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, endpointFound(t)).on(endpointGetRoute, badGateway)
			},
			wantRequests: []string{renamed, endpointRead},
			wantErrors:   []string{"Cannot read the endpoint"},
		},
		{
			name: "a gateway that is switched off, as the answer says", state: endpointProbe(nil), config: endpointConfig(attributes{"name": "other"}),
			script: func(t *testing.T, server *scripted) {
				server.on(endpointUpdateRoute, gatewayOff(t))
			},
			wantRequests: []string{renamed},
			wantErrors:   []string{"Cannot change the endpoint", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(gatewayEndpointType, tc.state, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			want := tc.wantState
			if want == nil {
				want = tc.state
			}
			wantState(t, state, want)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestGatewayEndpointDelete(t *testing.T) {
	// The list of the budget policies on two pages, as it was recorded: the
	// policy for the probe is on the first, a policy for everything on the
	// second.
	policies := func(t *testing.T) []answer {
		return []answer{ok(recorded(t, "gateway-budget-policy-list.json")), ok(recorded(t, "gateway-budget-policy-list-last.json"))}
	}
	single := func(page func(t *testing.T) answer) func(t *testing.T) []answer {
		return func(t *testing.T) []answer { return []answer{page(t)} }
	}
	const secondPage = budgetList + "&page_token=eyJvZmZzZXQiOiAxfQ%3D%3D"
	const (
		warned  = "Budget policies are left without an endpoint"
		listed  = "bp-2aceb01079bb49918b9fe2aafe933174 (0.1 USD in 3 MONTHS, ENDPOINT, REJECT, for " + probeGatewayEndpoint + ")"
		meaning = "Such a policy limits nothing: it is for an id that no endpoint will have again."
	)
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		policies   func(t *testing.T) []answer
		deleted    func(t *testing.T) answer
		read       func(t *testing.T) answer // nil: not asked for
		// wantErrors empty: destroyed. wantWarnings are said either way.
		wantErrors   []string
		wantWarnings []string
		wantAbsent   []string
	}{
		{name: "deleted, and no budget policy was for it", state: endpointProbe(nil), policies: single(emptyObject), deleted: emptyAnswer},
		{
			name: "in the workspace of the state", workspaces: true, state: endpointProbe(attributes{"workspace": "team-a"}),
			policies: single(emptyObject), deleted: emptyAnswer,
		},
		{
			// Not refused: a replacement of the endpoint destroys it before
			// the policies of the configuration get the new id.
			name: "a budget policy was for it: deleted, with the policy that is left", state: endpointProbe(nil),
			policies: policies, deleted: emptyAnswer,
			wantWarnings: []string{
				warned, `The endpoint "probe-endpoint" (` + probeGatewayEndpoint + ") is deleted, and these budget policies were for it: " + listed + ".",
				meaning, "create_before_destroy",
			},
		},
		{
			name: "a budget policy for another endpoint is none of its business", state: endpointMinimal(nil),
			policies: policies, deleted: emptyAnswer, wantAbsent: []string{warned, "bp-"},
		},
		{
			// What was not asked with success is not said to be so.
			name: "the policies cannot be listed: deleted, and said that some may be left", state: endpointProbe(nil),
			policies: single(func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") }), deleted: emptyAnswer,
			wantWarnings: []string{
				"Budget policies may be left without an endpoint", "asked the server which budget policies are for it, and that failed",
				"Permission denied", meaning,
			},
			wantAbsent: []string{warned},
		},
		{name: "gone already", state: endpointProbe(nil), policies: single(emptyObject), deleted: endpointNotFound},
		{
			name: "refused, and the endpoint is there", state: endpointProbe(nil), policies: policies,
			deleted:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			read:       endpointFound,
			wantErrors: []string{"Cannot delete the endpoint", "Permission denied", "The endpoint is still there."},
			wantAbsent: []string{warned},
		},
		{
			// The auth app refuses the delete of what does not exist, which
			// is what this endpoint is after a delete that was sent twice.
			name: "refused, and the endpoint is gone: destroyed", state: endpointProbe(nil), policies: single(emptyObject),
			deleted: func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			read:    endpointNotFound,
		},
		{
			name: "the answer is lost, and the endpoint is gone: destroyed, with the policies it left", state: endpointProbe(nil),
			policies: policies, deleted: func(*testing.T) answer { return badGateway }, read: endpointNotFound,
			wantWarnings: []string{warned, listed},
		},
		{
			name: "the answer is lost, and so is the read: nothing is said of what the server holds", state: endpointProbe(nil),
			policies: single(emptyObject), deleted: func(*testing.T) answer { return badGateway },
			read:       func(*testing.T) answer { return badGateway },
			wantErrors: []string{"Cannot delete the endpoint", "Whether the endpoint is deleted is not known"},
			wantAbsent: []string{"still there"},
		},
		{
			name: "a gateway that is switched off: an error, and the endpoint stays in the state", state: endpointProbe(nil),
			policies: single(gatewayOff), deleted: gatewayOff,
			wantErrors: []string{"Cannot delete the endpoint", gatewayOffByAnswer},
			wantAbsent: []string{"Budget policies"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			pages := tc.policies(t)
			server.on(budgetListRoute, pages...).on(endpointDeleteRoute, tc.deleted(t))
			id := tc.state["id"].(string)
			where := ""
			if tc.workspaces {
				where = " [in " + tc.state["workspace"].(string) + "]"
			}
			requests := []string{budgetList + where}
			if len(pages) > 1 {
				requests = append(requests, secondPage+where)
			}
			requests = append(requests, strings.Replace(endpointDeleteLine, probeGatewayEndpoint, id, 1)+where)
			if tc.read != nil {
				server.on(endpointGetRoute, tc.read(t))
				requests = append(requests, "3.0:gateway/endpoints/get?endpoint_id="+id+where)
			}
			state, diagnostics := server.configured(nil).destroy(gatewayEndpointType, tc.state)
			wantDiagnostics(t, diagnostics, append(tc.wantErrors, tc.wantWarnings...)...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if failed := hasError(diagnostics); failed != (len(tc.wantErrors) > 0) {
				t.Errorf("the destroy failed: %t, want %t: %s", failed, len(tc.wantErrors) > 0, texts(diagnostics))
			}
			if len(tc.wantErrors) == 0 {
				wantState(t, state, nil)
			} else {
				wantState(t, state, tc.state)
			}
			wantRequests(t, server, requests...)
		})
	}
}

func TestGatewayEndpointImport(t *testing.T) {
	tests := []struct {
		name          string
		workspaces    bool
		id            string
		wantWorkspace any
		wantError     string
	}{
		{name: "the id", id: probeGatewayEndpoint},
		{name: "the id, on a server with workspaces", workspaces: true, id: probeGatewayEndpoint},
		{name: "a workspace and the id", workspaces: true, id: "team-a/" + probeGatewayEndpoint, wantWorkspace: "team-a"},
		{
			name: "a workspace on a server without them", id: "team-a/" + probeGatewayEndpoint,
			wantError: "runs without workspaces. Import the endpoint by its id alone: " + probeGatewayEndpoint + ".",
		},
		{name: "a name", id: "probe-endpoint", wantError: "An endpoint cannot be imported by its name."},
		{name: "the id of a model definition", id: probePrimaryDefinition, wantError: "Expected the id of the endpoint"},
		{name: "an id in upper case", id: strings.ToUpper(probeGatewayEndpoint), wantError: "Expected the id of the endpoint"},
		{name: "too many parts", id: "a/b/" + probeGatewayEndpoint, wantError: "Expected the id of the endpoint"},
		{name: "nothing in front of the slash", id: "/" + probeGatewayEndpoint, wantError: "Expected the id of the endpoint"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(gatewayEndpointType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			if state["id"] != probeGatewayEndpoint || state["workspace"] != tc.wantWorkspace {
				t.Errorf("the import makes %s, want the id %s and the workspace %v", state, probeGatewayEndpoint, tc.wantWorkspace)
			}
			// Nothing is asked of the gateway before the read that follows.
			wantRequests(t, server)
		})
	}
}

func TestGatewayEndpointPlan(t *testing.T) {
	const workspacePath = `AttributeName("workspace")`
	tests := []struct {
		name         string
		workspaces   bool
		version      string
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantError    string
	}{
		{
			// The defaults are in the plan of a create: usage tracking off,
			// and a weight of one.
			name:   "created, with the defaults",
			config: attributes{"name": "probe-minimal", "models": []map[string]any{routed(probePrimaryDefinition, "PRIMARY", nil, nil)}},
			want: attributes{
				"usage_tracking": false, "models": []map[string]any{routed(probePrimaryDefinition, "PRIMARY", int64(1), nil)},
				"id": unknown{}, "created_at": unknown{}, "workspace": unknown{},
			},
		},
		{name: "nothing to do", state: endpointProbe(nil), config: endpointConfig(nil), want: endpointProbe(nil)},
		{
			// The ids come from model definitions of the same apply.
			name: "model definitions that are not known yet",
			config: endpointConfig(attributes{"models": []map[string]any{
				routed(unknown{}, "PRIMARY", 0.7, nil), routed(unknown{}, "PRIMARY", 0.3, nil),
			}}),
			want: attributes{"models": []map[string]any{routed(unknown{}, "PRIMARY", 0.7, nil), routed(unknown{}, "PRIMARY", 0.3, nil)}},
		},
		{
			// The server keeps no order, so another order is no change: the
			// plan has the models as the state has them.
			name: "the same models in another order: nothing to do", state: endpointProbe(nil),
			config: endpointConfig(attributes{"models": []map[string]any{
				routed(probeFallbackDefinition, "FALLBACK", nil, int64(1)), routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
				routed(probePrimaryDefinition, "PRIMARY", 0.7, nil),
			}}),
			want: endpointProbe(nil),
		},
		{
			// A weight is a 32-bit float to the server. More digits than that
			// holds are no other weight.
			name:  "a weight written with other digits for the same float: nothing to do",
			state: endpointUpdated(),
			config: attributes{
				"name": "probe-endpoint-renamed", "models": []map[string]any{routed(probeSecondDefinition, "PRIMARY", 1.0/3, nil)},
				"routing_strategy": trafficSplit, "usage_tracking": true, "experiment_id": "1",
				"tags": map[string]string{"team": "ml", "empty": ""},
			},
			want: endpointUpdated(),
		},
		{
			name: "another weight is a change in place", state: endpointProbe(nil),
			config: endpointConfig(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", 0.6, nil), routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
				routed(probeFallbackDefinition, "FALLBACK", nil, int64(1)),
			}}),
			want: attributes{"id": probeGatewayEndpoint, "models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", 0.6, nil), routed(probeSecondDefinition, "PRIMARY", 0.3, nil),
				routed(probeFallbackDefinition, "FALLBACK", int64(1), int64(1)),
			}},
		},
		{
			name: "everything but the workspace changes in place", state: endpointProbe(nil),
			config: attributes{
				"name": "other", "models": []map[string]any{routed(probeSecondDefinition, "PRIMARY", 0.5, nil)},
				"routing_strategy": trafficSplit, "usage_tracking": false, "experiment_id": "2", "tags": map[string]string{"a": "b"},
			},
			want: attributes{"id": probeGatewayEndpoint, "name": "other", "experiment_id": "2", "fallback": nil, "usage_tracking": false},
		},
		{
			// No update takes it away: an endpoint without one is a new one.
			name: "no routing strategy any more: a replacement", state: endpointProbe(nil),
			config: endpointConfig(attributes{"routing_strategy": nil}), wantReplaces: []string{routingStrategyPath},
		},
		{
			name: "no experiment any more, with usage tracking switched off: a replacement", state: endpointProbe(nil),
			config: endpointConfig(attributes{"experiment_id": nil, "usage_tracking": false}), wantReplaces: []string{experimentIDPath},
		},
		{
			// Usage tracking was off and the server kept the experiment.
			name: "no experiment any more, alone: a replacement", state: endpointProbe(attributes{"usage_tracking": false}),
			config: endpointConfig(attributes{"experiment_id": nil, "usage_tracking": false}), wantReplaces: []string{experimentIDPath},
		},
		{
			name: "usage tracking off and the experiment kept: in place", state: endpointProbe(nil),
			config: endpointConfig(attributes{"usage_tracking": false}), want: endpointProbe(attributes{"usage_tracking": false}),
		},
		{
			name: "an experiment and a routing strategy for an endpoint without them: in place", state: endpointMinimal(nil),
			config: attributes{
				"name": "probe-minimal", "models": []map[string]any{routed(probePrimaryDefinition, "PRIMARY", nil, nil)},
				"routing_strategy": trafficSplit, "usage_tracking": true, "experiment_id": "1",
			},
			want: endpointMinimal(attributes{"routing_strategy": trafficSplit, "usage_tracking": true, "experiment_id": "1"}),
		},
		{
			name: "an experiment that is not known yet is no replacement", state: endpointProbe(nil),
			config: endpointConfig(attributes{"experiment_id": unknown{}}), want: endpointProbe(attributes{"experiment_id": unknown{}}),
		},
		{
			name:      "usage tracking without an experiment: refused before the server is asked anything",
			config:    endpointConfig(attributes{"experiment_id": nil}),
			wantError: untrackedUsageDetail,
		},
		{
			name:      "a routing strategy no tested release has, on a tested release: refused in the plan",
			config:    endpointConfig(attributes{"routing_strategy": "ROUND_ROBIN"}),
			wantError: "MLflow 3.18.1, which the server runs, does not have the routing strategy ROUND_ROBIN. It has: REQUEST_BASED_TRAFFIC_SPLIT.",
		},
		{
			name: "the same on the oldest release", version: "3.14.0", config: endpointConfig(attributes{"routing_strategy": "ROUND_ROBIN"}),
			wantError: "MLflow 3.14.0, which the server runs, does not have the routing strategy ROUND_ROBIN.",
		},
		{
			// A newer release may have learnt it, and decides itself.
			name: "the same on a newer release: left to the server", version: "3.19.0",
			config: endpointConfig(attributes{"routing_strategy": "ROUND_ROBIN"}), want: attributes{"routing_strategy": "ROUND_ROBIN"},
		},
		{
			name: "a fallback strategy no tested release has: refused in the plan", config: endpointConfig(attributes{"fallback": map[string]any{"strategy": "RANDOM"}}),
			wantError: "MLflow 3.18.1, which the server runs, does not have the fallback strategy RANDOM. It has: SEQUENTIAL.",
		},
		{
			name: "a strategy that is not known yet passes the plan", config: endpointConfig(attributes{"routing_strategy": unknown{}}),
			want: attributes{"routing_strategy": unknown{}},
		},
		{
			name: "another workspace: a replacement", workspaces: true, state: endpointProbe(attributes{"workspace": "team-a"}),
			config: endpointConfig(attributes{"workspace": "team-b"}), wantReplaces: []string{workspacePath},
		},
		{
			name: "a workspace on a server without them", config: endpointConfig(attributes{"workspace": "team-a"}),
			wantError: "runs without workspaces",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, version: tc.version}
			plan, diagnostics := server.configured(nil).plan(gatewayEndpointType, tc.state, tc.config)
			// A plan asks nothing of the gateway.
			wantRequests(t, server)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			for name, want := range tc.want {
				if got := (attributes{name: plan.state[name]}); got.String() != (attributes{name: want}).String() {
					t.Errorf("the plan has %s, want %s", got, attributes{name: want})
				}
			}
			if strings.Join(plan.replaces, ",") != strings.Join(tc.wantReplaces, ",") {
				t.Errorf("the plan replaces for %v, want %v", plan.replaces, tc.wantReplaces)
			}
		})
	}
}

// What the plan left open is settled right before a write, and nothing is
// sent when it does not fit.
func TestGatewayEndpointUpdateOfWhatNoUpdateTakesAway(t *testing.T) {
	tests := []struct {
		name      string
		planned   attributes
		wantError []string
	}{
		{
			name: "the experiment turned out to be null", planned: endpointProbe(attributes{"experiment_id": nil, "usage_tracking": false}),
			wantError: []string{
				"The server cannot remove this from an endpoint",
				"experiment_id has no value any more, and MLflow has no request that takes it away from an endpoint.",
				"Nothing was sent to the server.", "the plan replaces the endpoint",
			},
		},
		{
			name: "the routing strategy turned out to be null", planned: endpointProbe(attributes{"routing_strategy": nil}),
			wantError: []string{"The server cannot remove this from an endpoint", "routing_strategy has no value any more"},
		},
		{
			name: "usage tracking turned out to have no experiment", planned: endpointProbe(attributes{"experiment_id": nil}),
			wantError: []string{"Usage tracking needs an experiment", untrackedUsageDetail},
		},
		{
			name: "a model definition turned out to be named twice",
			planned: endpointProbe(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", 0.7, nil), routed(probePrimaryDefinition, "PRIMARY", 0.3, nil),
			}}),
			wantError: []string{
				"The model definition is named twice", "The elements 0 and 1 of models both name " + probePrimaryDefinition + " as PRIMARY.",
			},
		},
		{
			name: "the models turned out to be fallbacks, all of them",
			planned: endpointProbe(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "FALLBACK", int64(1), int64(1)),
			}}),
			wantError: []string{"The endpoint has no primary model", "Nothing was sent to the server."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t}
			mlflow := server.configured(nil)
			// The planned state as Terraform has it once every value is
			// known, without the plan that would have refused it.
			config := proposed(mlflow.schema.ResourceSchemas[gatewayEndpointType], nil, tc.planned)
			for _, computed := range []string{"id", "workspace", "created_at"} {
				delete(config, computed)
			}
			state, diagnostics := mlflow.applyPlanned(gatewayEndpointType, endpointProbe(nil), tc.planned, config)
			wantDiagnostics(t, diagnostics, tc.wantError...)
			wantState(t, state, endpointProbe(nil))
			wantRequests(t, server)
		})
	}
}

// The same for a create: a plan that left a value open is settled before the
// request, and what does not fit is refused without one.
func TestGatewayEndpointCreateOfWhatThePlanLeftOpen(t *testing.T) {
	tests := []struct {
		name      string
		planned   attributes
		wantError []string
	}{
		{
			name: "usage tracking turned out to have no experiment", planned: endpointProbe(attributes{"experiment_id": nil}),
			wantError: []string{"Usage tracking needs an experiment", untrackedUsageDetail},
		},
		{
			name: "a model definition turned out to be named twice",
			planned: endpointProbe(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", 0.7, nil), routed(probePrimaryDefinition, "PRIMARY", 0.3, nil),
			}}),
			wantError: []string{"The model definition is named twice", "Nothing was sent to the server."},
		},
		{
			name: "the models turned out to be fallbacks, all of them",
			planned: endpointProbe(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "FALLBACK", int64(1), int64(1)),
			}}),
			wantError: []string{
				"The endpoint has no primary model", "None of the models has the linkage_type PRIMARY.", "Nothing was sent to the server.",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t}
			mlflow := server.configured(nil)
			// The planned state of a create, with what the server gives still
			// open, and the configuration it was made of.
			planned := maps.Clone(tc.planned)
			config := proposed(mlflow.schema.ResourceSchemas[gatewayEndpointType], nil, tc.planned)
			for _, computed := range []string{"id", "workspace", "created_at"} {
				delete(config, computed)
				planned[computed] = unknown{}
			}
			state, diagnostics := mlflow.applyPlanned(gatewayEndpointType, nil, planned, config)
			wantDiagnostics(t, diagnostics, tc.wantError...)
			wantState(t, state, nil)
			wantRequests(t, server)
		})
	}
}

func TestGatewayEndpointValidate(t *testing.T) {
	one := func(changes map[string]any) []map[string]any {
		element := routed(probePrimaryDefinition, "PRIMARY", nil, nil)
		maps.Copy(element, changes)
		return []map[string]any{element}
	}
	minimal := func(changes attributes) attributes {
		config := attributes{"name": "probe", "models": one(nil)}
		maps.Copy(config, changes)
		return config
	}
	tests := []struct {
		name    string
		config  attributes
		wantErr string
	}{
		{name: "nothing but a name and a model", config: minimal(nil)},
		{name: "everything", config: endpointConfig(attributes{"tags": map[string]string{"team": "ml", "empty": ""}})},
		{name: "every character a name takes", config: minimal(attributes{"name": "._-AZaz09"})},
		{name: "the longest name", config: minimal(attributes{"name": strings.Repeat("n", 255)})},
		{name: "a name that is one longer", config: minimal(attributes{"name": strings.Repeat("n", 256)}), wantErr: "must have 1 to 255 characters"},
		{name: "an empty name", config: minimal(attributes{"name": ""}), wantErr: "Invalid endpoint name"},
		{name: "a name with a space", config: minimal(attributes{"name": "a b"}), wantErr: "Invalid endpoint name"},
		{name: "a name with a slash", config: minimal(attributes{"name": "a/b"}), wantErr: "Invalid endpoint name"},
		{name: "a name with a letter outside ASCII", config: minimal(attributes{"name": "ü"}), wantErr: "only the letters a to z and A to Z"},
		{name: "a name that is not known yet", config: minimal(attributes{"name": unknown{}})},
		{name: "no model", config: minimal(attributes{"models": []map[string]any{}}), wantErr: "must contain at least 1 elements"},
		{name: "a model that is null", config: minimal(attributes{"models": []map[string]any{nil}}), wantErr: "Null"},
		{name: "models that are not known yet", config: minimal(attributes{"models": unknown{}})},
		{
			name: "a model definition as a primary model and as a fallback",
			config: minimal(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", nil, nil), routed(probePrimaryDefinition, "FALLBACK", nil, nil),
			}}),
		},
		{
			name: "a model definition twice as a primary model",
			config: minimal(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "PRIMARY", 0.5, nil), routed(probeSecondDefinition, "PRIMARY", nil, nil),
				routed(probePrimaryDefinition, "PRIMARY", 0.2, nil),
			}}),
			wantErr: "The elements 0 and 2 both name " + probePrimaryDefinition + " as PRIMARY.",
		},
		{
			name:   "two model definitions that are not known yet are not taken for one",
			config: minimal(attributes{"models": []map[string]any{routed(unknown{}, "PRIMARY", nil, nil), routed(unknown{}, "PRIMARY", nil, nil)}}),
		},
		{
			// The server stores such an endpoint and answers every call of it
			// with an error.
			name: "nothing but a fallback", config: minimal(attributes{"models": one(map[string]any{"linkage_type": "FALLBACK"})}),
			wantErr: "None of the models has the linkage_type PRIMARY.",
		},
		{
			name: "two fallbacks and no primary model",
			config: minimal(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "FALLBACK", nil, int64(1)), routed(probeSecondDefinition, "FALLBACK", nil, int64(2)),
			}}),
			wantErr: "The endpoint has no primary model",
		},
		{
			name: "a fallback and a linkage type that is not known yet: left to the apply",
			config: minimal(attributes{"models": []map[string]any{
				routed(probePrimaryDefinition, "FALLBACK", nil, nil),
				{"model_definition_id": probeSecondDefinition, "linkage_type": unknown{}, "weight": nil, "fallback_order": nil},
			}}),
		},
		{name: "a blank model definition", config: minimal(attributes{"models": one(map[string]any{"model_definition_id": " "})}), wantErr: "must not be empty or only white space"},
		{name: "a linkage type in lower case", config: minimal(attributes{"models": one(map[string]any{"linkage_type": "primary"})}), wantErr: `value must be one of: ["PRIMARY" "FALLBACK"]`},
		{name: "a linkage type the server does not have", config: minimal(attributes{"models": one(map[string]any{"linkage_type": "SHADOW"})}), wantErr: `value must be one of: ["PRIMARY" "FALLBACK"]`},
		{name: "a weight of zero", config: minimal(attributes{"models": one(map[string]any{"weight": int64(0)})})},
		{name: "a weight below zero", config: minimal(attributes{"models": one(map[string]any{"weight": -0.5})}), wantErr: "must be at least 0"},
		{name: "a fallback order below zero", config: minimal(attributes{"models": one(map[string]any{"fallback_order": int64(-3)})})},
		{name: "the highest fallback order", config: minimal(attributes{"models": one(map[string]any{"fallback_order": int64(2147483647)})})},
		{
			// The server keeps 32 bits and drops a larger number without a word.
			name: "a fallback order of more than 32 bits", config: minimal(attributes{"models": one(map[string]any{"fallback_order": int64(2147483648)})}),
			wantErr: "must be between -2147483648 and 2147483647",
		},
		{name: "a routing strategy in lower case", config: minimal(attributes{"routing_strategy": "request_based_traffic_split"}), wantErr: "must be in upper case, with underscores between words, such as REQUEST_BASED_TRAFFIC_SPLIT"},
		{name: "a routing strategy no tested release has passes validate", config: minimal(attributes{"routing_strategy": "ROUND_ROBIN"})},
		{name: "a fallback without a strategy", config: minimal(attributes{"fallback": map[string]any{"max_attempts": int64(2)}}), wantErr: "strategy"},
		{name: "a fallback strategy in lower case", config: minimal(attributes{"fallback": map[string]any{"strategy": "sequential"}}), wantErr: "such as SEQUENTIAL"},
		{name: "a fallback with a strategy alone", config: minimal(attributes{"fallback": sequential(nil)})},
		{name: "no attempt at a fallback", config: minimal(attributes{"fallback": sequential(int64(0))}), wantErr: "must be between 1 and 2147483647"},
		{name: "more attempts than 32 bits hold", config: minimal(attributes{"fallback": sequential(int64(2147483648))}), wantErr: "must be between 1 and 2147483647"},
		{
			name: "usage tracking without an experiment", config: minimal(attributes{"usage_tracking": true}),
			wantErr: "MLflow finds or makes an experiment named gateway/<name of the endpoint> on its own",
		},
		{name: "usage tracking with an experiment", config: minimal(attributes{"usage_tracking": true, "experiment_id": "1"})},
		{name: "an experiment without usage tracking", config: minimal(attributes{"experiment_id": "1"})},
		{name: "usage tracking that is not known yet", config: minimal(attributes{"usage_tracking": unknown{}})},
		{name: "usage tracking with an experiment that is not known yet", config: minimal(attributes{"usage_tracking": true, "experiment_id": unknown{}})},
		{name: "the experiment 0", config: minimal(attributes{"experiment_id": "0"})},
		{name: "a blank experiment", config: minimal(attributes{"experiment_id": " "}), wantErr: "Invalid experiment id"},
		{name: "an empty experiment", config: minimal(attributes{"experiment_id": ""}), wantErr: "Invalid experiment id"},
		{
			// The two older tested releases answer it with the status of a
			// fault of the server.
			name: "an experiment that is not a number", config: minimal(attributes{"experiment_id": "abc"}),
			wantErr: `The value "abc" must be the id of an experiment as the server gives it out: a number, in digits only`,
		},
		{
			// The server stores it as 7, which is not what the plan said.
			name: "an experiment with leading zeros", config: minimal(attributes{"experiment_id": "007"}), wantErr: "without leading zeros",
		},
		{name: "an experiment with a sign", config: minimal(attributes{"experiment_id": "+7"}), wantErr: "Invalid experiment id"},
		{name: "an experiment that is not known yet", config: minimal(attributes{"experiment_id": unknown{}})},
		{name: "a tag key the provider does not take", config: minimal(attributes{"tags": map[string]string{"a\"b": "c"}}), wantErr: "tag"},
		{name: "an empty workspace", config: minimal(attributes{"workspace": ""}), wantErr: "workspace"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateResource(gatewayEndpointType, tc.config)
			if tc.wantErr == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantErr)
		})
	}
}
