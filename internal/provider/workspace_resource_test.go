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

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// Create, an empty plan after apply and after a refresh, import, update in
// place of every attribute that can change, the delete mode alone, which
// sends nothing, a replacement by another name, destroy, and create again
// under the same name: the life of a workspace that nothing interferes
// with. The provider goes through a proxy that writes down what it sends.
func TestAccWorkspaceResource_basic(t *testing.T) {
	t.Parallel()
	inPlaces(t, withWorkspaces(), func(t *testing.T, s site) {
		direct := s
		s, sent := s.through(t)
		name, renamed := direct.workspaceName(t), direct.workspaceName(t)
		const first, second = "s3://tfacc-bucket/one", "/mnt/tfacc/two"
		created := s.oneWorkspace(name, `description = "One."`, fmt.Sprintf("default_artifact_root = %q", first))
		bare := s.oneWorkspace(name, `delete_mode = "SET_DEFAULT"`)
		var writesBefore int

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name, &renamed),
			Steps: []resource.TestStep{
				{
					Config:           created,
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, description: "One.", root: first}),
					},
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					// A workspace has no id: the name tells which resource of
					// the state the import is compared with. Nothing is left
					// out of the comparison: the delete mode of an import is
					// the default, which is what the configuration has.
					ResourceName:                         workspaceAddress,
					ImportState:                          true,
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "name",
					ImportStateId:                        name,
				},
				{
					// The same import as a block of the configuration: the
					// plan that imports has nothing else to do.
					ResourceName:    workspaceAddress,
					ImportState:     true,
					ImportStateKind: resource.ImportBlockWithID,
					ImportStateId:   name,
				},
				{
					Config: s.oneWorkspace(name, `description = "Two."`, fmt.Sprintf("default_artifact_root = %q", second),
						`delete_mode = "SET_DEFAULT"`),
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, description: "Two.", root: second, mode: "SET_DEFAULT"}),
					},
				},
				{
					// The description and the root go with their attributes:
					// the server keeps an empty description, which the state
					// reads as none, and plans nothing for.
					Config:           bare,
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, mode: "SET_DEFAULT"}),
					},
					Check: func(*terraform.State) error {
						writesBefore = len(workspaceWrites(sent()))
						return nil
					},
				},
				{
					// The delete mode alone: an update that sends nothing.
					Config:           s.oneWorkspace(name, `delete_mode = "CASCADE"`),
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, mode: "CASCADE"}),
					},
					Check: func(*terraform.State) error {
						if writes := workspaceWrites(sent()); len(writes) != writesBefore {
							return fmt.Errorf("a change of the delete mode alone sent %q", writes[writesBefore:])
						}
						return nil
					},
				},
				{
					// Another name: the server has no rename.
					Config:           s.oneWorkspace(renamed, `description = "Three."`),
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionDestroyBeforeCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: renamed, description: "Three."}),
					},
					Check: s.workspacesGone(&name),
				},
				{
					Config:  s.oneWorkspace(renamed, `description = "Three."`),
					Destroy: true,
					Check:   s.workspacesGone(&renamed),
				},
				{
					// The name is free again, and the workspace under it new.
					Config:           s.oneWorkspace(renamed),
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: renamed}),
					},
				},
			},
		})
		// No request of the provider names what it does not manage, and
		// none names a workspace for a call that is about one.
		for _, write := range workspaceWrites(sent()) {
			if strings.Contains(write, "trace_archival") {
				t.Errorf("the provider sent %q, which names the trace archival configuration", write)
			}
		}
		if len(workspaceWrites(sent())) == 0 {
			t.Error("the proxy saw no write to a workspace; the check of what the provider sends looks in the wrong place")
		}
	})
}

// What somebody changed behind Terraform's back is put back, and what the
// provider does not manage is left as that somebody set it: the trace
// archival configuration of the workspace. A workspace that was deleted on
// the server is created again.
func TestAccWorkspaceResource_drift(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithWorkspaces(), func(t *testing.T, s site) {
		name := s.workspaceName(t)
		config := s.oneWorkspace(name, `description = "Kept."`)
		archival := client.TraceArchivalConfig{Location: "s3://tfacc-bucket/traces", Retention: "30d"}
		want := heldWorkspace{name: name, description: "Kept."}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name),
			Steps: []resource.TestStep{
				{
					Config:            config,
					ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, want)},
				},
				{
					PreConfig: func() {
						description, root := "Changed on the server.", "s3://tfacc-bucket/elsewhere"
						do(t, "change the workspace", s.admin.UpdateWorkspace(t.Context(), name, client.WorkspaceChange{
							Description: &description, DefaultArtifactRoot: &root, TraceArchival: &archival,
						}))
					},
					Config:            config,
					ConfigPlanChecks:  preApply(plans(workspaceAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, want)},
					Check: func(*terraform.State) error {
						if got := s.theWorkspace(t, name).TraceArchival; got == nil || *got != archival {
							return fmt.Errorf("the trace archival configuration after the apply: %+v, want %+v as it was set", got, archival)
						}
						return nil
					},
				},
				{
					PreConfig: func() {
						do(t, "delete the workspace", s.admin.DeleteWorkspace(t.Context(), name, client.WorkspaceRestrict))
					},
					Config:            config,
					ConfigPlanChecks:  preApply(plans(workspaceAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, want)},
					Check: func(*terraform.State) error {
						// A workspace of its own: the one before took its
						// configuration with it.
						if got := s.theWorkspace(t, name).TraceArchival; got != nil {
							return fmt.Errorf("the new workspace has the trace archival configuration %+v", got)
						}
						return nil
					},
				},
			},
		})
	})
}

// A name that a workspace of the server has is not taken over: the error
// has the import command, and nothing of what the server said about the
// name, which ends in the words of its database. The workspace stays as it
// was. Imported, it plans nothing but what the configuration says.
//
// The workspace of somebody else has an artifact root, which the
// configuration leaves to whoever set it. On a lane whose release stores a
// relative path for one, it is such a path, which no configuration of the
// provider may name: imported, the workspace keeps it while its description
// changes, and the update names the description and nothing else. A newer
// release refuses such a root to the second client in a sentence of its
// own, and the workspace of the test has an absolute path there.
func TestAccWorkspaceResource_nameConflict(t *testing.T) {
	t.Parallel()
	inPlaces(t, withWorkspaces(), func(t *testing.T, s site) {
		direct := s
		s, sent := s.through(t)
		name := direct.workspaceName(t)
		const relative, absolute = "tfacc/relative", "/mnt/tfacc/kept"
		// Decided from the release the lane declares, and never from what
		// the server does.
		storesRelative := s.target.Declared.Version.Less(capability.WorkspaceRootChecked())
		root := absolute
		if storesRelative {
			root = relative
		}
		config := s.oneWorkspace(name, `description = "Of the configuration."`,
			"lifecycle {\n    ignore_changes = [default_artifact_root]\n  }")

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name),
			Steps: []resource.TestStep{
				{
					PreConfig: func() {
						settings := client.WorkspaceSettings{Name: name, Description: "Of somebody else.", DefaultArtifactRoot: relative}
						_, err := s.admin.CreateWorkspace(t.Context(), settings)
						if storesRelative {
							do(t, "create the workspace that holds the name, with a relative path for its root", err)
							return
						}
						const refusal = "Invalid value for 'default_artifact_root'. Expected a URI (for example " +
							"'s3://bucket/prefix' or 'mlflow-artifacts:/prefix') or an absolute path, got '" + relative + "'."
						if !client.IsInvalidParameter(err) || !strings.Contains(said(err), refusal) {
							t.Fatalf("a workspace with the relative path %q for its root is answered with %s, want the refusal %q",
								relative, said(err), refusal)
						}
						settings.DefaultArtifactRoot = absolute
						_, err = s.admin.CreateWorkspace(t.Context(), settings)
						do(t, "create the workspace that holds the name", err)
					},
					Config: config,
					ExpectError: acctest.ErrorPatternWithoutDatabase(fmt.Sprintf(
						"A workspace named %q already exists on the server. The provider does not take over a workspace it "+
							"did not create. To manage this one, import it: terraform import mlflow_workspace.<name> %s", name, name)),
				},
				{
					PreConfig: func() {
						if got := s.theWorkspace(t, name); got.Description != "Of somebody else." || got.DefaultArtifactRoot != root {
							t.Fatalf("the create that was refused changed the workspace: it is %+v", got)
						}
					},
					Config:        config,
					ResourceName:  workspaceAddress,
					ImportState:   true,
					ImportStateId: name,
					// The state of the import goes on to the next step.
					ImportStatePersist: true,
				},
				{
					Config:           config,
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, description: "Of the configuration.", root: root}),
					},
					Check: func(*terraform.State) error {
						// The create that was refused is a write too.
						updates := slices.DeleteFunc(workspaceWrites(sent()), func(write string) bool {
							return !strings.HasPrefix(write, "PATCH ")
						})
						want := "/api/3.0/mlflow/workspaces/" + name + ` {"description":"Of the configuration."}`
						if len(updates) != 1 || !strings.HasSuffix(updates[0], want) {
							return fmt.Errorf("the provider updated the workspace with %q, want one request that ends with %q", updates, want)
						}
						return nil
					},
				},
			},
		})
	})
}

// The workspace every server has: nothing creates it, an import takes it,
// a change of its description is an update, and nothing deletes it. The
// plan of a destroy says so, and a `removed` block is the way out of the
// state.
func TestAccWorkspaceResource_default(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithWorkspaces(), func(t *testing.T, s site) {
		const address = "mlflow_workspace.default"
		before := s.theWorkspace(t, client.DefaultWorkspace)
		cleanup := context.WithoutCancel(t.Context())
		t.Cleanup(func() {
			// As it was, for the next run.
			if err := s.admin.UpdateWorkspace(cleanup, client.DefaultWorkspace, client.WorkspaceChange{
				Description: &before.Description,
			}); err != nil {
				t.Errorf("give the default workspace of %q its description back: %v", s.target.Server, err)
			}
		})
		managed := func(description string) string {
			return workspaceBlock("default", client.DefaultWorkspace, fmt.Sprintf("description = %q", description))
		}
		imported := s.provider + "import {\n  to = " + address + "\n  id = \"default\"\n}\n" + managed(before.Description)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{
				{
					Config:   s.provider + managed(before.Description),
					PlanOnly: true,
					ExpectError: acctest.ErrorPattern("Every MLflow server that runs with workspaces has the workspace " +
						`"default", and nothing creates it. To manage its description and its artifact root, import it: ` +
						"terraform import mlflow_workspace.<name> default"),
				},
				{
					Config:           imported,
					ConfigPlanChecks: preApply(plans(address, plancheck.ResourceActionNoop)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(address, heldWorkspace{name: client.DefaultWorkspace, description: before.Description}),
					},
				},
				{
					Config:           s.provider + managed("Managed by a test."),
					ConfigPlanChecks: preApply(plans(address, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(address, heldWorkspace{name: client.DefaultWorkspace, description: "Managed by a test."}),
					},
				},
				{
					Config:   s.provider,
					PlanOnly: true,
					ExpectError: acctest.ErrorPattern("no request deletes it. Nothing was sent to the server. To stop managing " +
						"it, take the resource out of the state with `terraform state rm <address>`"),
				},
				{
					// The other way out that the error names.
					PreConfig: func() {
						if got := s.theWorkspace(t, client.DefaultWorkspace).Description; got != "Managed by a test." {
							t.Fatalf("the destroy that was refused changed the default workspace: its description is %q", got)
						}
					},
					Config: s.provider + "removed {\n  from = " + address + "\n  lifecycle {\n    destroy = false\n  }\n}\n",
					Check: func(*terraform.State) error {
						if got := s.theWorkspace(t, client.DefaultWorkspace).Description; got != "Managed by a test." {
							return fmt.Errorf("the default workspace after it left the state: its description is %q", got)
						}
						return nil
					},
				},
			},
		})
	})
}

// What each delete mode does with a workspace that holds what Terraform
// does not manage: experiments in each of their states, a registered model,
// a prompt, and the four objects of the AI Gateway. RESTRICT refuses and
// says what is there, and nothing is changed; CASCADE removes it all for
// good. The modes are settings of the destroy: each is applied first.
func TestAccWorkspaceResource_deleteModes(t *testing.T) {
	t.Parallel()
	inPlaces(t, withWorkspaces(), func(t *testing.T, s site) {
		name := s.workspaceName(t)
		inside := s.admin.InWorkspace(name)
		active, deleted, withRun := acctest.RandomName("active"), acctest.RandomName("deleted"), acctest.RandomName("run")
		model, prompt, secret := acctest.RandomName("model"), acctest.RandomName("prompt"), acctest.RandomName("secret")
		definition, endpoint, amount := acctest.RandomName("definition"), acctest.RandomName("endpoint"), randomAmount()
		var activeID string
		fill := func() {
			var err error
			activeID, err = inside.CreateExperiment(t.Context(), active, "", nil)
			do(t, "create an experiment", err)
			// Deleted by somebody on the server, under its own name.
			id, err := inside.CreateExperiment(t.Context(), deleted, "", nil)
			do(t, "create an experiment", err)
			do(t, "delete it", inside.DeleteExperiment(t.Context(), id))
			// As a destroy of mlflow_experiment with force_destroy leaves
			// one that held a run.
			id, err = inside.CreateExperiment(t.Context(), withRun, "", nil)
			do(t, "create an experiment", err)
			_, err = inside.CreateRun(t.Context(), id)
			do(t, "create a run", err)
			do(t, "rename it as a destroy does", inside.RenameExperiment(t.Context(), id, withRun+"-deleted-"+id))
			do(t, "delete it", inside.DeleteExperiment(t.Context(), id))
			_, err = inside.CreateRegisteredModel(t.Context(), model, "", nil)
			do(t, "create a registered model", err)
			_, err = inside.CreateRegisteredModel(t.Context(), prompt, "", map[string]string{client.PromptTag: "true"})
			do(t, "create a prompt", err)
			// Nothing calls the endpoint, so the secret names any key.
			held, err := inside.CreateGatewaySecret(t.Context(), client.GatewaySecretSettings{Name: secret, Provider: "openai"},
				map[string]string{"api_key": acctest.RandomName("key")})
			do(t, "create a gateway secret", err)
			defined, err := inside.CreateGatewayModelDefinition(t.Context(), client.GatewayModelDefinitionSettings{
				Name: definition, SecretID: held.ID, Provider: "openai", ModelName: "gpt-4o-mini",
			})
			do(t, "create a model definition", err)
			// Without usage tracking: the server makes no experiment for it.
			_, err = inside.CreateGatewayEndpoint(t.Context(), client.GatewayEndpointSettings{
				Name:   endpoint,
				Models: []client.GatewayEndpointModel{{ModelDefinitionID: defined.ID, LinkageType: client.GatewayPrimary, Weight: 1}},
			})
			do(t, "create an endpoint", err)
			spent, err := strconv.ParseFloat(amount, 64)
			do(t, "read the amount of the budget policy", err)
			_, err = inside.CreateBudgetPolicy(t.Context(), client.BudgetPolicySettings{
				Unit: client.BudgetUSD, Amount: spent, Duration: client.BudgetDuration{Unit: "DAYS", Value: 1},
				TargetScope: client.BudgetWorkspace, Action: client.BudgetAlert,
			})
			do(t, "create a budget policy", err)
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name),
			Steps: []resource.TestStep{
				{Config: s.oneWorkspace(name)},
				{
					PreConfig: fill,
					Config:    s.oneWorkspace(name),
					Destroy:   true,
					// One sentence with everything that is there, each kind
					// with its number and its names. The id in the name of
					// the experiment that a destroy left is the server's,
					// and so is the id of the budget policy, which has no
					// name.
					ExpectError: regexp.MustCompile(`(?s)The workspace is not empty.*` + acctest.ErrorPattern(fmt.Sprintf(
						"The workspace %q holds 1 experiment (%s); 1 deleted experiment that holds data (%s",
						name, active, withRun)).String() + `-deleted-\d+,[\s│]+` + acctest.ErrorPattern(fmt.Sprintf(
						"with at least one run); 1 experiment that was deleted on the server (%s); 1 registered model (%s); "+
							"1 prompt (%s); 1 gateway secret (%s); 1 model definition (%s); 1 endpoint (%s); 1 budget policy",
						deleted, model, prompt, secret, definition, endpoint)).String() + `[\s│]+\(bp-[0-9a-f]{32}\),[\s│]+` +
						acctest.ErrorPattern("and delete_mode is RESTRICT. Nothing was changed.").String()),
				},
				{
					// Nothing was changed by the refusal.
					PreConfig: func() {
						if got, err := inside.GetExperiment(t.Context(), activeID); err != nil || got.LifecycleStage != client.StageActive {
							t.Fatalf("the experiment %s after the destroy that was refused: %+v, %v", activeID, got, err)
						}
						if _, err := inside.GetRegisteredModel(t.Context(), model); err != nil {
							t.Fatalf("the registered model after the destroy that was refused: %v", err)
						}
						endpoints, err := inside.ListGatewayEndpoints(t.Context())
						if err != nil || len(endpoints) != 1 || endpoints[0].Name != endpoint {
							t.Fatalf("the endpoints of the workspace after the destroy that was refused: %+v, %s", endpoints, said(err))
						}
					},
					Config:           s.oneWorkspace(name, `delete_mode = "CASCADE"`),
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionUpdate)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, mode: "CASCADE"}),
					},
				},
				{
					Config:  s.oneWorkspace(name, `delete_mode = "CASCADE"`),
					Destroy: true,
					Check: func(*terraform.State) error {
						if err := s.workspacesGone(&name)(nil); err != nil {
							return err
						}
						// Gone for good, and not moved: the default workspace
						// has neither the experiment nor the model.
						if _, err := s.admin.GetExperiment(t.Context(), activeID); !client.IsNotFound(err) {
							return fmt.Errorf("the experiment %s after the destroy of its workspace with CASCADE is not gone: %s",
								activeID, said(err))
						}
						if _, err := s.admin.GetRegisteredModel(t.Context(), model); !client.IsNotFound(err) {
							return fmt.Errorf("the registered model %q after the destroy of its workspace with CASCADE is not gone: %s",
								model, said(err))
						}
						if _, err := s.admin.GetRegisteredModel(t.Context(), prompt); !client.IsNotFound(err) {
							return fmt.Errorf("the prompt %q after the destroy of its workspace with CASCADE is not gone: %s", prompt, said(err))
						}
						if left := len(s.secretsNamed(t, secret)) + len(s.definitionsNamed(t, definition)) +
							len(s.endpointsNamed(t, endpoint)) + len(s.policiesWith(t, amount)); left > 0 {
							return fmt.Errorf("the default workspace has %d objects of the AI Gateway of the workspace that CASCADE deleted", left)
						}
						return s.noExperimentOfTheServer(t, endpoint)(nil)
					},
				},
			},
		})
	})
}

// SET_DEFAULT moves what the workspace holds to the default workspace, and
// refuses, in the provider's words, while a name is taken there. What is
// moved here can be deleted where it went. An experiment cannot: the guide
// to workspaces has one moved, in a test that runs beside no other.
func TestAccWorkspaceResource_setDefault(t *testing.T) {
	t.Parallel()
	inPlaces(t, withWorkspaces(), func(t *testing.T, s site) {
		name := s.workspaceName(t)
		inside := s.admin.InWorkspace(name)
		model, secret := acctest.RandomName("model"), acctest.RandomName("secret")
		config := s.oneWorkspace(name, `delete_mode = "SET_DEFAULT"`)
		var secretID string
		cleanup := context.WithoutCancel(t.Context())
		t.Cleanup(func() {
			// Whatever the test left in the default workspace, also when
			// it failed half way.
			if err := s.admin.DeleteRegisteredModel(cleanup, model); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete the registered model %q in the default workspace: %v", model, err)
			}
			left, err := s.admin.ListGatewaySecrets(cleanup)
			if err != nil {
				t.Errorf("list the gateway secrets of the default workspace: %v", err)
			}
			for _, found := range left {
				if found.Name != secret {
					continue
				}
				if err := s.admin.DeleteGatewaySecret(cleanup, found.ID); err != nil {
					t.Errorf("delete the gateway secret %q in the default workspace: %v", secret, err)
				}
			}
		})

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name),
			Steps: []resource.TestStep{
				{Config: config},
				{
					PreConfig: func() {
						_, err := inside.CreateRegisteredModel(t.Context(), model, "in the workspace", nil)
						do(t, "create a registered model", err)
						created, err := inside.CreateGatewaySecret(t.Context(), client.GatewaySecretSettings{Name: secret, Provider: "openai"},
							map[string]string{"api_key": acctest.RandomName("key")})
						do(t, "create a gateway secret", err)
						secretID = created.ID
						// The name of the model is taken where it is to go.
						_, err = s.admin.CreateRegisteredModel(t.Context(), model, "in the default workspace", nil)
						do(t, "create a registered model of the same name in the default workspace", err)
					},
					Config:  config,
					Destroy: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The MLflow server refuses to move what the workspace %q "+
						`holds to the workspace "default", as it does when a name of the one is taken in the other. Nothing was `+
						"changed. Both workspaces have: registered models and prompts: %q.", name, model)),
				},
				{
					PreConfig: func() {
						if got, err := inside.GetRegisteredModel(t.Context(), model); err != nil || got.Description != "in the workspace" {
							t.Fatalf("the registered model of the workspace after the destroy that was refused: %+v, %v", got, err)
						}
						do(t, "free the name in the default workspace", s.admin.DeleteRegisteredModel(t.Context(), model))
					},
					Config:  config,
					Destroy: true,
					Check: func(*terraform.State) error {
						if err := s.workspacesGone(&name)(nil); err != nil {
							return err
						}
						// Moved as they were: the model, and the secret with
						// its id.
						if got, err := s.admin.GetRegisteredModel(t.Context(), model); err != nil || got.Description != "in the workspace" {
							return fmt.Errorf("the registered model %q in the default workspace: %+v, %s", model, got, said(err))
						}
						if got, err := s.admin.GetGatewaySecret(t.Context(), secretID); err != nil || got.Name != secret {
							return fmt.Errorf("the gateway secret %s in the default workspace: %+v, %s", secretID, got, said(err))
						}
						return nil
					},
				},
			},
		})
	})
}

// What a destroy of mlflow_webhook leaves on the server: a webhook that is
// deleted, that the server keeps and counts, and that no list shows. A
// workspace that holds nothing else is destroyed all the same, and the
// deleted webhook goes to the default workspace. The server moves nothing
// while a webhook of the workspace has the name of one there, the deleted
// ones included: the destroy gives each a name of its own first, so the
// second workspace with a webhook of the same name is destroyed as the
// first was.
//
// A webhook that is in use is no such thing: the destroy of its workspace
// is refused and names it. Deleted by somebody else, it keeps its name,
// and the workspace is destroyed as long as that name is free in the
// default workspace, which a random name is.
func TestAccWorkspaceResource_afterAWebhook(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithWorkspaces(), func(t *testing.T, s site) {
		first, second, hook := s.workspaceName(t), s.workspaceName(t), acctest.RandomName("hook")
		inUse := acctest.RandomName("hook")
		with := func(workspace string) string {
			return s.oneWorkspace(workspace) + block(webhookType, "this", fmt.Sprintf("name = %q", hook),
				`url = "https://example.org/hook"`, fmt.Sprintf("events = [{ entity = %q, action = %q }]", quietEntity, quietAction),
				"workspace = mlflow_workspace.this.name")
		}
		var inUseID string
		listed := func(in *client.Client) []string {
			webhooks, err := in.ListWebhooks(t.Context())
			do(t, "list the webhooks", err)
			names := make([]string, len(webhooks))
			for i, webhook := range webhooks {
				names[i] = webhook.Name
			}
			return names
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&first, &second),
			Steps: []resource.TestStep{
				{Config: with(first)},
				{
					// The webhook first, as the CLI orders it, and then its
					// workspace, in which the server still counts it.
					Config:  with(first),
					Destroy: true,
					Check:   s.workspacesGone(&first),
				},
				{
					// A second workspace with a webhook of the same name, and
					// beside it one that somebody else made and that is in
					// use.
					Config: with(second),
					Check: func(*terraform.State) error {
						created, err := s.admin.InWorkspace(second).CreateWebhook(t.Context(), client.WebhookSettings{
							Name: inUse, URL: "https://example.org/hook", Status: client.WebhookActive,
							Events: []client.WebhookEvent{{Entity: quietEntity, Action: quietAction}},
						}, "")
						inUseID = created.ID
						return err
					},
				},
				{
					// The webhook of the configuration goes, and the
					// workspace stays for the one that is in use.
					Config:  with(second),
					Destroy: true,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The workspace %q holds 1 webhook (%s), and delete_mode is "+
						"RESTRICT. Nothing was changed.", second, inUse)),
				},
				{
					// Not moved, and not deleted: it is where it was. Once
					// somebody deleted it, all the workspace holds are two
					// deleted webhooks. One had the name of the webhook that
					// the first destroy left in the default workspace: under
					// that name the server would refuse this move.
					PreConfig: func() {
						if got := listed(s.admin.InWorkspace(second)); !slices.Equal(got, []string{inUse}) {
							t.Fatalf("the webhooks of the workspace after the destroy that was refused: %q, want %q alone", got, inUse)
						}
						if slices.Contains(listed(s.admin), inUse) {
							t.Fatalf("the default workspace has the webhook %q of a workspace whose destroy was refused", inUse)
						}
						do(t, "delete the webhook as a client of MLflow does", s.admin.InWorkspace(second).DeleteWebhook(t.Context(), inUseID))
					},
					Config:  s.oneWorkspace(second),
					Destroy: true,
					Check:   s.workspacesGone(&second),
				},
			},
		})
	})
}

// What a workspace keeps and the provider does not manage counts, also
// beside what a destroy left: an evaluation dataset on every release, and
// an MCP server and a skill on a lane whose release has them. Without the
// look for them, the move of the deleted experiment would take them to the
// default workspace without a word. Which of them a lane has is what its
// server says: a release without a kind has no route for it. The capability
// table has to say the same for the declared release, which is what the
// provider decides from: a row that starts too late would leave a kind
// unasked, and one that starts too early would ask a server in vain.
func TestAccWorkspaceResource_besideWhatADestroyLeft(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithWorkspaces(), func(t *testing.T, s site) {
		name := s.workspaceName(t)
		inside := s.admin.InWorkspace(name)
		experiment, dataset := acctest.RandomName("experiment"), acctest.RandomName("dataset")
		mcpServer, skill := "com.example/"+acctest.RandomName("server"), acctest.RandomName("skill")
		has := func(feature capability.Feature, list func() error) bool {
			err := list()
			if err != nil && !client.IsRouteMissing(err) {
				t.Fatalf("ask %q for %s: %v", s.target.Server, feature, err)
			}
			onServer, inTable := err == nil, capability.Check(s.target.Declared, feature) == nil
			if onServer != inTable {
				t.Fatalf("the server of MLflow %s has a route for %s: %t, and the capability table says: %t",
					s.target.Declared.Version, feature, onServer, inTable)
			}
			return onServer
		}
		hasServers := has(capability.MCPServers, func() error {
			_, err := s.admin.ListMCPServers(t.Context())
			return err
		})
		hasSkills := has(capability.Skills, func() error {
			_, err := s.admin.ListSkills(t.Context())
			return err
		})
		held := fmt.Sprintf("The workspace %q holds 1 evaluation dataset (%s); ", name, dataset)
		if hasServers {
			held += fmt.Sprintf("1 MCP server (%s); ", mcpServer)
		}
		if hasSkills {
			held += fmt.Sprintf("1 skill (%s); ", skill)
		}
		held += fmt.Sprintf("1 experiment that a destroy left deleted and that holds nothing (%s", experiment)
		still := func(where string, in *client.Client, want bool) {
			t.Helper()
			datasets, err := in.SearchEvaluationDatasets(t.Context())
			do(t, "list the evaluation datasets of "+where, err)
			if got := slices.Contains(datasets, dataset); got != want {
				t.Fatalf("the evaluation dataset %q in %s: %t, want %t", dataset, where, got, want)
			}
			if hasServers {
				servers, err := in.ListMCPServers(t.Context())
				do(t, "list the MCP servers of "+where, err)
				if got := slices.Contains(servers, mcpServer); got != want {
					t.Fatalf("the MCP server %q in %s: %t, want %t", mcpServer, where, got, want)
				}
			}
			if hasSkills {
				skills, err := in.ListSkills(t.Context())
				do(t, "list the skills of "+where, err)
				if got := slices.ContainsFunc(skills, func(found client.Skill) bool { return found.Name == skill }); got != want {
					t.Fatalf("the skill %q in %s: %t, want %t", skill, where, got, want)
				}
			}
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name),
			Steps: []resource.TestStep{
				{
					Config: s.oneWorkspace(name) + experimentBlock("this", fmt.Sprintf("name = %q", experiment),
						"workspace = mlflow_workspace.this.name"),
				},
				{
					// The experiment goes, and is then what a destroy left.
					PreConfig: func() {
						do(t, "create an evaluation dataset", inside.CreateEvaluationDataset(t.Context(), dataset))
						if hasServers {
							do(t, "register an MCP server", inside.RegisterMCPServer(t.Context(), mcpServer))
						}
						if hasSkills {
							do(t, "register a skill", inside.RegisterSkill(t.Context(), skill))
						}
					},
					Config:           s.oneWorkspace(name),
					ConfigPlanChecks: preApply(plans(experimentAddress, plancheck.ResourceActionDestroy)),
				},
				{
					Config:  s.oneWorkspace(name),
					Destroy: true,
					ExpectError: regexp.MustCompile(`(?s)The workspace is not empty.*` + acctest.ErrorPattern(held).String() +
						`-deleted-\d+\),[\s│]+` + acctest.ErrorPattern("and delete_mode is RESTRICT. Nothing was changed.").String()),
				},
				{
					// Nothing was moved: all of it is where it was, and none
					// of it in the default workspace.
					PreConfig: func() {
						still("the workspace", inside, true)
						still("the default workspace", s.admin, false)
					},
					Config:           s.oneWorkspace(name, `delete_mode = "CASCADE"`),
					ConfigPlanChecks: preApply(plans(workspaceAddress, plancheck.ResourceActionUpdate)),
				},
			},
		})
	})
}

// What a server takes of the two texts of a workspace, on the server that
// keeps its data in PostgreSQL. Its column for the description has no
// limit: a description far beyond what a column for a line of text holds
// is stored as it is. The artifact root is held to a number of characters
// by the server itself, on every database, with a sentence that names the
// setting and that is passed on.
func TestAccWorkspaceResource_limits(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{acctest.AuthWSPG: {{name: "admin", server: acctest.AuthWSPG}}}
	inPlaces(t, places, func(t *testing.T, s site) {
		name := s.workspaceName(t)
		const longestRoot = 2048
		description := "é" + strings.Repeat("d", 20000)
		root := func(length int) string {
			const start = "s3://tfacc-bucket/"
			return start + strings.Repeat("r", length-len(start))
		}
		with := func(root string) string {
			return s.oneWorkspace(name, fmt.Sprintf("description = %q", description), fmt.Sprintf("default_artifact_root = %q", root))
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name),
			Steps: []resource.TestStep{
				{
					Config: with(root(longestRoot)),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, description: description, root: root(longestRoot)}),
					},
				},
				{
					Config: with(root(longestRoot + 1)),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The length of the artifact path cannot be greater than %d "+
						"characters.", longestRoot)),
				},
				{
					// The refusal changed nothing.
					Config:           with(root(longestRoot)),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, description: description, root: root(longestRoot)}),
					},
				},
			},
		})
	})
}

// A workspace that somebody deleted on the server, with resources of the
// configuration in it. Each of them says that its workspace is missing, and
// none leaves the state by itself: the server answers every request for
// such a workspace alike. Out of the state, as the error says, the next
// apply creates the workspace and what lives in it again. Another name for
// the workspace then replaces it, and with it what takes its workspace from
// it.
func TestAccWorkspaceResource_goneBehindTerraformsBack(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithWorkspaces(), func(t *testing.T, s site) {
		name, renamed := s.workspaceName(t), s.workspaceName(t)
		experiment, model, secret := acctest.RandomName("experiment"), acctest.RandomName("model"), acctest.RandomName("secret")
		const inIt = "workspace = mlflow_workspace.this.name"
		config := func(workspace string) string {
			// CASCADE, so that the experiments the destroys of this test
			// leave deleted go with their workspace and not to the default
			// one.
			return s.oneWorkspace(workspace, `delete_mode = "CASCADE"`) +
				experimentBlock("this", fmt.Sprintf("name = %q", experiment), inIt) +
				block(modelType, "this", fmt.Sprintf("name = %q", model), inIt) +
				block(secretType, "this", fmt.Sprintf("name = %q", secret), inIt,
					`secret_value_wo = { api_key = "a-key-of-the-test" }`, "secret_value_wo_version = 1")
		}
		in := func(workspace string) func(*terraform.State) error {
			return func(*terraform.State) error {
				inside := s.admin.InWorkspace(workspace)
				if got, err := inside.GetExperimentByName(t.Context(), experiment); err != nil || got.Workspace != workspace {
					return fmt.Errorf("the experiment %q in the workspace %q: %+v, %s", experiment, workspace, got, said(err))
				}
				if _, err := inside.GetRegisteredModel(t.Context(), model); err != nil {
					return fmt.Errorf("the registered model %q in the workspace %q: %w", model, workspace, err)
				}
				secrets, err := inside.ListGatewaySecrets(t.Context())
				if err != nil || len(secrets) != 1 || secrets[0].Name != secret {
					return fmt.Errorf("the gateway secrets of the workspace %q: %+v, %s", workspace, secrets, said(err))
				}
				return nil
			}
		}
		missing := func(noun string) string {
			return acctest.ErrorPattern(fmt.Sprintf("the request was sent to the workspace %q, which the server does not have, "+
				"so this says nothing about the object itself. The %s is kept in the Terraform state.", name, noun)).String() +
				".*" + acctest.ErrorPattern("let the next apply create it again").String()
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.workspacesGone(&name, &renamed),
			Steps: []resource.TestStep{
				{Config: config(name), Check: in(name)},
				{
					PreConfig: func() {
						do(t, "delete the workspace", s.admin.DeleteWorkspace(t.Context(), name, client.WorkspaceCascade))
					},
					Config:      config(name),
					ExpectError: inAnyOrder(missing("experiment"), missing("registered model"), missing("gateway secret")),
				},
				{
					PreConfig: func() {
						for _, address := range []string{experimentAddress, modelAddress, secretAddress} {
							acctest.StateRm(t, name, address)
						}
					},
					Config: config(name),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(workspaceAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(experimentAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionCreate),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: name, mode: "CASCADE"}),
					},
					Check: in(name),
				},
				{
					Config: config(renamed),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(workspaceAddress, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(experimentAddress, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(modelAddress, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(secretAddress, plancheck.ResourceActionDestroyBeforeCreate),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.workspaceIs(workspaceAddress, heldWorkspace{name: renamed, mode: "CASCADE"}),
					},
					Check: resource.ComposeTestCheckFunc(in(renamed), s.workspacesGone(&name)),
				},
			},
		})
	})
}

// What a user who is not an administrator is told. Reading is not kept for
// an administrator: with a role in the workspace such a user plans a
// configuration that leaves the workspace as it is. Every write is, and the
// plan says so before anything is sent. A destroy has no such plan: its
// apply says it, and sends nothing, which on a release that lets every user
// delete a workspace is all that keeps the workspace. Without a role the
// read is refused by a server that checks who reads a workspace, in the
// words it also has for a workspace that does not exist; an older server
// lets everybody read. The releases between the one that began to check and
// the one that lets a holder of a role read refuse the member as well, and
// the test expects that of a lane of such a release.
func TestAccWorkspaceResource_notAnAdministrator(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	name := s.workspaceName(t)
	member, memberPassword := target.User(t)
	stranger, strangerPassword := target.User(t)
	as := func(username, password string, more ...string) string {
		return target.ProviderConfigAs(username, password) + workspaceBlock("this", name, append([]string{`description = "Kept."`}, more...)...)
	}
	adminNeeded := acctest.ErrorPattern(fmt.Sprintf("Creating, changing and deleting workspaces: the provider's user must be an "+
		"administrator; this server reports user %q without the admin flag", member))
	checked := !target.Declared.Version.Less(capability.WorkspaceAccessChecked())
	want := heldWorkspace{name: name, description: "Kept."}
	strangerReads := resource.TestStep{
		// Before the server checked who reads a workspace.
		Config:            as(stranger, strangerPassword),
		ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
		ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, want)},
	}
	refusal := acctest.ErrorPattern(fmt.Sprintf("Permission denied. The server refuses this to the provider's user. "+
		"MLflow's basic-auth app lets only an administrator create, change or delete a workspace. From MLflow %s on it "+
		"lets another user read a workspace that the user has a role in, and from MLflow %s up to that release it "+
		"refuses the read to every other user. It answers in the same words for a workspace that does not exist.",
		capability.WorkspaceReadWithARole(), capability.WorkspaceAccessChecked()))
	if checked {
		strangerReads = resource.TestStep{Config: as(stranger, strangerPassword), ExpectError: refusal}
	}
	// A member reads the workspace on a release that checks nobody, and on
	// one that lets a holder of a role read. On the releases in between the
	// read is refused to a member too, and what the member does below that
	// starts with a read stops at it.
	memberReads := !checked || !target.Declared.Version.Less(capability.WorkspaceReadWithARole())
	memberRead := resource.TestStep{
		Config:            as(member, memberPassword),
		ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
		ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, want)},
	}
	memberRefused := adminNeeded
	if !memberReads {
		memberRead = resource.TestStep{Config: as(member, memberPassword), ExpectError: refusal}
		memberRefused = refusal
	}
	// With the role of a member.
	memberRead.PreConfig = func() {
		roles, err := s.admin.ListRoles(t.Context(), name)
		do(t, "list the roles of the workspace", err)
		for _, role := range roles {
			if role.Name == client.MemberRole {
				_, err := s.admin.AssignRole(t.Context(), member, role.ID)
				do(t, "make the user a member", err)
				return
			}
		}
		t.Fatalf("the workspace %q has no role %q: %+v", name, client.MemberRole, roles)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.workspacesGone(&name),
		Steps: []resource.TestStep{
			{
				// Nobody but an administrator creates one, and the plan
				// says so: these steps plan and do not apply.
				Config:      as(member, memberPassword),
				PlanOnly:    true,
				ExpectError: adminNeeded,
			},
			{
				PreConfig: func() {
					if _, err := s.admin.GetWorkspace(t.Context(), name); !client.IsNotFound(err) {
						t.Fatalf("the workspace after a create that the plan refused: %v, want none", err)
					}
				},
				Config:            s.oneWorkspace(name, `description = "Kept."`),
				ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, want)},
			},
			memberRead,
			{
				// These two plans are made without a refresh, so they say what
				// the plan says also where the read of a member is refused.
				Config:      as(member, memberPassword, `delete_mode = "CASCADE"`),
				PlanOnly:    true,
				ExpectError: adminNeeded,
			},
			{
				Config:      strings.Replace(as(member, memberPassword), "Kept.", "Changed by a member.", 1),
				PlanOnly:    true,
				ExpectError: adminNeeded,
			},
			{
				// The workspace is still there afterwards: the last step
				// reads it from the server.
				Config:      as(member, memberPassword),
				Destroy:     true,
				ExpectError: memberRefused,
			},
			strangerReads,
			{
				// The administrator again, who also destroys it at the end:
				// nothing of the above changed the workspace.
				Config:            s.oneWorkspace(name, `description = "Kept."`),
				ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
				ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, want)},
			},
		},
	})
}

// A server without workspaces has none to manage, and the plan says so in
// one sentence before any call about a workspace.
func TestAccWorkspaceResource_withoutWorkspaces(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{
		acctest.Plain: {{name: "plain", server: acctest.Plain}},
		acctest.Auth:  {{name: "admin", server: acctest.Auth}},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		proxied, recorded := s.target.Recorded(t)
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config:   proxied.ProviderConfig() + workspaceBlock("this", acctest.WorkspaceName()),
				PlanOnly: true,
				ExpectError: acctest.ErrorPattern("Creating, changing and deleting workspaces: the server must run with " +
					"workspaces; this server reports workspaces_enabled = false"),
			}},
		})
		for _, request := range recorded() {
			if strings.Contains(request, "/workspaces") {
				t.Errorf("the provider sent %q to a server without workspaces", request)
			}
		}
	})
}

// Two hyphens in a row are a name from one release of MLflow on. On a lane
// of an older one the plan says so, from the table of what each release
// has, and nothing is sent; on the others the workspace is created.
func TestAccWorkspaceResource_twoHyphens(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	name := acctest.WorkspaceName() + "--x"
	// A release that does not take the name does not look for a workspace
	// of that name either: it refuses the name in every request.
	absent := func(err error) bool { return client.IsNotFound(err) || client.IsInvalidParameter(err) }
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := acctest.RemoveWorkspace(cleanup, s.admin, name); err != nil && !absent(err) {
			t.Errorf("delete the workspace %q: %v", name, err)
		}
	})
	refusal := capability.Check(target.Declared, capability.WorkspaceDoubleHyphen)
	if refusal != nil {
		proxied, sent := s.through(t)
		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			Steps: []resource.TestStep{{
				Config:      proxied.oneWorkspace(name),
				PlanOnly:    true,
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("The name %q has two hyphens in a row. %s.", name, refusal)),
			}},
		})
		if writes := workspaceWrites(sent()); len(writes) > 0 {
			t.Errorf("the plan refused the name, and the provider sent %q", writes)
		}
		if _, err := s.admin.GetWorkspace(t.Context(), name); !absent(err) {
			t.Errorf("the workspace %q after a plan that refused it: %v, want none", name, err)
		}
		return
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.workspacesGone(&name),
		Steps: []resource.TestStep{{
			Config:            s.oneWorkspace(name),
			ConfigStateChecks: []statecheck.StateCheck{s.workspaceIs(workspaceAddress, heldWorkspace{name: name})},
		}},
	})
}

// The example of the docs has to work as it is printed there. Its names are
// fixed, so no other test has a workspace of these names.
func TestAccWorkspaceResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_workspace/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	teamA, research := "team-a", "research"
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		for _, name := range []string{teamA, research} {
			if err := acctest.RemoveWorkspace(cleanup, s.admin, name); err != nil {
				t.Errorf("delete the workspace %q: %v", name, err)
			}
		}
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.workspacesGone(&teamA, &research),
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigStateChecks: []statecheck.StateCheck{
				s.workspaceIs("mlflow_workspace.team_a", heldWorkspace{name: teamA, description: "Models and experiments of team A."}),
				s.workspaceIs("mlflow_workspace.research", heldWorkspace{
					name: research, root: "s3://example-artifacts/research", mode: "SET_DEFAULT",
				}),
			},
			Check: func(*terraform.State) error {
				if _, err := s.admin.InWorkspace(teamA).GetRegisteredModel(t.Context(), "fraud-detection"); err != nil {
					return fmt.Errorf("the registered model of the example in the workspace %q: %w", teamA, err)
				}
				return nil
			},
		}},
	})
}
