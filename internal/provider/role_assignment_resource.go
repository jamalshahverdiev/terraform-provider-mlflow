package provider

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*roleAssignmentResource)(nil)
	_ resource.ResourceWithImportState = (*roleAssignmentResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*roleAssignmentResource)(nil)
)

// attrUserID is the attribute that an assignment and a permission of a
// single user have for the account, beside its name.
const attrUserID = "user_id"

type roleAssignmentResource struct {
	data *providerData
}

func newRoleAssignmentResource() resource.Resource {
	return &roleAssignmentResource{}
}

// roleAssignmentModel is the state of the assignment of a role to a user.
// No configuration gives it a workspace: an assignment is in the workspace
// of its role, and the state keeps which one that was, to know the role by.
//
// It has no id. The server gives an assignment a number, and no call takes
// it: the role is taken away from a user by the name of the user and the id
// of the role, which are attributes already.
type roleAssignmentModel struct {
	Username      types.String `tfsdk:"username"`
	RoleID        types.Int64  `tfsdk:"role_id"`
	RoleWorkspace types.String `tfsdk:"role_workspace"`
	UserID        types.Int64  `tfsdk:"user_id"`
}

func (r *roleAssignmentResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_role_assignment"
}

func (r *roleAssignmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "The assignment of a role of MLflow's basic-auth app to a user: the user may do what the " +
			"permissions of the role let, from its next request on. It is in the workspace of its role. An " +
			"administrator gives and takes every role, and a user who may manage a workspace the roles of that " +
			"workspace.",
		Attributes: map[string]schema.Attribute{
			attrUsername: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the user who holds the role, 1 to %d characters: the "+
					"`username` of an `mlflow_user`. The server compares a name exactly. **A change replaces the "+
					"assignment.**", maxUsernameLength),
				Validators:    usernameValidators(),
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrRoleID: schema.Int64Attribute{
				Required: true,
				MarkdownDescription: "Id of the role the user holds: the `id` of an `mlflow_role`. **A change " +
					"replaces the assignment.**",
				Validators:    []validator.Int64{int64validator.AtLeast(1)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			attrRoleWorkspace: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Workspace of the role, as the server names it: the workspace the assignment is " +
					"in. The provider uses it to recognise the role. Nothing moves a role to another workspace, so a " +
					"role that has the id of `role_id` in another one is a role that got the id after the role of " +
					"this assignment was deleted, and who holds that role is neither read as this assignment nor " +
					"changed by it.",
				// Terraform plans a replacement as a create of its own, without a
				// state to take a value from.
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrUserID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the user, which is the `id` of the `mlflow_user`. It is " +
					"how the server names the holders of a role, and how the provider recognises the account: a user " +
					"that somebody deleted and created again under the same name is another account, which holds " +
					"none of the roles of the one before.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *roleAssignmentResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan says in the plan that the server has no roles to give, where
// it runs without the basic-auth app. Nothing else of an assignment is for
// the plan: the role and the user may be created by the same apply.
func (r *roleAssignmentResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() || !r.data.configured() {
		// A destroy plans nothing. Without a client the provider block waits
		// for values of this apply, and what only the server can tell stays
		// open.
		return
	}
	if req.State.Raw.IsNull() {
		// An assignment that is yet to be created may belong to a server that
		// the same apply starts. Terraform plans it once more during the
		// apply, right before the create.
		if err := r.data.unanswered(ctx); err != nil {
			resp.Diagnostics.AddWarning("The MLflow server does not answer yet",
				fmt.Sprintf("%s.\n\nThe plan goes on without the server, which may be one that this apply starts: "+
					"what the server refuses of this configuration is reported when the role assignment is created.", err))
			return
		}
	}
	_, _, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
}

// assignmentFailure adds, to an error of the server about the assignment of
// a role, what a reader needs to know to act on it. The basic-auth app lets
// two kinds of user give a role, and shows a user who is not an
// administrator neither a role of a workspace it does not manage nor the
// roles of a user who holds none there: its refusal is also its answer for
// a role and for a user that do not exist.
func assignmentFailure(err error, origin workspaceOrigin) string {
	if !client.IsPermissionDenied(err) {
		return roleFailure(roleAssignmentKind, err, origin)
	}
	text := sentence(err.Error()) + "\n\nThe server refuses this to the provider's user. MLflow's basic-auth app lets " +
		"an administrator give and take every role, and a user who holds MANAGE on a workspace through a role the " +
		"roles of that workspace. It shows such a user who holds a role of that workspace, and the roles of a user " +
		"who holds one there, and answers in the same words for a role and for a user that do not exist."
	if origin == workspaceOfState {
		text += " If the role of this assignment is gone, the plans of this resource keep failing with this refusal: " +
			"take the resource out of the state with `terraform state rm <address>`, and create it again."
	}
	return text
}

// importNeedsAdministrator says why a user who is not an administrator
// cannot import an assignment.
const importNeedsAdministrator = "The import of a role assignment needs an administrator: the provider keeps the id " +
	"of the user in the state, and the server tells the id of a user to an administrator alone."

// roleWithID finds a role by its id among the roles of a user.
func roleWithID(roles []client.Role, id int64) (client.Role, bool) {
	index := slices.IndexFunc(roles, func(role client.Role) bool { return role.ID == id })
	if index < 0 {
		return client.Role{}, false
	}
	return roles[index], true
}

// heldBy reports whether a role has a holder with the id of a user.
func heldBy(holders []client.RoleAssignment, userID int64) bool {
	return slices.ContainsFunc(holders, func(holder client.RoleAssignment) bool { return int64(holder.UserID) == userID })
}

// roleAssignmentState is the state for an assignment: the user by its name
// and by the id the server has for it, and the role by its id and the
// workspace that the server names for it.
func roleAssignmentState(username string, role client.Role, userID int64) roleAssignmentModel {
	return roleAssignmentModel{
		Username:      types.StringValue(username),
		RoleID:        types.Int64Value(role.ID),
		RoleWorkspace: types.StringValue(role.Workspace),
		UserID:        types.Int64Value(userID),
	}
}

// anotherRole reports whether a role that the server has under the role_id
// of the state is not the role that was given to the user: see
// roleOfAnotherWorkspace.
func (m roleAssignmentModel) anotherRole(role client.Role) bool {
	return roleOfAnotherWorkspace(m.RoleWorkspace, role)
}

// anotherRoleAssignmentSummary titles what is said of such a role.
const anotherRoleAssignmentSummary = "The role of the assignment is another one than the one in the state"

// anotherRoleText says what the server holds under the role_id of the
// state, and how it came to. What the operation does about it follows the
// text.
func (m roleAssignmentModel) anotherRoleText(role client.Role) string {
	return fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q, and the Terraform state "+
		"has the user %q as a holder of the role with that id in the workspace %q. Nothing moves a role to another "+
		"workspace: the role of the state was deleted, which took it from its holders, and its id was given to another "+
		"one, as a server does whose database is SQLite.",
		role.ID, role.Workspace, role.Name, m.Username.ValueString(), m.RoleWorkspace.ValueString())
}

// assignmentGoneSummary titles what a destroy says when it finds that the
// assignment of the state is not the one the server holds.
const assignmentGoneSummary = "The role assignment was gone already"

// anotherAccountAssignmentSummary titles what is said of a user that has
// the name of the state under another id. It is not the title that the
// other resources have for such a user: Terraform shows one warning of a
// title in full, and each of these has a command of its own in it.
const anotherAccountAssignmentSummary = "The user of the assignment is another account than the one in the state"

// anotherAccountText says that the user of the name holds the role and is
// not the user of the state, and how that came to be. What the operation
// does about it follows the text.
func (m roleAssignmentModel) anotherAccountText() string {
	return fmt.Sprintf("The user %q holds the role with the id %d, and that role has no holder with the id %d, which "+
		"the Terraform state has for the user: somebody deleted the user and created it again under the same name, "+
		"which took the role of the state away, and the new account was given the role.",
		m.Username.ValueString(), m.RoleID.ValueInt64(), m.UserID.ValueInt64())
}

// importID is what `terraform import` takes for the assignment.
func (m roleAssignmentModel) importID() string {
	return fmt.Sprintf("%d/%s", m.RoleID.ValueInt64(), m.Username.ValueString())
}

// roleNameText names a role in a sentence, with its workspace where the
// server has more than one.
func roleNameText(role client.Role, info capability.ServerInfo) string {
	text := fmt.Sprintf("the role %q", role.Name)
	if info.WorkspacesEnabled {
		text += fmt.Sprintf(" of the workspace %q", role.Workspace)
	}
	return text
}

// Create reads the role before it gives it to the user. The server lets
// every role be given, those of its own included, in which it keeps what
// one user holds directly, and the provider does not: see serversOwnRole.
func (r *roleAssignmentResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan roleAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	// Once more for a name that no plan knew.
	resp.Diagnostics.Append(userModel{Username: plan.Username}.refusals()...)
	if resp.Diagnostics.HasError() {
		return
	}
	username, wanted := plan.Username.ValueString(), plan.RoleID.ValueInt64()
	const summary = "Cannot create the role assignment"
	role, err := mlflow.GetRole(ctx, wanted)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddAttributeError(path.Root(attrRoleID), "The role does not exist", noSuchRole(wanted))
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads a role before it gives it to a user, and "+
			"that failed: %s\n\nNothing was created.", sentence(assignmentFailure(err, workspaceOfProvider))))
		return
	case role.Direct():
		resp.Diagnostics.AddAttributeError(path.Root(attrRoleID), "The role is one of the server's own",
			serversOwnRole(role)+" Nothing was created.")
		return
	}
	assignment, err := mlflow.AssignRole(ctx, username, wanted)
	if err != nil {
		resp.Diagnostics.Append(assignFailure(ctx, mlflow, info, plan, role, err))
		return
	}
	userID := int64(assignment.UserID)
	roles, err := mlflow.ListUserRoles(ctx, username)
	read, listed := roleWithID(roles, wanted)
	switch {
	case err != nil:
		// The user holds the role. Without the assignment in the state the
		// next apply would be told so.
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, role, userID))...)
		resp.Diagnostics.AddError("The role assignment was created and could not be read",
			fmt.Sprintf("The user %q was given %s, and reading the roles of the user back failed: %s\n\nThe assignment "+
				"is in the Terraform state. %s", username, roleNameText(role, info),
				assignmentFailure(err, workspaceOfProvider), taintedNote))
	case !listed:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The user %q was given %s, and does not hold it when its "+
			"roles are read: the role may have been taken away or deleted in between. Apply again.",
			username, roleNameText(role, info)))
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, read, userID))...)
	}
}

// assignFailure turns the error of an assign into a diagnostic. Three
// answers need a second look. The server says in the same code that it has
// no such user and that it has no such role, so the role is asked for once
// more. A user who holds the role already is told with the command that
// imports the assignment. And after an answer that was lost the roles of
// the user say whether the request was applied: the provider cannot tell
// an assignment that its own request made from one that was there before,
// and takes over nothing.
func assignFailure(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, plan roleAssignmentModel,
	role client.Role, cause error,
) diag.Diagnostic {
	const summary = "Cannot create the role assignment"
	username := plan.Username.ValueString()
	command := roleAssignmentKind.importCommand(shellWord(plan.importID())) + "\n\n" + importCommandNote
	if !info.IsAdmin {
		command += " " + importNeedsAdministrator
	}
	switch {
	case client.IsNotFound(cause):
		if _, err := mlflow.GetRole(ctx, role.ID); client.IsNotFound(err) {
			return diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role does not exist", noSuchRole(role.ID))
		}
		return diag.NewAttributeErrorDiagnostic(path.Root(attrUsername), "The user does not exist", fmt.Sprintf(
			"The server has no user named %q, which is what %s names. Nothing was created.", username, attrUsername))
	case client.IsAlreadyExists(cause):
		return diag.NewErrorDiagnostic("The user holds the role already", fmt.Sprintf("The user %q already holds %s, "+
			"which has the id %d. The provider does not take over an assignment it did not create. To manage this "+
			"one, import it:\n\n  %s", username, roleNameText(role, info), role.ID, command))
	case !client.IsAmbiguousWrite(cause):
		return diag.NewErrorDiagnostic(summary, assignmentFailure(cause, workspaceOfProvider))
	}
	said := sentence(assignmentFailure(cause, workspaceOfProvider))
	roles, err := mlflow.ListUserRoles(ctx, username)
	_, holds := roleWithID(roles, role.ID)
	switch {
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then asked for the roles of the user "+
			"%q, to see whether the request was applied, and that failed too: %s\n\nIf the user holds the role now, "+
			"import the assignment before the next apply, or take the role away on the server:\n\n  %s",
			said, username, sentence(assignmentFailure(err, workspaceOfProvider)), command))
	case !holds:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe user %q does not hold %s, so the request was "+
			"not applied. Apply again.", said, username, roleNameText(role, info)))
	default:
		return diag.NewErrorDiagnostic("The creation of the role assignment was not confirmed", fmt.Sprintf("%s\n\n"+
			"The user %q holds %s now. The provider cannot tell whether this request gave it the role or whether it "+
			"held the role before, and takes over nothing on a guess. If this run gave it, import the assignment, or "+
			"take the role away on the server before the next apply:\n\n  %s",
			said, username, roleNameText(role, info), command))
	}
}

// Read asks two questions, because neither answer names the user both ways:
// the roles of a user are asked for by its name, and the holders of a role
// are listed by their ids.
//
// The first one says whether the user of the name holds the role, and has
// the role with its workspace. The server refuses it to a user who is not
// an administrator for a user who holds no role in a workspace that user
// manages, which is what a user looks like to it whose one role there was
// taken away. So a refusal says nothing of the assignment, and the second
// question decides: the role has a holder with the id of the state, or the
// assignment is gone.
//
// Neither does an answer that leaves the role out. To a user who is not an
// administrator the server shows the roles of the workspaces that user
// manages and leaves out the others without a word (rolesShown): once the
// provider's user lost the workspace of the role, the roles of the user
// read as if the role had been taken away. So the second question is asked
// then too. It is answered to whoever manages the workspace of the role,
// to whom the first answer had everything, and its refusal is an error.
//
// The second one also tells the account. A user that somebody deleted and
// created again under its name holds none of the roles of the one before,
// and has another id unless the database gave the same one again: a holder
// of that name under another id is not the user this assignment was for.
func (r *roleAssignmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state roleAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	username, wanted := state.Username.ValueString(), state.RoleID.ValueInt64()
	const summary = "Cannot read the role assignment"
	// Only an import leaves the id of the user open: this is the read that
	// completes it.
	imported := state.UserID.IsNull()
	origin := workspaceOfState
	if imported {
		origin = workspaceOfImportID
		user, err := mlflow.GetUser(ctx, username)
		switch {
		case client.IsNotFound(err):
			tflog.Info(ctx, "the user of the assignment does not exist", map[string]any{attrUsername: username})
			resp.State.RemoveResource(ctx)
			return
		case client.IsPermissionDenied(err):
			resp.Diagnostics.AddError("The import needs an administrator", sentence(err.Error())+"\n\n"+
				importNeedsAdministrator+" Nothing was imported.")
			return
		case err != nil:
			resp.Diagnostics.AddError(summary, userFailure(err))
			return
		}
		state.UserID = types.Int64Value(int64(user.ID))
	}
	gone := func(why string) {
		tflog.Info(ctx, why+", and the assignment leaves the state",
			map[string]any{attrUsername: username, attrRoleID: wanted})
		resp.State.RemoveResource(ctx)
	}
	roles, rolesErr := mlflow.ListUserRoles(ctx, username)
	role, listed := roleWithID(roles, wanted)
	switch {
	case client.IsNotFound(rolesErr):
		// The server deletes a user with its assignments.
		gone("the user no longer exists")
		return
	case rolesErr != nil && !client.IsPermissionDenied(rolesErr):
		resp.Diagnostics.AddError(summary, assignmentFailure(rolesErr, origin))
		return
	case rolesErr == nil && !listed && rolesShown(info, username, state.RoleWorkspace.ValueString(), roles):
		// Taken away, or deleted with the role.
		gone("the user does not hold the role")
		return
	}
	holders, err := mlflow.ListRoleAssignments(ctx, wanted)
	holds := heldBy(holders, state.UserID.ValueInt64())
	switch {
	case client.IsNotFound(err):
		gone("the role no longer exists")
	case err != nil && rolesErr == nil && !listed:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The roles of the user %q that the server shows the provider's "+
			"user do not have the role with the id %d. That is its answer for a user who does not hold the role, and also "+
			"for a role of a workspace that the provider's user does not manage: to a user who is no administrator "+
			"MLflow's basic-auth app shows what another user holds in the workspaces where the asker holds MANAGE "+
			"through a role, and leaves out the rest without a word. So the provider asked who holds the role, and that "+
			"failed: %s", username, wanted, assignmentFailure(err, origin)))
	case err != nil:
		resp.Diagnostics.AddError(summary, assignmentFailure(err, origin))
	case rolesErr == nil && !listed:
		// The holders of a role are shown to whoever manages its workspace,
		// and to such a user the roles of the user had all of that workspace.
		gone("the user does not hold the role")
	case rolesErr != nil && !holds:
		// The list of the holders says it, and no refusal: the role has no
		// holder with the id of the user.
		gone("the role has no holder with the id of the user")
	case rolesErr != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("%s\n\nThe role with the id %d has a holder with the id %d, "+
			"which the Terraform state has for the user %q, and the server refuses to show the roles of the user of "+
			"that name: the holder may be another user by now.",
			sentence(assignmentFailure(rolesErr, origin)), wanted, state.UserID.ValueInt64(), username))
	case !holds:
		resp.Diagnostics.AddWarning(anotherAccountAssignmentSummary, fmt.Sprintf("%s The resource leaves the state.\n\n"+
			"The plan now shows a create, which will find that the user holds the role: the provider does not take over "+
			"an assignment it did not create. To manage this one, import it:\n\n  %s\n\n%s", state.anotherAccountText(),
			roleAssignmentKind.importCommand(shellWord(state.importID())), importCommandNote))
		resp.State.RemoveResource(ctx)
	case imported && role.Direct():
		resp.Diagnostics.AddError("The role is one of the server's own", serversOwnRole(role)+" Nothing was imported.")
	case state.anotherRole(role):
		// Who holds this role is not the assignment of the state, and is not
		// read as it.
		resp.Diagnostics.AddWarning(anotherRoleAssignmentSummary, state.anotherRoleText(role)+" The resource leaves the "+
			"state, and the plan shows a create: for the role of the configuration where role_id takes the id of an "+
			"mlflow_role, and for the role that has the id now where the configuration has the number written out.")
		resp.State.RemoveResource(ctx)
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, role, state.UserID.ValueInt64()))...)
	}
}

// Update has nothing to send: every attribute that a configuration sets
// replaces the assignment, and what the provider computes is kept from the
// state by the plan, so no plan of this resource is an update. The
// framework asks every resource for the method; should it ever be called,
// the state becomes the plan, which then differs from the state in nothing
// that the server holds.
func (r *roleAssignmentResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan roleAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	_, _, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete reads the role before it takes it from the user: the request
// names the role by its id, which may be that of another role by now, in
// another workspace, and what that role is given to is none of this
// assignment's business. Where the role is gone, or the user does not hold
// it, the destroy has nothing left to do.
//
// It asks who holds the role as well, because the request names the user
// by its name, which may be that of another account by now: a user that
// somebody deleted and created again holds none of the roles of the one
// before, and a role that it was given since is not taken from it. The
// role of the state has a holder with the id of the state, or nothing is
// sent.
func (r *roleAssignmentResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state roleAssignmentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, _, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	username, wanted := state.Username.ValueString(), state.RoleID.ValueInt64()
	const summary = "Cannot delete the role assignment"
	role, gone, err := roleOrGone(ctx, mlflow, wanted, state.RoleWorkspace)
	switch {
	case gone:
		// The server deletes a role with its assignments.
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads the role of an assignment before it takes "+
			"the role from the user, and that failed: %s\n\nNothing was removed.",
			sentence(assignmentFailure(err, workspaceOfState))))
		return
	case state.anotherRole(role):
		resp.Diagnostics.AddWarning(assignmentGoneSummary, state.anotherRoleText(role)+" Nothing was removed.")
		return
	}
	holders, err := mlflow.ListRoleAssignments(ctx, wanted)
	switch {
	case client.IsNotFound(err):
		// Deleted since it was read.
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider asks who holds the role of an assignment before it "+
			"takes the role from the user, and that failed: %s\n\nNothing was removed.",
			sentence(assignmentFailure(err, workspaceOfState))))
		return
	case !heldBy(holders, state.UserID.ValueInt64()):
		// Taken away already, or the user of the name is another account. The
		// roles of that user tell which, and only the second is worth a word.
		roles, err := mlflow.ListUserRoles(ctx, username)
		if _, listed := roleWithID(roles, wanted); err == nil && listed {
			resp.Diagnostics.AddWarning(assignmentGoneSummary, state.anotherAccountText()+" Nothing was removed: the "+
				"role that the new account holds was not given by this assignment.")
		}
		return
	}
	err = mlflow.UnassignRole(ctx, username, wanted)
	if err == nil || client.IsNotFound(err) {
		// Also the answer for a user that is gone, and for one who does not
		// hold the role any more.
		return
	}
	detail := assignmentFailure(err, workspaceOfState)
	// Two answers do not say what became of the assignment: a write whose
	// answer was lost, and the refusal of the basic-auth app, which is also
	// its answer for what is gone. The holders of the role tell, and without
	// them nothing is said of what the server holds.
	if client.IsAmbiguousWrite(err) || client.IsPermissionDenied(err) {
		holders, readErr := mlflow.ListRoleAssignments(ctx, wanted)
		switch {
		case client.IsNotFound(readErr), readErr == nil && !heldBy(holders, state.UserID.ValueInt64()):
			return
		case readErr != nil:
			detail = fmt.Sprintf("%s\n\nWhether the role was taken from the user is not known, because asking who "+
				"holds it failed too: %s", sentence(detail), assignmentFailure(readErr, workspaceOfState))
		default:
			detail = sentence(detail) + "\n\nThe user still holds the role."
		}
	}
	resp.Diagnostics.AddError(summary, detail)
}

// ImportState takes "<role_id>/<username>": the id of the role first, which
// is a number, and then the name of the user, whole. A name may hold any
// character, a slash included, so everything behind the first slash is the
// name. There is no workspace in front: an assignment is in the workspace
// of its role, and the id of the role is a number, which the name of a
// workspace in its place is not.
func (r *roleAssignmentResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	number, username, found := strings.Cut(req.ID, "/")
	if !found || !roleID.MatchString(number) {
		resp.Diagnostics.AddError("Invalid import ID", invalidRoleAssignmentImportID(req.ID))
		return
	}
	id, err := strconv.ParseInt(number, 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", invalidRoleAssignmentImportID(req.ID))
		return
	}
	if refused := (userModel{Username: types.StringValue(username)}).refusals(); refused.HasError() {
		resp.Diagnostics.AddError("Invalid import ID", invalidRoleAssignmentImportID(req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrRoleID), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrUsername), username)...)
}

func invalidRoleAssignmentImportID(id string) string {
	return fmt.Sprintf("Expected <role_id>/<username>, such as 5/alice; got %q. The id of the role comes first and is "+
		"a number, and the name of the user comes last and is taken whole, a slash in it included: 1 to %d characters, "+
		"without a NUL character. An assignment is in the workspace of its role, so its import ID has no workspace in "+
		"front.", id, maxUsernameLength)
}
