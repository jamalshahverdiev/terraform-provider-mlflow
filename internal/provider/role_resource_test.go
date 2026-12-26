package provider_test

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// importedBy builds the import ID of a resource from what the state has for
// it, for an id that the server chose.
func importedBy(address string, build func(attributes map[string]string) string) resource.ImportStateIdFunc {
	return func(state *terraform.State) (string, error) {
		found, ok := state.RootModule().Resources[address]
		if !ok {
			return "", fmt.Errorf("the state has no %s", address)
		}
		return build(found.Primary.Attributes), nil
	}
}

// Create, an empty plan after apply and after a refresh, import, update in
// place of what can change, a replacement of a permission by another
// pattern, destroy, and create again under the same name: the life of a
// role and of four permissions of it that nothing interferes with. One of
// them is for the workspace of the role, two are for every object of a type
// and one is for a single object.
//
// The rename of the role is an update in place, and what shows it is that
// the role and the permissions that did not change keep their ids.
//
// One of the permissions moves to a second role in the same step, and lets
// something else there. That is an update in place as well: the permission
// is added to the new role before it is removed from the old one, which is
// read off the requests of the provider, and the server is asked for the
// permissions of both roles.
func TestAccRoleResources_basic(t *testing.T) {
	t.Parallel()
	inPlaces(t, withRoles(), func(t *testing.T, direct site) {
		s, sent := direct.through(t)
		name, renamed, other, model := s.roleName(t), s.roleName(t), s.roleName(t), acctest.RandomName("model")
		const (
			experiments = "mlflow_role_permission.experiments"
			models      = "mlflow_role_permission.model"
			workspace   = "mlflow_role_permission.workspace"
			prompts     = "mlflow_role_permission.prompts"
			otherRole   = "mlflow_role.other"
			description = "Reads the experiments of the team."
		)
		configuration := func(role []string, experimentsMay, modelPattern, promptsOf, promptsMay string) string {
			return s.provider + block(roleType, "this", role...) + block(roleType, "other", s.lines(other)...) +
				permissionBlock("experiments", "experiment", quote("*"), experimentsMay) +
				permissionBlock("model", "registered_model", quote(modelPattern), "EDIT") +
				permissionBlock("workspace", "workspace", quote("*"), "USE") +
				block(rolePermissionType, "prompts", "role_id = "+promptsOf+".id", `resource_type = "prompt"`,
					`resource_pattern = "*"`, fmt.Sprintf("permission = %q", promptsMay))
		}
		first := configuration(s.lines(name, fmt.Sprintf("description = %q", description)), "READ", model, roleAddress, "READ")
		// Another name and no description for the role, another permission
		// for the experiments, another model, and the permission for the
		// prompts in the other role, where it lets something else.
		changed := configuration(s.lines(renamed), "EDIT", model+"-2", otherRole, "EDIT")
		id := tfjsonpath.New("id")
		sameRole := statecheck.CompareValue(compare.ValuesSame())
		sameExperiments := statecheck.CompareValue(compare.ValuesSame())
		sameWorkspace := statecheck.CompareValue(compare.ValuesSame())
		held := func(roleWanted heldRole, experimentsMay, modelPattern, promptsMay string) []statecheck.StateCheck {
			return []statecheck.StateCheck{
				s.roleIs(roleAddress, roleWanted),
				s.permissionIs(experiments, heldPermission{"experiment", "*", experimentsMay}),
				s.permissionIs(models, heldPermission{"registered_model", modelPattern, "EDIT"}),
				s.permissionIs(workspace, heldPermission{"workspace", "*", "USE"}),
				s.permissionIs(prompts, heldPermission{"prompt", "*", promptsMay}),
			}
		}
		// Each call adds one look at the ids to the three comparisons.
		sameObjects := func() []statecheck.StateCheck {
			return []statecheck.StateCheck{
				sameRole.AddStateValue(roleAddress, id), sameExperiments.AddStateValue(experiments, id),
				sameWorkspace.AddStateValue(workspace, id),
			}
		}
		// What the step that moves the permission starts from: how many
		// requests the provider had sent, and the permission as its role had
		// it.
		var (
			before int
			moving client.RolePermission
		)

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.rolesGone(&name, &renamed, &other),
			Steps: []resource.TestStep{
				{
					Config: first,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(experiments, plancheck.ResourceActionCreate),
					}),
					ConfigStateChecks: append(held(heldRole{name: name, description: description}, "READ", model, "READ"),
						sameObjects()...),
				},
				{
					RefreshState: true,
					RefreshPlanChecks: resource.RefreshPlanChecks{
						PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
					},
				},
				{
					// By the id the server gave the role, with the workspace in
					// front where the role is not in the one of the provider.
					ResourceName:      roleAddress,
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateIdFunc: importedBy(roleAddress, func(attributes map[string]string) string {
						return s.importID(attributes["id"])
					}),
				},
				{
					// On a server without workspaces every role is in the
					// default one, and that name in front of the id makes the
					// state that the id alone makes.
					SkipFunc:          s.hasWorkspaces,
					ResourceName:      roleAddress,
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateIdFunc: importedBy(roleAddress, func(attributes map[string]string) string {
						return client.DefaultWorkspace + "/" + attributes["id"]
					}),
				},
				{
					// By the role, the type and the pattern: the id of the
					// permission is not asked for.
					ResourceName:      experiments,
					ImportState:       true,
					ImportStateVerify: true,
					ImportStateIdFunc: importedBy(experiments, func(attributes map[string]string) string {
						return attributes["role_id"] + "/experiment/*"
					}),
				},
				{
					PreConfig: func() {
						before = len(sent())
						moving = permissionFor(t, s.theRole(t, name), "prompt")
					},
					Config: changed,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(experiments, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(models, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(workspace, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(prompts, plancheck.ResourceActionUpdate),
					}),
					ConfigStateChecks: append(held(heldRole{name: renamed}, "EDIT", model+"-2", "EDIT"), sameObjects()...),
					Check: func(*terraform.State) error {
						from, to := s.theRole(t, renamed), s.theRole(t, other)
						// The model that the permission named before is named by
						// none now, and the role that had the permission for the
						// prompts has none.
						for _, permission := range from.Permissions {
							if permission.ResourcePattern == model || permission.ResourceType == "prompt" {
								return fmt.Errorf("the role still has the permission %+v, which was replaced or moved", permission)
							}
						}
						// The other role has that one, and nothing else.
						if len(to.Permissions) != 1 || to.Permissions[0].ID == moving.ID ||
							permissionText(to.Permissions[0].Permission, to.Permissions[0].ResourceType, to.Permissions[0].ResourcePattern) != "EDIT on prompt *" {
							return fmt.Errorf("the role the permission moved to has %+v, want EDIT on every prompt alone, under "+
								"another id than %d", to.Permissions, int64(moving.ID))
						}
						return addedBeforeRemoved(sent()[before:], to.ID, moving)
					},
				},
				{
					Config:  changed,
					Destroy: true,
					Check:   s.rolesGone(&name, &renamed, &other),
				},
				{
					// The name is free again.
					Config:            changed,
					ConfigPlanChecks:  preApply(plans(roleAddress, plancheck.ResourceActionCreate)),
					ConfigStateChecks: held(heldRole{name: renamed}, "EDIT", model+"-2", "EDIT"),
				},
			},
		})
	})
}

// Nothing moves a role to another workspace, so another workspace replaces
// it. The permission and the assignment that take their role_id from it are
// not replaced with it: the id of the new role is not known to the plan,
// which is an update in place for both. Both CLIs destroy the old role
// before they create the new one, and the server deletes a role with its
// permissions and its assignments. So each update finds nothing to take
// away: the provider adds the permission to the new role and gives that
// role to the user, and sends no request that removes or takes away, which
// is read off its requests. The role of the first workspace is gone
// afterwards.
//
// The same holds for a role that the server makes with a workspace, when
// the workspace is replaced: another name for a workspace of the
// configuration deletes the workspace with its roles, and the role that a
// data source looks up in the new one is given to the user by an update of
// the assignment.
//
// On SQLite each new role has the id of the one before it unless a test
// beside this one created a role in between, and both CLIs then see a
// role_id that did not change. The test holds either way: what it asks is
// what the server has after one apply.
func TestAccRoleResources_replace(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithRoles(), func(t *testing.T, direct site) {
		s, sent := direct.through(t)
		name, other := s.roleName(t), s.target.Workspace(t)
		made, renamed := s.workspaceName(t), s.workspaceName(t)
		username, _ := s.madeUser(t)
		moved, managed := s, s
		moved.workspace, managed.workspace = other, renamed
		const managing = "mlflow_role_assignment.manager"
		configuration := func(workspace, ofTheServer string) string {
			return s.provider + block(roleType, "this", fmt.Sprintf("name = %q", name), fmt.Sprintf("workspace = %q", workspace)) +
				permissionBlock("this", "experiment", quote("*"), "READ") + assignmentBlock(username, roleAddress+".id") +
				workspaceBlock("made", ofTheServer) +
				fmt.Sprintf("data %q \"manager\" {\n  name = %q\n  workspace = mlflow_workspace.made.name\n}\n", roleType, client.ManagerRole) +
				block(roleAssignmentType, "manager", fmt.Sprintf("username = %q", username), "role_id = data.mlflow_role.manager.id")
		}
		everyExperiment := heldPermission{"experiment", "*", "READ"}
		var before int

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             all(s.rolesGone(&name), moved.rolesGone(&name), s.holdsNothing(username)),
			Steps: []resource.TestStep{
				{
					Config: configuration(s.workspace, made),
					ConfigStateChecks: []statecheck.StateCheck{
						s.roleIs(roleAddress, heldRole{name: name}), s.permissionIs(rolePermissionAddress, everyExperiment),
						s.assignmentIs(roleAssignmentAddress, username),
					},
				},
				{
					PreConfig: func() { before = len(sent()) },
					Config:    configuration(other, renamed),
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(rolePermissionAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction("mlflow_workspace.made", plancheck.ResourceActionDestroyBeforeCreate),
						plancheck.ExpectResourceAction(managing, plancheck.ResourceActionUpdate),
						plancheck.ExpectUnknownValue(rolePermissionAddress, tfjsonpath.New("role_id")),
						plancheck.ExpectUnknownValue(roleAssignmentAddress, tfjsonpath.New("role_id")),
						plancheck.ExpectUnknownValue(managing, tfjsonpath.New("role_id")),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						moved.roleIs(roleAddress, heldRole{name: name}), moved.permissionIs(rolePermissionAddress, everyExperiment),
						moved.assignmentIs(roleAssignmentAddress, username), managed.assignmentIs(managing, username),
					},
					Check: all(s.rolesGone(&name), func(*terraform.State) error {
						requests := sent()[before:]
						for route, want := range map[string]int{"permissions/add": 1, "assign": 2, "permissions/remove": 0, "unassign": 0} {
							if got := sentToRoles(requests, route); len(got) != want {
								return fmt.Errorf("the provider sent %d requests to roles/%s for the roles that were replaced, want %d: %q",
									len(got), route, want, got)
							}
						}
						return nil
					}),
				},
			},
		})
	})
}

// What somebody changed behind Terraform's back is put back: the name and
// the description of the role, and what a permission lets. A permission
// that was removed is added again. And a role that was deleted, which takes
// its permissions along, is created again with them.
func TestAccRoleResources_drift(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(asAdministratorOfRoles()), func(t *testing.T, s site) {
		name, elsewhere := s.roleName(t), s.roleName(t)
		const (
			experiments = "mlflow_role_permission.experiments"
			models      = "mlflow_role_permission.models"
			description = "Reads the experiments of the team."
		)
		config := s.provider + s.roleBlock(name, fmt.Sprintf("description = %q", description)) +
			permissionBlock("experiments", "experiment", quote("*"), "READ") +
			permissionBlock("models", "registered_model", quote("*"), "READ")
		want := []statecheck.StateCheck{
			s.roleIs(roleAddress, heldRole{name: name, description: description}),
			s.permissionIs(experiments, heldPermission{"experiment", "*", "READ"}),
			s.permissionIs(models, heldPermission{"registered_model", "*", "READ"}),
		}
		sameRole := statecheck.CompareValue(compare.ValuesSame())
		id := tfjsonpath.New("id")

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.rolesGone(&name, &elsewhere),
			Steps: []resource.TestStep{
				{Config: config, ConfigStateChecks: append(want, sameRole.AddStateValue(roleAddress, id))},
				{
					PreConfig: func() {
						role := s.theRole(t, name)
						other := "Changed on the server."
						do(t, "rename the role and describe it anew",
							s.admin.UpdateRole(t.Context(), role.ID, client.RoleChange{Name: &elsewhere, Description: &other}))
						do(t, "let the role manage every experiment",
							s.admin.SetRolePermission(t.Context(), int64(permissionFor(t, role, "experiment").ID), "MANAGE"))
					},
					Config: config,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(experiments, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(models, plancheck.ResourceActionNoop),
					}),
					ConfigStateChecks: append(want, sameRole.AddStateValue(roleAddress, id)),
				},
				{
					PreConfig: func() {
						role := s.theRole(t, name)
						do(t, "take the permission for the registered models away",
							s.admin.RemoveRolePermission(t.Context(), int64(permissionFor(t, role, "registered_model").ID)))
					},
					Config: config,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(experiments, plancheck.ResourceActionNoop),
						plancheck.ExpectResourceAction(models, plancheck.ResourceActionCreate),
					}),
					ConfigStateChecks: append(want, sameRole.AddStateValue(roleAddress, id)),
				},
				{
					// The server deletes a role with its permissions, and all
					// three resources are planned to be there again.
					PreConfig: func() {
						do(t, "delete the role", s.admin.DeleteRole(t.Context(), s.theRole(t, name).ID))
					},
					Config: config,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(experiments, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(models, plancheck.ResourceActionCreate),
					}),
					ConfigStateChecks: want,
				},
			},
		})
	})
}

// A name that is taken is no name for a role of the configuration, on a
// create and on a rename, and a role has one permission for a type and a
// pattern. Each error gives the command that imports what is in the way,
// in the provider's own words: the two older tested releases answer two of
// the three with the words of their database.
func TestAccRoleResources_taken(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(asAdministratorOfRoles()), func(t *testing.T, s site) {
		taken, name, model := s.roleName(t), s.roleName(t), acctest.RandomName("model")
		// What is in the way is there before the first step, so that the
		// errors can be held to its ids: a role that has the name, and a
		// role that has a permission for the model.
		holder, granted := s.madeRole(t, taken), s.madeRole(t, s.roleName(t))
		existing, err := s.admin.AddRolePermission(t.Context(), granted.ID, "registered_model", model, "READ")
		do(t, "give a role a permission behind Terraform's back", err)
		role := func(roleName string, more ...string) string {
			return s.provider + s.roleBlock(roleName) + strings.Join(more, "")
		}
		inTheWorkspace := ""
		if s.target.Server.HasWorkspaces() {
			inTheWorkspace = fmt.Sprintf(" in the workspace %q", s.workspace)
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.rolesGone(&name),
			Steps: []resource.TestStep{
				{
					Config: role(taken),
					ExpectError: acctest.ErrorPatternWithoutDatabase(fmt.Sprintf("A role named %q already exists%s, with the "+
						"id %d. The provider does not take over a role it did not create. To manage it here, import it: "+
						"terraform import mlflow_role.<name> %s", taken, inTheWorkspace, holder.ID,
						s.printedImportID(fmt.Sprint(holder.ID)))),
				},
				{
					Config:            role(name),
					ConfigStateChecks: []statecheck.StateCheck{s.roleIs(roleAddress, heldRole{name: name})},
				},
				{
					Config: role(taken),
					ExpectError: acctest.ErrorPatternWithoutDatabase(fmt.Sprintf("The role %q cannot be renamed to %q: that "+
						"name belongs to another role%s, with the id %d. Nothing was changed, and the Terraform state keeps "+
						"the old name.", name, taken, inTheWorkspace, holder.ID)),
				},
				{
					Config: role(name, block(rolePermissionType, "this", fmt.Sprintf("role_id = %d", granted.ID),
						`resource_type = "registered_model"`, fmt.Sprintf("resource_pattern = %q", model), `permission = "EDIT"`)),
					ExpectError: acctest.ErrorPatternWithoutDatabase(fmt.Sprintf("The role %q, with the id %d, already has "+
						"a permission for the registered model %q: READ, with the id %d. A role has one permission for a "+
						"type and a pattern, whatever it lets. The provider does not take over a permission it did not "+
						"create. To manage this one, import it: terraform import mlflow_role_permission.<name> "+
						"%d/registered_model/%s", granted.Name, granted.ID, model, int64(existing.ID), granted.ID, model)),
				},
				{
					// The role is the one it was, and what was in the way is
					// as it was.
					Config:            role(name),
					ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{s.roleIs(roleAddress, heldRole{name: name})},
					Check: func(*terraform.State) error {
						permissions := s.theRole(t, granted.Name).Permissions
						if len(permissions) != 1 || permissions[0] != existing {
							return fmt.Errorf("the role has %+v, want the one permission %+v that it had", permissions, existing)
						}
						if got := s.theRole(t, taken); got.ID != holder.ID {
							return fmt.Errorf("the role %q has the id %d, want the role %d that held the name", taken, got.ID, holder.ID)
						}
						return nil
					},
				},
			},
		})
	})
}

// What a destroy takes along, as the CLI prints it. The plan names what the
// role has at that moment, also what the same configuration manages and
// destroys first: a permission, and the assignment of one of its three
// holders. The destroy names what was left when the role went, with the two
// users who still held it.
//
// Before that, the permission of the configuration is removed and added
// again behind a plan that no read precedes. The role has it under another
// id then, and the plan has the id of the state: the update is refused with
// nothing sent, and the plan after it, which reads, changes the permission
// of today. The permission that somebody gave the role in between keeps the
// id of the state from going to the one that is added again, as SQLite
// would give it otherwise.
func TestAccRoleResources_destroyed(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	name, model := s.roleName(t), acctest.RandomName("model")
	managed, _ := s.madeUser(t)
	configuration := func(experimentsMay string) string {
		return s.provider + s.roleBlock(name) +
			permissionBlock("this", "experiment", quote("*"), experimentsMay) + assignmentBlock(managed, roleAddress+".id")
	}
	cli := acctest.NewCLI(t, configuration("READ"))
	cli.Run(t, "apply", "-no-color", "-auto-approve")

	role := s.theRole(t, name)
	_, err := s.admin.AddRolePermission(t.Context(), role.ID, "registered_model", model, "EDIT")
	do(t, "give the role a permission behind Terraform's back", err)
	holders := make([]string, 2)
	for i := range holders {
		holders[i], _ = target.User(t)
		_, err := s.admin.AssignRole(t.Context(), holders[i], role.ID)
		do(t, "give a user the role", err)
	}

	planned := role.Permissions[0]
	do(t, "remove the permission of the configuration", s.admin.RemoveRolePermission(t.Context(), int64(planned.ID)))
	again, err := s.admin.AddRolePermission(t.Context(), role.ID, planned.ResourceType, planned.ResourcePattern, planned.Permission)
	do(t, "add the permission of the configuration again", err)
	if again.ID == planned.ID {
		t.Fatalf("the server gave the id %d of the permission a second time, so the test shows nothing", int64(planned.ID))
	}
	cli.Write(t, configuration("MANAGE"))
	prints(t, cli.Fails(t, "apply", "-no-color", "-auto-approve", "-refresh=false"),
		"Cannot change the role permission",
		fmt.Sprintf("The permission of the role %q for every experiment has the id %d on the server, and the Terraform state "+
			"has the id %d for it: it was removed and added again since the state was read. Nothing was changed. Plan "+
			"again, with the refresh that a plan has unless it is given `-refresh=false`: the read before that plan "+
			"finds the permission under the id it has, and the change goes to that one.",
			name, int64(again.ID), int64(planned.ID)))
	if left := s.theRole(t, name).Permissions; !slices.Contains(left, again) {
		t.Errorf("after an update that was refused the role has %+v, want the permission as it was added again: %+v", left, again)
	}
	cli.Run(t, "apply", "-no-color", "-auto-approve")

	prints(t, cli.Run(t, "plan", "-destroy", "-no-color"),
		"The permissions of the role will be deleted with it, and its holders lose it",
		fmt.Sprintf("This plan deletes the role %q, and with it 2 permissions (", name),
		"MANAGE on every experiment", fmt.Sprintf("EDIT on the registered model %q", model),
		"), and the assignments of the 3 users who hold it.",
		"What of this the same configuration manages, Terraform destroys before the role")
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve"),
		"The permissions of the role were deleted with it, and its holders lost it",
		fmt.Sprintf("The role %q is deleted, and with it 1 permission (EDIT on the registered model %q), and the "+
			"assignments of the 2 users who held it.", name, model),
		"Resources: 3 destroyed.")

	if _, found, err := s.roleNamed(t.Context(), s.workspace, name); err != nil || found {
		t.Errorf("the role %q after the destroy: found %t, %v", name, found, err)
	}
	for _, holder := range holders {
		if roles, err := s.admin.ListUserRoles(t.Context(), holder); err != nil || len(roles) != 0 {
			t.Errorf("the user %q holds %+v after the destroy of its role, %v; want nothing", holder, roles, err)
		}
	}
}

// A role is created in a workspace that exists. The two older tested
// releases would store one for a workspace the server does not have, so
// the provider asks first, on every release: nothing is sent, and the
// server has no role for that workspace afterwards.
//
// That nothing was sent is read off the requests of the provider, and a
// search that finds nothing proves nothing by itself: the second step
// creates the role in a workspace the server has, and that create is the
// one the search has to find.
func TestAccRoleResource_workspaceMissing(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	direct := place{server: acctest.AuthWS}.open(t, target)
	s, sent := direct.through(t)
	name, missing := direct.roleName(t), acctest.WorkspaceName()
	direct.rolesDeletedAfterwards(t, missing, name)
	configuration := func(workspace string) string {
		return s.provider + block(roleType, "this", fmt.Sprintf("name = %q", name), fmt.Sprintf("workspace = %q", workspace))
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             direct.rolesGone(&name),
		Steps: []resource.TestStep{
			{
				Config: configuration(missing),
				ExpectError: acctest.ErrorPattern(fmt.Sprintf("has no workspace %q, and a role is created in a workspace that "+
					"exists", missing)),
			},
			{
				Config:            configuration(direct.workspace),
				ConfigStateChecks: []statecheck.StateCheck{direct.roleIs(roleAddress, heldRole{name: name})},
				Check: func(*terraform.State) error {
					created := sentToRoles(sent(), "create")
					if want := fmt.Sprintf(`{"name":%q,"workspace":%q}`, name, direct.workspace); !slices.Equal(created, []string{want}) {
						return fmt.Errorf("the provider sent the requests %q that create a role, want the one for the workspace "+
							"the server has: %s", created, want)
					}
					roles, err := direct.admin.ListRoles(context.Background(), missing)
					if err != nil {
						return fmt.Errorf("list the roles of the workspace %q: %w", missing, err)
					}
					if len(roles) != 0 {
						return fmt.Errorf("the server has the roles %+v for a workspace it does not have", roles)
					}
					return nil
				},
			},
		},
	})
}

// A server without the basic-auth app has no roles and no permissions to
// give, and the plan of each of the four resources says so in one sentence.
// Each step plans and applies nothing: an error that only the apply gave
// would pass for none.
func TestAccRoleResources_withoutTheAuthApp(t *testing.T) {
	target := acctest.Use(t, acctest.Plain)
	t.Parallel()
	s := place{server: acctest.Plain}.open(t, target)
	needed := acctest.ErrorPattern("Roles, their permissions and assignments, and the permissions of single users: the server must run the basic-auth app; this server " +
		"reports no auth app")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: s.provider + s.roleBlock(acctest.RandomName("role")), PlanOnly: true, ExpectError: needed},
			{
				Config: s.provider + block(rolePermissionType, "this", "role_id = 1", `resource_type = "experiment"`,
					`resource_pattern = "*"`, `permission = "READ"`),
				PlanOnly: true, ExpectError: needed,
			},
			{Config: s.provider + assignmentBlock(acctest.RandomName("user"), "1"), PlanOnly: true, ExpectError: needed},
			{
				Config:   s.provider + s.grantBlock(acctest.RandomName("user"), "experiment", quote("*"), "READ"),
				PlanOnly: true, ExpectError: needed,
			},
		},
	})
}

// What a user is told who has a role in a workspace and may not manage it.
// The server lets such a user read the roles there, and refuses everything
// else in the words it has for a role that does not exist.
func TestAccRoleResources_notAManager(t *testing.T) {
	t.Parallel()
	inPlaces(t, asMember(), func(t *testing.T, s site) {
		name := s.roleName(t)
		made := s.madeRole(t, s.roleName(t))
		if read, err := s.owner.GetRole(t.Context(), made.ID); err != nil || read.Name != made.Name {
			t.Fatalf("a member of the workspace reads the role %q as %+v, %v; want the role", made.Name, read, err)
		}

		// Nothing was created: neither the role nor a permission of the role
		// that was there.
		nothingCreated := all(s.rolesGone(&name), func(*terraform.State) error {
			role, found, err := s.roleNamed(context.Background(), s.workspace, made.Name)
			if err != nil {
				return fmt.Errorf("the role %q after the test: %w", made.Name, err)
			}
			if !found || len(role.Permissions) != 0 {
				return fmt.Errorf("the role %q after the test: found %t, with %+v; want it without a permission",
					made.Name, found, role.Permissions)
			}
			return nil
		})

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             nothingCreated,
			Steps: []resource.TestStep{
				{
					Config: s.provider + s.roleBlock(name),
					ExpectError: inAnyOrder("Cannot create the role", "Permission denied", acctest.ErrorPattern(
						"MLflow's basic-auth app lets an administrator manage every role and its permissions, and a user "+
							"who holds MANAGE on a workspace through a role those of that workspace.").String()),
				},
				{
					// A permission of a role that is there is refused too, after
					// the read of the role that the provider starts with.
					Config: s.provider + block(rolePermissionType, "this", fmt.Sprintf("role_id = %d", made.ID),
						`resource_type = "experiment"`, `resource_pattern = "*"`, `permission = "READ"`),
					ExpectError: inAnyOrder("Cannot create the role permission", "Permission denied", acctest.ErrorPattern(
						"MLflow's basic-auth app lets an administrator manage every role and its permissions, and a user "+
							"who holds MANAGE on a workspace through a role those of that workspace.").String()),
				},
				{
					// A step that applies, for its check: the framework asks
					// what a destroy left only of a test that had a state, and
					// neither step above came to have one.
					Config: s.provider,
					Check:  nothingCreated,
				},
			},
		})
	})
}

// To a user who is not an administrator the server answers a role that is
// gone with a refusal, for the role, for its permissions and for who holds
// it. The plans fail with the way out, which is out of the state, and the
// apply after it creates all three again.
//
// A plan stops at the role and gets neither to its permission nor to its
// assignment, so their refusals are seen in a plan of its own, made when
// the role has left the state. Neither takes the refusal for an object that
// is gone: both are in the state until the test takes them out.
func TestAccRoleResources_goneForAManager(t *testing.T) {
	t.Parallel()
	inPlaces(t, map[acctest.Server][]place{acctest.AuthWS: {asManager()}}, func(t *testing.T, s site) {
		name := s.roleName(t)
		username, _ := s.madeUser(t)
		config := s.provider + s.roleBlock(name) + permissionBlock("this", "experiment", quote("*"), "READ") +
			assignmentBlock(username, roleAddress+".id")
		want := []statecheck.StateCheck{
			s.roleIs(roleAddress, heldRole{name: name}),
			s.permissionIs(rolePermissionAddress, heldPermission{"experiment", "*", "READ"}),
			s.assignmentIs(roleAssignmentAddress, username),
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.rolesGone(&name),
			Steps: []resource.TestStep{
				{Config: config, ConfigStateChecks: want},
				{
					PreConfig: func() {
						do(t, "delete the role", s.admin.DeleteRole(t.Context(), s.theRole(t, name).ID))
					},
					Config: config,
					ExpectError: acctest.ErrorPattern("the app answers in the same words for a role that does not exist. If " +
						"the role is gone, the plans of this resource keep failing with this refusal: take the resource out " +
						"of the state with `terraform state rm <address>`, and create or import it again."),
				},
				{
					PreConfig: func() { acctest.StateRm(t, name, roleAddress) },
					Config:    config,
					ExpectError: inAnyOrder(acctest.ErrorPattern("the app answers in the same words for a role that does not "+
						"exist. If its role is gone, the plans of this resource keep failing with this refusal: take the "+
						"resource out of the state with `terraform state rm <address>`, and create or import it again.").String(),
						acctest.ErrorPattern("answers in the same words for a role and for a user that do not exist. If the "+
							"role of this assignment is gone, the plans of this resource keep failing with this refusal: take "+
							"the resource out of the state with `terraform state rm <address>`, and create it again.").String()),
				},
				{
					PreConfig: func() {
						acctest.StateRm(t, name, rolePermissionAddress)
						acctest.StateRm(t, name, roleAssignmentAddress)
					},
					Config: config,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(rolePermissionAddress, plancheck.ResourceActionCreate),
						plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionCreate),
					}),
					ConfigStateChecks: want,
				},
			},
		})
	})
}

// What the validators take is what a server on PostgreSQL stores: the
// longest name, description and pattern, the pattern for a role and for a
// single user, whose permission the server keeps in the same column. With
// one character more the server refuses each, asked directly through the
// second client: the lengths of this test are the most it takes. And
// PostgreSQL gives no id
// twice, so a role that somebody deleted is told from one that was created
// after it: the read finds nothing under the id, and the plan creates the
// role.
func TestAccRoleResources_limits(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWSPG)
	t.Parallel()
	s := place{server: acctest.AuthWSPG, ownWorkspace: true}.open(t, target)
	padded := func(text string, length int) string { return text + strings.Repeat("n", length-len(text)) }
	name, newcomer := padded(acctest.RandomName("role"), 255), acctest.RandomName("role")
	description, pattern := padded("A description of the longest kind: ", 1024), padded(acctest.RandomName("model"), 255)
	username, _ := s.madeUser(t)
	config := s.provider + s.roleBlock(name, fmt.Sprintf("description = %q", description)) +
		permissionBlock("this", "registered_model", quote(pattern), "READ") +
		s.grantBlock(username, "registered_model", quote(pattern), "READ")
	want := []statecheck.StateCheck{
		s.roleIs(roleAddress, heldRole{name: name, description: description}),
		s.permissionIs(rolePermissionAddress, heldPermission{"registered_model", pattern, "READ"}),
		s.grantIs(heldGrant{username, "registered_model", pattern, "READ"}),
	}
	otherRole := statecheck.CompareValue(compare.ValuesDiffer())
	id := tfjsonpath.New("id")

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.rolesGone(&name),
		Steps: []resource.TestStep{
			{
				Config: config, ConfigStateChecks: append(want, otherRole.AddStateValue(roleAddress, id)),
				Check: func(*terraform.State) error {
					role, ctx := s.theRole(t, name), t.Context()
					_, longerName := s.admin.CreateRole(ctx, client.RoleSettings{Name: name + "n", Workspace: s.workspace})
					longer := description + "n"
					longerDescription := s.admin.UpdateRole(ctx, role.ID, client.RoleChange{Description: &longer})
					_, longerPattern := s.admin.AddRolePermission(ctx, role.ID, "registered_model", pattern+"n", "READ")
					longerGrant := s.server().GrantUserPermission(ctx, username, "registered_model", pattern+"n", "READ")
					// The newest tested release refuses a name and a description
					// itself, and leaves the pattern to the database, as the
					// older ones leave all three.
					for _, asked := range []struct {
						what string
						err  error
					}{
						{"a name of 256 characters", longerName}, {"a description of 1025 characters", longerDescription},
						{"a pattern of 256 characters", longerPattern},
						{"a pattern of 256 characters for a single user", longerGrant},
					} {
						if !client.IsBadRequest(asked.err) && !client.IsInvalidParameter(asked.err) {
							return fmt.Errorf("%s: the server answered %s, want a refusal", asked.what, said(asked.err))
						}
					}
					return nil
				},
			},
			{
				PreConfig: func() {
					old := s.theRole(t, name)
					do(t, "delete the role", s.admin.DeleteRole(t.Context(), old.ID))
					if next := s.madeRole(t, newcomer); next.ID == old.ID {
						t.Fatalf("PostgreSQL gave the id %d of a deleted role to the next one", old.ID)
					}
				},
				Config: config,
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionCreate),
					plancheck.ExpectResourceAction(rolePermissionAddress, plancheck.ResourceActionCreate),
				}),
				ConfigStateChecks: append(want, otherRole.AddStateValue(roleAddress, id)),
			},
		},
	})
}

// SQLite gives the id of its newest role to the next one when that role is
// deleted. A role in another workspace under the id of the state is such a
// one, because nothing moves a role: the read says so, the resource leaves
// the state, and the apply creates the role of the configuration and leaves
// the other alone.
//
// So does a permission of the role. The role that took the id has a
// permission of its own for the same type and pattern, as the roles have
// that the server makes with every workspace: it is not read as the
// permission of the state, and neither the apply nor the destroy changes or
// removes it.
//
// So does an assignment of the role. The user of the configuration holds
// the role that took the id, by somebody's doing: that is not read as the
// assignment of the state, and a destroy without a refresh, which has the
// assignment of the state to take away, takes that role from nobody.
//
// The id is given again only while no other role was created in between,
// and the tests beside this one create roles. So the test tries until the
// newcomer has the id.
func TestAccRoleResource_idGivenAgain(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	other := target.Workspace(t)
	name, newcomerName := s.roleName(t), acctest.RandomName("role")
	holder, _ := s.madeUser(t)
	cli := acctest.NewCLI(t, s.provider+s.roleBlock(name)+permissionBlock("this", "workspace", quote("*"), "USE")+
		assignmentBlock(holder, roleAddress+".id"))

	var newcomer client.Role
	const attempts = 20
	for attempt := 1; ; attempt++ {
		cli.Run(t, "apply", "-no-color", "-auto-approve")
		old := s.theRole(t, name)
		do(t, "delete the role", s.admin.DeleteRole(t.Context(), old.ID))
		var err error
		newcomer, err = s.admin.CreateRole(t.Context(), client.RoleSettings{Name: newcomerName, Workspace: other})
		do(t, "create a role in another workspace", err)
		if newcomer.ID == old.ID {
			break
		}
		do(t, "delete the role that got another id", s.admin.DeleteRole(t.Context(), newcomer.ID))
		if attempt == attempts {
			t.Fatalf("in %d attempts no role got the id of the role that was deleted right before it", attempts)
		}
	}

	theirs, err := s.admin.AddRolePermission(t.Context(), newcomer.ID, "workspace", "*", "MANAGE")
	do(t, "give the role that took the id a permission for its workspace", err)
	// The user of the configuration holds that role too, by somebody's
	// doing: an assignment of that role to that user, and not the one of
	// the state.
	held, err := s.admin.AssignRole(t.Context(), holder, newcomer.ID)
	do(t, "give the role that took the id to the user", err)
	// untouched fails the test unless the role that took the id is as it
	// was created, with its one permission and its one holder.
	untouched := func(when string) {
		t.Helper()
		left, err := s.admin.GetRole(t.Context(), newcomer.ID)
		if err != nil || left.Name != newcomerName || left.Workspace != other || !slices.Equal(left.Permissions, []client.RolePermission{theirs}) {
			t.Errorf("%s the role that took the id is %+v, %v; want it as it was created, with the permission %+v",
				when, left, err, theirs)
		}
		holders, err := s.admin.ListRoleAssignments(t.Context(), newcomer.ID)
		if err != nil || !slices.Equal(holders, []client.RoleAssignment{held}) {
			t.Errorf("%s the role that took the id is held by %+v, %v; want the one assignment %+v", when, holders, err, held)
		}
	}

	prints(t, cli.Run(t, "plan", "-no-color"),
		"The role is another one than the one in the state",
		fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q, and the Terraform state has "+
			"that id for the role %q in the workspace %q.", newcomer.ID, other, newcomerName, name, s.workspace),
		"The role of the permission is another one than the one in the state",
		fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q, and the Terraform state has a "+
			"permission for the workspace of the role with that id in the workspace %q.",
			newcomer.ID, other, newcomerName, s.workspace),
		"The role of the assignment is another one than the one in the state",
		fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q, and the Terraform state has "+
			"the user %q as a holder of the role with that id in the workspace %q.",
			newcomer.ID, other, newcomerName, holder, s.workspace),
		"Plan: 3 to add, 0 to change, 0 to destroy.")
	// A destroy that is not preceded by a read has the assignment of the
	// state to take away, under an id that is the newcomer's by now.
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve", "-refresh=false", "-target="+roleAssignmentAddress),
		"The role assignment was gone already",
		fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q", newcomer.ID, other, newcomerName),
		"Nothing was removed.")
	untouched("after the destroy of the assignment without a refresh")
	cli.Run(t, "apply", "-no-color", "-auto-approve")

	created := s.theRole(t, name)
	if created.ID == newcomer.ID {
		t.Errorf("the role of the configuration has the id %d of the role that took the id of the state", created.ID)
	}
	if len(created.Permissions) != 1 || created.Permissions[0].ResourceType != "workspace" || created.Permissions[0].Permission != "USE" {
		t.Errorf("the role of the configuration has the permissions %+v, want the one of the configuration", created.Permissions)
	}
	if holders, err := s.admin.ListRoleAssignments(t.Context(), created.ID); err != nil || len(holders) != 1 || holders[0].UserID != held.UserID {
		t.Errorf("the role of the configuration is held by %+v, %v; want the user of the configuration alone", holders, err)
	}
	untouched("after the apply")
	cli.Run(t, "destroy", "-no-color", "-auto-approve")
	untouched("after the destroy of the configuration")
}

// since reports whether the release that the lane declares has what a row
// of the capability table dates. It is read from the declaration and the
// table, never from what the server reports.
func (s site) since(feature capability.Feature) bool {
	row, found := capability.Lookup(feature)
	return found && !s.target.Declared.Version.Less(row.Since)
}

// What the plan refuses for the release of the lane: a type and a
// permission that no tested release has, on every lane, and on a lane of an
// older release what came after it. Nothing of what was refused was sent,
// which the requests of the provider show, and what the release has is
// stored, which the server shows. A release that has a type also says
// itself what it does not take for it, and that sentence is passed on.
func TestAccRolePermission_refused(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	direct := place{server: acctest.Auth}.open(t, target)
	s, sent := direct.through(t)
	name := direct.roleName(t)
	role := s.provider + s.roleBlock(name)
	permission := func(resourceType, pattern, may string) string {
		return role + permissionBlock("this", resourceType, quote(pattern), may)
	}
	release := target.Declared.Version
	// A permission that every release takes comes first. Its request is the
	// one the search of the last step has to find: on a lane whose release
	// has none of the values below, nothing else is sent, and a search that
	// finds nothing proves nothing by itself.
	stored := fmt.Sprintf(`"resource_type":"experiment","resource_pattern":"*","permission":%q`, "READ")
	steps := []resource.TestStep{{
		Config: permission("experiment", "*", "READ"),
		ConfigStateChecks: []statecheck.StateCheck{
			direct.permissionIs(rolePermissionAddress, heldPermission{"experiment", "*", "READ"}),
		},
	}}
	// marks are the texts that a request has only when it carries a value
	// that the plan had to refuse.
	var marks []string
	for _, attempt := range []struct {
		resourceType, may string
		// what and value are how the plan names what the release lacks.
		what, value string
		// needs is the row that dates the value; none for a value that no
		// tested release has.
		needs capability.Feature
	}{
		{resourceType: "webhook", may: "READ", what: "resource type", value: "webhook"},
		{resourceType: "experiment", may: "OWN", what: "permission", value: "OWN"},
		{resourceType: "registered_model", may: "DENY", what: "permission", value: "DENY", needs: capability.RolePermissionDeny},
		{resourceType: "mcp_server", may: "READ", what: "resource type", value: "mcp_server", needs: capability.MCPServers},
		{resourceType: "run", may: "READ", what: "resource type", value: "run", needs: capability.RolePermissionParts},
		{resourceType: "skill", may: "READ", what: "resource type", value: "skill", needs: capability.Skills},
	} {
		if attempt.needs != "" && direct.since(attempt.needs) {
			steps = append(steps, resource.TestStep{
				Config: permission(attempt.resourceType, "*", attempt.may),
				ConfigStateChecks: []statecheck.StateCheck{
					direct.permissionIs(rolePermissionAddress, heldPermission{attempt.resourceType, "*", attempt.may}),
				},
			})
			continue
		}
		mark := fmt.Sprintf("%q:%q", "resource_type", attempt.value)
		if attempt.what == "permission" {
			mark = fmt.Sprintf("%q:%q", "permission", attempt.value)
		}
		marks = append(marks, mark)
		steps = append(steps, resource.TestStep{
			Config: permission(attempt.resourceType, "*", attempt.may),
			ExpectError: acctest.ErrorPattern(fmt.Sprintf("MLflow %s, which the server runs, does not have the %s %s. It has:",
				release, attempt.what, attempt.value)),
		})
	}
	// What a release says itself about a type it has.
	if direct.since(capability.RolePermissionParts) {
		steps = append(steps, resource.TestStep{
			Config: permission("run", "a-run", "READ"),
			ExpectError: acctest.ErrorPattern("Invalid resource_pattern 'a-run' for resource_type='run'. This resource type " +
				"supports only wildcard ('*') grants."),
		})
	}
	if direct.since(capability.Skills) {
		steps = append(steps, resource.TestStep{
			Config:      permission("skill", "*", "USE"),
			ExpectError: acctest.ErrorPattern("Invalid permission 'USE' for resource_type='skill'."),
		})
	}
	steps = append(steps, resource.TestStep{
		Config: role,
		Check: func(*terraform.State) error {
			bodies := rolePermissionsSent(sent())
			if !slices.ContainsFunc(bodies, func(body string) bool { return strings.Contains(body, stored) }) {
				return fmt.Errorf("the requests that add a permission are %q, and none has %s, which the first step sent: "+
					"the search for what was not sent looks at nothing", bodies, stored)
			}
			for _, mark := range marks {
				if index := slices.IndexFunc(bodies, func(body string) bool { return strings.Contains(body, mark) }); index >= 0 {
					return fmt.Errorf("the provider sent %s, which the plan had to refuse for MLflow %s", bodies[index], release)
				}
			}
			if left := direct.theRole(t, name).Permissions; len(left) != 0 {
				return fmt.Errorf("the role has %+v, want no permission", left)
			}
			return nil
		},
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             direct.rolesGone(&name),
		Steps:                    steps,
	})
}

var (
	testedNames = regexp.MustCompile("The tested MLflow releases have ((`[A-Za-z_]+`(, )?)+)")
	namedSpan   = regexp.MustCompile("`([A-Za-z_]+)`")
	listedSpan  = regexp.MustCompile(`'([A-Za-z_]+)'`)
)

// documentedNames returns the names the docs give to choose from for an
// attribute of a permission: those of the sentence about the tested
// releases.
func documentedNames(t *testing.T, attribute string) []string {
	t.Helper()
	sentence := testedNames.FindStringSubmatch(describedAs(t, rolePermissionType, attribute))
	if sentence == nil {
		t.Fatalf("the description of %s has no sentence about what the tested MLflow releases have", attribute)
	}
	matches := namedSpan.FindAllStringSubmatch(sentence[1], -1)
	names := make([]string, len(matches))
	for i, match := range matches {
		names[i] = match[1]
	}
	return names
}

// listedAfter returns the names that a sentence of the server lists after
// some words, each in single quotes.
func listedAfter(t *testing.T, err error, words string) []string {
	t.Helper()
	if !client.IsInvalidParameter(err) {
		t.Fatalf("the server answered %s, want a refusal that lists what it takes", said(err))
	}
	_, list, found := strings.Cut(err.Error(), words)
	if !found {
		t.Fatalf("the refusal of the server has no %q: %v", words, err)
	}
	matches := listedSpan.FindAllStringSubmatch(list, -1)
	names := make([]string, len(matches))
	for i, match := range matches {
		names[i] = match[1]
	}
	return names
}

// The types and the permissions of a role permission. What the docs list
// is what this test names, and of that the server of the lane lists itself
// exactly what the capability table gives its release. The server takes
// each of those, and takes nothing of what the provider refuses for every
// release.
func TestAccRolePermission_choices(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	parts := []string{
		"assessment", "logged_model", "mcp_server_version", "prompt_version", "registered_model_version", "review_queue",
		"run", "scorer_version", "trace",
	}
	types := []string{
		"assessment", "experiment", "gateway_endpoint", "gateway_model_definition", "gateway_secret", "logged_model",
		"mcp_server", "mcp_server_version", "prompt", "prompt_version", "registered_model", "registered_model_version",
		"review_queue", "run", "scorer", "scorer_version", "skill", "trace", "workspace",
	}
	permissions := []string{"READ", "USE", "EDIT", "MANAGE", "DENY"}
	for _, listed := range []struct {
		what         string
		docs, proven []string
	}{
		{"the types", documentedNames(t, "resource_type"), types},
		{"the permissions", documentedNames(t, "permission"), permissions},
	} {
		if !slices.Equal(listed.docs, listed.proven) {
			t.Errorf("the docs list %s\n  %v\nand this test proves\n  %v", listed.what, listed.docs, listed.proven)
		}
	}
	// What the release of the lane has of them, by the capability table.
	var typesOfLane, permissionsOfLane []string
	for _, name := range types {
		switch {
		case name == "mcp_server" && !s.since(capability.MCPServers):
		case name == "skill" && !s.since(capability.Skills):
		case slices.Contains(parts, name) && !s.since(capability.RolePermissionParts):
		default:
			typesOfLane = append(typesOfLane, name)
		}
	}
	for _, name := range permissions {
		if name != "DENY" || s.since(capability.RolePermissionDeny) {
			permissionsOfLane = append(permissionsOfLane, name)
		}
	}

	role := s.madeRole(t, s.roleName(t))
	add := func(resourceType, pattern, permission string) error {
		_, err := s.admin.AddRolePermission(t.Context(), role.ID, resourceType, pattern, permission)
		return err
	}
	if got := listedAfter(t, add("webhook", "*", "READ"), "Valid resource types are:"); !slices.Equal(got, typesOfLane) {
		t.Errorf("the server lists the types\n  %v\nand the capability table gives MLflow %s\n  %v",
			got, target.Declared.Version, typesOfLane)
	}
	// The server lists the word for no permission among those it knows, and
	// stores it for no role: the provider refuses it for every release.
	known := listedAfter(t, add("experiment", "*", "read"), "Valid permissions are:")
	if got := slices.DeleteFunc(known, func(name string) bool { return name == "NO_PERMISSIONS" }); !slices.Equal(got, permissionsOfLane) {
		t.Errorf("the server lists the permissions\n  %v\nand the capability table gives MLflow %s\n  %v",
			got, target.Declared.Version, permissionsOfLane)
	}
	if len(known) != len(permissionsOfLane)+1 {
		t.Errorf("the server knows the permissions %v, want those of the table and NO_PERMISSIONS", known)
	}
	for _, refused := range []struct{ what, resourceType, pattern, permission string }{
		{"no permission", "experiment", "*", "NO_PERMISSIONS"},
		{"a workspace by a name", "workspace", s.workspace, "USE"},
		{"a workspace to read", "workspace", "*", "READ"},
		{"a type in upper case", "EXPERIMENT", "*", "READ"},
	} {
		if err := add(refused.resourceType, refused.pattern, refused.permission); !client.IsInvalidParameter(err) {
			t.Errorf("%s: the server answered %s, want a refusal", refused.what, said(err))
		}
	}
	// Every type of the release, for every object of it, with every
	// permission of the release that the type takes.
	for _, resourceType := range typesOfLane {
		may := permissionsOfLane
		switch resourceType {
		case "workspace":
			may = []string{"USE", "MANAGE"}
		case "skill":
			may = slices.DeleteFunc(slices.Clone(may), func(name string) bool { return name == "USE" })
		}
		added, err := s.admin.AddRolePermission(t.Context(), role.ID, resourceType, "*", may[0])
		do(t, fmt.Sprintf("add a permission for the type %s", resourceType), err)
		for _, permission := range may[1:] {
			do(t, fmt.Sprintf("change the permission for the type %s to %s", resourceType, permission),
				s.admin.SetRolePermission(t.Context(), int64(added.ID), permission))
		}
	}
	if stored := s.theRole(t, role.Name).Permissions; len(stored) != len(typesOfLane) {
		t.Errorf("the role has %d permissions, want one for each of the %d types: %+v", len(stored), len(typesOfLane), stored)
	}
}

// A permission is proven by what it does. A user who holds the role reads
// the registered model that a permission names and does not change it,
// reads no other, and changes the experiment whose id another permission
// takes from its resource without being let to delete it. After an update
// of the first permission in place the user changes the model too.
func TestAccRolePermission_works(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithRoles(), func(t *testing.T, s site) {
		name, named, other := s.roleName(t), acctest.RandomName("model"), acctest.RandomName("model")
		for _, model := range []string{named, other} {
			_, err := s.server().CreateRegisteredModel(t.Context(), model, "", nil)
			do(t, "create a registered model", err)
		}
		username, password := s.target.User(t)
		holder := s.as(t, username, password).InWorkspace(s.workspace)
		const (
			models      = "mlflow_role_permission.model"
			experiments = "mlflow_role_permission.experiment"
		)
		// The workspace is deleted with what it holds when the test is over,
		// the experiment that the destroy leaves deleted included.
		// The tag is the one the holder writes, with the value it writes:
		// the server takes or refuses the write, and no plan differs after it.
		experiment := block("mlflow_experiment", "this", s.lines(acctest.RandomName("experiment"), `tags = { team = "a" }`)...)
		configuration := func(modelMay string) string {
			return s.provider + s.roleBlock(name) + experiment +
				permissionBlock("workspace", "workspace", quote("*"), "USE") +
				permissionBlock("model", "registered_model", quote(named), modelMay) +
				permissionBlock("experiment", "experiment", "mlflow_experiment.this.id", "EDIT")
		}
		readOnly, editing := configuration("READ"), configuration("EDIT")
		experimentID := func(state *terraform.State) string {
			return state.RootModule().Resources["mlflow_experiment.this"].Primary.ID
		}
		refused := func(what string, err error) error {
			if !client.IsPermissionDenied(err) {
				return fmt.Errorf("%s: the server answered %s, want a refusal", what, said(err))
			}
			return nil
		}
		allowed := func(what string, err error) error {
			if err != nil {
				return fmt.Errorf("%s: %w", what, err)
			}
			return nil
		}
		first := func(checks ...error) error {
			for _, err := range checks {
				if err != nil {
					return err
				}
			}
			return nil
		}
		ctx := t.Context()

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.rolesGone(&name),
			Steps: []resource.TestStep{
				{
					Config: readOnly,
					ConfigStateChecks: []statecheck.StateCheck{
						s.permissionIs(models, heldPermission{"registered_model", named, "READ"}),
					},
					Check: func(state *terraform.State) error {
						_, before := holder.GetRegisteredModel(ctx, named)
						if err := refused("the model, before the user holds the role", before); err != nil {
							return err
						}
						if _, err := s.admin.AssignRole(ctx, username, s.theRole(t, name).ID); err != nil {
							return fmt.Errorf("give the user the role: %w", err)
						}
						_, read := holder.GetRegisteredModel(ctx, named)
						_, readOther := holder.GetRegisteredModel(ctx, other)
						return first(
							allowed("read the model that the permission names", read),
							refused("change that model", holder.SetRegisteredModelDescription(ctx, named, "Changed by the holder.")),
							refused("read a model that no permission names", readOther),
							allowed("change the experiment", holder.SetExperimentTag(ctx, experimentID(state), "team", "a")),
							refused("delete the experiment", holder.DeleteExperiment(ctx, experimentID(state))),
						)
					},
				},
				{
					Config: editing,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(models, plancheck.ResourceActionUpdate),
						plancheck.ExpectResourceAction(experiments, plancheck.ResourceActionNoop),
					}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.permissionIs(models, heldPermission{"registered_model", named, "EDIT"}),
					},
					Check: func(*terraform.State) error {
						return first(
							allowed("change the model that the permission names", holder.SetRegisteredModelDescription(ctx, named, "Changed by the holder.")),
							refused("delete that model", holder.DeleteRegisteredModel(ctx, named)),
							refused("change a model that no permission names", holder.SetRegisteredModelDescription(ctx, other, "Changed.")),
						)
					},
				},
			},
		})
	})
}

// The order in which a CLI changes a registered model and a permission that
// names it, which nothing but the CLI decides. With the pattern as a
// reference to the name of the model, a new name for the model goes through
// on every release: the permission is removed, the model renamed and the
// permission added for the new name. From the release that refuses to
// rename such a model on, the same change is refused where the pattern has
// the name written out, and where the permission has create_before_destroy;
// before, the server renames the model and leaves the permission with the
// old name. A model that leaves the configuration with its permission is
// destroyed after it. One that leaves it alone, while a permission with the
// name written out stays, is not deleted by a release that refuses that; an
// older one deletes it and leaves the permission behind.
//
// A permission that gets another role is updated in place, and no update is
// sent before the destroy of what the permission refers to. Where its role
// and the model are replaced in one apply, a depends_on on the model in the
// role has the role destroyed first, with its permissions, and no release
// refuses the delete of the model: without that line the two destroys are
// side by side, which is a race and no test. Where the role it had stays,
// the model is deleted while that role has the permission, which a release
// that guards a model refuses until the permission is replaced with it: the
// way on that the error names for every role.
func TestAccRolePermission_modelOrder(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	first, second, third := acctest.RandomName("model"), acctest.RandomName("model"), acctest.RandomName("model")
	// Registered first, so that it runs after the role is gone: a server
	// that guards a model does not delete one that a permission names.
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		for _, model := range []string{first, second, third} {
			if err := s.admin.DeleteRegisteredModel(cleanup, model); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete the registered model %q: %v", model, err)
			}
		}
	})
	name := s.roleName(t)
	const (
		byReference = "mlflow_registered_model.this.name"
		before      = "lifecycle {\n    create_before_destroy = true\n  }"
		removed     = "mlflow_role_permission.this: Destruction complete"
		added       = "mlflow_role_permission.this: Creation complete"
		renamed     = "mlflow_registered_model.this: Modifications complete"
		deleted     = "mlflow_registered_model.this: Destruction complete"
	)
	role := s.provider + s.roleBlock(name)
	configuration := func(model, pattern string, more ...string) string {
		return role + block("mlflow_registered_model", "this", fmt.Sprintf("name = %q", model)) +
			permissionBlock("this", "registered_model", pattern, "READ", more...)
	}
	apply := []string{"apply", "-no-color", "-auto-approve"}
	inOrder := func(output string, events ...string) {
		t.Helper()
		last := -1
		for _, event := range events {
			at := strings.Index(output, event)
			if at < 0 || at < last {
				t.Fatalf("the output does not have %q in this order:\n%s", events, output)
			}
			last = at
		}
	}
	// names is what the permissions of the role name.
	names := func() []string {
		permissions := s.theRole(t, name).Permissions
		patterns := make([]string, len(permissions))
		for i, permission := range permissions {
			patterns[i] = permission.ResourcePattern
		}
		return patterns
	}
	exists := func(model string) bool {
		_, err := s.admin.GetRegisteredModel(t.Context(), model)
		if err != nil && !client.IsNotFound(err) {
			t.Fatalf("read the registered model %q: %v", model, err)
		}
		return err == nil
	}
	renameRefused, deleteRefused := capability.ModelGrantsChecked()
	guarded := !target.Declared.Version.Less(renameRefused)

	cli := acctest.NewCLI(t, configuration(first, byReference))
	cli.Run(t, apply...)

	// A reference: the CLI takes the permission out of the way itself.
	cli.Write(t, configuration(second, byReference))
	inOrder(cli.Run(t, apply...), removed, renamed, added)
	if !exists(second) || exists(first) || !slices.Equal(names(), []string{second}) {
		t.Fatalf("after the rename the server has the model under its new name: %t, under its old one: %t, and the role "+
			"names %v", exists(second), exists(first), names())
	}

	// create_before_destroy turns the order around: the permission for the
	// old name is still there when the rename arrives.
	cli.Write(t, configuration(second, byReference, before))
	cli.Run(t, apply...)
	cli.Write(t, configuration(third, byReference, before))
	if guarded {
		prints(t, cli.Fails(t, apply...), "Cannot rename the registered model", "role grants reference these names",
			"Where the permission is an mlflow_role_permission or an mlflow_user_permission of this configuration",
			"no create_before_destroy")
		if !exists(second) || exists(third) {
			t.Fatalf("after the refused rename the server has the model under its old name: %t, under the new one: %t",
				exists(second), exists(third))
		}
		// The line is read from the configuration for a resource that is in
		// it: taken away together with the new name, the rename goes through.
		cli.Write(t, configuration(third, byReference))
		inOrder(cli.Run(t, apply...), removed, renamed, added)
	} else {
		cli.Run(t, apply...)
		cli.Write(t, configuration(third, byReference))
		cli.Run(t, apply...)
	}
	if !exists(third) || !slices.Equal(names(), []string{third}) {
		t.Fatalf("the server has the model under its last name: %t, and the role names %v", exists(third), names())
	}

	// The name written out: the CLI knows of no order between the two.
	last := third
	cli.Write(t, configuration(third, quote(third)))
	plansNothing(t, cli)
	cli.Write(t, configuration(first, quote(third)))
	if guarded {
		prints(t, cli.Fails(t, apply...), "Cannot rename the registered model", "role grants reference these names",
			"when its resource_pattern is a reference to the name of this resource and not the name written out")
		if !exists(third) || exists(first) {
			t.Fatalf("after the refused rename the server has the model under its old name: %t, under the new one: %t",
				exists(third), exists(first))
		}
	} else {
		// An older release renames the model and leaves the permission with
		// the name it had.
		cli.Run(t, apply...)
		if !exists(first) || !slices.Equal(names(), []string{third}) {
			t.Fatalf("after the rename the server has the model under its new name: %t, and the role names %v",
				exists(first), names())
		}
		last = first
	}
	cli.Write(t, configuration(last, byReference))
	cli.Run(t, apply...)

	// The model leaves the configuration, and a permission that names it by
	// the name written out stays.
	cli.Write(t, role+permissionBlock("this", "registered_model", quote(last), "READ"))
	if !target.Declared.Version.Less(deleteRefused) {
		prints(t, cli.Fails(t, apply...), "Cannot delete the registered model", "role grants reference it by exact name",
			"Where the permission is an mlflow_role_permission or an mlflow_user_permission of this configuration")
		if !exists(last) {
			t.Fatal("the server refused to delete the registered model, and the model is gone")
		}
	} else {
		// A release that does not refuse deletes the model and leaves the
		// permission, for the next model of that name.
		cli.Run(t, apply...)
		if exists(last) || !slices.Equal(names(), []string{last}) {
			t.Fatalf("after the destroy the server has the model: %t, and the role names %v", exists(last), names())
		}
	}
	cli.Write(t, configuration(last, byReference))
	cli.Run(t, apply...)

	// The role and the model are replaced in one apply, and the permission
	// is updated in place. The line that orders the two destroys is written
	// in the same change, and the role goes first, with its permission.
	const (
		ordered       = "depends_on = [mlflow_registered_model.this]"
		roleDestroyed = "mlflow_role.this: Destruction complete"
		moved         = "mlflow_role_permission.this: Modifications complete"
		replaceModel  = "-replace=mlflow_registered_model.this"
	)
	model := block("mlflow_registered_model", "this", fmt.Sprintf("name = %q", last))
	cli.Write(t, s.provider+s.roleBlock(name, ordered)+model+permissionBlock("this", "registered_model", byReference, "READ"))
	inOrder(cli.Run(t, slices.Concat(apply, []string{"-replace=mlflow_role.this", replaceModel})...),
		roleDestroyed, deleted, moved)
	s.modelIsNamedBy(t, "after the role and the model were replaced", last, map[string][]string{name: {last}})

	// The permission goes to a role that stays, and so does the role it had.
	// Its update waits for the new model, so the model is deleted while the
	// role from before has the permission.
	other := s.roleName(t)
	cli.Write(t, role+block(roleType, "other", s.lines(other)...)+model+block(rolePermissionType, "this",
		"role_id = mlflow_role.other.id", `resource_type = "registered_model"`, "resource_pattern = "+byReference,
		`permission = "READ"`))
	if !target.Declared.Version.Less(deleteRefused) {
		prints(t, cli.Fails(t, slices.Concat(apply, []string{replaceModel})...), "Cannot delete the registered model",
			"role grants reference it by exact name",
			"An mlflow_role_permission whose role_id changes in the apply that destroys or replaces the model is the "+
				"exception",
			"Apply with -replace=mlflow_role_permission.<name>, with the name of the permission")
		s.modelIsNamedBy(t, "after the refused delete", last, map[string][]string{name: {last}, other: {}})
		// The way on that the error names: a replacement is a destroy, which
		// the CLI sends before the destroy of the model.
		inOrder(cli.Run(t, slices.Concat(apply, []string{replaceModel, "-replace=mlflow_role_permission.this"})...),
			removed, deleted, added)
	} else {
		inOrder(cli.Run(t, slices.Concat(apply, []string{replaceModel})...), deleted, moved)
	}
	s.modelIsNamedBy(t, "after the permission went to another role", last, map[string][]string{name: {}, other: {last}})

	// Both leave the configuration: the permission goes first.
	cli.Write(t, role)
	inOrder(cli.Run(t, apply...), removed, deleted)
	if exists(last) || len(names()) != 0 {
		t.Errorf("after both left the configuration the server has the model: %t, and the role names %v", exists(last), names())
	}
	cli.Run(t, "destroy", "-no-color", "-auto-approve")
}

// modelIsNamedBy fails the test unless the server has a registered model,
// and each of the roles has permissions for exactly the patterns given, in
// the order of the server.
func (s site) modelIsNamedBy(t *testing.T, when, model string, patterns map[string][]string) {
	t.Helper()
	if _, err := s.admin.GetRegisteredModel(t.Context(), model); err != nil {
		t.Fatalf("%s the server does not return the registered model %q: %v", when, model, err)
	}
	for role, want := range patterns {
		var got []string
		for _, permission := range s.theRole(t, role).Permissions {
			got = append(got, permission.ResourcePattern)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s the role %q names %v, want %v", when, role, got, want)
		}
	}
}

// The example of the page of the role has to work as it is printed there,
// but for one line: the workspace of the test is deleted with what it
// holds. As it is printed, the destroy moves the experiment, which a destroy
// leaves deleted, to the default workspace, where only `mlflow gc` removes
// it; one test of the suite has experiments moved, and removes them. The
// names are fixed, so no other test has a workspace of this name.
func TestAccRoleResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_role/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	const workspace = "ml-platform"
	s.workspace = workspace
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := acctest.RemoveWorkspace(cleanup, s.admin, workspace); err != nil {
			t.Errorf("delete the workspace %q: %v", workspace, err)
		}
	})
	const named = "name = \"ml-platform\"\n"
	configuration := replaced(t, string(example), map[string]string{named: named + "  delete_mode = \"CASCADE\"\n"})
	name := "engineers"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			if _, err := s.admin.GetWorkspace(context.Background(), workspace); !client.IsNotFound(err) {
				return fmt.Errorf("the workspace %q after the destroy: %s, want it gone", workspace, said(err))
			}
			return nil
		},
		Steps: []resource.TestStep{{
			Config: s.provider + configuration,
			ConfigStateChecks: []statecheck.StateCheck{
				s.roleIs("mlflow_role.engineers", heldRole{
					name: name, description: "Trains and registers the models of the platform team.",
				}),
				s.permissionIs("mlflow_role_permission.use_workspace", heldPermission{"workspace", "*", "USE"}),
				s.permissionIs("mlflow_role_permission.read_models", heldPermission{"registered_model", "*", "READ"}),
			},
			// The third permission names the experiment of the example by the
			// id the server gave it.
			Check: func(*terraform.State) error {
				experiment, err := s.server().GetExperimentByName(t.Context(), "baseline")
				if err != nil {
					return fmt.Errorf("the experiment of the example: %w", err)
				}
				for _, permission := range s.theRole(t, name).Permissions {
					if permission.ResourceType == "experiment" && permission.ResourcePattern == experiment.ID &&
						permission.Permission == "EDIT" {
						return nil
					}
				}
				return fmt.Errorf("the role has no permission to edit the experiment %s", experiment.ID)
			},
		}},
	})
}

// The example of the page of the permission has to work as it is printed
// there. Its names are fixed, so no other test has a role or a registered
// model of these names.
func TestAccRolePermissionResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_role_permission/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	name, model := "model-reviewers", "demand-forecast"
	// Registered first, so that it runs after the role is gone.
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := s.admin.DeleteRegisteredModel(cleanup, model); err != nil && !client.IsNotFound(err) {
			t.Errorf("delete the registered model %q: %v", model, err)
		}
	})
	s.rolesDeletedAfterwards(t, s.workspace, name)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.rolesGone(&name),
		Steps: []resource.TestStep{{
			Config: s.provider + string(example),
			ConfigStateChecks: []statecheck.StateCheck{
				s.roleIs("mlflow_role.reviewers", heldRole{
					name: name, description: "Reviews the models before they go to production.",
				}),
				s.permissionIs("mlflow_role_permission.edit_forecast", heldPermission{"registered_model", model, "EDIT"}),
				s.permissionIs("mlflow_role_permission.read_experiments", heldPermission{"experiment", "*", "READ"}),
			},
		}},
	})
}
