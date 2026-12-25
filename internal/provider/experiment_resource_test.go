package provider_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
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

// planned is a plan check: the plan does exactly this to the experiment.
func planned(action plancheck.ResourceActionType) []plancheck.PlanCheck {
	return plans(experimentAddress, action)
}

var (
	idPath           = tfjsonpath.New("id")
	creationTimePath = tfjsonpath.New("creation_time")
)

// Create, an empty plan after apply and after a refresh, import, update in
// place of every attribute that can change, and destroy: the life of an
// experiment that nothing interferes with.
func TestAccExperimentResource_basic(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("experiment"), acctest.RandomName("experiment")
		first := map[string]string{"team": "a", "note": "", "path/like: key": "v"}
		// With a tag of MLflow's own namespace, which is managed because
		// the configuration names it.
		const description = "mlflow.note.content"
		second := map[string]string{"team": "b", "added": "x", description: "from the configuration"}
		sameID := statecheck.CompareValue(compare.ValuesSame())
		created := s.experiment(name, `tags = { team = "a", note = "", "path/like: key" = "v" }`)
		importID := func(state *terraform.State) (string, error) {
			return s.importID("0" + state.RootModule().Resources[experimentAddress].Primary.ID), nil
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.checkDestroyed,
			Steps: []resource.TestStep{
				{
					Config:           created,
					ConfigPlanChecks: preApply(planned(plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name, tags: first}),
						sameID.AddStateValue(experimentAddress, idPath),
						statecheck.ExpectKnownValue(experimentAddress, tfjsonpath.New("force_destroy"), knownvalue.Bool(false)),
					},
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					// The id with a zero in front, which the server reads as
					// the same number: the state has to hold the id as the
					// server spells it, or the verification finds no resource
					// with that id.
					ResourceName:      experimentAddress,
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateIdFunc: importID,
				},
				{
					// The same import as a block of the configuration: the
					// plan that imports has nothing else to do.
					ResourceName:      experimentAddress,
					ImportState:       true,
					ImportStateKind:   resource.ImportBlockWithID,
					ImportStateIdFunc: importID,
				},
				{
					// A server without workspaces reports the default one for
					// what it holds, and takes that name in front of the id:
					// the import makes the state that the id alone makes.
					SkipFunc:          s.hasWorkspaces,
					ResourceName:      experimentAddress,
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateIdFunc: func(state *terraform.State) (string, error) {
						return client.DefaultWorkspace + "/" + state.RootModule().Resources[experimentAddress].Primary.ID, nil
					},
				},
				{
					Config: s.experiment(renamed,
						`tags = { team = "b", added = "x", "mlflow.note.content" = "from the configuration" }`,
						`force_destroy = true`),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(experimentAddress, plancheck.ResourceActionUpdate),
						// What refers to the experiment stays known through
						// an update.
						plancheck.ExpectKnownValue(experimentAddress, idPath, knownvalue.NotNull()),
						plancheck.ExpectKnownValue(experimentAddress, creationTimePath, knownvalue.NotNull()),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: renamed, tags: second}),
						sameID.AddStateValue(experimentAddress, idPath),
						statecheck.ExpectKnownValue(experimentAddress, tfjsonpath.New("force_destroy"), knownvalue.Bool(true)),
					},
				},
				{
					// Every tag goes, the one of MLflow's namespace too,
					// which the provider answers for since the step before.
					// An empty map stays one: read back as null, it would
					// be planned again for ever.
					Config:           s.experiment(renamed, `tags = {}`, `force_destroy = true`),
					ConfigPlanChecks: preApply(planned(plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: renamed, gone: []string{description}}),
						sameID.AddStateValue(experimentAddress, idPath),
						statecheck.ExpectKnownValue(experimentAddress, tfjsonpath.New("tags"),
							knownvalue.MapExact(map[string]knownvalue.Check{})),
					},
				},
				{
					// And the map goes with the attribute.
					Config:           s.experiment(renamed, `force_destroy = true`),
					ConfigPlanChecks: preApply(planned(plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: renamed}),
						sameID.AddStateValue(experimentAddress, idPath),
						statecheck.ExpectKnownValue(experimentAddress, tfjsonpath.New("tags"), knownvalue.Null()),
					},
				},
			},
		})
	})
}

// A change of an attribute that cannot change replaces the experiment: the
// old one becomes a tombstone, and a new one takes its name. Without
// workspaces that attribute is the artifact location. With them the server
// refuses a location, and the attribute is the workspace.
//
// The last replacement is of an experiment that somebody deleted on the
// server, where it holds its name and cannot be renamed. The destroy frees
// the name all the same; left alone, the experiment would be out of the
// state and its successor could never be created.
func TestAccExperimentResource_replace(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("experiment")
		// Told apart by the creation time: a server may give the id of an
		// experiment that is gone to the next one.
		anotherExperiment := statecheck.CompareValue(compare.ValuesDiffer())
		var before, after, unset string
		var first, second held
		var firstID, secondID string

		if s.target.Server.HasWorkspaces() {
			other := s.target.Workspace(t)
			inWorkspace := func(workspace string) string {
				return s.provider + experimentBlock("this", fmt.Sprintf("name = %q", name), fmt.Sprintf("workspace = %q", workspace))
			}
			before, after = inWorkspace(s.workspace), inWorkspace(other)
			first, second = held{name: name, workspace: s.workspace}, held{name: name, workspace: other}
		} else {
			before = s.experiment(name, `artifact_location = "s3://tfacc-bucket/before"`)
			after = s.experiment(name, `artifact_location = "s3://tfacc-bucket/after"`)
			unset = s.experiment(name)
			first = held{name: name, workspace: s.workspace, location: "s3://tfacc-bucket/before"}
			second = held{name: name, workspace: s.workspace, location: "s3://tfacc-bucket/after"}
		}

		steps := []resource.TestStep{
			{
				Config: before,
				ConfigStateChecks: []statecheck.StateCheck{
					s.serverHolds(experimentAddress, first),
					anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
					rememberID(experimentAddress, &firstID),
				},
			},
			{
				Config:           after,
				ConfigPlanChecks: preApply(planned(plancheck.ResourceActionReplace)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.serverHolds(experimentAddress, second),
					anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
					rememberID(experimentAddress, &secondID),
				},
				Check: func(*terraform.State) error {
					return s.replaced(t.Context(), first.workspace, second.workspace, firstID, name)
				},
			},
		}
		if unset != "" {
			// A location that leaves the configuration stays what it is:
			// the server would not change it, and a replacement nobody
			// asked for would empty the experiment.
			steps = append(steps, resource.TestStep{
				Config:            unset,
				ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
				ConfigStateChecks: []statecheck.StateCheck{s.serverHolds(experimentAddress, second)},
			})
		}
		steps = append(steps, resource.TestStep{
			PreConfig: func() {
				do(t, "delete", s.in(second.workspace).DeleteExperiment(t.Context(), secondID))
			},
			Config:           before,
			ConfigPlanChecks: preApply(planned(plancheck.ResourceActionReplace)),
			ConfigStateChecks: []statecheck.StateCheck{
				s.serverHolds(experimentAddress, first),
				anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
			},
			Check: func(*terraform.State) error {
				return s.replaced(t.Context(), second.workspace, first.workspace, secondID, name)
			},
		})
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			// In the workspace the last state names.
			CheckDestroy: s.checkDestroyed,
			Steps:        steps,
		})
	})
}

// replaced asks the server what became of an experiment that was replaced:
// it is still there, as a tombstone. Where its successor lives in the same
// workspace, that one has the name; otherwise the name is free there.
func (s site) replaced(ctx context.Context, from, to, id, name string) error {
	if from == to {
		return s.leftAsTombstone(ctx, from, id, name)
	}
	return s.tombstoned(ctx, from, id, name)
}

// Changes behind Terraform's back: another name, other tags, a tag too
// many, and in the end the experiment deleted. Each shows in the plan and
// is undone by the apply; a tag of MLflow's own namespace is none of
// Terraform's business and shows nowhere.
func TestAccExperimentResource_drift(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("experiment")
		config := s.experiment(name, `tags = { team = "a", keep = "this" }`)
		want := held{name: name, tags: map[string]string{"team": "a", "keep": "this"}}
		sameID := statecheck.CompareValue(compare.ValuesSame())
		var id string
		lifecycle := tfjsonpath.New("lifecycle_stage")

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.checkDestroyed,
			Steps: []resource.TestStep{
				{
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, want),
						sameID.AddStateValue(experimentAddress, idPath),
						rememberID(experimentAddress, &id),
					},
				},
				{
					// What the UI does when somebody writes a description.
					PreConfig: func() {
						do(t, "set the description", s.server().SetExperimentTag(t.Context(), id, "mlflow.note.content", "written in the UI"))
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
						do(t, "rename", server.RenameExperiment(t.Context(), id, name+"-renamed-in-the-ui"))
						do(t, "change a tag", server.SetExperimentTag(t.Context(), id, "team", "z"))
						do(t, "add a tag", server.SetExperimentTag(t.Context(), id, "added", "behind the back"))
						do(t, "remove a tag", server.DeleteExperimentTag(t.Context(), id, "keep"))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{PostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(experimentAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(experimentAddress, tfjsonpath.New("name"), knownvalue.StringExact(name)),
						plancheck.ExpectKnownValue(experimentAddress, tfjsonpath.New("tags"), knownvalue.MapExact(
							map[string]knownvalue.Check{"team": knownvalue.StringExact("a"), "keep": knownvalue.StringExact("this")})),
					}},
					ExpectNonEmptyPlan: true,
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr(experimentAddress, "name", name+"-renamed-in-the-ui"),
						resource.TestCheckResourceAttr(experimentAddress, "tags.%", "2"),
						resource.TestCheckResourceAttr(experimentAddress, "tags.team", "z"),
						resource.TestCheckResourceAttr(experimentAddress, "tags.added", "behind the back"),
					),
				},
				{
					Config: config,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectNonEmptyPlan(),
						plancheck.ExpectResourceAction(experimentAddress, plancheck.ResourceActionUpdate),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						// The apply that removed the tag somebody added
						// left the one of the UI alone.
						s.serverHolds(experimentAddress, held{name: name, tags: want.tags, untouched: map[string]string{
							"mlflow.note.content": "written in the UI",
						}}),
						sameID.AddStateValue(experimentAddress, idPath),
					},
				},
				{
					// Deleted as the UI and the CLI delete: the experiment
					// stays, marked, under its name.
					PreConfig: func() {
						do(t, "delete", s.server().DeleteExperiment(t.Context(), id))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{PostRefresh: []plancheck.PlanCheck{
						// The refresh kept it in the state, as deleted, and
						// the plan brings it back in place.
						plancheck.ExpectResourceAction(experimentAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(experimentAddress, lifecycle, knownvalue.StringExact(client.StageActive)),
					}},
					ExpectNonEmptyPlan: true,
					Check:              resource.TestCheckResourceAttr(experimentAddress, "lifecycle_stage", client.StageDeleted),
				},
				{
					Config:           config,
					ConfigPlanChecks: preApply(planned(plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, want),
						sameID.AddStateValue(experimentAddress, idPath),
					},
				},
			},
		})
	})
}

// Destroy, and create again under the same name. MLflow keeps a deleted
// experiment and its name; the second create works because the provider
// renamed the first one before deleting it.
func TestAccExperimentResource_recreate(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("experiment")
		config := s.experiment(name)
		// Not the ids: a server may give the id of an experiment that is
		// gone to the next one. The creation time tells two experiments
		// apart.
		anotherExperiment := statecheck.CompareValue(compare.ValuesDiffer())
		var firstID string

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.checkDestroyed,
			Steps: []resource.TestStep{
				{
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name}),
						anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
						rememberID(experimentAddress, &firstID),
					},
				},
				{
					Config:  config,
					Destroy: true,
					Check: func(*terraform.State) error {
						return s.tombstoned(t.Context(), s.workspace, firstID, name)
					},
				},
				{
					Config:           config,
					ConfigPlanChecks: preApply(planned(plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name}),
						anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
					},
					Check: func(*terraform.State) error {
						// The first one is still what the destroy made of it.
						return s.leftAsTombstone(t.Context(), s.workspace, firstID, name)
					},
				},
			},
		})
	})
}

// A name that an experiment holds which Terraform did not create: the
// create fails and says how to import the holder, and what it says works.
// The holder is active first and deleted then. A deleted experiment that
// is imported is restored by the next apply, under its name; a user who is
// not an administrator may read and import the experiment of another, and
// is told that it may not restore it.
func TestAccExperimentResource_nameConflict(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("experiment")
		config := s.experiment(name, `tags = { team = "a" }`)
		holder := s.create(t, name)
		importID := s.printedImportID(holder)
		// As printed, with what follows it for a user of the other CLI.
		command := "terraform import mlflow_experiment.<name> " + importID + " <name> is the name of this resource " +
			"block. With OpenTofu the command is `tofu import`, with the same arguments."

		restored := resource.TestStep{
			Config:           config,
			ConfigPlanChecks: preApply(planned(plancheck.ResourceActionUpdate)),
			ConfigStateChecks: []statecheck.StateCheck{
				s.serverHolds(experimentAddress, held{name: name, tags: map[string]string{"team": "a"}}),
				statecheck.ExpectKnownValue(experimentAddress, idPath, knownvalue.StringExact(holder)),
			},
		}
		// What ends the test: the destroy of the framework, or for a user who
		// may not destroy the experiment, leaving it without one.
		var leave []resource.TestStep
		checkDestroy := s.checkDestroyed
		if s.nonAdmin {
			restored = resource.TestStep{
				Config:      config,
				ExpectError: acctest.ErrorPattern("Cannot restore the experiment"),
			}
			leave = []resource.TestStep{
				{
					// A destroy would have to restore it too, to free its
					// name, and says that it may not.
					Config:  config,
					Destroy: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf(
						"The experiment %s was deleted on the server and still holds its name, %q.", holder, name)),
				},
				{
					Config: s.provider + "removed {\n  from = mlflow_experiment.this\n  lifecycle {\n    destroy = false\n  }\n}\n",
				},
			}
			// What the provider's user may not touch is as the second
			// client left it: deleted, under its name.
			checkDestroy = func(*terraform.State) error {
				if got := s.experimentWithID(t, holder); got.Name != name || got.LifecycleStage != client.StageDeleted {
					return fmt.Errorf("the experiment of another user was changed: %+v", got)
				}
				return nil
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             checkDestroy,
			Steps: append([]resource.TestStep{
				{
					Config: config,
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"An experiment named %q already exists with the id %s. The provider does not take over an "+
							"experiment it did not create. To manage it here, import it: %s", name, holder, command)),
				},
				{
					PreConfig: func() {
						got := s.experimentWithID(t, holder)
						if got.Name != name || got.LifecycleStage != client.StageActive || len(got.Tags) != 0 {
							t.Fatalf("the create that failed changed the holder of the name: %+v", got)
						}
						do(t, "delete the holder", s.server().DeleteExperiment(t.Context(), holder))
					},
					Config: config,
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"An experiment named %q exists with the id %s and is deleted. MLflow keeps a deleted "+
							"experiment, and with it its name, until it is removed for good. To manage that "+
							"experiment here, import it: %s", name, holder, command)),
				},
				{
					// The ID of the command in the two errors, as printed.
					Config:             config,
					ResourceName:       experimentAddress,
					ImportState:        true,
					ImportStateId:      importID,
					ImportStatePersist: true,
				},
				restored,
			}, leave...),
		})
	})
}

// An experiment that holds a run, a trace or a logged model is not
// destroyed and not replaced, unless force_destroy says so. A run counts
// when it is deleted too: it comes back with its experiment. A refusal
// changes nothing on the server.
func TestAccExperimentResource_forceDestroy(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		withRun, withTrace, withModel := acctest.RandomName("experiment"), acctest.RandomName("experiment"),
			acctest.RandomName("experiment")
		const runs, traces, models = "mlflow_experiment.runs", "mlflow_experiment.traces", "mlflow_experiment.models"
		all := func(more ...string) string {
			return s.provider + experimentBlock("runs", s.lines(withRun, more...)...) +
				experimentBlock("traces", s.lines(withTrace, more...)...) +
				experimentBlock("models", s.lines(withModel, more...)...)
		}
		// A replacement takes the way of a destroy. What forces one
		// depends on the server, as in the test of the replacement.
		replacing := s.provider + experimentBlock("traces", s.lines(withTrace)...) +
			experimentBlock("models", s.lines(withModel)...)
		if s.target.Server.HasWorkspaces() {
			replacing += experimentBlock("runs",
				fmt.Sprintf("name = %q", withRun), fmt.Sprintf("workspace = %q", s.target.Workspace(t)))
		} else {
			replacing += experimentBlock("runs", s.lines(withRun, `artifact_location = "s3://tfacc-bucket/elsewhere"`)...)
		}
		refused := func(name, kind string) string {
			return acctest.ErrorPattern(fmt.Sprintf(
				"The experiment %q holds at least one %s and force_destroy is false.", name, kind)).String()
		}
		var runsID, tracesID, modelsID, run string
		unchanged := func() {
			for id, name := range map[string]string{runsID: withRun, tracesID: withTrace, modelsID: withModel} {
				if got := s.experimentWithID(t, id); got.Name != name || got.LifecycleStage != client.StageActive {
					t.Fatalf("a destroy that was refused changed the experiment %s: %+v", id, got)
				}
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.checkDestroyed,
			Steps: []resource.TestStep{
				{
					Config: all(),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(runs, held{name: withRun}),
						s.serverHolds(traces, held{name: withTrace}),
						s.serverHolds(models, held{name: withModel}),
						rememberID(runs, &runsID),
						rememberID(traces, &tracesID),
						rememberID(models, &modelsID),
					},
				},
				{
					PreConfig: func() {
						var err error
						run, err = s.server().CreateRun(t.Context(), runsID)
						do(t, "create a run", err)
						_, err = s.server().CreateTrace(t.Context(), tracesID)
						do(t, "create a trace", err)
						// Without a run, so that only the question about
						// logged models finds it.
						_, err = s.server().CreateLoggedModel(t.Context(), modelsID)
						do(t, "create a logged model", err)
					},
					Config:  all(),
					Destroy: true,
					// All three are refused; Terraform reports them in any
					// order.
					ExpectError: inAnyOrder(refused(withRun, "run"), refused(withTrace, "trace"), refused(withModel, "logged model")),
				},
				{
					// The run is deleted now, as the UI deletes one, and
					// the experiment holds no other.
					PreConfig: func() {
						unchanged()
						do(t, "delete the run", s.server().DeleteRun(t.Context(), run))
					},
					Config:      replacing,
					ExpectError: regexp.MustCompile(refused(withRun, "run")),
				},
				{
					PreConfig: unchanged,
					Config:    all(`force_destroy = true`),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(runs, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(traces, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(models, plancheck.ResourceActionUpdate),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(runs, held{name: withRun}),
						s.serverHolds(traces, held{name: withTrace}),
						s.serverHolds(models, held{name: withModel}),
					},
				},
			},
		})
	})
}

// An experiment that was removed for good, as `mlflow gc` does on the
// server, is planned to be created again: first while the server answers
// that there is no such experiment, and then, because a server on SQLite
// gives its id to the next experiment anybody creates, while the id
// belongs to a stranger. The provider must not take that one for its own,
// rename it and write its tags.
func TestAccExperimentResource_removedForGood(t *testing.T) {
	places := map[acctest.Server][]place{
		acctest.Plain:  {{name: "plain", server: acctest.Plain}},
		acctest.Auth:   {{name: "admin", server: acctest.Auth}},
		acctest.AuthWS: {{name: "default-workspace", server: acctest.AuthWS}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		name, stranger := acctest.RandomName("experiment"), acctest.RandomName("stranger")
		config := s.experiment(name, `tags = { team = "a" }`)
		anotherExperiment := statecheck.CompareValue(compare.ValuesDiffer())
		var id, strangerID string

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.checkDestroyed,
			Steps: []resource.TestStep{
				{
					Config: config,
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name, tags: map[string]string{"team": "a"}}),
						anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
						rememberID(experimentAddress, &id),
					},
				},
				{
					// Only planned: the state keeps the id for the step
					// that follows.
					PreConfig: func() {
						do(t, "delete", s.server().DeleteExperiment(t.Context(), id))
						s.target.RemoveForGood(t, id)
						if _, err := s.server().GetExperiment(t.Context(), id); !client.IsNotFound(err) {
							t.Fatalf("the experiment %s after its removal for good: %v, want it gone", id, err)
						}
					},
					Config:   config,
					PlanOnly: true,
					ConfigPlanChecks: resource.ConfigPlanChecks{
						PostApplyPostRefresh: planned(plancheck.ResourceActionCreate),
					},
					ExpectNonEmptyPlan: true,
				},
				{
					PreConfig: func() {
						// The servers of this test keep their experiments in
						// SQLite, and no other test runs meanwhile.
						if strangerID = s.create(t, stranger); strangerID != id {
							t.Fatalf("the next experiment got the id %s and not %s, the one that was freed; the "+
								"test no longer shows what the provider does with an id that was given away",
								strangerID, id)
						}
					},
					Config:           config,
					ConfigPlanChecks: preApply(planned(plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name, tags: map[string]string{"team": "a"}}),
						anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
					},
					Check: func(*terraform.State) error {
						got := s.experimentWithID(t, strangerID)
						if got.Name != stranger || got.LifecycleStage != client.StageActive || len(got.Tags) != 0 {
							return fmt.Errorf("the experiment that got the freed id was changed: %+v", got)
						}
						return nil
					},
				},
			},
		})
	})
}

// A name as long as the database column, on PostgreSQL, which refuses a
// longer one where SQLite stores it: the experiment can be created, and
// it can be destroyed, which takes a new name that is cut to fit. One
// character more is refused before anything is sent.
func TestAccExperimentResource_longName(t *testing.T) {
	places := map[acctest.Server][]place{
		acctest.AuthWSPG: {{name: "default-workspace", server: acctest.AuthWSPG}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		name := acctest.RandomName("experiment")
		name += strings.Repeat("n", 256-len(name))

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy: func(state *terraform.State) error {
				id := state.RootModule().Resources[experimentAddress].Primary.ID
				if length := len(tombstone(name, id)); length != 256 {
					return fmt.Errorf("the test expects a tombstone name of %d characters, want 256", length)
				}
				return s.checkDestroyed(state)
			},
			Steps: []resource.TestStep{
				{
					Config:      s.experiment(name + "n"),
					ExpectError: acctest.ErrorPattern("Attribute name UTF-8 character count must be between 1 and 256, got: 257"),
				},
				{
					Config:            s.experiment(name),
					ConfigStateChecks: []statecheck.StateCheck{s.serverHolds(experimentAddress, held{name: name})},
				},
			},
		})
	})
}

// Renaming onto a name that is taken. MLflow answers with the error of its
// database, another one for each database; the provider says who holds the
// name, and whether the holder is deleted.
func TestAccExperimentResource_renameOntoATakenName(t *testing.T) {
	places := map[acctest.Server][]place{
		acctest.Plain:    {{name: "plain", server: acctest.Plain}},
		acctest.AuthWSPG: {{name: "default-workspace", server: acctest.AuthWSPG}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		name, taken := acctest.RandomName("experiment"), acctest.RandomName("taken")
		holder := s.create(t, taken)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.checkDestroyed,
			Steps: []resource.TestStep{
				{
					Config:            s.experiment(name),
					ConfigStateChecks: []statecheck.StateCheck{s.serverHolds(experimentAddress, held{name: name})},
				},
				{
					Config: s.experiment(taken),
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"cannot be renamed to %q: that name belongs to the experiment %s. Choose another name.", taken, holder)),
				},
				{
					PreConfig: func() {
						do(t, "delete the holder", s.server().DeleteExperiment(t.Context(), holder))
					},
					Config: s.experiment(taken),
					ExpectError: acctest.ErrorPatternWithoutSQL(fmt.Sprintf(
						"cannot be renamed to %q: that name belongs to the experiment %s, which is deleted.", taken, holder)),
				},
				{
					// Nothing of the two attempts stuck.
					Config:            s.experiment(name),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.serverHolds(experimentAddress, held{name: name})},
				},
			},
		})
	})
}

// The workspace of an experiment is kept in the state. When the provider
// is pointed at another workspace, the experiment is still read where it
// is, and the plan says that it would be replaced: it is not looked for in
// the new workspace, found missing, dropped from the state and created a
// second time.
func TestAccExperimentResource_providerWorkspace(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	s := site{target: target, admin: target.Client(t)}
	first, second := target.Workspace(t), target.Workspace(t)
	name := acctest.RandomName("experiment")
	providerIn := func(workspace string) string {
		return acctest.ProviderBlock{
			TrackingURI: target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: workspace,
		}.String()
	}
	unnamed := experimentBlock("this", fmt.Sprintf("name = %q", name))
	anotherExperiment := statecheck.CompareValue(compare.ValuesDiffer())
	var firstID string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(state *terraform.State) error {
			return s.tombstoned(t.Context(), second, state.RootModule().Resources[experimentAddress].Primary.ID, name)
		},
		Steps: []resource.TestStep{
			{
				Config: providerIn(first) + unnamed,
				ConfigStateChecks: []statecheck.StateCheck{
					s.serverHolds(experimentAddress, held{name: name, workspace: first}),
					anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
					rememberID(experimentAddress, &firstID),
				},
			},
			{
				Config:           providerIn(second) + unnamed,
				ConfigPlanChecks: preApply(planned(plancheck.ResourceActionReplace)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.serverHolds(experimentAddress, held{name: name, workspace: second}),
					anotherExperiment.AddStateValue(experimentAddress, creationTimePath),
				},
				Check: func(*terraform.State) error {
					return s.tombstoned(t.Context(), first, firstID, name)
				},
			},
			{
				// A workspace the server does not have, as a misspelt
				// MLFLOW_WORKSPACE gives every experiment at once: the plan
				// fails, where an apply would destroy the experiment and
				// then fail to create it. The step after this one finds it
				// as it was.
				Config: providerIn("tfacc-no-such-workspace") + unnamed,
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("The provider is configured for the workspace %q, "+
					"which the MLflow server at %s does not have. This experiment lives in the workspace %q",
					"tfacc-no-such-workspace", target.URL, second)),
			},
			{
				// A resource that names its workspace does not care where
				// the provider works.
				Config: providerIn(first) + experimentBlock("this",
					fmt.Sprintf("name = %q", name), fmt.Sprintf("workspace = %q", second)),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
				ConfigStateChecks: []statecheck.StateCheck{
					s.serverHolds(experimentAddress, held{name: name, workspace: second}),
				},
			},
		},
	})
}

// What a server cannot do, and what MLflow cannot store, is said when the
// plan is made, or the import.
func TestAccExperimentResource_refused(t *testing.T) {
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
			name: "a workspace on a server with the auth app and without workspaces", server: acctest.Auth,
			line:      `workspace = "team-b"`,
			wantError: `workspace is set to "team-b", and the MLflow server at %s runs without workspaces.`,
		},
		{
			name: "an artifact location on a server with workspaces", server: acctest.AuthWS,
			line:      `artifact_location = "s3://tfacc-bucket/place"`,
			wantError: "The MLflow server at %s runs with workspaces. It then stores the artifacts of every experiment",
		},
		{
			// What `owner = var.owner` is when the variable is null.
			name: "a tag without a value", server: acctest.Plain,
			line:      `tags = { team = "a", owner = null }`,
			wantError: "Null Map Value",
		},
		{
			name: "an import ID with a workspace on a server without workspaces", server: acctest.Plain,
			line: `tags = { team = "a" }`, importID: "team-a/1",
			wantError: `The import ID "team-a/1" names the workspace "team-a", and the MLflow server at %s runs without workspaces.`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := acctest.Use(t, tc.server)
			name := acctest.RandomName("experiment")
			wantError := tc.wantError
			if strings.Contains(wantError, "%s") {
				wantError = fmt.Sprintf(wantError, target.URL)
			}
			step := resource.TestStep{
				Config:      target.ProviderConfig() + experimentBlock("this", fmt.Sprintf("name = %q", name), tc.line),
				ExpectError: acctest.ErrorPattern(wantError),
			}
			if tc.importID != "" {
				step.ResourceName, step.ImportState, step.ImportStateId = experimentAddress, true, tc.importID
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				Steps:                    []resource.TestStep{step},
			})
			// Refused before anything was sent.
			if found, err := target.Client(t).GetExperimentByName(t.Context(), name); !client.IsNotFound(err) {
				t.Errorf("the experiment was created all the same: %+v, %v", found, err)
			}
		})
	}
}

// A server that the apply itself starts is not there when the plan is
// made. The plan of a new experiment goes on without it and leaves the
// workspace open; Terraform plans the experiment once more during the
// apply, when the server answers, and what the plan left open is settled
// before the create.
func TestAccExperimentResource_serverStartedByTheApply(t *testing.T) {
	for _, server := range []acctest.Server{acctest.Plain, acctest.AuthWS} {
		t.Run(string(server), func(t *testing.T) {
			target := acctest.Use(t, server)
			later, start := target.StartedLater(t)
			s := place{server: server}.open(t, target)
			// Without retries: the plan would wait through them for a
			// server that is known not to answer.
			s.provider = strings.Replace(later.ProviderConfig(), "{\n", "{\n  max_retries = 0\n", 1)
			name := acctest.RandomName("experiment")

			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: acctest.ProviderFactories(),
				CheckDestroy:             s.checkDestroyed,
				Steps: []resource.TestStep{{
					Config: s.experiment(name, `tags = { team = "a" }`),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(experimentAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectUnknownValue(experimentAddress, tfjsonpath.New("workspace")),
						// The plan is made; now the server comes up.
						planCheck(start),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name, tags: map[string]string{"team": "a"}}),
					},
				}},
			})
		})
	}
}

// A user who is not an administrator can read and import the experiment of
// somebody else, and is told in words it can act on that it may neither
// change nor destroy it.
func TestAccExperimentResource_notOwned(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	s := place{server: acctest.Auth, nonAdmin: true}.open(t, target)
	name := acctest.RandomName("experiment")
	owned := s.create(t, name)
	const refusal = "The server refuses this to the provider's user."

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			if got := s.experimentWithID(t, owned); got.Name != name || got.LifecycleStage != client.StageActive || len(got.Tags) != 0 {
				return fmt.Errorf("the experiment of another user was changed: %+v", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config:             s.experiment(name),
				ResourceName:       experimentAddress,
				ImportState:        true,
				ImportStateId:      owned,
				ImportStatePersist: true,
			},
			{
				Config:   s.experiment(name),
				PlanOnly: true,
			},
			{
				Config:      s.experiment(name, `tags = { team = "a" }`),
				ExpectError: acctest.ErrorPattern(refusal),
			},
			{
				Config:      s.experiment(name),
				Destroy:     true,
				ExpectError: acctest.ErrorPattern(refusal),
			},
			{
				// Out of the state without a destroy, which the user may
				// not do.
				Config: s.provider + "removed {\n  from = mlflow_experiment.this\n  lifecycle {\n    destroy = false\n  }\n}\n",
			},
		},
	})
}

// On a server with workspaces a user who is not an administrator manages the
// experiments it created and cannot even read any other: one of somebody
// else is refused in the same words as one that does not exist, which is
// why an experiment that is gone does not read as gone there.
func TestAccExperimentResource_memberOfAWorkspace(t *testing.T) {
	inPlaces(t, asMember(), func(t *testing.T, s site) {
		name, foreign := acctest.RandomName("experiment"), acctest.RandomName("experiment")
		owned := s.create(t, foreign)
		const refusal = "The server refuses this to the provider's user."
		refused := func(id string) resource.TestStep {
			return resource.TestStep{
				Config:        s.experiment(name),
				ResourceName:  experimentAddress,
				ImportState:   true,
				ImportStateId: s.importID(id),
				ExpectError:   acctest.ErrorPattern(refusal),
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.checkDestroyed,
			Steps: []resource.TestStep{
				refused(owned),
				refused("999999"),
				{
					Config: s.experiment(name, `tags = { team = "a" }`),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name, tags: map[string]string{"team": "a"}}),
					},
				},
				{
					Config:           s.experiment(name, `tags = { team = "b" }`),
					ConfigPlanChecks: preApply(planned(plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.serverHolds(experimentAddress, held{name: name, tags: map[string]string{"team": "b"}}),
					},
				},
				{
					ResourceName:      experimentAddress,
					ImportState:       true,
					ImportStateIdFunc: func(*terraform.State) (string, error) { return s.importID(s.idOf(t, name)), nil },
					ImportStateVerify: true,
				},
			},
		})
	})
}

// The example of the docs has to work as it is printed there.
func TestAccExperimentResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_experiment/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	const archive = "mlflow_experiment.archive"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.checkDestroyed,
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigStateChecks: []statecheck.StateCheck{
				s.serverHolds(experimentAddress, held{
					name: "fraud-detection",
					tags: map[string]string{"team": "risk", "mlflow.note.content": "Models that score card payments."},
				}),
				s.serverHolds(archive, held{
					name: "fraud-detection-archive", location: "s3://example-artifacts/fraud-detection",
				}),
				statecheck.ExpectKnownValue(archive, tfjsonpath.New("force_destroy"), knownvalue.Bool(false)),
			},
		}},
	})
}
