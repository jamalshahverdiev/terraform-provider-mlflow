package provider_test

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

const (
	otherSecretAddress = "mlflow_gateway_secret.other"
	// secretOfThis and secretOfOther are the expressions by which a model
	// definition of a test takes the id of a secret of its configuration.
	secretOfThis  = "mlflow_gateway_secret.this.id"
	secretOfOther = "mlflow_gateway_secret.other.id"
)

// A secret and a model definition that uses it, from the first apply to the
// last: created in one apply under names the server validates
// nothing of, an empty plan after apply and after a refresh, the import of
// each, an update in place of everything that can change in either, the
// destroy of both in one run, and both created again under the same names.
func TestAccGatewayResources_basic(t *testing.T) {
	t.Parallel()
	// Every place but one. As the administrator in a workspace of the test's
	// own, which is the place that asks the most of the provider and the
	// least of the server, run the other tests of both resources.
	places := allPlaces()
	places[acctest.AuthWS] = append(places[acctest.AuthWS][:1], asMember()[acctest.AuthWS]...)
	inPlaces(t, places, func(t *testing.T, s site) {
		secret, name, renamed := oddName("secret"), oddName("model"), oddName("model")
		one := map[string]string{"api_key": acctest.RandomName("one")}
		two := map[string]string{"api_key": acctest.RandomName("two"), "organization": acctest.RandomName("org")}
		settings := map[string]string{"auth_mode": "access_keys", "aws_region_name": "eu-central-1"}
		others := map[string]string{"aws_region_name": "us-east-1", "empty": ""}
		const oddProvider, oddModel = "open ai/ü", "gpt 4o/mini:ü 日本"
		other := s.secretBlock("other", acctest.RandomName("secret"), one, 1)
		first := s.secret(secret, one, 1, fmt.Sprintf("llm_provider = %q", oddProvider), written("auth_config", settings)) +
			other + s.definitionBlock("this", name, secretOfThis, oddProvider, oddModel)
		changed := s.secret(secret, two, 2, fmt.Sprintf("llm_provider = %q", oddProvider), written("auth_config", others)) +
			other + s.definitionBlock("this", renamed, secretOfOther, "azure", "gpt-4o")
		again := s.secret(secret, one, 1) + other + s.definitionBlock("this", name, secretOfThis, oddProvider, oddModel)
		sameSecret, anotherSecret := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		sameDefinition, anotherDefinition := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		created := preApply([]plancheck.PlanCheck{
			plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionCreate),
			plancheck.ExpectResourceAction(definitionAddress, plancheck.ResourceActionCreate),
		})

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{
					Config:           first,
					ConfigPlanChecks: created,
					ConfigStateChecks: []statecheck.StateCheck{
						s.secretIs(secretAddress, heldSecret{name: secret, provider: oddProvider, value: one, authConfig: settings, version: 1}),
						s.definitionIs(definitionAddress, heldDefinition{
							name: name, provider: oddProvider, model: oddModel, secretOf: secretAddress,
						}),
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
						anotherSecret.AddStateValue(secretAddress, gatewayIDPath),
						sameDefinition.AddStateValue(definitionAddress, gatewayIDPath),
						anotherDefinition.AddStateValue(definitionAddress, gatewayIDPath),
					},
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					// The server does not return the value, so the import
					// cannot know its version. What a plan makes of that is
					// TestAccGatewaySecretResource_afterImport.
					ResourceName:            secretAddress,
					ImportState:             true,
					ImportStateVerify:       true,
					ImportStateVerifyIgnore: []string{"secret_value_wo_version"},
					ImportStateIdFunc:       s.gatewayImportID(secretAddress),
				},
				{
					ResourceName:      definitionAddress,
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateIdFunc: s.gatewayImportID(definitionAddress),
				},
				{
					// The same import as a block of the configuration: the
					// plan that imports has nothing else to do.
					ResourceName:      definitionAddress,
					ImportState:       true,
					ImportStateKind:   resource.ImportBlockWithID,
					ImportStateIdFunc: s.gatewayImportID(definitionAddress),
				},
				{
					// Everything that can change, at once: the value and the
					// auth_config of the secret, and all four arguments of the
					// model definition.
					Config: changed,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(secretAddress, gatewayIDPath, knownvalue.NotNull()),
						plancheck.ExpectResourceAction(definitionAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(definitionAddress, gatewayIDPath, knownvalue.NotNull()),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.secretIs(secretAddress, heldSecret{name: secret, provider: oddProvider, value: two, authConfig: others, version: 2}),
						s.definitionIs(definitionAddress, heldDefinition{
							name: renamed, provider: "azure", model: "gpt-4o", secretOf: otherSecretAddress,
						}),
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
						sameDefinition.AddStateValue(definitionAddress, gatewayIDPath),
					},
				},
				{
					Config:  changed,
					Destroy: true,
					Check: func(*terraform.State) error {
						if secrets, definitions := s.secretsNamed(t, secret), s.definitionsNamed(t, renamed); len(secrets)+len(definitions) > 0 {
							return fmt.Errorf("what was destroyed is still on the server: %+v and %+v", secrets, definitions)
						}
						return nil
					},
				},
				{
					// Created again under names that are free: other objects,
					// and the secret without a provider and an auth_config.
					Config:           again,
					ConfigPlanChecks: created,
					ConfigStateChecks: []statecheck.StateCheck{
						s.secretIs(secretAddress, heldSecret{name: secret, value: one, version: 1}),
						s.definitionIs(definitionAddress, heldDefinition{
							name: name, provider: oddProvider, model: oddModel, secretOf: secretAddress,
						}),
						anotherSecret.AddStateValue(secretAddress, gatewayIDPath),
						anotherDefinition.AddStateValue(definitionAddress, gatewayIDPath),
					},
				},
			},
		})
	})
}

// Nothing of the gateway can move: a change of its workspace replaces a
// secret, a model definition, an endpoint and a budget policy, on every
// server that has workspaces. The same happens when none of them names a
// workspace and the provider is pointed at another one: they are not looked
// for over there, found missing and created a second time.
func TestAccGatewayResources_replace(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(map[acctest.Server][]place{acctest.AuthWS: allPlaces()[acctest.AuthWS]}), func(t *testing.T, s site) {
		secret, name, endpoint := acctest.RandomName("secret"), acctest.RandomName("model"), endpointName()
		value := map[string]string{"api_key": acctest.RandomName("key")}
		amount := randomAmount()
		route := []routed{{of: "this", linkage: primary}}
		another := s.target.Workspace(t)
		blocks := func(lines ...string) string {
			return block(secretType, "this", append([]string{
				fmt.Sprintf("name = %q", secret), written("secret_value_wo", value), "secret_value_wo_version = 1",
			}, lines...)...) + block(definitionType, "this", append([]string{
				fmt.Sprintf("name = %q", name), "secret_id = " + secretOfThis, `llm_provider = "openai"`,
				`model_name = "gpt-4o-mini"`,
			}, lines...)...) + block(endpointType, "this", append([]string{
				fmt.Sprintf("name = %q", endpoint), models(route...),
			}, lines...)...) + block(budgetType, "this", append(
				budgetLines(amount, "DAYS", 1, client.BudgetWorkspace, client.BudgetAlert), lines...)...)
		}
		in := func(workspace string) string {
			return s.provider + blocks(fmt.Sprintf("workspace = %q", workspace))
		}
		providerIn := acctest.ProviderBlock{
			TrackingURI: s.target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: s.workspace,
		}.String()
		replaced := preApply([]plancheck.PlanCheck{
			plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionReplace),
			plancheck.ExpectResourceAction(definitionAddress, plancheck.ResourceActionReplace),
			plancheck.ExpectResourceAction(endpointAddress, plancheck.ResourceActionReplace),
			plancheck.ExpectResourceAction(budgetAddress, plancheck.ResourceActionReplace),
		})
		holds := func(workspace string) []statecheck.StateCheck {
			return []statecheck.StateCheck{
				s.secretIs(secretAddress, heldSecret{name: secret, value: value, version: 1, workspace: workspace}),
				s.definitionIs(definitionAddress, heldDefinition{
					name: name, provider: "openai", model: "gpt-4o-mini", secretOf: secretAddress, workspace: workspace,
				}),
				s.endpointIs(endpointAddress, heldEndpoint{name: endpoint, models: route, workspace: workspace}),
				s.budgetIs(budgetAddress, heldBudget{
					amount: amount, unit: "DAYS", value: 1, scope: client.BudgetWorkspace, action: client.BudgetAlert, workspace: workspace,
				}),
			}
		}
		goneFrom := func(workspace string) func(*terraform.State) error {
			return func(*terraform.State) error {
				from := s
				from.workspace = workspace
				secrets, definitions, endpoints := from.secretsNamed(t, secret), from.definitionsNamed(t, name), from.endpointsNamed(t, endpoint)
				if policies := from.policiesWith(t, amount); len(secrets)+len(definitions)+len(endpoints)+len(policies) > 0 {
					return fmt.Errorf("the workspace %q they were moved from still has %+v, %+v, %+v and %+v",
						workspace, secrets, definitions, endpoints, policies)
				}
				return nil
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{Config: in(s.workspace), ConfigStateChecks: holds(s.workspace)},
				{
					Config: in(another), ConfigPlanChecks: replaced, ConfigStateChecks: holds(another),
					Check: goneFrom(s.workspace),
				},
				{
					// The policy is in a workspace that the provider is not
					// configured for. Its import ID has the workspace in front:
					// looked for by the id alone, it would not be found.
					ResourceName: budgetAddress, ImportState: true, ImportStateVerify: true,
					ImportStateIdFunc: func(state *terraform.State) (string, error) {
						return another + "/" + state.RootModule().Resources[budgetAddress].Primary.Attributes["id"], nil
					},
				},
				{
					Config: providerIn + blocks(), ConfigPlanChecks: replaced, ConfigStateChecks: holds(s.workspace),
					Check: goneFrom(another),
				},
			},
		})
	})
}

// What somebody changes behind Terraform's back shows in the plan and is
// undone by the apply, as far as the server lets anybody see it. The
// auth_config of a secret does, and each of the four arguments of a model
// definition. Of a value that was replaced the keys show, in the state, and
// nothing plans a change for them: only another version sends the value of
// the configuration again. A secret that was deleted leaves its model
// definition without one, which is such a change too: the plan creates the
// secret again and gives its id to the model definition. And a model
// definition that was deleted is created again.
func TestAccGatewayResources_drift(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(allPlaces()), func(t *testing.T, s site) {
		secret, name := acctest.RandomName("secret"), acctest.RandomName("model")
		value := map[string]string{"api_key": acctest.RandomName("ours")}
		theirs := map[string]string{"token": acctest.RandomName("theirs")}
		settings := map[string]string{"aws_region_name": "eu-central-1"}
		configuration := func(version int) string {
			return s.secret(secret, value, version, written("auth_config", settings)) +
				s.definitionBlock("this", name, secretOfThis, "openai", "gpt-4o-mini")
		}
		held := func(value map[string]string, version int) statecheck.StateCheck {
			return s.secretIs(secretAddress, heldSecret{name: secret, value: value, authConfig: settings, version: version})
		}
		definition := s.definitionIs(definitionAddress, heldDefinition{
			name: name, provider: "openai", model: "gpt-4o-mini", secretOf: secretAddress,
		})
		other := s.createSecret(t, s.asOwner(), client.GatewaySecretSettings{Name: acctest.RandomName("secret")}, value)
		sameSecret, anotherSecret := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		sameDefinition, anotherDefinition := statecheck.CompareValue(compare.ValuesSame()), statecheck.CompareValue(compare.ValuesDiffer())
		both := func(forSecret, forDefinition plancheck.ResourceActionType) resource.ConfigPlanChecks {
			return preApply([]plancheck.PlanCheck{
				plancheck.ExpectResourceAction(secretAddress, forSecret),
				plancheck.ExpectResourceAction(definitionAddress, forDefinition),
			})
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{
					Config: configuration(1),
					ConfigStateChecks: []statecheck.StateCheck{
						held(value, 1), definition,
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
						sameDefinition.AddStateValue(definitionAddress, gatewayIDPath),
						anotherDefinition.AddStateValue(definitionAddress, gatewayIDPath),
					},
				},
				{
					// Everything changed. The apply undoes what a plan can see:
					// the auth_config, and the model definition. The value
					// stays the one somebody set, and its key is in the state,
					// where it differs from the key of the configuration: the
					// plan that the framework makes after the apply is empty
					// all the same, or the step would fail.
					PreConfig: func() {
						do(t, "change the secret", s.server().UpdateGatewaySecret(t.Context(), s.theSecret(t, secret).ID,
							client.GatewaySecretChange{Value: theirs, AuthConfig: map[string]string{"aws_region_name": "us-east-1", "more": "x"}}))
						do(t, "change the model definition", s.server().UpdateGatewayModelDefinition(t.Context(),
							s.theDefinition(t, name).ID, client.GatewayModelDefinitionChange{
								Name: new(name + "-changed"), SecretID: &other.ID, Provider: new("azure"), ModelName: new("gpt-4o"),
							}))
					},
					Config:           configuration(1),
					ConfigPlanChecks: both(plancheck.ResourceActionUpdate, plancheck.ResourceActionUpdate),
					ConfigStateChecks: []statecheck.StateCheck{
						held(theirs, 1), definition,
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
						sameDefinition.AddStateValue(definitionAddress, gatewayIDPath),
					},
				},
				{
					Config:           configuration(2),
					ConfigPlanChecks: both(plancheck.ResourceActionUpdate, plancheck.ResourceActionNoop),
					ConfigStateChecks: []statecheck.StateCheck{
						held(value, 2), definition,
						sameSecret.AddStateValue(secretAddress, gatewayIDPath),
						anotherSecret.AddStateValue(secretAddress, gatewayIDPath),
					},
				},
				{
					// The secret is deleted, which the server does not refuse:
					// the model definition is left without one.
					PreConfig: func() {
						do(t, "delete the secret", s.server().DeleteGatewaySecret(t.Context(), s.theSecret(t, secret).ID))
						if left := s.theDefinition(t, name); left.SecretID != "" {
							t.Errorf("the server holds %+v, want the model definition without a secret", left)
						}
					},
					Config:           configuration(2),
					ConfigPlanChecks: both(plancheck.ResourceActionCreate, plancheck.ResourceActionUpdate),
					ConfigStateChecks: []statecheck.StateCheck{
						held(value, 2), definition,
						anotherSecret.AddStateValue(secretAddress, gatewayIDPath),
						sameDefinition.AddStateValue(definitionAddress, gatewayIDPath),
					},
				},
				{
					PreConfig: func() {
						do(t, "delete the model definition",
							s.server().DeleteGatewayModelDefinition(t.Context(), s.theDefinition(t, name).ID))
					},
					Config:           configuration(2),
					ConfigPlanChecks: both(plancheck.ResourceActionNoop, plancheck.ResourceActionCreate),
					ConfigStateChecks: []statecheck.StateCheck{
						definition, anotherDefinition.AddStateValue(definitionAddress, gatewayIDPath),
					},
				},
			},
		})
	})
}

// A secret and the two model definitions that use it, with the CLI itself
// and under its default parallelism, and with the requests of the provider
// read off a proxy: they are created in one apply, the secret first; they
// follow the secret when it is replaced, with the warning of the destroy
// that left them without a secret for a moment, and without it when the new
// secret is created before the old one is destroyed; and they are destroyed
// in one run, before their secret.
func TestAccGatewayModelDefinitionResource_withItsSecret(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s, sent := place{server: acctest.Plain}.open(t, target).through(t)
	secret, renamed := acctest.RandomName("secret"), acctest.RandomName("secret")
	one, two := acctest.RandomName("model"), acctest.RandomName("model")
	value := map[string]string{"api_key": acctest.RandomName("key")}
	configuration := func(name string, lines ...string) string {
		return s.secret(name, value, 1, lines...) +
			s.definitionBlock("one", one, secretOfThis, "openai", "gpt-4o-mini") +
			s.definitionBlock("two", two, secretOfThis, "openai", "gpt-4o")
	}
	const warning = "Model definitions are left without a secret"
	// follow fails the test unless both model definitions use the one secret
	// of a name, and returns its id.
	follow := func(name string) string {
		t.Helper()
		held := s.theSecret(t, name)
		for _, definition := range []string{one, two} {
			if got := s.theDefinition(t, definition).SecretID; got != held.ID {
				t.Errorf("the model definition %q uses the secret %q, want %q, the secret named %q", definition, got, held.ID, name)
			}
		}
		return held.ID
	}
	// order returns the routes of the gateway that were written to since a
	// request, each as often as it was.
	order := func(since int) []string {
		var routes []string
		for _, request := range sent()[since:] {
			if _, route, found := strings.Cut(request.Path, "/api/3.0/mlflow/gateway/"); found && request.Method != "GET" {
				routes = append(routes, route)
			}
		}
		return routes
	}
	cli := acctest.NewCLI(t, configuration(secret, `llm_provider = "openai"`))

	prints(t, cli.Run(t, "apply", "-no-color", "-auto-approve"), "Resources: 3 added, 0 changed, 0 destroyed.")
	if got, want := order(0), []string{"secrets/create", "model-definitions/create", "model-definitions/create"}; !slices.Equal(got, want) {
		t.Errorf("the apply wrote to %v, want %v", got, want)
	}
	first := follow(secret)

	// A replacement in the order of Terraform: the old secret goes first.
	cli.Write(t, configuration(secret, `llm_provider = "azure"`))
	seen := len(sent())
	output := cli.Run(t, "apply", "-no-color", "-auto-approve")
	prints(t, output, "Resources: 1 added, 2 changed, 1 destroyed.", warning,
		fmt.Sprintf("The gateway secret %q (%s) is deleted, and these model definitions used it:", secret, first),
		fmt.Sprintf("%q (%s)", one, s.theDefinition(t, one).ID), fmt.Sprintf("%q (%s)", two, s.theDefinition(t, two).ID))
	if got, want := order(seen), []string{
		"secrets/delete", "secrets/create", "model-definitions/update", "model-definitions/update",
	}; !slices.Equal(got, want) {
		t.Errorf("the replacement wrote to %v, want %v", got, want)
	}
	second := follow(secret)
	if second == first {
		t.Errorf("the secret %q was not replaced", first)
	}

	// And in the other order, which needs another name: two secrets of one
	// name cannot be there at the same time.
	cli.Write(t, configuration(renamed, `llm_provider = "azure"`, "lifecycle {\n    create_before_destroy = true\n  }"))
	seen = len(sent())
	output = cli.Run(t, "apply", "-no-color", "-auto-approve")
	prints(t, output, "Resources: 1 added, 2 changed, 1 destroyed.")
	if strings.Contains(output, "without a secret") {
		t.Errorf("the model definitions had the new secret before the old one was destroyed, and the apply warns all the same:\n%s", output)
	}
	if got, want := order(seen), []string{
		"secrets/create", "model-definitions/update", "model-definitions/update", "secrets/delete",
	}; !slices.Equal(got, want) {
		t.Errorf("the replacement wrote to %v, want %v", got, want)
	}
	if third := follow(renamed); third == second {
		t.Errorf("the secret %q was not replaced", second)
	}
	if left := s.secretsNamed(t, secret); len(left) > 0 {
		t.Errorf("the replaced secret is still on the server: %+v", left)
	}

	seen = len(sent())
	output = cli.Run(t, "destroy", "-no-color", "-auto-approve")
	prints(t, output, "Resources: 3 destroyed.")
	if strings.Contains(output, "without a secret") {
		t.Errorf("the model definitions were destroyed before their secret, and the destroy warns all the same:\n%s", output)
	}
	if got, want := order(seen), []string{
		"model-definitions/delete", "model-definitions/delete", "secrets/delete",
	}; !slices.Equal(got, want) {
		t.Errorf("the destroy wrote to %v, want %v", got, want)
	}
	if left, definitions := s.secretsNamed(t, renamed), slices.Concat(s.definitionsNamed(t, one), s.definitionsNamed(t, two)); len(left)+len(definitions) > 0 {
		t.Errorf("the destroy left %+v and %+v on the server", left, definitions)
	}
}

// What cannot be a model definition is said in a sentence: an argument that
// is blank or does not fit its column, a secret the server does not have,
// and a name that another model definition holds.
func TestAccGatewayModelDefinitionResource_refused(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	value := map[string]string{"api_key": "a-value-of-the-test"}
	secret := s.createSecret(t, s.server(), client.GatewaySecretSettings{Name: acctest.RandomName("secret")}, value)
	const nobody = "s-00000000000000000000000000000000"
	tests := []struct {
		name                    string
		secretID, called, model string
		blankName               bool
		wantError               string
	}{
		{name: "a blank name", secretID: secret.ID, called: "openai", model: "m", blankName: true, wantError: "The value must not be empty or only white space."},
		{name: "an empty secret_id", called: "openai", model: "m", wantError: "The value must not be empty or only white space."},
		{name: "a blank provider", secretID: secret.ID, called: " ", model: "m", wantError: "The value must not be empty or only white space."},
		{name: "an empty model", secretID: secret.ID, called: "openai", wantError: "The value must not be empty or only white space."},
		{
			name: "a provider longer than its column", secretID: secret.ID, called: strings.Repeat("p", 65), model: "m",
			wantError: "Attribute llm_provider UTF-8 character count must be at most 64, got: 65",
		},
		{
			name: "a secret the server does not have", secretID: nobody, called: "openai", model: "m",
			wantError: fmt.Sprintf("The server has no gateway secret with the id %q, which is what secret_id names.", nobody),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			name := acctest.RandomName("model")
			shown := name
			if tc.blankName {
				shown = "  "
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:      s.provider + s.definitionBlock("this", shown, fmt.Sprintf("%q", tc.secretID), tc.called, tc.model),
					ExpectError: acctest.ErrorPattern(tc.wantError),
				}},
			})
			if left := slices.Concat(s.definitionsNamed(t, name), s.definitionsNamed(t, "  ")); len(left) > 0 {
				t.Errorf("the model definition was created all the same: %+v", left)
			}
		})
	}

	// A rename onto a name that is taken, and then a secret that is gone
	// together with the one the configuration names.
	t.Run("a name that is taken, and a secret that is gone", func(t *testing.T) {
		t.Parallel()
		name, taken := acctest.RandomName("model"), acctest.RandomName("model")
		own := s.createSecret(t, s.server(), client.GatewaySecretSettings{Name: acctest.RandomName("secret")}, value)
		holder := s.createDefinition(t, s.server(), client.GatewayModelDefinitionSettings{
			Name: taken, SecretID: own.ID, Provider: "openai", ModelName: "m",
		})
		configuration := func(called string) string {
			return s.provider + s.definitionBlock("this", called, fmt.Sprintf("%q", own.ID), "openai", "gpt-4o-mini")
		}
		want := heldDefinition{name: name, provider: "openai", model: "gpt-4o-mini", secretID: own.ID}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{Config: configuration(name), ConfigStateChecks: []statecheck.StateCheck{s.definitionIs(definitionAddress, want)}},
				{
					Config: configuration(taken),
					ExpectError: inAnyOrder(
						acctest.ErrorPattern("The name is in use").String(),
						acctest.ErrorPattern(fmt.Sprintf("that name belongs to another model definition, with the id %s.", holder.ID)).String(),
						acctest.ErrorPattern("Nothing was changed, and the Terraform state keeps the old name.").String(),
					),
				},
				{
					// The server has the old name, and the old configuration
					// plans nothing. That the state kept the old name this
					// step cannot tell, because its plan starts with a
					// refresh: TestGatewayModelDefinitionUpdate holds that.
					Config:            configuration(name),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.definitionIs(definitionAddress, want)},
				},
				{
					// The secret is deleted behind Terraform's back, and the
					// configuration has no other: the plan wants to give the
					// model definition its secret back, and the apply says
					// that it is the secret that is missing.
					PreConfig: func() {
						do(t, "delete the model definition that held the name",
							s.server().DeleteGatewayModelDefinition(t.Context(), holder.ID))
						do(t, "delete the secret", s.server().DeleteGatewaySecret(t.Context(), own.ID))
					},
					Config: configuration(name),
					ExpectError: inAnyOrder(
						acctest.ErrorPattern("The gateway secret does not exist").String(),
						acctest.ErrorPattern(fmt.Sprintf("The server has no gateway secret with the id %q", own.ID)).String(),
						acctest.ErrorPattern("The model definition was not changed.").String(),
					),
				},
				{
					// Not taken for a model definition that is gone: it is in
					// the state, without a secret, as it is on the server.
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: plans(definitionAddress, plancheck.ResourceActionUpdate),
					},
					ExpectNonEmptyPlan: true,
					Check: all(resource.TestCheckNoResourceAttr(definitionAddress, "secret_id"), func(*terraform.State) error {
						if held := s.theDefinition(t, name); held.SecretID != "" {
							return fmt.Errorf("the server holds %+v, want the model definition without a secret", held)
						}
						return nil
					}),
				},
			},
		})
	})
}

// A model definition is called with a secret of its own workspace: the id
// of a secret of another one is the id of no secret.
func TestAccGatewayModelDefinitionResource_secretElsewhere(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	name := acctest.RandomName("model")
	elsewhere := s.createSecretIn(t, client.DefaultWorkspace)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{{
			Config: s.provider + s.definitionBlock("this", name, fmt.Sprintf("%q", elsewhere.ID), "openai", "gpt-4o-mini"),
			ExpectError: inAnyOrder(
				acctest.ErrorPattern("The gateway secret does not exist").String(),
				acctest.ErrorPattern(fmt.Sprintf("The server has no gateway secret with the id %q in the workspace %q",
					elsewhere.ID, s.workspace)).String(),
				acctest.ErrorPattern("Nothing was created.").String(),
			),
		}},
	})
	if left := s.definitionsNamed(t, name); len(left) > 0 {
		t.Errorf("the model definition was created all the same: %+v", left)
	}
}

// createSecretIn makes a secret in a workspace that is not the one of the
// site, and removes it when the test is over.
func (s site) createSecretIn(t *testing.T, workspace string) client.GatewaySecret {
	t.Helper()
	elsewhere := s
	elsewhere.workspace = workspace
	return elsewhere.createSecret(t, elsewhere.server(), client.GatewaySecretSettings{Name: acctest.RandomName("secret")},
		map[string]string{"api_key": "a-value-of-the-test"})
}

// What a user who is not an administrator is told who names the secret of
// somebody else: the server refuses, in the words of every refusal, also
// where such a user can read the secret.
func TestAccGatewayModelDefinitionResource_secretOfSomebodyElse(t *testing.T) {
	t.Parallel()
	places := asMember()
	places[acctest.Auth] = []place{{name: "non-admin", server: acctest.Auth, nonAdmin: true}}
	inPlaces(t, places, func(t *testing.T, s site) {
		name := acctest.RandomName("model")
		theirs := s.createSecret(t, s.server(), client.GatewaySecretSettings{Name: acctest.RandomName("secret")},
			map[string]string{"api_key": "a-value-of-the-test"})
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config: s.provider + s.definitionBlock("this", name, fmt.Sprintf("%q", theirs.ID), "openai", "gpt-4o-mini"),
				ExpectError: inAnyOrder(
					acctest.ErrorPattern("Cannot create the model definition").String(),
					acctest.ErrorPattern("Permission denied").String(),
					acctest.ErrorPattern("A model definition can also only name a gateway secret that the provider's user may use").String(),
				),
			}},
		})
		// As the server would have it, asked directly as the same user.
		_, err := s.asOwner().CreateGatewayModelDefinition(t.Context(), client.GatewayModelDefinitionSettings{
			Name: name, SecretID: theirs.ID, Provider: "openai", ModelName: "gpt-4o-mini",
		})
		if !client.IsPermissionDenied(err) {
			t.Errorf("the server answers the secret of somebody else with %v, want a refusal", err)
		}
		if left := s.definitionsNamed(t, name); len(left) > 0 {
			t.Errorf("the model definition was created all the same: %+v", left)
		}
	})
}

// The limits that only a database with columns of a fixed width enforces,
// on PostgreSQL: the longest name, provider and model name that the
// provider lets through are stored, and one character more of each is
// refused by the server.
func TestAccGatewayModelDefinitionResource_limits(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{
		acctest.AuthWSPG: {{name: "default-workspace", server: acctest.AuthWSPG}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		start := acctest.RandomName("model")
		name := start + strings.Repeat("ü", 255-len(start))
		provider, model := strings.Repeat("ü", 64), strings.Repeat("ü", 256)
		value := map[string]string{"api_key": acctest.RandomName("key")}
		secret := acctest.RandomName("secret")

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{{
				Config: s.secret(secret, value, 1) + s.definitionBlock("this", name, secretOfThis, provider, model),
				ConfigStateChecks: []statecheck.StateCheck{
					s.definitionIs(definitionAddress, heldDefinition{name: name, provider: provider, model: model, secretOf: secretAddress}),
				},
				Check: func(*terraform.State) error {
					// While the secret is there: the server, asked directly,
					// refuses one character more of each.
					held := s.theSecret(t, secret)
					for what, tooLong := range map[string]client.GatewayModelDefinitionSettings{
						"name":       {Name: name + "ü", SecretID: held.ID, Provider: "p", ModelName: "m"},
						"provider":   {Name: start, SecretID: held.ID, Provider: provider + "ü", ModelName: "m"},
						"model name": {Name: start, SecretID: held.ID, Provider: "p", ModelName: model + "ü"},
					} {
						if created, err := s.server().CreateGatewayModelDefinition(t.Context(), tooLong); !client.IsBadRequest(err) {
							return fmt.Errorf("a %s that is one longer is answered with %+v, %w; want the refusal of the database", what, created, err)
						}
					}
					if left := s.definitionsNamed(t, start); len(left) > 0 {
						return fmt.Errorf("a refused model definition is on the server: %+v", left)
					}
					return nil
				},
			}},
		})
	})
}

// The example of the docs has to work as it is printed there.
func TestAccGatewayModelDefinitionResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_gateway_model_definition/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	// Not on the server of the example of the secret, which has a secret of
	// the same name.
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	key := "an-api-key-of-the-example"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.gatewayDestroyed,
		Steps: []resource.TestStep{{
			Config:          s.provider + string(example),
			ConfigVariables: config.Variables{"openai_api_key": config.StringVariable(key)},
			ConfigStateChecks: []statecheck.StateCheck{
				s.secretIs("mlflow_gateway_secret.openai", heldSecret{
					name: "openai", provider: "openai", value: map[string]string{"api_key": key}, version: 1,
				}),
				s.definitionIs("mlflow_gateway_model_definition.gpt_4o_mini", heldDefinition{
					name: "gpt-4o-mini", provider: "openai", model: "gpt-4o-mini", secretOf: "mlflow_gateway_secret.openai",
				}),
			},
		}},
	})
}

// A name that is taken is no reason to take over what holds it: the create
// fails and gives the command that imports the holder, for a secret, for a
// model definition and for an endpoint, and the holders are as they were.
//
// For a member of a workspace the holders are somebody else's. The server
// lists them to such a user and refuses to read them, so the command would
// be refused too: the error names the holder and gives none.
func TestAccGatewayResources_nameTaken(t *testing.T) {
	t.Parallel()
	places := onePlaceEach(allPlaces())
	places[acctest.AuthWS] = append(places[acctest.AuthWS], asMember()[acctest.AuthWS]...)
	inPlaces(t, places, func(t *testing.T, s site) {
		value := map[string]string{"api_key": acctest.RandomName("theirs")}
		// Made before the holders, and so in front of them in the lists of
		// the server: a holder is found by its name, not by its place. The
		// secret is also the one a member may name in a model definition.
		own := s.createSecret(t, s.asOwner(), client.GatewaySecretSettings{Name: acctest.RandomName("secret")}, value)
		ownDefinition := s.createDefinition(t, s.asOwner(), client.GatewayModelDefinitionSettings{
			Name: acctest.RandomName("model"), SecretID: own.ID, Provider: "openai", ModelName: "another",
		})
		s.createEndpoint(t, s.asOwner(), endpointName(), ownDefinition.ID)
		foreign := s.nonAdmin && s.target.Server.HasWorkspaces()
		holder := s.asOwner()
		if foreign {
			holder = s.server()
		}
		secret := s.createSecret(t, holder, client.GatewaySecretSettings{Name: acctest.RandomName("secret")}, value)
		definition := s.createDefinition(t, holder, client.GatewayModelDefinitionSettings{
			Name: acctest.RandomName("model"), SecretID: secret.ID, Provider: "openai", ModelName: "theirs",
		})
		endpoint := s.createEndpoint(t, holder, endpointName(), definition.ID)
		ours := map[string]string{"api_key": acctest.RandomName("ours")}
		if _, err := s.asOwner().GetGatewaySecret(t.Context(), secret.ID); foreign != client.IsPermissionDenied(err) {
			t.Errorf("the server answers the provider's user who reads the secret that holds the name with %v; "+
				"a refusal is wanted: %t", err, foreign)
		}
		// wayOn is what the error says about the holder after its name: the
		// command that imports it, or, right after the sentence that nothing
		// is taken over, why there is none.
		wayOn := func(typeName, what, id string) string {
			if foreign {
				return acctest.ErrorPattern(fmt.Sprintf("with the id %s. The provider does not take over a %s it did not "+
					"create. It cannot be imported either: the server lists it and refuses the provider's user to read it",
					id, what)).String()
			}
			return acctest.ErrorPattern("terraform import " + typeName + ".<name> " + s.printedImportID(id)).String()
		}
		// The same for the endpoint, whose error is another one where the
		// server runs the basic-auth app. MLflow says that the name of an
		// endpoint is taken in the words of its database. Without the app
		// that refusal is the end of a create that stored nothing, so the
		// endpoint was there before. With the app it can also come from the
		// step after the endpoint was stored, and the error leaves that open.
		endpointWayOn := acctest.ErrorPattern("terraform import " + endpointType + ".<name> " + s.printedImportID(endpoint.ID)).String()
		if foreign {
			endpointWayOn = acctest.ErrorPattern("It cannot be imported either: the server lists it and refuses the provider's user to read it").String()
		}
		endpointTaken := inAnyOrder(
			acctest.ErrorPattern("The endpoint already exists").String(),
			acctest.ErrorPattern(fmt.Sprintf("An endpoint named %q already exists", endpoint.Name)).String(),
			endpointWayOn,
		)
		if s.target.Server.HasAuth() {
			endpointTaken = inAnyOrder(
				acctest.ErrorPattern("The creation of the endpoint was not confirmed").String(),
				acctest.ErrorPattern("The database of the MLflow server refused a part of the request.").String(),
				acctest.ErrorPattern(fmt.Sprintf("The server now holds an endpoint named %q, with the id %s.", endpoint.Name, endpoint.ID)).String(),
				endpointWayOn,
			)
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config: s.secret(secret.Name, ours, 1),
					ExpectError: inAnyOrder(
						acctest.ErrorPattern("The gateway secret already exists").String(),
						acctest.ErrorPattern(fmt.Sprintf("A gateway secret named %q already exists", secret.Name)).String(),
						wayOn(secretType, "gateway secret", secret.ID),
					),
				},
				{
					Config: s.provider + s.definitionBlock("this", definition.Name, fmt.Sprintf("%q", own.ID), "openai", "ours"),
					ExpectError: inAnyOrder(
						acctest.ErrorPattern("The model definition already exists").String(),
						acctest.ErrorPattern(fmt.Sprintf("A model definition named %q already exists", definition.Name)).String(),
						wayOn(definitionType, "model definition", definition.ID),
					),
				},
				{
					// The holder is named, and none of the words of the
					// database are.
					Config:      s.provider + s.endpointBlock(endpoint.Name, []routed{{id: ownDefinition.ID, linkage: primary}}),
					ExpectError: endpointTaken,
				},
			},
		})
		if held := s.theEndpoint(t, endpoint.Name); held.ID != endpoint.ID || !held.Uses(definition.ID) {
			t.Errorf("the endpoint that held the name is now %+v, want it as it was: %+v", held, endpoint)
		}
		if held := s.theSecret(t, secret.Name); held.ID != secret.ID || fmt.Sprint(held.MaskedValues) != fmt.Sprint(masks(value)) {
			t.Errorf("the secret that held the name is now %+v, want it as it was: %+v", held, secret)
		}
		if held := s.theDefinition(t, definition.Name); held != definition {
			t.Errorf("the model definition that held the name is now %+v, want it as it was: %+v", held, definition)
		}
	})
}

// For a user who is not an administrator, on a server with workspaces, what
// is gone does not read as gone: the server refuses the read. The plan
// fails with the way out of the state, and after it the objects are created
// again.
func TestAccGatewayResources_goneForAMember(t *testing.T) {
	t.Parallel()
	inPlaces(t, asMember(), func(t *testing.T, s site) {
		secret, name := acctest.RandomName("secret"), acctest.RandomName("model")
		value := map[string]string{"api_key": acctest.RandomName("key")}
		endpoint, route := endpointName(), []routed{{of: "this", linkage: primary}}
		configuration := s.secret(secret, value, 1) + s.definitionBlock("this", name, secretOfThis, "openai", "gpt-4o-mini") +
			s.endpointBlock(endpoint, route)
		holds := []statecheck.StateCheck{
			s.secretIs(secretAddress, heldSecret{name: secret, value: value, version: 1}),
			s.definitionIs(definitionAddress, heldDefinition{name: name, provider: "openai", model: "gpt-4o-mini", secretOf: secretAddress}),
			s.endpointIs(endpointAddress, heldEndpoint{name: endpoint, models: route}),
		}
		const wayOut = "the plans of this resource keep failing with this refusal: take the resource out of the state " +
			"with `terraform state rm <address>`, and create or import it again."

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.gatewayDestroyed,
			Steps: []resource.TestStep{
				{Config: configuration, ConfigStateChecks: holds},
				{
					// The endpoint is deleted behind Terraform's back. Its
					// read is refused, which is no reason to drop it from
					// the state.
					PreConfig: func() {
						do(t, "delete the endpoint", s.server().DeleteGatewayEndpoint(t.Context(), s.theEndpoint(t, endpoint).ID))
					},
					RefreshState: true,
					ExpectError:  acctest.ErrorPattern("If the endpoint is gone, " + wayOut),
				},
				{
					// The model definition, which nothing routes to any
					// more: the same.
					PreConfig: func() {
						do(t, "delete the model definition",
							s.server().DeleteGatewayModelDefinition(t.Context(), s.theDefinition(t, name).ID))
					},
					RefreshState: true,
					ExpectError:  acctest.ErrorPattern("If the model definition is gone, " + wayOut),
				},
				{
					// And the secret: the same, for the resource that is read
					// first.
					PreConfig: func() {
						do(t, "delete the secret", s.server().DeleteGatewaySecret(t.Context(), s.theSecret(t, secret).ID))
					},
					RefreshState: true,
					ExpectError:  acctest.ErrorPattern("If the gateway secret is gone, " + wayOut),
				},
				{
					// Out of the state, as the error says, and created again.
					PreConfig: func() {
						acctest.StateRm(t, name, endpointAddress)
						acctest.StateRm(t, name, definitionAddress)
						acctest.StateRm(t, name, secretAddress)
					},
					Config: configuration,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(definitionAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(endpointAddress, plancheck.ResourceActionCreate),
					}),
					ConfigStateChecks: holds,
				},
			},
		})
	})
}
