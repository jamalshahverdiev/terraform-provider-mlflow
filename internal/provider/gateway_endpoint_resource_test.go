package provider_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const twinBudgetAddress = "mlflow_gateway_budget_policy.twin"

// chain is what an endpoint of a test stands on: a secret, the two model
// definitions "one" and "two" that use it, and the two experiments "one" and
// "two" for its calls.
type chain struct {
	secret, one, two             string
	experimentOne, experimentTwo string
	value                        map[string]string
}

func newChain() chain {
	return chain{
		secret: acctest.RandomName("secret"), one: acctest.RandomName("model"), two: acctest.RandomName("model"),
		experimentOne: acctest.RandomName("usage"), experimentTwo: acctest.RandomName("usage"),
		value: map[string]string{"api_key": acctest.RandomName("key")},
	}
}

// blocks renders the chain.
func (c chain) blocks(s site) string {
	return s.secretBlock("this", c.secret, c.value, 1) +
		s.definitionBlock("one", c.one, secretOfThis, "openai", "gpt-4o-mini") +
		s.definitionBlock("two", c.two, secretOfThis, "openai", "gpt-4o") +
		s.usageExperiment("one", c.experimentOne) + s.usageExperiment("two", c.experimentTwo)
}

// An endpoint and the budget policies of a server, from the first apply to
// the last, together with the three data sources of the gateway: created in
// one apply with the model definitions the endpoint routes to, whose ids no
// plan knows; an empty plan after apply and after a refresh; the import of
// each, as a command and as a block that plans nothing; an update in place
// of everything that can change, in two steps, because a fallback
// configuration and usage tracking each have three states; the destroy of
// all of it in one run; and all of it created again under the same names.
//
// Only an administrator manages budget policies, so the places where the
// provider is another user have the endpoint alone.
func TestAccGatewayEndpoints_basic(t *testing.T) {
	t.Parallel()
	// Every place but one, as for the secrets and the model definitions.
	places := allPlaces()
	places[acctest.AuthWS] = append(places[acctest.AuthWS][:1], asMember()[acctest.AuthWS]...)
	inPlaces(t, places, func(t *testing.T, s site) {
		base, name, renamed := newChain(), endpointName(), endpointName()
		// Two primary models whose weights no 64-bit float gives back as
		// they were written, and the second of them as a fallback too.
		split := []routed{
			{of: "one", linkage: primary, weight: "0.7"}, {of: "two", linkage: primary, weight: "0.3"},
			{of: "two", linkage: fallback, order: "1"},
		}
		// One model fewer and one more, a weight of a third, and the first
		// model with another linkage type. Its weight and its place among the
		// fallbacks are zero, which is a value and not the lack of one: the
		// server takes a weight that is not named for one.
		moved := []routed{
			{of: "two", linkage: primary, weight: "0.3333333333333333"}, {of: "one", linkage: fallback, weight: "0", order: "0"},
		}
		firstTags, otherTags := map[string]string{"team": "ml", "empty": ""}, map[string]string{"team": "platform", "new": "x"}
		budget := func(label string, lines ...string) string {
			if s.nonAdmin {
				return ""
			}
			return s.budgetBlock(label, lines...)
		}
		global := budgetLines("100.5", "HOURS", 1, client.BudgetGlobal, client.BudgetAlert)
		// Two policies with the same settings: nothing about one is unique.
		twins := budget("this", global...) + budget("twin", global...)
		first := s.provider + base.blocks(s) + twins + s.endpointBlock(name, split,
			fmt.Sprintf("fallback = { strategy = %q, max_attempts = 2 }", sequential), written("tags", firstTags))
		// Of the duration only the number changes, which the server takes
		// together with its unit and never alone.
		changed := s.provider + base.blocks(s) + budget("twin", global...) +
			budget("this", budgetLines("0.1", "HOURS", 2, client.BudgetWorkspace, client.BudgetReject)...) +
			s.endpointBlock(renamed, moved, append(tracked("one"),
				fmt.Sprintf("routing_strategy = %q", trafficSplit), fmt.Sprintf("fallback = { strategy = %q }", sequential),
				written("tags", otherTags))...)
		// Usage tracking off with the experiment kept, and neither a
		// fallback configuration nor a tag any more.
		cleared := s.provider + base.blocks(s) + budget("twin", global...) +
			budget("this", budgetLines("0.1", "HOURS", 2, client.BudgetWorkspace, client.BudgetReject)...) +
			s.endpointBlock(renamed, moved, "usage_tracking = false", "experiment_id = "+experimentType+".one.id",
				fmt.Sprintf("routing_strategy = %q", trafficSplit))
		// The data sources read what the first apply made, by id and by name.
		lookups := ""
		for _, source := range []struct{ dataType, of string }{
			{endpointType, endpointAddress}, {definitionType, "mlflow_gateway_model_definition.one"}, {secretType, secretAddress},
		} {
			lookups += s.dataBlock(source.dataType, "by_id", "id = "+source.of+".id") +
				s.dataBlock(source.dataType, "by_name", "name = "+source.of+".name")
		}

		wantFirst := heldEndpoint{name: name, models: split, strategy: sequential, attempts: 2, tags: firstTags}
		wantChanged := heldEndpoint{
			name: renamed, models: moved, routing: trafficSplit, strategy: sequential, tracking: true,
			experimentOf: "mlflow_experiment.one", tags: otherTags,
		}
		wantCleared := heldEndpoint{name: renamed, models: moved, routing: trafficSplit, experimentOf: "mlflow_experiment.one"}
		wantGlobal := heldBudget{amount: "100.5", unit: "HOURS", value: 1, scope: client.BudgetGlobal, action: client.BudgetAlert}
		wantWorkspace := heldBudget{amount: "0.1", unit: "HOURS", value: 2, scope: client.BudgetWorkspace, action: client.BudgetReject}
		// withBudgets adds what a step checks of the policies, where the
		// provider is an administrator and has them.
		withBudgets := func(checks []statecheck.StateCheck, this heldBudget) []statecheck.StateCheck {
			if s.nonAdmin {
				return checks
			}
			return append(checks, s.budgetIs(budgetAddress, this), s.budgetIs(twinBudgetAddress, wantGlobal),
				// Each of the twins is in the state under its own id.
				statecheck.CompareValuePairs(budgetAddress, gatewayIDPath, twinBudgetAddress, gatewayIDPath, compare.ValuesDiffer()))
		}
		actions := func(action plancheck.ResourceActionType, addresses ...string) resource.ConfigPlanChecks {
			checks := []plancheck.PlanCheck{plancheck.ExpectResourceAction(endpointAddress, action)}
			if !s.nonAdmin {
				for _, address := range addresses {
					checks = append(checks, plancheck.ExpectResourceAction(address, action))
				}
			}
			return preApply(checks)
		}
		sameEndpoint, anotherEndpoint := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		sameBudget, anotherBudget := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		ids := func(endpoint, policy statecheck.StateCheck) []statecheck.StateCheck {
			if s.nonAdmin {
				return []statecheck.StateCheck{endpoint}
			}
			return []statecheck.StateCheck{endpoint, policy}
		}
		// The data sources say what the resources say, which the checks of
		// the resources hold to the server in the same step.
		var agree []statecheck.StateCheck
		for dataType, attributes := range map[string][]string{
			endpointType:   {"id", "name", "models", "routing_strategy", "fallback", "usage_tracking", "experiment_id", "tags", "workspace", "created_at"},
			definitionType: {"id", "name", "secret_id", "llm_provider", "model_name", "workspace", "created_at"},
			secretType:     {"id", "name", "llm_provider", "auth_config", "secret_value_keys", "workspace", "created_at"},
		} {
			managed := map[string]string{
				endpointType: endpointAddress, definitionType: "mlflow_gateway_model_definition.one", secretType: secretAddress,
			}[dataType]
			for _, how := range []string{"by_id", "by_name"} {
				for _, attribute := range attributes {
					agree = append(agree, statecheck.CompareValuePairs(managed, tfjsonpath.New(attribute),
						"data."+dataType+"."+how, tfjsonpath.New(attribute), compare.ValuesSame()))
				}
			}
		}

		steps := []resource.TestStep{
			{
				Config:           first + lookups,
				ConfigPlanChecks: actions(plancheck.ResourceActionCreate, budgetAddress, twinBudgetAddress),
				ConfigStateChecks: slices.Concat(
					withBudgets([]statecheck.StateCheck{s.endpointIs(endpointAddress, wantFirst)}, wantGlobal),
					ids(sameEndpoint.AddStateValue(endpointAddress, gatewayIDPath), sameBudget.AddStateValue(budgetAddress, gatewayIDPath)),
					ids(anotherEndpoint.AddStateValue(endpointAddress, gatewayIDPath), anotherBudget.AddStateValue(budgetAddress, gatewayIDPath)),
					agree,
					// The secret of the data source has the keys of the value
					// and nothing else of it.
					[]statecheck.StateCheck{statecheck.ExpectKnownValue("data."+secretType+".by_name",
						tfjsonpath.New("secret_value_keys"), knownvalue.SetExact([]knownvalue.Check{knownvalue.StringExact("api_key")}))},
				),
				Check: s.noExperimentOfTheServer(t, name),
			},
			{
				RefreshState:      true,
				RefreshPlanChecks: resource.RefreshPlanChecks{PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
			},
			{
				// With the defaults of the weight and of usage tracking, and
				// the models in the order of the configuration.
				ResourceName:      endpointAddress,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: s.gatewayImportID(endpointAddress),
			},
			{
				// The same import as a block of the configuration: the plan
				// that imports has nothing else to do.
				ResourceName:      endpointAddress,
				ImportState:       true,
				ImportStateKind:   resource.ImportBlockWithID,
				ImportStateIdFunc: s.gatewayImportID(endpointAddress),
			},
		}
		if !s.nonAdmin {
			steps = append(steps, resource.TestStep{
				ResourceName:      budgetAddress,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: s.gatewayImportID(budgetAddress),
			})
		}
		steps = append(steps,
			resource.TestStep{
				// Everything that can change, at once: the name, the models,
				// the routing strategy, the fallback configuration, usage
				// tracking with its experiment and the tags of the endpoint,
				// and the amount, the number of the duration, the scope and
				// the action of the policy.
				Config:           changed,
				ConfigPlanChecks: actions(plancheck.ResourceActionUpdate, budgetAddress),
				ConfigStateChecks: slices.Concat(
					withBudgets([]statecheck.StateCheck{s.endpointIs(endpointAddress, wantChanged)}, wantWorkspace),
					ids(sameEndpoint.AddStateValue(endpointAddress, gatewayIDPath), sameBudget.AddStateValue(budgetAddress, gatewayIDPath)),
				),
				Check: s.noExperimentOfTheServer(t, name, renamed),
			},
			resource.TestStep{
				Config:           cleared,
				ConfigPlanChecks: preApply(plans(endpointAddress, plancheck.ResourceActionUpdate)),
				ConfigStateChecks: slices.Concat(
					withBudgets([]statecheck.StateCheck{s.endpointIs(endpointAddress, wantCleared)}, wantWorkspace),
					ids(sameEndpoint.AddStateValue(endpointAddress, gatewayIDPath), sameBudget.AddStateValue(budgetAddress, gatewayIDPath)),
				),
			},
			resource.TestStep{
				Config:  cleared,
				Destroy: true,
				Check: func(*terraform.State) error {
					if left := s.endpointsNamed(t, renamed); len(left) > 0 {
						return fmt.Errorf("the endpoint that was destroyed is still on the server: %+v", left)
					}
					return nil
				},
			},
			resource.TestStep{
				// Created again under the same names: other objects.
				Config:           first,
				ConfigPlanChecks: actions(plancheck.ResourceActionCreate, budgetAddress, twinBudgetAddress),
				ConfigStateChecks: slices.Concat(
					withBudgets([]statecheck.StateCheck{s.endpointIs(endpointAddress, wantFirst)}, wantGlobal),
					ids(anotherEndpoint.AddStateValue(endpointAddress, gatewayIDPath), anotherBudget.AddStateValue(budgetAddress, gatewayIDPath)),
				),
				Check: s.noExperimentOfTheServer(t, name, renamed),
			},
		)
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps:                    steps,
		})
	})
}

// What somebody changes behind Terraform's back shows in the plan and is
// undone by the apply: the name of an endpoint, a model that was detached
// and the weight of another, its fallback configuration, its experiment,
// usage tracking and its tags, and the amount, the duration, the scope and
// the action of a budget policy. Each of them has to be in the state the plan
// is made from: one update undoes all of them, and an update that the name
// alone asks for would send most of the others along. An endpoint and a
// policy that were deleted are created again.
func TestAccGatewayEndpoints_drift(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(allPlaces()), func(t *testing.T, s site) {
		base, name := newChain(), endpointName()
		routes := []routed{
			{of: "one", linkage: primary, weight: "0.7"}, {of: "two", linkage: primary, weight: "0.3"},
			{of: "two", linkage: fallback, order: "1"},
		}
		tags := map[string]string{"team": "ml", "empty": ""}
		policy := ""
		if !s.nonAdmin {
			policy = s.budgetBlock("this", budgetLines("100.5", "DAYS", 3, client.BudgetGlobal, client.BudgetReject)...)
		}
		configuration := s.provider + base.blocks(s) + policy + s.endpointBlock(name, routes, append(tracked("one"),
			fmt.Sprintf("routing_strategy = %q", trafficSplit),
			fmt.Sprintf("fallback = { strategy = %q, max_attempts = 2 }", sequential), written("tags", tags))...)
		endpoint := s.endpointIs(endpointAddress, heldEndpoint{
			name: name, models: routes, routing: trafficSplit, strategy: sequential, attempts: 2, tracking: true,
			experimentOf: "mlflow_experiment.one", tags: tags,
		})
		holds := []statecheck.StateCheck{endpoint}
		both := func(action plancheck.ResourceActionType) []plancheck.PlanCheck {
			checks := plans(endpointAddress, action)
			if !s.nonAdmin {
				checks = append(checks, plancheck.ExpectResourceAction(budgetAddress, action))
			}
			return checks
		}
		// What the second step does behind Terraform's back, as the refresh
		// of its plan has to show it.
		drifted := refreshed{endpointIs{site: s, address: endpointAddress, want: heldEndpoint{
			name: name + "-changed", models: []routed{{of: "one", linkage: primary, weight: "0.25"}}, routing: trafficSplit,
			experimentOf: "mlflow_experiment.two", tags: map[string]string{"team": "theirs", "added": "x"},
		}}}
		if !s.nonAdmin {
			drifted = append(drifted, budgetIs{site: s, address: budgetAddress, want: heldBudget{
				amount: "7", unit: "HOURS", value: 5, scope: client.BudgetWorkspace, action: client.BudgetAlert,
			}})
		}
		sameEndpoint, anotherEndpoint := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		sameBudget, anotherBudget := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		// ids adds the ids of a step to the two comparisons it is given: a
		// comparison takes one value each time it is added to a step.
		ids := func(endpoint, policy idComparison) []statecheck.StateCheck {
			checks := []statecheck.StateCheck{endpoint.AddStateValue(endpointAddress, gatewayIDPath)}
			if !s.nonAdmin {
				checks = append(checks, policy.AddStateValue(budgetAddress, gatewayIDPath))
			}
			return checks
		}
		if !s.nonAdmin {
			holds = append(holds, s.budgetIs(budgetAddress, heldBudget{
				amount: "100.5", unit: "DAYS", value: 3, scope: client.BudgetGlobal, action: client.BudgetReject,
			}))
		}
		// The id of the policy, which the first step reads off the state:
		// nothing else finds one policy among those of a server.
		var policyID string

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{
					Config:            configuration,
					ConfigStateChecks: slices.Concat(holds, ids(sameEndpoint, sameBudget), ids(anotherEndpoint, anotherBudget)),
					Check: func(state *terraform.State) error {
						if policy, managed := state.RootModule().Resources[budgetAddress]; managed {
							policyID = policy.Primary.ID
						}
						return nil
					},
				},
				{
					PreConfig: func() {
						held, server := s.theEndpoint(t, name), s.server()
						// As the UI takes a model out of an endpoint: both of
						// its mappings go.
						do(t, "detach a model", server.DetachGatewayEndpointModel(t.Context(), held.ID, s.theDefinition(t, base.two).ID))
						do(t, "change the endpoint", server.UpdateGatewayEndpoint(t.Context(), held.ID, client.GatewayEndpointChange{
							Name: new(name + "-changed"), Fallback: &client.GatewayFallbackConfig{}, UsageTracking: new(false),
							ExperimentID: new(s.idOf(t, base.experimentTwo)),
							Models: []client.GatewayEndpointModel{{
								ModelDefinitionID: s.theDefinition(t, base.one).ID, LinkageType: client.GatewayPrimary, Weight: 0.25,
							}},
						}))
						do(t, "change a tag", server.SetGatewayEndpointTag(t.Context(), held.ID, "team", "theirs"))
						do(t, "add a tag", server.SetGatewayEndpointTag(t.Context(), held.ID, "added", "x"))
						do(t, "remove a tag", server.DeleteGatewayEndpointTag(t.Context(), held.ID, "empty"))
						if changed := s.theEndpoint(t, name+"-changed"); len(changed.Models) != 1 || changed.UsageTracking ||
							!changed.Fallback.IsZero() || len(changed.Tags) != 2 {
							t.Fatalf("the server holds %+v, want the endpoint as it was changed behind Terraform's back", changed)
						}
						if policyID != "" {
							do(t, "change the budget policy", server.UpdateBudgetPolicy(t.Context(), policyID, client.BudgetPolicyChange{
								Amount: new(7.0), Duration: &client.BudgetDuration{Unit: "HOURS", Value: 5},
								Action: new(client.BudgetAlert), TargetScope: new(client.BudgetWorkspace),
							}))
						}
					},
					Config:            configuration,
					ConfigPlanChecks:  preApply(append(both(plancheck.ResourceActionUpdate), drifted)),
					ConfigStateChecks: slices.Concat(holds, ids(sameEndpoint, sameBudget)),
				},
				{
					PreConfig: func() {
						do(t, "delete the endpoint", s.server().DeleteGatewayEndpoint(t.Context(), s.theEndpoint(t, name).ID))
						if policyID != "" {
							do(t, "delete the budget policy", s.server().DeleteBudgetPolicy(t.Context(), policyID))
						}
					},
					Config:            configuration,
					ConfigPlanChecks:  preApply(both(plancheck.ResourceActionCreate)),
					ConfigStateChecks: slices.Concat(holds, ids(anotherEndpoint, anotherBudget)),
					Check:             s.noExperimentOfTheServer(t, name, name+"-changed"),
				},
			},
		})
	})
}

// Usage tracking and the experiment it needs, through every move between
// them. MLflow keeps the experiment of an endpoint when usage tracking is
// switched off and has no request that takes it away again, so each move is
// an update that the server ends up agreeing with, or a replacement that
// the plan shows: no plan stays open, and no apply ends with a state that
// is not the plan's. A routing strategy is the other thing no request takes
// away: one that somebody gave the endpoint behind Terraform's back shows
// after the refresh and is undone by a replacement. And the provider never
// switches usage tracking on
// without an experiment of the configuration, for which the server would
// make one of its own: the configuration is refused before anything is
// sent.
func TestAccGatewayEndpointResource_usageTracking(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s, sent := place{server: acctest.Plain}.open(t, target).through(t)
	base, name := newChain(), endpointName()
	routes := []routed{{of: "one", linkage: primary}}
	configuration := func(lines ...string) string {
		return s.provider + base.blocks(s) + s.endpointBlock(name, routes, lines...)
	}
	experiment := func(label string) string { return "experiment_id = " + experimentType + "." + label + ".id" }
	holds := func(tracking bool, experimentOf string) []statecheck.StateCheck {
		return []statecheck.StateCheck{s.endpointIs(endpointAddress, heldEndpoint{
			name: name, models: routes, tracking: tracking, experimentOf: experimentOf,
		})}
	}
	// Each step compares the id of the endpoint with the one before it.
	var last string
	identity := func(replaced bool) func(*terraform.State) error {
		return func(state *terraform.State) error {
			id := state.RootModule().Resources[endpointAddress].Primary.ID
			if (id != last) != replaced && last != "" {
				return fmt.Errorf("the endpoint is %s after %s; replaced: %t, want %t", id, last, id != last, replaced)
			}
			if replaced && last != "" {
				if _, err := s.server().GetGatewayEndpoint(t.Context(), last); !client.IsNotFound(err) {
					return fmt.Errorf("the endpoint %s that was replaced is still on the server, or the server could not say: %w", last, err)
				}
			}
			last = id
			return nil
		}
	}
	step := func(action plancheck.ResourceActionType, tracking bool, experimentOf string, lines ...string) resource.TestStep {
		return resource.TestStep{
			Config: configuration(lines...), ConfigPlanChecks: preApply(plans(endpointAddress, action)),
			ConfigStateChecks: holds(tracking, experimentOf), Check: identity(action == plancheck.ResourceActionReplace),
		}
	}
	const on, off, experimentOne, experimentTwo = "usage_tracking = true", "usage_tracking = false", "mlflow_experiment.one", "mlflow_experiment.two"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps: []resource.TestStep{
			{
				Config: configuration(on),
				ExpectError: inAnyOrder(
					acctest.ErrorPattern("Usage tracking needs an experiment").String(),
					acctest.ErrorPattern("MLflow finds or makes an experiment named gateway/<name of the endpoint> on its own").String(),
				),
			},
			{
				// Refused when the configuration was validated: the server
				// was not asked anything, not even what it is.
				PreConfig: func() {
					if requests := sent(); len(requests) > 0 {
						t.Errorf("usage tracking without an experiment was refused, and the provider sent %+v all the same", requests)
					}
				},
				Config: configuration(on, experiment("one")), ConfigStateChecks: holds(true, experimentOne), Check: identity(false),
			},
			// Off, with the experiment kept: the server keeps it too.
			step(plancheck.ResourceActionUpdate, false, experimentOne, off, experiment("one")),
			// Another experiment, while usage tracking is off.
			step(plancheck.ResourceActionUpdate, false, experimentTwo, off, experiment("two")),
			step(plancheck.ResourceActionUpdate, true, experimentTwo, on, experiment("two")),
			// Off, and the experiment out of the configuration: the server
			// cannot take it away, so the endpoint is another one.
			step(plancheck.ResourceActionReplace, false, ""),
			// An experiment for an endpoint that has none, in place.
			step(plancheck.ResourceActionUpdate, false, experimentOne, experiment("one")),
			// The experiment alone leaves the configuration.
			step(plancheck.ResourceActionReplace, false, "", off),
			// Somebody gives the endpoint a routing strategy, which the
			// configuration does not have. The state the plan is made from
			// has it, and no update takes it away again.
			func() resource.TestStep {
				strayed := step(plancheck.ResourceActionReplace, false, "", off)
				strayed.PreConfig = func() {
					do(t, "give the endpoint a routing strategy", s.server().UpdateGatewayEndpoint(t.Context(), last,
						client.GatewayEndpointChange{RoutingStrategy: new(trafficSplit)}))
				}
				strayed.ConfigPlanChecks.PreApply = append(strayed.ConfigPlanChecks.PreApply, refreshed{endpointIs{
					site: s, address: endpointAddress, want: heldEndpoint{name: name, models: routes, routing: trafficSplit},
				}})
				return strayed
			}(),
			// Usage tracking and its experiment at once, in place.
			func() resource.TestStep {
				last := step(plancheck.ResourceActionUpdate, true, experimentOne, on, experiment("one"))
				done := last.Check
				last.Check = all(done, s.noExperimentOfTheServer(t, name), func(*terraform.State) error {
					// What the plans were made of: the requests show that
					// usage tracking never travelled without its experiment.
					for _, body := range slices.Concat(sentTo(sent(), "endpoints/create"), sentTo(sent(), "endpoints/update")) {
						if strings.Contains(body, `"usage_tracking":true`) && !strings.Contains(body, `"experiment_id":"`) {
							return fmt.Errorf("a request switched usage tracking on without an experiment: %s", body)
						}
					}
					if created := sentTo(sent(), "endpoints/create"); len(created) != 4 ||
						slices.ContainsFunc(created, func(body string) bool { return !strings.Contains(body, `"usage_tracking":`) }) {
						return fmt.Errorf("the creates of the endpoint were %q, want four, each with usage_tracking in it", created)
					}
					return nil
				})
				return last
			}(),
		},
	})
}

// everything is what TestAccGatewayEndpointResource_withEverything
// manages: the names, the policy of the test, and the requests of the
// provider as a proxy wrote them down.
type everything struct {
	s                site
	sent             func() []acctest.Request
	secret, one, two string
	value            map[string]string
	// amount is what the policy of the test is found by, and forEndpoint
	// says that the release of the lane has policies for an endpoint.
	amount      string
	forEndpoint bool
}

// shape is one configuration of everything.
type shape struct {
	endpoint, firstModel string
	// lines are attributes of the endpoint, and definitionLines of both
	// model definitions.
	lines, definitionLines []string
	// withoutSecond leaves the second model definition out, and the
	// endpoint without it.
	withoutSecond bool
}

// configuration renders a shape. Its policy is for the endpoint, where the
// release of the lane has that scope. On the oldest one it is a policy for
// everything that waits for the endpoint, so that the order of the writes
// is the same.
func (e everything) configuration(c shape) string {
	s := e.s
	policy := budgetLines(e.amount, "DAYS", 1, client.BudgetGlobal, client.BudgetReject, "depends_on = ["+endpointAddress+"]")
	if e.forEndpoint {
		policy = budgetLines(e.amount, "DAYS", 1, client.BudgetEndpoint, client.BudgetReject, "target_value = "+endpointAddress+".id")
	}
	routes := []routed{{of: "one", linkage: primary, weight: "0.7"}}
	second := ""
	if !c.withoutSecond {
		routes = append(routes, routed{of: "two", linkage: primary, weight: "0.3"}, routed{of: "two", linkage: fallback, order: "1"})
		second = block(definitionType, "two", append(s.lines(e.two,
			"secret_id = "+secretOfThis, `llm_provider = "openai"`, `model_name = "gpt-4o"`), c.definitionLines...)...)
	}
	first := block(definitionType, "one", append(s.lines(c.firstModel,
		"secret_id = "+secretOfThis, `llm_provider = "openai"`, `model_name = "gpt-4o-mini"`), c.definitionLines...)...)
	return s.secret(e.secret, e.value, 1) + first + second + s.budgetBlock("this", policy...) +
		s.endpointBlock(c.endpoint, routes, append([]string{
			fmt.Sprintf("fallback = { strategy = %q }", sequential),
		}, c.lines...)...)
}

// wrote fails the test unless the routes of the gateway that were written
// to since a request are the wanted ones, each as often as it was.
func (e everything) wrote(t *testing.T, what string, since int, want ...string) {
	t.Helper()
	var routes []string
	for _, request := range e.sent()[since:] {
		if _, route, found := strings.Cut(request.Path, "/api/3.0/mlflow/gateway/"); found && request.Method != "GET" {
			routes = append(routes, route)
		}
	}
	if !slices.Equal(routes, want) {
		t.Errorf("%s wrote to %v, want %v", what, routes, want)
	}
}

// follow fails the test unless the one policy of the test is for the
// endpoint of a name, where the lane has such policies, and returns the id
// of that endpoint.
func (e everything) follow(t *testing.T, endpoint string) string {
	t.Helper()
	held := e.s.theEndpoint(t, endpoint)
	policies := e.s.policiesWith(t, e.amount)
	if len(policies) != 1 || (e.forEndpoint && policies[0].TargetValue != held.ID) {
		t.Errorf("the server holds the policies %+v, want one for the endpoint %q (%s)", policies, endpoint, held.ID)
	}
	return held.ID
}

// A secret, two model definitions, an endpoint that shares its calls
// between them and falls back, and a budget policy for the endpoint, with
// the CLI itself and under its default parallelism, and with the requests of
// the provider read off a proxy.
//
// They are created in one apply and destroyed in one run, each in its
// order. The policy follows the endpoint when the endpoint is replaced, with
// the warning of the destroy that left it without an endpoint for a moment,
// and without it when the new endpoint is created before the old one is
// destroyed. A model definition is renamed under the endpoint without a
// word. It is replaced, and leaves the configuration, only with
// create_before_destroy: without it both CLIs destroy it before they update
// the endpoint, which the server refuses. And only with a
// create_before_destroy that was applied before: written together with the
// removal it changes nothing, because both CLIs read it from the state for
// what left the configuration. One that an endpoint of another
// configuration uses, found there by the data source, is not destroyed.
func TestAccGatewayEndpointResource_withEverything(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s, sent := place{server: acctest.Plain}.open(t, target).through(t)
	forEndpoint, _ := s.hasScope(capability.GatewayBudgetEndpointScope)
	e := everything{
		s: s, sent: sent, amount: randomAmount(), forEndpoint: forEndpoint,
		secret: acctest.RandomName("secret"), one: acctest.RandomName("model"), two: acctest.RandomName("model"),
		value: map[string]string{"api_key": acctest.RandomName("key")},
	}
	secret, one, two, amount := e.secret, e.one, e.two, e.amount
	name, renamed, elsewhere := endpointName(), endpointName(), endpointName()
	configuration, follow := e.configuration, func(endpoint string) string { return e.follow(t, endpoint) }
	wrote := func(what string, since int, want ...string) { e.wrote(t, what, since, want...) }
	ours := func() []client.BudgetPolicy { return s.policiesWith(t, amount) }
	routing := fmt.Sprintf("routing_strategy = %q", trafficSplit)
	const (
		createFirst = "lifecycle {\n    create_before_destroy = true\n  }"
		warning     = "Budget policies are left without an endpoint"
	)
	cli := acctest.NewCLI(t, configuration(shape{endpoint: name, firstModel: one, lines: []string{routing}}))

	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 5 added, 0 changed, 0 destroyed.")
	wrote("the apply", 0, "secrets/create", "model-definitions/create", "model-definitions/create", "endpoints/create", "budgets/create")
	first := follow(name)
	plansNothing(t, cli)

	// A replacement in the order of Terraform: the old endpoint goes first.
	// No update takes a routing strategy away, so its removal is one.
	cli.Write(t, configuration(shape{endpoint: name, firstModel: one}))
	seen := len(sent())
	output := cli.Run(t, "apply", "-no-color", "-auto-approve")
	if forEndpoint {
		prints(t, output, "Resources: 1 added, 1 changed, 1 destroyed.", warning,
			fmt.Sprintf("The endpoint %q (%s) is deleted, and these budget policies were for it: bp-", name, first),
			"("+amount+" USD in 1 DAYS, ENDPOINT, REJECT, for "+first+")")
		wrote("the replacement", seen, "endpoints/delete", "endpoints/create", "budgets/update")
	} else {
		prints(t, output, "Resources: 1 added, 0 changed, 1 destroyed.")
		wrote("the replacement", seen, "endpoints/delete", "endpoints/create")
	}
	second := follow(name)
	if second == first {
		t.Errorf("the endpoint %q was not replaced", first)
	}

	// A model definition is renamed in place, and the endpoint is not
	// touched: it knows the model definition by its id.
	definition := s.theDefinition(t, one).ID
	cli.Write(t, configuration(shape{endpoint: name, firstModel: one + "-renamed"}))
	seen = len(sent())
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 0 added, 1 changed, 0 destroyed.")
	wrote("the rename of a model definition", seen, "model-definitions/update")
	if held := s.theEndpoint(t, name); !held.Uses(definition) || s.theDefinition(t, one+"-renamed").ID != definition {
		t.Errorf("the endpoint %+v does not route to the renamed model definition %s any more", held, definition)
	}

	// Replaced in the order of Terraform, the old model definition goes
	// first, and the server does not delete one that an endpoint uses: the
	// apply fails, with the endpoint by its name, and nothing is changed.
	attached := []string{
		"The model definition is still attached to an endpoint", fmt.Sprintf("It is attached to: %q (%s).", name, second),
		"Terraform destroys a model definition before it updates such an endpoint.",
	}
	seen = len(sent())
	prints(t, cli.Fails(t, "apply", "-no-color", "-auto-approve", "-replace=mlflow_gateway_model_definition.one"), attached...)
	wrote("the refused replacement of a model definition", seen, "model-definitions/delete")
	if s.theDefinition(t, one+"-renamed").ID != definition {
		t.Errorf("the model definition %s was replaced although the apply failed", definition)
	}

	// The same for a model definition that leaves the configuration while
	// its endpoint stays: both CLIs destroy it before they update the
	// endpoint that is to let go of it.
	cli.Write(t, configuration(shape{endpoint: name, firstModel: one + "-renamed", withoutSecond: true}))
	seen = len(sent())
	prints(t, cli.Fails(t, "apply", "-no-color", "-auto-approve"), attached...)
	wrote("the refused removal of a model definition", seen, "model-definitions/delete")
	if held := s.theEndpoint(t, name); len(s.definitionsNamed(t, two)) != 1 || len(held.Models) != 3 {
		t.Errorf("the refused removal changed something: the endpoint is %+v", held)
	}

	// The line that turns the order around comes too late when it is written
	// together with the removal: the state of the model definition that left
	// does not have it, and the state is where both CLIs read it. The error
	// says so, and what to do instead.
	cli.Write(t, configuration(shape{
		endpoint: name, firstModel: one + "-renamed", definitionLines: []string{createFirst}, withoutSecond: true,
	}))
	seen = len(sent())
	prints(t, cli.Fails(t, "apply", "-no-color", "-auto-approve"), slices.Concat(attached, []string{
		"Put the model definition back into the configuration, apply the change of the endpoint on its own",
		"only when that line was applied while the model definition was still in the configuration",
	})...)
	wrote("the removal with create_before_destroy written too late", seen, "model-definitions/delete")
	if held := s.theEndpoint(t, name); len(s.definitionsNamed(t, two)) != 1 || len(held.Models) != 3 {
		t.Errorf("the refused removal changed something: the endpoint is %+v", held)
	}

	// With create_before_destroy in the state the order is the other one, for
	// a replacement and for a removal. The new model definition is created
	// first, under another name, and the endpoint is given its id before
	// the old one is destroyed.
	cli.Write(t, configuration(shape{endpoint: name, firstModel: one, definitionLines: []string{createFirst}}))
	seen = len(sent())
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve", "-replace=mlflow_gateway_model_definition.one"),
		"Resources: 1 added, 1 changed, 1 destroyed.")
	wrote("the replacement of a model definition", seen, "model-definitions/create", "endpoints/update", "model-definitions/delete")
	replacement := s.theDefinition(t, one).ID
	held := s.theEndpoint(t, name)
	if replacement == definition || !held.Uses(replacement) || held.Uses(definition) {
		t.Errorf("the endpoint %+v does not route to the new model definition %s in the place of %s", held, replacement, definition)
	}
	// The update of the models carried the fallback configuration, which
	// the server resets otherwise.
	if held.Fallback.Strategy != sequential {
		t.Errorf("the endpoint lost its fallback configuration with the update of its models: %+v", held)
	}
	if updates := sentTo(sent()[seen:], "endpoints/update"); len(updates) != 1 || !strings.Contains(updates[0], `"fallback_config":{"strategy":"SEQUENTIAL"}`) {
		t.Errorf("the update of the models was %q, want one that carries the fallback configuration", updates)
	}

	// And the model definition that could not leave before leaves now: the
	// endpoint lets go of it first.
	cli.Write(t, configuration(shape{endpoint: name, firstModel: one, definitionLines: []string{createFirst}, withoutSecond: true}))
	seen = len(sent())
	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 0 added, 1 changed, 1 destroyed.")
	wrote("the removal of a model definition", seen, "endpoints/update", "model-definitions/delete")
	if left := s.definitionsNamed(t, two); len(left) > 0 {
		t.Errorf("the model definition that left the configuration is still on the server: %+v", left)
	}

	// The endpoint is replaced once more, in the other order, which needs
	// another name: two endpoints of one name cannot be there at the same
	// time. The policy has the new endpoint before the old one goes.
	cli.Write(t, configuration(shape{
		endpoint: renamed, firstModel: one, lines: []string{createFirst}, definitionLines: []string{createFirst}, withoutSecond: true,
	}))
	seen = len(sent())
	output = cli.Run(t, "apply", "-no-color", "-auto-approve", "-replace="+endpointAddress)
	if strings.Contains(output, "without an endpoint") {
		t.Errorf("the policy had the new endpoint before the old one was destroyed, and the apply warns all the same:\n%s", output)
	}
	if forEndpoint {
		wrote("the replacement", seen, "endpoints/create", "budgets/update", "endpoints/delete")
	} else {
		wrote("the replacement", seen, "endpoints/create", "endpoints/delete")
	}
	if third := follow(renamed); third == second {
		t.Errorf("the endpoint %q was not replaced", second)
	}
	if left := s.endpointsNamed(t, name); len(left) > 0 {
		t.Errorf("the replaced endpoint is still on the server: %+v", left)
	}

	// An endpoint of another configuration routes to the model definition,
	// which that configuration finds by its name. The destroy of this one
	// then fails for the model definition and names that endpoint.
	other := acctest.NewCLI(t, s.provider+s.dataBlock(definitionType, "shared", fmt.Sprintf("name = %q", one))+
		block(endpointType, "other", s.lines(elsewhere,
			"models = [{ model_definition_id = data."+definitionType+".shared.id, linkage_type = \"PRIMARY\" }]")...))
	prints(t, other.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 1 added, 0 changed, 0 destroyed.")
	output = cli.Fails(t, "destroy", "-no-color", "-auto-approve")
	prints(t, output, "The model definition is still attached to an endpoint",
		fmt.Sprintf("It is attached to: %q (%s).", elsewhere, s.theEndpoint(t, elsewhere).ID))
	if s.theDefinition(t, one).ID != replacement || len(s.secretsNamed(t, secret)) != 1 {
		t.Errorf("the refused destroy changed the model definition or its secret")
	}
	prints(t, other.Run(t, "destroy", "-no-color", "-auto-approve"), "Resources: 1 destroyed.")

	// The rest goes in one run: what the refused destroy left, the model
	// definition before its secret.
	seen = len(sent())
	output = cli.Run(t, "destroy", "-no-color", "-auto-approve")
	prints(t, output, "Resources: 2 destroyed.")
	if strings.Contains(output, "without an endpoint") || strings.Contains(output, "without a secret") {
		t.Errorf("the destroy warns although nothing was left without what it needs:\n%s", output)
	}
	wrote("the destroy", seen, "model-definitions/delete", "secrets/delete")
	if left := len(s.secretsNamed(t, secret)) + len(s.definitionsNamed(t, one)) + len(s.endpointsNamed(t, renamed)); left > 0 ||
		len(ours()) > 0 {
		t.Errorf("the destroys left %d objects of the gateway and the policies %+v on the server", left, ours())
	}
	for _, endpoint := range []string{name, renamed, elsewhere} {
		if _, err := s.server().GetExperimentByName(t.Context(), "gateway/"+endpoint); !client.IsNotFound(err) {
			t.Errorf("the server made an experiment for the endpoint %q, or could not say: %v", endpoint, err)
		}
	}
}

// The proof that a mask cannot give: the server calls a model with the
// value of the configuration. The secret names the receiver of the test
// servers as the address of its provider of models, and an endpoint that
// routes to it is called through the server, which sends the request there
// with the value as its credentials.
//
// After a create the receiver sees the value of the configuration, after a
// change of the value and its version the new one, and after a change of
// the value alone the old one. The endpoint is renamed with each step,
// because the server keeps what an endpoint is called with, the value
// included, under the name of the endpoint for a minute.
func TestAccGatewaySecretResource_reachesTheModel(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	inbox := acctest.NewInbox(t)
	secret, definition := acctest.RandomName("secret"), acctest.RandomName("model")
	names := []string{endpointName(), endpointName(), endpointName()}
	values := []string{acctest.RandomName("first"), acctest.RandomName("second"), acctest.RandomName("third")}
	configuration := func(endpoint, value string, version int) string {
		return s.secret(secret, map[string]string{"api_key": value}, version, `llm_provider = "openai"`,
			written("auth_config", map[string]string{"api_base": inbox.URL})) +
			s.definitionBlock("one", definition, secretOfThis, "openai", "a-model-of-the-test") +
			s.endpointBlock(endpoint, []routed{{of: "one", linkage: primary}})
	}
	// calledWith makes the server call the model behind an endpoint and
	// checks the credentials of that one call. Nothing of a value is in
	// what it reports.
	calledWith := func(endpoint string, held int) func(*terraform.State) error {
		return func(*terraform.State) error {
			calls := inbox.At("/chat/completions")
			before, err := calls.Deliveries(t.Context())
			if err != nil {
				return err
			}
			answered, err := s.server().InvokeGatewayEndpoint(t.Context(), endpoint)
			if err != nil || answered != "receiver" {
				return fmt.Errorf("the call of the endpoint %q is answered by %q, %w; want the receiver of the test servers", endpoint, answered, err)
			}
			after, err := calls.Deliveries(t.Context())
			if err != nil {
				return err
			}
			if len(after) != len(before)+1 {
				return fmt.Errorf("the receiver got %d calls from one call of the endpoint %q", len(after)-len(before), endpoint)
			}
			for index, value := range values {
				if with := after[len(after)-1].CalledWithKey(value); with != (index == held) {
					return fmt.Errorf("the server called the model with value %d of the test: %t; it holds value %d", index+1, with, held+1)
				}
			}
			return nil
		}
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps: []resource.TestStep{
			{Config: configuration(names[0], values[0], 1), Check: calledWith(names[0], 0)},
			{Config: configuration(names[1], values[1], 2), Check: calledWith(names[1], 1)},
			{
				// The value alone changed: nothing is sent, and the server
				// goes on calling with the one it has.
				Config: configuration(names[2], values[2], 2),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionNoop),
				}),
				Check: all(calledWith(names[2], 1), gatewayInNoFile(t, secret, map[string]string{"api_key": values[0]},
					map[string]string{"api_key": values[1]}, map[string]string{"api_key": values[2]})),
			},
		},
	})
}

// What cannot be an endpoint is said in a sentence, whoever refuses it: the
// provider when the configuration is validated or planned, or the server,
// whose answer about a model definition or an experiment it does not have
// is turned into what it is about.
func TestAccGatewayEndpointResource_refused(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	value := map[string]string{"api_key": "a-value-of-the-test"}
	secret := s.createSecret(t, s.server(), client.GatewaySecretSettings{Name: acctest.RandomName("secret")}, value)
	definition := s.createDefinition(t, s.server(), client.GatewayModelDefinitionSettings{
		Name: acctest.RandomName("model"), SecretID: secret.ID, Provider: "openai", ModelName: "m",
	})
	const nobody = "d-00000000000000000000000000000000"
	one := []routed{{id: definition.ID, linkage: primary}}
	tests := []struct {
		name string
		// called is the name of the endpoint; a random one when empty.
		called    string
		routes    []routed
		lines     []string
		wantError string
	}{
		{
			name: "a name with a character the server does not take", called: "with space", routes: one,
			wantError: "only the letters a to z and A to Z, digits, periods (.), underscores (_) and dashes (-)",
		},
		{name: "a name with a letter of another script", called: "endpünkt", routes: one, wantError: "Invalid endpoint name"},
		{
			name: "a model definition twice with one linkage type", routes: []routed{
				{id: definition.ID, linkage: primary, weight: "0.5"}, {id: definition.ID, linkage: primary, weight: "0.5"},
			},
			wantError: "The elements 0 and 1 both name " + definition.ID + " as PRIMARY.",
		},
		{
			name: "a linkage type the server does not have", routes: []routed{{id: definition.ID, linkage: "SHADOW"}},
			wantError: `value must be one of: ["PRIMARY" "FALLBACK"]`,
		},
		{
			name: "a routing strategy the release does not have", routes: one, lines: []string{`routing_strategy = "ROUND_ROBIN"`},
			wantError: fmt.Sprintf("MLflow %s, which the server runs, does not have the routing strategy ROUND_ROBIN. It has: "+
				"REQUEST_BASED_TRAFFIC_SPLIT.", target.Declared.Version),
		},
		{
			name: "a fallback strategy the release does not have", routes: one, lines: []string{`fallback = { strategy = "RANDOM" }`},
			wantError: "does not have the fallback strategy RANDOM. It has: SEQUENTIAL.",
		},
		{
			name: "a model definition the server does not have", routes: []routed{{id: nobody, linkage: primary}},
			wantError: "That is about model_definition_id of models, and not about the endpoint",
		},
		{
			name: "an experiment the server does not have", routes: one, lines: []string{`experiment_id = "987654321"`},
			wantError: `The server has no experiment with the id "987654321", which is what experiment_id names.`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			name := tc.called
			if name == "" {
				name = endpointName()
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:      s.provider + s.endpointBlock(name, tc.routes, tc.lines...),
					ExpectError: acctest.ErrorPatternWithoutSQL(tc.wantError),
				}},
			})
			if left := s.endpointsNamed(t, name); len(left) > 0 {
				t.Errorf("the endpoint was created all the same: %+v", left)
			}
			if _, err := s.server().GetExperimentByName(t.Context(), "gateway/"+name); !client.IsNotFound(err) {
				t.Errorf("the refused endpoint left an experiment behind, or the server could not say: %v", err)
			}
		})
	}
	// What the validator of the name refuses, the server refuses too.
	t.Run("the server refuses the name the provider refuses", func(t *testing.T) {
		t.Parallel()
		_, err := s.server().CreateGatewayEndpoint(t.Context(), client.GatewayEndpointSettings{
			Name: "with space", Models: []client.GatewayEndpointModel{{ModelDefinitionID: definition.ID, LinkageType: client.GatewayPrimary, Weight: 1}},
		})
		if !client.IsInvalidParameter(err) {
			t.Errorf("the server answers a name with a space with %v, want it refused as invalid", err)
		}
	})

	// A rename onto a name that is taken, which the server says in the
	// words of its database.
	t.Run("a rename onto a name that is taken", func(t *testing.T) {
		t.Parallel()
		name := endpointName()
		holder := s.createEndpoint(t, s.server(), endpointName(), definition.ID)
		configuration := func(called string) string { return s.provider + s.endpointBlock(called, one) }
		want := heldEndpoint{name: name, models: one}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{Config: configuration(name), ConfigStateChecks: []statecheck.StateCheck{s.endpointIs(endpointAddress, want)}},
				{
					Config: configuration(holder.Name),
					ExpectError: inAnyOrder(
						acctest.ErrorPattern("The name is in use").String(),
						acctest.ErrorPattern(fmt.Sprintf("that name belongs to another endpoint, with the id %s.", holder.ID)).String(),
						acctest.ErrorPattern("Nothing was changed, and the Terraform state keeps the old name.").String(),
					),
				},
				{
					Config:            configuration(name),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.endpointIs(endpointAddress, want)},
				},
			},
		})
	})
}

// The limits that only a database with columns of a fixed width enforces,
// on PostgreSQL: the longest name of an endpoint, the longest key and value
// of a tag and the longest target of a budget policy that the provider lets
// through are stored, and one character more of each is refused by the
// server. A name and a target that are one longer are also what the provider
// refuses before it asks, so its limits are the ones of the server and not
// larger ones. The models come back from this database in an order of its own,
// and the state has them in the order of the configuration all the same.
func TestAccGatewayEndpointResource_limits(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{
		acctest.AuthWSPG: {{name: "default-workspace", server: acctest.AuthWSPG}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		start := acctest.RandomName("endpoint")
		name := start + strings.Repeat("n", 255-len(start))
		key, text := strings.Repeat("k", 250), strings.Repeat("ü", 5000)
		secret := acctest.RandomName("secret")
		value := map[string]string{"api_key": acctest.RandomName("key")}
		// Six model definitions, named so that the order of their ids is not
		// the order of the configuration.
		labels := []string{"f", "e", "d", "c", "b", "a"}
		var definitions string
		routes := make([]routed, 0, len(labels))
		for _, label := range labels {
			definitions += s.definitionBlock(label, acctest.RandomName("model-"+label), secretOfThis, "openai", "m")
			routes = append(routes, routed{of: label, linkage: primary, weight: "0.5"})
		}
		// A policy for a user, where the release of the lane has that scope:
		// its target is the one text of a policy that has a column.
		target := strings.Repeat("ü", 255)
		policy, holds := "", []statecheck.StateCheck{
			s.endpointIs(endpointAddress, heldEndpoint{name: name, models: routes, tags: map[string]string{key: text}}),
		}
		forUser, _ := s.hasScope(capability.GatewayBudgetUserScope)
		if forUser {
			policy = s.budgetBlock("this", budgetLines("1", "DAYS", 1, client.BudgetUser, client.BudgetAlert, fmt.Sprintf("target_value = %q", target))...)
			holds = append(holds, s.budgetIs(budgetAddress, heldBudget{
				amount: "1", unit: "DAYS", value: 1, scope: client.BudgetUser, target: target, action: client.BudgetAlert,
			}))
		}
		configuration := func(routes []routed) string {
			return s.secret(secret, value, 1) + definitions + policy +
				s.endpointBlock(name, routes, written("tags", map[string]string{key: text}))
		}
		backwards := slices.Clone(routes)
		slices.Reverse(backwards)
		// One character more than the server stores, in the name and, where
		// the lane has a policy for a user, in its target.
		tooLong := s.secret(secret, value, 1) + definitions +
			s.endpointBlock(name+"n", routes, written("tags", map[string]string{key: text}))
		refusals := []string{acctest.ErrorPattern("must have 1 to 255 characters").String()}
		if forUser {
			tooLong += s.budgetBlock("this", budgetLines("1", "DAYS", 1, client.BudgetUser, client.BudgetAlert, fmt.Sprintf("target_value = %q", target+"ü"))...)
			refusals = append(refusals, acctest.ErrorPattern("UTF-8 character count must be at most 255").String())
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{
					// Refused when the configuration is validated. The check of
					// the next step shows that the server refuses the same.
					Config: tooLong, ExpectError: inAnyOrder(refusals...),
				},
				{
					Config:            configuration(routes),
					ConfigStateChecks: holds,
					Check: func(state *terraform.State) error {
						if left := s.endpointsNamed(t, name+"n"); len(left) > 0 {
							return fmt.Errorf("the endpoint whose name the provider refused is on the server: %+v", left)
						}
						id := state.RootModule().Resources[endpointAddress].Primary.ID
						definition := state.RootModule().Resources[definitionType+".a"].Primary.ID
						model := []client.GatewayEndpointModel{{ModelDefinitionID: definition, LinkageType: client.GatewayPrimary, Weight: 1}}
						if created, err := s.server().CreateGatewayEndpoint(t.Context(), client.GatewayEndpointSettings{
							Name: name + "n", Models: model,
						}); !client.IsBadRequest(err) {
							return fmt.Errorf("a name that is one longer is answered with %+v, %w; want the refusal of the database", created, err)
						}
						for what, tag := range map[string][2]string{"key": {key + "k", "v"}, "value": {"long", text + "ü"}} {
							if err := s.server().SetGatewayEndpointTag(t.Context(), id, tag[0], tag[1]); !client.IsBadRequest(err) {
								return fmt.Errorf("a tag whose %s is one longer is answered with %w; want the refusal of the database", what, err)
							}
						}
						if !forUser {
							return nil
						}
						if created, err := s.server().CreateBudgetPolicy(t.Context(), client.BudgetPolicySettings{
							Unit: client.BudgetUSD, Amount: 1, Duration: client.BudgetDuration{Unit: "DAYS", Value: 1},
							TargetScope: client.BudgetUser, TargetValue: target + "ü", Action: client.BudgetAlert,
						}); !client.IsBadRequest(err) {
							return fmt.Errorf("a target that is one longer is answered with %+v, %w; want the refusal of the database", created, err)
						}
						return nil
					},
				},
				{
					// The server answers in its own order every time, and the
					// plan stays empty.
					RefreshState:      true,
					RefreshPlanChecks: resource.RefreshPlanChecks{PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				},
				{
					// The same models, written the other way round: the order
					// of the list means nothing, and nothing is planned. The
					// state keeps the order it had.
					Config:            configuration(backwards),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: holds,
				},
				{
					// An import takes the models in the order of the server,
					// which is not the one of the configuration here, and the
					// plan that imports has nothing to do all the same.
					ResourceName:      endpointAddress,
					ImportState:       true,
					ImportStateKind:   resource.ImportBlockWithID,
					ImportStateIdFunc: s.gatewayImportID(endpointAddress),
				},
			},
		})
	})
}

// knownChoices is the sentence of a description that lists what the tested
// releases have for a setting, and choiceSpan a name in it.
var (
	knownChoices = regexp.MustCompile("The tested MLflow releases know (`[A-Z_]+`(, )?)+")
	choiceSpan   = regexp.MustCompile("`([A-Z][A-Z_]*)`")
)

// documentedChoices returns the names the docs give to choose from for a
// setting that is a choice: those of the sentence about the tested
// releases, and where a description has no such sentence, as the one of
// the scopes, every name it writes.
func documentedChoices(t *testing.T, typeName, attribute string, nested ...string) []string {
	t.Helper()
	text := describedAs(t, typeName, attribute, nested...)
	if sentence := knownChoices.FindString(text); sentence != "" {
		text = sentence
	}
	matches := choiceSpan.FindAllStringSubmatch(text, -1)
	names := make([]string, len(matches))
	for i, match := range matches {
		names[i] = match[1]
	}
	return names
}

// The settings of the gateway that are a choice. Every name the docs list
// is one that the server of this release takes; and what the provider
// refuses for such a server on its own, the server does not take either. It
// refuses a create of a budget policy with a name it does not know, answers
// an update with a success that changes nothing, and drops a strategy from
// an endpoint without a word.
func TestAccGatewayEndpoints_choices(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	server := s.server()
	const unit, routing, strategy = "USD", "REQUEST_BASED_TRAFFIC_SPLIT", "SEQUENTIAL"
	durations, actions := []string{"MINUTES", "HOURS", "DAYS", "WEEKS", "MONTHS"}, []string{"ALERT", "REJECT"}
	scopes := []string{"GLOBAL", "WORKSPACE", "ENDPOINT", "USER"}
	// The lists above are what the server is asked to take. Held to the
	// docs, they find a name too many there as well as one too few.
	for _, listed := range []struct {
		what         string
		docs, proven []string
	}{
		{"the units of a budget", documentedChoices(t, budgetType, "budget_unit"), []string{unit}},
		{"the units of a duration", documentedChoices(t, budgetType, "duration_unit"), durations},
		{"the actions", documentedChoices(t, budgetType, "budget_action"), actions},
		{"the scopes", documentedChoices(t, budgetType, "target_scope"), scopes},
		{"the routing strategies", documentedChoices(t, endpointType, "routing_strategy"), []string{routing}},
		{"the fallback strategies", documentedChoices(t, endpointType, "fallback", "strategy"), []string{strategy}},
	} {
		if !slices.Equal(listed.docs, listed.proven) {
			t.Errorf("the docs list %s\n  %v\nand this test proves\n  %v", listed.what, listed.docs, listed.proven)
		}
	}

	secret := s.createSecret(t, server, client.GatewaySecretSettings{Name: acctest.RandomName("secret")},
		map[string]string{"api_key": "a-value-of-the-test"})
	definition := s.createDefinition(t, server, client.GatewayModelDefinitionSettings{
		Name: acctest.RandomName("model"), SecretID: secret.ID, Provider: "openai", ModelName: "m",
	})
	cleanup := context.WithoutCancel(t.Context())
	// made creates an endpoint with two strategies and returns what the
	// server answered, which is what it stored.
	made := func(routingStrategy, fallbackStrategy string) client.GatewayEndpoint {
		t.Helper()
		created, err := server.CreateGatewayEndpoint(t.Context(), client.GatewayEndpointSettings{
			Name:            endpointName(),
			Models:          []client.GatewayEndpointModel{{ModelDefinitionID: definition.ID, LinkageType: client.GatewayPrimary, Weight: 1}},
			RoutingStrategy: routingStrategy, Fallback: &client.GatewayFallbackConfig{Strategy: fallbackStrategy},
		})
		do(t, "create an endpoint behind Terraform's back", err)
		t.Cleanup(func() {
			if err := server.DeleteGatewayEndpoint(cleanup, created.ID); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete the endpoint %q: %v", created.ID, err)
			}
		})
		return created
	}
	known := made(routing, strategy)
	if known.RoutingStrategy != routing || known.Fallback.Strategy != strategy {
		t.Errorf("the server holds %+v, want the strategies %s and %s that the docs list", known, routing, strategy)
	}
	if dropped := made("ROUND_ROBIN", "RANDOM"); dropped.RoutingStrategy != "" || dropped.Fallback.Strategy != "" {
		t.Errorf("the server holds %+v for strategies it does not know, want it to have dropped both", dropped)
	}
	do(t, "update an endpoint with a routing strategy the server does not know",
		server.UpdateGatewayEndpoint(t.Context(), known.ID, client.GatewayEndpointChange{RoutingStrategy: new("ROUND_ROBIN")}))
	if after, err := server.GetGatewayEndpoint(t.Context(), known.ID); err != nil || after.RoutingStrategy != routing {
		t.Errorf("after an update with a routing strategy it does not know the server holds %+v, %v; want it as it was", after, err)
	}

	// The policies of this test, by an amount that no other test has.
	amountText := randomAmount()
	amount, err := strconv.ParseFloat(amountText, 64)
	do(t, "read the amount of the test", err)
	var taken int
	policy := func(what string, change func(*client.BudgetPolicySettings)) (client.BudgetPolicySettings, client.BudgetPolicy, error) {
		settings := client.BudgetPolicySettings{
			Unit: unit, Amount: amount, Duration: client.BudgetDuration{Unit: "DAYS", Value: 1},
			TargetScope: client.BudgetGlobal, Action: client.BudgetAlert,
		}
		change(&settings)
		created, err := server.CreateBudgetPolicy(t.Context(), settings)
		if err == nil {
			taken++
			t.Cleanup(func() {
				if err := server.DeleteBudgetPolicy(cleanup, created.ID); err != nil && !client.IsNotFound(err) {
					t.Errorf("delete the budget policy %q (%s): %v", created.ID, what, err)
				}
			})
		}
		return settings, created, err
	}
	takes := func(what string, change func(*client.BudgetPolicySettings)) client.BudgetPolicy {
		t.Helper()
		settings, created, err := policy(what, change)
		if err != nil || created.BudgetPolicySettings != settings {
			t.Errorf("%s: the server answers with %+v, %v; want a policy with the settings %+v", what, created, err, settings)
		}
		return created
	}
	refuses := func(what string, change func(*client.BudgetPolicySettings)) {
		t.Helper()
		if _, created, err := policy(what, change); !client.IsInvalidParameter(err) {
			t.Errorf("%s: the server answers with %+v, %v; want it refused as a value it does not take", what, created, err)
		}
	}
	// The scopes of the list that this server takes, and those it refuses: a
	// policy for an endpoint needs a release that has it, and one for a user
	// the basic-auth app, which this server does not run:
	// TestAccGatewayBudgetPolicyResource_scopes has that scope on one that
	// does.
	scoped := func(scope string) func(*client.BudgetPolicySettings) {
		return func(settings *client.BudgetPolicySettings) {
			settings.TargetScope = scope
			switch scope {
			case client.BudgetEndpoint:
				settings.TargetValue = known.ID
			case client.BudgetUser:
				settings.TargetValue = "somebody"
			}
		}
	}
	forEndpoint, _ := s.hasScope(capability.GatewayBudgetEndpointScope)
	var taking []string
	for _, scope := range scopes {
		switch {
		case scope == client.BudgetUser:
			refuses("the scope "+scope+" without the basic-auth app", scoped(scope))
		case scope == client.BudgetEndpoint && !forEndpoint:
			refuses("the scope "+scope+" on a release without it", scoped(scope))
		default:
			taking = append(taking, scope)
		}
	}
	// Each policy takes the next unit, the next action and the next scope, so
	// that a few requests have every one of them: a server with one worker
	// answers the tests beside this one in between.
	var first client.BudgetPolicy
	for i := range max(len(durations), len(actions), len(taking)) {
		duration, action, scope := durations[i%len(durations)], actions[i%len(actions)], taking[i%len(taking)]
		first = takes(fmt.Sprintf("the unit %s, the action %s and the scope %s", duration, action, scope),
			func(settings *client.BudgetPolicySettings) {
				settings.Duration.Unit, settings.Action = duration, action
				scoped(scope)(settings)
			})
	}
	refuses("a unit of a budget the provider refuses", func(settings *client.BudgetPolicySettings) { settings.Unit = "EUR" })
	refuses("a unit of a duration the provider refuses", func(settings *client.BudgetPolicySettings) { settings.Duration.Unit = "YEARS" })
	refuses("an action the provider refuses", func(settings *client.BudgetPolicySettings) { settings.Action = "THROTTLE" })
	refuses("a scope the provider refuses", func(settings *client.BudgetPolicySettings) { settings.TargetScope = "TEAM" })
	// An update with such a name is a success, and nothing is changed.
	do(t, "update a budget policy with names the server does not know", server.UpdateBudgetPolicy(t.Context(), first.ID,
		client.BudgetPolicyChange{Action: new("THROTTLE"), TargetScope: new("TEAM")}))
	if after, err := server.GetBudgetPolicy(t.Context(), first.ID); err != nil || after != first {
		t.Errorf("after an update with names it does not know the server holds %+v, %v; want the policy as it was: %+v", after, err, first)
	}
	if held := s.policiesWith(t, amountText); len(held) != taken {
		t.Errorf("the server holds %d policies of this test, want the %d it took: %+v", len(held), taken, held)
	}
}

// The example of the docs has to work as it is printed there.
func TestAccGatewayEndpointResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_gateway_endpoint/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	// In a workspace of its own: the examples of the other resources have a
	// secret and a model definition of the same names.
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	key := "an-api-key-of-the-example"
	provider := acctest.ProviderBlock{
		TrackingURI: s.target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: s.workspace,
	}.String()

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps: []resource.TestStep{{
			Config:          provider + string(example),
			ConfigVariables: config.Variables{"openai_api_key": config.StringVariable(key)},
			ConfigStateChecks: []statecheck.StateCheck{
				s.endpointIs("mlflow_gateway_endpoint.chat", heldEndpoint{
					name: "chat", routing: trafficSplit, strategy: sequential, attempts: 1, tracking: true,
					experimentOf: "mlflow_experiment.chat_usage", tags: map[string]string{"team": "platform"},
					models: []routed{
						{of: "gpt_4o_mini", linkage: primary, weight: "0.7"}, {of: "gpt_4o", linkage: primary, weight: "0.3"},
						{of: "gpt_4_1_mini", linkage: fallback, order: "1"},
					},
				}),
			},
			Check: s.noExperimentOfTheServer(t, "chat"),
		}},
	})
}
