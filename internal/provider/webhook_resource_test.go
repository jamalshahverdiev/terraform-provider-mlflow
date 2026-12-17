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
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// oddURL is an address in which everything is that a careless provider
// would change: upper case, a query out of order, an escape, a fragment.
const oddURL = "https://Hooks.Example.com/MLflow?b=2&a=%2f1#Frag"

// The events the webhooks of the tests listen for are ones that no test of
// the suite causes. A server calls a webhook also for what another test does
// to it at that moment: a receiver would get calls nobody asked for, and for
// any other address the server would go out and look for it.
const (
	quietEvent  = "BUDGET_POLICY EXCEEDED"
	quietEntity = "BUDGET_POLICY"
	quietAction = "EXCEEDED"
)

// Create, an empty plan after apply and after a refresh, import, update in
// place of every attribute that can change, the events in another order,
// destroy, and create again under the same name.
func TestAccWebhookResource_basic(t *testing.T) {
	t.Parallel()
	inPlaces(t, asAdministrator(), func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("hook"), acctest.RandomName("hook")
		again := acctest.RandomName("hook")
		first := []string{"PROMPT_VERSION_TAG SET", "MODEL_VERSION_TAG SET", quietEvent}
		second := []string{"PROMPT_ALIAS DELETED", "MODEL_VERSION_TAG DELETED"}
		const other = "https://example.org/other"
		sameWebhook := statecheck.CompareValue(compare.ValuesSame())
		anotherWebhook := statecheck.CompareValue(compare.ValuesDiffer())
		importID := func(state *terraform.State) (string, error) {
			return s.importID(state.RootModule().Resources[webhookAddress].Primary.Attributes["id"]), nil
		}
		disabled := s.webhook(again, other, second, `description = "Another."`, `status = "DISABLED"`)
		slices.Reverse(second)
		reordered := s.webhook(again, other, second, `description = "Another."`, `status = "DISABLED"`)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{
				{
					Config:           s.webhook(name, oddURL, first, `description = "One."`),
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: oddURL, events: first, description: "One."}),
						sameWebhook.AddStateValue(webhookAddress, webhookIDPath),
						anotherWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					ResourceName:      webhookAddress,
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateIdFunc: importID,
				},
				{
					// The same import as a block of the configuration: the
					// plan that imports has nothing else to do.
					ResourceName:      webhookAddress,
					ImportState:       true,
					ImportStateKind:   resource.ImportBlockWithID,
					ImportStateIdFunc: importID,
				},
				{
					// Everything that can change, at once.
					Config: s.webhook(renamed, other, second, `description = "Another."`, `status = "DISABLED"`),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(webhookAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(webhookAddress, webhookIDPath, knownvalue.NotNull()),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{
							name: renamed, url: other, events: second, description: "Another.", status: "DISABLED",
						}),
						sameWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
				{
					// And the name alone. MLflow before 3.16.0 makes a
					// webhook active again when an update does not say that
					// it is disabled.
					Config:           disabled,
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{
							name: again, url: other, events: second, description: "Another.", status: "DISABLED",
						}),
						sameWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
				{
					// The same events in another order are the same events.
					Config:   reordered,
					PlanOnly: true,
				},
				{
					Config:  reordered,
					Destroy: true,
					Check: func(*terraform.State) error {
						if left := s.webhooksNamed(t, again); len(left) > 0 {
							return fmt.Errorf("the destroyed webhook is still on the server: %+v", left)
						}
						return nil
					},
				},
				{
					// Created again: another webhook of the same name, and
					// active, because the configuration says nothing else.
					Config:           s.webhook(again, other, second),
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: again, url: other, events: second}),
						anotherWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
			},
		})
	})
}

// The workspace is the one attribute of a webhook that cannot change, on
// every server that has workspaces: the webhook is removed where it was
// and created where it is to be. The same happens when the resource names
// none and the provider is pointed at another workspace: the webhook is not
// looked for over there, found missing and created a second time.
func TestAccWebhookResource_replace(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{acctest.AuthWS: allPlaces()[acctest.AuthWS]}
	inPlaces(t, places, func(t *testing.T, s site) {
		name := acctest.RandomName("hook")
		events := []string{quietEvent}
		another := s.target.Workspace(t)
		lines := []string{fmt.Sprintf("name = %q", name), fmt.Sprintf("url = %q", oddURL),
			fmt.Sprintf("events = [{ entity = %q, action = %q }]", quietEntity, quietAction)}
		in := func(workspace string) string {
			return s.provider + block(webhookType, "this", append(lines, fmt.Sprintf("workspace = %q", workspace))...)
		}
		providerIn := acctest.ProviderBlock{
			TrackingURI: s.target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: s.workspace,
		}.String()
		goneFrom := func(workspace string) func(*terraform.State) error {
			return func(*terraform.State) error {
				left, err := s.in(workspace).ListWebhooks(t.Context())
				if err != nil {
					return err
				}
				if slices.ContainsFunc(left, func(webhook client.Webhook) bool { return webhook.Name == name }) {
					return fmt.Errorf("the webhook is still in the workspace %q it was moved from", workspace)
				}
				return nil
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{
				{
					Config: in(s.workspace),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: oddURL, events: events}),
					},
				},
				{
					Config:           in(another),
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionReplace)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: oddURL, events: events, workspace: another}),
					},
					Check: goneFrom(s.workspace),
				},
				{
					Config:           providerIn + block(webhookType, "this", lines...),
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionReplace)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: oddURL, events: events}),
					},
					Check: goneFrom(another),
				},
			},
		})
	})
}

// Every setting changed behind Terraform's back shows in the plan and is
// undone by the apply, and a webhook that was deleted is created again.
func TestAccWebhookResource_drift(t *testing.T) {
	t.Parallel()
	inPlaces(t, asAdministrator(), func(t *testing.T, s site) {
		name := acctest.RandomName("hook")
		events := []string{quietEvent, "MODEL_VERSION_TAG SET"}
		configuration := s.webhook(name, oddURL, events, `description = "As configured."`)
		want := heldWebhook{name: name, url: oddURL, events: events, description: "As configured."}
		sameWebhook := statecheck.CompareValue(compare.ValuesSame())
		anotherWebhook := statecheck.CompareValue(compare.ValuesDiffer())

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{
				{
					Config: configuration,
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, want),
						sameWebhook.AddStateValue(webhookAddress, webhookIDPath),
						anotherWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
				{
					PreConfig: func() {
						do(t, "change the webhook", s.server().UpdateWebhook(t.Context(), s.theWebhook(t, name).ID, client.WebhookChange{
							Name: new(name + "-changed"), URL: new("https://example.org/changed"), Description: new("Changed."),
							Events: []client.WebhookEvent{{Entity: "PROMPT_ALIAS", Action: "DELETED"}}, Status: client.WebhookDisabled,
						}))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: plans(webhookAddress, plancheck.ResourceActionUpdate),
					},
					ExpectNonEmptyPlan: true,
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr(webhookAddress, "name", name+"-changed"),
						resource.TestCheckResourceAttr(webhookAddress, "url", "https://example.org/changed"),
						resource.TestCheckResourceAttr(webhookAddress, "description", "Changed."),
						resource.TestCheckResourceAttr(webhookAddress, "status", "DISABLED"),
						resource.TestCheckResourceAttr(webhookAddress, "events.#", "1"),
						resource.TestCheckResourceAttr(webhookAddress, "events.0.entity", "PROMPT_ALIAS"),
					),
				},
				{
					Config:           configuration,
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, want),
						sameWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
				{
					PreConfig: func() {
						do(t, "delete the webhook", s.server().DeleteWebhook(t.Context(), s.theWebhook(t, name).ID))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: plans(webhookAddress, plancheck.ResourceActionCreate),
					},
					ExpectNonEmptyPlan: true,
				},
				{
					Config:           configuration,
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, want),
						anotherWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
			},
		})
	})
}

// What becomes of a secret, read off the signature of the calls the server
// makes: it is sent when the webhook is created and when its version
// changes, and at no other time; and no file Terraform writes holds it.
func TestAccWebhookResource_secret(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(asAdministrator()), func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("hook"), acctest.RandomName("hook")
		one, two := acctest.RandomName("secret"), acctest.RandomName("secret")
		inbox := acctest.NewInbox(t)
		events := []string{quietEvent}
		want := heldWebhook{name: name, url: inbox.URL, events: events, secretVersion: 1}
		rotated := heldWebhook{name: renamed, url: inbox.URL, events: events, secretVersion: 2}
		sameWebhook := statecheck.CompareValue(compare.ValuesSame())

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{
				{
					Config: s.webhook(name, inbox.URL, events, signed(one, 1)...),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, want),
						sameWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
					Check: all(s.signsWith(t, inbox, name, one, two), inNoFile(t, name, one)),
				},
				{
					// Another secret under the same version: Terraform does
					// not see it, and nothing is sent.
					Config:           s.webhook(name, inbox.URL, events, signed(two, 1)...),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					Check:            s.signsWith(t, inbox, name, one, two),
				},
				{
					// An update for another reason leaves the secret alone,
					// also when the configuration has another one by now.
					Config:           s.webhook(renamed, inbox.URL, events, signed(two, 1)...),
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionUpdate)),
					Check:            s.signsWith(t, inbox, renamed, one, two),
				},
				{
					Config:           s.webhook(renamed, inbox.URL, events, signed(two, 2)...),
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, rotated),
						sameWebhook.AddStateValue(webhookAddress, webhookIDPath),
					},
					Check: all(s.signsWith(t, inbox, renamed, two, one), inNoFile(t, renamed, one, two)),
				},
				{
					// The server does not say that there is a secret, so the
					// import cannot know its version.
					ResourceName:            webhookAddress,
					ImportState:             true,
					ImportStateVerify:       true,
					ImportStateVerifyIgnore: []string{"secret_wo_version"},
					ImportStateIdFunc: func(state *terraform.State) (string, error) {
						return s.importID(state.RootModule().Resources[webhookAddress].Primary.Attributes["id"]), nil
					},
				},
			},
		})
	})
}

// A webhook that has a secret Terraform was never told is imported, and
// keeps its secret until the configuration has one, which the next apply
// sends.
func TestAccWebhookResource_secretAfterImport(t *testing.T) {
	t.Parallel()
	inPlaces(t, map[acctest.Server][]place{acctest.Plain: {{name: "plain", server: acctest.Plain}}}, func(t *testing.T, s site) {
		name := acctest.RandomName("hook")
		theirs, ours := acctest.RandomName("secret"), acctest.RandomName("secret")
		inbox := acctest.NewInbox(t)
		events := []string{quietEvent}
		made := s.createWebhook(t, client.WebhookSettings{
			Name: name, URL: inbox.URL, Status: client.WebhookActive,
			Events: []client.WebhookEvent{{Entity: quietEntity, Action: quietAction}},
		}, theirs)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{
				{
					Config:             s.webhook(name, inbox.URL, events),
					ResourceName:       webhookAddress,
					ImportState:        true,
					ImportStateId:      made.ID,
					ImportStatePersist: true,
				},
				{
					Config:           s.webhook(name, inbox.URL, events),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					Check:            s.signsWith(t, inbox, name, theirs),
				},
				{
					Config:           s.webhook(name, inbox.URL, events, signed(ours, 1)...),
					ConfigPlanChecks: preApply(plans(webhookAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: inbox.URL, events: events, secretVersion: 1}),
						statecheck.ExpectKnownValue(webhookAddress, webhookIDPath, knownvalue.StringExact(made.ID)),
					},
					Check: s.signsWith(t, inbox, name, ours, theirs),
				},
			},
		})
	})
}

// The description and the secret leave the configuration, one after the
// other, and the server: in place from MLflow 3.16.0 on, and before it,
// where an update cannot remove them, with a replacement. The replacement
// for the description sends the secret again, which stays.
func TestAccWebhookResource_clearing(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(asAdministrator()), func(t *testing.T, s site) {
		action, inPlace := s.clearingAction()
		name, secret := acctest.RandomName("hook"), acctest.RandomName("secret")
		inbox := acctest.NewInbox(t)
		events := []string{quietEvent}
		// The same webhook where the server can clear, and another one each
		// time where it cannot.
		identity := statecheck.CompareValue(compare.ValuesDiffer())
		if inPlace {
			identity = statecheck.CompareValue(compare.ValuesSame())
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{
				{
					Config: s.webhook(name, inbox.URL, events, append(signed(secret, 1), `description = "To go."`)...),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{
							name: name, url: inbox.URL, events: events, description: "To go.", secretVersion: 1,
						}),
						identity.AddStateValue(webhookAddress, webhookIDPath),
					},
				},
				{
					Config:           s.webhook(name, inbox.URL, events, signed(secret, 1)...),
					ConfigPlanChecks: preApply(plans(webhookAddress, action)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: inbox.URL, events: events, secretVersion: 1}),
						identity.AddStateValue(webhookAddress, webhookIDPath),
					},
					Check: s.signsWith(t, inbox, name, secret),
				},
				{
					Config:           s.webhook(name, inbox.URL, events),
					ConfigPlanChecks: preApply(plans(webhookAddress, action)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: inbox.URL, events: events}),
						identity.AddStateValue(webhookAddress, webhookIDPath),
					},
					Check: s.signsNot(t, inbox, name),
				},
			},
		})
	})
}

// The secret as a user passes it, in an ephemeral variable, with the CLI
// and the provider as programs of their own and everything logged. It is
// in no state, no saved plan, no log and no output; and the receiver shows
// that it arrived, so the search looks for a secret that was really used.
func TestAccWebhookResource_secretLeavesNoTrace(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	name := acctest.RandomName("hook")
	one, two := acctest.RandomName("secret"), acctest.RandomName("secret")
	inbox := acctest.NewInbox(t)
	cli := acctest.NewCLI(t, s.webhook(name, inbox.URL, []string{quietEvent},
		"secret_wo = var.secret", "secret_wo_version = var.secret_version")+
		"variable \"secret\" {\n  type      = string\n  ephemeral = true\n}\n"+
		"variable \"secret_version\" {\n  type = number\n}\n")

	var printed strings.Builder
	run := func(secret, version string, arguments ...string) {
		t.Helper()
		printed.WriteString(cli.With("TF_VAR_secret="+secret, "TF_VAR_secret_version="+version).Run(t, arguments...))
	}
	run(one, "1", "plan", "-no-color", "-out=first.plan")
	run(one, "1", "apply", "-no-color", "first.plan")
	if delivery := s.delivered(t, inbox, name); !delivery.SignedWith(one) {
		t.Errorf("the webhook does not sign with the secret it was created with: %v", delivery.Headers)
	}
	run(two, "2", "plan", "-no-color", "-out=second.plan")
	run(two, "2", "show", "-json", "second.plan")
	run(two, "2", "apply", "-no-color", "second.plan")
	if delivery := s.delivered(t, inbox, name); !delivery.SignedWith(two) {
		t.Errorf("the webhook does not sign with the secret it was changed to: %v", delivery.Headers)
	}
	run(two, "2", "show", "-json")
	run(two, "2", "destroy", "-no-color", "-auto-approve")
	if left := s.webhooksNamed(t, name); len(left) > 0 {
		t.Errorf("the destroyed webhook is still on the server: %+v", left)
	}

	// The search finds what is there: the name, in the state and the plans.
	found := cli.FilesWith(t, name)
	for _, file := range []string{"terraform.tfstate.backup", "first.plan:tfplan", "second.plan:tfstate"} {
		if !slices.Contains(found, file) {
			t.Errorf("the name of the webhook is in %v, and not in %s: the search does not see what it should", found, file)
		}
	}
	trace, err := os.ReadFile(cli.Dir + "/" + acctest.TraceFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(trace), "PATCH") || !strings.Contains(string(trace), "/api/2.0/mlflow/webhooks") {
		t.Error("the log does not hold the requests of the provider, so it proves nothing about them")
	}
	for _, secret := range []string{one, two} {
		if found := cli.FilesWith(t, secret); len(found) > 0 {
			t.Errorf("the secret is in %v", found)
		}
		if strings.Contains(printed.String(), secret) {
			t.Errorf("the CLI printed the secret:\n%s", printed.String())
		}
	}
}

// Names are not unique: two webhooks of one name are two webhooks, each
// with its own id, and what happens to one leaves the other alone.
func TestAccWebhookResource_sameName(t *testing.T) {
	t.Parallel()
	inPlaces(t, map[acctest.Server][]place{acctest.Plain: {{name: "plain", server: acctest.Plain}}}, func(t *testing.T, s site) {
		const second = "mlflow_webhook.second"
		name := acctest.RandomName("hook")
		one, two := []string{quietEvent}, []string{"MODEL_VERSION_TAG SET"}
		different := statecheck.CompareValue(compare.ValuesDiffer())
		both := s.webhook(name, oddURL, one) + s.webhookBlock("second", name, oddURL, two)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{
				{
					Config: both,
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: oddURL, events: one}),
						s.webhookIs(second, heldWebhook{name: name, url: oddURL, events: two}),
						different.AddStateValue(webhookAddress, webhookIDPath),
						different.AddStateValue(second, webhookIDPath),
					},
				},
				{
					Config:           s.webhook(name, oddURL, one),
					ConfigPlanChecks: preApply(plans(second, plancheck.ResourceActionDestroy)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.webhookIs(webhookAddress, heldWebhook{name: name, url: oddURL, events: one}),
					},
					Check: func(*terraform.State) error {
						if left := s.webhooksNamed(t, name); len(left) != 1 {
							return fmt.Errorf("the server holds %d webhooks of the name, want the one that was not destroyed: %+v", len(left), left)
						}
						return nil
					},
				},
			},
		})
	})
}

// Every event the docs list is one that the server of this release takes;
// and what the provider refuses on its own for such a server, the server
// refuses too: a pair it does not have, and a name it does not know, which
// it answers with an error page.
func TestAccWebhookResource_events(t *testing.T) {
	t.Parallel()
	inPlaces(t, map[acctest.Server][]place{acctest.Plain: {{name: "plain", server: acctest.Plain}}}, func(t *testing.T, s site) {
		name := acctest.RandomName("hook")
		events := []string{
			"REGISTERED_MODEL CREATED", "MODEL_VERSION CREATED", "MODEL_VERSION_TAG SET", "MODEL_VERSION_TAG DELETED",
			"MODEL_VERSION_ALIAS CREATED", "MODEL_VERSION_ALIAS DELETED", "PROMPT CREATED", "PROMPT_VERSION CREATED",
			"PROMPT_TAG SET", "PROMPT_TAG DELETED", "PROMPT_VERSION_TAG SET", "PROMPT_VERSION_TAG DELETED",
			"PROMPT_ALIAS CREATED", "PROMPT_ALIAS DELETED", "BUDGET_POLICY EXCEEDED",
		}
		// The list above is what the server is asked to take. Held to the
		// docs, it finds an event too many there as well as one too few.
		if listed := documentedEvents(t); !slices.Equal(listed, slices.Sorted(slices.Values(events))) {
			t.Errorf("the docs list the events\n  %v\nand this test proves\n  %v", listed, events)
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{{
				// Disabled, because other tests cause some of these events.
				Config: s.webhook(name, oddURL, events, `status = "DISABLED"`),
				ConfigStateChecks: []statecheck.StateCheck{
					s.webhookIs(webhookAddress, heldWebhook{name: name, url: oddURL, events: events, status: "DISABLED"}),
				},
			}},
		})

		for event, refused := range map[client.WebhookEvent]func(error) bool{
			{Entity: "REGISTERED_MODEL", Action: "UPDATED"}: client.IsInvalidParameter,
			{Entity: "REGISTERED_MODEL", Action: "DELETED"}: client.IsInvalidParameter,
			{Entity: "EXPERIMENT", Action: "CREATED"}:       client.IsCrash,
			{Entity: "REGISTERED_MODEL", Action: "RENAMED"}: client.IsCrash,
		} {
			_, err := s.server().CreateWebhook(t.Context(), client.WebhookSettings{
				Name: name, URL: oddURL, Events: []client.WebhookEvent{event}, Status: client.WebhookActive,
			}, "")
			if !refused(err) {
				t.Errorf("the server answers the event %v with %v, not as the provider expects", event, err)
			}
		}
		if left := s.webhooksNamed(t, name); len(left) > 0 {
			t.Errorf("a refused event left a webhook behind: %+v", left)
		}
	})
}

// What cannot be a webhook is said in a sentence, whoever refuses it: the
// provider, or the server, whose reason for an address is passed on.
func TestAccWebhookResource_refused(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	known := []string{quietEvent}
	tests := []struct {
		name      string
		url       string
		events    []string
		line      string
		wantError string
	}{
		{
			name: "a scheme the server does not call", url: "ftp://example.com/hook", events: known,
			wantError: "INVALID_PARAMETER_VALUE: Invalid webhook URL scheme: 'ftp'. Allowed schemes are: http, https.",
		},
		{
			name: "an address without a host", url: "https://", events: known,
			wantError: "Webhook URL must include a hostname: 'https://'",
		},
		{
			name: "a pair the server does not have", url: oddURL, events: []string{"REGISTERED_MODEL UPDATED"},
			wantError: fmt.Sprintf("MLflow %s, which the server runs, does not have the event REGISTERED_MODEL UPDATED. "+
				"It has: REGISTERED_MODEL CREATED,", target.Declared.Version),
		},
		{
			name: "a name the server does not know", url: oddURL, events: []string{"EXPERIMENT CREATED"},
			wantError: "does not have the event EXPERIMENT CREATED.",
		},
		{
			name: "an event in lower case", url: oddURL, events: []string{"model_version created"},
			wantError: `The name "model_version" must be in upper case`,
		},
		{
			name: "an empty description", url: oddURL, events: known, line: `description = ""`,
			wantError: "Attribute description UTF-8 character count must be between 1 and 1000, got: 0",
		},
		{
			name: "a status the server would store as another", url: oddURL, events: known, line: `status = "PAUSED"`,
			wantError: `Attribute status value must be one of: ["ACTIVE" "DISABLED"], got: "PAUSED"`,
		},
		{
			name: "a secret without its version", url: oddURL, events: known, line: `secret_wo = "a-secret"`,
			wantError: `Attribute "secret_wo_version" must be specified when "secret_wo" is specified`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			name := acctest.RandomName("hook")
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps: []resource.TestStep{{
					Config:      s.webhook(name, tc.url, tc.events, tc.line),
					ExpectError: acctest.ErrorPattern(tc.wantError),
				}},
			})
			if left := s.webhooksNamed(t, name); len(left) > 0 {
				t.Errorf("the webhook was created all the same: %+v", left)
			}
		})
	}
}

// Under the basic-auth app webhooks belong to the administrators: a user
// who is none, also with a role in the workspace, is told so by the plan.
func TestAccWebhookResource_notAnAdministrator(t *testing.T) {
	t.Parallel()
	places := asMember()
	places[acctest.Auth] = []place{{name: "non-admin", server: acctest.Auth, nonAdmin: true}}
	inPlaces(t, places, func(t *testing.T, s site) {
		name := acctest.RandomName("hook")
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config:      s.webhook(name, oddURL, []string{quietEvent}),
				ExpectError: acctest.ErrorPattern("Webhooks: the provider's user must be an administrator; this server reports user"),
			}},
		})
		// As the server would have it, asked directly as the same user.
		if _, err := s.asOwner().ListWebhooks(t.Context()); !client.IsPermissionDenied(err) {
			t.Errorf("the server answers the webhooks of a user who is not an administrator with %v, want a refusal", err)
		}
		if left := s.webhooksNamed(t, name); len(left) > 0 {
			t.Errorf("the webhook was created all the same: %+v", left)
		}
	})
}

// The limits that only a database with columns of a fixed width enforces,
// on PostgreSQL: the longest name, URL, description and secret that the
// provider lets through are stored, and the secret is the one the server
// signs with. One character more of each but the name, which the server
// itself limits, is refused by the server.
func TestAccWebhookResource_limits(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{
		acctest.AuthWSPG: {{name: "default-workspace", server: acctest.AuthWSPG}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		fill := func(start, with string, length int) string { return start + strings.Repeat(with, length-len(start)) }
		inbox := acctest.NewInbox(t)
		name := fill(acctest.RandomName("hook"), "n", 63)
		url := fill(inbox.URL+"?", "u", 500)
		description := strings.Repeat("ü", 1000)
		secret := fill(acctest.RandomName("secret"), "s", 687)
		events := []string{quietEvent}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.webhooksDestroyed,
			Steps: []resource.TestStep{{
				Config: s.webhook(name, url, events, append(signed(secret, 1), fmt.Sprintf("description = %q", description))...),
				ConfigStateChecks: []statecheck.StateCheck{
					s.webhookIs(webhookAddress, heldWebhook{
						name: name, url: url, events: events, description: description, secretVersion: 1,
					}),
				},
				Check: s.signsWith(t, inbox, name, secret),
			}},
		})

		for what, tooLong := range map[string]struct{ url, description, secret string }{
			"url":         {url: url + "u"},
			"description": {url: oddURL, description: description + "ü"},
			"secret":      {url: oddURL, secret: secret + "s"},
		} {
			_, err := s.server().CreateWebhook(t.Context(), client.WebhookSettings{
				Name: name, URL: tooLong.url, Description: tooLong.description, Status: client.WebhookActive,
				Events: []client.WebhookEvent{{Entity: quietEntity, Action: quietAction}},
			}, tooLong.secret)
			if !client.IsBadRequest(err) {
				t.Errorf("a %s that is one longer is answered with %v, want the refusal of the database", what, err)
			}
		}
	})
}

// The example of the docs has to work as it is printed there.
func TestAccWebhookResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_webhook/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.webhooksDestroyed,
		Steps: []resource.TestStep{{
			Config:          s.provider + string(example),
			ConfigVariables: config.Variables{"deployments_secret": config.StringVariable("a-secret-of-the-example")},
			ConfigStateChecks: []statecheck.StateCheck{
				s.webhookIs("mlflow_webhook.deployments", heldWebhook{
					name: "deployments", url: "https://ci.example.com/hooks/mlflow", description: "Starts the deployment pipeline.",
					events: []string{"MODEL_VERSION CREATED", "MODEL_VERSION_ALIAS CREATED"}, secretVersion: 1,
				}),
				statecheck.ExpectKnownValue("mlflow_webhook.deployments", tfjsonpath.New("status"), knownvalue.StringExact("ACTIVE")),
			},
		}},
	})
}
