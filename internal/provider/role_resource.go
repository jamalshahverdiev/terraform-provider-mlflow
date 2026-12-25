package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*roleResource)(nil)
	_ resource.ResourceWithImportState = (*roleResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*roleResource)(nil)
)

type roleResource struct {
	data *providerData
}

func newRoleResource() resource.Resource {
	return &roleResource{}
}

// roleModel is the state of a role. Its permissions are not in it: each is
// a resource of its own, which names the role by its id.
type roleModel struct {
	ID          types.Int64  `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Workspace   types.String `tfsdk:"workspace"`
	Description types.String `tfsdk:"description"`
}

func (r *roleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_role"
}

func (r *roleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A role of MLflow's basic-auth app: a name in a workspace that permissions are given " +
			"to and that users hold. An administrator manages every role, and a user who may manage a workspace the " +
			"roles of that workspace. The permissions of a role are `mlflow_role_permission` resources, and the " +
			"users who hold it `mlflow_role_assignment` resources.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the role. It is what identifies the role, what " +
					"`role_id` of an `mlflow_role_permission` and of an `mlflow_role_assignment` takes, and what " +
					"`terraform import` takes.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the role, unique in its workspace: 1 to %d characters, not "+
					"only white space, without a NUL character, and not starting with `%s`, which the server keeps "+
					"for roles of its own. The server compares a name exactly, the case of the letters and white "+
					"space included. A change renames the role in place: it keeps its id, its permissions and the "+
					"users who hold it.", maxRoleNameLength, client.DirectPermissionsPrefix),
				Validators: []validator.String{roleName{}},
			},
			attrWorkspace: workspaceAttribute("Workspace the role is in, on a server that runs with workspaces: its " +
				"permissions are for the objects of that workspace. Unset, it is the workspace of the provider " +
				"configuration, or the server's `default` workspace. **A change of this attribute, or of the " +
				"provider's workspace while this attribute is unset, replaces the role**, which deletes it with its " +
				"permissions and takes it from the users who hold it. A server without workspaces shows `default` " +
				"and takes no other value."),
			attrDescription: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("Description of the role, 1 to %d characters. Leave the attribute "+
					"out for a role without one: an empty string is an error. Removing it from the configuration "+
					"empties the description on the server.", maxRoleDescriptionLength),
				Validators: []validator.String{stringvalidator.UTF8LengthBetween(1, maxRoleDescriptionLength)},
			},
		},
	}
}

func (r *roleResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan settles what only the server can tell: whether there are
// workspaces at all, and with them which workspace a role without one in
// its configuration belongs to.
//
// It also says what an apply would take away. The server deletes the
// permissions of a role with it, and takes it from the users who hold it,
// without a refusal and without a word. A replacement is a destroy: the
// plan of either names what is there, while there is still a choice.
//
// Whether the workspace of a new role exists is not asked here: it may be
// one that the same apply creates. The create asks.
func (r *roleResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	var state roleModel
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if req.Plan.Raw.IsNull() {
		r.warnOfWhatGoes(ctx, state, types.StringNull(), &resp.Diagnostics)
		return
	}
	var configured types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	planWorkspace(ctx, r.data, roleKind, capability.Roles, req, resp, configured, nil)
	if resp.Diagnostics.HasError() || req.State.Raw.IsNull() {
		return
	}
	var planned types.String
	resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, path.Root(attrWorkspace), &planned)...)
	if resp.Diagnostics.HasError() || planned.IsUnknown() || planned.IsNull() || planned.Equal(state.Workspace) {
		return
	}
	r.warnOfWhatGoes(ctx, state, planned, &resp.Diagnostics)
}

// warnOfWhatGoes says, in the plan of a destroy, which a replacement by
// another workspace is too, what the server will delete with the role. The
// destroy says it once more when it is done, for what is left then.
//
// It is a look and no condition. A server that cannot be asked, or whose
// answer the destroy will refuse to act on, is left to the destroy: its
// plan is also made for a resource whose server is gone. A question that
// fails is said in the warning, as the destroy says it.
//
// A plan that was made without a refresh may find the id with another role
// than the one of the state. The destroy deletes nothing of that role, and
// says so: what it holds is not what this plan deletes.
func (r *roleResource) warnOfWhatGoes(
	ctx context.Context, state roleModel, replacedIn types.String, diags *diag.Diagnostics,
) {
	if !r.data.configured() {
		return
	}
	info, err := r.data.client.Server(ctx)
	if err != nil || capability.Check(info, capability.Roles) != nil {
		return
	}
	// What the same configuration manages of this, Terraform destroys
	// before the role. The provider is not told what else is in a plan.
	managed := "What of this the same configuration manages, Terraform destroys before the role, each as a " +
		"resource of its own. Whatever is left then goes with the role, and the server does not say so."
	start := "This plan deletes " + roleText(state, info)
	end := ""
	if !replacedIn.IsNull() {
		start = fmt.Sprintf("Another workspace replaces %s, which deletes it", roleText(state, info))
		end = fmt.Sprintf(" The role that is created in the workspace %q has none of it.", replacedIn.ValueString())
		// A replacement destroys nothing before the role: the role_id of a
		// permission and of an assignment changes in place, so what refers
		// to this role is made on the new one by an update. The sentences
		// hold for both orders of a replacement. A CLI destroys the old role
		// first, and what refers to it went with it by the time of the
		// update. With create_before_destroy on the role it destroys the old
		// role last, after the updates moved what refers to it. The provider
		// is not told which of the two a plan is.
		managed = "A permission and an assignment of the same configuration that take their role_id from this " +
			"resource are updated in place to the new role: the permission is added to it, and the user is given " +
			"it. Whatever else the old role has goes with it, and the server does not say so."
	}
	held, err := lookAtRole(ctx, r.data.client, state.ID.ValueInt64())
	switch {
	case client.IsNotFound(err):
		// Deleted since it was read: there is nothing left to lose.
	case err != nil:
		diags.AddWarning(roleGoesSummary, fmt.Sprintf("%s, and with it its permissions and the assignments of the "+
			"users who hold it.%s What those are is not known, because the provider could not ask: %s\n\n%s",
			start, end, sentence(roleKind.explain(err, workspaceOfProvider)), managed))
	case state.anotherRole(held.role):
	case held.anything():
		diags.AddWarning(roleGoesSummary, fmt.Sprintf("%s, and with it %s.%s\n\n%s", start, held.text("holds", "hold"),
			end, managed))
	}
}

const roleGoesSummary = "The permissions of the role will be deleted with it, and its holders lose it"

// roleText names a role in a sentence, with its workspace where the server
// has more than one.
func roleText(state roleModel, info capability.ServerInfo) string {
	text := fmt.Sprintf("the role %q", state.Name.ValueString())
	if info.WorkspacesEnabled {
		text += fmt.Sprintf(" in the workspace %q", state.Workspace.ValueString())
	}
	return text
}

// roleHoldings is what the server deletes with a role: its permissions,
// and the assignments of the users who hold it.
type roleHoldings struct {
	role client.Role
	// holders is how many users hold the role. The server names them by
	// their ids and nothing else, so the provider counts them.
	holders int
	// holdersErr is why the provider does not know the holders.
	holdersErr error
}

// lookAtRole asks the server what a role holds: the role itself, which has
// its permissions, and who holds it. An error is that of the first
// question. A failure of the second, which the server answers to fewer
// users, leaves the holders open and is said in the text.
func lookAtRole(ctx context.Context, mlflow *client.Client, id int64) (roleHoldings, error) {
	role, err := mlflow.GetRole(ctx, id)
	if err != nil {
		return roleHoldings{}, err
	}
	held := roleHoldings{role: role}
	assignments, err := mlflow.ListRoleAssignments(ctx, id)
	held.holders, held.holdersErr = len(assignments), err
	return held, nil
}

// anything reports whether a delete of the role takes something along, or
// may.
func (h roleHoldings) anything() bool {
	return len(h.role.Permissions) > 0 || h.holders > 0 || h.holdersErr != nil
}

// text says what the role holds, for a sentence that ends after it. has and
// have are the verb of the holders, in the tense of the sentence.
func (h roleHoldings) text(has, have string) string {
	var parts []string
	if count := len(h.role.Permissions); count > 0 {
		named := make([]string, 0, min(count, mostPermissionsNamed))
		for _, permission := range h.role.Permissions[:min(count, mostPermissionsNamed)] {
			named = append(named, rolePermissionText(permission))
		}
		rest := ""
		if count > mostPermissionsNamed {
			rest = fmt.Sprintf(", and %d more", count-mostPermissionsNamed)
		}
		parts = append(parts, numbered(count, "permission")+" ("+strings.Join(named, ", ")+rest+")")
	}
	switch {
	case h.holdersErr != nil:
		parts = append(parts, "the assignments of whoever "+has+" it, which the provider could not ask for ("+
			strings.TrimSuffix(roleKind.explain(h.holdersErr, workspaceOfProvider), ".")+")")
	case h.holders == 1:
		parts = append(parts, "the assignment of the 1 user who "+has+" it")
	case h.holders > 1:
		parts = append(parts, fmt.Sprintf("the assignments of the %d users who %s it", h.holders, have))
	}
	return strings.Join(parts, ", and ")
}

// rolePermissionText says one permission of a role in a sentence.
func rolePermissionText(permission client.RolePermission) string {
	return permission.Permission + " on " + rolePermissionTarget(permission.ResourceType, permission.ResourcePattern)
}

// refusals is what a write must not send although the plan let it through:
// a value that no plan knew and that turned out to be one the validators
// refuse. The newest tested release would refuse most of them too, and the
// two older ones with the error of their database, or not at all.
func (m roleModel) refusals() diag.Diagnostics {
	var diags diag.Diagnostics
	if reason := invalidRoleName(m.Name.ValueString()); reason != "" {
		diags.AddAttributeError(path.Root(attrName), "Invalid role name",
			fmt.Sprintf("%s turned out to be a name that %s. Nothing was sent to the server.", attrName, reason))
	}
	if !m.Description.IsNull() {
		if length := utf8.RuneCountInString(m.Description.ValueString()); length < 1 || length > maxRoleDescriptionLength {
			diags.AddAttributeError(path.Root(attrDescription), "Invalid description",
				fmt.Sprintf("%s turned out to have %d characters, and a description has 1 to %d. Nothing was sent to "+
					"the server. Leave the attribute out, or make it null, for a role without a description.",
					attrDescription, length, maxRoleDescriptionLength))
		}
	}
	return diags
}

// roleFailure turns the error of a call about a role into the text of a
// diagnostic. The error of a database is said in the provider's own words:
// those of the database say nothing a reader can act on.
func roleFailure(what kind, err error, origin workspaceOrigin) string {
	if client.IsBadRequest(err) {
		return fmt.Sprintf("The database of the MLflow server refused to store the %s. A value of the %s is then what "+
			"the database does not take, for example because it is too long for its column.", what.noun, what.noun)
	}
	return what.explain(err, origin)
}

// roleState is the state for a role as the server returned it. The server
// keeps a description that was taken away as an empty text, which is none
// to the configuration.
func roleState(role client.Role) roleModel {
	return roleModel{
		ID:          types.Int64Value(role.ID),
		Name:        types.StringValue(role.Name),
		Workspace:   types.StringValue(role.Workspace),
		Description: textOrNull(role.Description),
	}
}

// roleNamed finds the role of a workspace that has a name, through the
// list: the server reads a role by its id and by nothing else.
func roleNamed(ctx context.Context, mlflow *client.Client, workspace, name string) (client.Role, bool, error) {
	roles, err := mlflow.ListRoles(ctx, workspace)
	if err != nil {
		return client.Role{}, false, err
	}
	index := slices.IndexFunc(roles, func(role client.Role) bool { return role.Name == name })
	if index < 0 {
		return client.Role{}, false, nil
	}
	return roles[index], true, nil
}

// roleHolder looks up the role of a workspace that has a name, for a create
// that leaves open what the server holds under it. The read is of the role
// that the list had.
func roleHolder(mlflow *client.Client, workspace, name string) holderLookup {
	var holder client.Role
	return holderLookup{
		find: func(ctx context.Context) (string, error) {
			role, found, err := roleNamed(ctx, mlflow, workspace, name)
			if err != nil || !found {
				return "", err
			}
			holder = role
			return strconv.FormatInt(role.ID, 10), nil
		},
		read: func(ctx context.Context, _ string) error {
			_, err := mlflow.GetRole(ctx, holder.ID)
			return err
		},
	}
}

// Create asks for the workspace before it sends the role. The server reads
// the workspace of a role from the request and not from the header, and a
// release before MLflow 3.18.0 stores a role for a workspace it does not
// have, where the role gives nothing to anybody. The plan does not ask: the
// workspace may be one that the same apply creates, and it is there by now.
//
// A refusal of the question does not stop the create. Every release answers
// a workspace it does not have as missing to every user, and MLflow 3.16.0
// refuses the question about one it has to everybody but an administrator:
// a user who manages the workspace could otherwise create no role there. The
// server holds the create itself to what that user may do in the workspace.
func (r *roleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan roleModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals()...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The client of the workspace is for the question whether the server
	// has it, and for the sentences about it. The calls about the role
	// itself carry no header.
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	workspace := workspaceOf(scoped, info)
	origin := namedOrProvider(configured, workspaceOfResource)
	settings := client.RoleSettings{
		Name: plan.Name.ValueString(), Workspace: workspace, Description: plan.Description.ValueString(),
	}
	const summary = "Cannot create the role"
	if info.WorkspacesEnabled {
		switch err := scoped.PingWorkspace(ctx); {
		case client.IsWorkspaceMissing(err):
			resp.Diagnostics.AddAttributeError(path.Root(attrWorkspace), "The workspace does not exist",
				fmt.Sprintf("The MLflow server at %s has no workspace %q, and a role is created in a workspace that "+
					"exists: an older release of MLflow would store the role all the same, where it gives nothing to "+
					"anybody. Nothing was created.\n\n%s", mlflow.TrackingURI(), workspace, roleKind.originText(origin)))
			return
		case client.IsPermissionDenied(err):
			// No answer about the workspace: the create is sent, and the
			// server says what it refuses.
		case err != nil:
			resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider asks the server for the workspace %q before "+
				"it creates a role in it, and that failed: %s\n\nNothing was created.",
				workspace, sentence(roleFailure(roleKind, err, origin))))
			return
		}
	}
	created, err := mlflow.CreateRole(ctx, settings)
	if err != nil {
		if conflict := nameConflict(ctx, scoped, info, roleKind, settings.Name, err, origin,
			roleHolder(mlflow, workspace, settings.Name)); conflict != nil {
			resp.Diagnostics.Append(conflict)
			return
		}
		resp.Diagnostics.AddError(summary, roleFailure(roleKind, err, origin))
		return
	}
	role, err := mlflow.GetRole(ctx, created.ID)
	if err != nil {
		// The role exists. Without it in the state the next apply would be
		// told that the name is taken.
		resp.Diagnostics.Append(resp.State.Set(ctx, roleState(created))...)
		resp.Diagnostics.AddError("The role was created and could not be read",
			fmt.Sprintf("The role %q was created with the id %d, and reading it back failed: %s\n\nIt is in the "+
				"Terraform state. %s", settings.Name, created.ID, roleFailure(roleKind, err, origin), taintedNote))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, roleState(role))...)
}

func (r *roleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state roleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()
	// Only an import leaves the name open: this is the read that completes
	// it.
	imported := state.Name.IsNull()
	origin := workspaceOfState
	if imported {
		origin = workspaceOfImportID
	}
	role, err := mlflow.GetRole(ctx, id)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the role itself, that it
		// does not exist. Nothing else is taken for that: a refusal is also
		// the answer for a role of a workspace the provider's user has no
		// role in.
		tflog.Info(ctx, "the role no longer exists and leaves the state", map[string]any{attrID: id})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the role", roleFailure(roleKind, err, origin))
		return
	}
	switch {
	case imported && role.Direct():
		resp.Diagnostics.AddError("The role is one of the server's own", serversOwnRole(role)+" Nothing was imported.")
		return
	case imported && isSet(state.Workspace) && state.Workspace.ValueString() != role.Workspace:
		resp.Diagnostics.AddError("The role is in another workspace",
			fmt.Sprintf("The import ID names the workspace %q, and the role with the id %d, %q, is in the workspace "+
				"%q. Nothing was imported. Import it as %s/%d, or by its id alone.",
				state.Workspace.ValueString(), id, role.Name, role.Workspace, role.Workspace, id))
		return
	case imported && !info.WorkspacesEnabled && role.Workspace != client.DefaultWorkspace:
		// Such a server stores any text as the workspace of a role, and
		// looks for the roles of a user in the default one alone. In the
		// state the role would show a workspace that no configuration for
		// this server can name.
		resp.Diagnostics.AddError("The role is for a workspace the server does not have",
			fmt.Sprintf("The role with the id %d, %q, was stored for the workspace %q, and the MLflow server at %s "+
				"runs without workspaces. Such a server keeps the roles it uses in the workspace %q: a role for another "+
				"one gives nothing to anybody there, and no configuration for this server can name its workspace. "+
				"Nothing was imported.", id, role.Name, role.Workspace, mlflow.TrackingURI(), client.DefaultWorkspace))
		return
	case imported:
	case state.anotherRole(role):
		resp.Diagnostics.AddWarning(anotherRoleSummary,
			state.anotherRoleText(role)+" The resource leaves the state, and the plan now shows a create.")
		resp.State.RemoveResource(ctx)
		return
	case state.Name.ValueString() != role.Name:
		// A rename by somebody, which the plan shows and an apply undoes.
		// The same answer is what a role looks like that took the id of the
		// role of the state in the same workspace: a role has no time of
		// creation, and nothing tells the two apart.
		resp.Diagnostics.AddWarning("The role has another name on the server",
			fmt.Sprintf("The Terraform state has the role with the id %d in the workspace %q as %q, and the server has "+
				"%q under that id. Somebody renamed the role, and an apply gives it the name of the configuration "+
				"again.\n\nA role is known by its id and its workspace alone. So this is also what it looks like when "+
				"somebody deleted the role and created another one in the same workspace, on a server whose database "+
				"gives the id of a deleted role to the next one, as SQLite does: an apply would then give that role "+
				"the name and the description of the configuration. If that is what happened, take this resource "+
				"out of the state with `terraform state rm <address>` before the next apply.",
				id, role.Workspace, state.Name.ValueString(), role.Name))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, roleState(role))...)
}

// anotherRoleSummary titles what is said of a role that has the id of the
// state and is not the role of the state.
const anotherRoleSummary = "The role is another one than the one in the state"

// anotherRole reports whether a role that the server has under the id of
// the state is not the role of the state. Nothing moves a role to another
// workspace, so a role that is in another one got the id after the role of
// the state was deleted, and so did a role of the server's own: see
// givenAgain. A role has no time of creation: any other role that took the
// id in the same workspace cannot be told from the role of the state.
func (m roleModel) anotherRole(role client.Role) bool {
	return role.Direct() || m.Workspace.ValueString() != role.Workspace
}

// anotherRoleText says what the server holds under the id of the state,
// and how it came to. What the operation does about it follows the text.
func (m roleModel) anotherRoleText(role client.Role) string {
	return fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q, and the Terraform state "+
		"has that id for the role %q in the workspace %q. %s",
		role.ID, role.Workspace, role.Name, m.Name.ValueString(), m.Workspace.ValueString(), givenAgain(role, ""))
}

// givenAgain says how a role that is not the role of a state came to have
// the id that the state has, which is the sentence that follows what the
// server holds under that id. tookAlong is what the delete of the role of
// the state did to the resource that is a part of it, and is empty for the
// role itself.
//
// Two things tell such a role for certain. One is its workspace, because
// nothing moves a role. The other is a name of the server's own: no state
// has a role in which the server keeps what one user holds directly, because
// the validator, the create and the import refuse one, and no role of a
// state becomes one, because the server refuses the prefix to every rename.
// The server makes such a role whenever a user creates something or is
// granted something, so it is the role that most often gets an id that
// SQLite gives out again.
func givenAgain(role client.Role, tookAlong string) string {
	if role.Direct() {
		return fmt.Sprintf("A name that starts with %s is that of a role of the server's own, in which MLflow keeps the "+
			"permissions that a single user holds directly, and nobody can rename a role into one: the role of the state "+
			"was deleted%s, and its id was given to a role that the server made afterwards, as a server does whose "+
			"database is SQLite.", client.DirectPermissionsPrefix, tookAlong)
	}
	return fmt.Sprintf("Nothing moves a role to another workspace: the role of the state was deleted%s, and its id was "+
		"given to another one, as a server does whose database is SQLite.", tookAlong)
}

// createAfterAnotherRole says what follows for a permission or an assignment
// that leaves the state because the role under its role_id is another one
// than the role it was for: the create that the plan shows, and for which
// role. With the id of a role of the server's own written out in the
// configuration, that create is one the apply refuses, as it refuses every
// permission and every assignment for such a role.
func createAfterAnotherRole(role client.Role) string {
	const leaves = " The resource leaves the state, and the plan shows a create: for the role of the configuration " +
		"where role_id takes the id of an mlflow_role"
	if role.Direct() {
		return leaves + ". Where the configuration has the number written out, the create is for the role that has the " +
			"id now, and the apply refuses it, because that role is one of the server's own."
	}
	return leaves + ", and for the role that has the id now where the configuration has the number written out."
}

// roleInList looks for a role by its id in the list of a workspace. The
// list has every role of its workspace, and nothing moves a role: one that
// the list of its workspace does not have does not exist.
func roleInList(ctx context.Context, mlflow *client.Client, workspace string, id int64) (client.Role, bool, error) {
	roles, err := mlflow.ListRoles(ctx, workspace)
	if err != nil {
		return client.Role{}, false, err
	}
	index := slices.IndexFunc(roles, func(role client.Role) bool { return role.ID == id })
	if index < 0 {
		return client.Role{}, false, nil
	}
	return roles[index], true, nil
}

// roleOrGone reads a role for a destroy, and reports whether the server
// says that it does not exist.
//
// The basic-auth app answers the read of a role that is gone with a
// refusal, to everybody but an administrator, in the words it has for a
// role the user may not read. A destroy by a user who manages the workspace
// would end there for good: the delete it sent itself, answered with
// MLflow's 503 after it was applied, is sent again and refused, and so is
// the read. The list of the workspace is shown to everybody with a role
// there, with the permissions of each role, and tells. Where the list is
// refused too, or the workspace is not known, the refusal of the read is
// the error.
//
// This is for a destroy alone. A Read takes no refusal for a role that is
// gone, and asks no list: see Read.
func roleOrGone(
	ctx context.Context, mlflow *client.Client, id int64, workspace types.String,
) (client.Role, bool, error) {
	role, err := mlflow.GetRole(ctx, id)
	switch {
	case err == nil:
		return role, false, nil
	case client.IsNotFound(err):
		return client.Role{}, true, nil
	case !client.IsPermissionDenied(err) || !isSet(workspace):
		return client.Role{}, false, err
	}
	listed, found, listErr := roleInList(ctx, mlflow, workspace.ValueString(), id)
	if listErr != nil {
		return client.Role{}, false, err
	}
	return listed, !found, nil
}

// serversOwnRole says why the provider keeps its hands off a role in which
// the server holds the permissions of one user. The server makes such a
// role when the user creates something or is granted something, looks for
// it by its name, and deletes it with the user.
func serversOwnRole(role client.Role) string {
	return fmt.Sprintf("The role %q with the id %d is one of the server's own: a name that starts with %s is that of "+
		"a role in which MLflow keeps the permissions that a single user holds directly. The server makes, finds and "+
		"deletes such a role itself, and nobody is given it, so it is not managed as a role.",
		role.Name, role.ID, client.DirectPermissionsPrefix)
}

// changeTo is the update that makes the role of the state the planned one:
// only what differs. A description that goes is sent as an empty text,
// which is all the server has for none.
func (m roleModel) changeTo(planned roleModel) (change client.RoleChange, changes bool) {
	if !planned.Name.Equal(m.Name) {
		name := planned.Name.ValueString()
		change.Name, changes = &name, true
	}
	if !planned.Description.Equal(m.Description) {
		description := planned.Description.ValueString()
		change.Description, changes = &description, true
	}
	return change, changes
}

func (r *roleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state roleModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals()...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()
	const (
		summary = "Cannot change the role"
		gone    = "\n\nThe role was removed on the server since the plan was made. Plan again: it will be planned to be " +
			"created."
	)
	// The update names the role by its id and nothing else. A plan that was
	// made without a refresh, or some time ago, may be about a role whose id
	// another one has by now: the role is read first, and one that is not
	// the role of the state is not renamed.
	switch current, err := mlflow.GetRole(ctx, id); {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError(summary, sentence(roleKind.explain(err, workspaceOfState))+gone)
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads a role before it changes it, and that failed: "+
			"%s\n\nNothing was changed.", sentence(roleFailure(roleKind, err, workspaceOfState))))
		return
	case state.anotherRole(current):
		resp.Diagnostics.AddError(anotherRoleSummary, state.anotherRoleText(current)+" Nothing was changed. Plan again: "+
			"the resource leaves the state, and the plan shows a create.")
		return
	}
	// The server refuses an update that names nothing, and applies all of
	// one or nothing: after an error the state stays what it was.
	if change, changes := state.changeTo(plan); changes {
		if err := mlflow.UpdateRole(ctx, id, change); err != nil {
			resp.Diagnostics.Append(roleUpdateFailure(ctx, mlflow, info, state, plan, err))
			return
		}
	}
	role, err := mlflow.GetRole(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("The role was changed and could not be read",
			roleFailure(roleKind, err, workspaceOfState))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, roleState(role))...)
}

// roleUpdateFailure turns the error of an update into a diagnostic. A name
// that is taken is said with its holder, found through the list of the
// workspace, and with the command that imports the holder.
func roleUpdateFailure(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, state, plan roleModel, cause error,
) diag.Diagnostic {
	const summary = "Cannot change the role"
	name, workspace := state.Name.ValueString(), state.Workspace.ValueString()
	switch {
	case client.IsAlreadyExists(cause):
		renamed := plan.Name.ValueString()
		holder, found, err := roleNamed(ctx, mlflow, workspace, renamed)
		switch {
		case err != nil:
			return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server refused to rename the role %q to %q "+
				"because the name is taken. The provider then looked for the holder of the name, and that failed: %s",
				name, renamed, roleFailure(roleKind, err, workspaceOfState)))
		case !found:
			return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that the name %q is taken, and "+
				"holds no role of that name when it is asked for it: the holder may have been removed in between. "+
				"Apply again.", renamed))
		}
		in := ""
		if info.WorkspacesEnabled {
			in = fmt.Sprintf(" in the workspace %q", workspace)
		}
		return diag.NewErrorDiagnostic("The name is in use", fmt.Sprintf("The role %q cannot be renamed to %q: that "+
			"name belongs to another role%s, with the id %d. Nothing was changed, and the Terraform state keeps the "+
			"old name. Choose another name. The provider does not take over a role it did not create: to manage that "+
			"one, import it under a resource of its own:\n\n  %s\n\n%s",
			name, renamed, in, holder.ID,
			roleKind.importCommand(importIDIn(info, workspace, strconv.FormatInt(holder.ID, 10))), importCommandNote))
	case client.IsNotFound(cause):
		return diag.NewErrorDiagnostic(summary, sentence(roleKind.explain(cause, workspaceOfState))+"\n\nThe role was "+
			"removed on the server while it was changed. Plan again: it will be planned to be created.")
	case client.IsAmbiguousWrite(cause):
		return diag.NewErrorDiagnostic("The change of the role was not confirmed",
			sentence(roleKind.explain(cause, workspaceOfState))+"\n\nThe Terraform state was not changed. Apply again: an "+
				"update sets values, so it does no harm when it arrives twice.")
	}
	return diag.NewErrorDiagnostic(summary, roleFailure(roleKind, cause, workspaceOfState))
}

// Delete removes the role. The server deletes with it its permissions and
// the assignments of its holders, and refuses nothing. In a configuration
// that manages those, Terraform has destroyed them before; of what is left
// the destroy says in a warning what went, asked before the delete, because
// the server no longer knows afterwards.
//
// There is no switch that a destroy of a role with holders waits for:
// permissions and assignments hold no data, and can be given again.
//
// The delete names the role by its id and nothing else, so the look is also
// what holds the role to the one of the state, and a look that fails sends
// nothing: the id may belong to another role by now. The one failure that
// the delete follows is a refusal of the basic-auth app. To a user who is no
// administrator that is the answer for a role that is gone and for one of a
// workspace the user does not manage, and the delete of either is refused in
// the same way: the server deletes nothing for that user that the look
// would have held back, and what its refusal leaves open is asked for.
func (r *roleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state roleModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueInt64()
	const summary = "Cannot delete the role"
	held, lookErr := lookAtRole(ctx, mlflow, id)
	switch {
	case client.IsNotFound(lookErr):
		// Somebody deleted the role first, which is what the destroy wanted,
		// and nothing can be said of what went with it.
		r.data.roleDeleted(id)
		return
	case lookErr != nil && !client.IsPermissionDenied(lookErr):
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads a role before it deletes it, and that failed: "+
			"%s\n\nNothing was deleted.", sentence(roleFailure(roleKind, lookErr, workspaceOfState))))
		return
	case lookErr == nil && state.anotherRole(held.role):
		// The id belongs to another role now, as the read says of such a
		// state: the role of the state is gone, and this one is not deleted.
		resp.Diagnostics.AddWarning("The role was gone already", state.anotherRoleText(held.role)+" Nothing was deleted.")
		return
	}
	err := mlflow.DeleteRole(ctx, id)
	switch {
	case err == nil:
	case client.IsNotFound(err):
		// Gone between the two requests, or by this delete when the client
		// sent it a second time after an answer that MLflow lost.
	case client.IsAmbiguousWrite(err), client.IsPermissionDenied(err):
		// Two answers do not say what became of the role: a write whose
		// answer was lost, and the refusal of the basic-auth app, which is
		// also its answer for a role that is gone. A read tells, or, where
		// the read is refused in the same words, the list of the workspace;
		// without either nothing is said of what the server holds.
		detail := roleFailure(roleKind, err, workspaceOfState)
		switch _, gone, readErr := roleOrGone(ctx, mlflow, id, state.Workspace); {
		case gone:
		case readErr != nil:
			resp.Diagnostics.AddError(summary, fmt.Sprintf("%s\n\nWhether the role is deleted is not known, because "+
				"reading it failed too: %s", sentence(detail), roleFailure(roleKind, readErr, workspaceOfState)))
			return
		default:
			resp.Diagnostics.AddError(summary, sentence(detail)+"\n\nThe role is still there.")
			return
		}
	default:
		resp.Diagnostics.AddError(summary, roleFailure(roleKind, err, workspaceOfState))
		return
	}
	// What a state from before says of the role under this id is about a
	// role that is gone, whatever gets the id next: see deletedRole.
	r.data.roleDeleted(id)
	const goneSummary = "The permissions of the role were deleted with it, and its holders lost it"
	switch {
	case lookErr != nil:
		resp.Diagnostics.AddWarning(goneSummary, fmt.Sprintf("%s is deleted, and with it its permissions and the "+
			"assignments of the users who held it. What those were is not known, because the provider could not ask "+
			"before the delete: %s",
			upperFirst(roleText(state, info)), sentence(roleKind.explain(lookErr, workspaceOfProvider))))
	case held.anything():
		resp.Diagnostics.AddWarning(goneSummary, fmt.Sprintf("%s is deleted, and with it %s.",
			upperFirst(roleText(state, info)), held.text("held", "held")))
	}
}

// upperFirst starts a sentence with a text that starts in lower case.
func upperFirst(text string) string {
	return strings.ToUpper(text[:1]) + text[1:]
}

// roleID is the id of a role as the server gives it out: a number.
var roleID = regexp.MustCompile(`^[1-9][0-9]*$`)

// ImportState takes the id of a role, or "<workspace>/<id>" on a server
// with workspaces. A name is not taken: it may be any text, digits alone
// included, so an id that could also be a name would mean two things. The
// read that follows holds a workspace in the id to the one the role is in.
func (r *roleResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 1, 2)
	if !ok || !roleID.MatchString(parts[len(parts)-1]) {
		resp.Diagnostics.AddError("Invalid import ID", invalidRoleImportID(req.ID))
		return
	}
	id, err := strconv.ParseInt(parts[len(parts)-1], 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", invalidRoleImportID(req.ID))
		return
	}
	if len(parts) == 2 &&
		!importWorkspace(ctx, r.data, roleKind, capability.Roles, req, resp, parts[0], parts[1]) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrID), id)...)
}

func invalidRoleImportID(id string) string {
	return fmt.Sprintf("Expected the id of the role, a number such as 5, or on a server with workspaces "+
		"<workspace>/<id>; got %q. A role cannot be imported by its name, which may be any text. The data source "+
		"mlflow_role finds the id of a role by its workspace and its name, and the server lists the roles of a "+
		"workspace with their ids at /api/3.0/mlflow/roles/list?workspace=<workspace>.", id)
}
