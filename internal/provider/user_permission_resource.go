package provider

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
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
	_ resource.ResourceWithConfigure      = (*userPermissionResource)(nil)
	_ resource.ResourceWithImportState    = (*userPermissionResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*userPermissionResource)(nil)
	_ resource.ResourceWithValidateConfig = (*userPermissionResource)(nil)
)

type userPermissionResource struct {
	data *providerData
}

func newUserPermissionResource() resource.Resource {
	return &userPermissionResource{}
}

// userPermissionModel is the state of one permission that a single user
// holds directly. The server keeps it as a permission of a role of its own,
// named after the id of the user, one such role in each workspace: the
// workspace is that of the role, and the id that of the permission in it.
// The id of the user is the one in the name of that role, which is all that
// tells the account from another one of the same name.
type userPermissionModel struct {
	ID              types.Int64  `tfsdk:"id"`
	Username        types.String `tfsdk:"username"`
	UserID          types.Int64  `tfsdk:"user_id"`
	Workspace       types.String `tfsdk:"workspace"`
	ResourceType    types.String `tfsdk:"resource_type"`
	ResourcePattern types.String `tfsdk:"resource_pattern"`
	Permission      types.String `tfsdk:"permission"`
}

// userResourceTypes are the types a single user can be granted a
// permission for: those of a role but the workspace, which the server keeps
// for roles.
func userResourceTypes() []datedName {
	return slices.DeleteFunc(slices.Clone(roleResourceTypes), func(one datedName) bool {
		return one.name == resourceTypeWorkspace
	})
}

func (r *userPermissionResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_user_permission"
}

func (r *userPermissionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	everywhere := capability.ServerInfo{}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One permission that a single user of MLflow's basic-auth app holds directly, and not " +
			"through a role: what the user may do with the objects of one type in a workspace, with all of them or " +
			"with one. A user holds one such permission at most for a type and a pattern in a workspace, and whoever " +
			"creates an object holds one for it from then on.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the permission. It is not what `terraform import` " +
					"takes: that is the user, the type and the pattern.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			attrUsername: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the user who holds the permission, 1 to %d characters: the "+
					"`username` of an `mlflow_user`. The server compares a name exactly. **A change replaces the "+
					"permission.**", maxUsernameLength),
				Validators:    usernameValidators(),
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrUserID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the user, which is the `id` of the `mlflow_user`. The " +
					"server names the role in which it keeps the permission after it, and it is how the provider " +
					"recognises the account: a user that somebody deleted and created again under the same name is " +
					"another account, which holds none of the permissions of the one before.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			attrWorkspace: workspaceAttribute("Workspace the permission is in, on a server that runs with " +
				"workspaces: it has to be the workspace of the objects it is for, because the server takes a " +
				"permission in any workspace and it gives the user nothing in another one. Unset, it is the workspace " +
				"of the provider configuration, or the server's `default` workspace. **A change of this attribute, or " +
				"of the provider's workspace while this attribute is unset, replaces the permission.** A server " +
				"without workspaces shows `default` and takes no other value."),
			attrResourceType: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Type of the objects the permission is for, in lower case as the "+
					"server spells it. The tested MLflow releases have %s; a newer server may have more. Of these, "+
					"%s. A `%s` is not among them: the server keeps the permission for a workspace in a role. **A "+
					"change replaces the permission.**",
					codeList(releasedOn(everywhere, userResourceTypes())), laterNames(userResourceTypes()),
					resourceTypeWorkspace),
				Validators:    []validator.String{lowerCaseName{example: resourceTypeRegisteredModel}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrResourcePattern: schema.StringAttribute{
				Required: true,
				MarkdownDescription: patternForms("permission") + ". The server calls this value `resource_id` " +
					"where it is asked to grant a permission, and `resource_pattern` where it lists what it stored. " +
					"**A change replaces the permission.**",
				Validators: []validator.String{
					notBlank{}, stringvalidator.UTF8LengthAtMost(maxResourcePatternLength),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrPermission: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("What the user may do, in upper case as the server spells it. The "+
					"tested MLflow releases have %s; a newer server may have more. Of these, %s. It changes in place.",
					codeList(releasedOn(everywhere, rolePermissions)), laterNames(rolePermissions)),
				Validators: []validator.String{choiceName{example: permissionRead}},
			},
		},
	}
}

func (r *userPermissionResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// broken returns what is wrong with a permission of a single user that
// every tested release refuses, or that it would store as something else or
// for nothing. The forms of a pattern are those of a permission of a role,
// which is what the server keeps this one as. Two things are its own: the
// word for no permission, and the type of a workspace, which the server
// refuses for a single user in every request.
func (m userPermissionModel) broken() []rule {
	var rules []rule
	if isSet(m.Permission) && m.Permission.ValueString() == noPermissions {
		rules = append(rules, rule{attrPermission, "No permission is not a permission of a user", fmt.Sprintf(
			"%s is a word MLflow knows and stores for nobody: a user who has no permission for an object has none "+
				"for it. Take the permission away instead, or on MLflow %s or newer use DENY, which takes away what a "+
				"role gives.", noPermissions, denySince())})
	}
	if isSet(m.ResourceType) && m.ResourceType.ValueString() == resourceTypeWorkspace {
		return append(rules, rule{attrResourceType, "A workspace is not granted to a single user", fmt.Sprintf(
			"MLflow keeps the permission for a workspace in a role, and refuses one for a single user. Give the user a "+
				"role that has it: an mlflow_role with an mlflow_role_permission whose %s is %q, and an "+
				"mlflow_role_assignment of that role to the user.", attrResourceType, resourceTypeWorkspace)})
	}
	return append(rules, brokenTarget(m.ResourceType, m.ResourcePattern, m.Permission)...)
}

// ValidateConfig refuses what no server takes as it is written, before a
// server is asked.
func (r *userPermissionResource) ValidateConfig(
	ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse,
) {
	var config userPermissionModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, broken := range config.broken() {
		resp.Diagnostics.AddAttributeError(path.Root(broken.attribute), broken.summary, broken.detail)
	}
}

// refusals is what a write must not send although the plan let it through:
// values that no plan knew and that turned out to break a rule.
func (m userPermissionModel) refusals() diag.Diagnostics {
	diags := userModel{Username: m.Username}.refusals()
	for _, broken := range m.broken() {
		diags.AddAttributeError(path.Root(broken.attribute), broken.summary,
			broken.detail+" Nothing was sent to the server.")
	}
	return diags
}

// choices are the two values of a permission that MLflow takes from a
// list, each with what the release of the server has: see the choices of a
// permission of a role.
func (m userPermissionModel) choices(info capability.ServerInfo) []choice {
	return []choice{
		{
			attribute: path.Root(attrResourceType), what: "resource type", value: m.ResourceType,
			known: releasedOn(info, userResourceTypes()),
		},
		{
			attribute: path.Root(attrPermission), what: "permission", value: m.Permission,
			known: releasedOn(info, rolePermissions),
		},
	}
}

// ModifyPlan settles the workspace of the permission, and says in the plan
// what the release of the server does not have: a type or a permission that
// came with a later one. The server would refuse either in the middle of an
// apply.
func (r *userPermissionResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var configured types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	planWorkspace(ctx, r.data, userPermissionKind, capability.Roles, req, resp, configured,
		func(_ *client.Client, info capability.ServerInfo) {
			var planned userPermissionModel
			resp.Diagnostics.Append(req.Plan.Get(ctx, &planned)...)
			if !resp.Diagnostics.HasError() {
				planChoices(info, resp, planned.choices(info)...)
			}
		})
}

// userPermissionFailure adds, to an error of the server about a permission
// of a single user, what a reader needs to know to act on it. Who may grant
// one and who may read one are two things under the basic-auth app, and its
// refusal is also its answer for a user that does not exist.
func userPermissionFailure(err error, origin workspaceOrigin) string {
	if hidden, is := errors.AsType[notShownError](err); is {
		return hidden.explain(origin)
	}
	if !client.IsPermissionDenied(err) {
		return roleFailure(userPermissionKind, err, origin)
	}
	text := sentence(err.Error()) + "\n\nThe server refuses this to the provider's user. MLflow's basic-auth app lets " +
		"an administrator grant every permission and read those of every user. A user who holds MANAGE on a workspace " +
		"through a role grants there for the objects that exist, changes and revokes what was granted, and reads the " +
		"permissions of a user who holds something in that workspace. A user who holds MANAGE on a single object " +
		"grants and revokes for that object and reads the permissions of nobody else, so it cannot manage this " +
		"resource. The app answers in the same words for a user that does not exist."
	if origin == workspaceOfState {
		text += " Where the refusal is for a user that is gone, the provider learns that from the roles of the " +
			"workspace, which the app shows to everybody with a role there. While the provider's user has no role in " +
			"the workspace of this permission, the plans of this resource keep failing with this refusal: give it one, " +
			"or take the resource out of the state with `terraform state rm <address>`."
	}
	return text
}

// rolesShown reports whether an answer to the question for the roles of a
// user has all that the user holds in a workspace. The basic-auth app
// shows an administrator, and the user itself, every role. To everybody
// else it shows the roles of the workspaces that the asker manages and
// leaves out the others without a word: an answer that has a role of the
// workspace has all of them, and one that has none says nothing of that
// workspace, neither that the user holds nothing there nor that the asker
// may not see it.
func rolesShown(info capability.ServerInfo, username, workspace string, roles []client.Role) bool {
	return info.IsAdmin || info.CurrentUser == username ||
		slices.ContainsFunc(roles, func(role client.Role) bool { return role.Workspace == workspace })
}

// notShownError is the error for a permission of which the server tells
// the provider's user nothing: the roles of its user were answered without
// one of its workspace, and the roles of the workspace did not tell
// either. It is no refusal and no object that is gone, and is taken for
// neither.
type notShownError struct {
	username, workspace string
	// asked is what became of the question for the roles of the workspace;
	// empty where the question could not be asked, for want of the id of the
	// user.
	asked string
}

// Error says what the answer was and why it decides nothing, in the
// sentences of a diagnostic.
func (e notShownError) Error() string {
	text := fmt.Sprintf("The server answered the provider's user with the roles of the user %q, and with none in the "+
		"workspace %q. That is its answer for a user who holds nothing there, and also for a workspace that the "+
		"provider's user does not manage: to a user who is no administrator MLflow's basic-auth app shows what another "+
		"user holds in the workspaces where the asker holds MANAGE through a role, and leaves out the rest without a "+
		"word. So the answer does not say whether the user holds the permission.", e.username, e.workspace)
	if e.asked != "" {
		text += " The provider then asked for the roles of that workspace, which the app shows to everybody with a " +
			"role there, and that failed: " + sentence(e.asked)
	}
	return text
}

// explain adds what is left to do about a resource that is in the state.
func (e notShownError) explain(origin workspaceOrigin) string {
	if origin != workspaceOfState {
		return e.Error()
	}
	return e.Error() + "\n\nGive the provider's user a role that holds MANAGE on the workspace again, or take the " +
		"resource out of the state with `terraform state rm <address>`."
}

// cannotRead reports whether an error says that the provider's user is not
// shown what a user holds: a refusal, or an answer that leaves it out.
func cannotRead(err error) bool {
	_, hidden := errors.AsType[notShownError](err)
	return hidden || client.IsPermissionDenied(err)
}

// permissionFor finds the permission of a role for a type and a pattern,
// of which a role has one at most.
func permissionFor(role client.Role, resourceType, pattern string) (client.RolePermission, bool) {
	index := slices.IndexFunc(role.Permissions, func(permission client.RolePermission) bool {
		return permission.ResourceType == resourceType && permission.ResourcePattern == pattern
	})
	if index < 0 {
		return client.RolePermission{}, false
	}
	return role.Permissions[index], true
}

// directPermission finds, among the roles of a user, the permission that
// the user holds directly in a workspace for a type and a pattern: one of a
// role of the server's own, and never one that a role gives which the user
// was assigned. A user has one such permission at most for a type and a
// pattern in a workspace.
//
// The server gives every role to whoever it is asked to, the role of
// another user's own permissions included. So where the account is known,
// the role that is named after it comes first, and the permission of
// another such role is found only when that one has none.
func directPermission(
	roles []client.Role, workspace, resourceType, pattern string, account types.Int64,
) (found client.RolePermission, in client.Role, holds bool) {
	keeping := directRolesWith(roles, workspace, resourceType, pattern)
	if len(keeping) == 0 {
		return client.RolePermission{}, client.Role{}, false
	}
	in = keeping[0]
	for _, role := range keeping {
		if owner, named := role.DirectUser(); named && isKnown(account) && owner == account.ValueInt64() {
			in = role
			break
		}
	}
	found, _ = permissionFor(in, resourceType, pattern)
	return found, in, true
}

// directRolesWith returns the roles of the server's own, among the roles of
// a user, that have a permission for a type and a pattern in a workspace,
// in the order of the server. More than one is a user who was given the
// role of another user's own permissions.
func directRolesWith(roles []client.Role, workspace, resourceType, pattern string) []client.Role {
	var keeping []client.Role
	for _, role := range roles {
		if !role.Direct() || role.Workspace != workspace {
			continue
		}
		if _, has := permissionFor(role, resourceType, pattern); has {
			keeping = append(keeping, role)
		}
	}
	return keeping
}

// isKnown reports whether a number of a state or a plan has a value.
func isKnown(number types.Int64) bool {
	return !number.IsNull() && !number.IsUnknown()
}

// held finds the permission of the model among the roles of its user.
func (m userPermissionModel) held(roles []client.Role, workspace string) (client.RolePermission, client.Role, bool) {
	return directPermission(roles, workspace, m.ResourceType.ValueString(), m.ResourcePattern.ValueString(), m.UserID)
}

// lookFor asks the server for the permission of the model: among the roles
// of its user, which is the one way to read it with its id.
//
// Where that answer leaves out the workspace of the permission (see
// rolesShown), the roles of the workspace are asked for, which the app
// shows to everybody with a role there, each with its permissions: the one
// that is named after the id of the user has the permission, or the user
// does not hold it. Without that id, which a state has from its first read
// on, and where the roles of the workspace are refused, nothing says what
// the user holds, and the error says that: it is never taken for a
// permission that is gone.
//
// A refusal of the first question is asked about in the same way. To a
// user who is not an administrator it is the app's answer for a user that
// does not exist, which is what an administrator leaves of a user it
// deleted, with every permission the user held. The roles of the workspace
// say what the refusal does not: without a role that is named after the id
// of the user, or without the permission in it, the permission is gone,
// because the server keeps it nowhere else. Where they have it, the refusal
// stands: it does not tell whose account the name is by now, and a role
// named after an id may be that of another user to whom a database gave the
// id again.
func (m userPermissionModel) lookFor(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, workspace string,
) (client.RolePermission, client.Role, bool, error) {
	roles, refusal := mlflow.ListUserRoles(ctx, m.Username.ValueString())
	return m.lookAmong(ctx, mlflow, info, workspace, roles, refusal)
}

// lookAmong is lookFor with the answer to its first question handed in: the
// roles of the user, or the error that the server answered with. A caller
// that reads the roles itself has them for a question of its own.
func (m userPermissionModel) lookAmong(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, workspace string,
	roles []client.Role, refusal error,
) (client.RolePermission, client.Role, bool, error) {
	username := m.Username.ValueString()
	hidden := notShownError{username: username, workspace: workspace}
	switch {
	case client.IsPermissionDenied(refusal) && isKnown(m.UserID):
	case refusal != nil:
		return client.RolePermission{}, client.Role{}, false, refusal
	default:
		permission, role, found := m.held(roles, workspace)
		if found || rolesShown(info, username, workspace, roles) {
			return permission, role, found, nil
		}
		if !isKnown(m.UserID) {
			return client.RolePermission{}, client.Role{}, false, hidden
		}
	}
	inWorkspace, err := mlflow.ListRoles(ctx, workspace)
	switch {
	case err != nil && refusal != nil:
		return client.RolePermission{}, client.Role{}, false, refusal
	case err != nil:
		hidden.asked = err.Error()
		return client.RolePermission{}, client.Role{}, false, hidden
	}
	own := slices.IndexFunc(inWorkspace, func(role client.Role) bool {
		owner, named := role.DirectUser()
		return named && owner == m.UserID.ValueInt64() && role.Workspace == workspace
	})
	if own < 0 {
		return client.RolePermission{}, client.Role{}, false, nil
	}
	permission, found := permissionFor(inWorkspace[own], m.ResourceType.ValueString(), m.ResourcePattern.ValueString())
	if found && refusal != nil {
		return client.RolePermission{}, client.Role{}, false, refusal
	}
	return permission, inWorkspace[own], found, nil
}

// anotherAccount reports whether the role in which a permission was found
// is named after another user than the one the state has: the user of the
// name is then not the account that was granted the permission of the
// state.
func (m userPermissionModel) anotherAccount(role client.Role) bool {
	owner, named := role.DirectUser()
	return named && isKnown(m.UserID) && owner != m.UserID.ValueInt64()
}

// anotherAccountPermissionSummary titles what is said of a user that has
// the name of the state under another id. It is not the title that the
// other resources have for such a user: Terraform shows one warning of a
// title in full, and each of these has a command of its own in it.
const anotherAccountPermissionSummary = "The user of the permission is another account than the one in the state"

// anotherAccountText says where the permission of such a user was found,
// and how it came to be there. What the operation does about it follows
// the text.
func (m userPermissionModel) anotherAccountText(role client.Role, target string) string {
	return fmt.Sprintf("The user %q holds a permission for %s in the role %q, which the server names after the id of "+
		"the user whose permissions it keeps there, and the Terraform state has the id %d for the user: somebody "+
		"deleted the user and created it again under the same name, which took the permission of the state away, and "+
		"the new account was granted one for the same type and pattern.",
		m.Username.ValueString(), target, role.Name, m.UserID.ValueInt64())
}

// anothersOwnSummary titles the error for an import of a permission that
// is kept for another user.
const anothersOwnSummary = "The permission is the one of another user"

// anothersOwn is the error for an import of a permission that the user of
// the import ID holds in the role of another user's own permissions, and in
// none of its own. The server gives every role to whoever it is asked to,
// such a role included. Imported for this user, the state would have the id
// of the other one, an update would change what that one holds, and the
// resource of that user would manage the same permission.
func (m userPermissionModel) anothersOwn(role client.Role, target string) string {
	username := m.Username.ValueString()
	owner, _ := role.DirectUser()
	return fmt.Sprintf("The user %q has the id %d, and holds a permission for %s in the role %q alone. The server names "+
		"such a role after the id of the user whose permissions it keeps there, so this permission is the one of the "+
		"user with the id %d: the user %q holds it because somebody gave it that role, which the server does when it "+
		"is asked to. Nothing was imported.\n\nTo manage the permission, import it for the user it is kept for. To "+
		"take it from the user %q, take the role with the id %d away from that user on the server, with DELETE "+
		"/api/3.0/mlflow/roles/unassign: no resource of this provider gives a role of the server's own to a user, and "+
		"none takes one away. A permission of its own for the user %q is one that this resource creates, and there is "+
		"nothing to import for it.",
		username, m.UserID.ValueInt64(), target, role.Name, owner, username, username, role.ID, username)
}

// heldTwiceSummary titles the error for a create by a user who cannot tell
// the permission it granted from the one of another user.
const heldTwiceSummary = "The provider's user cannot tell which permission is the user's own"

// heldTwice says what a user who manages a workspace is shown after a grant
// for a user who also holds the role of another user's own permissions,
// with a permission for the same type and pattern in it: two roles of the
// server's own, and nothing that says which of them is named after this
// user. What the operation did about it follows the text.
func (m userPermissionModel) heldTwice(keeping []client.Role, target string) string {
	names := make([]string, len(keeping))
	for i, role := range keeping {
		names[i] = fmt.Sprintf("%q", role.Name)
	}
	return fmt.Sprintf("The user %q was granted %s on %s, and holds a permission for it in %d roles of the server's "+
		"own now: %s. The server names such a role after the id of the user whose permissions it keeps there, and "+
		"gives it to whoever it is asked to. So one of these roles is the one of the user %q, with the permission "+
		"that was just granted, and every other one is the role of another user, which somebody gave to this one. "+
		"Only the id of the user tells them apart, and the server tells the id of a user to an administrator alone.",
		m.Username.ValueString(), m.Permission.ValueString(), target, len(keeping), strings.Join(names, ", "),
		m.Username.ValueString())
}

// userPermissionState is the state for a permission as the server returned
// it, in the workspace that the server names for the role it keeps it in,
// and for the user whose id the name of that role has.
func userPermissionState(username string, permission client.RolePermission, role client.Role) userPermissionModel {
	account := types.Int64Null()
	if owner, named := role.DirectUser(); named {
		account = types.Int64Value(owner)
	}
	return userPermissionModel{
		ID:              types.Int64Value(int64(permission.ID)),
		Username:        types.StringValue(username),
		UserID:          account,
		Workspace:       types.StringValue(role.Workspace),
		ResourceType:    types.StringValue(permission.ResourceType),
		ResourcePattern: types.StringValue(permission.ResourcePattern),
		Permission:      types.StringValue(permission.Permission),
	}
}

// asSent is the state for a permission that the server confirmed and that
// could not be read back: what was sent, in the workspace it was sent to.
// The answer to a grant is empty, so the id of the permission and that of
// the user stay open until a read.
func (m userPermissionModel) asSent(workspace string) userPermissionModel {
	m.ID = types.Int64Null()
	m.UserID = types.Int64Null()
	m.Workspace = types.StringValue(workspace)
	return m
}

// target names what the permission is for, in a sentence, with its
// workspace where the server has more than one.
func (m userPermissionModel) target(info capability.ServerInfo, workspace string) string {
	text := rolePermissionTarget(m.ResourceType.ValueString(), m.ResourcePattern.ValueString())
	if info.WorkspacesEnabled {
		text += fmt.Sprintf(" in the workspace %q", workspace)
	}
	return text
}

// The two characters of a name that an import ID writes in another way,
// and how.
const (
	escapedSlash   = "%2F"
	escapedPercent = "%25"
)

// escapedName writes the name of a user as a part of an import ID, where a
// slash ends a part: a slash as %2F, and a percent sign as %25 so that the
// name can be read back.
func escapedName(name string) string {
	return strings.ReplaceAll(strings.ReplaceAll(name, "%", escapedPercent), "/", escapedSlash)
}

// unescapedName reads the name of a user from a part of an import ID. A
// percent sign that starts neither of the two sequences is refused: read as
// itself it would be a name that escapedName writes in another way, and one
// name would have two spellings.
func unescapedName(part string) (string, bool) {
	var name strings.Builder
	for len(part) > 0 {
		switch {
		case strings.HasPrefix(part, escapedSlash):
			name.WriteByte('/')
			part = part[len(escapedSlash):]
		case strings.HasPrefix(part, escapedPercent):
			name.WriteByte('%')
			part = part[len(escapedPercent):]
		case part[0] == '%':
			return "", false
		default:
			name.WriteByte(part[0])
			part = part[1:]
		}
	}
	return name.String(), true
}

// importID is what `terraform import` takes for the permission. The
// workspace is in front on a server that has workspaces, so that the
// command works whatever workspace the provider is configured for, and for
// a pattern with a slash in it on every server: an ID of more than three
// parts starts with a workspace.
func (m userPermissionModel) importID(info capability.ServerInfo, workspace string) string {
	pattern := m.ResourcePattern.ValueString()
	id := escapedName(m.Username.ValueString()) + "/" + m.ResourceType.ValueString() + "/" + pattern
	if info.WorkspacesEnabled || strings.Contains(pattern, "/") {
		return workspace + "/" + id
	}
	return id
}

// noSuchUser is the error for a username the server has no user for.
func noSuchUser(username string) string {
	return fmt.Sprintf("The server has no user named %q, which is what %s names. Nothing was created.",
		username, attrUsername)
}

// Create grants the permission and reads it back among the roles of the
// user. A user who may grant and may not read, which is one who manages a
// single object and not its workspace, cannot manage the resource: the
// provider takes the permission back and says so, and the server is as it
// was.
//
// There is no look for the permission before the grant. The server does
// not show a user who is not an administrator the roles of a user who holds
// nothing in a workspace that user manages, which is every user before its
// first permission there.
//
// An answer that leaves out the workspace of the permission is no better
// than a refusal: the roles of a user who was just granted something in a
// workspace are shown to whoever manages it.
//
// The permission that was granted is the one of the role that the server
// names after the id of the user. A user may hold a second such role, the
// one of another user's own permissions, which the server gives to whoever
// it is asked to, and that one may have a permission for the same type and
// pattern. So an administrator reads the user first, for its id, and the
// state is the permission of the role of that id. The server tells the id
// of a user to nobody else: a user who manages the workspace reads back by
// the roles, and where two of them have the permission it cannot tell which
// one it granted, takes the permission back and says so (heldTwice).
func (r *userPermissionResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan userPermissionModel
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
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	workspace := workspaceOf(scoped, info)
	origin := namedOrProvider(configured, workspaceOfResource)
	username := plan.Username.ValueString()
	resourceType, pattern := plan.ResourceType.ValueString(), plan.ResourcePattern.ValueString()
	if info.IsAdmin {
		user, err := mlflow.GetUser(ctx, username)
		switch {
		case client.IsNotFound(err):
			resp.Diagnostics.AddAttributeError(path.Root(attrUsername), "The user does not exist", noSuchUser(username))
			return
		case err != nil:
			resp.Diagnostics.AddError("Cannot create the user permission", fmt.Sprintf("The provider reads a user "+
				"before it grants it a permission, for the id that says which permission is the user's own, and that "+
				"failed: %s\n\nNothing was created.", sentence(userFailure(err))))
			return
		}
		plan.UserID = types.Int64Value(int64(user.ID))
	}
	err := scoped.GrantUserPermission(ctx, username, resourceType, pattern, plan.Permission.ValueString())
	if err != nil {
		resp.Diagnostics.Append(grantFailure(ctx, mlflow, info, plan, workspace, origin, err))
		return
	}
	// takeBack revokes what was granted and says why, in an error. The
	// revoke names the user, and the server looks for the permission in the
	// role of that user's own, so it removes what the grant stored and
	// nothing else.
	takeBack := func(summary, keptSummary, detail, reason, wayOn string) {
		undo := scoped.RevokeUserPermission(ctx, username, resourceType, pattern)
		if undo != nil && !client.IsNotFound(undo) {
			// The permission exists, and the next apply would be told so.
			resp.Diagnostics.Append(resp.State.Set(ctx, plan.asSent(workspace))...)
			resp.Diagnostics.AddError(keptSummary, fmt.Sprintf("%s\n\n%s, and taking the permission back failed too: "+
				"%s\n\nIt is in the Terraform state. %s%s", detail, reason, sentence(userPermissionFailure(undo, origin)),
				taintedNote, wayOn))
			return
		}
		resp.Diagnostics.AddError(summary, fmt.Sprintf("%s\n\n%s, so it took the permission back: the user holds what "+
			"it held before.%s", detail, reason, wayOn))
	}
	roles, refusal := mlflow.ListUserRoles(ctx, username)
	stored, role, found, err := plan.lookAmong(ctx, mlflow, info, workspace, roles, refusal)
	// A permission in a role that is named after another user is none that
	// the grant stored.
	found = found && !plan.anotherAccount(role)
	keeping := directRolesWith(roles, workspace, resourceType, pattern)
	switch {
	case cannotRead(err):
		takeBack("The provider's user cannot manage this permission", "The user permission was created and cannot be read",
			fmt.Sprintf("The user %q was granted %s on %s, and the server does not show the provider's user what that "+
				"user holds: %s", username, plan.Permission.ValueString(), plan.target(info, workspace),
				sentence(userPermissionFailure(err, origin))),
			"The provider cannot manage what it cannot read", "")
	case found && !isKnown(plan.UserID) && len(keeping) > 1:
		takeBack(heldTwiceSummary, "The user permission was created and cannot be told from that of another user",
			plan.heldTwice(keeping, plan.target(info, workspace)), "The provider manages no permission on a guess",
			fmt.Sprintf("\n\nTake the role of the other user away from the user %q on the server, with DELETE "+
				"/api/3.0/mlflow/roles/unassign, and apply again. Or apply as an administrator, who reads the user for "+
				"its id and creates the permission beside what that role gives.", username))
	case err != nil:
		// The permission exists. Without it in the state the next apply
		// would be told that the user holds one already.
		resp.Diagnostics.Append(resp.State.Set(ctx, plan.asSent(workspace))...)
		resp.Diagnostics.AddError("The user permission was created and could not be read",
			fmt.Sprintf("The user %q was granted %s on %s, and reading it back failed: %s\n\nIt is in the Terraform "+
				"state. %s", username, plan.Permission.ValueString(), plan.target(info, workspace),
				userPermissionFailure(err, origin), taintedNote))
	case !found:
		resp.Diagnostics.AddError("Cannot create the user permission", fmt.Sprintf("The user %q was granted %s on %s, "+
			"and does not hold that permission when its permissions are read: it was revoked in between, or the server "+
			"stored the pattern in another form than %q. Nothing is in the Terraform state.",
			username, plan.Permission.ValueString(), plan.target(info, workspace), pattern))
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, userPermissionState(username, stored, role))...)
	}
}

// grantFailure turns the error of a grant into a diagnostic. Three answers
// leave open what the user holds for the type and the pattern: a permission
// is there already, the answer was lost, or the database refused something.
// For each the roles of the user are read before anything is said, nothing
// the server said is repeated where it has the words of a database in it,
// and nothing is taken over: the provider cannot tell a permission that its
// own request made from one that was there before, and the server gives one
// to whoever creates an object.
func grantFailure(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, plan userPermissionModel,
	workspace string, origin workspaceOrigin, cause error,
) diag.Diagnostic {
	const summary = "Cannot create the user permission"
	username, target := plan.Username.ValueString(), plan.target(info, workspace)
	taken, ambiguous, refused := client.IsAlreadyExists(cause), client.IsAmbiguousWrite(cause), client.IsBadRequest(cause)
	switch {
	case client.IsNotFound(cause):
		return diag.NewAttributeErrorDiagnostic(path.Root(attrUsername), "The user does not exist", noSuchUser(username))
	case client.IsInvalidParameter(cause):
		// MLflow's own sentence, which lists what the release takes.
		detail := userPermissionKind.explain(cause, origin)
		if strange := strangeChoices(plan.choices(info)...); strange != "" {
			detail = sentence(detail) + "\n\n" + strange
		}
		return diag.NewErrorDiagnostic(summary, detail)
	case !taken && !ambiguous && !refused:
		return diag.NewErrorDiagnostic(summary, userPermissionFailure(cause, origin))
	}
	said := sentence(userPermissionFailure(cause, origin))
	if refused {
		// Without the words of the database.
		said = "The database of the MLflow server refused to store the permission."
	}
	command := userPermissionKind.importCommand(shellWord(plan.importID(info, workspace))) + "\n\n" + importCommandNote
	existing, in, found, err := plan.lookFor(ctx, mlflow, info, workspace)
	// What the user holds in the role of another user is not what the
	// server answered about, and is nothing to import for this one.
	found = found && !plan.anotherAccount(in)
	switch {
	case client.IsNotFound(err):
		return diag.NewAttributeErrorDiagnostic(path.Root(attrUsername), "The user does not exist", noSuchUser(username))
	case err != nil && taken:
		return diag.NewErrorDiagnostic("The user permission already exists", fmt.Sprintf("The server answered that the "+
			"user %q already holds a permission for %s. The provider then asked for the permissions of the user, to say "+
			"what that one lets, and that failed: %s\n\nThe provider does not take over a permission it did not create. "+
			"To manage that one, import it:\n\n  %s",
			username, target, sentence(userPermissionFailure(err, origin)), command))
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then asked for the permissions of the "+
			"user %q, to see whether the request was applied, and that failed too: %s\n\nIf the user holds a permission "+
			"for %s now, import it before the next apply, or revoke it on the server:\n\n  %s",
			said, username, sentence(userPermissionFailure(err, origin)), target, command))
	case !found && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that the user %q already holds a "+
			"permission for %s, and the user holds none when its permissions are read: it may have been revoked in "+
			"between. Apply again.", username, target))
	case !found && refused:
		return diag.NewErrorDiagnostic(summary, said+" A value of the permission is then what the database does not "+
			"take, for example a pattern that is too long for its column. The user holds no such permission.")
	case !found:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe user %q holds no permission for %s, so the "+
			"request was not applied. Apply again.", said, username, target))
	case taken:
		return diag.NewErrorDiagnostic("The user permission already exists", fmt.Sprintf("The user %q already holds a "+
			"permission for %s: %s. A user holds one permission for a type and a pattern in a workspace, whatever it "+
			"lets, and the server gives MANAGE to whoever creates an object. The provider does not take over a "+
			"permission it did not create. To manage this one, import it:\n\n  %s",
			username, target, existing.Permission, command))
	default:
		return diag.NewErrorDiagnostic("The creation of the user permission was not confirmed", fmt.Sprintf("%s\n\n"+
			"The user %q holds a permission for %s now: %s. The provider cannot tell whether this request granted it or "+
			"whether it was there before, and takes over nothing on a guess. If this run granted it, import it, or "+
			"revoke it on the server before the next apply:\n\n  %s", said, username, target, existing.Permission, command))
	}
}

// Read finds the permission among the roles of its user, which is the one
// way to read it with its id: the list of the permissions of a user has
// none. A user that is gone took its permissions along, and so did a
// workspace. A refusal is never that, and neither is an answer that leaves
// the workspace of the permission out: after either, the roles of the
// workspace say whether the permission is there (lookFor), and where they
// are refused too the read fails.
//
// The role the permission is in names the account. Where that is another
// one than the state has, the user of the name is not the user that was
// granted the permission of the state: the resource leaves the state with a
// warning, as an assignment of such a user does.
//
// The read that completes an import has no account in its state. As an
// administrator it reads the user for its id, and takes the permission of
// the role that is named after that id and of no other: see anothersOwn.
func (r *userPermissionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userPermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	username := state.Username.ValueString()
	scoped := inWorkspace(mlflow, info, state.Workspace)
	workspace := workspaceOf(scoped, info)
	const summary = "Cannot read the user permission"
	// Only an import leaves open what the permission lets: this is the read
	// that completes it.
	imported := state.Permission.IsNull()
	origin := workspaceOfState
	if imported {
		origin = workspaceOfImportID
		// The roles of a user are asked for without a workspace, so a
		// workspace that the server does not have would read as a user who
		// holds nothing there.
		if info.WorkspacesEnabled {
			if err := scoped.PingWorkspace(ctx); client.IsWorkspaceMissing(err) {
				resp.Diagnostics.AddError(summary, userPermissionKind.explain(err, namedOrProvider(state.Workspace, origin)))
				return
			}
		}
		// An import has the name of the user and nothing of its account,
		// and the roles of a user may have the role of another user's own
		// permissions among them. The id says which role is this user's.
		// The server tells it to an administrator alone: every other import
		// goes by the roles, as it has to.
		if info.IsAdmin {
			user, err := mlflow.GetUser(ctx, username)
			switch {
			case client.IsNotFound(err):
				tflog.Info(ctx, "the user of the permission does not exist", map[string]any{attrUsername: username})
				resp.State.RemoveResource(ctx)
				return
			case err != nil:
				resp.Diagnostics.AddError(summary, userFailure(err))
				return
			}
			state.UserID = types.Int64Value(int64(user.ID))
		}
	}
	permission, role, found, err := state.lookFor(ctx, mlflow, info, workspace)
	switch {
	case client.IsNotFound(err):
		// The server deletes a user with what it holds directly.
		tflog.Info(ctx, "the user of the permission no longer exists, and the permission leaves the state",
			map[string]any{attrUsername: username})
		resp.State.RemoveResource(ctx)
	case err != nil:
		resp.Diagnostics.AddError(summary, userPermissionFailure(err, origin))
	case !found:
		tflog.Info(ctx, "the user no longer holds the permission, which leaves the state", map[string]any{
			attrUsername: username, attrWorkspace: workspace, attrResourceType: state.ResourceType.ValueString(),
			attrResourcePattern: state.ResourcePattern.ValueString(),
		})
		resp.State.RemoveResource(ctx)
	case imported && state.anotherAccount(role):
		// The permission of another user, which this one holds through the
		// role of that user: it is not imported as this user's.
		resp.Diagnostics.AddError(anothersOwnSummary, state.anothersOwn(role, state.target(info, workspace)))
	case state.anotherAccount(role):
		// What this user holds is not the permission of the state, and is not
		// read as it.
		resp.Diagnostics.AddWarning(anotherAccountPermissionSummary, fmt.Sprintf("%s The resource leaves the state.\n\n"+
			"The plan now shows a create, which will find that the user holds a permission: the provider does not take "+
			"over a permission it did not create. To manage this one, import it:\n\n  %s\n\n%s",
			state.anotherAccountText(role, state.target(info, workspace)),
			userPermissionKind.importCommand(shellWord(state.importID(info, workspace))), importCommandNote))
		resp.State.RemoveResource(ctx)
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, userPermissionState(username, permission, role))...)
	}
}

// Update changes what the permission lets, in place. The server has no
// call of its own for that: a second grant for the same type and pattern is
// refused. But a permission of a single user is one of a role of the
// server's own, and the call that changes a permission of a role changes
// this one, for an administrator and for whoever may manage the workspace,
// so that the user is never without it.
//
// That call names the permission by its id, which is read anew first: the
// permission that the user holds for the type and the pattern at this
// moment is the one that is changed, or nothing is. One that another
// account of the same name holds is not changed, and neither is one that
// the user holds under another id than the state has: see underAnotherID.
func (r *userPermissionResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state userPermissionModel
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
	const (
		summary = "Cannot change the user permission"
		gone    = "\n\nThe permission was revoked on the server since the plan was made. Plan again: it will be planned " +
			"to be created."
	)
	username := state.Username.ValueString()
	workspace := workspaceOf(inWorkspace(mlflow, info, state.Workspace), info)
	current, in, found, err := state.lookFor(ctx, mlflow, info, workspace)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError(summary, sentence(userPermissionKind.explain(err, workspaceOfState))+"\n\nThe user was "+
			"deleted on the server since the plan was made, and its permissions with it. Plan again: the permission "+
			"will be planned to be created.")
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads the permissions of a user before it changes "+
			"one, and that failed: %s\n\nNothing was changed.", sentence(userPermissionFailure(err, workspaceOfState))))
		return
	case !found:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The user %q holds no permission for %s any more.%s",
			username, state.target(info, workspace), gone))
		return
	case state.anotherAccount(in):
		resp.Diagnostics.AddError(summary, state.anotherAccountText(in, state.target(info, workspace))+" Nothing was "+
			"changed: that permission is not the one of the state. Plan again: the permission will be planned to be "+
			"created.")
		return
	}
	if detail, another := underAnotherID(state.ID, int64(current.ID),
		fmt.Sprintf("the user %q for %s", username, state.target(info, workspace)), "revoked and granted"); another {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	err = mlflow.SetRolePermission(ctx, int64(current.ID), plan.Permission.ValueString())
	switch {
	case err == nil:
	case client.IsNotFound(err):
		resp.Diagnostics.AddError(summary, sentence(userPermissionKind.explain(err, workspaceOfState))+gone)
		return
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.AddError("The change of the user permission was not confirmed",
			sentence(userPermissionKind.explain(err, workspaceOfState))+"\n\nThe Terraform state was not changed. Apply "+
				"again: an update sets a value, so it does no harm when it arrives twice.")
		return
	case client.IsInvalidParameter(err):
		detail := userPermissionKind.explain(err, workspaceOfState)
		if strange := strangeChoices(plan.choices(info)...); strange != "" {
			detail = sentence(detail) + "\n\n" + strange
		}
		resp.Diagnostics.AddError(summary, detail)
		return
	default:
		resp.Diagnostics.AddError(summary, userPermissionFailure(err, workspaceOfState))
		return
	}
	permission, role, found, err := state.lookFor(ctx, mlflow, info, workspace)
	if err != nil {
		resp.Diagnostics.AddError("The user permission was changed and could not be read",
			userPermissionFailure(err, workspaceOfState))
		return
	}
	if !found {
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The permission was changed, and the user %q does not hold it "+
			"when its permissions are read.%s", username, gone))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, userPermissionState(username, permission, role))...)
}

// Delete reads the permission before it revokes it. The request names the
// user by its name, and a user that somebody deleted and created again
// under that name is another account: what that one was granted is none of
// this resource's business, and stays. Where the user is gone or holds no
// such permission, the destroy has nothing left to do, and a read that
// fails sends nothing. A user that an administrator deleted is refused to
// everybody else, and is gone to them as well once the roles of the
// workspace say so (lookFor): the destroy of a user who manages the
// workspace is not left with a permission that nothing can revoke.
//
// The role of the server's own that held the permission stays, also when
// it holds nothing any more: the server makes, finds and deletes those
// itself.
func (r *userPermissionResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state userPermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	const summary = "Cannot delete the user permission"
	username := state.Username.ValueString()
	scoped := inWorkspace(mlflow, info, state.Workspace)
	workspace := workspaceOf(scoped, info)
	resourceType, pattern := state.ResourceType.ValueString(), state.ResourcePattern.ValueString()
	_, in, found, err := state.lookFor(ctx, mlflow, info, workspace)
	switch {
	case client.IsNotFound(err):
		// The server deletes a user with what it holds directly.
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads the permissions of a user before it revokes "+
			"one, and that failed: %s\n\nNothing was revoked.", sentence(userPermissionFailure(err, workspaceOfState))))
		return
	case !found:
		return
	case state.anotherAccount(in):
		resp.Diagnostics.AddWarning("The user permission was gone already",
			state.anotherAccountText(in, state.target(info, workspace))+" Nothing was revoked: that permission is not "+
				"the one of the state.")
		return
	}
	err = scoped.RevokeUserPermission(ctx, username, resourceType, pattern)
	if err == nil || client.IsNotFound(err) || client.IsWorkspaceMissing(err) {
		// Not found is also the answer for a user that is gone. And the
		// workspace of the state is one that the server named itself, for the
		// role it kept the permission in: where it is missing it was deleted,
		// with every role in it.
		return
	}
	detail := userPermissionFailure(err, workspaceOfState)
	// Two answers do not say what became of the permission: a write whose
	// answer was lost, and the refusal of the basic-auth app, which is also
	// its answer for a user that is gone. The roles of the user tell, and
	// without them nothing is said of what the server holds.
	if client.IsAmbiguousWrite(err) || client.IsPermissionDenied(err) {
		_, _, left, readErr := state.lookFor(ctx, mlflow, info, workspace)
		switch {
		case client.IsNotFound(readErr), readErr == nil && !left:
			return
		case readErr != nil:
			detail = fmt.Sprintf("%s\n\nWhether the permission is revoked is not known, because reading the permissions "+
				"of the user failed too: %s", sentence(detail), userPermissionFailure(readErr, workspaceOfState))
		default:
			detail = sentence(detail) + "\n\nThe permission is still there."
		}
	}
	resp.Diagnostics.AddError(summary, detail)
}

// ImportState takes "<username>/<resource_type>/<resource_pattern>", or the
// same with the workspace in front. The number of parts says which: three
// are a permission in the workspace of the provider, and more than three
// start with a workspace. So a pattern with a slash in it, which comes last
// and is taken whole, is written with its workspace, and every ID has one
// reading: without that rule "a/b/c/d" would be the user a with a pattern of
// two parts, and as well the user b in the workspace a.
//
// A name may hold any character. A slash in it is written %2F, and a
// percent sign %25; nothing else of an ID is written in another way than it
// is, and a pattern never, because the pattern of a scorer has such
// sequences of its own.
func (r *userPermissionResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts := strings.Split(req.ID, "/")
	if len(parts) < 3 {
		resp.Diagnostics.AddError("Invalid import ID", invalidUserPermissionImportID(req.ID))
		return
	}
	workspace := ""
	if len(parts) > 3 {
		workspace, parts = parts[0], parts[1:]
		if workspace == "" {
			resp.Diagnostics.AddError("Invalid import ID", invalidUserPermissionImportID(req.ID))
			return
		}
	}
	username, readable := unescapedName(parts[0])
	resourceType, pattern := parts[1], strings.Join(parts[2:], "/")
	named := userModel{Username: types.StringValue(username)}.refusals()
	if !readable || named.HasError() || !lowerCaseNamePattern.MatchString(resourceType) ||
		strings.TrimSpace(pattern) == "" || utf8.RuneCountInString(pattern) > maxResourcePatternLength {
		resp.Diagnostics.AddError("Invalid import ID", invalidUserPermissionImportID(req.ID))
		return
	}
	if workspace != "" {
		mlflow, info, diags := r.data.server(ctx, capability.Roles)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		// A server without workspaces reports the default one for everything
		// it holds, and that name is taken, because a pattern with a slash
		// needs a workspace in front of it on every server.
		if !info.WorkspacesEnabled && workspace != client.DefaultWorkspace {
			resp.Diagnostics.AddError(withoutWorkspacesSummary, fmt.Sprintf("The import ID %q names the workspace %q, "+
				"and the MLflow server at %s runs without workspaces. The one workspace such a server has is %q: write "+
				"it in front, or for a pattern without a slash leave the workspace out.",
				req.ID, workspace, mlflow.TrackingURI(), client.DefaultWorkspace))
			return
		}
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrWorkspace), workspace)...)
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrUsername), username)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrResourceType), resourceType)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrResourcePattern), pattern)...)
}

func invalidUserPermissionImportID(id string) string {
	return fmt.Sprintf("Expected <username>/<resource_type>/<resource_pattern>, such as alice/registered_model/"+
		"fraud-detector or 'alice/experiment/*', or the same with the workspace in front, such as "+
		"team-a/alice/experiment/12; got %q. An ID of three parts is a permission in the workspace of the provider, "+
		"and an ID of more than three starts with a workspace: so a pattern with a slash in it, which comes last and "+
		"is taken whole, is written with its workspace, such as default/alice/scorer/12/relevance. The type is in "+
		"lower case. In the name of the user a slash is written %s and a percent sign %s, and the name has 1 to %d "+
		"characters.", id, escapedSlash, escapedPercent, maxUsernameLength)
}
