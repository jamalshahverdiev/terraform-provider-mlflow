package provider_test

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/config"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// Create, an empty plan after apply and after a refresh, import, the update
// in place of what can change, a replacement, destroy, and create again:
// the life of the assignment of a role to a user and of a permission that
// the user holds directly, which nothing interferes with. Both are for the
// same user, and the permission is for a registered model that it names by
// a reference.
//
// The permission changes in place, and what shows it is that it keeps its
// id. The assignment changes in place too: another role moves it. The user
// is given the new role before the old one is taken from it, which is read
// off the requests of the provider, and the server is asked both ways what
// became of both roles. Another user replaces both resources.
//
// A user who manages the workspace and is no administrator goes through the
// same steps but one: the import of an assignment needs an administrator,
// and such a user is told so.
func TestAccUserAccess_basic(t *testing.T) {
	t.Parallel()
	inPlaces(t, withRoles(), func(t *testing.T, direct site) {
		s, sent := direct.through(t)
		name, other, model := s.roleName(t), s.roleName(t), acctest.RandomName("model")
		first, _ := s.madeUser(t)
		second, _ := s.madeUser(t)
		registered := s.modelBlock(t, model)
		const otherRole = "mlflow_role.other"
		configuration := func(username, role, may string) string {
			return s.provider + s.roleBlock(name) + block(roleType, "other", s.lines(other)...) + registered +
				assignmentBlock(username, role+".id") +
				s.grantBlock(username, "registered_model", modelByReference, may)
		}
		held := func(username, may string) []statecheck.StateCheck {
			return []statecheck.StateCheck{
				s.assignmentIs(roleAssignmentAddress, username),
				s.grantIs(heldGrant{username, "registered_model", model, may}),
			}
		}
		// before is how many requests the provider had sent when the step
		// that moves the assignment began.
		var before int
		sameGrant := statecheck.CompareValue(compare.ValuesSame())
		id := tfjsonpath.New("id")
		grantID := func(attributes map[string]string) string {
			return s.importID(attributes["username"] + "/registered_model/" + model)
		}
		assignmentID := func(attributes map[string]string) string {
			return attributes["role_id"] + "/" + attributes["username"]
		}

		steps := []resource.TestStep{
			{
				Config: configuration(first, roleAddress, "READ"),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionCreate),
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionCreate),
				}),
				ConfigStateChecks: append(held(first, "READ"), sameGrant.AddStateValue(userPermissionAddress, id)),
			},
			{
				RefreshState: true,
				RefreshPlanChecks: resource.RefreshPlanChecks{
					PostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			{
				// By the user, the type and the pattern, with the workspace in
				// front where the permission is not in the one of the provider.
				ResourceName:      userPermissionAddress,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importedBy(userPermissionAddress, grantID),
			},
			{
				// The same import as a block of the configuration: the plan
				// that imports has nothing else to do.
				ResourceName:      userPermissionAddress,
				ImportState:       true,
				ImportStateKind:   resource.ImportBlockWithID,
				ImportStateIdFunc: importedBy(userPermissionAddress, grantID),
			},
		}
		if !s.nonAdmin {
			steps = append(steps,
				resource.TestStep{
					// By the id of the role and the name of the user. An
					// assignment has no id: the name of its user tells which
					// resource of the state the import is compared with.
					ResourceName:                         roleAssignmentAddress,
					ImportState:                          true,
					ImportStateVerify:                    true,
					ImportStateVerifyIdentifierAttribute: "username",
					ImportStateIdFunc:                    importedBy(roleAssignmentAddress, assignmentID),
				},
				resource.TestStep{
					ResourceName:      roleAssignmentAddress,
					ImportState:       true,
					ImportStateKind:   resource.ImportBlockWithID,
					ImportStateIdFunc: importedBy(roleAssignmentAddress, assignmentID),
				})
		} else {
			steps = append(steps, resource.TestStep{
				// The server tells the id of a user to an administrator alone,
				// and the state of an assignment has it.
				ResourceName:      roleAssignmentAddress,
				ImportState:       true,
				ImportStateIdFunc: importedBy(roleAssignmentAddress, assignmentID),
				ExpectError: acctest.ErrorPattern("The import of a role assignment needs an administrator: the provider keeps " +
					"the id of the user in the state, and the server tells the id of a user to an administrator alone. Nothing " +
					"was imported."),
			})
		}
		steps = append(steps,
			resource.TestStep{
				// Another permission for the user, and another role: both are
				// updates in place.
				PreConfig: func() { before = len(sent()) },
				Config:    configuration(first, otherRole, "EDIT"),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionUpdate),
				}),
				ConfigStateChecks: append(held(first, "EDIT"), sameGrant.AddStateValue(userPermissionAddress, id)),
				Check: func(*terraform.State) error {
					from, to := s.theRole(t, name), s.theRole(t, other)
					return all(s.holdsOnly(first, to, from), givenBeforeTaken(sent()[before:], first, to.ID, from.ID))(nil)
				},
			},
			resource.TestStep{
				Config: configuration(second, otherRole, "EDIT"),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionDestroyBeforeCreate),
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionDestroyBeforeCreate),
				}),
				ConfigStateChecks: held(second, "EDIT"),
				// The user from before holds neither any more.
				Check: s.holdsNothing(first),
			},
			resource.TestStep{
				Config:  configuration(second, otherRole, "EDIT"),
				Destroy: true,
				Check:   all(s.holdsNothing(first, second), s.rolesGone(&name, &other)),
			},
			resource.TestStep{
				// The user can be given both again.
				Config: configuration(second, otherRole, "EDIT"),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionCreate),
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionCreate),
				}),
				ConfigStateChecks: held(second, "EDIT"),
			})

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             all(s.holdsNothing(first, second), s.rolesGone(&name, &other)),
			Steps:                    steps,
		})
	})
}

// What somebody changed behind Terraform's back is put back. A permission
// that lets something else is changed in place. A role that was taken from
// the user and a permission that was revoked are given again. A role that
// was deleted, which takes its assignments along, is created again and
// given to the user again. And when the user is deleted, which takes both
// along, the plan creates both, and the apply says which attribute names a
// user that the server does not have.
//
// To a user who manages the workspace and is no administrator, the server
// refuses what is gone. An assignment whose user is gone still reads as
// gone, because the holders of its role say so, and so does a permission of
// that user, because the roles of the workspace have no role of the user
// any more. The role that is deleted is left out there: the tests of the
// role show what such a user is told.
func TestAccUserAccess_drift(t *testing.T) {
	t.Parallel()
	places := map[acctest.Server][]place{
		acctest.Auth:   {{name: "admin", server: acctest.Auth}},
		acctest.AuthWS: {asManager()},
	}
	inPlaces(t, places, func(t *testing.T, s site) {
		name, model := s.roleName(t), acctest.RandomName("model")
		username, _ := s.madeUser(t)
		kept := s.provider + s.roleBlock(name) + s.modelBlock(t, model)
		config := kept + assignmentBlock(username, roleAddress+".id") +
			s.grantBlock(username, "registered_model", modelByReference, "READ")
		want := []statecheck.StateCheck{
			s.assignmentIs(roleAssignmentAddress, username),
			s.grantIs(heldGrant{username, "registered_model", model, "READ"}),
		}
		both := func(action plancheck.ResourceActionType) resource.ConfigPlanChecks {
			return preApply([]plancheck.PlanCheck{
				plancheck.ExpectResourceAction(roleAssignmentAddress, action),
				plancheck.ExpectResourceAction(userPermissionAddress, action),
			})
		}

		steps := []resource.TestStep{
			{Config: config, ConfigStateChecks: want},
			{
				PreConfig: func() {
					granted := s.theGrant(t, username, "registered_model", model)
					do(t, "let the user manage the model", s.admin.SetRolePermission(t.Context(), int64(granted.ID), "MANAGE"))
				},
				Config: config,
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionNoop),
				}),
				ConfigStateChecks: want,
			},
			{
				PreConfig: func() {
					do(t, "take the role from the user", s.admin.UnassignRole(t.Context(), username, s.theRole(t, name).ID))
					do(t, "revoke the permission of the user",
						s.server().RevokeUserPermission(t.Context(), username, "registered_model", model))
				},
				Config:            config,
				ConfigPlanChecks:  both(plancheck.ResourceActionCreate),
				ConfigStateChecks: want,
			},
		}
		if !s.nonAdmin {
			steps = append(steps, resource.TestStep{
				// The server deletes a role with its assignments.
				PreConfig: func() {
					do(t, "delete the role", s.admin.DeleteRole(t.Context(), s.theRole(t, name).ID))
				},
				Config: config,
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(roleAddress, plancheck.ResourceActionCreate),
					plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionCreate),
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionNoop),
				}),
				ConfigStateChecks: want,
			})
		}
		// The server deletes a user with its assignments and with what it
		// holds directly.
		deleted := resource.TestStep{
			PreConfig: func() {
				do(t, "delete the user", s.admin.DeleteUser(t.Context(), username))
			},
			Config:           config,
			ConfigPlanChecks: both(plancheck.ResourceActionCreate),
		}
		// Once for each of the two: both creates name the user, and each has
		// to say that it is gone.
		gone := acctest.ErrorPattern(fmt.Sprintf("The server has no user named %q, which is what username names. "+
			"Nothing was created.", username)).String()
		deleted.ExpectError = inAnyOrder(gone, gone)
		steps = append(steps, deleted, resource.TestStep{
			// Without the two, the configuration plans nothing more: both
			// left the state by themselves, in both places.
			Config: kept,
			ConfigPlanChecks: resource.ConfigPlanChecks{
				PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
			},
			ConfigStateChecks: []statecheck.StateCheck{s.roleIs(roleAddress, heldRole{name: name})},
			Check: func(state *terraform.State) error {
				for _, address := range []string{roleAssignmentAddress, userPermissionAddress} {
					if _, has := state.RootModule().Resources[address]; has {
						return fmt.Errorf("the state still has %s, whose user is gone", address)
					}
				}
				return nil
			},
		})

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.rolesGone(&name),
			Steps:                    steps,
		})
	})
}

// What is there already is not taken over. A user who holds the role, a
// user who holds a permission for the object, and with that the MANAGE that
// the server gave the creator of the object: each create fails with the
// command that imports what is there, in the provider's own words, and what
// the command says works. A role of the server's own, in which it keeps
// what one user holds directly, is given to nobody.
//
// The permission that is in the way is the one the user holds directly in
// the workspace of the test, and no other. The role of the user has one for
// the same model that lets something else, and on the server with
// workspaces the user holds a third for a model of that name in the default
// workspace: what the errors and the state say is neither.
//
// The server does give such a role when it is asked directly. A user who
// holds the role of another user's own permissions holds what that user
// holds, and the import of such a permission for the user is refused: it is
// the other user's.
func TestAccUserAccess_taken(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceEach(asAdministratorOfRoles()), func(t *testing.T, s site) {
		model := acctest.RandomName("model")
		creator, password := s.madeUser(t)
		other, _ := s.madeUser(t)
		// The role lets its holders into the workspace, where a user of a
		// server with workspaces can do nothing without one.
		held := s.madeRole(t, s.roleName(t))
		_, err := s.admin.AddRolePermission(t.Context(), held.ID, "workspace", "*", "USE")
		do(t, "let the holders of the role into the workspace", err)
		reads, err := s.admin.AddRolePermission(t.Context(), held.ID, "registered_model", model, "READ")
		do(t, "let the holders of the role read the model", err)
		_, err = s.admin.AssignRole(t.Context(), creator, held.ID)
		do(t, "give the user the role behind Terraform's back", err)
		// Granted before the model is created, so that the server lists it
		// first among what the user holds. The second client is in no
		// workspace, which is the default one to the server.
		elsewhere := s.workspace != client.DefaultWorkspace
		if elsewhere {
			do(t, "grant the user a permission for a model of that name in the default workspace",
				s.admin.GrantUserPermission(t.Context(), creator, "registered_model", model, "EDIT"))
		}
		// What a user creates, it may manage: the server grants that itself.
		asCreator := s.as(t, creator, password)
		if s.target.Server.HasWorkspaces() {
			asCreator = asCreator.InWorkspace(s.workspace)
		}
		_, err = asCreator.CreateRegisteredModel(t.Context(), model, "", nil)
		do(t, "create a registered model as the user", err)
		cleanup := context.WithoutCancel(t.Context())
		t.Cleanup(func() {
			// The newest tested release deletes no model that a permission of
			// a role names.
			if err := s.admin.RemoveRolePermission(cleanup, int64(reads.ID)); err != nil && !client.IsNotFound(err) {
				t.Errorf("remove the permission of the role for the registered model %q: %v", model, err)
			}
			if err := s.server().DeleteRegisteredModel(cleanup, model); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete the registered model %q: %v", model, err)
			}
		})
		own := s.theGrant(t, creator, "registered_model", model)
		roles, err := s.admin.ListUserRoles(t.Context(), creator)
		do(t, "list the roles of the user", err)
		direct := slices.IndexFunc(roles, func(role client.Role) bool { return role.Direct() })
		// The role in which the server keeps that permission: the one of the
		// workspace of the test.
		keeps := slices.IndexFunc(roles, func(role client.Role) bool { return role.ID == int64(own.RoleID) })
		if direct < 0 || keeps < 0 || own.Permission != "MANAGE" {
			t.Fatalf("the creator of the model holds %+v, want MANAGE on it in a role of the server's own", roles)
		}

		assignment := s.provider + assignmentBlock(creator, fmt.Sprint(held.ID))
		grant := func(may string) string {
			return s.provider + s.grantBlock(creator, "registered_model", quote(model), may)
		}
		ofTheWorkspace := ""
		if s.target.Server.HasWorkspaces() {
			ofTheWorkspace = fmt.Sprintf(" of the workspace %q", s.workspace)
		}
		inTheWorkspace := strings.Replace(ofTheWorkspace, " of ", " in ", 1)
		grantID := s.printedImportID(creator + "/registered_model/" + model)
		// A permission of the second user's own for the model, beside the
		// one permission that every other block of the test is about.
		const othersAddress = userPermissionType + ".other"
		othersGrant := strings.Replace(s.grantBlock(other, "registered_model", quote(model), "READ"), `"this"`, `"other"`, 1)
		othersOwn := grantIs{site: s, address: othersAddress, want: heldGrant{other, "registered_model", model, "READ"}}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.holdsNothing(creator, other),
			Steps: []resource.TestStep{
				{
					Config: assignment,
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The user %q already holds the role %q%s, which has the id "+
						"%d. The provider does not take over an assignment it did not create. To manage this one, import it: "+
						"terraform import mlflow_role_assignment.<name> %d/%s",
						creator, held.Name, ofTheWorkspace, held.ID, held.ID, creator)),
				},
				{
					// Whatever it lets: a user holds one permission for a type
					// and a pattern.
					Config: grant("READ"),
					ExpectError: acctest.ErrorPatternWithoutDatabase(fmt.Sprintf("The user %q already holds a permission for "+
						"the registered model %q%s: MANAGE. A user holds one permission for a type and a pattern in a "+
						"workspace, whatever it lets, and the server gives MANAGE to whoever creates an object. The provider "+
						"does not take over a permission it did not create. To manage this one, import it: terraform import "+
						"mlflow_user_permission.<name> %s", creator, model, inTheWorkspace, grantID)),
				},
				{
					Config: s.provider + assignmentBlock(other, fmt.Sprint(roles[direct].ID)),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The role %q with the id %d is one of the server's own",
						roles[direct].Name, roles[direct].ID)),
				},
				{
					// The server gives that role to whoever it is asked to, and
					// the second user then holds what the first one holds
					// directly. That is no permission of its own, and is not
					// imported as one.
					PreConfig: func() {
						_, err := s.admin.AssignRole(t.Context(), other, roles[keeps].ID)
						do(t, "give a user the role of another user's own permissions", err)
					},
					Config:        s.provider + s.grantBlock(other, "registered_model", quote(model), "MANAGE"),
					ResourceName:  userPermissionAddress,
					ImportState:   true,
					ImportStateId: s.printedImportID(other + "/registered_model/" + model),
					ExpectError: acctest.ErrorPattern(fmt.Sprintf("The user %q has the id %d, and holds a permission for the "+
						"registered model %q%s in the role %q alone. The server names such a role after the id of the user whose "+
						"permissions it keeps there, so this permission is the one of the user with the id %d: the user %q "+
						"holds it because somebody gave it that role, which the server does when it is asked to. Nothing was "+
						"imported.", other, int64(s.theUser(t, other).ID), model, inTheWorkspace, roles[keeps].Name,
						int64(s.theUser(t, creator).ID), other)),
				},
				{
					// A permission of its own is what the resource creates for
					// such a user, as that error says. The user still holds the
					// role of the first one, which has a permission for the
					// same model and which the server lists first: the state is
					// the permission of the role that is named after the id of
					// the user, and what the first user holds is what it was.
					Config:            s.provider + othersGrant,
					ConfigStateChecks: []statecheck.StateCheck{othersOwn},
					Check: func(*terraform.State) error {
						if after := s.theGrant(t, creator, "registered_model", model); after != own {
							return fmt.Errorf("the creator holds %+v for the model, want what the server gave it: %+v", after, own)
						}
						listed, err := s.admin.ListUserRoles(t.Context(), other)
						if err != nil {
							return fmt.Errorf("the roles of the user %q: %w", other, err)
						}
						first := slices.IndexFunc(listed, func(role client.Role) bool {
							return role.Direct() && role.Workspace == s.workspace
						})
						if first < 0 || listed[first].ID != roles[keeps].ID {
							return fmt.Errorf("the server does not list the role %q first among the roles of its own that the "+
								"user %q holds in the workspace, so the step shows nothing: %+v", roles[keeps].Name, other, listed)
						}
						return nil
					},
				},
				{
					// What the two errors say works.
					PreConfig: func() {
						do(t, "take the role of another user's own permissions away again",
							s.admin.UnassignRole(t.Context(), other, roles[keeps].ID))
					},
					Config:             assignment + s.grantBlock(creator, "registered_model", quote(model), "MANAGE") + othersGrant,
					ResourceName:       roleAssignmentAddress,
					ImportState:        true,
					ImportStateId:      fmt.Sprintf("%d/%s", held.ID, creator),
					ImportStatePersist: true,
				},
				{
					Config:             assignment + s.grantBlock(creator, "registered_model", quote(model), "MANAGE") + othersGrant,
					ResourceName:       userPermissionAddress,
					ImportState:        true,
					ImportStateId:      grantID,
					ImportStatePersist: true,
				},
				{
					Config:           assignment + s.grantBlock(creator, "registered_model", quote(model), "MANAGE") + othersGrant,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
					ConfigStateChecks: []statecheck.StateCheck{
						s.assignmentIs(roleAssignmentAddress, creator),
						s.grantIs(heldGrant{creator, "registered_model", model, "MANAGE"}),
						othersOwn,
					},
					Check: func(*terraform.State) error {
						if after := s.theGrant(t, creator, "registered_model", model); after != own {
							return fmt.Errorf("the creator holds %+v for the model, want what the server gave it: %+v", after, own)
						}
						if !elsewhere {
							return nil
						}
						// Out of the way again: the destroy that follows leaves a
						// user that holds nothing.
						if err := s.admin.RevokeUserPermission(t.Context(), creator, "registered_model", model); err != nil {
							return fmt.Errorf("revoke the permission in the default workspace, which nothing was to touch: %w", err)
						}
						return nil
					},
				},
			},
		})
	})
}

// An assignment and a permission are proven by what they do. Without
// either, a user of a server with workspaces can do nothing in a workspace.
// With the role it comes in and creates an experiment there, and with the
// permission it reads a registered model of somebody else and does not
// change it. After an update of the permission in place it changes the
// model too. And when the two are destroyed, the next request of the user
// is refused again.
func TestAccUserAccess_works(t *testing.T) {
	t.Parallel()
	inPlaces(t, onePlaceWithRoles(), func(t *testing.T, s site) {
		name, model := s.roleName(t), acctest.RandomName("model")
		_, err := s.server().CreateRegisteredModel(t.Context(), model, "", nil)
		do(t, "create a registered model", err)
		username, password := s.madeUser(t)
		holder := s.as(t, username, password).InWorkspace(s.workspace)
		role := s.provider + s.roleBlock(name) + permissionBlock("workspace", "workspace", quote("*"), "USE")
		given := func(may string) string {
			return role + assignmentBlock(username, roleAddress+".id") +
				s.grantBlock(username, "registered_model", quote(model), may)
		}
		ctx := t.Context()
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
		// shutOut is what the user is told without the role and without the
		// permission.
		shutOut := func(when string) func(*terraform.State) error {
			return func(*terraform.State) error {
				_, read := holder.GetRegisteredModel(ctx, model)
				_, created := holder.CreateExperiment(ctx, acctest.RandomName("experiment"), "", nil)
				return first(refused("read the model, "+when, read), refused("create an experiment, "+when, created))
			}
		}

		// The experiment that the user created stays its own: the server gave
		// it MANAGE on that one, and no destroy of this test takes it away.
		// What the configuration gave is gone: the role, and the permission
		// for the model.
		takenBack := func(*terraform.State) error {
			roles, err := s.admin.ListUserRoles(context.Background(), username)
			if err != nil {
				return fmt.Errorf("the roles of the user %q: %w", username, err)
			}
			if given := slices.IndexFunc(roles, func(role client.Role) bool { return !role.Direct() }); given >= 0 {
				return fmt.Errorf("the user %q still holds the role %q", username, roles[given].Name)
			}
			if left, found, err := s.grantOf(context.Background(), username, "registered_model", model); err != nil || found {
				return fmt.Errorf("the user %q still holds %+v for the model, found %t, %s", username, left, found, said(err))
			}
			return nil
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             all(s.rolesGone(&name), takenBack),
			Steps: []resource.TestStep{
				{Config: role, Check: shutOut("before the user holds anything")},
				{
					Config: given("READ"),
					Check: func(*terraform.State) error {
						_, read := holder.GetRegisteredModel(ctx, model)
						_, created := holder.CreateExperiment(ctx, acctest.RandomName("experiment"), "", nil)
						return first(
							allowed("create an experiment, which the role lets", created),
							allowed("read the model, which the permission lets", read),
							refused("change the model", holder.SetRegisteredModelDescription(ctx, model, "Changed by the user.")),
						)
					},
				},
				{
					Config:           given("EDIT"),
					ConfigPlanChecks: preApply(plans(userPermissionAddress, plancheck.ResourceActionUpdate)),
					Check: func(*terraform.State) error {
						return first(
							allowed("change the model", holder.SetRegisteredModelDescription(ctx, model, "Changed by the user.")),
							refused("delete the model", holder.DeleteRegisteredModel(ctx, model)),
						)
					},
				},
				{
					Config: role,
					ConfigPlanChecks: preApply([]plancheck.PlanCheck{
						plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionDestroy),
						plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionDestroy),
					}),
					Check: all(takenBack, shutOut("after both were destroyed")),
				},
			},
		})
	})
}

// What a user is told who has a role in a workspace and may not manage it.
// The server refuses such a user to give a role and to grant a permission
// for the object of somebody else. For an object it created itself the
// server takes the grant, and does not show it what the other user holds:
// the provider cannot manage what it cannot read, takes the permission
// back, and says so. The other user holds nothing afterwards, which the
// last step asks the server.
func TestAccUserAccess_notAManager(t *testing.T) {
	t.Parallel()
	inPlaces(t, asMember(), func(t *testing.T, s site) {
		made := s.madeRole(t, s.roleName(t))
		username, _ := s.madeUser(t)
		theirs, own := acctest.RandomName("model"), acctest.RandomName("model")
		_, err := s.server().CreateRegisteredModel(t.Context(), theirs, "", nil)
		do(t, "create a registered model as the administrator", err)
		_, err = s.asOwner().CreateRegisteredModel(t.Context(), own, "", nil)
		do(t, "create a registered model as the provider's user", err)
		grant := func(model string) string {
			return s.provider + s.grantBlock(username, "registered_model", quote(model), "READ")
		}

		resource.Test(t, resource.TestCase{
			ProtoV6ProviderFactories: acctest.ProviderFactories(),
			CheckDestroy:             s.holdsNothing(username),
			Steps: []resource.TestStep{
				{
					Config: s.provider + assignmentBlock(username, fmt.Sprint(made.ID)),
					ExpectError: inAnyOrder("Cannot create the role assignment", "Permission denied", acctest.ErrorPattern(
						"MLflow's basic-auth app lets an administrator give and take every role, and a user who holds MANAGE "+
							"on a workspace through a role the roles of that workspace.").String()),
				},
				{
					Config: grant(theirs),
					ExpectError: inAnyOrder("Cannot create the user permission", "Permission denied", acctest.ErrorPattern(
						"A user who holds MANAGE on a workspace through a role grants there for the objects that exist").String()),
				},
				{
					Config: grant(own),
					ExpectError: inAnyOrder("The provider's user cannot manage this permission", acctest.ErrorPattern(
						fmt.Sprintf("The user %q was granted READ on the registered model %q in the workspace %q, and the "+
							"server does not show the provider's user what that user holds", username, own, s.workspace)).String(),
						acctest.ErrorPattern("so it took the permission back: the user holds what it held before.").String()),
				},
				{
					// A step that applies, for its check: the framework asks
					// what a destroy left only of a test that had a state, and
					// none of the steps above came to have one.
					Config: s.provider,
					Check:  s.holdsNothing(username),
				},
			},
		})
	})
}

// A user who manages two workspaces and loses one of them. The server shows
// such a user what another user holds in the workspaces it manages and
// leaves out the rest without a word: asked for the roles of the user of
// the test, it answers with the role in the workspace that the provider's
// user kept, which is the answer of a user from whom somebody took
// everything in the other one. Neither resource takes that for an object
// that is gone. Each asks a second question, whose refusal is an error, and
// both are in the state, as they were, when the provider's user manages the
// workspace again.
//
// The same user shows what nobody but a manager is told, and what the test
// of the life of an assignment leaves to a unit test: a create over an
// assignment that is there names an import that such a user cannot run, and
// says so; and an assignment moves to a role whose id is written out, where
// that test takes it from a resource. And a permission for a
// user who was given the role of another user's own permissions, with one
// for the same model in it, is taken back: the server tells such a user
// nothing that says which of the two it granted.
func TestAccUserAccess_workspaceLost(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS, ownWorkspace: true}.open(t, target)
	kept := target.Workspace(t)
	manager, password := target.Manager(t, s.workspace)
	managing := func(workspace string) int64 {
		t.Helper()
		role, found, err := s.roleNamed(t.Context(), workspace, client.ManagerRole)
		if err != nil || !found {
			t.Fatalf("the role %q of the workspace %q: found %t, %v", client.ManagerRole, workspace, found, err)
		}
		return role.ID
	}
	_, err := s.admin.AssignRole(t.Context(), manager, managing(kept))
	do(t, "let the provider's user manage a second workspace", err)
	username, _ := s.madeUser(t)
	s.memberOf(t, username, kept)
	first, second := s.madeRole(t, s.roleName(t)), s.madeRole(t, s.roleName(t))
	model := acctest.RandomName("model")
	_, err = s.server().CreateRegisteredModel(t.Context(), model, "", nil)
	do(t, "create a registered model", err)
	// A second user holds a permission of its own for the model, in a role
	// that the server gives to whoever it is asked to.
	another, _ := s.madeUser(t)
	do(t, "grant a second user a permission for the model",
		s.server().GrantUserPermission(t.Context(), another, "registered_model", model, "EDIT"))
	held, err := s.admin.ListUserRoles(t.Context(), another)
	do(t, "list the roles of the second user", err)
	anothers := slices.IndexFunc(held, func(role client.Role) bool { return role.Direct() && role.Workspace == s.workspace })
	if anothers < 0 {
		t.Fatalf("the second user holds %+v, want a role of the server's own in the workspace %q", held, s.workspace)
	}
	s.provider = target.ProviderConfigAs(manager, password)
	configuration := func(role client.Role) string {
		return s.provider + assignmentBlock(username, fmt.Sprint(role.ID)) +
			s.grantBlock(username, "registered_model", quote(model), "READ")
	}
	want := []statecheck.StateCheck{
		s.assignmentIs(roleAssignmentAddress, username),
		s.grantIs(heldGrant{username, "registered_model", model, "READ"}),
	}
	// leftInTheOther is the check after the destroy: of what the user holds,
	// only the role of the workspace that the test did not manage is left.
	leftInTheOther := func(*terraform.State) error {
		roles, err := s.admin.ListUserRoles(context.Background(), username)
		if err != nil {
			return fmt.Errorf("the roles of the user %q: %w", username, err)
		}
		for _, role := range roles {
			if role.Workspace == s.workspace && (!role.Direct() || len(role.Permissions) > 0) {
				return fmt.Errorf("the user %q still holds the role %q in the workspace %q, with %+v",
					username, role.Name, role.Workspace, role.Permissions)
			}
		}
		return nil
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             leftInTheOther,
		Steps: []resource.TestStep{
			{
				PreConfig: func() {
					_, err := s.admin.AssignRole(t.Context(), username, first.ID)
					do(t, "give the user the role behind Terraform's back", err)
					_, err = s.admin.AssignRole(t.Context(), username, held[anothers].ID)
					do(t, "give the user the role of another user's own permissions", err)
				},
				Config: configuration(first),
				ExpectError: inAnyOrder("The user holds the role already", acctest.ErrorPattern(fmt.Sprintf(
					"terraform import mlflow_role_assignment.<name> %d/%s", first.ID, username)).String(),
					acctest.ErrorPattern("The import of a role assignment needs an administrator").String(),
					acctest.ErrorPattern(fmt.Sprintf("The user %q was granted READ on the registered model %q in the "+
						"workspace %q, and holds a permission for it in 2 roles of the server's own now:",
						username, model, s.workspace)).String()+".*"+acctest.ErrorPattern("The provider manages no "+
						"permission on a guess, so it took the permission back: the user holds what it held before.").String()),
			},
			{
				// The permission is created here, so the step before took
				// back what it had granted: a user holds one at most.
				PreConfig: func() {
					do(t, "take the role from the user", s.admin.UnassignRole(t.Context(), username, first.ID))
					do(t, "take the role of another user's own permissions from the user",
						s.admin.UnassignRole(t.Context(), username, held[anothers].ID))
				},
				Config: configuration(first),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionCreate),
				}),
				ConfigStateChecks: want,
			},
			{
				// Another role, with its id written out: the assignment moves.
				Config: configuration(second),
				ConfigPlanChecks: preApply([]plancheck.PlanCheck{
					plancheck.ExpectResourceAction(roleAssignmentAddress, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(userPermissionAddress, plancheck.ResourceActionNoop),
				}),
				ConfigStateChecks: want,
				Check: func(*terraform.State) error {
					holders, err := s.admin.ListRoleAssignments(t.Context(), first.ID)
					if err != nil || len(holders) != 0 {
						return fmt.Errorf("the role of before is held by %+v after the move, %s; want nobody", holders, said(err))
					}
					return nil
				},
			},
			{
				PreConfig: func() {
					do(t, "take the workspace from the provider's user",
						s.admin.UnassignRole(t.Context(), manager, managing(s.workspace)))
				},
				Config: configuration(second),
				ExpectError: inAnyOrder(
					acctest.ErrorPattern(fmt.Sprintf("The roles of the user %q that the server shows the provider's user do not "+
						"have the role with the id %d.", username, second.ID)).String(),
					acctest.ErrorPattern("So the provider asked who holds the role, and that failed").String(),
					acctest.ErrorPattern(fmt.Sprintf("The server answered the provider's user with the roles of the user %q, "+
						"and with none in the workspace %q.", username, s.workspace)).String(),
				),
			},
			{
				// Both are in the state as they were, and on the server.
				PreConfig: func() {
					_, err := s.admin.AssignRole(t.Context(), manager, managing(s.workspace))
					do(t, "let the provider's user manage the workspace again", err)
				},
				Config:            configuration(second),
				ConfigPlanChecks:  preApply([]plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}),
				ConfigStateChecks: want,
			},
		},
	})
}

// What the plan refuses for the release of the lane: a type and a
// permission that no tested release has, on every lane, and on a lane of an
// older release what came after it. A workspace is refused for a single
// user before any server is asked. Nothing of what was refused was sent,
// which the requests of the provider show, and what the release has is
// stored, which the server shows.
func TestAccUserPermission_refused(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	direct := place{server: acctest.Auth}.open(t, target)
	s, sent := direct.through(t)
	username, _ := direct.madeUser(t)
	grant := func(resourceType, may string) string {
		return s.provider + s.grantBlock(username, resourceType, quote("*"), may)
	}
	release := target.Declared.Version
	// A permission that every release takes comes first. Its request is the
	// one the search of the last step has to find: a search that finds
	// nothing proves nothing by itself.
	stored := fmt.Sprintf(`"resource_type":"experiment","resource_id":"*","permission":%q`, "READ")
	steps := []resource.TestStep{{
		Config: grant("experiment", "READ"),
		ConfigStateChecks: []statecheck.StateCheck{
			direct.grantIs(heldGrant{username, "experiment", "*", "READ"}),
		},
	}}
	// marks are the texts that a request has only when it carries a value
	// that the plan had to refuse.
	marks := []string{fmt.Sprintf("%q:%q", "resource_type", "workspace")}
	steps = append(steps, resource.TestStep{
		Config: grant("workspace", "USE"),
		ExpectError: acctest.ErrorPattern("MLflow keeps the permission for a workspace in a role, and refuses one for a " +
			"single user."),
	})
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
				Config: grant(attempt.resourceType, attempt.may),
				ConfigStateChecks: []statecheck.StateCheck{
					direct.grantIs(heldGrant{username, attempt.resourceType, "*", attempt.may}),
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
			Config: grant(attempt.resourceType, attempt.may),
			ExpectError: acctest.ErrorPattern(fmt.Sprintf("MLflow %s, which the server runs, does not have the %s %s. It has:",
				release, attempt.what, attempt.value)),
		})
	}
	steps = append(steps, resource.TestStep{
		Config: s.provider,
		Check: func(state *terraform.State) error {
			bodies := grantsSent(sent())
			if !slices.ContainsFunc(bodies, func(body string) bool { return strings.Contains(body, stored) }) {
				return fmt.Errorf("the requests that grant a permission are %q, and none has %s, which the first step sent: "+
					"the search for what was not sent looks at nothing", bodies, stored)
			}
			for _, mark := range marks {
				if index := slices.IndexFunc(bodies, func(body string) bool { return strings.Contains(body, mark) }); index >= 0 {
					return fmt.Errorf("the provider sent %s, which the plan had to refuse for MLflow %s", bodies[index], release)
				}
			}
			return direct.holdsNothing(username)(state)
		},
	})

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             direct.holdsNothing(username),
		Steps:                    steps,
	})
}

// The order in which a CLI changes a registered model and a permission of a
// single user that names it, which nothing but the CLI decides. With the
// pattern as a reference to the name of the model, a new name for the model
// goes through on every release: the permission is revoked, the model
// renamed, and the permission granted for the new name, and the plan after
// it is empty. A model that leaves the configuration with its permission is
// destroyed after it.
//
// With the name written out there is no order. The server moves the
// permission along with the rename by itself, so the configuration asks for
// a permission on a name that no model has any more, and the one the server
// moved is there to be imported.
//
// With create_before_destroy on the permission the model is renamed first
// too, because the new permission waits for the new name: the server moves
// the permission, and the create finds it there. The permission of the
// state is gone at the next refresh, and the one the server moved is
// imported.
func TestAccUserPermission_modelOrder(t *testing.T) {
	target := acctest.Use(t, acctest.Auth)
	t.Parallel()
	s := place{server: acctest.Auth}.open(t, target)
	first, second, third := acctest.RandomName("model"), acctest.RandomName("model"), acctest.RandomName("model")
	fourth := acctest.RandomName("model")
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		for _, model := range []string{first, second, third, fourth} {
			if err := s.admin.DeleteRegisteredModel(cleanup, model); err != nil && !client.IsNotFound(err) {
				t.Errorf("delete the registered model %q: %v", model, err)
			}
		}
	})
	username, _ := s.madeUser(t)
	const (
		revoked = "mlflow_user_permission.this: Destruction complete"
		granted = "mlflow_user_permission.this: Creation complete"
		renamed = "mlflow_registered_model.this: Modifications complete"
		deleted = "mlflow_registered_model.this: Destruction complete"
	)
	configuration := func(model, pattern string, more ...string) string {
		return s.provider + block(modelType, "this", fmt.Sprintf("name = %q", model)) +
			s.grantBlock(username, "registered_model", pattern, "READ", more...)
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
	// names is what the permissions of the user's own name.
	names := func() []string {
		roles, err := s.admin.ListUserRoles(t.Context(), username)
		do(t, "list the roles of the user", err)
		var patterns []string
		for _, role := range roles {
			for _, permission := range role.Permissions {
				patterns = append(patterns, permission.ResourcePattern)
			}
		}
		return patterns
	}

	cli := acctest.NewCLI(t, configuration(first, modelByReference))
	cli.Run(t, apply...)

	// A reference: the CLI takes the permission out of the way itself.
	cli.Write(t, configuration(second, modelByReference))
	inOrder(cli.Run(t, apply...), revoked, renamed, granted)
	if !slices.Equal(names(), []string{second}) {
		t.Fatalf("after the rename the user holds permissions for %v, want one for the new name %q", names(), second)
	}
	plansNothing(t, cli)

	// The name written out: the CLI renames the model alone, and the server
	// moves the permission to the new name.
	cli.Write(t, configuration(second, quote(second)))
	plansNothing(t, cli)
	cli.Write(t, configuration(third, quote(second)))
	prints(t, cli.Run(t, apply...), "Apply complete! Resources: 0 added, 1 changed, 0 destroyed.")
	if !slices.Equal(names(), []string{third}) {
		t.Fatalf("after the rename the user holds permissions for %v, want the one that the server moved to %q", names(), third)
	}
	// The permission of the state is gone, and the one the server moved is
	// in the way of a create: it is imported.
	cli.Write(t, configuration(third, modelByReference))
	prints(t, cli.Fails(t, apply...), "The user permission already exists",
		"terraform import mlflow_user_permission.<name> "+username+"/registered_model/"+third)
	cli.Run(t, "import", "-no-color", userPermissionAddress, username+"/registered_model/"+third)
	plansNothing(t, cli)

	// A reference and create_before_destroy: the new permission waits for
	// the new name, so the model is renamed while the permission of the old
	// name is there, the server moves that one, and the create is told that
	// the user holds a permission.
	const createFirst = "lifecycle {\n    create_before_destroy = true\n  }"
	cli.Write(t, configuration(third, modelByReference, createFirst))
	plansNothing(t, cli)
	cli.Write(t, configuration(fourth, modelByReference, createFirst))
	failed := cli.Fails(t, apply...)
	inOrder(failed, renamed, "The user permission already exists")
	prints(t, failed, "terraform import mlflow_user_permission.<name> "+username+"/registered_model/"+fourth)
	if strings.Contains(failed, granted) || !slices.Equal(names(), []string{fourth}) {
		t.Fatalf("after the rename the user holds permissions for %v, want the one that the server moved to %q, and no "+
			"other was granted:\n%s", names(), fourth, failed)
	}
	// The state still has the permission of the old name, which no import
	// replaces: a refresh finds it gone, and then the import has its place.
	cli.Run(t, "apply", "-no-color", "-auto-approve", "-refresh-only")
	cli.Run(t, "import", "-no-color", userPermissionAddress, username+"/registered_model/"+fourth)
	// An import writes down nothing of what a resource refers to. The apply
	// that changes nothing does, and without it the CLI destroys the two side
	// by side.
	prints(t, cli.Run(t, apply...), "Apply complete! Resources: 0 added, 0 changed, 0 destroyed.")

	// Both leave the configuration: the permission goes first.
	cli.Write(t, s.provider)
	inOrder(cli.Run(t, apply...), revoked, deleted)
	if _, err := s.admin.GetRegisteredModel(t.Context(), fourth); !client.IsNotFound(err) || len(names()) != 0 {
		t.Errorf("after both left the configuration the model is %s, and the user holds permissions for %v",
			said(err), names())
	}
}

// PostgreSQL gives no id twice, so a user that somebody deleted and created
// again under its name is told from the one before, also when it was given
// the role again and granted the same permission: the role has no holder
// with the id of the state, and the permission is in a role that the server
// named after another id. Each read says so, both leave the state, and the
// creates that the plan shows are told what the user holds, with the
// commands that import it. What the commands say works.
//
// A destroy that no read precedes has the two of the state to take away,
// and names the user by its name. It takes nothing from the new account.
//
// The same database tells a permission that was revoked and granted again
// from the one before: it has another id. An update that no read precedes
// has the id of the state in its plan, and is refused with nothing sent.
func TestAccRoleAssignment_anotherAccount(t *testing.T) {
	target := acctest.Use(t, acctest.AuthWSPG)
	t.Parallel()
	s := place{server: acctest.AuthWSPG, ownWorkspace: true}.open(t, target)
	name := s.roleName(t)
	username, password := s.madeUser(t)
	configuration := func(may string) string {
		return s.provider + s.roleBlock(name) + assignmentBlock(username, roleAddress+".id") +
			s.grantBlock(username, "experiment", quote("*"), may)
	}
	cli := acctest.NewCLI(t, configuration("READ"))
	cli.Run(t, "apply", "-no-color", "-auto-approve")

	planned := s.theGrant(t, username, "experiment", "*")
	do(t, "revoke the permission of the user", s.server().RevokeUserPermission(t.Context(), username, "experiment", "*"))
	do(t, "grant the permission again", s.server().GrantUserPermission(t.Context(), username, "experiment", "*", "READ"))
	again := s.theGrant(t, username, "experiment", "*")
	if again.ID == planned.ID {
		t.Fatalf("PostgreSQL gave the id %d of a revoked permission to the next one", int64(planned.ID))
	}
	cli.Write(t, configuration("EDIT"))
	prints(t, cli.Fails(t, "apply", "-no-color", "-auto-approve", "-refresh=false"),
		"Cannot change the user permission",
		fmt.Sprintf("The permission of the user %q for every experiment in the workspace %q has the id %d on the server, and "+
			"the Terraform state has the id %d for it: it was revoked and granted again since the state was read. Nothing "+
			"was changed. Plan again, with the refresh that a plan has unless it is given `-refresh=false`: the read "+
			"before that plan finds the permission under the id it has, and the change goes to that one.",
			username, s.workspace, int64(again.ID), int64(planned.ID)))
	if left := s.theGrant(t, username, "experiment", "*"); left != again {
		t.Errorf("after an update that was refused the user holds %+v, want the permission as it was granted again: %+v", left, again)
	}
	cli.Write(t, configuration("READ"))

	before := s.theUser(t, username)
	role := s.theRole(t, name)
	do(t, "delete the user", s.admin.DeleteUser(t.Context(), username))
	after, err := s.admin.CreateUser(t.Context(), username, password)
	do(t, "create a user of the same name", err)
	if after.ID == before.ID {
		t.Fatalf("PostgreSQL gave the id %d of a deleted user to the next one", int64(before.ID))
	}
	given, err := s.admin.AssignRole(t.Context(), username, role.ID)
	do(t, "give the new account the role", err)
	do(t, "grant the new account the permission", s.server().GrantUserPermission(t.Context(), username, "experiment", "*", "READ"))
	granted := s.theGrant(t, username, "experiment", "*")
	// untouched fails the test unless the new account holds what it was
	// given, as it was given.
	untouched := func(when string) {
		t.Helper()
		holders, err := s.admin.ListRoleAssignments(t.Context(), role.ID)
		if err != nil || !slices.Equal(holders, []client.RoleAssignment{given}) {
			t.Errorf("%s the role is held by %+v, %v; want the one assignment of the new account, %+v", when, holders, err, given)
		}
		if left := s.theGrant(t, username, "experiment", "*"); left != granted {
			t.Errorf("%s the new account holds %+v for every experiment, want what it was granted: %+v", when, left, granted)
		}
	}

	prints(t, cli.Run(t, "plan", "-no-color"),
		"The user of the assignment is another account than the one in the state",
		fmt.Sprintf("The user %q holds the role with the id %d, and that role has no holder with the id %d, which the "+
			"Terraform state has for the user", username, role.ID, int64(before.ID)),
		"The user of the permission is another account than the one in the state",
		fmt.Sprintf("The user %q holds a permission for every experiment in the workspace %q in the role %q, which the "+
			"server names after the id of the user whose permissions it keeps there, and the Terraform state has the id "+
			"%d for the user", username, s.workspace, fmt.Sprintf("__user_%d__", int64(after.ID)), int64(before.ID)),
		"Plan: 2 to add, 0 to change, 0 to destroy.")
	prints(t, cli.Run(t, "destroy", "-no-color", "-auto-approve", "-refresh=false",
		"-target="+roleAssignmentAddress, "-target="+userPermissionAddress),
		"The role assignment was gone already",
		"Nothing was removed: the role that the new account holds was not given by this assignment.",
		"The user permission was gone already", "Nothing was revoked: that permission is not the one of the state.")
	untouched("after a destroy without a refresh")

	importID := fmt.Sprintf("%d/%s", role.ID, username)
	grantID := s.workspace + "/" + username + "/experiment/*"
	prints(t, cli.Fails(t, "apply", "-no-color", "-auto-approve"),
		"The user holds the role already", "terraform import mlflow_role_assignment.<name> "+importID,
		"The user permission already exists", "terraform import mlflow_user_permission.<name> '"+grantID+"'")
	cli.Run(t, "import", "-no-color", roleAssignmentAddress, importID)
	cli.Run(t, "import", "-no-color", userPermissionAddress, grantID)
	plansNothing(t, cli)
	untouched("after the import")
	cli.Run(t, "destroy", "-no-color", "-auto-approve")
	if err := s.holdsNothing(username)(nil); err != nil {
		t.Error(err)
	}
}

// The example of the page of the assignment has to work as it is printed
// there, but for one line: the workspace of the test is deleted with what it
// holds. Its names are fixed, so no other test has a workspace, a role or a
// user of these names. The fragment of the page goes with it, which looks up
// the role "user" that the server makes with the workspace of the example
// and gives it to the user of the example: its reference to the workspace is
// what has the lookup wait for a workspace that the same apply creates.
func TestAccRoleAssignmentResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_role_assignment/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	const workspace, username = "forecasting", "ines"
	s.workspace = workspace
	s.deletedAfterwards(t, username)
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := acctest.RemoveWorkspace(cleanup, s.admin, workspace); err != nil {
			t.Errorf("delete the workspace %q: %v", workspace, err)
		}
	})
	const named = "name = \"forecasting\"\n"
	configuration := replaced(t, string(example), map[string]string{named: named + "  delete_mode = \"CASCADE\"\n"}) +
		blockWith(t, "docs/resources/role_assignment.md", "hcl", `data "mlflow_role" "member"`)
	password := acctest.RandomName("password")
	member := s.as(t, username, password).InWorkspace(workspace)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy: func(*terraform.State) error {
			if _, err := s.admin.GetUser(context.Background(), username); !client.IsNotFound(err) {
				return fmt.Errorf("the user %q after the destroy: %s, want it gone", username, said(err))
			}
			return nil
		},
		Steps: []resource.TestStep{{
			Config:          s.provider + configuration,
			ConfigVariables: config.Variables{"ines_password": config.StringVariable(password)},
			ConfigStateChecks: []statecheck.StateCheck{
				s.roleIs("mlflow_role.analysts", heldRole{name: "analysts"}),
				s.assignmentIs("mlflow_role_assignment.ines_analyst", username),
				s.assignmentIs("mlflow_role_assignment.ines_member", username),
			},
			// What the comment of the example says the role lets, and the
			// role of the fragment by its name.
			Check: func(*terraform.State) error {
				if _, err := member.CreateExperiment(t.Context(), acctest.RandomName("experiment"), "", nil); err != nil {
					return fmt.Errorf("the user of the example creates no experiment in the workspace: %w", err)
				}
				roles, err := s.admin.ListUserRoles(t.Context(), username)
				if err != nil {
					return fmt.Errorf("the roles of the user of the example: %w", err)
				}
				if !slices.ContainsFunc(roles, func(role client.Role) bool {
					return role.Name == client.MemberRole && role.Workspace == workspace
				}) {
					return fmt.Errorf("the user of the example does not hold the role %q of the workspace %q; it holds %+v",
						client.MemberRole, workspace, roles)
				}
				return nil
			},
		}},
	})
}

// The example of the page of the permission has to work as it is printed
// there. Its names are fixed, so no other test has an experiment or a user
// of these names.
func TestAccUserPermissionResource_example(t *testing.T) {
	example, err := os.ReadFile("../../examples/resources/mlflow_user_permission/resource.tf")
	if err != nil {
		t.Fatal(err)
	}
	target := acctest.Use(t, acctest.AuthWS)
	t.Parallel()
	s := place{server: acctest.AuthWS}.open(t, target)
	username := "returns-auditor"
	s.deletedAfterwards(t, username)
	password := acctest.RandomName("password")
	auditor := s.as(t, username, password)
	experimentID := func(state *terraform.State) string {
		return state.RootModule().Resources["mlflow_experiment.returns"].Primary.ID
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: acctest.ProviderFactories(),
		CheckDestroy:             s.usersGone(&username),
		Steps: []resource.TestStep{{
			Config:          s.provider + string(example),
			ConfigVariables: config.Variables{"auditor_password": config.StringVariable(password)},
			Check: func(state *terraform.State) error {
				granted, found, err := s.grantOf(t.Context(), username, "experiment", experimentID(state))
				if err != nil || !found || granted.Permission != "READ" {
					return fmt.Errorf("the user of the example holds %+v for the experiment, found %t, %s; want READ",
						granted, found, said(err))
				}
				// On a server with workspaces a user without a role can do
				// nothing: the permission of the example is what lets it read.
				if _, err := auditor.GetExperiment(t.Context(), experimentID(state)); err != nil {
					return fmt.Errorf("the user of the example does not read the experiment: %w", err)
				}
				return nil
			},
		}},
	})
}
