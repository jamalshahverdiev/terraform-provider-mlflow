package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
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
	_ resource.ResourceWithConfigure      = (*rolePermissionResource)(nil)
	_ resource.ResourceWithImportState    = (*rolePermissionResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*rolePermissionResource)(nil)
	_ resource.ResourceWithValidateConfig = (*rolePermissionResource)(nil)
)

// The attributes of a permission of a role that no other object has.
const (
	attrRoleID          = "role_id"
	attrRoleWorkspace   = "role_workspace"
	attrResourceType    = "resource_type"
	attrResourcePattern = "resource_pattern"
	attrPermission      = "permission"
)

// everyObject is the pattern of a permission for every object of its type.
const everyObject = "*"

// The types whose patterns the provider holds to a form, and the words it
// has a rule for.
const (
	resourceTypeWorkspace       = "workspace"
	resourceTypeExperiment      = "experiment"
	resourceTypeScorer          = "scorer"
	resourceTypeSkill           = "skill"
	resourceTypeRegisteredModel = "registered_model"

	permissionRead   = "READ"
	permissionUse    = "USE"
	permissionManage = "MANAGE"
	// noPermissions is a word every tested release knows and none stores
	// for a role: a role without a permission for an object gives none.
	noPermissions = "NO_PERMISSIONS"
)

// maxResourcePatternLength is what the column of a pattern holds on
// PostgreSQL, on every tested release. No release checks the length itself.
const maxResourcePatternLength = 255

// datedName is a name MLflow has for a value of a permission of a role:
// the type of the objects it is for, or what it lets.
type datedName struct {
	name string
	// since is the row of the capability table that says from which release
	// on a server has the name. It is empty for a name that every supported
	// release has.
	since capability.Feature
}

// roleResourceTypes are the types the tested releases have, in the order
// the server lists them. The three groups that came later came with the
// objects they are for, or, for the parts of an object, with a release of
// their own.
var roleResourceTypes = []datedName{
	{name: "assessment", since: capability.RolePermissionParts},
	{name: resourceTypeExperiment},
	{name: "gateway_endpoint"},
	{name: "gateway_model_definition"},
	{name: "gateway_secret"},
	{name: "logged_model", since: capability.RolePermissionParts},
	{name: "mcp_server", since: capability.MCPServers},
	{name: "mcp_server_version", since: capability.RolePermissionParts},
	{name: "prompt"},
	{name: "prompt_version", since: capability.RolePermissionParts},
	{name: resourceTypeRegisteredModel},
	{name: "registered_model_version", since: capability.RolePermissionParts},
	{name: "review_queue", since: capability.RolePermissionParts},
	{name: "run", since: capability.RolePermissionParts},
	{name: resourceTypeScorer},
	{name: "scorer_version", since: capability.RolePermissionParts},
	{name: resourceTypeSkill, since: capability.Skills},
	{name: "trace", since: capability.RolePermissionParts},
	{name: resourceTypeWorkspace},
}

// rolePermissions are the words the tested releases have for what a
// permission lets its holders do, the weakest first, and then the one that
// takes away what another permission gives.
var rolePermissions = []datedName{
	{name: permissionRead}, {name: permissionUse}, {name: "EDIT"}, {name: permissionManage},
	{name: "DENY", since: capability.RolePermissionDeny},
}

// releasedOn returns, of a list of names, those that the release of a
// server has. Only the release of a row is asked for: what else the row
// needs is what its own objects need. A server that does not tell its
// release is taken to have them all, and answers for itself.
func releasedOn(info capability.ServerInfo, all []datedName) []string {
	names := make([]string, 0, len(all))
	for _, one := range all {
		row, dated := capability.Lookup(one.since)
		if dated && !info.Version.IsZero() && info.Version.Less(row.Since) {
			continue
		}
		names = append(names, one.name)
	}
	return names
}

// laterNames says, for a description, which names of a list an older
// supported release does not have, and from which release on each is there.
func laterNames(all []datedName) string {
	var releases []capability.Version
	names := map[capability.Version][]string{}
	for _, one := range all {
		row, dated := capability.Lookup(one.since)
		if !dated {
			continue
		}
		if _, seen := names[row.Since]; !seen {
			releases = append(releases, row.Since)
		}
		names[row.Since] = append(names[row.Since], one.name)
	}
	slices.SortFunc(releases, capability.Version.Compare)
	parts := make([]string, len(releases))
	for i, release := range releases {
		verb := "need"
		if len(names[release]) == 1 {
			verb = "needs"
		}
		parts[i] = fmt.Sprintf("%s %s MLflow %s or newer", codeList(names[release]), verb, release)
	}
	return strings.Join(parts, "; ")
}

type rolePermissionResource struct {
	data *providerData
}

func newRolePermissionResource() resource.Resource {
	return &rolePermissionResource{}
}

// rolePermissionModel is the state of one permission of a role. No
// configuration gives it a workspace: a permission is in the workspace of
// its role, and the state keeps which one that was, to know the role by.
type rolePermissionModel struct {
	ID              types.Int64  `tfsdk:"id"`
	RoleID          types.Int64  `tfsdk:"role_id"`
	RoleWorkspace   types.String `tfsdk:"role_workspace"`
	ResourceType    types.String `tfsdk:"resource_type"`
	ResourcePattern types.String `tfsdk:"resource_pattern"`
	Permission      types.String `tfsdk:"permission"`
}

func (r *rolePermissionResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_role_permission"
}

func (r *rolePermissionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	everywhere := capability.ServerInfo{}
	resp.Schema = schema.Schema{
		MarkdownDescription: "One permission of a role of MLflow's basic-auth app: what the users who hold the role " +
			"may do with the objects of one type, with all of them or with one. It is in the workspace of its role. " +
			"A role has one permission at most for a type and a pattern.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "Number the server gave the permission. It is not what `terraform import` " +
					"takes: that is the role, the type and the pattern. In another role the permission has another " +
					"one.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			attrRoleID: schema.Int64Attribute{
				Required: true,
				MarkdownDescription: "Id of the role the permission belongs to: the `id` of an `mlflow_role`. It " +
					"changes in place: the permission is added to the new role before it is removed from the role " +
					"that had it.",
				Validators: []validator.Int64{int64validator.AtLeast(1)},
			},
			attrRoleWorkspace: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Workspace of the role, as the server names it: the workspace the permission is " +
					"in. The provider uses it to recognise the role. Nothing moves a role to another workspace, so a " +
					"role that has the id of `role_id` in another one is a role that got the id after the role of " +
					"this permission was deleted, and its permissions are neither taken over, changed nor removed. " +
					"The same holds for a role of the server's own under that id, named `__user_<id>__`, in " +
					"whatever workspace it is: nobody can rename a role into one, and its permissions are what one " +
					"user holds directly.",
				// Terraform plans a replacement as a create of its own, without a
				// state to take a value from. For another role_id, and for one that
				// no plan knows, ModifyPlan leaves the value open again.
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrResourceType: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Type of the objects the permission is for, in lower case as the "+
					"server spells it. The tested MLflow releases have %s; a newer server may have more. Of these, "+
					"%s. `%s` is the workspace of the role itself. **A change replaces the permission.**",
					codeList(releasedOn(everywhere, roleResourceTypes)), laterNames(roleResourceTypes),
					resourceTypeWorkspace),
				Validators:    []validator.String{lowerCaseName{example: resourceTypeRegisteredModel}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrResourcePattern: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("%s; for a `%s` it is `%s` and nothing else. **A change replaces the "+
					"permission.**", patternForms("role"), resourceTypeWorkspace, everyObject),
				Validators: []validator.String{
					notBlank{}, stringvalidator.UTF8LengthAtMost(maxResourcePatternLength),
				},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrPermission: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("What the holders of the role may do, in upper case as the server "+
					"spells it. The tested MLflow releases have %s; a newer server may have more. Of these, %s. A "+
					"`%s` takes `%s` and `%s` and no other. It changes in place.",
					codeList(releasedOn(everywhere, rolePermissions)), laterNames(rolePermissions),
					resourceTypeWorkspace, permissionUse, permissionManage),
				Validators: []validator.String{choiceName{example: permissionRead}},
			},
		},
	}
}

// patternForms says, for the description of a pattern, which objects it
// selects and how it is written for the types that have a form of their
// own. where is what the workspace of the permission is the workspace of.
// The sentence is left open, for what a resource adds to it.
func patternForms(where string) string {
	return fmt.Sprintf("Which objects of the type: `%s` for every one of them, in the workspace of the %s, or the id "+
		"or the name of one, 1 to %d characters, which is what a server on PostgreSQL stores. The server compares it "+
		"exactly: a `%s` beside other characters stands for itself. For an `%s` it is the id as the server gives it "+
		"out, a number without leading zeros; for a `%s` the id of its experiment, a `/` and its name, "+
		"percent-encoded as in a URL where it has other characters than letters, digits, `-`, `.`, `_` and `~`; for a "+
		"`%s` its name, or `@organization/name`", everyObject, where, maxResourcePatternLength, everyObject,
		resourceTypeExperiment, resourceTypeScorer, resourceTypeSkill)
}

func (r *rolePermissionResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// scorerKey reports whether a text is the pattern of a permission for one
// scorer: the id of its experiment as the server gives it out, a slash, and
// the name of the scorer as a URL has it. The server builds the pattern it
// compares with from the name, and compares exactly: a permission for
// "12/my scorer" is stored, and gives nothing for the scorer of that name,
// where "12/my%20scorer" does.
//
// So a name has one spelling, the one the server writes, and nothing else
// is a key. A sequence for a character that the server leaves as it is, as
// in "12/%41bc" for the scorer "Abc", one with a hexadecimal digit in lower
// case, and one for bytes that are no text are each stored and give nothing
// to anybody. What is written is therefore read back to the name, and the
// name written again as the server writes it: the two are the same text, or
// the pattern is none.
func scorerKey(pattern string) bool {
	experiment, written, found := strings.Cut(pattern, "/")
	if !found || written == "" || !experimentIDPattern.MatchString(experiment) {
		return false
	}
	name, err := url.PathUnescape(written)
	return err == nil && utf8.ValidString(name) && scorerNameAsStored(name) == written
}

// scorerNameAsStored writes the name of a scorer as the server writes it
// into the pattern it compares with: the bytes of the name in UTF-8, each
// as a "%" and two hexadecimal digits in upper case but letters, digits and
// "-", ".", "_" and "~", which stay as they are. A "%" of the name is
// written that way too.
func scorerNameAsStored(name string) string {
	var stored strings.Builder
	for i := 0; i < len(name); i++ {
		switch b := name[i]; {
		case b >= 'A' && b <= 'Z', b >= 'a' && b <= 'z', b >= '0' && b <= '9', strings.IndexByte("_.~-", b) >= 0:
			stored.WriteByte(b)
		default:
			fmt.Fprintf(&stored, "%%%02X", b)
		}
	}
	return stored.String()
}

// scorerNameHint says, for a text that is no name of a scorer as the server
// writes it, how the server writes the name that was meant. A text without
// a sequence is a name written as it is. One with sequences may be meant
// either way, as the name they stand for or as a name with a "%" in it, and
// the hint has the pattern of both.
func scorerNameHint(experiment, written string) string {
	const asURL = " The server compares the name as a URL has it: every character but letters, digits, \"-\", \".\", " +
		"\"_\" and \"~\" as a % and two hexadecimal digits in upper case."
	asWritten := experiment + "/" + scorerNameAsStored(written)
	name, err := url.PathUnescape(written)
	switch {
	case err != nil || name == written:
		return fmt.Sprintf("%s For the scorer %q of the experiment %s that is %q.", asURL, written, experiment, asWritten)
	case !utf8.ValidString(name):
		return fmt.Sprintf("%s The sequences of that form in what was written are not the bytes of a text in UTF-8, "+
			"which is what the server writes a name from. For a scorer whose name is %q, with each %% as a part of it, "+
			"the pattern is %q.", asURL, written, asWritten)
	default:
		return fmt.Sprintf("%s What was written has sequences of that form, and is not what the server writes for any "+
			"name. For the scorer %q of the experiment %s, which is how those sequences read, the pattern is %q; for a "+
			"scorer whose name is %q, with each %% as a part of it, it is %q.",
			asURL, name, experiment, experiment+"/"+scorerNameAsStored(name), written, asWritten)
	}
}

// skillKey reports whether a text is what the newest tested release takes
// for one skill: its name, which has no slash, or "@organization/name".
func skillKey(pattern string) bool {
	if organization, name, scoped := strings.Cut(strings.TrimPrefix(pattern, "@"), "/"); strings.HasPrefix(pattern, "@") {
		return scoped && organization != "" && name != "" && !strings.Contains(name, "/")
	}
	return pattern != "" && !strings.Contains(pattern, "/")
}

// rule is one thing that is wrong with a permission whatever the server.
type rule struct {
	attribute       string
	summary, detail string
}

// invalidPattern titles the error for a pattern in a form that the type
// does not have.
const invalidPattern = "Invalid pattern"

// broken returns what is wrong with a permission that every tested release
// refuses, or that it would store as something else or for nothing. A value
// that is not known yet is left for later: the apply looks once more.
func (m rolePermissionModel) broken() []rule {
	var rules []rule
	if isSet(m.Permission) && m.Permission.ValueString() == noPermissions {
		rules = append(rules, rule{attrPermission, "No permission is not a permission of a role", fmt.Sprintf(
			"%s is a word MLflow knows and stores for no role: a role that has no permission for an object gives "+
				"none for it. Take the permission away instead, or on MLflow %s or newer use DENY, which takes away "+
				"what another permission gives.", noPermissions, denySince())})
	}
	return append(rules, brokenTarget(m.ResourceType, m.ResourcePattern, m.Permission)...)
}

// brokenTarget returns what is wrong with what a permission is for,
// whoever holds it: a role, or a single user, whose permissions the server
// keeps in a role of its own and under the same rules.
//
// A pattern is held to what the newest tested release takes, for every
// release. That release stores the id of an experiment as the number it
// is, "077" as "77", which no plan could follow. The older ones store any
// text, and compare it exactly: a pattern in another form is a permission
// for nothing there.
func brokenTarget(resourceType, pattern, permission types.String) []rule {
	if !isSet(resourceType) {
		return nil
	}
	var rules []rule
	one := isSet(pattern) && pattern.ValueString() != everyObject
	switch resourceType.ValueString() {
	case resourceTypeWorkspace:
		if one {
			rules = append(rules, rule{attrResourcePattern, invalidPattern, fmt.Sprintf("A permission of the type "+
				"%s is for the workspace of its role, and its pattern is %q and nothing else; got %q.",
				resourceTypeWorkspace, everyObject, pattern.ValueString())})
		}
		if word := permission.ValueString(); isSet(permission) && word != noPermissions &&
			word != permissionUse && word != permissionManage {
			rules = append(rules, rule{attrPermission, "Invalid permission", fmt.Sprintf("A permission of the type %s "+
				"is %s, which lets its holders into the workspace, or %s, which lets them manage it; got %s.",
				resourceTypeWorkspace, permissionUse, permissionManage, word)})
		}
	case resourceTypeExperiment:
		if one && !experimentIDPattern.MatchString(pattern.ValueString()) {
			rules = append(rules, rule{attrResourcePattern, invalidPattern, fmt.Sprintf("The pattern of a permission "+
				"for one experiment is the id of the experiment as the server gives it out: a number, in digits only "+
				"and without leading zeros; got %q. For every experiment it is %q.", pattern.ValueString(), everyObject)})
		}
	case resourceTypeScorer:
		if one && !scorerKey(pattern.ValueString()) {
			detail := fmt.Sprintf("The pattern of a permission for one scorer is the id of its experiment, as the server "+
				"gives it out, a slash and the name of the scorer, such as 12/relevance; got %q. For every scorer it is "+
				"%q.", pattern.ValueString(), everyObject)
			// With the experiment in its place, what is wrong is how the name
			// is written, and the error can show the way.
			if experiment, name, found := strings.Cut(pattern.ValueString(), "/"); found && name != "" &&
				experimentIDPattern.MatchString(experiment) {
				detail += scorerNameHint(experiment, name)
			}
			rules = append(rules, rule{attrResourcePattern, invalidPattern, detail})
		}
	case resourceTypeSkill:
		if one && !skillKey(pattern.ValueString()) {
			rules = append(rules, rule{attrResourcePattern, invalidPattern, fmt.Sprintf("The pattern of a permission "+
				"for one skill is its name, which has no slash, or @organization/name; got %q. For every skill it is "+
				"%q.", pattern.ValueString(), everyObject)})
		}
	}
	return rules
}

// denySince is the release the permission DENY came with.
func denySince() capability.Version {
	row, _ := capability.Lookup(capability.RolePermissionDeny)
	return row.Since
}

// ValidateConfig refuses what no server takes as it is written, before a
// server is asked.
func (r *rolePermissionResource) ValidateConfig(
	ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse,
) {
	var config rolePermissionModel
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
func (m rolePermissionModel) refusals() diag.Diagnostics {
	var diags diag.Diagnostics
	for _, broken := range m.broken() {
		diags.AddAttributeError(path.Root(broken.attribute), broken.summary,
			broken.detail+" Nothing was sent to the server.")
	}
	return diags
}

// choices are the two values of a permission that MLflow takes from a
// list, each with what the release of the server has. The lists grow with
// the releases: a server newer than the tested ones is left to judge a
// value itself, and a tested one is not sent what its release lacks.
func (m rolePermissionModel) choices(info capability.ServerInfo) []choice {
	return []choice{
		{
			attribute: path.Root(attrResourceType), what: "resource type", value: m.ResourceType,
			known: releasedOn(info, roleResourceTypes),
		},
		{
			attribute: path.Root(attrPermission), what: "permission", value: m.Permission,
			known: releasedOn(info, rolePermissions),
		},
	}
}

// ModifyPlan leaves open what follows from the role where the plan is for
// another role than the state has, or for one that it does not know yet:
// see openWhatFollowsTheRole. And it says in the plan what the release of
// the server does not have: a type or a permission that came with a later
// one. The server would refuse either in the middle of an apply.
func (r *rolePermissionResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		// A destroy plans nothing.
		return
	}
	if !req.State.Raw.IsNull() {
		// Before anything that needs the server: a plan that is made while
		// the provider block waits for values of this apply is a plan too.
		openWhatFollowsTheRole(ctx, req, resp, r.data, attrID)
	}
	if !r.data.configured() {
		// Without a client the provider block waits for values of this apply,
		// and what only the server can tell stays open.
		return
	}
	var planned rolePermissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &planned)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if req.State.Raw.IsNull() {
		// A permission that is yet to be created may belong to a server that
		// the same apply starts. Terraform plans it once more during the
		// apply, right before the create.
		if err := r.data.unanswered(ctx); err != nil {
			resp.Diagnostics.AddWarning("The MLflow server does not answer yet",
				fmt.Sprintf("%s.\n\nThe plan goes on without the server, which may be one that this apply starts: "+
					"what the server refuses of this configuration is reported when the role permission is created.", err))
			return
		}
	}
	_, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	planChoices(info, resp, planned.choices(info)...)
}

// rolePermissionState is the state for a permission as the server returned
// it, in the workspace that the server names for its role.
func rolePermissionState(permission client.RolePermission, role client.Role) rolePermissionModel {
	return rolePermissionModel{
		ID:              types.Int64Value(int64(permission.ID)),
		RoleID:          types.Int64Value(int64(permission.RoleID)),
		RoleWorkspace:   types.StringValue(role.Workspace),
		ResourceType:    types.StringValue(permission.ResourceType),
		ResourcePattern: types.StringValue(permission.ResourcePattern),
		Permission:      types.StringValue(permission.Permission),
	}
}

// permissionOf finds the permission of the state among those of its role,
// which is the one way to read it: the server has no call for a single
// permission. It is found by its type and its pattern, of which a role has
// one at most: that is the permission the state means, under whatever id.
// The id is no help. One that is gone, or that a permission for another
// type or pattern has, is what a permission leaves that somebody removed,
// on SQLite the next one gets its id, and after an import there is none to
// begin with. So the id of the state follows what is found here, and an
// update and a delete name the id that this read gave.
func (m rolePermissionModel) permissionOf(role client.Role) (client.RolePermission, bool) {
	resourceType, pattern := m.ResourceType.ValueString(), m.ResourcePattern.ValueString()
	index := slices.IndexFunc(role.Permissions, func(permission client.RolePermission) bool {
		return permission.ResourceType == resourceType && permission.ResourcePattern == pattern
	})
	if index < 0 {
		return client.RolePermission{}, false
	}
	return role.Permissions[index], true
}

// underAnotherID says why an update does not go to a permission that the
// read before it found under another id than the state has. Somebody
// removed the permission and added it again since the state was read, which
// a plan that was made without a refresh, or one that was saved, does not
// know of. Such a plan has the id of the state, the state after the update
// would have the id of today, and both CLIs report a state that is not the
// planned one as a fault of the provider, after the change was made. So
// nothing is sent, and nothing is lost by that: the read before the next
// plan finds the permission under the id it has. A plan that is made
// without a refresh once more has the id of the state once more, and ends
// here again, so the sentence names the refresh.
//
// whose names the permission in the sentence, and undone is what happened
// to it, in the words of its resource. A state without an id is what a
// create leaves that could not be read back, and its plan has none either.
func underAnotherID(kept types.Int64, found int64, whose, undone string) (detail string, another bool) {
	const planAgain = "Nothing was changed. Plan again, with the refresh that a plan has unless it is given " +
		"`-refresh=false`: the read before that plan finds the permission under the id it has, and the change goes " +
		"to that one."
	switch {
	case kept.IsNull():
		return fmt.Sprintf("The permission of %s has the id %d on the server, and the Terraform state has no id for it: "+
			"it was not read since it was created. %s", whose, found, planAgain), true
	case kept.ValueInt64() != found:
		return fmt.Sprintf("The permission of %s has the id %d on the server, and the Terraform state has the id %d for "+
			"it: it was %s again since the state was read. %s", whose, found, kept.ValueInt64(), undone, planAgain), true
	default:
		return "", false
	}
}

// anotherRole reports whether a role that the server has under the role_id
// of the state is not the role the permission was created for: see
// notTheRoleKept. What such a role holds for the type and the pattern is a
// permission of somebody else: every workspace that the server creates gets
// roles with a permission for the workspace itself.
func (m rolePermissionModel) anotherRole(role client.Role) bool {
	return notTheRoleKept(m.RoleWorkspace, role)
}

// notTheRoleKept reports whether a role that the server has under an id is
// not the role that a state kept the workspace of. A database may give the
// id of a role that was deleted to the next one, and SQLite does. Nothing
// moves a role to another workspace, so a role in another one than the
// state has is such a role, and what it has, its permissions and its
// holders, belongs to somebody else. So is a role of the server's own, in
// whatever workspace: no state is about one, and no role becomes one (see
// givenAgain), and what it has is what one user holds directly. Any other
// role that took the id in the same workspace cannot be told from the role
// of the state, as for mlflow_role. A state without the workspace is one
// that an import has not completed yet, whose read refuses a role of the
// server's own before it asks this.
func notTheRoleKept(kept types.String, role client.Role) bool {
	return role.Direct() || isSet(kept) && kept.ValueString() != role.Workspace
}

// anotherRolePermissionSummary titles what is said of such a role.
const anotherRolePermissionSummary = "The role of the permission is another one than the one in the state"

// anotherRoleText says what the server holds under the role_id of the
// state, and how it came to. What the operation does about it follows the
// text.
func (m rolePermissionModel) anotherRoleText(role client.Role) string {
	return fmt.Sprintf("The server has a role with the id %d in the workspace %q, named %q, and the Terraform state "+
		"has a permission for %s of the role with that id in the workspace %q. %s",
		role.ID, role.Workspace, role.Name, m.target(), m.RoleWorkspace.ValueString(),
		givenAgain(role, ", which deleted this permission with it"))
}

// importID is what `terraform import` takes for the permission.
func (m rolePermissionModel) importID() string {
	return fmt.Sprintf("%d/%s/%s", m.RoleID.ValueInt64(), m.ResourceType.ValueString(), m.ResourcePattern.ValueString())
}

// target names what a permission is for, in a sentence.
func (m rolePermissionModel) target() string {
	return rolePermissionTarget(m.ResourceType.ValueString(), m.ResourcePattern.ValueString())
}

// rolePermissionTarget names the objects of a type that a pattern selects.
// A permission of the type workspace is for the workspace of the role, and
// its pattern, which is always "*", names nothing.
func rolePermissionTarget(resourceType, pattern string) string {
	noun := strings.ReplaceAll(resourceType, "_", " ")
	switch {
	case resourceType == resourceTypeWorkspace:
		return "the workspace"
	case pattern == everyObject:
		return "every " + noun
	default:
		return fmt.Sprintf("the %s %q", noun, pattern)
	}
}

// adding is the operation that adds a permission to a role, in whose words
// its refusals are told: a create, or the update that moves a permission to
// another role. After a create that failed there is no permission and none
// in the state. After a move that failed before the permission was added
// the permission of the state is as it was, on the server and in the state.
type adding struct {
	// summary titles an error that has no title of its own.
	summary string
	// nothing says that the server holds what it held before.
	nothing string
	// moved says that the operation is the update.
	moved bool
}

var (
	addingForACreate = adding{summary: "Cannot create the role permission", nothing: "Nothing was created."}
	addingForAMove   = adding{summary: "Cannot change the role permission", nothing: "Nothing was changed.", moved: true}
)

// removeRequest writes the request that takes a permission away from a
// role, for an error that has to leave it to its reader.
func removeRequest(id int64) string {
	return fmt.Sprintf(`DELETE /api/3.0/mlflow/roles/permissions/remove with the body {"role_permission_id":%d}`, id)
}

// roleToAddTo reads the role that a permission is to be added to, before
// anything is sent. The server lets a permission be added to a role of its
// own, in which it keeps what one user holds directly, and the provider
// does not: see serversOwnRole.
func roleToAddTo(ctx context.Context, mlflow *client.Client, id int64, how adding) (client.Role, diag.Diagnostic) {
	role, err := mlflow.GetRole(ctx, id)
	switch {
	case client.IsNotFound(err):
		return role, diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role does not exist",
			noSuchRole(id, how.nothing))
	case err != nil:
		return role, diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("The provider reads the role of a permission "+
			"before it adds the permission, and that failed: %s\n\n%s",
			sentence(roleFailure(rolePermissionKind, err, workspaceOfProvider)), how.nothing))
	case role.Direct():
		return role, diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role is one of the server's own",
			serversOwnRole(role)+" "+how.nothing)
	}
	return role, nil
}

// Create adds the permission to its role, which it reads first: see add.
func (r *rolePermissionResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan rolePermissionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals()...)
	if resp.Diagnostics.HasError() {
		return
	}
	stored, refusal, readErr := plan.add(ctx, mlflow, info, addingForACreate)
	if refusal != nil {
		resp.Diagnostics.Append(refusal)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, stored)...)
	if readErr != nil {
		// The permission exists. Without it in the state the next apply
		// would be told that the role has one already.
		resp.Diagnostics.AddError("The role permission was created and could not be read",
			fmt.Sprintf("The permission for %s was added to the role with the id %d, and reading it back failed: %s\n\n"+
				"It is in the Terraform state. %s", plan.target(), plan.RoleID.ValueInt64(),
				roleFailure(rolePermissionKind, readErr, workspaceOfProvider), taintedNote))
		return
	}
	resp.Diagnostics.Append(plan.storedAs(stored, taintedNote)...)
}

// storedAs says that the server stored another pattern than the one it was
// sent, which is another permission than the plan was for. ending is what
// follows for the resource, in the words of the operation.
func (m rolePermissionModel) storedAs(stored rolePermissionModel, ending string) diag.Diagnostics {
	var diags diag.Diagnostics
	if sent, kept := m.ResourcePattern.ValueString(), stored.ResourcePattern.ValueString(); sent != kept {
		diags.AddAttributeError(path.Root(attrResourcePattern), "The server stored another pattern",
			fmt.Sprintf("The permission was added with the pattern %q, and the server stored it as %q. The Terraform "+
				"state has what the server holds. Write the pattern as the server stores it. %s", sent, kept, ending))
	}
	return diags
}

// add adds the permission of a plan to its role, for a create, and returns
// the state for it: see addTo. The role is read first. The server lets a
// permission be added to a role of its own, in which it keeps what one user
// holds directly, and the provider does not: see roleToAddTo.
func (m rolePermissionModel) add(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, how adding,
) (stored rolePermissionModel, refusal diag.Diagnostic, readErr error) {
	role, refusal := roleToAddTo(ctx, mlflow, m.RoleID.ValueInt64(), how)
	if refusal != nil {
		return stored, refusal, nil
	}
	return m.addTo(ctx, mlflow, info, role, how)
}

// addTo adds the permission of a plan to its role, which the caller read,
// for a create and for the first half of a move. It returns the state for
// the permission: the permission as its role lists it afterwards. A refusal
// says why nothing was added. Where the permission was added and its role
// could not be read after that, the state is the permission as the answer
// to the add had it, in the workspace that the role had before, and the
// error of that read comes with it.
func (m rolePermissionModel) addTo(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, role client.Role, how adding,
) (stored rolePermissionModel, refusal diag.Diagnostic, readErr error) {
	roleID := m.RoleID.ValueInt64()
	created, err := mlflow.AddRolePermission(ctx, roleID, m.ResourceType.ValueString(),
		m.ResourcePattern.ValueString(), m.Permission.ValueString())
	if err != nil {
		return stored, rolePermissionAddFailure(ctx, mlflow, info, m, err, how), nil
	}
	after, err := mlflow.GetRole(ctx, roleID)
	if err != nil {
		return rolePermissionState(created, role), nil, err
	}
	if found, has := rolePermissionState(created, after).permissionOf(after); has {
		created = found
	}
	return rolePermissionState(created, after), nil, nil
}

// noSuchRole is the error for a role_id the server has no role for. nothing
// says, in the words of the operation, that the server holds what it held.
func noSuchRole(roleID int64, nothing string) string {
	return fmt.Sprintf("The server has no role with the id %d, which is what %s names. %s", roleID, attrRoleID, nothing)
}

// rolePermissionAddFailure turns the error of an add into a diagnostic.
// Three answers leave open what the role holds for the type and the
// pattern: one is there already, the answer was lost, or the database
// refused something. For each the role is read before anything is said,
// nothing the server said is repeated where it has the words of a database
// in it, and nothing is taken over: the provider cannot tell a permission
// that its own request made from one that was there before.
//
// What there is to do about a permission that is there depends on the
// operation. A create names the command that imports it. A move cannot
// import: its resource is in the state, with the role it had. So it names
// the request that removes the permission, after which the next apply adds
// it.
func rolePermissionAddFailure(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, plan rolePermissionModel, cause error,
	how adding,
) diag.Diagnostic {
	what := rolePermissionKind
	roleID := plan.RoleID.ValueInt64()
	taken, ambiguous, refused := client.IsAlreadyExists(cause), client.IsAmbiguousWrite(cause), client.IsBadRequest(cause)
	switch {
	case client.IsNotFound(cause):
		return diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role does not exist",
			noSuchRole(roleID, how.nothing))
	case client.IsInvalidParameter(cause):
		// MLflow's own sentence, which lists what the release takes.
		detail := what.explain(cause, workspaceOfProvider)
		if strange := strangeChoices(plan.choices(info)...); strange != "" {
			detail = sentence(detail) + "\n\n" + strange
		}
		return diag.NewErrorDiagnostic(how.summary, detail)
	case !taken && !ambiguous && !refused:
		return diag.NewErrorDiagnostic(how.summary, roleFailure(what, cause, workspaceOfProvider))
	}
	said := sentence(what.explain(cause, workspaceOfProvider))
	if refused {
		// Without the words of the database.
		said = "The database of the MLflow server refused to store the permission."
	}
	const kept = "Nothing else was sent, and the Terraform state keeps the role it had."
	command := what.importCommand(shellWord(plan.importID()))
	role, err := mlflow.GetRole(ctx, roleID)
	existing, found := plan.permissionOf(role)
	switch {
	case client.IsNotFound(err):
		return diag.NewAttributeErrorDiagnostic(path.Root(attrRoleID), "The role does not exist",
			noSuchRole(roleID, how.nothing))
	case err != nil && taken && how.moved:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("The server answered that the role with the id %d already "+
			"has a permission for %s. The provider then read the role, to say which permission that is, and that "+
			"failed: %s\n\n%s To have this resource add the permission, remove the one that is there on the server "+
			"and apply again.", roleID, plan.target(), sentence(roleFailure(what, err, workspaceOfProvider)), kept))
	case err != nil && taken:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("The server answered that the role with the id %d already "+
			"has a permission for %s. The provider then read the role, to say how to import that permission, and "+
			"that failed: %s", roleID, plan.target(), roleFailure(what, err, workspaceOfProvider)))
	case err != nil && how.moved:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("%s\n\nThe provider then read the role with the id %d, to "+
			"see whether the request was applied, and that failed too: %s\n\n%s If the role has a permission for %s "+
			"now, remove it on the server before the next apply, which adds it again.",
			said, roleID, sentence(roleFailure(what, err, workspaceOfProvider)), kept, plan.target()))
	case err != nil:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("%s\n\nThe provider then read the role with the id %d, to "+
			"see whether the request was applied, and that failed too: %s\n\nIf the role has a permission for %s "+
			"now, import it before the next apply, or remove it on the server:\n\n  %s\n\n%s",
			said, roleID, sentence(roleFailure(what, err, workspaceOfProvider)), plan.target(), command,
			importCommandNote))
	case !found && taken:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("The server answered that the role %q already has a "+
			"permission for %s, and the role has none when it is read: it may have been removed in between. Apply "+
			"again.", role.Name, plan.target()))
	case !found && refused:
		return diag.NewErrorDiagnostic(how.summary, said+" A value of the permission is then what the database does not "+
			"take, for example a pattern that is too long for its column. The role has no such permission.")
	case !found:
		return diag.NewErrorDiagnostic(how.summary, fmt.Sprintf("%s\n\nThe role %q has no permission for %s, so the "+
			"request was not applied. Apply again.", said, role.Name, plan.target()))
	case taken && how.moved:
		return diag.NewErrorDiagnostic("The role permission already exists", fmt.Sprintf("The role %q, with the id "+
			"%d, already has a permission for %s: %s, with the id %d. A role has one permission for a type and a "+
			"pattern, whatever it lets. The provider does not take over a permission it did not create. %s To have "+
			"this resource add the permission, remove the one that is there on the server and apply again:\n\n  %s",
			role.Name, roleID, plan.target(), existing.Permission, int64(existing.ID), kept,
			removeRequest(int64(existing.ID))))
	case taken:
		return diag.NewErrorDiagnostic("The role permission already exists", fmt.Sprintf("The role %q, with the id "+
			"%d, already has a permission for %s: %s, with the id %d. A role has one permission for a type and a "+
			"pattern, whatever it lets. The provider does not take over a permission it did not create. To manage "+
			"this one, import it:\n\n  %s\n\n%s",
			role.Name, roleID, plan.target(), existing.Permission, int64(existing.ID), command, importCommandNote))
	case how.moved:
		return diag.NewErrorDiagnostic("The change of the role permission was not confirmed", fmt.Sprintf("%s\n\n"+
			"The role %q, with the id %d, has a permission for %s now: %s, with the id %d. The provider cannot tell "+
			"whether this request created it or whether it was there before, and takes over nothing on a guess. %s "+
			"Remove it on the server before the next apply, which adds it again:\n\n  %s",
			said, role.Name, roleID, plan.target(), existing.Permission, int64(existing.ID), kept,
			removeRequest(int64(existing.ID))))
	default:
		return diag.NewErrorDiagnostic("The creation of the role permission was not confirmed", fmt.Sprintf("%s\n\n"+
			"The role %q, with the id %d, has a permission for %s now: %s, with the id %d. The provider cannot tell "+
			"whether this request created it or whether it was there before, and takes over nothing on a guess. If "+
			"this run created it, import it, or remove it on the server before the next apply:\n\n  %s\n\n%s",
			said, role.Name, roleID, plan.target(), existing.Permission, int64(existing.ID), command, importCommandNote))
	}
}

// Read finds the permission among those of its role. A role that is gone
// took its permissions along; a refusal is never that.
func (r *rolePermissionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state rolePermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, _, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	roleID := state.RoleID.ValueInt64()
	// Only an import leaves the id open: this is the read that completes
	// it.
	imported := state.ID.IsNull()
	origin := workspaceOfState
	if imported {
		origin = workspaceOfImportID
	}
	role, err := mlflow.GetRole(ctx, roleID)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the role itself, that it
		// does not exist, and it deletes a role with its permissions.
		tflog.Info(ctx, "the role of the permission no longer exists, and the permission leaves the state",
			map[string]any{attrRoleID: roleID})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the role permission", roleFailure(rolePermissionKind, err, origin))
		return
	case imported && role.Direct():
		resp.Diagnostics.AddError("The role is one of the server's own", serversOwnRole(role)+" Nothing was imported.")
		return
	case state.anotherRole(role):
		// What this role holds for the type and the pattern is not the
		// permission of the state, and is not read as it.
		resp.Diagnostics.AddWarning(anotherRolePermissionSummary, state.anotherRoleText(role)+createAfterAnotherRole(role))
		resp.State.RemoveResource(ctx)
		return
	}
	permission, found := state.permissionOf(role)
	if !found {
		tflog.Info(ctx, "the role no longer has the permission, which leaves the state", map[string]any{
			attrRoleID: roleID, attrResourceType: state.ResourceType.ValueString(),
			attrResourcePattern: state.ResourcePattern.ValueString(),
		})
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, rolePermissionState(permission, role))...)
}

// Update changes what the permission lets, and the role it belongs to:
// see move for another role_id.
//
// For the role of the state, the request names the permission by its id and
// nothing else, and an id may have gone to another permission since the
// plan was made: of another role, with the id of the role, on a server
// whose database gives ids out again. So the role is read first. The update
// goes to the permission that the role of the state has for the type and
// the pattern, under the id that this read gave, or nowhere. And it goes
// nowhere when that id is not the one of the state: see underAnotherID.
//
// Where the role has the permission as the plan says, nothing is sent. A
// plan of a role_id that it knows gets there only when somebody made that
// change on the server behind it. The plan of a role_id that is known after
// apply does, when the id turns out to be the one from before: that of a
// role that a data source looks up after a resource of the same plan
// changed. Both CLIs plan the resource once more by then, and leave out the
// apply of a plan that is the state, so neither gets here that way. It is
// what the protocol lets a client ask for.
func (r *rolePermissionResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state rolePermissionModel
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
	if r.data.onAnotherRole(plan.RoleID, state.RoleID, state.RoleWorkspace, plan.RoleWorkspace) {
		r.move(ctx, mlflow, info, plan, state, resp)
		return
	}
	what := rolePermissionKind
	const (
		summary = "Cannot change the role permission"
		gone    = "\n\nThe permission was removed on the server since the plan was made. Plan again: it will be planned to " +
			"be created."
	)
	roleID := state.RoleID.ValueInt64()
	role, err := mlflow.GetRole(ctx, roleID)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError(summary, sentence(what.explain(err, workspaceOfState))+"\n\nThe role was deleted on "+
			"the server since the plan was made, and its permissions with it. Plan again: the permission will be "+
			"planned to be created.")
		return
	case err != nil:
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The provider reads the role of a permission before it changes "+
			"the permission, and that failed: %s\n\nNothing was changed.",
			sentence(roleFailure(what, err, workspaceOfState))))
		return
	case state.anotherRole(role):
		resp.Diagnostics.AddError(anotherRolePermissionSummary, state.anotherRoleText(role)+" Nothing was changed. Plan "+
			"again: the resource leaves the state.")
		return
	}
	current, found := state.permissionOf(role)
	if !found {
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The role %q has no permission for %s any more.%s",
			role.Name, state.target(), gone))
		return
	}
	if detail, another := underAnotherID(state.ID, int64(current.ID),
		fmt.Sprintf("the role %q for %s", role.Name, state.target()), "removed and added"); another {
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	if current.Permission == plan.Permission.ValueString() {
		resp.Diagnostics.Append(resp.State.Set(ctx, rolePermissionState(current, role))...)
		return
	}
	err = mlflow.SetRolePermission(ctx, int64(current.ID), plan.Permission.ValueString())
	switch {
	case err == nil:
	case client.IsNotFound(err):
		resp.Diagnostics.AddError(summary, sentence(what.explain(err, workspaceOfState))+gone)
		return
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.AddError("The change of the role permission was not confirmed",
			sentence(what.explain(err, workspaceOfState))+"\n\nThe Terraform state was not changed. Apply again: an "+
				"update sets a value, so it does no harm when it arrives twice.")
		return
	case client.IsInvalidParameter(err):
		detail := what.explain(err, workspaceOfState)
		if strange := strangeChoices(plan.choices(info)...); strange != "" {
			detail = sentence(detail) + "\n\n" + strange
		}
		resp.Diagnostics.AddError(summary, detail)
		return
	default:
		resp.Diagnostics.AddError(summary, roleFailure(what, err, workspaceOfState))
		return
	}
	role, err = mlflow.GetRole(ctx, roleID)
	if err != nil {
		resp.Diagnostics.AddError("The role permission was changed and could not be read",
			roleFailure(what, err, workspaceOfState))
		return
	}
	permission, found := state.permissionOf(role)
	if !found {
		resp.Diagnostics.AddError(summary, fmt.Sprintf("The permission was changed, and the role %q does not have it "+
			"when it is read.%s", role.Name, gone))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, rolePermissionState(permission, role))...)
}

// movedPermissionLeftSummary titles the error of a move that added the
// permission to the role of the plan and did not remove it from the role
// that had it before.
const movedPermissionLeftSummary = "The permission was added to the role, and the role that had it before still has it"

// move adds the permission to another role and removes it from the one it
// belonged to, with what the plan says it lets, which may be something else
// than before. The new one is added first, so that the holders of the two
// roles never hold less in between than before or after: an apply that
// stops between the two leaves both roles with the permission, and never
// both without it.
//
// Before anything is sent, the new role is asked what a create asks of it
// (roleToAddTo), and the role of the state is read as a destroy reads it
// (roleOrGone). The second says nothing of the permission yet. It is asked
// that early for the user who manages the workspace of the new role and not
// the one of the role of the state: the server lets such a user add the
// permission and refuses it the role that has the old one, which would then
// be left where the provider's user cannot remove it. A role that is gone
// then, or another role than the one of the state, is one that the move has
// nothing to remove from, and is not asked for again.
//
// As soon as the new role has the permission, the state is that permission,
// also when what follows fails: read under the old role_id, the next plan
// would add what is there.
//
// The old one is removed as a destroy removes it (remove), and its role is
// read for that once more, after the add: the id under which the permission
// is removed is the one of that read, and not of the one before the add. A
// database that gives an id out again, as SQLite does, gives the id of a
// permission that somebody removed to the next one, which is the one that
// this update adds: an id that was read before the add could be that of the
// new permission by the time it is removed. What is left of the old one
// after a failure is said in an error that names the request which removes
// it, because the plan after it is empty and nothing else will say it.
func (r *rolePermissionResource) move(
	ctx context.Context, mlflow *client.Client, info capability.ServerInfo, plan, state rolePermissionModel,
	resp *resource.UpdateResponse,
) {
	how := addingForAMove
	from, to := state.RoleID.ValueInt64(), plan.RoleID.ValueInt64()
	role, refusal := roleToAddTo(ctx, mlflow, to, how)
	if refusal != nil {
		resp.Diagnostics.Append(refusal)
		return
	}
	// A role that this provider deleted since it was configured went with
	// its permissions. Whatever has its id now is another role, and nothing
	// is asked of it or removed from it.
	there, another := false, ""
	if !r.data.deletedRole(state.RoleID, state.RoleWorkspace) {
		old, gone, err := roleOrGone(ctx, mlflow, from, state.RoleWorkspace)
		switch {
		case gone:
			// The ordinary case of a role that the same apply replaced: both
			// CLIs destroy the old role first, which takes its permissions
			// along.
		case err != nil:
			resp.Diagnostics.AddError(how.summary, fmt.Sprintf("The provider reads the role that has a permission before "+
				"it adds the permission to another role, and that failed: %s\n\n%s",
				sentence(roleFailure(rolePermissionKind, err, workspaceOfState)), how.nothing))
			return
		case state.anotherRole(old):
			another = state.anotherRoleText(old) + " Nothing was removed."
		default:
			there = true
		}
	}
	stored, refusal, readErr := plan.addTo(ctx, mlflow, info, role, how)
	if refusal != nil {
		resp.Diagnostics.Append(refusal)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, stored)...)
	if readErr != nil {
		resp.Diagnostics.AddError("The role permission was changed and could not be read",
			fmt.Sprintf("The permission for %s was added to the role with the id %d, and reading it back failed: %s\n\n"+
				"The Terraform state has the permission as the server confirmed it. Plan again: the read before that "+
				"plan has what the server holds.", plan.target(), to,
				sentence(roleFailure(rolePermissionKind, readErr, workspaceOfProvider))))
	} else {
		resp.Diagnostics.Append(plan.storedAs(stored, "The next plan shows the difference.")...)
	}
	id, left := int64(0), ""
	if there {
		// The state of this resource is about the new role from here on, and
		// a refusal says nothing of how to get rid of it.
		another, id, left = state.remove(ctx, mlflow, workspaceOfProvider)
	}
	switch {
	case another != "":
		resp.Diagnostics.AddWarning(rolePermissionGoneSummary, another)
	case left != "":
		request := removeRequest(id)
		if id == 0 {
			request = fmt.Sprintf("DELETE /api/3.0/mlflow/roles/permissions/remove with the body "+
				`{"role_permission_id":<id>}, where <id> is the id that the role with the id %d lists for the permission`, from)
		}
		resp.Diagnostics.AddError(movedPermissionLeftSummary, fmt.Sprintf("%s\n\nThe permission for %s was added to the "+
			"role with the id %d, which is the permission that the Terraform state has now. It was to be removed from "+
			"the role with the id %d after that. The next plan is empty and nothing else will say this, so unless that "+
			"role is to keep the permission, remove it on the server:\n\n  %s",
			sentence(left), plan.target(), to, from, request))
	}
}

// rolePermissionGoneSummary titles what is said where the permission of a
// state is not removed because the role under its role_id is another one.
const rolePermissionGoneSummary = "The role permission was gone already"

// remove takes the permission of a state away from its role, for a destroy
// and for the second half of a move.
//
// The role is read first, for the reason Update reads it: the request names
// an id, which may be that of a permission of another role by now. What is
// removed is the permission that the role of the state has for the type and
// the pattern, under the id that this read gave. Where that role or that
// permission is gone, there is nothing to do, and where the role under the
// id is another one, nothing is done and another says so.
//
// left is what is wrong where the permission may still be there, and id the
// one it has, where the role was read. Two answers do not say what became
// of the permission: a write whose answer was lost, and the refusal of the
// basic-auth app, which is also its answer for a permission that is gone. A
// read of the role tells, and without one nothing is said of what the
// server holds.
func (m rolePermissionModel) remove(
	ctx context.Context, mlflow *client.Client, origin workspaceOrigin,
) (another string, id int64, left string) {
	what := rolePermissionKind
	roleID := m.RoleID.ValueInt64()
	role, gone, err := roleOrGone(ctx, mlflow, roleID, m.RoleWorkspace)
	switch {
	case gone:
		// The server deletes a role with its permissions.
		return "", 0, ""
	case err != nil:
		return "", 0, fmt.Sprintf("The provider reads the role of a permission before it removes the permission, and "+
			"that failed: %s\n\nNothing was removed.", sentence(roleFailure(what, err, origin)))
	case m.anotherRole(role):
		return m.anotherRoleText(role) + " Nothing was removed.", 0, ""
	}
	current, found := m.permissionOf(role)
	if !found {
		return "", 0, ""
	}
	id = int64(current.ID)
	err = mlflow.RemoveRolePermission(ctx, id)
	if err == nil || client.IsNotFound(err) {
		return "", id, ""
	}
	detail := roleFailure(what, err, origin)
	if !client.IsAmbiguousWrite(err) && !client.IsPermissionDenied(err) {
		return "", id, detail
	}
	after, went, readErr := roleOrGone(ctx, mlflow, roleID, m.RoleWorkspace)
	_, kept := m.permissionOf(after)
	switch {
	case went, readErr == nil && (!kept || m.anotherRole(after)):
		return "", id, ""
	case readErr != nil:
		return "", id, fmt.Sprintf("%s\n\nWhether the permission is removed is not known, because reading its role "+
			"failed too: %s", sentence(detail), roleFailure(what, readErr, origin))
	default:
		return "", id, sentence(detail) + "\n\nThe permission is still there."
	}
}

// Delete removes the permission from its role, which it reads first: see
// remove.
func (r *rolePermissionResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state rolePermissionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, _, diags := r.data.server(ctx, capability.Roles)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	another, _, left := state.remove(ctx, mlflow, workspaceOfState)
	switch {
	case another != "":
		resp.Diagnostics.AddWarning(rolePermissionGoneSummary, another)
	case left != "":
		resp.Diagnostics.AddError("Cannot delete the role permission", left)
	}
}

// ImportState takes "<role_id>/<resource_type>/<resource_pattern>": what
// the server holds unique, and what somebody who looks at a role can write
// down. The pattern comes last and is taken whole, because it may have a
// slash in it. There is no workspace in front: a permission is in the
// workspace of its role, and the id of the role is a number, which the
// name of a workspace in its place is not.
func (r *rolePermissionResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts := strings.SplitN(req.ID, "/", 3)
	if len(parts) != 3 || !roleID.MatchString(parts[0]) || !lowerCaseNamePattern.MatchString(parts[1]) || parts[2] == "" {
		resp.Diagnostics.AddError("Invalid import ID", invalidRolePermissionImportID(req.ID))
		return
	}
	id, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", invalidRolePermissionImportID(req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrRoleID), id)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrResourceType), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrResourcePattern), parts[2])...)
}

func invalidRolePermissionImportID(id string) string {
	return fmt.Sprintf("Expected <role_id>/<resource_type>/<resource_pattern>, such as 5/registered_model/fraud-detector "+
		"or '5/experiment/*'; got %q. The id of the role comes first and is a number, the type is in lower case, and "+
		"the pattern comes last and is taken whole, a slash in it included. A permission is in the workspace of its "+
		"role, so its import ID has no workspace in front.", id)
}
