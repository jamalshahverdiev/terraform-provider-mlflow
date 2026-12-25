package provider

import (
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	budgetPolicyType = "mlflow_gateway_budget_policy"

	// The policies of gateway-budget-policy-create.json, which is for
	// everything, and gateway-budget-policy-create-endpoint.json, which is
	// for the endpoint of gateway-endpoint-create.json.
	probeBudgetPolicy         = "bp-486a4645c7614ea7a1f3c35ead874a96"
	probeEndpointBudgetPolicy = "bp-2aceb01079bb49918b9fe2aafe933174"

	budgetCreateRoute = "POST" + gatewayRoute + "budgets/create"
	budgetGetRoute    = "GET" + gatewayRoute + "budgets/get"
	budgetUpdateRoute = "POST" + gatewayRoute + "budgets/update"
	budgetDeleteRoute = "DELETE" + gatewayRoute + "budgets/delete"

	budgetRead       = "3.0:gateway/budgets/get?budget_policy_id=" + probeBudgetPolicy
	budgetDeleteLine = `DELETE 3.0:gateway/budgets/delete {"budget_policy_id":"` + probeBudgetPolicy + `"}`
	budgetCreateLine = `POST 3.0:gateway/budgets/create {"budget_unit":"USD","budget_amount":100.5,` +
		`"duration":{"unit":"DAYS","value":1},"target_scope":"GLOBAL","budget_action":"ALERT"}`
	endpointBudgetCreateLine = `POST 3.0:gateway/budgets/create {"budget_unit":"USD","budget_amount":0.1,` +
		`"duration":{"unit":"MONTHS","value":3},"target_scope":"ENDPOINT","target_value":"` + probeGatewayEndpoint +
		`","budget_action":"REJECT"}`
	budgetSecondPage = budgetList + "&page_token=eyJvZmZzZXQiOiAxfQ%3D%3D"
)

// budgetConfig is a configuration of the policy of
// gateway-budget-policy-create.json.
func budgetConfig(changes attributes) attributes {
	config := attributes{
		"budget_amount": 100.5, "duration_unit": "DAYS", "duration_value": int64(1), "target_scope": "GLOBAL", "budget_action": "ALERT",
	}
	maps.Copy(config, changes)
	return config
}

// budgetProbe is the state of that policy.
func budgetProbe(changes attributes) attributes {
	state := attributes{
		"id": probeBudgetPolicy, "budget_amount": 100.5, "budget_unit": "USD", "duration_unit": "DAYS", "duration_value": int64(1),
		"target_scope": "GLOBAL", "target_value": nil, "budget_action": "ALERT", "workspace": "default",
		"created_at": int64(1797597086388),
	}
	maps.Copy(state, changes)
	return state
}

// endpointBudget is what the configuration and the state of the policy for
// an endpoint have in common.
func endpointBudget(changes attributes) attributes {
	config := attributes{
		"budget_amount": 0.1, "duration_unit": "MONTHS", "duration_value": int64(3), "target_scope": "ENDPOINT",
		"target_value": probeGatewayEndpoint, "budget_action": "REJECT",
	}
	maps.Copy(config, changes)
	return config
}

// endpointBudgetProbe is the state of gateway-budget-policy-create-endpoint.json.
func endpointBudgetProbe() attributes {
	return endpointBudget(attributes{
		"id": probeEndpointBudgetPolicy, "budget_unit": "USD", "workspace": "default", "created_at": int64(1797597086404),
	})
}

// budgetUpdated is the state of gateway-budget-policy-update.json.
func budgetUpdated(changes attributes) attributes {
	state := budgetProbe(attributes{
		"budget_amount": int64(250), "duration_unit": "WEEKS", "duration_value": int64(2), "target_scope": "WORKSPACE",
		"budget_action": "REJECT",
	})
	maps.Copy(state, changes)
	return state
}

func budgetUpdateLine(id string, members ...string) string {
	return `POST 3.0:gateway/budgets/update {` + strings.Join(append([]string{`"budget_policy_id":"` + id + `"`}, members...), ",") + "}"
}

func budgetFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-budget-policy-create.json"))
}

func endpointBudgetFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "gateway-budget-policy-create-endpoint.json"))
}

func budgetNotFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "gateway-budget-policy-not-found.json")}
}

func TestGatewayBudgetPolicyCreate(t *testing.T) {
	bothPages := func(t *testing.T) []answer {
		return []answer{ok(recorded(t, "gateway-budget-policy-list.json")), ok(recorded(t, "gateway-budget-policy-list-last.json"))}
	}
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
			name: "created: the state is what the server returns", config: budgetConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, budgetFound(t)).on(budgetGetRoute, budgetFound(t))
			},
			wantState: budgetProbe(nil), wantRequests: []string{budgetCreateLine, budgetRead},
		},
		{
			name: "for an endpoint", config: endpointBudget(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, endpointBudgetFound(t)).on(budgetGetRoute, endpointBudgetFound(t))
			},
			wantState: endpointBudgetProbe(),
			wantRequests: []string{
				endpointBudgetCreateLine, "3.0:gateway/budgets/get?budget_policy_id=" + probeEndpointBudgetPolicy,
			},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: budgetConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, budgetFound(t)).on(budgetGetRoute, ok(recorded(t, "gateway-budget-policy-update.json")))
			},
			wantState: budgetUpdated(nil), wantRequests: []string{budgetCreateLine, budgetRead},
		},
		{
			name: "in a workspace", workspaces: true, config: budgetConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, budgetFound(t)).on(budgetGetRoute, budgetFound(t))
			},
			wantState:    budgetProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{budgetCreateLine + " [in team-a]", budgetRead + " [in team-a]"},
		},
		{
			// The id is in no other place than the answer to the create.
			name: "created and not read back: in the state all the same, with what the create answered", config: budgetConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, budgetFound(t)).on(budgetGetRoute, badGateway)
			},
			wantState: budgetProbe(nil), wantRequests: []string{budgetCreateLine, budgetRead},
			wantErrors: []string{
				"The budget policy was created and could not be read", "was created with the id " + probeBudgetPolicy,
				"It is in the Terraform state.", "tainted",
			},
		},
		{
			// Nothing identifies a policy but its id, which was in the answer
			// that was lost. The list is read to its last page, and the one
			// policy with these settings is named and not taken over.
			name: "the answer is lost, and a policy has these settings: named, and not taken over", workspaces: true,
			config: budgetConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, badGateway).on(budgetListRoute, bothPages(t)...)
			},
			wantRequests: []string{budgetCreateLine + " [in team-a]", budgetList + " [in team-a]", budgetSecondPage + " [in team-a]"},
			wantErrors: []string{
				"The creation of the budget policy was not confirmed", "the server may have applied the request all the same",
				"Budget policies on the server with exactly the settings of this resource: 1.",
				"a budget policy has no name, and the id was in the answer that was lost",
				"  created 2026-12-18T12:31:26Z:  terraform import mlflow_gateway_budget_policy.<name> team-a/" + probeBudgetPolicy,
				"`tofu import`", "another apply creates one more",
			},
			wantAbsent: []string{probeEndpointBudgetPolicy, "Apply again"},
		},
		{
			name: "the answer is lost, and no policy has these settings: that proves nothing", config: budgetConfig(attributes{"budget_amount": 7.5}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(budgetListRoute, bothPages(t)...)
			},
			wantRequests: []string{strings.Replace(budgetCreateLine, "100.5", "7.5", 1), budgetList, budgetSecondPage},
			wantErrors: []string{
				"The creation of the budget policy was not confirmed",
				"The server holds no budget policy with these settings now (7.5 USD in 1 DAYS, GLOBAL, ALERT).",
				"That does not prove that there will be none", "/api/3.0/mlflow/gateway/budgets/list",
			},
			wantAbsent: []string{"terraform import", "Apply again"},
		},
		{
			name: "the answer is lost, and so is the list", config: budgetConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, badGateway).on(budgetListRoute, badGateway)
			},
			wantRequests: []string{budgetCreateLine, budgetList},
			wantErrors: []string{
				"The creation of the budget policy was not confirmed", "asked for the budget policies of the server",
				"check on the server whether a budget policy with these settings exists (100.5 USD in 1 DAYS, GLOBAL, ALERT)",
			},
		},
		{
			// Answered in the code of an object that is gone, and there is no
			// policy yet that could be.
			name: "an endpoint the server does not have: said as that", config: endpointBudget(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, endpointNotFound(t))
			},
			wantRequests: []string{endpointBudgetCreateLine},
			wantErrors: []string{
				"The endpoint does not exist",
				`The server has no endpoint with the id "` + probeGatewayEndpoint + `", which is what target_value names.`,
				"Nothing was created.",
			},
		},
		{
			// A server that does not tell its release cannot be held to the
			// table, and answers the scope with a number.
			name:    "a scope the server does not have, on a server of an unknown release: with the release that has it",
			version: "unknown", config: endpointBudget(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, refusedWith(t, http.StatusBadRequest, "gateway-budget-policy-invalid-scope.json"))
			},
			wantRequests: []string{endpointBudgetCreateLine},
			wantErrors: []string{
				"Cannot create the budget policy", "Invalid target_scope: 0", "MLflow answers a name it does not know in this way.",
				"The target scope ENDPOINT needs MLflow 3.15.0 or newer.",
			},
		},
		{
			name: "a workspace the server does not have", workspaces: true, config: budgetConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, refusedWith(t, http.StatusNotFound, "workspace-not-found.json"))
			},
			wantRequests: []string{budgetCreateLine + " [in team-a]"},
			wantErrors:   []string{"Cannot create the budget policy", "The workspace is the one the workspace attribute of this resource names."},
			wantAbsent:   []string{"The endpoint does not exist"},
		},
		{
			// The basic-auth app lets nobody else create one, and the
			// provider says so before it sends anything.
			name: "a user who is not an administrator: nothing is sent", auth: true, nonAdmin: true, config: budgetConfig(nil),
			script: func(*testing.T, *scripted) {},
			wantErrors: []string{
				"The MLflow server does not support this", "AI Gateway budget policies: the provider's user must be an administrator",
			},
		},
		{
			name: "a gateway that is switched off, as the server says of itself: nothing is sent", gatewayOff: true,
			config: budgetConfig(nil), script: func(*testing.T, *scripted) {},
			wantErrors: []string{
				"AI Gateway budget policies: the AI Gateway must be switched on, which is the setting MLFLOW_ENABLE_AI_GATEWAY",
			},
		},
		{
			name: "a gateway that is switched off, as the answer says", config: budgetConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetCreateRoute, gatewayOff(t))
			},
			wantRequests: []string{budgetCreateLine},
			wantErrors:   []string{"Cannot create the budget policy", gatewayOffByAnswer},
			wantAbsent:   []string{"NOT_IMPLEMENTED", "may have applied"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{
				t: t, workspaces: tc.workspaces, auth: tc.auth, nonAdmin: tc.nonAdmin, gatewayOff: tc.gatewayOff, version: tc.version,
			}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(budgetPolicyType, nil, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestGatewayBudgetPolicyRead(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		answer     func(t *testing.T) answer
		// wantState nil: the policy left the state.
		wantState   attributes
		wantRequest string
		// wantErrors are errors, after which the state is what it was.
		wantErrors []string
	}{
		{name: "as it was", state: budgetProbe(nil), answer: budgetFound, wantState: budgetProbe(nil)},
		{
			name: "changed on the server", state: budgetProbe(nil),
			answer:    func(t *testing.T) answer { return ok(recorded(t, "gateway-budget-policy-update.json")) },
			wantState: budgetUpdated(nil),
		},
		{
			// The server returns the policy as it was, with the id of an
			// endpoint that may be gone: nothing in the answer says so.
			name: "for an endpoint", state: endpointBudgetProbe(), answer: endpointBudgetFound, wantState: endpointBudgetProbe(),
			wantRequest: "3.0:gateway/budgets/get?budget_policy_id=" + probeEndpointBudgetPolicy,
		},
		{
			// Somebody pointed the policy at another endpoint.
			name: "for another endpoint than the state says",
			state: endpointBudget(attributes{
				"id": probeEndpointBudgetPolicy, "budget_unit": "USD", "workspace": "default", "created_at": int64(1797597086404),
				"target_value": probeMinimalEndpoint,
			}),
			answer: endpointBudgetFound, wantState: endpointBudgetProbe(),
			wantRequest: "3.0:gateway/budgets/get?budget_policy_id=" + probeEndpointBudgetPolicy,
		},
		{
			// And somebody made a policy for everything one for an endpoint.
			name: "with a target that the state does not have", state: budgetProbe(attributes{"id": probeEndpointBudgetPolicy}),
			answer: endpointBudgetFound, wantState: endpointBudgetProbe(),
			wantRequest: "3.0:gateway/budgets/get?budget_policy_id=" + probeEndpointBudgetPolicy,
		},
		{
			name: "after an import: completed", state: imported(budgetProbe(nil), probeBudgetPolicy), answer: budgetFound,
			wantState: budgetProbe(nil),
		},
		{
			name: "in the workspace of the state", workspaces: true, state: budgetProbe(attributes{"workspace": "team-a"}),
			answer: budgetFound, wantState: budgetProbe(attributes{"workspace": "team-a"}), wantRequest: budgetRead + " [in team-a]",
		},
		{name: "gone", state: budgetProbe(nil), answer: budgetNotFound},
		{
			name: "the 404 page of a proxy is not gone", state: budgetProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "missing-route.html") },
			wantState: budgetProbe(nil), wantErrors: []string{"Cannot read the budget policy", "HTTP 404"},
		},
		{
			name: "refused is not gone", state: budgetProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantState: budgetProbe(nil),
			wantErrors: []string{
				"Cannot read the budget policy", "Permission denied",
				"MLflow's basic-auth app lets only an administrator create, change or delete budget policies.",
			},
		},
		{
			name: "a workspace the server does not have is not gone", workspaces: true, state: budgetProbe(attributes{"workspace": "team-a"}),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			wantState: budgetProbe(attributes{"workspace": "team-a"}), wantRequest: budgetRead + " [in team-a]",
			wantErrors: []string{"Cannot read the budget policy", "The budget policy is kept in the Terraform state."},
		},
		{
			name: "a gateway that is switched off is not gone", state: budgetProbe(nil), answer: gatewayOff,
			wantState: budgetProbe(nil), wantErrors: []string{"Cannot read the budget policy", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(budgetGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(budgetPolicyType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantState(t, state, tc.wantState)
			request := tc.wantRequest
			if request == "" {
				request = budgetRead
			}
			wantRequests(t, server, request)
		})
	}
}

func TestGatewayBudgetPolicyUpdate(t *testing.T) {
	updated := func(t *testing.T) answer { return ok(recorded(t, "gateway-budget-policy-update.json")) }
	const endpointRead = "3.0:gateway/budgets/get?budget_policy_id=" + probeEndpointBudgetPolicy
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
			name: "everything that changes in place, at once", state: budgetProbe(nil),
			config: budgetConfig(attributes{
				"budget_amount": int64(250), "duration_unit": "WEEKS", "duration_value": int64(2), "target_scope": "WORKSPACE",
				"budget_action": "REJECT",
			}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, updated(t)).on(budgetGetRoute, updated(t))
			},
			wantState: budgetUpdated(nil),
			wantRequests: []string{
				budgetUpdateLine(probeBudgetPolicy, `"budget_amount":250`, `"duration":{"unit":"WEEKS","value":2}`,
					`"target_scope":"WORKSPACE"`, `"budget_action":"REJECT"`),
				budgetRead,
			},
		},
		{
			// Where the policy is, which the state says, and not where the
			// provider works today.
			name: "in the workspace of the state", workspaces: true, state: budgetProbe(attributes{"workspace": "team-a"}),
			config: budgetConfig(attributes{"budget_amount": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, budgetFound(t)).on(budgetGetRoute, budgetFound(t))
			},
			wantState: budgetProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{
				defaultWorkspaceAsked,
				budgetUpdateLine(probeBudgetPolicy, `"budget_amount":1`) + " [in team-a]", budgetRead + " [in team-a]",
			},
		},
		{
			// The server takes the unit and the number together only.
			name: "the number of the duration alone: sent with its unit", state: budgetProbe(nil),
			config: budgetConfig(attributes{"duration_value": int64(7)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, budgetFound(t)).on(budgetGetRoute, budgetFound(t))
			},
			wantState:    budgetProbe(nil),
			wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"duration":{"unit":"DAYS","value":7}`), budgetRead},
		},
		{
			name: "an amount of zero is an amount", state: budgetProbe(nil), config: budgetConfig(attributes{"budget_amount": int64(0)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, budgetFound(t)).on(budgetGetRoute, budgetFound(t))
			},
			wantState: budgetProbe(nil), wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"budget_amount":0`), budgetRead},
		},
		{
			name: "a policy for everything becomes one for an endpoint: the scope with its target", state: budgetProbe(nil),
			config: budgetConfig(attributes{"target_scope": "ENDPOINT", "target_value": probeGatewayEndpoint}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, budgetFound(t)).on(budgetGetRoute, endpointBudgetFound(t))
			},
			wantState: endpointBudgetProbe(),
			wantRequests: []string{
				budgetUpdateLine(probeBudgetPolicy, `"target_scope":"ENDPOINT"`, `"target_value":"`+probeGatewayEndpoint+`"`), budgetRead,
			},
		},
		{
			name: "another endpoint: the target alone", state: endpointBudgetProbe(),
			config: endpointBudget(attributes{"target_value": probeMinimalEndpoint}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, endpointBudgetFound(t)).on(budgetGetRoute, endpointBudgetFound(t))
			},
			wantState: endpointBudgetProbe(),
			wantRequests: []string{
				budgetUpdateLine(probeEndpointBudgetPolicy, `"target_value":"`+probeMinimalEndpoint+`"`), endpointRead,
			},
		},
		{
			name: "no target any more: the scope alone takes it away", state: endpointBudgetProbe(),
			config: endpointBudget(attributes{"target_scope": "GLOBAL", "target_value": nil}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, endpointBudgetFound(t)).on(budgetGetRoute, endpointBudgetFound(t))
			},
			wantState:    endpointBudgetProbe(),
			wantRequests: []string{budgetUpdateLine(probeEndpointBudgetPolicy, `"target_scope":"GLOBAL"`), endpointRead},
		},
		{
			// The server looks for the endpoint whenever a request names one.
			// The endpoint of this policy may be gone, and its amount can be
			// changed all the same, because the target is not sent.
			name: "the amount of a policy for an endpoint: without its target", state: endpointBudgetProbe(),
			config: endpointBudget(attributes{"budget_amount": int64(7)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, endpointBudgetFound(t)).on(budgetGetRoute, endpointBudgetFound(t))
			},
			wantState:    endpointBudgetProbe(),
			wantRequests: []string{budgetUpdateLine(probeEndpointBudgetPolicy, `"budget_amount":7`), endpointRead},
		},
		{
			// An update with a name the server does not know is answered with
			// a success, and nothing is changed.
			name: "the server ignores an action it does not know: said, and the state is the server's", state: budgetProbe(nil),
			config: budgetConfig(attributes{"budget_action": "THROTTLE"}),
			script: func(t *testing.T, server *scripted) {
				server.version = "3.19.0"
				server.on(budgetUpdateRoute, budgetFound(t)).on(budgetGetRoute, budgetFound(t))
			},
			wantState:    budgetProbe(nil),
			wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"budget_action":"THROTTLE"`), budgetRead},
			wantErrors: []string{
				"The server did not take the budget action",
				"The budget policy was written with the budget action THROTTLE, and the server answered with a success and holds ALERT.",
				"The MLflow releases this provider is tested with have these for the budget action: ALERT, REJECT.",
			},
		},
		{
			// "Not found" for the endpoint of the request, in the code of a
			// policy that is gone. The read tells which.
			name: "an endpoint the server does not have: the policy is read, and stays in the state", state: endpointBudgetProbe(),
			config: endpointBudget(attributes{"target_value": probeMinimalEndpoint}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, endpointNotFound(t)).on(budgetGetRoute, endpointBudgetFound(t))
			},
			wantRequests: []string{budgetUpdateLine(probeEndpointBudgetPolicy, `"target_value":"`+probeMinimalEndpoint+`"`), endpointRead},
			wantErrors: []string{
				"The endpoint does not exist", `The server has no endpoint with the id "` + probeMinimalEndpoint + `"`,
				"The budget policy was not changed.",
			},
			wantAbsent: []string{"Plan again"},
		},
		{
			name: "the policy is gone: said as that", state: budgetProbe(nil), config: budgetConfig(attributes{"budget_amount": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, budgetNotFound(t)).on(budgetGetRoute, budgetNotFound(t))
			},
			wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"budget_amount":1`), budgetRead},
			wantErrors: []string{
				"Cannot change the budget policy", "The budget policy was removed on the server since the plan was made.", "Plan again",
			},
			wantAbsent: []string{"The endpoint does not exist"},
		},
		{
			name: "not found, and the read that would tell which fails", state: budgetProbe(nil),
			config: budgetConfig(attributes{"budget_amount": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, budgetNotFound(t)).on(budgetGetRoute, badGateway)
			},
			wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"budget_amount":1`), budgetRead},
			wantErrors: []string{
				"That is the answer for a budget policy that is gone and for an endpoint the server does not have.",
				"The provider then read the policy, to tell which, and that failed",
			},
		},
		{
			name: "the answer is lost: the state stays, and the update can be sent again", state: budgetProbe(nil),
			config: budgetConfig(attributes{"budget_amount": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, badGateway)
			},
			wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"budget_amount":1`)},
			wantErrors:   []string{"The change of the budget policy was not confirmed", "Apply again"},
		},
		{
			name: "changed and not read back: the state stays", state: budgetProbe(nil), config: budgetConfig(attributes{"budget_amount": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, budgetFound(t)).on(budgetGetRoute, badGateway)
			},
			wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"budget_amount":1`), budgetRead},
			wantErrors:   []string{"The budget policy was changed and could not be read"},
		},
		{
			name: "a gateway that is switched off, as the answer says", state: budgetProbe(nil),
			config: budgetConfig(attributes{"budget_amount": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(budgetUpdateRoute, gatewayOff(t))
			},
			wantRequests: []string{budgetUpdateLine(probeBudgetPolicy, `"budget_amount":1`)},
			wantErrors:   []string{"Cannot change the budget policy", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(budgetPolicyType, tc.state, tc.config)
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

// What the plan left open is settled right before a write: a scope or a
// target that no plan knew, and that turned out not to fit the other, is
// refused without a request, for a create and for an update. So is a span
// of time whose unit or number no plan knew, and that turned out too long.
func TestGatewayBudgetPolicyWriteOfWhatThePlanLeftOpen(t *testing.T) {
	tests := []struct {
		name string
		// prior is the state before; nil for a create.
		prior     attributes
		planned   attributes
		wantError string
	}{
		{
			name: "a create whose scope turned out to need a target", planned: budgetProbe(attributes{"target_scope": "ENDPOINT"}),
			wantError: "target_scope is ENDPOINT and target_value is not set.",
		},
		{
			name: "a create whose target turned out to have no scope for it", planned: budgetProbe(attributes{"target_value": "somebody"}),
			wantError: "target_scope is GLOBAL, and target_value is only for the scopes ENDPOINT and USER.",
		},
		{
			name: "an update whose scope turned out to need a target", prior: budgetProbe(nil),
			planned:   budgetProbe(attributes{"target_scope": "USER"}),
			wantError: "target_scope is USER and target_value is not set.",
		},
		{
			name: "an update whose target turned out to have no scope for it", prior: budgetProbe(nil),
			planned:   budgetProbe(attributes{"target_scope": "WORKSPACE", "target_value": probeGatewayEndpoint}),
			wantError: "target_scope is WORKSPACE, and target_value is only for the scopes ENDPOINT and USER.",
		},
		{
			name: "a create whose span turned out too long", planned: budgetProbe(attributes{"duration_unit": "MONTHS", "duration_value": int64(12001)}),
			wantError: "duration_value is 12001 and duration_unit is MONTHS, which is a longer span than the provider takes: at most 12000 MONTHS, about 1000 years.",
		},
		{
			name: "an update whose span turned out too long", prior: budgetProbe(nil),
			planned:   budgetProbe(attributes{"duration_value": int64(365001)}),
			wantError: "duration_value is 365001 and duration_unit is DAYS, which is a longer span than the provider takes: at most 365000 DAYS, about 1000 years.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, auth: true}
			mlflow := server.configured(nil)
			// The planned state as Terraform has it once every value is
			// known, without the plan that would have refused it.
			planned := maps.Clone(tc.planned)
			config := proposed(mlflow.schema.ResourceSchemas[budgetPolicyType], nil, tc.planned)
			for _, computed := range []string{"id", "workspace", "created_at"} {
				delete(config, computed)
				if tc.prior == nil {
					planned[computed] = unknown{}
				}
			}
			state, diagnostics := mlflow.applyPlanned(budgetPolicyType, tc.prior, planned, config)
			wantDiagnostics(t, diagnostics, tc.wantError)
			wantState(t, state, tc.prior)
			wantRequests(t, server)
		})
	}
}

// The longest span is 1000 years in every unit the tested releases have,
// of 12 months, of 52 weeks or of 365 days: a unit without one would have no
// bound, and the description of the attribute lists them from this table.
// Only the months make 1000 years of the calendar, so the description says
// "about".
func TestLongestSpanIsAThousandYearsInEveryUnit(t *testing.T) {
	const years = 1000
	want := map[string]int64{
		"MINUTES": years * 365 * 24 * 60, "HOURS": years * 365 * 24, "DAYS": years * 365, "WEEKS": years * 52, "MONTHS": years * 12,
	}
	if !maps.Equal(longestSpan, want) {
		t.Errorf("the longest spans are %v, want %v", longestSpan, want)
	}
	for _, unit := range client.BudgetDurationUnits() {
		if _, bounded := longestSpan[unit]; !bounded {
			t.Errorf("the unit %s of the tested releases has no longest span", unit)
		}
	}
	if len(longestSpan) != len(client.BudgetDurationUnits()) {
		t.Errorf("there is a longest span for %d units, and the tested releases have %d", len(longestSpan), len(client.BudgetDurationUnits()))
	}
	var description string
	schema := newProtocol(t).schema.ResourceSchemas[budgetPolicyType]
	for _, attribute := range schema.Block.Attributes {
		if attribute.Name == "duration_value" {
			description = attribute.Description
		}
	}
	for unit, most := range longestSpan {
		if text := fmt.Sprintf("`%d` `%s`", most, unit); !strings.Contains(description, text) {
			t.Errorf("the description of duration_value does not have %s: %s", text, description)
		}
	}
	if !strings.Contains(description, "about 1000 years") || strings.Contains(description, "most 1000 years") {
		t.Errorf("the description of duration_value does not call its bounds about 1000 years: %s", description)
	}
}

func TestGatewayBudgetPolicyDelete(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		deleted    func(t *testing.T) answer
		read       func(t *testing.T) answer // nil: not asked for
		wantErrors []string                  // empty: destroyed
		wantAbsent []string
	}{
		{name: "deleted", state: budgetProbe(nil), deleted: emptyAnswer},
		{name: "in the workspace of the state", workspaces: true, state: budgetProbe(attributes{"workspace": "team-a"}), deleted: emptyAnswer},
		{name: "gone already", state: budgetProbe(nil), deleted: budgetNotFound},
		{
			name: "refused", state: budgetProbe(nil),
			deleted:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantErrors: []string{"Cannot delete the budget policy", "Permission denied"},
		},
		{
			name: "the answer is lost, and the policy is gone: destroyed", state: budgetProbe(nil),
			deleted: func(*testing.T) answer { return badGateway }, read: budgetNotFound,
		},
		{
			name: "the answer is lost, and the policy is there", state: budgetProbe(nil),
			deleted: func(*testing.T) answer { return badGateway }, read: budgetFound,
			wantErrors: []string{"Cannot delete the budget policy", "The budget policy is still there."},
		},
		{
			name: "the answer is lost, and so is the read: nothing is said of what the server holds", state: budgetProbe(nil),
			deleted: func(*testing.T) answer { return badGateway }, read: func(*testing.T) answer { return badGateway },
			wantErrors: []string{"Cannot delete the budget policy", "Whether the budget policy is deleted is not known"},
			wantAbsent: []string{"still there"},
		},
		{
			name: "a gateway that is switched off: an error, and the policy stays in the state", state: budgetProbe(nil),
			deleted: gatewayOff, wantErrors: []string{"Cannot delete the budget policy", gatewayOffByAnswer},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(budgetDeleteRoute, tc.deleted(t))
			where := ""
			if tc.workspaces {
				where = " [in " + tc.state["workspace"].(string) + "]"
			}
			requests := []string{budgetDeleteLine + where}
			if tc.read != nil {
				server.on(budgetGetRoute, tc.read(t))
				requests = append(requests, budgetRead+where)
			}
			state, diagnostics := server.configured(nil).destroy(budgetPolicyType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if len(tc.wantErrors) == 0 {
				wantState(t, state, nil)
			} else {
				wantState(t, state, tc.state)
			}
			wantRequests(t, server, requests...)
		})
	}
}

func TestGatewayBudgetPolicyImport(t *testing.T) {
	tests := []struct {
		name          string
		workspaces    bool
		id            string
		wantWorkspace any
		wantError     string
	}{
		{name: "the id", id: probeBudgetPolicy},
		{name: "a workspace and the id", workspaces: true, id: "team-a/" + probeBudgetPolicy, wantWorkspace: "team-a"},
		{
			name: "a workspace on a server without them", id: "team-a/" + probeBudgetPolicy,
			wantError: "runs without workspaces. Import the budget policy by its id alone: " + probeBudgetPolicy + ".",
		},
		{name: "the id of an endpoint", id: probeGatewayEndpoint, wantError: "Expected the id of the budget policy"},
		{name: "an id that is too short", id: "bp-486a", wantError: "Expected the id of the budget policy"},
		{name: "too many parts", id: "a/b/" + probeBudgetPolicy, wantError: "Expected the id of the budget policy"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(budgetPolicyType, tc.id)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				return
			}
			wantDiagnostics(t, diagnostics)
			if state["id"] != probeBudgetPolicy || state["workspace"] != tc.wantWorkspace {
				t.Errorf("the import makes %s, want the id %s and the workspace %v", state, probeBudgetPolicy, tc.wantWorkspace)
			}
			wantRequests(t, server)
		})
	}
}

func TestGatewayBudgetPolicyPlan(t *testing.T) {
	const unitPath = `AttributeName("budget_unit")`
	tests := []struct {
		name         string
		workspaces   bool
		auth         bool
		version      string
		state        attributes
		config       attributes
		want         attributes
		wantReplaces []string
		wantError    string
	}{
		{
			name: "created, with the default unit", config: budgetConfig(nil),
			want: attributes{"budget_unit": "USD", "target_value": nil, "id": unknown{}, "created_at": unknown{}, "workspace": unknown{}},
		},
		{name: "nothing to do", state: budgetProbe(nil), config: budgetConfig(nil), want: budgetProbe(nil)},
		{
			name: "everything but the unit changes in place", state: budgetProbe(nil),
			config: endpointBudget(nil), want: budgetProbe(endpointBudget(nil)),
		},
		{
			// The server answers an update of the unit with a success and
			// keeps the one it has.
			name: "another unit: a replacement", version: "3.19.0", state: budgetProbe(nil),
			config: budgetConfig(attributes{"budget_unit": "EUR"}), wantReplaces: []string{unitPath},
		},
		{
			// The amount is a 64-bit float to the server. The state has it
			// with the digits it was written with first.
			name: "the same amount written with more digits than a float holds: nothing to do", state: budgetProbe(nil),
			config: budgetConfig(attributes{"budget_amount": 100.50000000000000001}), want: budgetProbe(nil),
		},
		{
			name:      "a unit no tested release has, on a tested release: refused in the plan",
			config:    budgetConfig(attributes{"budget_unit": "EUR"}),
			wantError: "MLflow 3.18.1, which the server runs, does not have the budget unit EUR. It has: USD.",
		},
		{
			name: "an action no tested release has: refused in the plan", config: budgetConfig(attributes{"budget_action": "THROTTLE"}),
			wantError: "does not have the budget action THROTTLE. It has: ALERT, REJECT.",
		},
		{
			name: "a unit of time no tested release has: refused in the plan", config: budgetConfig(attributes{"duration_unit": "YEARS"}),
			wantError: "does not have the duration unit YEARS. It has: MINUTES, HOURS, DAYS, WEEKS, MONTHS.",
		},
		{
			name: "a scope no tested release has: refused in the plan", config: budgetConfig(attributes{"target_scope": "TEAM"}),
			wantError: "does not have the target scope TEAM. It has: GLOBAL, WORKSPACE, ENDPOINT, USER.",
		},
		{
			name: "the same on a newer release: left to the server", version: "3.19.0",
			config: budgetConfig(attributes{"target_scope": "TEAM", "budget_action": "THROTTLE", "duration_unit": "YEARS"}),
			want:   attributes{"target_scope": "TEAM", "budget_action": "THROTTLE", "duration_unit": "YEARS"},
		},
		{
			// The scope is one of the newest tested release, which the
			// oldest does not have: the row of the table says so.
			name:    "a policy for an endpoint on the oldest release: refused in the plan, with the release that has the scope",
			version: "3.14.0", config: endpointBudget(nil),
			wantError: "AI Gateway budget policies for one endpoint: MLflow 3.15.0 or newer is needed; this server reports 3.14.0.",
		},
		{name: "a policy for an endpoint on the first release with that scope", version: "3.15.0", config: endpointBudget(nil), want: attributes{"target_scope": "ENDPOINT"}},
		{
			name: "a policy for a user on a release without that scope: refused in the plan", version: "3.15.2", auth: true,
			config:    budgetConfig(attributes{"target_scope": "USER", "target_value": "somebody"}),
			wantError: "AI Gateway budget policies for one user: MLflow 3.16.0 or newer is needed; this server reports 3.15.2.",
		},
		{
			name:      "a policy for a user on a server without the auth app: refused in the plan",
			config:    budgetConfig(attributes{"target_scope": "USER", "target_value": "somebody"}),
			wantError: "AI Gateway budget policies for one user: the server must run the basic-auth app; this server reports no auth app.",
		},
		{
			name: "a policy for a user on a server that has the scope", auth: true,
			config: budgetConfig(attributes{"target_scope": "USER", "target_value": "somebody"}), want: attributes{"target_scope": "USER"},
		},
		{
			name: "a scope that is not known yet passes the plan", config: budgetConfig(attributes{"target_scope": unknown{}}),
			want: attributes{"target_scope": unknown{}},
		},
		{
			// What the validators could not see when the scope was not known.
			name: "a scope that turned out to need a target and has none", config: budgetConfig(attributes{"target_scope": "ENDPOINT"}),
			wantError: "target_scope is ENDPOINT and target_value is not set.",
		},
		{
			// And what they could not see when the unit was not known.
			name: "a span whose unit turned out to make it too long", config: budgetConfig(attributes{"duration_value": int64(365001)}),
			wantError: "duration_value is 365001 and duration_unit is DAYS, which is a longer span than the provider takes: at most 365000 DAYS, about 1000 years.",
		},
		{
			name: "a long span in a unit of a newer release: left to the server", version: "3.19.0",
			config: budgetConfig(attributes{"duration_unit": "YEARS", "duration_value": int64(2147483647)}),
			want:   attributes{"duration_unit": "YEARS", "duration_value": int64(2147483647)},
		},
		{
			name: "another workspace: a replacement", workspaces: true, state: budgetProbe(attributes{"workspace": "team-a"}),
			config: budgetConfig(attributes{"workspace": "team-b"}), wantReplaces: []string{`AttributeName("workspace")`},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, version: tc.version, auth: tc.auth}
			plan, diagnostics := server.configured(nil).plan(budgetPolicyType, tc.state, tc.config)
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

func TestGatewayBudgetPolicyValidate(t *testing.T) {
	const upperCase = "must be in upper case, with underscores between words, such as "
	tests := []struct {
		name    string
		config  attributes
		wantErr string
	}{
		{name: "a policy for everything", config: budgetConfig(nil)},
		{name: "a policy for an endpoint", config: endpointBudget(nil)},
		{name: "a policy for a user", config: budgetConfig(attributes{"target_scope": "USER", "target_value": "somebody"})},
		{name: "a policy for a workspace", config: budgetConfig(attributes{"target_scope": "WORKSPACE"})},
		{name: "an amount of zero", config: budgetConfig(attributes{"budget_amount": int64(0)})},
		{name: "an amount below zero", config: budgetConfig(attributes{"budget_amount": -0.01}), wantErr: "must be at least 0"},
		{name: "an amount that is not known yet", config: budgetConfig(attributes{"budget_amount": unknown{}})},
		{name: "a duration of nothing", config: budgetConfig(attributes{"duration_value": int64(0)}), wantErr: "must be between 1 and 2147483647"},
		{
			name:   "a duration of 32 bits, in a unit no tested release has",
			config: budgetConfig(attributes{"duration_unit": "YEARS", "duration_value": int64(2147483647)}),
		},
		{
			name:    "a duration of 32 bits, in a unit the tested releases have",
			config:  budgetConfig(attributes{"duration_unit": "MINUTES", "duration_value": int64(2147483647)}),
			wantErr: "duration_value is 2147483647 and duration_unit is MINUTES, which is a longer span than the provider takes: at most 525600000 MINUTES, about 1000 years.",
		},
		{name: "1000 years in minutes", config: budgetConfig(attributes{"duration_unit": "MINUTES", "duration_value": int64(525600000)})},
		{name: "1000 years in hours", config: budgetConfig(attributes{"duration_unit": "HOURS", "duration_value": int64(8760000)})},
		{
			name: "an hour more", config: budgetConfig(attributes{"duration_unit": "HOURS", "duration_value": int64(8760001)}),
			wantErr: "at most 8760000 HOURS",
		},
		{name: "1000 years in days", config: budgetConfig(attributes{"duration_value": int64(365000)})},
		{
			name: "a day more", config: budgetConfig(attributes{"duration_value": int64(365001)}),
			wantErr: "The span of time is too long",
		},
		{name: "1000 years in weeks", config: budgetConfig(attributes{"duration_unit": "WEEKS", "duration_value": int64(52000)})},
		{
			name: "a week more", config: budgetConfig(attributes{"duration_unit": "WEEKS", "duration_value": int64(52001)}),
			wantErr: "at most 52000 WEEKS",
		},
		{name: "1000 years in months", config: budgetConfig(attributes{"duration_unit": "MONTHS", "duration_value": int64(12000)})},
		{
			name: "a month more", config: budgetConfig(attributes{"duration_unit": "MONTHS", "duration_value": int64(12001)}),
			wantErr: "it counts neither for that policy nor for any that is created after it, and says nothing of it.",
		},
		{
			name: "a long duration in a unit that is not known yet", config: budgetConfig(attributes{"duration_unit": unknown{}, "duration_value": int64(365001)}),
		},
		{name: "a duration that is not known yet", config: budgetConfig(attributes{"duration_value": unknown{}})},
		{
			// The server answers a larger number as zero.
			name: "a duration of more than 32 bits", config: budgetConfig(attributes{"duration_value": int64(2147483648)}),
			wantErr: "must be between 1 and 2147483647",
		},
		{name: "a unit of time in lower case", config: budgetConfig(attributes{"duration_unit": "days"}), wantErr: upperCase + "DAYS"},
		{name: "a unit of time no tested release has passes validate", config: budgetConfig(attributes{"duration_unit": "YEARS"})},
		{name: "an action in lower case", config: budgetConfig(attributes{"budget_action": "alert"}), wantErr: upperCase + "ALERT"},
		{name: "a unit in lower case", config: budgetConfig(attributes{"budget_unit": "usd"}), wantErr: upperCase + "USD"},
		{name: "a scope in lower case", config: budgetConfig(attributes{"target_scope": "global"}), wantErr: upperCase + "GLOBAL"},
		{
			name: "a policy for an endpoint without one", config: budgetConfig(attributes{"target_scope": "ENDPOINT"}),
			wantErr: "target_scope is ENDPOINT and target_value is not set.",
		},
		{
			name: "a policy for a user without one", config: budgetConfig(attributes{"target_scope": "USER"}),
			wantErr: "target_scope is USER and target_value is not set.",
		},
		{
			name: "a target for a policy for everything", config: budgetConfig(attributes{"target_value": probeGatewayEndpoint}),
			wantErr: "target_scope is GLOBAL, and target_value is only for the scopes ENDPOINT and USER. Remove it.",
		},
		{
			name: "a target for a policy for a workspace", config: budgetConfig(attributes{"target_scope": "WORKSPACE", "target_value": "team-a"}),
			wantErr: "target_scope is WORKSPACE, and target_value is only for the scopes ENDPOINT and USER.",
		},
		{name: "a target that is not known yet, for a scope that needs one", config: budgetConfig(attributes{"target_scope": "ENDPOINT", "target_value": unknown{}})},
		{name: "a scope that is not known yet, with a target", config: budgetConfig(attributes{"target_scope": unknown{}, "target_value": "x"})},
		{
			// What goes with a scope of a newer release is that release's to say.
			name: "a scope no tested release has, with a target", config: budgetConfig(attributes{"target_scope": "TEAM", "target_value": "x"}),
		},
		{name: "a blank target", config: budgetConfig(attributes{"target_scope": "USER", "target_value": " "}), wantErr: "must not be empty or only white space"},
		{name: "the longest target", config: budgetConfig(attributes{"target_scope": "USER", "target_value": strings.Repeat("ü", 255)})},
		{
			name: "a target that is one longer", config: budgetConfig(attributes{"target_scope": "USER", "target_value": strings.Repeat("ü", 256)}),
			wantErr: "UTF-8 character count must be at most 255",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			diagnostics := newProtocol(t).validateResource(budgetPolicyType, tc.config)
			if tc.wantErr == "" {
				wantDiagnostics(t, diagnostics)
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantErr)
		})
	}
}
