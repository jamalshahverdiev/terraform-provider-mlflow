package provider_test

import (
	"fmt"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// aliasLines returns the attributes of an alias of this site: the model,
// the alias, the version, and the workspace where the site names one.
func (s site) aliasLines(name, alias string, version int64, more ...string) []string {
	return s.lines(name, append([]string{fmt.Sprintf("alias = %q", alias), fmt.Sprintf("version = %d", version)}, more...)...)
}

// alias is a configuration with the provider block and the one alias most
// tests manage, of a registered model that Terraform does not manage.
func (s site) alias(name, alias string, version int64) string {
	return s.provider + block(aliasType, "this", s.aliasLines(name, alias, version)...)
}

// aliasIsolation checks the entire alias map and each version of the fixture
// through the second client. Zero means that Terraform's champion is absent.
func (s site) aliasIsolation(t *testing.T, name string, champion, external int64) resource.TestCheckFunc {
	want := map[string]int64{"external": external}
	if champion != 0 {
		want["champion"] = champion
	}
	return func(*terraform.State) error {
		server := s.server()
		model, err := server.GetRegisteredModel(t.Context(), name)
		if err != nil {
			return fmt.Errorf("the registered model %q on the server: %w", name, err)
		}
		if !maps.Equal(model.Aliases, want) {
			return fmt.Errorf("the registered model %q has aliases %v, want %v", name, model.Aliases, want)
		}
		if model.LatestVersion != 3 {
			return fmt.Errorf("the registered model %q has newest version %d, want 3", name, model.LatestVersion)
		}
		for version := int64(1); version <= 3; version++ {
			got, err := server.GetModelVersion(t.Context(), name, version)
			if err != nil {
				return fmt.Errorf("version %d of the registered model %q: %w", version, name, err)
			}
			if got.Name != name || got.Version != version || got.Source != versionSource {
				return fmt.Errorf("version %d of the registered model %q changed: %+v", version, name, got)
			}
		}
		return nil
	}
}

// Create, an empty plan after apply and after a refresh, import, the move
// to another version in place, destroy, and create again under the same
// name. An alias of the same model managed outside Terraform and every
// version of the model must survive each operation.
func TestAccRegisteredModelAliasResource_basic(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("model")
		s.modelWithVersions(t, name, 3)
		do(t, "set an external alias", s.asOwner().SetRegisteredModelAlias(t.Context(), name, "external", 3))
		importID := func(*terraform.State) (string, error) { return s.importID(name + "/champion"), nil }

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy: resource.ComposeTestCheckFunc(
				s.modelsDestroyed,
				s.aliasIsolation(t, name, 0, 3),
			),
			Steps: []resource.TestStep{
				{
					Config:           s.alias(name, "champion", 1),
					ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1}),
					},
					Check: s.aliasIsolation(t, name, 1, 3),
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
					Check: s.aliasIsolation(t, name, 1, 3),
				},
				{
					// An alias has no id: its own name tells which resource
					// of the state the import is compared with.
					ResourceName:                         aliasAddress,
					ImportState:                          true,
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "alias",
					ImportStateIdFunc:                    importID,
				},
				{
					// The same import as a block of the configuration: the
					// plan that imports has nothing else to do.
					PreConfig: func() {
						do(t, "check the registry after CLI import", s.aliasIsolation(t, name, 1, 3)(nil))
					},
					ResourceName:      aliasAddress,
					ImportState:       true,
					ImportStateKind:   resource.ImportBlockWithID,
					ImportStateIdFunc: importID,
				},
				{
					// The promotion of a version.
					PreConfig: func() {
						do(t, "check the registry after import block", s.aliasIsolation(t, name, 1, 3)(nil))
					},
					Config:           s.alias(name, "champion", 2),
					ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 2}),
					},
					Check: s.aliasIsolation(t, name, 2, 3),
				},
				{
					Config:  s.alias(name, "champion", 2),
					Destroy: true,
					Check:   s.aliasIsolation(t, name, 0, 3),
				},
				{
					// And created again under the same name.
					Config:           s.alias(name, "champion", 2),
					ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 2}),
					},
					Check: s.aliasIsolation(t, name, 2, 3),
				},
			},
		})
	})
}

// A change of what an alias is replaces it: another alias name, another
// model, and on a server with workspaces another workspace. The alias it
// was is gone from where it was.
func TestAccRegisteredModelAliasResource_replace(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		first, second := acctest.RandomName("model"), acctest.RandomName("model")
		s.modelWithVersions(t, first, 1)
		s.modelWithVersions(t, second, 1)
		without := func(name string) func(*terraform.State) error {
			return func(*terraform.State) error {
				if got := s.aliasesOf(t, name); len(got) != 0 {
					return fmt.Errorf("the registered model %q has the aliases %v, want none", name, got)
				}
				return nil
			}
		}
		steps := []resource.TestStep{
			{
				Config: s.alias(first, "champion", 1),
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: first, alias: "champion", version: 1}),
				},
			},
			{
				Config:           s.alias(first, "challenger", 1),
				ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionReplace)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: first, alias: "challenger", version: 1}),
				},
				Check: func(*terraform.State) error {
					return s.aliasGone(t.Context(), s.workspace, first, "champion")
				},
			},
			{
				Config:           s.alias(second, "challenger", 1),
				ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionReplace)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: second, alias: "challenger", version: 1}),
				},
				Check: without(first),
			},
		}
		if s.target.Server.HasWorkspaces() {
			// A model of the same name in another workspace is another
			// model, and its alias another alias.
			elsewhere := site{target: s.target, admin: s.admin, owner: s.owner, workspace: s.target.Workspace(t)}
			elsewhere.modelWithVersions(t, second, 1)
			steps = append(steps, resource.TestStep{
				Config: s.provider + block(aliasType, "this", fmt.Sprintf("name = %q", second),
					`alias = "challenger"`, `version = 1`, fmt.Sprintf("workspace = %q", elsewhere.workspace)),
				ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionReplace)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: second, alias: "challenger", version: 1, workspace: elsewhere.workspace}),
				},
				Check: without(second),
			})
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps:                    steps,
		})
	})
}

// Changes behind Terraform's back. An alias that somebody moved to another
// version is moved back; one that somebody deleted is created again.
// Changes to an unrelated alias are left to its owner.
func TestAccRegisteredModelAliasResource_drift(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("model")
		s.modelWithVersions(t, name, 3)
		do(t, "set an external alias", s.asOwner().SetRegisteredModelAlias(t.Context(), name, "external", 3))
		config := s.alias(name, "champion", 1)
		want := heldAlias{name: name, alias: "champion", version: 1}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy: resource.ComposeTestCheckFunc(
				s.modelsDestroyed,
				s.aliasIsolation(t, name, 0, 2),
			),
			Steps: []resource.TestStep{
				{
					Config:            config,
					ConfigStateChecks: []statecheck.StateCheck{s.aliasIs(aliasAddress, want)},
					Check:             s.aliasIsolation(t, name, 1, 3),
				},
				{
					PreConfig: func() {
						do(t, "move the external alias", s.asOwner().SetRegisteredModelAlias(t.Context(), name, "external", 2))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
					Check: s.aliasIsolation(t, name, 1, 2),
				},
				{
					PreConfig: func() {
						do(t, "move the alias", s.server().SetRegisteredModelAlias(t.Context(), name, "champion", 2))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{PostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(aliasAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectKnownValue(aliasAddress, tfjsonpath.New("version"), knownvalue.Int64Exact(1)),
					}},
					ExpectNonEmptyPlan: true,
					Check: resource.ComposeTestCheckFunc(
						resource.TestCheckResourceAttr(aliasAddress, "version", "2"),
						s.aliasIsolation(t, name, 2, 2),
					),
				},
				{
					Config:            config,
					ConfigPlanChecks:  preApply(plans(aliasAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{s.aliasIs(aliasAddress, want)},
					Check:             s.aliasIsolation(t, name, 1, 2),
				},
				{
					PreConfig: func() {
						do(t, "delete the alias", s.server().DeleteRegisteredModelAlias(t.Context(), name, "champion"))
					},
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: plans(aliasAddress, plancheck.ResourceActionCreate),
					},
					ExpectNonEmptyPlan: true,
					Check:              s.aliasIsolation(t, name, 0, 2),
				},
				{
					Config:            config,
					ConfigPlanChecks:  preApply(plans(aliasAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{s.aliasIs(aliasAddress, want)},
					Check:             s.aliasIsolation(t, name, 1, 2),
				},
			},
		})
	})
}

// What an alias stands on is deleted behind Terraform's back: the version
// it points to, and then its registered model. The version first: the alias
// reads as gone and is planned to be created. The older releases keep
// listing an alias whose version was deleted, and the newest removes it:
// the plan is the same on all of them, and so is the apply, which points
// the alias at a version that exists whether or not the server still lists
// it. Only the lanes of the two older releases meet such an alias on a
// server; the unit tests hold the rule for every release.
//
// Then somebody deletes the model and creates another under its name, with
// an alias of the same name. An alias is known by the name of its model
// and its own, so the state finds that alias; the creation timestamp of
// the model says that it is not the one Terraform made. It is not moved:
// the alias leaves the state, the create that is planned refuses to take
// over what is there and says how to import it, and the import works.
func TestAccRegisteredModelAliasResource_versionOrModelDeleted(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name := acctest.RandomName("model")
		s.modelWithVersions(t, name, 2)
		gone := resource.RefreshPlanChecks{PostRefresh: plans(aliasAddress, plancheck.ResourceActionCreate)}
		importID := s.printedImportID(name + "/champion")
		strangers := func() {
			if got := s.aliasesOf(t, name); len(got) != 1 || got["champion"] != 1 {
				t.Fatalf("the alias of the model somebody else created was changed: %v, want champion for version 1", got)
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config: s.alias(name, "champion", 1),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1}),
					},
				},
				{
					PreConfig: func() {
						do(t, "delete the version of the alias", s.server().DeleteModelVersion(t.Context(), name, 1))
					},
					RefreshState:       true,
					RefreshPlanChecks:  gone,
					ExpectNonEmptyPlan: true,
				},
				{
					// The version the configuration names is gone, and the
					// error says that it is the version.
					Config: s.alias(name, "champion", 1),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The alias %q cannot point to version 1 of the "+
						"registered model %q: the model has no such version; its newest is version 2.", "champion", name)),
				},
				{
					Config:           s.alias(name, "champion", 2),
					ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 2}),
					},
				},
				{
					// Another model under the name, with an alias of the
					// same name for another version. Taken for the alias of
					// the state, it would be planned to move.
					PreConfig: func() {
						do(t, "delete the model of the alias", s.server().DeleteRegisteredModel(t.Context(), name))
						s.modelWithVersions(t, name, 2)
						do(t, "set the alias of the new model", s.asOwner().SetRegisteredModelAlias(t.Context(), name, "champion", 1))
					},
					RefreshState:       true,
					RefreshPlanChecks:  gone,
					ExpectNonEmptyPlan: true,
				},
				{
					PreConfig: strangers,
					Config:    s.alias(name, "champion", 2),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The registered model %q already has the alias %q, "+
						"which points to version 1.", name, "champion")),
				},
				{
					// What the error says works.
					PreConfig:          strangers,
					Config:             s.alias(name, "champion", 2),
					ResourceName:       aliasAddress,
					ImportState:        true,
					ImportStateId:      importID,
					ImportStatePersist: true,
				},
				{
					Config:           s.alias(name, "champion", 2),
					ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 2}),
					},
				},
			},
		})
	})
}

// An alias that exists is not taken over by a create, whatever version it
// points to: MLflow would move it without a word. The error says how to
// import it, and what it says works. Neither is an alias made for a model
// that does not exist, which the error says, or for a prompt, whose alias
// is not imported either; nor, by a user who is not an administrator, for
// the model of somebody else.
func TestAccRegisteredModelAliasResource_notTakenOver(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name, nobody, prompt := acctest.RandomName("model"), acctest.RandomName("nobody"), acctest.RandomName("prompt")
		s.modelWithVersions(t, name, 2)
		s.createModel(t, s.asOwner(), prompt, "", map[string]string{client.PromptTag: "true"})
		// A prompt has versions and aliases as a model has them.
		s.createVersions(t, prompt, 1)
		do(t, "set the alias behind Terraform's back", s.asOwner().SetRegisteredModelAlias(t.Context(), name, "champion", 1))
		do(t, "set the alias of the prompt", s.asOwner().SetRegisteredModelAlias(t.Context(), prompt, "champion", 1))
		importID := s.printedImportID(name + "/champion")
		where := ""
		if s.target.Server.HasWorkspaces() {
			where = fmt.Sprintf(" in the workspace %q", s.workspace)
		}
		steps := []resource.TestStep{
			{
				Config:      s.alias(nobody, "champion", 1),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("The server has no registered model named %q", nobody)),
			},
			{
				Config: s.alias(prompt, "champion", 2),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("%q is a prompt%s, and the alias of a prompt cannot be "+
					"created as the alias of a registered model.", prompt, where)),
			},
			{
				Config:        s.alias(prompt, "champion", 1),
				ResourceName:  aliasAddress,
				ImportState:   true,
				ImportStateId: s.printedImportID(prompt + "/champion"),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("%q is a prompt%s, and the alias of a prompt cannot be "+
					"imported as the alias of a registered model.", prompt, where)),
			},
			{
				// For the same version and for another one alike.
				Config: s.alias(name, "champion", 1),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("The registered model %q already has the alias %q, "+
					"which points to version 1.", name, "champion")),
			},
			{
				Config: s.alias(name, "champion", 2),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("the provider does not take over an alias it did not "+
					"create. To manage it here, import it: terraform import mlflow_registered_model_alias.<name> %s "+
					"<name> is the name of this resource block. With OpenTofu the command is `tofu import`, with the "+
					"same arguments.", importID)),
			},
			{
				PreConfig: func() {
					if got := s.aliasesOf(t, name); len(got) != 1 || got["champion"] != 1 {
						t.Fatalf("the creates that failed changed the aliases of the registered model: %v", got)
					}
					if got := s.aliasesOf(t, prompt); len(got) != 1 || got["champion"] != 1 {
						t.Fatalf("the alias of the prompt was changed: %v", got)
					}
				},
				// The ID of the command in the error, as printed.
				Config:             s.alias(name, "champion", 2),
				ResourceName:       aliasAddress,
				ImportState:        true,
				ImportStateId:      importID,
				ImportStatePersist: true,
			},
			{
				Config:           s.alias(name, "champion", 2),
				ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionUpdate)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 2}),
				},
			},
		}
		if s.nonAdmin {
			foreign := acctest.RandomName("model")
			s.createModel(t, s.server(), foreign, "", nil)
			do(t, "create a version", func() error {
				_, err := s.server().CreateModelVersion(t.Context(), foreign, versionSource)
				return err
			}())
			steps = append([]resource.TestStep{{
				Config:      s.alias(foreign, "champion", 1),
				ExpectError: acctest.ErrorPattern(refusal),
			}}, steps...)
		}
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps:                    steps,
		})
	})
}

// modelAndAlias is a configuration in which Terraform manages a registered
// model and an alias that refers to its name, as the docs recommend.
// lifecycle goes into the block of the alias.
func (s site) modelAndAlias(name string, withAlias bool, lifecycle string) string {
	config := s.provider + block(modelType, "this", s.lines(name, `force_destroy = true`)...)
	if !withAlias {
		return config
	}
	lines := []string{"name = mlflow_registered_model.this.name", `alias = "champion"`, "version = 1"}
	if s.named {
		lines = append(lines, "workspace = mlflow_registered_model.this.workspace")
	}
	if lifecycle != "" {
		lines = append(lines, lifecycle)
	}
	return config + block(aliasType, "this", lines...)
}

// The rename of a registered model that has a managed alias. The name of
// its model is part of what an alias is, so Terraform plans to replace the
// alias, while the server moves it with the model. In the order Terraform
// takes by default the alias is destroyed under the old name, the model
// is renamed, and the alias is created under the new one: one apply, and
// nothing left to do, which the plan the framework makes after every apply
// confirms. Every request of it goes to a model that exists, so it works
// for a member of a workspace as for everybody else.
func TestAccRegisteredModelAliasResource_modelRenamed(t *testing.T) {
	everywhereAndAsMember(t, func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("model"), acctest.RandomName("model")

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config: s.modelAndAlias(name, false, ""),
				},
				{
					PreConfig: func() {
						s.createVersions(t, name, 1)
					},
					Config: s.modelAndAlias(name, true, ""),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1}),
					},
				},
				{
					Config: s.modelAndAlias(renamed, true, ""),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(aliasAddress, plancheck.ResourceActionDestroyBeforeCreate),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: renamed, latest: 1, aliases: map[string]int64{"champion": 1}}),
						s.aliasIs(aliasAddress, heldAlias{name: renamed, alias: "champion", version: 1}),
					},
					Check: func(*terraform.State) error {
						return s.modelGone(t.Context(), s.workspace, name)
					},
				},
			},
		})
	})
}

// The same rename with create_before_destroy on the alias. Terraform then
// renames the model first, and the create of the alias under the new name
// finds the alias there: the server moved it with the model. A create
// takes over nothing, so the apply fails and says how to import the alias.
// The alias is never lost: it is on the server, under the new name, all
// the time. A refresh drops the alias of the old name from the state,
// because its model no longer exists, and the import the error names puts
// the alias back under its new name.
func TestAccRegisteredModelAliasResource_modelRenamedCreateBeforeDestroy(t *testing.T) {
	everywhere(t, func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("model"), acctest.RandomName("model")
		const createFirst = "lifecycle {\n    create_before_destroy = true\n  }"
		onTheServer := func() {
			if got := s.aliasesOf(t, renamed); len(got) != 1 || got["champion"] != 1 {
				t.Fatalf("the renamed registered model has the aliases %v, want champion for version 1", got)
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config: s.modelAndAlias(name, false, ""),
				},
				{
					PreConfig: func() {
						s.createVersions(t, name, 1)
					},
					Config: s.modelAndAlias(name, true, createFirst),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1}),
					},
				},
				{
					Config: s.modelAndAlias(renamed, true, createFirst),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(aliasAddress, plancheck.ResourceActionCreateBeforeDestroy),
					}),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The registered model %q already has the alias %q, "+
						"which points to version 1.", renamed, "champion")),
				},
				{
					// The model has its new name, in the state too, and the
					// alias of the state is the one of a model that is gone.
					PreConfig:    onTheServer,
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{PostRefresh: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(aliasAddress, plancheck.ResourceActionCreate),
					}},
					ExpectNonEmptyPlan: true,
				},
				{
					Config:             s.modelAndAlias(renamed, true, createFirst),
					ResourceName:       aliasAddress,
					ImportState:        true,
					ImportStateId:      s.printedImportID(renamed + "/champion"),
					ImportStatePersist: true,
				},
				{
					PreConfig:        onTheServer,
					Config:           s.modelAndAlias(renamed, true, createFirst),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: renamed, latest: 1, aliases: map[string]int64{"champion": 1}}),
						s.aliasIs(aliasAddress, heldAlias{name: renamed, alias: "champion", version: 1}),
					},
				},
			},
		})
	})
}

// The rename with create_before_destroy as a member of a workspace: a user
// who is not an administrator, on a server with workspaces. The apply fails
// as it does everywhere. The way on is another one: the basic-auth app
// refuses such a user to read a model that does not exist, which the model
// of the old name is, so the refresh that drops the alias elsewhere fails
// here, and says that the alias has to be taken out of the state. Out of
// the state, the alias is imported under the new name.
func TestAccRegisteredModelAliasResource_modelRenamedAsMember(t *testing.T) {
	inPlaces(t, asMember(), func(t *testing.T, s site) {
		name, renamed := acctest.RandomName("model"), acctest.RandomName("model")
		const createFirst = "lifecycle {\n    create_before_destroy = true\n  }"
		onTheServer := func() {
			if got := s.aliasesOf(t, renamed); len(got) != 1 || got["champion"] != 1 {
				t.Fatalf("the renamed registered model has the aliases %v, want champion for version 1", got)
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.modelsDestroyed,
			Steps: []resource.TestStep{
				{
					Config: s.modelAndAlias(name, false, ""),
				},
				{
					PreConfig: func() {
						s.createVersions(t, name, 1)
					},
					Config: s.modelAndAlias(name, true, createFirst),
					ConfigStateChecks: []statecheck.StateCheck{
						s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1}),
					},
				},
				{
					Config: s.modelAndAlias(renamed, true, createFirst),
					ExpectError: acctest.ErrorPattern("On a server with workspaces that refresh is refused to a user who " +
						"is not an administrator, because the old name no longer exists: take the entry out with " +
						"`terraform state rm <address>` instead."),
				},
				{
					// The read of the alias under the old name of its model
					// is refused, and nothing leaves the state.
					PreConfig:    onTheServer,
					RefreshState: true,
					ExpectError: acctest.ErrorPattern("If its registered model is gone, the plans of this resource keep " +
						"failing with this refusal: take the resource out of the state with `terraform state rm " +
						"<address>`, and create or import it again."),
				},
				{
					// Out of the state, as the error says, and imported
					// under the new name of the model.
					PreConfig: func() {
						acctest.StateRm(t, renamed, aliasAddress)
					},
					Config:             s.modelAndAlias(renamed, true, createFirst),
					ResourceName:       aliasAddress,
					ImportState:        true,
					ImportStateId:      s.printedImportID(renamed + "/champion"),
					ImportStatePersist: true,
				},
				{
					PreConfig:        onTheServer,
					Config:           s.modelAndAlias(renamed, true, createFirst),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.modelIs(modelAddress, heldModel{name: renamed, latest: 1, aliases: map[string]int64{"champion": 1}}),
						s.aliasIs(aliasAddress, heldAlias{name: renamed, alias: "champion", version: 1}),
					},
				},
			},
		})
	})
}

// The workspace of an alias is kept in the state. When the provider is
// pointed at another workspace, the alias is still read where it is, and
// the plan says that it would be replaced: it is not looked for in the new
// workspace, found missing, dropped from the state and created a second
// time. A workspace the server does not have fails the plan.
func TestAccRegisteredModelAliasResource_providerWorkspace(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	s := site{target: target, admin: target.Client(t)}
	s.owner = s.admin
	first, second := target.Workspace(t), target.Workspace(t)
	name := acctest.RandomName("model")
	for _, workspace := range []string{first, second} {
		there := s
		there.workspace = workspace
		there.modelWithVersions(t, name, 1)
	}
	providerIn := func(workspace string) string {
		return acctest.ProviderBlock{
			TrackingURI: target.URL, Username: acctest.AdminUsername, Password: acctest.AdminPassword, Workspace: workspace,
		}.String()
	}
	unnamed := block(aliasType, "this", fmt.Sprintf("name = %q", name), `alias = "champion"`, "version = 1")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			return s.aliasGone(t.Context(), second, name, "champion")
		},
		Steps: []resource.TestStep{
			{
				Config: providerIn(first) + unnamed,
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1, workspace: first}),
				},
			},
			{
				Config:           providerIn(second) + unnamed,
				ConfigPlanChecks: preApply(plans(aliasAddress, plancheck.ResourceActionReplace)),
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1, workspace: second}),
				},
				Check: func(*terraform.State) error {
					return s.aliasGone(t.Context(), first, name, "champion")
				},
			},
			{
				// As a misspelt MLFLOW_WORKSPACE gives every alias at once:
				// the plan fails, where an apply would destroy the alias
				// and then fail to create it. The step after this one finds
				// it as it was.
				Config: providerIn("tfacc-no-such-workspace") + unnamed,
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("The provider is configured for the workspace %q, "+
					"which the MLflow server at %s does not have. This alias lives in the workspace %q",
					"tfacc-no-such-workspace", target.URL, second)),
			},
			{
				// A resource that names its workspace does not care where
				// the provider works.
				Config: providerIn(first) + block(aliasType, "this", fmt.Sprintf("name = %q", name),
					`alias = "champion"`, "version = 1", fmt.Sprintf("workspace = %q", second)),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
				ConfigStateChecks: []statecheck.StateCheck{
					s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1, workspace: second}),
				},
			},
		},
	})
}

// A server without workspaces reports the workspace `default` for what it
// holds, and that is what the state shows. A configuration may say so: it
// does when the alias follows the workspace of its model, as the docs
// recommend, and when Terraform generated it from an import. Any other
// workspace is refused when the plan is made.
func TestAccRegisteredModelAliasResource_withoutWorkspaces(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	name := acctest.RandomName("model")
	model := s.provider + block(modelType, "this", fmt.Sprintf("name = %q", name), `workspace = "default"`,
		"force_destroy = true")
	alias := func(workspace string) string {
		return model + block(aliasType, "this", "name = mlflow_registered_model.this.name", `alias = "champion"`,
			"version = 1", "workspace = "+workspace)
	}
	held := []statecheck.StateCheck{
		s.modelIs(modelAddress, heldModel{name: name, latest: 1, aliases: map[string]int64{"champion": 1}}),
		s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1}),
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		// The destroy of the framework plans with this configuration too.
		CheckDestroy: s.modelsDestroyed,
		Steps: []resource.TestStep{
			{
				Config: s.provider + block(aliasType, "this", fmt.Sprintf("name = %q", name), `alias = "champion"`,
					"version = 1", `workspace = "team-a"`),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf(
					`workspace is set to "team-a", and the MLflow server at %s runs without workspaces.`, target.URL)),
			},
			{
				Config:            model,
				ConfigStateChecks: []statecheck.StateCheck{s.modelIs(modelAddress, heldModel{name: name})},
			},
			{
				PreConfig: func() {
					s.createVersions(t, name, 1)
				},
				Config:            alias("mlflow_registered_model.this.workspace"),
				ConfigStateChecks: held,
			},
			{
				// What `terraform plan -generate-config-out` writes for the
				// two of them.
				Config:            alias(`"default"`),
				ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
				ConfigStateChecks: held,
			},
		},
	})
}

// A server that the apply itself starts is not there when the plan is
// made. The plan of a new alias goes on without it and leaves the workspace
// open, and what the plan left open is settled before the create.
func TestAccRegisteredModelAliasResource_serverStartedByTheApply(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	later, start := target.StartedLater(t)
	s := place{server: acctest.Plain}.open(t, target)
	// Without retries: the plan would wait through them for a server that
	// is known not to answer.
	s.provider = strings.Replace(later.ProviderConfig(), "{\n", "{\n  max_retries = 0\n", 1)
	name := acctest.RandomName("model")
	s.modelWithVersions(t, name, 1)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.modelsDestroyed,
		Steps: []resource.TestStep{{
			Config: s.alias(name, "champion", 1),
			ConfigPlanChecks: preApply([]plancheck.PlanCheck{
				plancheck.ExpectResourceAction(aliasAddress, plancheck.ResourceActionCreate),
				plancheck.ExpectUnknownValue(aliasAddress, tfjsonpath.New("workspace")),
				// The plan is made; now the server comes up.
				planCheck(start),
			}),
			ConfigStateChecks: []statecheck.StateCheck{
				s.aliasIs(aliasAddress, heldAlias{name: name, alias: "champion", version: 1}),
			},
		}},
	})
}

// A user who is not an administrator can read and import the alias of a
// registered model of somebody else, and is told in words it can act on
// that it may neither move nor destroy it.
func TestAccRegisteredModelAliasResource_notOwned(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	s := place{server: acctest.Auth, nonAdmin: true}.open(t, target)
	name := acctest.RandomName("model")
	s.createModel(t, s.server(), name, "", nil)
	s.createVersions(t, name, 2)
	do(t, "set the alias of another user's model", s.server().SetRegisteredModelAlias(t.Context(), name, "champion", 1))

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			if got := s.aliasesOf(t, name); len(got) != 1 || got["champion"] != 1 {
				return fmt.Errorf("the aliases of the registered model of another user were changed: %v", got)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config:             s.alias(name, "champion", 1),
				ResourceName:       aliasAddress,
				ImportState:        true,
				ImportStateId:      name + "/champion",
				ImportStatePersist: true,
			},
			{
				Config:   s.alias(name, "champion", 1),
				PlanOnly: true,
			},
			{
				Config:      s.alias(name, "champion", 2),
				ExpectError: acctest.ErrorPattern("Cannot set the alias"),
			},
			{
				// The delete is refused, and the read after it finds the
				// alias where it was.
				Config:      s.alias(name, "champion", 1),
				Destroy:     true,
				ExpectError: acctest.ErrorPattern("Cannot delete the alias"),
			},
			{
				// Out of the state without a destroy, which the user may
				// not do.
				Config: s.provider + removedWithoutDestroy(aliasAddress),
			},
		},
	})
}

// The example of the docs has to work as it is printed there.
func TestAccRegisteredModelAliasResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_registered_model_alias/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Plain)
	s := place{server: acctest.Plain}.open(t, target)
	// The model the example gives aliases to, which a training pipeline
	// registered with its versions.
	const name = "credit-scoring"
	s.modelWithVersions(t, name, 3)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.modelsDestroyed,
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigStateChecks: []statecheck.StateCheck{
				s.aliasIs("mlflow_registered_model_alias.champion", heldAlias{name: name, alias: "champion", version: 2}),
				s.aliasIs("mlflow_registered_model_alias.candidate", heldAlias{name: name, alias: "candidate", version: 3}),
			},
		}},
	})
}
