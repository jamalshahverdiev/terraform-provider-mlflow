package provider

import (
	"context"
	"encoding/json"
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
				MarkdownDescription: "Id of the role the user holds: the `id` of an `mlflow_role`. It changes in " +
					"place: the user is given the new role before the role it held is taken from it.",
				Validators: []validator.Int64{int64validator.AtLeast(1)},
			},
			attrRoleWorkspace: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Workspace of the role, as the server names it: the workspace the assignment is " +
					"in. The provider uses it to recognise the role. Nothing moves a role to another workspace, so a " +
					"role that has the id of `role_id` in another one is a role that got the id after the role of " +
					"this assignment was deleted, and who holds that role is neither read as this assignment nor " +
					"changed by it. The same holds for a role of the server's own under that id, named " +
					"`__user_<id>__`, in whatever workspace it is: nobody can rename a role into one, and it is the " +
					"role in which the server keeps what one user holds directly.",
				// Terraform plans a replacement as a create of its own, without a
				// state to take a value from. For another role_id, and for one that
				// no plan knows, ModifyPlan leaves the value open again.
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

// ModifyPlan leaves open what follows from the role where the plan is for
// another role than the state has, or for one that it does not know yet:
// see openWhatFollowsTheRole. And it says in the plan that the server has
// no roles to give, where it runs without the basic-auth app. Nothing else
// of an assignment is for the plan: the role and the user may be created by
// the same apply.
func (r *roleAssignmentResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		// A destroy plans nothing.
		return
	}
	if !req.State.Raw.IsNull() {
		// Before anything that needs the server: a plan that is made while
		// the provider block waits for values of this apply is a plan too.
		openWhatFollowsTheRole(ctx, req, resp, r.data, attrUserID)
	}
	if !r.data.configured() {
		// Without a client the provider block waits for values of this apply,
		// and what only the server can tell stays open.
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

// openWhatFollowsTheRole makes unknown, in the plan of an update, what a
// resource computes from the role it names: the workspace of the role, and
// the numbers named. role_id changes in place, so the plan of an update can
// be for another role than the state has, and for one that is not known
// until the apply, as the id of a role is that a data source looks up after
// a resource the plan changes. To both CLIs a value that the plan has is a
// promise: an apply that returns another one ends with "Provider produced
// inconsistent result after apply", after the change was made. So what the
// plan modifiers kept from the state is kept only while role_id is the one
// of the state, and is open otherwise, also where the id turns out to be
// the one of the state after all: an apply may return for an unknown value
// whatever the server holds, the value from before included.
//
// It is open too for the id of the state where the role of the state is
// one that this provider deleted since it was configured, so that the role
// under the id is another one: see deletedRole. Both CLIs plan a resource
// once more during the apply, when they know the values that the first plan
// did not, and leave out the apply of one whose plan is the state by then.
// A plan that leaves something open is none, so the update is asked for,
// and makes on the new role what the server deleted with the old one.
//
// That second plan is for a role_id that the first one did not know. It is
// also made for a role_id that the first one knew, where that plan had
// something else to do, which for a permission is another permission: the
// id of a role written out, and the role deleted by the same apply. The
// first plan kept the values of the state then, and a CLI holds the second
// one to them. Where the role is deleted before that second plan, as it
// always is where the permission has depends_on = [mlflow_role.<name>], the
// CLI ends the apply of that resource with "Provider produced inconsistent
// final plan", before anything is sent for it. A provider is not handed the
// first plan when it plans again, and the two requests are the same, so
// nothing here can tell the two cases apart. The one that works is the one
// of a configuration that takes its role_id from the role.
//
// A number written out orders nothing, so without that depends_on a CLI
// starts the update of the permission and the destroy of the role side by
// side, and the second plan usually comes before the delete: nothing is
// open in it, and the update goes to the permission of the old role, which
// the server then deletes with the role. The read before the next plan
// takes the permission out of the state in either case.
func openWhatFollowsTheRole(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse, data *providerData,
	numbers ...string,
) {
	var planned, kept types.Int64
	var in types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(attrRoleID), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(attrRoleID), &kept)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(attrRoleWorkspace), &in)...)
	if resp.Diagnostics.HasError() || planned.Equal(kept) && !data.deletedRole(kept, in) {
		return
	}
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(attrRoleWorkspace), types.StringUnknown())...)
	for _, number := range numbers {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(number), types.Int64Unknown())...)
	}
}

// onAnotherRole reports whether an update is one that makes its resource on
// another role than the one of the state, and so a move: the plan names
// another role_id, or it names the id of the state while the role of the
// state is one that this provider deleted since it was configured
// (deletedRole). The second is a move only for a plan that left open what
// follows from the role, as every plan does that was made after that
// delete: an update whose plan promised the values of the state can return
// no others, and reads what the server holds under the id, which fails for
// a role that is not the one of the state. No CLI asks for such an update,
// because it plans again after the delete: it is what the protocol lets a
// client ask for.
func (d *providerData) onAnotherRole(planned, kept types.Int64, in, followed types.String) bool {
	return !planned.Equal(kept) || d.deletedRole(kept, in) && followed.IsUnknown()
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
// notTheRoleKept.
func (m roleAssignmentModel) anotherRole(role client.Role) bool {
	return notTheRoleKept(m.RoleWorkspace, role)
}

// anotherRoleAssignmentSummary titles what is said of such a role.
const anotherRoleAssignmentSummary = "The role of the assignment is another one than the one in the state"

// anotherRoleText says what the server holds under the role_id of the
// state, and how it came to. What the operation does about it follows the
// text.
func (m roleAssignmentModel) anotherRoleText(role client.Role) string {
	return fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q, and the Terraform state "+
		"has the user %q as a holder of the role with that id in the workspace %q. %s",
		role.ID, role.Workspace, role.Name, m.Username.ValueString(), m.RoleWorkspace.ValueString(),
		givenAgain(role, ", which took it from its holders"))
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

// giving is the operation that gives a role to a user, in whose words its
// refusals are told: a create, or the update that moves an assignment to
// another role. After a create that failed there is no assignment and none
// in the state. After a move that failed before the user was given the role
// the assignment of the state is as it was, on the server and in the state.
type giving struct {
	// summary titles an error that has no title of its own.
	summary string
	// nothing says that the server holds what it held before.
	nothing string
	// moved says that the operation is the update.
	moved bool
}

var (
	givingForACreate = giving{summary: "Cannot create the role assignment", nothing: "Nothing was created."}
	givingForAMove   = giving{summary: "Cannot change the role assignment", nothing: "Nothing was changed.", moved: true}
)

// unassignRequest writes the request that takes a role from a user, for an
// error that has to leave it to its reader.
func unassignRequest(username string, roleID int64) string {
	// A text and a number are always written: there is no error to report.
	body, _ := json.Marshal(struct {
		Username string `json:"username"`
		RoleID   int64  `json:"role_id"`
	}{Username: username, RoleID: roleID})
	return "DELETE /api/3.0/mlflow/roles/unassign with the body " + string(body)
}

// roleToGive reads the role that a user is to be given, before anything is
// sent. The server lets every role be given, those of its own included, in
// which it keeps what one user holds directly, and the provider does not:
// see serversOwnRole.
func roleToGive(ctx context.Context, mlflow *client.Client, id int64, how giving) (client.Role, diag.Diagnostic) {
	role, err := mlflow.GetRole(ctx, id)
	switch {
	case client.IsNotFound(err):
		return role, diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role does not exist",
			noSuchRole(id, how.nothing))
	case err != nil:
		return role, diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("The provider reads a role before it gives it to "+
			"a user, and that failed: %s\n\n%s", sentence(assignmentFailure(err, workspaceOfProvider)), how.nothing))
	case role.Direct():
		return role, diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role is one of the server's own",
			serversOwnRole(role)+" "+how.nothing)
	}
	return role, nil
}

// Create reads the role before it gives it to the user: see roleToGive.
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
	how := givingForACreate
	username, wanted := plan.Username.ValueString(), plan.RoleID.ValueInt64()
	role, refusal := roleToGive(ctx, mlflow, wanted, how)
	if refusal != nil {
		resp.Diagnostics.Append(refusal)
		return
	}
	assignment, err := mlflow.AssignRole(ctx, username, wanted)
	if err != nil {
		resp.Diagnostics.Append(assignFailure(ctx, mlflow, info, plan, role, err, how))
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
		resp.Diagnostics.AddError(how.summary, fmt.Sprintf("The user %q was given %s, and does not hold it when its "+
			"roles are read: the role may have been taken away or deleted in between. Apply again.",
			username, roleNameText(role, info)))
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, read, userID))...)
	}
}

// assignFailure turns the error of an assign into a diagnostic. Three
// answers need a second look. The server says in the same code that it has
// no such user and that it has no such role, so the role is asked for once
// more. A user who holds the role already is told so: the provider cannot
// tell an assignment that its own request made from one that was there
// before, and takes over nothing. And after an answer that was lost the
// roles of the user say whether the request was applied.
//
// What there is to do about an assignment that is there depends on the
// operation. A create names the command that imports it. A move cannot
// import: its resource is in the state, with the role it had. So it names
// the request that takes the role from the user, after which the next apply
// gives it.
func assignFailure(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, plan roleAssignmentModel,
	role client.Role, cause error, how giving,
) diag.Diagnostic {
	username := plan.Username.ValueString()
	command := roleAssignmentKind.importCommand(shellWord(plan.importID())) + "\n\n" + importCommandNote
	if !info.IsAdmin {
		command += " " + importNeedsAdministrator
	}
	const kept = "Nothing else was sent, and the Terraform state keeps the role it had."
	switch {
	case client.IsNotFound(cause):
		if _, err := mlflow.GetRole(ctx, role.ID); client.IsNotFound(err) {
			return diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role does not exist",
				noSuchRole(role.ID, how.nothing))
		}
		return diag.NewAttributeErrorDiagnostic(path.Root(attrUsername), "The user does not exist", fmt.Sprintf(
			"The server has no user named %q, which is what %s names. %s", username, attrUsername, how.nothing))
	case client.IsAlreadyExists(cause) && how.moved:
		return diag.NewErrorDiagnostic("The user holds the role already", fmt.Sprintf("The user %q already holds %s, "+
			"which has the id %d. The provider does not take over an assignment it did not create. %s To have this "+
			"resource give the role, take it from the user on the server and apply again:\n\n  %s",
			username, roleNameText(role, info), role.ID, kept, unassignRequest(username, role.ID)))
	case client.IsAlreadyExists(cause):
		return diag.NewErrorDiagnostic("The user holds the role already", fmt.Sprintf("The user %q already holds %s, "+
			"which has the id %d. The provider does not take over an assignment it did not create. To manage this "+
			"one, import it:\n\n  %s", username, roleNameText(role, info), role.ID, command))
	case !client.IsAmbiguousWrite(cause):
		return diag.NewErrorDiagnostic(how.summary, assignmentFailure(cause, workspaceOfProvider))
	}
	said := sentence(assignmentFailure(cause, workspaceOfProvider))
	roles, err := mlflow.ListUserRoles(ctx, username)
	_, holds := roleWithID(roles, role.ID)
	switch {
	case err != nil && how.moved:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("%s\n\nThe provider then asked for the roles of the user "+
			"%q, to see whether the request was applied, and that failed too: %s\n\n%s If the user holds the role with "+
			"the id %d now, take it away on the server before the next apply, which gives it again:\n\n  %s",
			said, username, sentence(assignmentFailure(err, workspaceOfProvider)), kept, role.ID,
			unassignRequest(username, role.ID)))
	case err != nil:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("%s\n\nThe provider then asked for the roles of the user "+
			"%q, to see whether the request was applied, and that failed too: %s\n\nIf the user holds the role now, "+
			"import the assignment before the next apply, or take the role away on the server:\n\n  %s",
			said, username, sentence(assignmentFailure(err, workspaceOfProvider)), command))
	case !holds:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("%s\n\nThe user %q does not hold %s, so the request was "+
			"not applied. Apply again.", said, username, roleNameText(role, info)))
	case how.moved:
		return diag.NewErrorDiagnostic("The change of the role assignment was not confirmed", fmt.Sprintf("%s\n\n"+
			"The user %q holds %s now. The provider cannot tell whether this request gave it the role or whether it "+
			"held the role before, and takes over nothing on a guess. %s Take the role away on the server before the "+
			"next apply, which gives it again:\n\n  %s",
			said, username, roleNameText(role, info), kept, unassignRequest(username, role.ID)))
	default:
		return diag.NewErrorDiagnostic("The creation of the role assignment was not confirmed", fmt.Sprintf("%s\n\n"+
			"The user %q holds %s now. The provider cannot tell whether this request gave it the role or whether it "+
			"held the role before, and takes over nothing on a guess. If this run gave it, import the assignment, or "+
			"take the role away on the server before the next apply:\n\n  %s",
			said, username, roleNameText(role, info), command))
	}
}

// assignmentStanding is what the server says of the assignment of a state,
// when it is asked before the state is read anew, changed or removed.
type assignmentStanding int

const (
	// assignmentHeld: the user of the state holds the role of the state.
	assignmentHeld assignmentStanding = iota
	// assignmentGone: the user does not hold the role, or one of the two
	// does not exist.
	assignmentGone
	// assignmentOfAnotherAccount: the user of the name holds the role, and
	// is not the user of the state.
	assignmentOfAnotherAccount
	// assignmentOfAnotherRole: the role under the id is not the role of the
	// state.
	assignmentOfAnotherRole
	// assignmentNotHeld: the role of the state is there, and has no holder
	// with the id that the state has for the user. Whether the user of the
	// name is the account of the state is then not known.
	assignmentNotHeld
	// assignmentUnread: the server did not say.
	assignmentUnread
)

// look asks the two questions that say whether the assignment of a state is
// there, for a Read and for an update that has nothing to send. There are
// two because neither answer names the user both ways: the roles of a user
// are asked for by its name, and the holders of a role are listed by their
// ids.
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
//
// With the standing comes the role as the roles of the user have it, where
// they have it, and a text: why an assignment is gone, in the words of a
// log, and for one that could not be read the error.
func (m roleAssignmentModel) look(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, origin workspaceOrigin,
) (assignmentStanding, client.Role, string) {
	username, wanted := m.Username.ValueString(), m.RoleID.ValueInt64()
	roles, rolesErr := mlflow.ListUserRoles(ctx, username)
	role, listed := roleWithID(roles, wanted)
	switch {
	case client.IsNotFound(rolesErr):
		// The server deletes a user with its assignments.
		return assignmentGone, role, "the user no longer exists"
	case rolesErr != nil && !client.IsPermissionDenied(rolesErr):
		return assignmentUnread, role, assignmentFailure(rolesErr, origin)
	case rolesErr == nil && !listed && rolesShown(info, username, m.RoleWorkspace.ValueString(), roles):
		// Taken away, or deleted with the role.
		return assignmentGone, role, "the user does not hold the role"
	}
	holders, err := mlflow.ListRoleAssignments(ctx, wanted)
	holds := heldBy(holders, m.UserID.ValueInt64())
	switch {
	case client.IsNotFound(err):
		return assignmentGone, role, "the role no longer exists"
	case err != nil && rolesErr == nil && !listed:
		return assignmentUnread, role, fmt.Sprintf("The roles of the user %q that the server shows the provider's "+
			"user do not have the role with the id %d. That is its answer for a user who does not hold the role, and also "+
			"for a role of a workspace that the provider's user does not manage: to a user who is no administrator "+
			"MLflow's basic-auth app shows what another user holds in the workspaces where the asker holds MANAGE "+
			"through a role, and leaves out the rest without a word. So the provider asked who holds the role, and that "+
			"failed: %s", username, wanted, assignmentFailure(err, origin))
	case err != nil:
		return assignmentUnread, role, assignmentFailure(err, origin)
	case rolesErr == nil && !listed:
		// The holders of a role are shown to whoever manages its workspace,
		// and to such a user the roles of the user had all of that workspace.
		return assignmentGone, role, "the user does not hold the role"
	case rolesErr != nil && !holds:
		// The list of the holders says it, and no refusal: the role has no
		// holder with the id of the user.
		return assignmentGone, role, "the role has no holder with the id of the user"
	case rolesErr != nil:
		return assignmentUnread, role, fmt.Sprintf("%s\n\nThe role with the id %d has a holder with the id %d, "+
			"which the Terraform state has for the user %q, and the server refuses to show the roles of the user of "+
			"that name: the holder may be another user by now.",
			sentence(assignmentFailure(rolesErr, origin)), wanted, m.UserID.ValueInt64(), username)
	case !holds:
		return assignmentOfAnotherAccount, role, ""
	case m.anotherRole(role):
		return assignmentOfAnotherRole, role, ""
	default:
		return assignmentHeld, role, ""
	}
}

// Read asks the server whether the assignment of the state is there: see
// look. A user that is another account, and a role that is another role,
// are no assignment of the state, and each leaves it with a warning.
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
	standing, role, text := state.look(ctx, mlflow, info, origin)
	switch {
	case standing == assignmentUnread:
		resp.Diagnostics.AddError(summary, text)
	case standing == assignmentGone:
		tflog.Info(ctx, text+", and the assignment leaves the state",
			map[string]any{attrUsername: username, attrRoleID: wanted})
		resp.State.RemoveResource(ctx)
	case standing == assignmentOfAnotherAccount:
		// A Read does not see the configuration, which may name another role
		// by now: role_id changes in place, and the error of a move that
		// found this account says to plan again. So what the create will find
		// is said of the role of the state.
		resp.Diagnostics.AddWarning(anotherAccountAssignmentSummary, fmt.Sprintf("%s The resource leaves the state.\n\n"+
			"The plan now shows a create. Where that create is for the role with the id %d, it will find that the user "+
			"holds the role: the provider does not take over an assignment it did not create. To manage this one, "+
			"import it:\n\n  %s\n\n%s", state.anotherAccountText(), wanted,
			roleAssignmentKind.importCommand(shellWord(state.importID())), importCommandNote))
		resp.State.RemoveResource(ctx)
	case standing == assignmentOfAnotherRole && imported:
		// The state of an import has no workspace to hold a role to: the one
		// role that is not taken for the role of the import ID is a role of
		// the server's own.
		resp.Diagnostics.AddError("The role is one of the server's own", serversOwnRole(role)+" Nothing was imported.")
	case standing == assignmentOfAnotherRole:
		// Who holds this role is not the assignment of the state, and is not
		// read as it.
		resp.Diagnostics.AddWarning(anotherRoleAssignmentSummary, state.anotherRoleText(role)+createAfterAnotherRole(role))
		resp.State.RemoveResource(ctx)
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, role, state.UserID.ValueInt64()))...)
	}
}

// Update gives the user another role, which is the one thing of an
// assignment that changes in place: see move.
//
// Where the role is the one of the state, there is nothing to change, and
// nothing is sent. No plan of a role_id that it knows asks for such an
// update, because it has no change in it. The plan of a role_id that is
// known after apply does, when the id turns out to be the one from before:
// that of a role that a data source looks up after a resource of the same
// plan changed. Both CLIs plan the resource once more by then, and leave
// out the apply of a plan that is the state, so neither gets here. It is
// what the protocol lets a client ask for. The assignment is read, as a
// Read reads it, and the state is what the server says. An update cannot
// take a resource out of the state, so where the assignment is not there
// any more, it is an error that says to plan again: the read before that
// plan does.
func (r *roleAssignmentResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state roleAssignmentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.data.onAnotherRole(plan.RoleID, state.RoleID, state.RoleWorkspace, plan.RoleWorkspace) {
		r.move(ctx, mlflow, info, state, plan.RoleID.ValueInt64(), resp)
		return
	}
	const summary = "Cannot change the role assignment"
	username := state.Username.ValueString()
	standing, role, text := state.look(ctx, mlflow, info, workspaceOfState)
	switch standing {
	case assignmentUnread:
		resp.Diagnostics.AddError(summary, text)
	case assignmentGone:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The assignment of the role with the id %d to the user %q is "+
			"not there any more: %s. It went since the plan was made, and nothing was sent. Plan again: the assignment "+
			"will be planned to be created.", state.RoleID.ValueInt64(), username, text))
	case assignmentOfAnotherAccount:
		resp.Diagnostics.AddError(anotherAccountAssignmentSummary, state.anotherAccountText()+" Nothing was changed. "+
			"Plan again: the resource leaves the state.")
	case assignmentOfAnotherRole:
		resp.Diagnostics.AddError(anotherRoleAssignmentSummary, state.anotherRoleText(role)+" Nothing was changed. Plan "+
			"again: the resource leaves the state.")
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, role, state.UserID.ValueInt64()))...)
	}
}

// movedAssignmentLeftSummary titles the error of a move that gave the user
// the role of the plan and did not take away the role it held before.
const movedAssignmentLeftSummary = "The user was given the role, and the role it held before was not taken from it"

// move gives the user of an assignment another role and takes away the one
// it held. The new one is given first, so that the user never holds less in
// between than before or after: an apply that stops between the two leaves
// a user with both roles, and never one without any.
//
// Before anything is sent, the provider asks what a create asks of the new
// role (roleToGive), and what a destroy asks of the one of the state
// (before). The second is asked that early because it also tells the
// account: a user that somebody deleted and created again under the name is
// not given a role in the name of the account that the state is about. The
// one thing that tells is a holder of the role of the state with the id of
// the state. Where that role is there and has no such holder, the role was
// taken from the user, or the user of the name is another account, which
// holds the role again or holds nothing: the move gives nothing on a guess,
// and says to plan again. A destroy has nothing to do then, and nothing to
// decide. A role of the state that is gone, or is another role by now, has
// no holders to ask for, and the user of the name is given the new one, as
// by the create of a plan that follows a refresh.
//
// As soon as the server has the new assignment, the state is that
// assignment, also when what follows fails: read under the old role_id, the
// next plan would give the user the role it holds. What is then left of the
// old one is said in an error that names the request which removes it,
// because the plan after it is empty and nothing else will say it.
func (r *roleAssignmentResource) move(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, state roleAssignmentModel, to int64,
	resp *resource.UpdateResponse,
) {
	how := givingForAMove
	username, from := state.Username.ValueString(), state.RoleID.ValueInt64()
	role, refusal := roleToGive(ctx, mlflow, to, how)
	if refusal != nil {
		resp.Diagnostics.Append(refusal)
		return
	}
	// A role that this provider deleted since it was configured went with
	// its assignments. Whatever has its id now is another role, and nothing
	// is asked of it or taken from it.
	standing, old, text := assignmentGone, client.Role{}, ""
	if !r.data.deletedRole(state.RoleID, state.RoleWorkspace) {
		standing, old, text = state.before(ctx, mlflow)
	}
	switch standing {
	case assignmentUnread:
		resp.Diagnostics.AddError(how.summary, text+"\n\n"+how.nothing)
		return
	case assignmentOfAnotherAccount:
		resp.Diagnostics.AddError(anotherAccountAssignmentSummary, fmt.Sprintf("%s %s The role with the id %d is not "+
			"given to the new account in the name of the one before. Plan again: the resource leaves the state, and the "+
			"plan shows a create for the role of the configuration.", state.anotherAccountText(), how.nothing, to))
		return
	case assignmentNotHeld:
		resp.Diagnostics.AddError(how.summary, fmt.Sprintf("The role with the id %d has no holder with the id %d, which "+
			"the Terraform state has for the user %q: the role was taken from the user since the state was read, or "+
			"somebody deleted the user and created it again under the same name. The provider cannot tell which, and "+
			"gives no role in the name of an account that may be another one. %s Plan again, with the refresh that a "+
			"plan has unless it is given `-refresh=false`: the resource leaves the state, and the plan shows a create "+
			"for the role of the configuration.", from, state.UserID.ValueInt64(), username, how.nothing))
		return
	}
	target := state
	target.RoleID = types.Int64Value(to)
	assignment, err := mlflow.AssignRole(ctx, username, to)
	if err != nil {
		resp.Diagnostics.Append(assignFailure(ctx, mlflow, info, target, role, err, how))
		return
	}
	userID := int64(assignment.UserID)
	roles, err := mlflow.ListUserRoles(ctx, username)
	read, listed := roleWithID(roles, to)
	switch {
	case err != nil:
		// The user holds the role, and the state says what the server
		// confirmed.
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, role, userID))...)
		resp.Diagnostics.AddError("The role assignment was changed and could not be read",
			fmt.Sprintf("The user %q was given %s, and reading the roles of the user back failed: %s\n\nThe Terraform "+
				"state has the assignment as the server confirmed it. Plan again: the read before that plan has what "+
				"the server holds.", username, roleNameText(role, info), sentence(assignmentFailure(err, workspaceOfProvider))))
	case !listed:
		resp.Diagnostics.AddError(how.summary, fmt.Sprintf("The user %q was given %s, and does not hold it when its "+
			"roles are read: the role may have been taken away or deleted in between. Nothing was taken from the user "+
			"after that, and the Terraform state is as it was. Apply again.", username, roleNameText(role, info)))
		return
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, roleAssignmentState(username, read, userID))...)
	}
	switch standing {
	case assignmentGone:
		// The ordinary case of a role that the same apply replaced: both CLIs
		// destroy the old role first, which takes its assignments along.
		return
	case assignmentOfAnotherRole:
		resp.Diagnostics.AddWarning(assignmentGoneSummary, state.anotherRoleText(old)+" Nothing was removed.")
		return
	}
	// The state of this resource is about the new role from here on, and a
	// refusal says nothing of how to get rid of it.
	if left := state.takeAway(ctx, mlflow, workspaceOfProvider); left != "" {
		resp.Diagnostics.AddError(movedAssignmentLeftSummary, fmt.Sprintf("%s\n\nThe user %q was given %s, with the id "+
			"%d, which is the assignment that the Terraform state has now. The role with the id %d, which the user held "+
			"before, was to be taken from it after that. The next plan is empty and nothing else will say this, so "+
			"unless the user is to keep that role, take it away on the server:\n\n  %s",
			sentence(left), username, roleNameText(role, info), to, from, unassignRequest(username, from)))
	}
}

// before asks what a destroy has to know before it takes the role of a
// state from its user, and a move before it gives the user another one.
//
// The role is read first: the request that takes it away names the role by
// its id, which may be that of another role by now, in another workspace,
// and what that role is given to is none of this assignment's business.
//
// Who holds the role is asked as well, because the request names the user
// by its name, which may be that of another account by now: a user that
// somebody deleted and created again holds none of the roles of the one
// before, and a role that it was given since is not taken from it. The
// role of the state has a holder with the id of the state, or nothing is
// to be sent.
//
// A role without such a holder was taken away already, or the user of the
// name is another account. Where the user of the name holds the role, it is
// another account, and the roles of that user say so. Where it does not, or
// its roles cannot be asked for, nothing tells the two apart: an account
// that was created again holds nothing until it is given something. A
// destroy has nothing to do either way, and an answer that fails decides
// nothing for it. A move gives the user of the name a role next, and does
// not after either answer.
//
// With the standing comes the role under the id, where the server has one,
// and for an assignment that could not be read the error.
func (m roleAssignmentModel) before(
	ctx context.Context, mlflow *client.Client,
) (assignmentStanding, client.Role, string) {
	username, wanted := m.Username.ValueString(), m.RoleID.ValueInt64()
	role, gone, err := roleOrGone(ctx, mlflow, wanted, m.RoleWorkspace)
	switch {
	case gone:
		// The server deletes a role with its assignments.
		return assignmentGone, role, ""
	case err != nil:
		return assignmentUnread, role, fmt.Sprintf("The provider reads the role of an assignment before it takes the "+
			"role from the user, and that failed: %s", sentence(assignmentFailure(err, workspaceOfState)))
	case m.anotherRole(role):
		return assignmentOfAnotherRole, role, ""
	}
	holders, err := mlflow.ListRoleAssignments(ctx, wanted)
	switch {
	case client.IsNotFound(err):
		// Deleted since it was read.
		return assignmentGone, role, ""
	case err != nil:
		return assignmentUnread, role, fmt.Sprintf("The provider asks who holds the role of an assignment before it "+
			"takes the role from the user, and that failed: %s", sentence(assignmentFailure(err, workspaceOfState)))
	case heldBy(holders, m.UserID.ValueInt64()):
		return assignmentHeld, role, ""
	}
	roles, err := mlflow.ListUserRoles(ctx, username)
	if _, listed := roleWithID(roles, wanted); err == nil && listed {
		return assignmentOfAnotherAccount, role, ""
	}
	return assignmentNotHeld, role, ""
}

// takeAway takes the role of a state from its user, and returns what is
// wrong where the user may still hold it: nothing for a role that was taken
// away, by this request or before it.
//
// Two answers do not say what became of the assignment: a write whose
// answer was lost, and the refusal of the basic-auth app, which is also its
// answer for what is gone. The holders of the role tell, and without them
// nothing is said of what the server holds.
func (m roleAssignmentModel) takeAway(ctx context.Context, mlflow *client.Client, origin workspaceOrigin) string {
	username, wanted := m.Username.ValueString(), m.RoleID.ValueInt64()
	err := mlflow.UnassignRole(ctx, username, wanted)
	if err == nil || client.IsNotFound(err) {
		// Also the answer for a user that is gone, and for one who does not
		// hold the role any more.
		return ""
	}
	detail := assignmentFailure(err, origin)
	if !client.IsAmbiguousWrite(err) && !client.IsPermissionDenied(err) {
		return detail
	}
	holders, readErr := mlflow.ListRoleAssignments(ctx, wanted)
	switch {
	case client.IsNotFound(readErr), readErr == nil && !heldBy(holders, m.UserID.ValueInt64()):
		return ""
	case readErr != nil:
		return fmt.Sprintf("%s\n\nWhether the role was taken from the user is not known, because asking who "+
			"holds it failed too: %s", sentence(detail), assignmentFailure(readErr, origin))
	default:
		return sentence(detail) + "\n\nThe user still holds the role."
	}
}

// Delete takes the role from the user, after it asked whether the role and
// the user are the ones of the state: see before. Where the role is gone,
// or the user does not hold it, the destroy has nothing left to do.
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
	const summary = "Cannot delete the role assignment"
	standing, role, text := state.before(ctx, mlflow)
	switch standing {
	case assignmentUnread:
		resp.Diagnostics.AddError(summary, text+"\n\nNothing was removed.")
	case assignmentOfAnotherRole:
		resp.Diagnostics.AddWarning(assignmentGoneSummary, state.anotherRoleText(role)+" Nothing was removed.")
	case assignmentOfAnotherAccount:
		resp.Diagnostics.AddWarning(assignmentGoneSummary, state.anotherAccountText()+" Nothing was removed: the "+
			"role that the new account holds was not given by this assignment.")
	case assignmentHeld:
		if left := state.takeAway(ctx, mlflow, workspaceOfState); left != "" {
			resp.Diagnostics.AddError(summary, left)
		}
	case assignmentGone, assignmentNotHeld:
		// Taken away already, or deleted with the role or with the user.
	}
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
