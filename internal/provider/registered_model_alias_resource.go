package provider

import (
	"context"
	"fmt"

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
	_ resource.ResourceWithConfigure   = (*registeredModelAliasResource)(nil)
	_ resource.ResourceWithImportState = (*registeredModelAliasResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*registeredModelAliasResource)(nil)
)

// The attributes of an alias that the code names more than once.
const (
	attrAlias                  = "alias"
	attrVersion                = "version"
	attrModelCreationTimestamp = "model_creation_timestamp"
)

type registeredModelAliasResource struct {
	data *providerData
}

func newRegisteredModelAliasResource() resource.Resource {
	return &registeredModelAliasResource{}
}

// registeredModelAliasModel has no id. An alias is the pair of its model's
// name and its own, in a workspace, and all three are attributes already:
// an id would repeat them in one string and say nothing new. The name of a
// model is free again once the model is deleted, so the state also keeps
// when the model was created: that tells the alias of this resource from
// the alias of a model that took the name.
type registeredModelAliasModel struct {
	Name                   types.String `tfsdk:"name"`
	Alias                  types.String `tfsdk:"alias"`
	Version                types.Int64  `tfsdk:"version"`
	Workspace              types.String `tfsdk:"workspace"`
	ModelCreationTimestamp types.Int64  `tfsdk:"model_creation_timestamp"`
}

func (r *registeredModelAliasResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_registered_model_alias"
}

func (r *registeredModelAliasResource) Schema(
	_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An alias of a registered model: a name such as `champion` that points to one " +
			"version of the model, so that what loads `models:/<model>@champion` gets that version. Changing " +
			"`version` moves the alias in place, which makes the promotion of a version a reviewed change. " +
			"The version has to exist; versions are registered by training code and are not managed here.",
		Attributes: map[string]schema.Attribute{
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Name of the registered model the alias belongs to. Refer to the model of " +
					"this configuration as `mlflow_registered_model.<name>.name`, so that Terraform creates the " +
					"model first. **Changing it replaces the alias**, also when the model itself is renamed: see " +
					"\"Renaming the model\".",
				Validators:    []validator.String{modelName{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrAlias: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("The alias, unique in its model and case-sensitive. 1 to %d "+
					"characters, of letters, digits, `_` and `-`. MLflow keeps `latest`, in any spelling of upper "+
					"and lower case, for the newest version, and `v` followed by digits, such as `v1`, for the "+
					"version numbers: neither can be an alias. **Changing it replaces the alias.**", maxAliasLength),
				Validators:    []validator.String{aliasName{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrVersion: schema.Int64Attribute{
				Required: true,
				MarkdownDescription: "The version of the model the alias points to, a whole number from 1. The " +
					"version has to exist. Changing it moves the alias in place.",
				Validators: []validator.Int64{int64validator.AtLeast(1)},
			},
			attrWorkspace: workspaceAttribute("Workspace of the registered model, on a server that runs with " +
				"workspaces. Unset, it is the workspace of the provider configuration, or the server's " +
				"`default` workspace. For a model that names its workspace, set this to " +
				"`mlflow_registered_model.<name>.workspace`. The state keeps the workspace, and the alias is " +
				"always read and changed there. **A change of this attribute, or of the provider's workspace " +
				"while this attribute is unset, replaces the alias.** A server without workspaces shows " +
				"`default`, and any other value is an error there."),
			attrModelCreationTimestamp: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "When the registered model of the alias was created, in milliseconds since " +
					"the Unix epoch. A rename of the model keeps it. The provider uses it to recognise the model: " +
					"a model of the same name with another creation timestamp is one that somebody created after " +
					"deleting the model of this alias, and its aliases are not taken over.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *registeredModelAliasResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan settles what only the server can tell: whether there are
// workspaces at all, and with them which workspace an alias without one in
// its configuration belongs to.
func (r *registeredModelAliasResource) ModifyPlan(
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
	planWorkspace(ctx, r.data, aliasKind, capability.Registry, req, resp, configured, nil)
}

func (r *registeredModelAliasResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan registeredModelAliasModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Registry)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)
	name, alias := plan.Name.ValueString(), plan.Alias.ValueString()

	// MLflow moves an alias that exists without a word. Whether there is
	// one to move is asked first, so that a create never takes over an
	// alias somebody else answers for.
	before, err := findAlias(ctx, scoped, name, alias)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the registered model", aliasKind.explain(err, origin))
		return
	case !before.modelExists:
		resp.Diagnostics.Append(noSuchModel(scoped, info, name))
		return
	case before.prompt:
		resp.Diagnostics.AddError("The name belongs to a prompt", aliasOfPrompt(scoped, info, name, "created"))
		return
	case before.version != 0:
		resp.Diagnostics.AddError("The alias already exists", fmt.Sprintf(
			"The registered model %q already has the alias %q, which points to version %d. MLflow would move it "+
				"without a word, and the provider does not take over an alias it did not create. To manage it "+
				"here, import it:\n\n  %s\n\n%s Otherwise choose another alias.\n\nAn alias moves with its "+
				"model when the model is renamed. When this resource is replaced because of such a rename and "+
				"has create_before_destroy set, the alias it finds is the one it had. The state then still "+
				"holds it under the old name of the model: run `terraform apply -refresh-only` first, which "+
				"takes that entry out, and import the alias as above. On a server with workspaces that refresh "+
				"is refused to a user who is not an administrator, because the old name no longer exists: "+
				"take the entry out with `terraform state rm <address>` instead.",
			name, alias, before.version,
			aliasKind.importCommand(aliasImportID(info, workspaceOf(scoped, info), name, alias)), importCommandNote))
		return
	}
	state, failure := pointAlias(ctx, scoped, info, plan, before.created, origin, " "+taintedNote)
	if state != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, *state)...)
	}
	if failure != nil {
		resp.Diagnostics.Append(failure)
	}
}

// noSuchModel is the error for an alias whose model does not exist.
func noSuchModel(scoped *client.Client, info capability.ServerInfo, name string) diag.Diagnostic {
	return diag.NewErrorDiagnostic("The registered model does not exist", fmt.Sprintf(
		"The server has no registered model named %q%s, so the model can have no alias. Create the model "+
			"first. When this configuration manages it, set name = mlflow_registered_model.<name>.name on the "+
			"alias, so that Terraform creates the model before the alias.", name, inTheWorkspace(scoped, info)))
}

// pointAlias sets an alias to the version of a plan and returns the state
// that a read of the server gives afterwards. The same call creates an
// alias and moves one. model is the creation timestamp of the registered
// model as it was read before the write.
//
// The server answers a model that does not exist and a version that does
// not exist in the same words, so the provider reads the model to say
// which of the two is missing. A write whose answer was lost is resolved
// by the same read: when the alias points where it should, it was applied.
//
// A write that the server answered with a success is in the state it
// returns also when the read after it failed, as it was sent and together
// with the error: without it the next apply would be told that the alias
// of this resource is in the way. unread ends that error.
func pointAlias(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, plan registeredModelAliasModel,
	model int64, origin workspaceOrigin, unread string,
) (*registeredModelAliasModel, diag.Diagnostic) {
	const summary = "Cannot set the alias"
	name, alias, version := plan.Name.ValueString(), plan.Alias.ValueString(), plan.Version.ValueInt64()
	pointing := func(to int64) *registeredModelAliasModel {
		return &registeredModelAliasModel{
			Name:                   plan.Name,
			Alias:                  plan.Alias,
			Version:                types.Int64Value(to),
			Workspace:              types.StringValue(workspaceOf(scoped, info)),
			ModelCreationTimestamp: types.Int64Value(model),
		}
	}
	cause := scoped.SetRegisteredModelAlias(ctx, name, alias, version)
	if cause != nil && !client.IsNotFound(cause) && !client.IsAmbiguousWrite(cause) {
		return nil, diag.NewErrorDiagnostic(summary, aliasKind.explain(cause, origin))
	}
	after, err := findAlias(ctx, scoped, name, alias)
	switch {
	case err != nil && cause != nil:
		return nil, diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then read the registered "+
			"model %q, to say what the server holds, and that failed too: %s", aliasKind.explain(cause, origin), name, err))
	case err != nil:
		return pointing(version), diag.NewErrorDiagnostic("The alias was set and could not be read", fmt.Sprintf(
			"The alias %q of the registered model %q was set to version %d, and reading it back failed: %s\n\n"+
				"It is in the Terraform state as it was sent.%s",
			alias, name, version, aliasKind.explain(err, origin), unread))
	case !after.modelExists:
		return nil, noSuchModel(scoped, info, name)
	case after.created != model:
		return nil, diag.NewErrorDiagnostic("The registered model of the alias was replaced on the server", fmt.Sprintf(
			"While the alias %q was set, the registered model %q was deleted and another was created under its "+
				"name (creation_timestamp %d, and %d before the write). The provider does not take the alias of "+
				"that model into the state. Plan again.", alias, name, after.created, model))
	case after.version == version:
		// Also for a write whose answer was lost: it was applied.
		return pointing(after.version), nil
	case client.IsNotFound(cause):
		holds := "has no versions at all"
		if after.latest > 0 {
			holds = fmt.Sprintf("has no such version; its newest is version %d", after.latest)
		}
		return nil, diag.NewErrorDiagnostic("The version does not exist", fmt.Sprintf(
			"The alias %q cannot point to version %d of the registered model %q: the model %s. An alias points "+
				"to a version that exists. Versions are registered by training code, with "+
				"`mlflow.register_model` or by logging a model under a registered name, and not by this "+
				"provider.", alias, version, name, holds))
	case cause != nil:
		return nil, diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s.\n\nThe alias %q of the registered model "+
			"%q does not point to version %d, so the request was not applied. Apply again.",
			cause, alias, name, version))
	}
	return nil, diag.NewErrorDiagnostic("The alias is not where it was set", fmt.Sprintf(
		"The server accepted the alias %q for version %d of the registered model %q, and a read of the model "+
			"right after does not show it there: somebody changed the alias at the same moment. Plan again.",
		alias, version, name))
}

// modelReplaced is the text for an alias whose state names a model that
// was created at another time than the model the server holds under the
// name. then says what follows from it for the operation.
func modelReplaced(name string, state registeredModelAliasModel, onServer int64, then string) string {
	return fmt.Sprintf("The server holds a registered model named %q that was created at another time than the "+
		"model of this alias (creation_timestamp %d on the server, %d in the state): somebody deleted the model, "+
		"with its versions and aliases, and created another under its name. %s",
		name, onServer, state.ModelCreationTimestamp.ValueInt64(), then)
}

func (r *registeredModelAliasResource) Read(
	ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse,
) {
	var state registeredModelAliasModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Registry)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// In the workspace the state keeps, not in the one the provider is
	// configured for today.
	scoped := inWorkspace(mlflow, info, state.Workspace)
	name, alias := state.Name.ValueString(), state.Alias.ValueString()
	// Only an import leaves the version open.
	imported := state.Version.IsNull()
	origin := workspaceOfState
	if imported {
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	found, err := findAlias(ctx, scoped, name, alias)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the alias", aliasKind.explain(err, origin))
		return
	}
	if imported && found.prompt {
		resp.Diagnostics.AddError("The name belongs to a prompt", aliasOfPrompt(scoped, info, name, "imported"))
		return
	}
	if found.modelExists && createdAtAnotherTime(state.ModelCreationTimestamp, found.created) {
		// The alias Terraform made is gone with its model. An alias of the
		// same name on the model that is there now was made by somebody
		// else, and a resource never takes over what it did not create.
		resp.Diagnostics.AddWarning("The registered model of the alias was replaced on the server",
			modelReplaced(name, state, found.created, "\n\nThe provider does not take over what it did not "+
				"create, so the alias leaves the state and is planned to be created. When the model that is "+
				"there now has an alias of this name, that create fails and says how to import it."))
		resp.State.RemoveResource(ctx)
		return
	}
	if found.version == 0 {
		// The server says, as an MLflow error about the model or about the
		// version, or by a list without the alias, that there is no such
		// alias. Nothing else is taken for that.
		tflog.Info(ctx, "the alias no longer exists and leaves the state", map[string]any{
			attrName: name, attrAlias: alias, "model_exists": found.modelExists, "points_to_deleted_version": found.dangling,
		})
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, registeredModelAliasModel{
		Name:                   state.Name,
		Alias:                  state.Alias,
		Version:                types.Int64Value(found.version),
		Workspace:              types.StringValue(workspaceOf(scoped, info)),
		ModelCreationTimestamp: types.Int64Value(found.created),
	})...)
}

func (r *registeredModelAliasResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state registeredModelAliasModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Registry)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	name := state.Name.ValueString()

	// What the server holds decides whether anything is sent: the alias of
	// a model that took the name of this one is not this resource's to move.
	current, err := scoped.GetRegisteredModel(ctx, name)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.Append(noSuchModel(scoped, info, name))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the alias", aliasKind.explain(err, workspaceOfState))
		return
	case createdAtAnotherTime(state.ModelCreationTimestamp, current.CreationTimestamp):
		resp.Diagnostics.AddError("The registered model of the alias was replaced on the server",
			modelReplaced(name, state, current.CreationTimestamp, "Nothing was changed. Plan again: the alias "+
				"will be planned to be created."))
		return
	}
	// The version is all that changes in place, and moving the alias is
	// the call that created it.
	next, failure := pointAlias(ctx, scoped, info, plan, current.CreationTimestamp, workspaceOfState, "")
	if next != nil {
		resp.Diagnostics.Append(resp.State.Set(ctx, *next)...)
	}
	if failure != nil {
		resp.Diagnostics.Append(failure)
	}
}

func (r *registeredModelAliasResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state registeredModelAliasModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Registry)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	name, alias := state.Name.ValueString(), state.Alias.ValueString()

	// What the server holds decides whether anything is sent: an alias of
	// the same name on a model that took the name of this one is not this
	// resource's to delete.
	current, err := scoped.GetRegisteredModel(ctx, name)
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot read the alias", aliasKind.explain(err, workspaceOfState))
		return
	}
	if aliasDestroyed(state, current, err) {
		return
	}
	// An alias, or a model, that went away between the read and this call
	// is what the destroy wanted: the server answers the one with a success
	// and the other as not found.
	err = scoped.DeleteRegisteredModelAlias(ctx, name, alias)
	if err == nil || client.IsNotFound(err) {
		return
	}
	// Two answers do not say what became of the alias. The basic-auth app
	// refuses a user who is not an administrator in the same words for a
	// model of somebody else and for a model that does not exist, which is
	// what the model of this alias is after a rename. And a write whose
	// answer was lost may have been applied. A read tells.
	if client.IsPermissionDenied(err) || client.IsAmbiguousWrite(err) {
		after, readErr := scoped.GetRegisteredModel(ctx, name)
		if aliasDestroyed(state, after, readErr) {
			return
		}
	}
	resp.Diagnostics.AddError("Cannot delete the alias", aliasKind.explain(err, workspaceOfState))
}

// aliasDestroyed reports whether a read of the model says that there is
// nothing left for a destroy to do: the model is gone, it does not list the
// alias, or its name belongs to a model whose aliases are not this
// resource's to touch. An alias that is listed for a version that is gone
// is still there to delete.
func aliasDestroyed(state registeredModelAliasModel, onServer client.RegisteredModel, err error) bool {
	if err != nil {
		return client.IsNotFound(err)
	}
	if createdAtAnotherTime(state.ModelCreationTimestamp, onServer.CreationTimestamp) {
		return true
	}
	_, listed := onServer.Aliases[state.Alias.ValueString()]
	return !listed
}

// ImportState takes "<name>/<alias>", or "<workspace>/<name>/<alias>" on a
// server with workspaces. No part can hold a slash: MLflow allows none in
// the name of a model, in an alias or in the name of a workspace, so the
// number of parts says which form it is.
func (r *registeredModelAliasResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 2, 3)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected <name>/<alias>, the name of the registered model and the alias, such as "+
				"fraud-detection/champion, or on a server with workspaces <workspace>/<name>/<alias>, such as "+
				"team-a/fraud-detection/champion; got %q.", req.ID))
		return
	}
	name, alias := parts[len(parts)-2], parts[len(parts)-1]
	if len(parts) == 3 &&
		!importWorkspace(ctx, r.data, aliasKind, capability.Registry, req, resp, parts[0], name+"/"+alias) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrName), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrAlias), alias)...)
}
