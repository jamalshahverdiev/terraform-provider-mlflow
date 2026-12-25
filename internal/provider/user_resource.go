package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*userResource)(nil)
	_ resource.ResourceWithImportState = (*userResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*userResource)(nil)
)

// The attributes of a user that no other object has.
const (
	attrPasswordWO        = "password_wo"
	attrPasswordWOVersion = "password_wo_version"
	attrIsAdmin           = "is_admin"
)

const (
	// maxUsernameLength is what the newest tested release takes, and what
	// the column of the two older ones holds on PostgreSQL, which answer
	// one character more with the error of the database.
	maxUsernameLength = 255
	// minPasswordLength is what every tested release asks of the password
	// of a new user. Only the newest holds a change of a password to it.
	minPasswordLength = 12
)

type userResource struct {
	data *providerData
}

func newUserResource() resource.Resource {
	return &userResource{}
}

// userModel is the state of a user. PasswordWO is null in every state and
// every plan: Terraform hands the value of a write-only attribute to the
// provider in the configuration only, and the code reads it from there.
type userModel struct {
	ID                types.Int64  `tfsdk:"id"`
	Username          types.String `tfsdk:"username"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
	IsAdmin           types.Bool   `tfsdk:"is_admin"`
}

func (r *userResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user"
}

func (r *userResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A user of MLflow's basic-auth app: an account that logs in to the server with a name " +
			"and a password, and that is an administrator or not. Only an administrator can manage users. The roles " +
			"a user holds are `mlflow_role_assignment` resources, and the permissions it holds directly " +
			"`mlflow_user_permission` resources.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the user. It is not what identifies the user: that is " +
					"`username`. The server names other objects after it, such as the roles `__user_<id>__` in which " +
					"it keeps the permissions that the user holds directly.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			attrUsername: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name the user logs in with, 1 to %d characters. It is what "+
					"identifies the user and what `terraform import` takes. The server takes every character but the "+
					"NUL character, and compares the name exactly, the case of the letters and white space included; "+
					"a user whose name has a `:` cannot log in, because HTTP Basic authentication ends the name "+
					"there. The server has no way to rename a user: **a change of this attribute replaces the "+
					"user**, which deletes it first, and the new one has none of the roles and permissions of the "+
					"old one.", maxUsernameLength),
				Validators:    usernameValidators(),
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrPasswordWO: schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
				MarkdownDescription: fmt.Sprintf("Password of the user, at least %d characters. It is write-only: it "+
					"is sent to the server and is in no plan and no state. Needs `%s`, and is sent only when the "+
					"user is created or that attribute changes. A new user needs a password; a user that was "+
					"imported can be managed without one, and keeps the password it has.",
					minPasswordLength, attrPasswordWOVersion),
				Validators: []validator.String{
					stringvalidator.UTF8LengthAtLeast(minPasswordLength),
					stringvalidator.AlsoRequires(path.MatchRoot(attrPasswordWOVersion)),
				},
			},
			attrPasswordWOVersion: schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("A number of your own that stands for the value of `%s`. Terraform "+
					"cannot see that a write-only value changed, so change this number together with the password: "+
					"any other number sends the password again. Needs `%s`. Removing both from the configuration "+
					"sends nothing: nothing takes a password away from a user, and the user keeps the one it has.",
					attrPasswordWO, attrPasswordWO),
				Validators: []validator.Int64{int64validator.AlsoRequires(path.MatchRoot(attrPasswordWO))},
			},
			attrIsAdmin: schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Whether the user is an administrator of the server, who may do everything " +
					"there. Defaults to `false`: for an administrator that was imported, set it to `true`, or the " +
					"next apply takes the rights away.",
			},
		},
	}
}

func (r *userResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan says in the plan what an apply would be refused: a new user
// without a password, a server without the basic-auth app, a provider whose
// user is no administrator, and the three things the provider does not do
// to the user it logs in as.
//
// It also says what an apply would take away for good. The server deletes
// the roles and the permissions of a user with it, and a replacement is a
// destroy: the plan of either names them, while there is still a choice. And
// a replacement deletes the user before it creates the one of the new name,
// so a name that is taken is refused here, where nothing is deleted yet.
func (r *userResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.Equal(req.State.Raw) {
		// A plan that changes nothing needs nobody's permission.
		return
	}
	var state, planned userModel
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if !req.Plan.Raw.IsNull() {
		resp.Diagnostics.Append(req.Plan.Get(ctx, &planned)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if req.Plan.Raw.IsNull() {
		// Whether the server lets the provider's user delete a user is said
		// by the destroy: its plan is also made for a resource whose server
		// is gone. Who the provider is, it knows from the read before this
		// plan, where there was one.
		if me := r.self(ctx); me != "" && state.Username.ValueString() == me {
			resp.Diagnostics.AddError(ownUserStaysSummary, ownUserStays(me, false))
			return
		}
		r.warnOfWhatGoes(ctx, state, false, &resp.Diagnostics)
		return
	}
	var password types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrPasswordWO), &password)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created := req.State.Raw.IsNull()
	replaced := !created && !planned.Username.Equal(state.Username)
	if (created || replaced) && password.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root(attrPasswordWO), newUserNeedsPasswordSummary,
			newUserNeedsPassword(replaced))
		return
	}
	if !r.data.configured() {
		// Without a client the provider block waits for values of this
		// apply, and what only the server can tell stays open.
		return
	}
	if created {
		// A user that is yet to be created may belong to a server that the
		// same apply starts. Terraform plans it once more during the apply,
		// right before the create.
		if err := r.data.unanswered(ctx); err != nil {
			resp.Diagnostics.AddWarning("The MLflow server does not answer yet",
				fmt.Sprintf("%s.\n\nThe plan goes on without the server, which may be one that this apply starts: "+
					"what the server refuses of this configuration is reported when the user is created.", err))
			return
		}
	}
	mlflow, info, diags := r.data.server(ctx, capability.Auth)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(ownUserRefusals(info.CurrentUser, state, planned, created, replaced)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if replaced {
		// A name that is not known yet is left to the create, which then
		// comes after the delete.
		if !planned.Username.IsUnknown() {
			resp.Diagnostics.Append(heldName(ctx, mlflow, state.Username.ValueString(), planned.Username.ValueString())...)
			if resp.Diagnostics.HasError() {
				return
			}
		}
		r.warnOfWhatGoes(ctx, state, true, &resp.Diagnostics)
		return
	}
	if !created && !state.PasswordWOVersion.IsNull() && planned.PasswordWOVersion.IsNull() {
		resp.Diagnostics.AddAttributeWarning(path.Root(attrPasswordWOVersion), "The user keeps its password",
			fmt.Sprintf("%s leaves the configuration of the user %q. Nothing takes a password away from a user of "+
				"MLflow, so nothing is sent: the user keeps the password it has, which is the one that was sent last "+
				"unless somebody changed it on the server. From now on this resource manages the user without its "+
				"password.", attrPasswordWOVersion, state.Username.ValueString()))
	}
}

// self returns the name of the user the provider logs in as, and nothing
// when there is no client to ask or the server did not say. It is for a
// plan that must not fail because the server cannot be asked.
func (r *userResource) self(ctx context.Context) string {
	if !r.data.configured() {
		return ""
	}
	info, err := r.data.client.Server(ctx)
	if err != nil {
		return ""
	}
	return info.CurrentUser
}

// warnOfWhatGoes says, in the plan of a destroy, which a replacement is
// too, what the server will delete with the user: the roles it was given
// and the permissions it holds directly. The destroy says it once more when
// it is done, and then there is nothing left to decide.
//
// It is a look and no condition. A server that cannot be asked, or whose
// answer the destroy will refuse to act on, is left to the destroy: its
// plan is also made for a resource whose server is gone. A question that
// fails is said in the warning, as the destroy says it.
//
// A plan that was made without a refresh may find the name with another
// account than the one of the state. The destroy deletes nothing of that
// account, and says so: what it holds is not what this plan deletes. So
// the user is read first, as the destroy reads it. A read that fails leaves
// the look as it is without one: it decides nothing either.
func (r *userResource) warnOfWhatGoes(ctx context.Context, state userModel, replaced bool, diags *diag.Diagnostics) {
	if !r.data.configured() {
		return
	}
	info, err := r.data.client.Server(ctx)
	if err != nil || capability.Check(info, capability.Auth) != nil {
		return
	}
	username := state.Username.ValueString()
	current, err := r.data.client.GetUser(ctx, username)
	if client.IsNotFound(err) || err == nil && state.anotherAccount(current) {
		// Deleted since it was read, and with it what it held; or deleted
		// and created again, with what somebody gave it since.
		return
	}
	// What the same configuration manages of this, Terraform destroys
	// before the user. The provider is not told what else is in a plan.
	const whatStays = "What of this the same configuration manages, Terraform destroys before the user, each as a " +
		"resource of its own. Whatever is left then goes with the user, and the server does not say so.\n\nWhat the " +
		"user created stays on the server. The right of the user to change it is among its permissions and goes with " +
		"them: an administrator can still change it then, and whoever a role lets."
	start, end := fmt.Sprintf("This plan deletes the user %q", username), ""
	if replaced {
		start = fmt.Sprintf("Another username replaces the user %q, which deletes it first", username)
		end = " The user of the new name gets none of it."
	}
	roles, err := r.data.client.ListUserRoles(ctx, username)
	switch {
	case client.IsNotFound(err):
		// Deleted since it was read: there is nothing left to lose.
	case err != nil:
		diags.AddWarning(whatGoesSummary, fmt.Sprintf("%s, and with it the roles it was given and the permissions it "+
			"holds directly.%s What those are is not known, because the provider could not ask: %s\n\n%s",
			start, end, sentence(userFailure(err)), whatStays))
	case holdsAnything(roles):
		diags.AddWarning(whatGoesSummary, fmt.Sprintf("%s, and with it what it holds on the server: %s.%s\n\n%s",
			start, heldByUser(roles, info.WorkspacesEnabled), end, whatStays))
	}
}

// heldName refuses, in the plan, a replacement by a name that a user of the
// server has. Terraform destroys before it creates: the user of the state
// would be deleted, with its roles and permissions, and the create after it
// would be told that the name is taken. An administrator may read every
// user, so the question is one request. A name that somebody takes between
// the plan and the apply still ends that way.
func heldName(ctx context.Context, mlflow *client.Client, old, name string) diag.Diagnostics {
	var diags diag.Diagnostics
	start := fmt.Sprintf("Another username replaces the user %q, which deletes it before the user %q is created",
		old, name)
	switch _, err := mlflow.GetUser(ctx, name); {
	case client.IsNotFound(err):
	case err != nil:
		diags.AddAttributeError(path.Root(attrUsername), "Cannot read the user", fmt.Sprintf("%s. Whether that name "+
			"is free is not known, because reading it failed: %s\n\nNothing was deleted.", start, sentence(userFailure(err))))
	default:
		diags.AddAttributeError(path.Root(attrUsername), userExistsSummary, fmt.Sprintf("%s, and a user named %q "+
			"already exists on the server: the create would fail after the delete. Nothing was deleted.\n\nThe provider "+
			"does not take over a user it did not create. To manage that one, import it under a resource of its own:"+
			"\n\n  %s\n\n%s", start, name, userKind.importCommand(shellWord(name)), importCommandNote))
	}
	return diags
}

const (
	whatGoesSummary             = "The roles and permissions of the user will be deleted with it"
	userExistsSummary           = "The user already exists"
	newUserNeedsPasswordSummary = "A new user needs a password"
	ownUserStaysSummary         = "The provider cannot delete the user it logs in as"
	ownUserExistsSummary        = "The user exists already"
	ownAdminSummary             = "The provider cannot take the administrator rights from the user it logs in as"
	ownPasswordSummary          = "The provider cannot change the password of the user it logs in as"
)

// newUserNeedsPassword is the error for a create without a password: the
// server makes no user without one, and the provider invents none.
func newUserNeedsPassword(replaced bool) string {
	start := "The MLflow server creates no user without a password, and the configuration has no " + attrPasswordWO + "."
	if replaced {
		start = "Another username replaces the user, and the MLflow server creates no user without a password: the " +
			"configuration has no " + attrPasswordWO + " for the new one."
	}
	return fmt.Sprintf("%s Nothing was sent to the server.\n\nSet %s and %s. Only a user that was imported is managed "+
		"without them, and keeps the password it has.", start, attrPasswordWO, attrPasswordWOVersion)
}

// ownUserStays is the error for a destroy of the user the provider logs in
// as, which a replacement is too.
func ownUserStays(me string, replaced bool) string {
	start := ""
	if replaced {
		start = "Another username replaces the user, which deletes it first. "
	}
	return fmt.Sprintf("%sThe provider logs in to the MLflow server as %q, and the server lets no user delete its own "+
		"account. Nothing was sent to the server.\n\nTo stop managing the user, take the resource out of the state "+
		"with `terraform state rm <address>`, or with a `removed` block whose lifecycle says `destroy = false`. To "+
		"delete the user, do it as another administrator.", start, me)
}

// ownUserExists is the error for a create of the user the provider logs in
// as: the server answered a request of that user, so there is nothing to
// create.
func ownUserExists(me string) string {
	return fmt.Sprintf("The provider logs in to the MLflow server as %q, so that user exists and cannot be created. "+
		"To manage it, import it:\n\n  %s\n\n%s\n\nLeave %s and %s out of that resource, and set %s to what the user "+
		"is: the provider changes neither the password nor the administrator rights of the user it logs in as.",
		me, userKind.importCommand(shellWord(me)), importCommandNote, attrPasswordWO, attrPasswordWOVersion, attrIsAdmin)
}

// ownAdmin is the error for taking the administrator rights from the user
// the provider logs in as. The server does it without a word, also for the
// last administrator, and nobody can undo it with the rights that are left.
func ownAdmin(me string) string {
	return fmt.Sprintf("The provider logs in to the MLflow server as %q, and %s = false would take the administrator "+
		"rights from that user. The server does that for every user, the last administrator included, and the "+
		"provider could neither undo it afterwards nor manage a user any more. Nothing was sent to the server.\n\n"+
		"Set %s = true on this resource. To take the rights away, do it as another administrator.",
		me, attrIsAdmin, attrIsAdmin)
}

// ownPassword is the error for a new password for the user the provider
// logs in as. The server asks for the current password to change one's
// own, and the provider would go on with one that is no longer right.
func ownPassword(me string) string {
	return fmt.Sprintf("The provider logs in to the MLflow server as %q, and this change would send a new password "+
		"for that user. The server asks a user for its current password before it changes it, and the provider "+
		"would be left, in the middle of the apply, with a password that is no longer right. Nothing was sent to the "+
		"server.\n\nTo go on managing the user, take %s and %s out of this resource, or put back the %s that is in "+
		"the state: the user then keeps its password. To change the password, do it as another administrator or with "+
		"MLflow's own client, and give the provider the new one.",
		me, attrPasswordWO, attrPasswordWOVersion, attrPasswordWOVersion)
}

// sendsPassword reports whether a change from the state to the plan sends
// the password: the plan has a version, and it is another one than the
// state has. A user that was imported has none in the state.
func sendsPassword(state, planned userModel) bool {
	return !planned.PasswordWOVersion.IsNull() && !planned.PasswordWOVersion.Equal(state.PasswordWOVersion)
}

// ownUserRefusals is what the provider does not do to the user it logs in
// as: create it, delete it, take its administrator rights away, and change
// its password. Every other user is none of its business. A value that is
// not known yet is left to the apply, which asks again.
func ownUserRefusals(me string, state, planned userModel, created, replaced bool) diag.Diagnostics {
	var diags diag.Diagnostics
	switch {
	case me == "":
		// Not reached behind the check of the capability table, which
		// takes a provider that cannot tell who it is for no administrator.
	case created:
		if !planned.Username.IsUnknown() && planned.Username.ValueString() == me {
			diags.AddAttributeError(path.Root(attrUsername), ownUserExistsSummary, ownUserExists(me))
		}
	case state.Username.ValueString() != me:
	case replaced:
		diags.AddAttributeError(path.Root(attrUsername), ownUserStaysSummary, ownUserStays(me, true))
	default:
		if state.IsAdmin.ValueBool() && !planned.IsAdmin.IsUnknown() && !planned.IsAdmin.ValueBool() {
			diags.AddAttributeError(path.Root(attrIsAdmin), ownAdminSummary, ownAdmin(me))
		}
		if !planned.PasswordWOVersion.IsUnknown() && sendsPassword(state, planned) {
			diags.AddAttributeError(path.Root(attrPasswordWOVersion), ownPasswordSummary, ownPassword(me))
		}
	}
	return diags
}

// passwordToSend reads the password from the configuration, the one place
// it is in. The validators hold it and its version together and to its
// length, but a value that was not known to them can still turn out to be
// null or too short. The two older tested releases would store a short one
// for a user that exists, and an empty one too.
//
// The length is counted in characters, as the server counts it. No
// diagnostic of this function has the value in it.
func passwordToSend(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) string {
	var password types.String
	diags.Append(config.GetAttribute(ctx, path.Root(attrPasswordWO), &password)...)
	switch {
	case diags.HasError():
	case password.IsNull():
		diags.AddAttributeError(path.Root(attrPasswordWO), "The password is missing",
			fmt.Sprintf("%s turned out to be null, and the server is to be sent a password. Nothing was sent to the "+
				"server. Set %s and %s, or for a user that exists neither.",
				attrPasswordWO, attrPasswordWO, attrPasswordWOVersion))
	case utf8.RuneCountInString(password.ValueString()) < minPasswordLength:
		diags.AddAttributeError(path.Root(attrPasswordWO), "The password is too short",
			fmt.Sprintf("%s turned out to have fewer than %d characters. Nothing was sent to the server.",
				attrPasswordWO, minPasswordLength))
	}
	return password.ValueString()
}

// shortestHiddenPassword is the length from which on a password is taken
// out of the text of a diagnostic. A shorter text cannot be told from the
// letters of an ordinary word, and no password the provider sends is
// shorter than minPasswordLength.
const shortestHiddenPassword = 4

// withoutPassword takes a password out of a text that goes into a
// diagnostic. No answer of a tested server repeats the password it was
// sent, but an error of MLflow may quote the request it refuses, and a
// diagnostic is printed and logged.
func withoutPassword(text, password string) string {
	if len(password) < shortestHiddenPassword {
		return text
	}
	return strings.ReplaceAll(text, password, "(the password)")
}

// userFailure adds, to an error of the server about a user, what a reader
// needs to know to act on it. The basic-auth app refuses a user who is not
// an administrator every call about another user, in the same words for a
// user that does not exist, so its refusal never says that a user is gone.
// The provider asks for an administrator before it sends anything, so the
// refusal is that of a user who was one when the provider first asked.
//
// The sentence about the refusal is the one of every kind that belongs to
// the administrators. A user is in no workspace, so the origin of one means
// nothing here.
func userFailure(err error) string {
	if !client.IsPermissionDenied(err) {
		return err.Error()
	}
	return userKind.explain(err, workspaceOfProvider) + " Every other user reads itself alone, and the app answers " +
		"in the same words for a user that does not exist. The provider's user was an administrator when the " +
		"provider first asked the server, and is none any more."
}

// refusals is what a write must not send although the plan let it through:
// a name that no plan knew and that turned out to be one the validator
// refuses. The newest tested release would refuse it too, and the two older
// ones with the error of their database.
func (m userModel) refusals() diag.Diagnostics {
	var diags diag.Diagnostics
	if length := utf8.RuneCountInString(m.Username.ValueString()); length < 1 || length > maxUsernameLength {
		diags.AddAttributeError(path.Root(attrUsername), "Invalid username",
			fmt.Sprintf("%s turned out to have %d characters, and a name has 1 to %d. Nothing was sent to the server.",
				attrUsername, length, maxUsernameLength))
	}
	if !withoutNUL.MatchString(m.Username.ValueString()) {
		diags.AddAttributeError(path.Root(attrUsername), "Invalid username",
			fmt.Sprintf("%s turned out to have a NUL character in it, which %s Nothing was sent to the server.",
				attrUsername, nulIsNoName))
	}
	return diags
}

// usernameValidators hold the name of a user to what every tested release
// stores: for the user itself, and for every resource that names one.
func usernameValidators() []validator.String {
	return []validator.String{
		stringvalidator.UTF8LengthBetween(1, maxUsernameLength),
		stringvalidator.RegexMatches(withoutNUL, "must not have a NUL character in it"),
	}
}

// withoutNUL matches a name that has no NUL character in it. The newest
// tested release refuses one in its own words. The older ones leave it to
// the database: PostgreSQL has no text with a NUL in it, and a server on it
// answers the create with a fault of its own, as a 500.
var withoutNUL = regexp.MustCompile(`^[^\x00]*$`)

// nulIsNoName ends the sentence that refuses such a name.
const nulIsNoName = "the name of a user of MLflow must not have."

// userState is the state for a user as the server returned it. The server
// says nothing of the password: the version the configuration gave it is
// all the state has of it.
func userState(user client.User, passwordVersion types.Int64) userModel {
	return userModel{
		ID:                types.Int64Value(int64(user.ID)),
		Username:          types.StringValue(user.Username),
		PasswordWO:        types.StringNull(),
		PasswordWOVersion: passwordVersion,
		IsAdmin:           types.BoolValue(user.IsAdmin),
	}
}

// Create sends two requests for an administrator: the server makes every
// new user one who is none, and ignores the flag in the request that
// creates. After the first request the user is in the state, whatever
// becomes of the second.
func (r *userResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan userModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Auth)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals()...)
	password := passwordToSend(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	username := plan.Username.ValueString()
	if username == info.CurrentUser {
		resp.Diagnostics.AddAttributeError(path.Root(attrUsername), ownUserExistsSummary, ownUserExists(username))
		return
	}
	created, err := mlflow.CreateUser(ctx, username, password)
	switch {
	case client.IsAlreadyExists(err), client.IsAmbiguousWrite(err), client.IsBadRequest(err):
		resp.Diagnostics.Append(userNameConflict(ctx, mlflow, username, password, err))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot create the user", withoutPassword(userFailure(err), password))
		return
	}
	// The user exists. Without it in the state the next apply would be told
	// that the name is taken.
	held := userState(created, plan.PasswordWOVersion)
	if plan.IsAdmin.ValueBool() {
		if failure := r.promote(ctx, mlflow, username); failure != "" {
			resp.Diagnostics.Append(resp.State.Set(ctx, held)...)
			resp.Diagnostics.AddError("The user was created and is no administrator yet",
				fmt.Sprintf("The user %q was created, and the request that makes it an administrator failed: %s\n\n"+
					"It is in the Terraform state, as a user who is no administrator. %s", username, failure, taintedNote))
			return
		}
		held.IsAdmin = types.BoolValue(true)
	}
	user, err := mlflow.GetUser(ctx, username)
	if err != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, held)...)
		resp.Diagnostics.AddError("The user was created and could not be read",
			fmt.Sprintf("The user %q was created, and reading it back failed: %s\n\nIt is in the Terraform state. %s",
				username, userFailure(err), taintedNote))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, userState(user, plan.PasswordWOVersion))...)
}

// promote makes a user that was just created an administrator, and returns
// what failed, or nothing. A request whose answer was lost is resolved by a
// read: the user may be an administrator all the same.
func (r *userResource) promote(ctx context.Context, mlflow *client.Client, username string) (failure string) {
	err := mlflow.SetUserAdmin(ctx, username, true)
	if err == nil {
		return ""
	}
	if !client.IsAmbiguousWrite(err) {
		return userFailure(err)
	}
	switch user, readErr := mlflow.GetUser(ctx, username); {
	case readErr != nil:
		return fmt.Sprintf("%s\n\nWhether the user is an administrator is not known, because reading it failed too: %s",
			sentence(userFailure(err)), userFailure(readErr))
	case user.IsAdmin:
		return ""
	default:
		return sentence(userFailure(err)) + "\n\nThe user is no administrator: the request was not applied."
	}
}

// userNameConflict is the diagnostic for a create that leaves open what the
// server holds under the name: the name is taken, the answer was lost, or
// the database refused something. The user is read before anything is said,
// nothing the server said about the name is repeated, and nothing is taken
// over: the provider cannot tell a user that its own request made from one
// that was there before. On the two older tested releases the server's own
// words for a name that is taken end with the statement of its database,
// whose parameters are the hash of the password that was sent.
func userNameConflict(
	ctx context.Context, mlflow *client.Client, username, password string, cause error,
) diag.Diagnostic {
	const summary = "Cannot create the user"
	taken, refused := client.IsAlreadyExists(cause), client.IsBadRequest(cause)
	said := withoutPassword(sentence(userFailure(cause)), password)
	if refused {
		// Without the words of the database.
		said = "The database of the MLflow server refused to store the user."
	}
	_, err := mlflow.GetUser(ctx, username)
	command := userKind.importCommand(shellWord(username))
	const afterImport = "After an import the user keeps its password for as long as the configuration has no " +
		attrPasswordWO + "; with one, the next apply sets the password of the configuration."
	switch {
	case client.IsNotFound(err) && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that a user named %q already exists, "+
			"and has none of that name when it is asked for it: it may have been deleted in between. Apply again.",
			username))
	case client.IsNotFound(err) && refused:
		return diag.NewErrorDiagnostic(summary, said+" A value of the user is then what the database does not take, for "+
			"example a name that is too long for its column. The server has no user of that name.")
	case client.IsNotFound(err):
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe server has no user named %q, so the request "+
			"was not applied. Apply again.", said, username))
	case err != nil && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that a user named %q already exists. "+
			"The provider then read it, to say how to import it, and that failed: %s", username, userFailure(err)))
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then read the user %q, to see whether "+
			"the request was applied, and that failed too: %s\n\nIf the user exists, import it before the next apply, "+
			"or delete it on the server:\n\n  %s\n\n%s",
			said, username, sentence(userFailure(err)), command, importCommandNote))
	case taken:
		return diag.NewErrorDiagnostic(userExistsSummary, fmt.Sprintf("A user named %q already exists on the "+
			"server. The provider does not take over a user it did not create. To manage this one, import it:\n\n  "+
			"%s\n\n%s\n\n%s", username, command, importCommandNote, afterImport))
	default:
		return diag.NewErrorDiagnostic("The creation of the user was not confirmed", fmt.Sprintf("%s\n\nThe server has "+
			"a user named %q now. The provider cannot tell whether this request created it or whether it was there "+
			"before, and takes over nothing on a guess. If this run created it, import it, or delete it on the server "+
			"before the next apply:\n\n  %s\n\n%s\n\n%s", said, username, command, importCommandNote, afterImport))
	}
}

func (r *userResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, _, diags := r.data.server(ctx, capability.Auth)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	username := state.Username.ValueString()
	user, err := mlflow.GetUser(ctx, username)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the user itself, that
		// it does not exist. Nothing else is taken for that.
		tflog.Info(ctx, "the user no longer exists and leaves the state", map[string]any{attrUsername: username})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the user", userFailure(err))
		return
	}
	if state.anotherAccount(user) {
		resp.Diagnostics.AddWarning(anotherAccountSummary,
			fmt.Sprintf("%s The resource leaves the state.\n\nThe plan now shows a create, which will find the name "+
				"taken: the provider does not take over an account it did not create. To manage this one, import it, or "+
				"delete it on the server:\n\n  %s\n\n%s\n\nWith %s in the configuration, the apply after the import "+
				"sets that password.", state.anotherAccountText(user), userKind.importCommand(shellWord(username)),
				importCommandNote, attrPasswordWO))
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, userState(user, state.PasswordWOVersion))...)
}

// anotherAccountSummary titles what is said of a user that has the name of
// the state under another id.
const anotherAccountSummary = "The user is another account than the one in the state"

// anotherAccount reports whether a user that the server has under the name
// of the state is not the user of the state: the state has an id, and the
// server has another one for the name. Such a user is an account that
// somebody deleted and created again. It has another password than the one
// this resource sent, and none of the roles and permissions of the account
// the state is about. Only an import leaves the id of a state open. A user
// has no time of creation: one that was created again under the same id,
// which SQLite gives to the next user, cannot be told from the user of the
// state.
func (m userModel) anotherAccount(user client.User) bool {
	return !m.ID.IsNull() && m.ID.ValueInt64() != int64(user.ID)
}

// anotherAccountText says what the server holds under the name of the
// state, and how it came to. What the operation does about it follows the
// text.
func (m userModel) anotherAccountText(user client.User) string {
	return fmt.Sprintf("The server has a user named %q with the id %d, and the Terraform state has the id %d for that "+
		"name: somebody deleted the user and created it again. The account of today has a password that this resource "+
		"never sent, and none of the roles and permissions of the one before.",
		user.Username, int64(user.ID), m.ID.ValueInt64())
}

// Update sends what changed: the administrator rights, and the password
// when its version changed to another one. A version that leaves the
// configuration sends nothing.
//
// Both requests name the user by its name and nothing else, and a name may
// belong to another account since the plan was made: one that somebody
// deleted and created again, which a plan without a refresh, or one that
// was saved, does not know of. So the user is read first, and an account
// that is not the one of the state gets neither the rights nor the password
// of the configuration.
//
// The state is written once, after the read that ends the update. When a
// request fails it stays as it was, the version of the password included,
// so that the next apply sends again what it may have sent already; what
// the server holds of the rest, the read before the next plan tells.
func (r *userResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state userModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Auth)
	resp.Diagnostics.Append(diags...)
	// Once more for what no plan knew.
	resp.Diagnostics.Append(ownUserRefusals(info.CurrentUser, state, plan, false, false)...)
	var password string
	if sendsPassword(state, plan) {
		password = passwordToSend(ctx, req.Config, &resp.Diagnostics)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	username := state.Username.ValueString()
	const (
		cannotChange = "Cannot change the user"
		gone         = "\n\nThe user was deleted on the server since the plan was made. Plan again: it will be planned " +
			"to be created."
		unconfirmed = "\n\nThe Terraform state was not changed. Apply again: an update sets values, so it does no " +
			"harm when it arrives twice."
	)
	report := func(err error) {
		detail := withoutPassword(sentence(userFailure(err)), password)
		switch {
		case client.IsNotFound(err):
			resp.Diagnostics.AddError(cannotChange, detail+gone)
		case client.IsAmbiguousWrite(err):
			resp.Diagnostics.AddError("The change of the user was not confirmed", detail+unconfirmed)
		default:
			resp.Diagnostics.AddError(cannotChange, withoutPassword(userFailure(err), password))
		}
	}
	switch current, err := mlflow.GetUser(ctx, username); {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError(cannotChange, sentence(userFailure(err))+gone)
		return
	case err != nil:
		resp.Diagnostics.AddError(cannotChange, fmt.Sprintf("The provider reads a user before it changes it, and that "+
			"failed: %s\n\nNothing was changed.", sentence(userFailure(err))))
		return
	case state.anotherAccount(current):
		resp.Diagnostics.AddError(anotherAccountSummary, state.anotherAccountText(current)+" Nothing was changed. Plan "+
			"again: the resource leaves the state, and the plan shows a create, which will find the name taken.")
		return
	}
	if !plan.IsAdmin.Equal(state.IsAdmin) {
		if err := mlflow.SetUserAdmin(ctx, username, plan.IsAdmin.ValueBool()); err != nil {
			report(err)
			return
		}
	}
	if sendsPassword(state, plan) {
		if err := mlflow.SetUserPassword(ctx, username, password); err != nil {
			report(err)
			return
		}
	}
	user, err := mlflow.GetUser(ctx, username)
	if err != nil {
		resp.Diagnostics.AddError("The user was changed and could not be read", userFailure(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, userState(user, plan.PasswordWOVersion))...)
}

// Delete removes the user. The server deletes with it the roles it was
// given and the permissions it holds directly, and keeps what the user
// created. In a configuration that manages those, Terraform has destroyed
// them before; of what is left the destroy says in a warning what went,
// asked before the delete, because the server no longer knows afterwards.
//
// The user is read before either, for the reason Update reads it: the
// delete names the user by its name, which may be that of another account
// by now. That account was not created by this resource, and is not deleted
// with what it holds.
func (r *userResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state userModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Auth)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	username := state.Username.ValueString()
	if username == info.CurrentUser {
		resp.Diagnostics.AddError(ownUserStaysSummary, ownUserStays(username, false))
		return
	}
	const summary = "Cannot delete the user"
	switch current, err := mlflow.GetUser(ctx, username); {
	case client.IsNotFound(err):
		// Somebody deleted the user first, which is what the destroy
		// wanted, and nothing can be said of what went with it.
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads a user before it deletes it, and that failed: "+
			"%s\n\nNothing was deleted.", sentence(userFailure(err))))
		return
	case state.anotherAccount(current):
		// The user of the state is gone, as the read says of such a state,
		// and this one is not deleted.
		resp.Diagnostics.AddWarning("The user was gone already", state.anotherAccountText(current)+" Nothing was "+
			"deleted: the account of today was not created by this resource, and it keeps what it holds.")
		return
	}
	roles, lookErr := mlflow.ListUserRoles(ctx, username)
	if client.IsNotFound(lookErr) {
		// Deleted since it was read.
		return
	}
	err := mlflow.DeleteUser(ctx, username)
	switch {
	case err == nil:
	case client.IsNotFound(err):
		// Gone between the two requests, or by this delete when the client
		// sent it a second time after an answer that MLflow lost.
	case client.IsAmbiguousWrite(err):
		// The delete may have been applied although its answer was lost. A
		// read tells, and without one nothing is said of what the server
		// holds.
		switch _, readErr := mlflow.GetUser(ctx, username); {
		case client.IsNotFound(readErr):
		case readErr != nil:
			resp.Diagnostics.AddError(summary, fmt.Sprintf("%s\n\nWhether the user is deleted is not known, because "+
				"reading it failed too: %s", sentence(userFailure(err)), userFailure(readErr)))
			return
		default:
			resp.Diagnostics.AddError(summary, sentence(userFailure(err))+"\n\nThe user is still there.")
			return
		}
	default:
		resp.Diagnostics.AddError(summary, userFailure(err))
		return
	}
	const whatStays = "What the user created stays on the server. The right of the user to change it was among " +
		"its permissions and is gone with them: an administrator can still change it, and whoever a role lets."
	switch {
	case lookErr != nil:
		resp.Diagnostics.AddWarning("The roles and permissions of the user were deleted with it", fmt.Sprintf(
			"The user %q is deleted, and with it the roles it was given and the permissions it held directly. What "+
				"those were is not known, because the provider could not ask before the delete: %s\n\n%s",
			username, sentence(userFailure(lookErr)), whatStays))
	case holdsAnything(roles):
		resp.Diagnostics.AddWarning("The roles and permissions of the user were deleted with it", fmt.Sprintf(
			"The user %q is deleted, and with it what it held on the server: %s.\n\n%s",
			username, heldByUser(roles, info.WorkspacesEnabled), whatStays))
	}
}

// mostPermissionsNamed is how many of the permissions that a user held
// directly a warning lists. A user gets one for every experiment and every
// registered model it creates.
const mostPermissionsNamed = 20

// holdsAnything reports whether a user holds something that a delete takes
// away: a role it was given, or a permission of its own. A role of the
// server's own that holds nothing is neither. The server keeps such a role
// when the last permission in it is revoked, which is what the destroy of
// every mlflow_user_permission of a configuration leaves.
func holdsAnything(roles []client.Role) bool {
	return slices.ContainsFunc(roles, func(role client.Role) bool {
		return !role.Direct() || len(role.Permissions) > 0
	})
}

// heldByUser says, for the warning of a destroy, what the server deleted
// with a user: the roles it was given, and the permissions it held
// directly, which the server keeps in roles of its own.
func heldByUser(roles []client.Role, withWorkspaces bool) string {
	in := func(workspace string) string {
		if !withWorkspaces {
			return ""
		}
		return fmt.Sprintf(" in the workspace %q", workspace)
	}
	var given, direct []string
	for _, role := range roles {
		if !role.Direct() {
			given = append(given, fmt.Sprintf("%q%s", role.Name, in(role.Workspace)))
			continue
		}
		for _, permission := range role.Permissions {
			direct = append(direct, fmt.Sprintf("%s on the %s %q%s", permission.Permission,
				strings.ReplaceAll(permission.ResourceType, "_", " "), permission.ResourcePattern, in(role.Workspace)))
		}
	}
	var parts []string
	if len(given) > 0 {
		parts = append(parts, numbered(len(given), "role")+" ("+strings.Join(given, ", ")+")")
	}
	if len(direct) > 0 {
		named := direct
		rest := ""
		if len(named) > mostPermissionsNamed {
			named = named[:mostPermissionsNamed]
			rest = fmt.Sprintf(", and %d more", len(direct)-mostPermissionsNamed)
		}
		parts = append(parts, numbered(len(direct), "permission")+" of its own ("+strings.Join(named, ", ")+rest+")")
	}
	return strings.Join(parts, "; ")
}

// numbered renders a count with its noun, in the plural where it is one.
func numbered(count int, noun string) string {
	if count == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", count, noun)
}

// plainWord matches a text that a shell reads as one word, as it is.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// shellWord renders a text as one word of a shell command. A username may
// hold any character, white space and quotes included, and the import
// command of an error is there to be copied.
func shellWord(text string) string {
	if plainWord.MatchString(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

// ImportState takes the name of a user, whole: a name may hold any
// character, a slash included, and a user is in no workspace, so nothing of
// the id is read as one.
func (r *userResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	if length := utf8.RuneCountInString(req.ID); length < 1 || length > maxUsernameLength {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the name of the user, such as alice; got a text of %d characters, and a name has 1 "+
				"to %d. A user is not in a workspace: its import ID is its name alone, and all of it is the name.",
				length, maxUsernameLength))
		return
	}
	if !withoutNUL.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected the name of the user, such as alice; got a text with a "+
			"NUL character in it, which "+nulIsNoName)
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrUsername), req.ID)...)
}
