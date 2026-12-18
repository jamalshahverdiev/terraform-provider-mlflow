package client

import (
	"context"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The ids of the recorded answers about budget policies.
const (
	probeBudgetPolicy         = "bp-486a4645c7614ea7a1f3c35ead874a96"
	probeEndpointBudgetPolicy = "bp-2aceb01079bb49918b9fe2aafe933174"
)

// probeBudgetPolicySettings are the settings
// gateway-budget-policy-create.json was recorded with.
func probeBudgetPolicySettings() BudgetPolicySettings {
	return BudgetPolicySettings{
		Unit: BudgetUSD, Amount: 100.5, Duration: BudgetDuration{Unit: "DAYS", Value: 1},
		TargetScope: BudgetGlobal, Action: BudgetAlert,
	}
}

// probeEndpointBudgetPolicySettings are the ones of
// gateway-budget-policy-create-endpoint.json: a policy for one endpoint.
func probeEndpointBudgetPolicySettings() BudgetPolicySettings {
	return BudgetPolicySettings{
		Unit: BudgetUSD, Amount: 0.1, Duration: BudgetDuration{Unit: "MONTHS", Value: 3},
		TargetScope: BudgetEndpoint, TargetValue: probeEndpoint, Action: BudgetReject,
	}
}

func budgetPolicyCalls(t *testing.T) []apiCall {
	t.Helper()
	budgets := gatewayRoute + "budgets/"
	empty, policy := testdata(t, "empty.json"), testdata(t, "gateway-budget-policy-create.json")
	update := func(change BudgetPolicyChange) func(context.Context, *Client) error {
		return func(ctx context.Context, c *Client) error {
			return c.UpdateBudgetPolicy(ctx, probeBudgetPolicy, change)
		}
	}
	return []apiCall{
		{
			// Without a target, which the server refuses for this scope.
			name: "CreateBudgetPolicy", route: "POST" + budgets + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateBudgetPolicy(ctx, probeBudgetPolicySettings())
				return err
			},
			wantBody: `{"budget_unit":"USD","budget_amount":100.5,"duration":{"unit":"DAYS","value":1},` +
				`"target_scope":"GLOBAL","budget_action":"ALERT"}`,
			success: policy,
		},
		{
			name: "CreateBudgetPolicy for an endpoint", route: "POST" + budgets + "create",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateBudgetPolicy(ctx, probeEndpointBudgetPolicySettings())
				return err
			},
			wantBody: `{"budget_unit":"USD","budget_amount":0.1,"duration":{"unit":"MONTHS","value":3},` +
				`"target_scope":"ENDPOINT","target_value":"` + probeEndpoint + `","budget_action":"REJECT"}`,
			success: testdata(t, "gateway-budget-policy-create-endpoint.json"),
		},
		{
			name: "GetBudgetPolicy", route: "GET" + budgets + "get",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetBudgetPolicy(ctx, probeBudgetPolicy)
				return err
			},
			wantQuery: "budget_policy_id=" + probeBudgetPolicy, success: policy, repeated: true,
		},
		{
			// Only what changes, and an amount of zero is an amount.
			name: "UpdateBudgetPolicy to another amount", route: "POST" + budgets + "update",
			invoke:   update(BudgetPolicyChange{Amount: new(0.0)}),
			wantBody: `{"budget_policy_id":"` + probeBudgetPolicy + `","budget_amount":0}`,
			success:  testdata(t, "gateway-budget-policy-update.json"), repeated: true,
		},
		{
			// The unit of the time and its number together: the server takes
			// neither alone.
			name: "UpdateBudgetPolicy with everything", route: "POST" + budgets + "update",
			invoke: update(BudgetPolicyChange{
				Amount: new(250.0), Duration: &BudgetDuration{Unit: "WEEKS", Value: 2},
				TargetScope: new(BudgetEndpoint), TargetValue: new(probeEndpoint), Action: new(BudgetReject),
			}),
			wantBody: `{"budget_policy_id":"` + probeBudgetPolicy + `","budget_amount":250,"duration":{"unit":"WEEKS","value":2},` +
				`"target_scope":"ENDPOINT","target_value":"` + probeEndpoint + `","budget_action":"REJECT"}`,
			success: testdata(t, "gateway-budget-policy-update.json"), repeated: true,
		},
		{
			// The scope alone takes the target away.
			name: "UpdateBudgetPolicy to a scope without a target", route: "POST" + budgets + "update",
			invoke:   update(BudgetPolicyChange{TargetScope: new(BudgetWorkspace)}),
			wantBody: `{"budget_policy_id":"` + probeBudgetPolicy + `","target_scope":"WORKSPACE"}`,
			success:  testdata(t, "gateway-budget-policy-update.json"), repeated: true,
		},
		{
			// In a body: the server answers an id in the query as missing.
			name: "DeleteBudgetPolicy", route: "DELETE" + budgets + "delete",
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteBudgetPolicy(ctx, probeBudgetPolicy)
			},
			wantBody: `{"budget_policy_id":"` + probeBudgetPolicy + `"}`, success: empty, repeated: true,
		},
		{
			name: "ListBudgetPolicies", route: "GET" + budgets + "list",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListBudgetPolicies(ctx)
				return err
			},
			wantQuery: "max_results=1000", success: testdata(t, "gateway-budget-policy-list-last.json"), repeated: true,
		},
	}
}

func TestBudgetPolicyRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, budgetPolicyCalls(t))
}

func TestBudgetPolicyFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, budgetPolicyCalls(t))
}

// What the calls that return a budget policy make of an answer. They read
// the same body, so one table serves the create and the read.
func TestBudgetPolicyAnswers(t *testing.T) {
	t.Parallel()
	type test struct {
		name   string
		answer reply
		want   BudgetPolicy
		gatewayFailure
	}
	invalid := func(name, file, wantErr string) gatewayFailure {
		return gatewayFailure{
			name: name, answer: reply{status: 400, body: testdata(t, file)},
			wantErr: "HTTP 400 INVALID_PARAMETER_VALUE: " + wantErr, is: IsInvalidParameter,
		}
	}
	tests := []test{
		{
			name:   "a policy for everything",
			answer: reply{status: 200, body: testdata(t, "gateway-budget-policy-create.json")},
			want:   BudgetPolicy{ID: probeBudgetPolicy, BudgetPolicySettings: probeBudgetPolicySettings(), CreatedAt: 1797597086388},
		},
		{
			name:   "a policy for an endpoint",
			answer: reply{status: 200, body: testdata(t, "gateway-budget-policy-create-endpoint.json")},
			want: BudgetPolicy{
				ID: probeEndpointBudgetPolicy, BudgetPolicySettings: probeEndpointBudgetPolicySettings(), CreatedAt: 1797597086404,
			},
		},
		{
			// A whole amount comes back with a fraction of zero.
			name:   "after an update",
			answer: reply{status: 200, body: testdata(t, "gateway-budget-policy-update.json")},
			want: BudgetPolicy{
				ID: probeBudgetPolicy, CreatedAt: 1797597086388,
				BudgetPolicySettings: BudgetPolicySettings{
					Unit: BudgetUSD, Amount: 250, Duration: BudgetDuration{Unit: "WEEKS", Value: 2},
					TargetScope: BudgetWorkspace, Action: BudgetReject,
				},
			},
		},
	}
	failures := slices.Concat(gatewayFailures(t, "budget_policy"), []gatewayFailure{
		{
			name:    "the budget policy does not exist",
			answer:  reply{status: 404, body: testdata(t, "gateway-budget-policy-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: BudgetPolicy not found (budget_policy_id='bp-00000000000000000000000000000000')",
			is:      IsNotFound,
		},
		{
			// The same code as for the policy itself.
			name:    "the endpoint it is for does not exist",
			answer:  reply{status: 404, body: testdata(t, "gateway-endpoint-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: GatewayEndpoint not found (endpoint_id='" + noEndpoint + "')",
			is:      IsNotFound,
		},
		// A name the server does not know is answered with a number.
		invalid("a scope the release does not have", "gateway-budget-policy-invalid-scope.json", "Invalid target_scope: 0"),
		invalid("a policy for a user on a server without the auth app", "gateway-budget-policy-user-scope-without-auth.json",
			"USER-scoped budget policies require server authentication to be enabled."),
		invalid("a target for a scope that has none", "gateway-budget-policy-target-refused.json",
			"target_value can only be set when target_scope is ENDPOINT or USER."),
	})
	tests = slices.Grow(tests, len(failures))
	for _, failed := range failures {
		tests = append(tests, test{name: failed.name, answer: failed.answer, gatewayFailure: failed})
	}
	calls := map[string]func(ctx context.Context, c *Client) (BudgetPolicy, error){
		"POST" + gatewayRoute + "budgets/create": func(ctx context.Context, c *Client) (BudgetPolicy, error) {
			return c.CreateBudgetPolicy(ctx, probeBudgetPolicySettings())
		},
		"GET" + gatewayRoute + "budgets/get": func(ctx context.Context, c *Client) (BudgetPolicy, error) {
			return c.GetBudgetPolicy(ctx, probeBudgetPolicy)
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

// Every page is read, by the token of the page before.
func TestListBudgetPolicies(t *testing.T) {
	t.Parallel()
	const second = "eyJvZmZzZXQiOiAxfQ=="
	newServer := func(answers map[string]reply) *fake {
		known := plainServer(t)
		return newFakeFunc(t, func(r *http.Request) reply {
			if answer, ok := known[r.Method+" "+r.URL.Path]; ok {
				return answer
			}
			if r.URL.Path != strings.TrimSpace(gatewayRoute)+"budgets/list" {
				return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
			}
			return answers[r.URL.Query().Get("page_token")]
		})
	}
	t.Run("two pages", func(t *testing.T) {
		t.Parallel()
		server := newServer(map[string]reply{
			"":     {status: 200, body: testdata(t, "gateway-budget-policy-list.json")},
			second: {status: 200, body: testdata(t, "gateway-budget-policy-list-last.json")},
		})
		c, _ := newTestClient(t, server.URL)
		got, err := c.ListBudgetPolicies(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		want := []BudgetPolicy{
			{ID: probeEndpointBudgetPolicy, BudgetPolicySettings: probeEndpointBudgetPolicySettings(), CreatedAt: 1797597086404},
			{ID: probeBudgetPolicy, BudgetPolicySettings: probeBudgetPolicySettings(), CreatedAt: 1797597086388},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("ListBudgetPolicies() = %+v\nwant %+v", got, want)
		}
	})
	t.Run("no budget policy", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t, newServer(map[string]reply{"": {status: 200, body: testdata(t, "empty.json")}}).URL)
		if got, err := c.ListBudgetPolicies(t.Context()); err != nil || len(got) != 0 {
			t.Errorf("ListBudgetPolicies() = %v, %v; want none", got, err)
		}
	})
	t.Run("the second page fails", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t, newServer(map[string]reply{
			"":     {status: 200, body: testdata(t, "gateway-budget-policy-list.json")},
			second: {status: 403, body: testdata(t, "forbidden.txt")},
		}).URL)
		if got, err := c.ListBudgetPolicies(t.Context()); !IsPermissionDenied(err) || got != nil {
			t.Errorf("ListBudgetPolicies() = %v, %v; want the refusal and no part of the list", got, err)
		}
	})
}
