package provider_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// refusal is how every error starts that tells a user who is not an
// administrator that the server did not let it do something.
const refusal = "The server refuses this to the provider's user."

// removedWithoutDestroy takes a resource out of the state and leaves its
// object on the server, for a test whose user may not destroy it.
func removedWithoutDestroy(address string) string {
	return "removed {\n  from = " + address + "\n  lifecycle {\n    destroy = false\n  }\n}\n"
}

// Create, an empty plan after apply and after a refresh, import, update in
// place of every attribute that can change, the name among them, destroy,
// and create again under the same name: the life of a registered model
// that nothing interferes with.
func TestAccRegisteredModelResource_basic(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("model"), acctest.RandomName("model")
		first := map[string]string{"team": "a", "note": "", "path/like: key": "v"}
		// With a tag of MLflow's own namespace, which is managed because
		// the configuration names it.
		const note = "mlflow.note.content"
		second := map[string]string{"team": "b", "added": "x", note: "from the configuration"}
		sameModel := statecheck.CompareValue(compare.ValuesSame())
		anotherModel := statecheck.CompareValue(compare.ValuesDiffer())
		created := s.model(name, `description = "The first description."`,
			`tags = { team = "a", note = "", "path/like: key" = "v" }`)
		importID := func(*terraform.State) (string, error) { return s.importID(name), nil }

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config:           created,
					ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: name, description: "The first description.", tags: first}),
						sameModel.AddStateValue(modelAddress, creationTimestampPath),
						statecheck.ExpectKnownValue(modelAddress, tfjsonpath.New("force_destroy"), knownvalue.Bool(false)),
					},
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					// A registered model has no id: the name tells which
					// resource of the state the import is compared with.
					ResourceName:                         modelAddress,
					ImportState:                          true,
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "name",
					ImportStateIdFunc:                    importID,
				},
				{
					// The same import as a block of the configuration: the
					// plan that imports has nothing else to do.
					ResourceName:      modelAddress,
					ImportState:       true,
					ImportStateKind:   resource.ImportBlockWithID,
					ImportStateIdFunc: importID,
				},
				{
					Config: s.model(renamed, `description = "The second description."`,
						`tags = { team = "b", added = "x", "mlflow.note.content" = "from the configuration" }`,
						`force_destroy = true`),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						// A rename is no replacement: that would remove
						// every version of the model.
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionUpdate),
						// What tells this model from another stays known
						// through an update.
						plancheck.ExpectKnownValue(modelAddress, creationTimestampPath, knownvalue.NotNull()),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: renamed, description: "The second description.", tags: second}),
						sameModel.AddStateValue(modelAddress, creationTimestampPath),
						statecheck.ExpectKnownValue(modelAddress, tfjsonpath.New("force_destroy"), knownvalue.Bool(true)),
					},
					Check: func(*terraform.State) error {
						return s.modelGone(t.Context(), s.workspace, name)
					},
				},
				{
					// The description leaves the configuration and the
					// server. Every tag goes, the one of MLflow's namespace
					// too, which the provider answers for since the step
					// before. An empty map stays one.
					Config:           s.model(renamed, `tags = {}`, `force_destroy = true`),
					ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: renamed, gone: []string{note}}),
						sameModel.AddStateValue(modelAddress, creationTimestampPath),
						statecheck.ExpectKnownValue(modelAddress, tfjsonpath.New("description"), knownvalue.Null()),
						statecheck.ExpectKnownValue(modelAddress, tfjsonpath.New("tags"),
							knownvalue.MapExact(map[string]knownvalue.Check{})),
					},
				},
				{
					// And the map goes with the attribute.
					Config:           s.model(renamed, `force_destroy = true`),
					ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: renamed}),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
						statecheck.ExpectKnownValue(modelAddress, tfjsonpath.New("tags"), knownvalue.Null()),
					},
				},
				{
					// Destroyed: MLflow removes a registered model for good,
					// so the name is free at once.
					Config:  s.model(renamed, `force_destroy = true`),
					Destroy: true,
					Check: func(*terraform.State) error {
						return s.modelGone(t.Context(), s.workspace, renamed)
					},
				},
				{
					// And created again under the same name: another model,
					// with another creation timestamp.
					Config:           s.model(renamed),
					ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: renamed}),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
					},
				},
			},
		})
	})
}

// The workspace is the one attribute of a registered model that cannot
// change: another workspace replaces the model, which removes it where it
// was and creates one of the same name where it is to be.
func TestAccRegisteredModelResource_replace(t *testing.T) {
	inPlaces(t, map[acctest.Server][]place{acctest.AuthWS: allPlaces()[acctest.AuthWS]}, func(t *testing.T, s site) {
		name := acctest.RandomName("model")
		other := s.target.Workspace(t)
		in := func(workspace string) string {
			return s.provider + block(modelType, "this", fmt.Sprintf("name = %q", name), fmt.Sprintf("workspace = %q", workspace))
		}
		anotherModel := statecheck.CompareValue(compare.ValuesDiffer())

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			// In the workspace the last state names.
			CheckDestroy: s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config: in(s.workspace),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: name}),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
					},
				},
				{
					Config:           in(other),
					ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionReplace)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: name, workspace: other}),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
					},
					Check: func(*terraform.State) error {
						return s.modelGone(t.Context(), s.workspace, name)
					},
				},
			},
		})
	})
}

// Changes behind Terraform's back: another description, other tags, a tag
// too many, the tag that makes a prompt of the model, and in the end the
// model deleted. Each shows in the plan and is undone by the apply; a tag
// of MLflow's own namespace is none of Terraform's business and shows
// nowhere. A model that became a prompt is an error that says so, and
// stays in the state.
func TestAccRegisteredModelResource_drift(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("model")
		config := s.model(name, `description = "As configured."`, `tags = { team = "a", keep = "this" }`)
		want := heldModel{name: name, description: "As configured.", tags: map[string]string{"team": "a", "keep": "this"}}
		withNote := want
		withNote.untouched = map[string]string{"mlflow.note.content": "written in the UI"}
		sameModel := statecheck.CompareValue(compare.ValuesSame())
		anotherModel := statecheck.CompareValue(compare.ValuesDiffer())

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, want),
						sameModel.AddStateValue(modelAddress, creationTimestampPath),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
					},
				},
				{
					PreConfig: func() {
						do(t, "set a tag of MLflow's namespace",
							s.server().SetRegisteredModelTag(t.Context(), name, "mlflow.note.content", "written in the UI"))
					},
					Config:   config,
					PlanOnly: true,
				},
				{
					// Each change has to be seen by the refresh: the apply
					// of the next step compares with the server, and would
					// repair what a refresh never noticed.
					PreConfig: func() {
						server := s.server()
						do(t, "change the description", server.SetRegisteredModelDescription(t.Context(), name, "Changed in the UI."))
						do(t, "change a tag", server.SetRegisteredModelTag(t.Context(), name, "team", "z"))
						do(t, "add a tag", server.SetRegisteredModelTag(t.Context(), name, "added", "behind the back"))
						do(t, "remove a tag", server.DeleteRegisteredModelTag(t.Context(), name, "keep"))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{PostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(modelAddress, tfjsonpath.New("description"), knownvalue.StringExact("As configured.")),
						plancheck.ExpectKnownValue(modelAddress, tfjsonpath.New("tags"), knownvalue.MapExact(
							map[string]knownvalue.Check{"team": knownvalue.StringExact("a"), "keep": knownvalue.StringExact("this")})),
					}},
					ExpectNonEmptyPlan: true,
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr(modelAddress, "description", "Changed in the UI."),
						resource.TestCheckResourceAttr(modelAddress, "tags.%", "2"),
						resource.TestCheckResourceAttr(modelAddress, "tags.team", "z"),
						resource.TestCheckResourceAttr(modelAddress, "tags.added", "behind the back"),
					),
				},
				{
					Config: config,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectNonEmptyPlan(),
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionUpdate),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						// The apply that removed the tag somebody added
						// left the one of MLflow's namespace alone.
						s.modelIs(modelAddress, withNote),
						sameModel.AddStateValue(modelAddress, creationTimestampPath),
					},
				},
				{
					// One tag makes a prompt of the model. It is still
					// there, with all it holds, so it does not leave the
					// state: the plan fails and says what happened.
					PreConfig: func() {
						do(t, "set the tag of a prompt", s.server().SetRegisteredModelTag(t.Context(), name, client.PromptTag, "true"))
					},
					Config:   config,
					PlanOnly: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The registered model %q now carries the tag "+
						"`mlflow.prompt.is_prompt`, which somebody set on the server since Terraform last read the model.", name)),
				},
				{
					PreConfig: func() {
						do(t, "remove the tag of a prompt", s.server().DeleteRegisteredModelTag(t.Context(), name, client.PromptTag))
					},
					Config:            config,
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, withNote)},
				},
				{
					PreConfig: func() {
						do(t, "delete", s.server().DeleteRegisteredModel(t.Context(), name))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: plans(modelAddress, plancheck.ResourceActionCreate),
					},
					ExpectNonEmptyPlan: true,
				},
				{
					Config:           config,
					ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, want),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
					},
				},
			},
		})
	})
}

// A name that is held by something Terraform did not create: the create
// fails, changes nothing and says what holds the name. For a registered
// model it says how to import it, and what it says works. A prompt holds
// its name against models, and is neither taken over nor imported, also
// when its tag has the value `false`. A user who is not an administrator
// may read and import the model of another, and is told that it may not
// change it.
func TestAccRegisteredModelResource_nameConflict(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name, prompt := acctest.RandomName("model"), acctest.RandomName("prompt")
		config := s.model(name, `tags = { team = "a" }`)
		holder := s.createModel(t, s.server(), name, "Made by somebody else.", nil)
		// What the server takes for a prompt is the tag, whatever it says:
		// in one of the places it says that the model is none.
		isPrompt := "true"
		if s.target.Server == acctest.Plain {
			isPrompt = "false"
		}
		s.createModel(t, s.server(), prompt, "", map[string]string{client.PromptTag: isPrompt})
		importID := s.printedImportID(name)
		where := ""
		if s.target.Server.HasWorkspaces() {
			where = fmt.Sprintf(" in the workspace %q", s.workspace)
		}
		unchanged := func() error {
			got := s.modelNamed(t, name)
			if got.CreationTimestamp != holder.CreationTimestamp || got.Description != "Made by somebody else." || len(got.Tags) != 0 {
				return fmt.Errorf("the registered model of somebody else was changed: %+v", got)
			}
			return nil
		}

		taken := resource.TestStep{
			Config:           config,
			ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionUpdate)),
			ConfigStateChecks: []statecheck.StateCheck{
				s.modelIs(modelAddress, heldModel{name: name, tags: map[string]string{"team": "a"}}),
				statecheck.ExpectKnownValue(modelAddress, creationTimestampPath, knownvalue.Int64Exact(holder.CreationTimestamp)),
			},
		}
		// What ends the test: the destroy of the framework, or for a user who
		// may not destroy the model, leaving it without one.
		var leave []resource.TestStep
		checkDestroy := s.modelsDestroyed
		if s.nonAdmin {
			taken = resource.TestStep{Config: config, ExpectError: acctest.ErrorPattern(refusal)}
			leave = []resource.TestStep{
				{Config: config, Destroy: true, ExpectError: acctest.ErrorPattern(refusal)},
				{Config: s.provider + removedWithoutDestroy(modelAddress)},
			}
			checkDestroy = func(*terraform.State) error { return unchanged() }
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             checkDestroy,
			Steps: append([]resource.TestStep{
				{
					Config: s.model(prompt),
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"A prompt named %q exists%s. MLflow keeps its prompts in the model registry", prompt, where)),
				},
				{
					Config:        s.model(prompt),
					ResourceName:  modelAddress,
					ImportState:   true,
					ImportStateId: s.printedImportID(prompt),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf(
						"%q is a prompt%s, and cannot be imported as a registered model.", prompt, where)),
				},
				{
					PreConfig: func() {
						if got := s.modelNamed(t, prompt); !got.IsPrompt() || len(got.Tags) != 1 {
							t.Fatalf("the prompt was changed: %+v", got)
						}
					},
					Config: config,
					// As printed, with what follows it for a user of the
					// other CLI.
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"A registered model named %q already exists%s. The provider does not take over a registered "+
							"model it did not create. To manage it here, import it: terraform import "+
							"mlflow_registered_model.<name> %s <name> is the name of this resource block. With OpenTofu "+
							"the command is `tofu import`, with the same arguments.", name, where, importID)),
				},
				{
					PreConfig: func() {
						do(t, "the holder of the name after the create that failed", unchanged())
					},
					// The ID of the command in the error, as printed.
					Config:             config,
					ResourceName:       modelAddress,
					ImportState:        true,
					ImportStateId:      importID,
					ImportStatePersist: true,
				},
				taken,
			}, leave...),
		})
	})
}

// A registered model that has versions. It is not destroyed and not
// replaced unless force_destroy says so: MLflow removes every version with
// the model, and a refusal changes nothing on the server. And it is
// renamed in place, which keeps what it holds: its versions, its tags and
// its aliases are all there under the new name, and it is the same model.
func TestAccRegisteredModelResource_versions(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("model"), acctest.RandomName("model")
		tags := map[string]string{"team": "a"}
		sameModel := statecheck.CompareValue(compare.ValuesSame())
		refused := acctest.ErrorPattern(fmt.Sprintf("The registered model %q has at least one version (the newest "+
			"is version 2) and force_destroy is false.", name))
		unchanged := func() {
			if got := s.modelNamed(t, name); got.LatestVersion != 2 || got.Aliases["champion"] != 2 {
				t.Fatalf("a destroy that was refused changed the registered model: %+v", got)
			}
		}
		steps := []resource.TestStep{
			{
				Config: s.model(name, `tags = { team = "a" }`),
				ConfigStateChecks: []statecheck.StateCheck{
					s.modelIs(modelAddress, heldModel{name: name, tags: tags}),
					sameModel.AddStateValue(modelAddress, creationTimestampPath),
				},
			},
			{
				PreConfig: func() {
					s.createVersions(t, name, 2)
					do(t, "set an alias", s.server().SetRegisteredModelAlias(t.Context(), name, "champion", 2))
					do(t, "set a tag of MLflow's namespace",
						s.server().SetRegisteredModelTag(t.Context(), name, "mlflow.note.content", "written in the UI"))
				},
				Config:      s.model(name, `tags = { team = "a" }`),
				Destroy:     true,
				ExpectError: refused,
			},
		}
		if s.target.Server.HasWorkspaces() {
			// A replacement takes the way of a destroy.
			steps = append(steps, resource.TestStep{
				PreConfig: unchanged,
				Config: s.provider + block(modelType, "this",
					fmt.Sprintf("name = %q", name), fmt.Sprintf("workspace = %q", s.target.Workspace(t))),
				ExpectError: refused,
			})
		}
		steps = append(steps, resource.TestStep{
			PreConfig:        unchanged,
			Config:           s.model(renamed, `tags = { team = "a" }`, `force_destroy = true`),
			ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionUpdate)),
			ConfigStateChecks: []statecheck.StateCheck{
				s.modelIs(modelAddress, heldModel{
					name: renamed, tags: tags, latest: 2, aliases: map[string]int64{"champion": 2},
					untouched: map[string]string{"mlflow.note.content": "written in the UI"},
				}),
				sameModel.AddStateValue(modelAddress, creationTimestampPath),
			},
			Check: func(*terraform.State) error {
				for version := int64(1); version <= 2; version++ {
					got, err := s.server().GetModelVersion(t.Context(), renamed, version)
					if err != nil {
						return fmt.Errorf("version %d after the rename: %w", version, err)
					}
					if got.Name != renamed || got.Source != versionSource {
						return fmt.Errorf("version %d after the rename is %+v", version, got)
					}
				}
				return s.modelGone(t.Context(), s.workspace, name)
			},
		})
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			// With force_destroy the model goes, and its versions with it.
			CheckDestroy: func(state *terraform.State) error {
				if err := s.modelsDestroyed(state); err != nil {
					return err
				}
				switch _, err := s.server().GetModelVersion(t.Context(), renamed, 2); {
				case err == nil:
					return fmt.Errorf("version 2 of the destroyed model %q is still there", renamed)
				case !client.IsNotFound(err):
					return fmt.Errorf("version 2 of the destroyed model %q: %w", renamed, err)
				}
				return nil
			},
			Steps: steps,
		})
	})
}

// Renaming onto a name that is taken. MLflow answers with the error of its
// database; the provider says what holds the name, a registered model or
// a prompt, and nothing of the two attempts sticks. The test of the limits
// does the same against PostgreSQL, whose error is another one.
func TestAccRegisteredModelResource_renameOntoATakenName(t *testing.T) {
	places := map[acctest.Server][]place{acctest.Plain: {{name: "plain", server: acctest.Plain}}}
	inPlaces(t, places, func(t *testing.T, s site) {
		name, taken, prompt := acctest.RandomName("model"), acctest.RandomName("taken"), acctest.RandomName("prompt")
		s.createModel(t, s.server(), taken, "", nil)
		s.createModel(t, s.server(), prompt, "", map[string]string{client.PromptTag: "true"})

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config:            s.model(name),
					ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, heldModel{name: name})},
				},
				{
					Config: s.model(taken),
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf("The registered model %q cannot be renamed "+
						"to %q: that name belongs to another registered model. Choose another name.", name, taken)),
				},
				{
					Config: s.model(prompt),
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"The registered model %q cannot be renamed to %q: that name belongs to a prompt.", name, prompt)),
				},
				{
					Config:            s.model(name),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, heldModel{name: name})},
				},
			},
		})
	})
}

// The limits that only a database with columns of a fixed width enforces,
// on PostgreSQL: a name of 255 characters, a description and a tag value
// of 5000 are stored, and the model can be destroyed. One character more
// in the name is refused before anything is sent: under the basic-auth
// app the server would store such a model and answer with an error. A
// rename onto a taken name is answered in the words of PostgreSQL there,
// and none of them reach the error.
func TestAccRegisteredModelResource_limits(t *testing.T) {
	places := map[acctest.Server][]place{
		acctest.AuthWSPG: {{name: "default-workspace", server: acctest.AuthWSPG}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		name, taken := acctest.RandomName("model"), acctest.RandomName("taken")
		name += strings.Repeat("n", 255-len(name))
		long := strings.Repeat("d", 5000)
		want := heldModel{name: name, description: long, tags: map[string]string{"long": long}}
		s.createModel(t, s.server(), taken, "", nil)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config:      s.model(name + "n"),
					ExpectError: acctest.ErrorPattern("must have 1 to 255 characters that are not all white space"),
				},
				{
					PreConfig: func() {
						do(t, "the server after a name that validation refused", s.modelGone(t.Context(), s.workspace, name+"n"))
					},
					Config:            s.model(name, fmt.Sprintf("description = %q", long), fmt.Sprintf("tags = { long = %q }", long)),
					ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, want)},
				},
				{
					Config: s.model(taken, fmt.Sprintf("description = %q", long), fmt.Sprintf("tags = { long = %q }", long)),
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"cannot be renamed to %q: that name belongs to another registered model. Choose another name.", taken)),
				},
				{
					// Nothing of the attempt stuck.
					Config:            s.model(name, fmt.Sprintf("description = %q", long), fmt.Sprintf("tags = { long = %q }", long)),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, want)},
				},
			},
		})
	})
}

// The workspace of a registered model is kept in the state. When the
// provider is pointed at another workspace, the model is still read where
// it is, and the plan says that it would be replaced: it is not looked for
// in the new workspace, found missing, dropped from the state and created
// a second time.
func TestAccRegisteredModelResource_providerWorkspace(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	s := site{target: target, admin: target.Client(t)}
	first, second := target.Workspace(t), target.Workspace(t)
	name := acctest.RandomName("model")
	providerIn := func(workspace string) string {
		return acctest.ProviderBlock{
			TrackingURI: target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: workspace,
		}.String()
	}
	unnamed := block(modelType, "this", fmt.Sprintf("name = %q", name))
	anotherModel := statecheck.CompareValue(compare.ValuesDiffer())

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			return s.modelGone(t.Context(), second, name)
		},
		Steps: []resource.TestStep{
			{
				Config: providerIn(first) + unnamed,
				ConfigStateChecks: []statecheck.StateCheck{
					s.modelIs(modelAddress, heldModel{name: name, workspace: first}),
					anotherModel.AddStateValue(modelAddress, creationTimestampPath),
				},
			},
			{
				Config:           providerIn(second) + unnamed,
				ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionReplace)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.modelIs(modelAddress, heldModel{name: name, workspace: second}),
					anotherModel.AddStateValue(modelAddress, creationTimestampPath),
				},
				Check: func(*terraform.State) error {
					return s.modelGone(t.Context(), first, name)
				},
			},
			{
				// A workspace the server does not have, as a misspelt
				// MLFLOW_WORKSPACE gives every model at once: the plan
				// fails, where an apply would destroy the model and then
				// fail to create it. The step after this one finds it as
				// it was.
				Config: providerIn("tfacc-no-such-workspace") + unnamed,
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("The provider is configured for the workspace %q, "+
					"which the MLflow server at %s does not have. This registered model lives in the workspace %q",
					"tfacc-no-such-workspace", target.URL, second)),
			},
			{
				// A resource that names its workspace does not care where
				// the provider works.
				Config: providerIn(first) + block(modelType, "this",
					fmt.Sprintf("name = %q", name), fmt.Sprintf("workspace = %q", second)),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
				ConfigStateChecks: []statecheck.StateCheck{
					s.modelIs(modelAddress, heldModel{name: name, workspace: second}),
				},
			},
		},
	})
}

// What a server cannot do, and what would turn a model into something
// else, is said when the plan is made, or the import.
func TestAccRegisteredModelResource_refused(t *testing.T) {
	tests := []struct {
		name   string
		server acctest.Server
		line   string
		// importID makes the step an import with this ID.
		importID  string
		wantError string
	}{
		{
			name: "a workspace on a server without workspaces", server: acctest.Plain,
			line:      `workspace = "team-a"`,
			wantError: `workspace is set to "team-a", and the MLflow server at %s runs without workspaces.`,
		},
		{
			name: "a tag that makes a prompt of the model", server: acctest.Plain,
			line:      `tags = { "mlflow.prompt.is_prompt" = "true" }`,
			wantError: `The key "mlflow.prompt.is_prompt" must not start with "mlflow.prompt."`,
		},
		{
			name: "an empty description", server: acctest.Auth,
			line:      `description = ""`,
			wantError: "Attribute description UTF-8 character count must be between 1 and 5000, got: 0",
		},
		{
			name: "an import ID with a workspace on a server without workspaces", server: acctest.Plain,
			line: `tags = { team = "a" }`, importID: "team-a/some-model",
			wantError: `The import ID "team-a/some-model" names the workspace "team-a", and the MLflow server at %s ` +
				`runs without workspaces. Import the registered model by its name alone: some-model.`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := acctest.Use(t, tc.server)
			name := acctest.RandomName("model")
			wantError := tc.wantError
			if strings.Contains(wantError, "%s") {
				wantError = fmt.Sprintf(wantError, target.URL)
			}
			step := resource.TestStep{
				Config:      target.ProviderConfig() + block(modelType, "this", fmt.Sprintf("name = %q", name), tc.line),
				ExpectError: acctest.ErrorPattern(wantError),
			}
			if tc.importID != "" {
				step.ResourceName, step.ImportState, step.ImportStateId = modelAddress, true, tc.importID
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps:                    []resource.TestStep{step},
			})
			// Refused before anything was sent.
			if found, err := target.Client(t).GetRegisteredModel(t.Context(), name); !client.IsNotFound(err) {
				t.Errorf("the registered model was created all the same: %+v, %v", found, err)
			}
		})
	}
}

// Somebody deleted the model of a resource and created another under its
// name. A registered model is known by its name alone, so the name finds
// the new one; the creation timestamp says that it is not the model
// Terraform made. The provider does not take it over: the resource leaves
// the state, the create that is planned says how to import the model that
// is there, and the import works.
//
// Terraform refreshes before it changes or destroys anything, and that
// refresh is what drops the resource here. That an update and a destroy
// which meet such a model all the same change and delete nothing is
// therefore not seen through Terraform: the unit tests of the resource
// hold it (TestRegisteredModelUpdate, TestRegisteredModelDelete).
func TestAccRegisteredModelResource_replacedOnTheServer(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("model")
		config := s.model(name, `tags = { team = "a" }`)
		var stranger client.RegisteredModel
		untouched := func() {
			got := s.modelNamed(t, name)
			if got.CreationTimestamp != stranger.CreationTimestamp || fmt.Sprint(got.Tags) != fmt.Sprint(stranger.Tags) {
				t.Fatalf("the registered model somebody else created was changed: %+v, want %+v", got, stranger)
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: name, tags: map[string]string{"team": "a"}}),
					},
				},
				{
					PreConfig: func() {
						do(t, "delete", s.server().DeleteRegisteredModel(t.Context(), name))
						// As the user the provider is, so that the model
						// can be destroyed when the test is over.
						stranger = s.createModel(t, s.asOwner(), name, "", map[string]string{"made": "by somebody else"})
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: plans(modelAddress, plancheck.ResourceActionCreate),
					},
					ExpectNonEmptyPlan: true,
				},
				{
					PreConfig: untouched,
					Config:    config,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("To manage it here, import it: terraform import "+
						"mlflow_registered_model.<name> %s", s.printedImportID(name))),
				},
				{
					// What the error says works; the test of a name that is
					// taken goes on from such an import.
					PreConfig:          untouched,
					Config:             config,
					ResourceName:       modelAddress,
					ImportState:        true,
					ImportStateId:      s.printedImportID(name),
					ImportStatePersist: true,
				},
			},
		})
	})
}

// A member of a workspace: a user who is not an administrator, on a server
// with workspaces. It creates registered models there and manages the ones
// it created. What it does not own it cannot even read, and the basic-auth
// app answers a read of a model that does not exist in the same words: a
// model that somebody deleted does not read as gone, the plan fails, and
// the error says the one way on, out of the state. From there the model is
// created again.
func TestAccRegisteredModelResource_memberOfAWorkspace(t *testing.T) {
	inPlaces(t, asMember(), func(t *testing.T, s site) {
		name, foreign := acctest.RandomName("model"), acctest.RandomName("model")
		s.createModel(t, s.server(), foreign, "", nil)
		config := s.model(name, `tags = { team = "a" }`)
		want := heldModel{name: name, tags: map[string]string{"team": "a"}}
		anotherModel := statecheck.CompareValue(compare.ValuesDiffer())

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					// The model of somebody else is not read, by a resource
					// or by a data source.
					Config:        s.model(foreign),
					ResourceName:  modelAddress,
					ImportState:   true,
					ImportStateId: s.printedImportID(foreign),
					ExpectError:   acctest.ErrorPattern(refusal),
				},
				{
					Config:      s.provider + s.dataBlock(modelType, "this", fmt.Sprintf("name = %q", foreign)),
					ExpectError: acctest.ErrorPattern(refusal),
				},
				{
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, want),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
					},
				},
				{
					// Deleted behind Terraform's back. The read is refused,
					// which is no reason to drop the model from the state.
					PreConfig: func() {
						do(t, "delete", s.server().DeleteRegisteredModel(t.Context(), name))
					},
					RefreshState: true,
					ExpectError: acctest.ErrorPattern("If the registered model is gone, the plans of this resource keep " +
						"failing with this refusal: take the resource out of the state with `terraform state rm " +
						"<address>`, and create or import it again."),
				},
				{
					// Out of the state, as the error says, and created
					// again.
					PreConfig: func() {
						acctest.StateRm(t, name, modelAddress)
					},
					Config:           config,
					ConfigPlanChecks: preApply(plans(modelAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, want),
						anotherModel.AddStateValue(modelAddress, creationTimestampPath),
					},
				},
			},
		})
	})
}

// The workspace of a registered model is deleted behind Terraform's back,
// with everything in it. The server answers every request for that
// workspace in the words it has for a missing object, and the provider
// does not take them for a model that is gone: the plan fails, says that
// the workspace is the one of the state, and nothing is dropped. With the
// workspace back, the model reads as gone and is created again.
func TestAccRegisteredModelResource_workspaceRemoved(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	name := acctest.RandomName("model")
	config := s.model(name)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.modelsDestroyed,
		Steps: []resource.TestStep{
			{
				Config:            config,
				ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, heldModel{name: name})},
			},
			{
				PreConfig: func() {
					do(t, "delete the workspace", s.admin.DeleteWorkspace(t.Context(), s.workspace, client.WorkspaceCascade))
				},
				RefreshState: true,
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("the request was sent to the workspace %q, which the "+
					"server does not have, so this says nothing about the object itself. The registered model is kept "+
					"in the Terraform state.", s.workspace)),
			},
			{
				// The workspace again, empty: now the server says that the
				// model does not exist.
				PreConfig: func() {
					_, err := s.admin.CreateWorkspace(t.Context(), client.WorkspaceSettings{Name: s.workspace})
					do(t, "create the workspace again", err)
				},
				RefreshState: true,
				RefreshPlanChecks: resource.RefreshPlanChecks{
					PostRefresh: plans(modelAddress, plancheck.ResourceActionCreate),
				},
				ExpectNonEmptyPlan: true,
			},
			{
				Config:            config,
				ConfigPlanChecks:  preApply(plans(modelAddress, plancheck.ResourceActionCreate)),
				ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, heldModel{name: name})},
			},
		},
	})
}

// What the validation refuses in the name of a registered model and in an
// alias is what a server refuses: each of these values is sent to the
// server by the second client, which has to be turned away and to leave
// nothing behind, and is then refused in a plan before the provider sends
// anything.
func TestAccRegisteredModelResource_namesTheServerRefuses(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	model := acctest.RandomName("model")
	s.modelWithVersions(t, model, 1)
	tests := []struct {
		name string
		// alias makes the value an alias of the model; otherwise it is the
		// name of a registered model.
		alias     bool
		value     string
		wantError string
	}{
		{name: "a model named with a period", value: ".", wantError: "Invalid model name"},
		{name: "a model name that starts with two periods", value: "..x", wantError: `nor start with ".."`},
		{name: "a model name of white space", value: "  ", wantError: "that are not all white space"},
		{name: "a model name with a slash", value: "a/b", wantError: "without a slash (/) or a colon (:)"},
		{name: "a model name with a colon", value: "a:b", wantError: "Invalid model name"},
		{name: "the alias of a version number", alias: true, value: "v1", wantError: `must not be "v" or "V" followed only by digits`},
		{name: "the alias of the newest version", alias: true, value: "Latest", wantError: `must not be "latest" in any spelling`},
		{name: "an alias with a space", alias: true, value: "with space", wantError: "Invalid alias"},
		{name: "an alias with a period", alias: true, value: "a.b", wantError: "Invalid alias"},
	}
	steps := make([]resource.TestStep, 0, len(tests))
	for _, tc := range tests {
		config := s.model(tc.value)
		if tc.alias {
			config = s.alias(model, tc.value, 1)
		}
		steps = append(steps, resource.TestStep{
			PreConfig: func() {
				var err error
				if tc.alias {
					err = s.server().SetRegisteredModelAlias(t.Context(), model, tc.value, 1)
				} else {
					_, err = s.server().CreateRegisteredModel(t.Context(), tc.value, "", nil)
				}
				// A refusal that says what is wrong with the request, not
				// a failure that leaves open what the server did.
				if !client.IsInvalidParameter(err) {
					t.Fatalf("%s: the server answered %q with %v, want it to refuse the value", tc.name, tc.value, err)
				}
			},
			Config:      config,
			PlanOnly:    true,
			ExpectError: acctest.ErrorPattern(tc.wantError),
		})
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps:                    steps,
	})
	if got := s.modelNamed(t, model); len(got.Aliases) != 0 || got.LatestVersion != 1 {
		t.Errorf("the refused aliases changed the registered model: %+v", got)
	}
}

// A server that the apply itself starts is not there when the plan is
// made. The plan of a new registered model goes on without it and leaves
// the workspace open, and what the plan left open is settled before the
// create.
func TestAccRegisteredModelResource_serverStartedByTheApply(t *testing.T) {
	for _, server := range []acctest.Server{acctest.Plain, acctest.AuthWS} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server)
			later, start := target.StartedLater(t)
			s := place{server: server}.open(t, target)
			// Without retries: the plan would wait through them for a
			// server that is known not to answer.
			s.provider = strings.Replace(later.ProviderConfig(), "{\n", "{\n  max_retries = 0\n", 1)
			name := acctest.RandomName("model")

			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				CheckDestroy:             s.modelsDestroyed,
				Steps: []resource.TestStep{{
					Config: s.model(name, `tags = { team = "a" }`),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectUnknownValue(modelAddress, tfjsonpath.New("workspace")),
						// The plan is made; now the server comes up.
						planCheck(start),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: name, tags: map[string]string{"team": "a"}}),
					},
				}},
			})
		})
	}
}

// A user who is not an administrator can read and import the registered
// model of somebody else, and is told in words it can act on that it may
// neither change nor destroy it.
func TestAccRegisteredModelResource_notOwned(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	s := place{server: acctest.Auth, nonAdmin: true}.open(t, target)
	name := acctest.RandomName("model")
	owned := s.createModel(t, s.server(), name, "", nil)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			if got := s.modelNamed(t, name); got.CreationTimestamp != owned.CreationTimestamp || len(got.Tags) != 0 {
				return fmt.Errorf("the registered model of another user was changed: %+v", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config:             s.model(name),
				ResourceName:       modelAddress,
				ImportState:        true,
				ImportStateId:      name,
				ImportStatePersist: true,
			},
			{
				Config:   s.model(name),
				PlanOnly: true,
			},
			{
				Config:      s.model(name, `tags = { team = "a" }`),
				ExpectError: acctest.ErrorPattern(refusal),
			},
			{
				Config:      s.model(name + "-renamed"),
				ExpectError: acctest.ErrorPattern(refusal),
			},
			{
				Config:      s.model(name),
				Destroy:     true,
				ExpectError: acctest.ErrorPattern(refusal),
			},
			{
				// Out of the state without a destroy, which the user may
				// not do.
				Config: s.provider + removedWithoutDestroy(modelAddress),
			},
		},
	})
}

// The example of the docs has to work as it is printed there.
func TestAccRegisteredModelResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_registered_model/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	const shadow = "mlflow_registered_model.shadow"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.modelsDestroyed,
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigStateChecks: []statecheck.StateCheck{
				s.modelIs(modelAddress, heldModel{
					name: "fraud-detection", description: "Scores card payments for fraud.",
					tags: map[string]string{"team": "risk"},
				}),
				s.modelIs(shadow, heldModel{name: "fraud-detection-shadow"}),
				statecheck.ExpectKnownValue(shadow, tfjsonpath.New("force_destroy"), knownvalue.Bool(true)),
			},
		}},
	})
}
