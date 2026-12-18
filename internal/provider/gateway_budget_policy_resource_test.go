package provider_test

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// policiesWith asks the server for the budget policies of the site with an
// amount, as a configuration writes it: those of one test.
func (s site) policiesWith(t *testing.T, amount string) []client.BudgetPolicy {
	t.Helper()
	all, err := s.server().ListBudgetPolicies(t.Context())
	if err != nil {
		t.Fatalf("list the budget policies: %v", err)
	}
	return slices.DeleteFunc(all, func(policy client.BudgetPolicy) bool {
		return strconv.FormatFloat(policy.Amount, 'f', -1, 64) != amount
	})
}

// thePolicy is policiesWith for an amount that one policy has to have.
func (s site) thePolicy(t *testing.T, amount string) client.BudgetPolicy {
	t.Helper()
	found := s.policiesWith(t, amount)
	if len(found) != 1 {
		t.Fatalf("the server holds %d budget policies with the amount %s, want one: %+v", len(found), amount, found)
	}
	return found[0]
}

// One budget policy through every scope, each an update in place of the
// one before. The scopes differ by release: a policy for one endpoint is
// not in the oldest tested one, and a policy for one user only in the
// newest, with the basic-auth app. On a lane that has a scope the policy
// takes it and the server holds it; on a lane that has not, the plan says
// in one sentence what the server lacks, and nothing is sent. A target that
// does not fit its scope is refused when the configuration is validated,
// before the server is asked anything.
//
// The target of a policy for an endpoint travels only when it changes: the
// server looks for the endpoint whenever a request names one. A policy
// whose endpoint is deleted behind Terraform's back stays as it is on the
// server, for an endpoint that is gone. The plan creates the endpoint again
// and gives the policy the new id. And a target that somebody changed shows
// in the state the next plan is made from.
func TestAccGatewayBudgetPolicyResource_scopes(t *testing.T) {
	// The one server with the basic-auth app and without workspaces: a
	// policy for a user needs the app.
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s, sent := place{server: acctest.Auth}.open(t, target).through(t)
	base, name, amount := newChain(), endpointName(), randomAmount()
	user := acctest.RandomName("nobody")
	acting := func(action, scope string, more ...string) string {
		return s.provider + base.blocks(s) + s.endpointBlock(name, []routed{{of: "one", linkage: primary}}) +
			s.budgetBlock("this", budgetLines(amount, "DAYS", 1, scope, action, more...)...)
	}
	configuration := func(scope string, more ...string) string { return acting(client.BudgetAlert, scope, more...) }
	holding := func(action, scope, targetOf, target string) []statecheck.StateCheck {
		return []statecheck.StateCheck{s.budgetIs(budgetAddress, heldBudget{
			amount: amount, unit: "DAYS", value: 1, scope: scope, targetOf: targetOf, target: target, action: action,
		})}
	}
	holds := func(scope, targetOf, target string) []statecheck.StateCheck {
		return holding(client.BudgetAlert, scope, targetOf, target)
	}
	same := statecheck.CompareValue(compare.ValuesSame())
	// scoped is the step that gives the policy a scope: an update that the
	// server keeps on a lane whose release has the scope, and the refusal
	// of the plan on a lane whose release has not.
	scoped := func(feature capability.Feature, scope, targetOf, target string, more ...string) resource.TestStep {
		has, refusal := s.hasScope(feature)
		if !has {
			return resource.TestStep{
				Config: configuration(scope, more...),
				ExpectError: inAnyOrder(acctest.ErrorPattern("The server does not have this target scope").String(),
					acctest.ErrorPattern(refusal).String()),
			}
		}
		return resource.TestStep{
			Config: configuration(scope, more...), ConfigPlanChecks: preApply(plans(budgetAddress, plancheck.ResourceActionUpdate)),
			ConfigStateChecks: append(holds(scope, targetOf, target), same.AddStateValue(budgetAddress, gatewayIDPath)),
		}
	}
	forEndpoint, _ := s.hasScope(capability.GatewayBudgetEndpointScope)
	ofTheEndpoint := "target_value = " + endpointAddress + ".id"

	steps := []resource.TestStep{
		{
			// Refused when the configuration is validated: a target for a
			// scope that has none, and a scope that needs one without it. The
			// target is written out here: one that is only known after the
			// apply of an endpoint is refused then, which is too late to
			// show that nothing is sent.
			Config:      configuration(client.BudgetGlobal, fmt.Sprintf("target_value = %q", user)),
			ExpectError: acctest.ErrorPattern("target_scope is GLOBAL, and target_value is only for the scopes ENDPOINT and USER."),
		},
		{
			Config:      configuration(client.BudgetEndpoint),
			ExpectError: acctest.ErrorPattern("target_scope is ENDPOINT and target_value is not set."),
		},
		{
			// The server was not asked anything, not even what it is.
			PreConfig: func() {
				if requests := sent(); len(requests) > 0 {
					t.Errorf("two configurations were refused for their target, and the provider sent %+v all the same", requests)
				}
			},
			Config:            configuration(client.BudgetGlobal),
			ConfigStateChecks: append(holds(client.BudgetGlobal, "", ""), same.AddStateValue(budgetAddress, gatewayIDPath)),
			Check: func(*terraform.State) error {
				if found := s.policiesWith(t, amount); len(found) != 1 {
					return fmt.Errorf("the validation refused two configurations, and the server holds the policies %+v; want one", found)
				}
				return nil
			},
		},
		{
			Config: configuration(client.BudgetWorkspace), ConfigPlanChecks: preApply(plans(budgetAddress, plancheck.ResourceActionUpdate)),
			ConfigStateChecks: append(holds(client.BudgetWorkspace, "", ""), same.AddStateValue(budgetAddress, gatewayIDPath)),
		},
		scoped(capability.GatewayBudgetUserScope, client.BudgetUser, "", user, fmt.Sprintf("target_value = %q", user)),
		scoped(capability.GatewayBudgetEndpointScope, client.BudgetEndpoint, endpointAddress, "", ofTheEndpoint),
	}
	if forEndpoint {
		var deleted string
		var seen int
		steps = append(steps, resource.TestStep{
			// Another action for the policy of the endpoint. The update has
			// the action and nothing else: neither the scope nor the target,
			// which did not change.
			PreConfig: func() { seen = len(sent()) },
			Config:    acting(client.BudgetReject, client.BudgetEndpoint, ofTheEndpoint),
			ConfigPlanChecks: preApply([]plancheck.PlanCheck{
				plancheck.ExpectResourceAction(endpointAddress, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(budgetAddress, plancheck.ResourceActionUpdate),
			}),
			ConfigStateChecks: append(holding(client.BudgetReject, client.BudgetEndpoint, endpointAddress, ""),
				same.AddStateValue(budgetAddress, gatewayIDPath)),
			Check: func(*terraform.State) error {
				updates := sentTo(sent()[seen:], "budgets/update")
				if len(updates) != 1 || !strings.Contains(updates[0], `"budget_action":"REJECT"`) ||
					strings.Contains(updates[0], "target_") {
					return fmt.Errorf("the updates of the policy were %q, want one with the action and without the target", updates)
				}
				return nil
			},
		}, resource.TestStep{
			PreConfig: func() {
				deleted = s.theEndpoint(t, name).ID
				do(t, "delete the endpoint", s.server().DeleteGatewayEndpoint(t.Context(), deleted))
				// What the code relies on: the server keeps the policy, for
				// an endpoint it no longer has.
				if left := s.policiesWith(t, amount); len(left) != 1 || left[0].TargetValue != deleted {
					t.Fatalf("after the delete of its endpoint %s the server holds the policies %+v, want the one policy as it was", deleted, left)
				}
			},
			Config: configuration(client.BudgetEndpoint, ofTheEndpoint),
			ConfigPlanChecks: preApply([]plancheck.PlanCheck{
				plancheck.ExpectResourceAction(endpointAddress, plancheck.ResourceActionCreate),
				plancheck.ExpectResourceAction(budgetAddress, plancheck.ResourceActionUpdate),
			}),
			ConfigStateChecks: append(holds(client.BudgetEndpoint, endpointAddress, ""), same.AddStateValue(budgetAddress, gatewayIDPath)),
			Check: func(state *terraform.State) error {
				if created := state.RootModule().Resources[endpointAddress].Primary.ID; created == deleted {
					return fmt.Errorf("the endpoint %s was not created again", deleted)
				}
				return nil
			},
		})
	}
	last := resource.TestStep{
		// Back to a scope without a target, which takes the target away.
		Config: configuration(client.BudgetGlobal), ConfigPlanChecks: preApply(plans(budgetAddress, plancheck.ResourceActionUpdate)),
		ConfigStateChecks: append(holds(client.BudgetGlobal, "", ""), same.AddStateValue(budgetAddress, gatewayIDPath)),
	}
	if forEndpoint {
		// Before that, somebody points the policy at another endpoint, which
		// is then deleted: the policy keeps its id, as the server leaves it.
		// The state the plan is made from has that id for the target.
		var strayed string
		last.PreConfig = func() {
			other := s.createEndpoint(t, s.server(), endpointName(), s.theDefinition(t, base.one).ID)
			strayed = other.ID
			do(t, "point the policy at another endpoint", s.server().UpdateBudgetPolicy(t.Context(), s.thePolicy(t, amount).ID,
				client.BudgetPolicyChange{TargetValue: &strayed}))
			do(t, "delete that endpoint", s.server().DeleteGatewayEndpoint(t.Context(), strayed))
		}
		last.ConfigPlanChecks.PreApply = append(last.ConfigPlanChecks.PreApply, refreshed{heldLater(func() stateHeld {
			return budgetIs{site: s, address: budgetAddress, want: heldBudget{
				amount: amount, unit: "DAYS", value: 1, scope: client.BudgetEndpoint, target: strayed, action: client.BudgetAlert,
			}}
		})})
	}
	steps = append(steps, last)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps:                    steps,
	})
}

// What any user but an administrator is told: MLflow's basic-auth app lets
// nobody else create, change or delete a budget policy, and the provider
// says so in one sentence before it sends anything.
func TestAccGatewayBudgetPolicyResource_notAnAdministrator(t *testing.T) {
	t.Parallel()
	places := asMember()
	places[acctest.Auth] = []place{{name: "non-admin", server: acctest.Auth, nonAdmin: true}}
	inPlaces(t, places, func(t *testing.T, s site) {
		amount := randomAmount()
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config: s.provider + s.budgetBlock("this", budgetLines(amount, "DAYS", 1, client.BudgetGlobal, client.BudgetAlert)...),
				ExpectError: inAnyOrder(
					acctest.ErrorPattern("The MLflow server does not support this").String(),
					acctest.ErrorPattern("AI Gateway budget policies: the provider's user must be an administrator").String(),
				),
			}},
		})
		// As the server would have it, asked directly as the same user.
		number, err := strconv.ParseFloat(amount, 64)
		do(t, "read the amount of the test", err)
		_, err = s.asOwner().CreateBudgetPolicy(t.Context(), client.BudgetPolicySettings{
			Unit: client.BudgetUSD, Amount: number, Duration: client.BudgetDuration{Unit: "DAYS", Value: 1},
			TargetScope: client.BudgetGlobal, Action: client.BudgetAlert,
		})
		if !client.IsPermissionDenied(err) {
			t.Errorf("the server answers such a user who creates a budget policy with %v, want a refusal", err)
		}
		if left := s.policiesWith(t, amount); len(left) > 0 {
			t.Errorf("a budget policy was created all the same: %+v", left)
		}
	})
}

// The example of the docs has to work as it is printed there. It has a
// policy for an endpoint, which the oldest tested release does not have:
// on its lane the plan says so, as the docs do.
func TestAccGatewayBudgetPolicyResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_gateway_budget_policy/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	// In a workspace of its own: the examples of the other resources have a
	// secret, a model definition and an endpoint of the same names.
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	provider := acctest.ProviderBlock{
		TrackingURI: s.target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: s.workspace,
	}.String()
	step := resource.TestStep{
		Config:          provider + string(example),
		ConfigVariables: config.Variables{"openai_api_key": config.StringVariable("an-api-key-of-the-example")},
		ConfigStateChecks: []statecheck.StateCheck{
			s.budgetIs("mlflow_gateway_budget_policy.chat_daily", heldBudget{
				amount: "50", unit: "DAYS", value: 1, scope: client.BudgetEndpoint, targetOf: "mlflow_gateway_endpoint.chat",
				action: client.BudgetReject,
			}),
			s.budgetIs("mlflow_gateway_budget_policy.monthly_alert", heldBudget{
				amount: "1000", unit: "MONTHS", value: 1, scope: client.BudgetGlobal, action: client.BudgetAlert,
			}),
			// With usage tracking: the server counts nothing for an endpoint
			// without it, and the example says what its policy does.
			s.endpointIs("mlflow_gateway_endpoint.chat", heldEndpoint{
				name: "chat", tracking: true, experimentOf: "mlflow_experiment.chat_usage",
				models: []routed{{of: "gpt_4o_mini", linkage: primary}},
			}),
		},
		Check: s.noExperimentOfTheServer(t, "chat"),
	}
	destroyed := s.gatewayDestroyed
	if has, refusal := s.hasScope(capability.GatewayBudgetEndpointScope); !has {
		// Nothing is created there, so there is nothing to look for after.
		step = resource.TestStep{Config: step.Config, ConfigVariables: step.ConfigVariables, ExpectError: acctest.ErrorPattern(refusal)}
		destroyed = nil
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             destroyed,
		Steps:                    []resource.TestStep{step},
	})
}
