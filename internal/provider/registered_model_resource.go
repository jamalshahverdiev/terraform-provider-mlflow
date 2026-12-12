package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*registeredModelResource)(nil)
	_ resource.ResourceWithImportState = (*registeredModelResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*registeredModelResource)(nil)
)

// The attributes of the model registry that the code names more than once.
const (
	attrDescription       = "description"
	attrCreationTimestamp = "creation_timestamp"
)

type registeredModelResource struct {
	data *providerData
}

func newRegisteredModelResource() resource.Resource {
	return &registeredModelResource{}
}

// registeredModelModel has no id. A registered model is known to the
// server by its name and by nothing else, and the name can change: an id
// would be a second copy of the name that changes with it. What stays the
// same through a rename, and tells a model from another that took its
// name, is the creation timestamp.
type registeredModelModel struct {
	Name              types.String `tfsdk:"name"`
	Description       types.String `tfsdk:"description"`
	Tags              types.Map    `tfsdk:"tags"`
	ForceDestroy      types.Bool   `tfsdk:"force_destroy"`
	Workspace         types.String `tfsdk:"workspace"`
	CreationTimestamp types.Int64  `tfsdk:"creation_timestamp"`
}

func (r *registeredModelResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_registered_model"
}

func (r *registeredModelResource) Schema(
	_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse,
) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "A registered model of the MLflow model registry: the name under which the versions " +
			"of a model are collected, with its description and tags. The versions themselves are registered by " +
			"training code and are not managed here. Destroying a registered model removes it for good, with " +
			"every version, and is refused while the model has a version unless `force_destroy` is set; a " +
			"change of `workspace` replaces the model in the same way. A change of `name` renames the model in " +
			"place and keeps its versions.",
		Attributes: map[string]schema.Attribute{
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the registered model, unique in its workspace among "+
					"models and prompts, and case-sensitive. It is what `terraform import` takes. 1 to %d "+
					"characters, not only white space, without `/` and `:`; not `.`, nothing that starts with "+
					"`..`, and not `*`. MLflow itself lets longer names pass, and a server on PostgreSQL or MySQL "+
					"then fails to store them. **Changing it renames the model in place**: its versions, tags and "+
					"aliases stay with it.", maxModelNameLength),
				Validators: []validator.String{modelName{}},
			},
			attrDescription: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("Description of the registered model, 1 to %d characters: what a "+
					"server on PostgreSQL stores. MLflow keeps an empty description as none, so an empty string "+
					"is an error; leave the attribute out for a model without a description. A description that "+
					"is removed from the configuration is removed on the server.", maxModelDescriptionLength),
				// Characters, as MLflow and its database count them, not bytes.
				Validators: []validator.String{stringvalidator.UTF8LengthBetween(1, maxModelDescriptionLength)},
			},
			attrTags: tagsAttribute(fmt.Sprintf("Tags of the registered model. Terraform manages every tag whose "+
				"key does not start with `mlflow.`: a tag of that kind that is added on the server shows as "+
				"drift and is removed. Keys that start with `mlflow.` belong to MLflow and its UI: such a tag is "+
				"managed only when it is in the configuration, and is otherwise left alone and not shown. After "+
				"an import, a `mlflow.` tag of the configuration is therefore planned as an addition once. Keys "+
				"that start with `%s` are refused: they are how MLflow marks a prompt, and one of them would "+
				"turn the model into a prompt. Keys have 1 to %d characters, of letters, digits and `_-. :/`; "+
				"values at most %d characters, what a server on PostgreSQL stores. An empty value is kept; a "+
				"value that is null is an error, because MLflow has no tag without a value.",
				client.PromptTagPrefix, maxTagKeyLength, maxTagValueLength), notPromptTag{}),
			attrForceDestroy: schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Whether the registered model may be destroyed, or replaced, while it has " +
					"versions. Defaults to `false`: the provider then refuses, because MLflow removes every " +
					"version with the model, for good. The value is read from the state when the model is " +
					"destroyed, so set it to `true` and apply before the destroy.",
			},
			attrWorkspace: workspaceAttribute("Workspace the registered model lives in, on a server that runs " +
				"with workspaces. Unset, it is the workspace of the provider configuration, or the server's " +
				"`default` workspace. The state keeps the workspace, and the model is always read and changed " +
				"there, whatever the provider is configured for at that moment. A registered model cannot " +
				"move: **a change of this attribute, or of the provider's workspace while this attribute is " +
				"unset, replaces the model**, which destroys it in the old workspace, with the protection of " +
				"`force_destroy`, and creates one without versions in the new. A server without workspaces " +
				"shows `default`, and any other value is an error there."),
			attrCreationTimestamp: schema.Int64Attribute{
				Computed: true,
				MarkdownDescription: "When the registered model was created, in milliseconds since the Unix " +
					"epoch. A rename keeps it. The provider also uses it to recognise its model: a model of the " +
					"same name with another creation timestamp is one that somebody created after deleting " +
					"this one, and is not taken over.",
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *registeredModelResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan settles what only the server can tell: whether there are
// workspaces at all, and with them which workspace a registered model
// without one in its configuration belongs to.
func (r *registeredModelResource) ModifyPlan(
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
	planWorkspace(ctx, r.data, registeredModelKind, capability.Registry, req, resp, configured, nil)
}

func (r *registeredModelResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan registeredModelModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Registry)
	resp.Diagnostics.Append(diags...)
	tags := tagsOf(ctx, plan.Tags, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)
	name := plan.Name.ValueString()

	// A description that is null reads as empty, which the API takes as none.
	created, err := scoped.CreateRegisteredModel(ctx, name, plan.Description.ValueString(), tags)
	if err != nil {
		resp.Diagnostics.Append(modelCreateFailure(ctx, scoped, info, name, err, origin))
		return
	}
	model, err := scoped.GetRegisteredModel(ctx, name)
	if err != nil {
		// The model exists. Without it in the state the next apply would be
		// told that its own model is in the way. What the state gets is the
		// server's answer to the create, not the plan.
		state, diags := modelState(ctx, created, workspaceOf(scoped, info), plan.Tags, plan.ForceDestroy)
		resp.Diagnostics.Append(diags...)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		resp.Diagnostics.AddError("The registered model was created and could not be read",
			fmt.Sprintf("The registered model %q was created, and reading it back failed: %s\n\n"+
				"It is in the Terraform state. %s", name, registeredModelKind.explain(err, origin), taintedNote))
		return
	}
	state, diags := modelState(ctx, model, workspaceOf(scoped, info), plan.Tags, plan.ForceDestroy)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// modelCreateFailure turns the error of a create into a diagnostic. Three
// kinds of error leave open what the server holds, and for each the holder
// of the name is looked up first: a name that is taken, where the code of
// the answer does not say whether by a model or by a prompt; a write whose
// answer was lost; and an error of the database, which the basic-auth app
// can answer after the model was stored, when its own second step failed.
//
// Nothing a database said is repeated: the diagnostic is what the lookup
// found, or that it found nothing.
func modelCreateFailure(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, name string, cause error,
	origin workspaceOrigin,
) diag.Diagnostic {
	const summary = "Cannot create the registered model"
	what := registeredModelKind
	taken, ambiguous, refused := client.IsAlreadyExists(cause), client.IsAmbiguousWrite(cause), client.IsBadRequest(cause)
	if !taken && !ambiguous && !refused {
		return diag.NewErrorDiagnostic(summary, what.explain(cause, origin))
	}
	holder, err := scoped.GetRegisteredModel(ctx, name)
	switch {
	case client.IsNotFound(err) && ambiguous:
		return diag.NewErrorDiagnostic(summary, cause.Error()+".\n\nThe server holds no registered model named "+
			fmt.Sprintf("%q, so the request was not applied. Apply again.", name))
	case client.IsNotFound(err) && refused:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The database of the MLflow server refused to store "+
			"the registered model %q, and the server holds no model of that name. A value of the model is then "+
			"what the database does not take, for example because it is too long for its column.", name))
	case client.IsNotFound(err):
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that a registered model named "+
			"%q already exists, and holds none of that name when it is asked for it: the model may have been "+
			"removed in between. Apply again.", name))
	case err != nil && taken:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that a registered model named "+
			"%q already exists. The provider then looked for it, to say how to import it, and that failed: %s",
			name, what.explain(err, origin)))
	case err != nil && refused:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The database of the MLflow server refused a part of "+
			"the request. The provider then looked for a registered model named %q, which the server may have "+
			"stored all the same, and that failed: %s", name, what.explain(err, origin)))
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then looked for the registered "+
			"model that holds the name %q, and that failed too: %s", what.explain(cause, origin), name, err))
	}
	command := what.importCommand(modelImportID(info, workspaceOf(scoped, info), name))
	switch {
	case holder.IsPrompt():
		return diag.NewErrorDiagnostic("The name belongs to a prompt", fmt.Sprintf(
			"A prompt named %q exists%s. %s Choose another name for the registered model.",
			name, inTheWorkspace(scoped, info), promptsShareNames))
	case ambiguous, refused:
		said := cause.Error()
		if refused {
			// Without the words of the database.
			said = "The database of the MLflow server refused a part of the request, which under the " +
				"basic-auth app can be the permission of the creator that is written after the model was stored"
		}
		return diag.NewErrorDiagnostic("The creation of the registered model was not confirmed", fmt.Sprintf(
			"%s.\n\nThe server now holds a registered model named %q. The provider cannot tell whether this "+
				"request created it or it was there before, and takes over nothing on a guess. If it is the "+
				"one this run asked for, import it:\n\n  %s\n\n%s",
			said, name, command, importCommandNote))
	default:
		return diag.NewErrorDiagnostic("The registered model already exists", fmt.Sprintf(
			"A registered model named %q already exists%s. The provider does not take over a registered model "+
				"it did not create. To manage it here, import it:\n\n  %s\n\n%s Otherwise choose another name.",
			name, inTheWorkspace(scoped, info), command, importCommandNote))
	}
}

func (r *registeredModelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state registeredModelModel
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
	// configured for today: looked for elsewhere, the model would read as
	// gone.
	scoped := inWorkspace(mlflow, info, state.Workspace)
	name := state.Name.ValueString()
	model, err := scoped.GetRegisteredModel(ctx, name)
	// Only an import leaves the creation timestamp open: this is the read
	// that completes it, and nothing is kept in the state when it fails.
	imported := state.CreationTimestamp.IsNull()
	origin := workspaceOfState
	if imported {
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the model itself, that
		// it does not exist. Nothing else is taken for that: not a 404
		// page, not a refusal, not a workspace that is missing.
		tflog.Info(ctx, "the registered model no longer exists and leaves the state", map[string]any{attrName: name})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the registered model", registeredModelKind.explain(err, origin))
		return
	case model.IsPrompt() && imported:
		resp.Diagnostics.AddError("The name belongs to a prompt", fmt.Sprintf(
			"%q is a prompt%s, and cannot be imported as a registered model. %s",
			name, inTheWorkspace(scoped, info), promptsShareNames))
		return
	case isAnotherModel(state, model):
		// The model Terraform made is gone, with its versions. What holds
		// its name now was made by somebody else, and a resource never
		// takes over what it did not create: it leaves the state, the plan
		// shows a create, and that create says what is in the way.
		resp.Diagnostics.AddWarning("The registered model was replaced on the server",
			replacedOnServer(state, model, modelImportID(info, workspaceOf(scoped, info), name)))
		resp.State.RemoveResource(ctx)
		return
	case model.IsPrompt():
		resp.Diagnostics.AddError("The registered model became a prompt", becamePrompt(name))
		return
	}
	next, diags := modelState(ctx, model, workspaceOf(scoped, info), state.Tags, state.ForceDestroy)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// replacedOnServer is the warning for a name of the state that now belongs
// to something created at another time: a registered model, or a prompt.
func replacedOnServer(state registeredModelModel, onServer client.RegisteredModel, importID string) string {
	found := registeredModelKind.keeper
	advice := fmt.Sprintf("To manage the model that exists now, import it:\n\n  %s\n\n%s",
		registeredModelKind.importCommand(importID), importCommandNote)
	if onServer.IsPrompt() {
		found, advice = "a prompt", promptsShareNames+" Choose another name for the registered model, or remove the prompt."
	}
	return fmt.Sprintf("The server holds %s named %q that was created at another time than the model of this "+
		"resource (creation_timestamp %d on the server, %d in the state): somebody deleted the model, with its "+
		"versions, and created another object under its name.\n\nThe provider does not take over what it did not "+
		"create, so the resource leaves the state and is planned to be created. That create will fail, because "+
		"the name is in use. %s",
		found, onServer.Name, onServer.CreationTimestamp, state.CreationTimestamp.ValueInt64(), advice)
}

// becamePrompt is the error for a model of the state that the server now
// takes for a prompt. It is not a reason to drop the model from the state:
// the model is there, with its versions, and one tag decides what it is.
func becamePrompt(name string) string {
	return fmt.Sprintf("The registered model %q now carries the tag `%s`, which somebody set on the server "+
		"since Terraform last read the model. %s\n\nNothing was changed. If the tag was set by mistake, remove "+
		"it on the server, for example with `MlflowClient().delete_registered_model_tag(%q, %q)`, and plan "+
		"again. If the model is meant to be a prompt, take it out of the Terraform state with "+
		"`terraform state rm`, or with a `removed` block whose `destroy` is `false`.",
		name, client.PromptTag, promptsShareNames, name, client.PromptTag)
}

// isAnotherModel reports that the name of the state now belongs to a model
// the provider did not put there: one with another creation timestamp. A
// model is known by its name alone, and a name is free again the moment
// its model is deleted.
func isAnotherModel(state registeredModelModel, onServer client.RegisteredModel) bool {
	return createdAtAnotherTime(state.CreationTimestamp, onServer.CreationTimestamp)
}

// createdAtAnotherTime compares the creation timestamp a state keeps for a
// registered model with the one of the model the server holds under the
// name. A state without a timestamp comes from an import and accepts what
// it finds.
func createdAtAnotherTime(kept types.Int64, onServer int64) bool {
	return !kept.IsNull() && !kept.IsUnknown() && kept.ValueInt64() != onServer
}

// modelState is the state for a registered model as the server returned
// it. The server does not say three things: the workspace, which is the
// one the request went to, which tags of MLflow's own namespace the
// configuration manages, and the switch for the destroy.
func modelState(
	ctx context.Context, model client.RegisteredModel, workspace string, declared types.Map, forceDestroy types.Bool,
) (registeredModelModel, diag.Diagnostics) {
	tags, diags := managedTags(ctx, model.Tags, declared)
	description := types.StringNull()
	if model.Description != "" {
		description = types.StringValue(model.Description)
	}
	return registeredModelModel{
		Name:              types.StringValue(model.Name),
		Description:       description,
		Tags:              tags,
		ForceDestroy:      forceDestroy,
		Workspace:         types.StringValue(workspace),
		CreationTimestamp: types.Int64Value(model.CreationTimestamp),
	}, diags
}

func (r *registeredModelResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state registeredModelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Registry)
	resp.Diagnostics.Append(diags...)
	wanted := tagsOf(ctx, plan.Tags, &resp.Diagnostics)
	previous := tagsOf(ctx, state.Tags, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	what := registeredModelKind
	name := state.Name.ValueString()

	// What the server holds decides what is sent, not what the state
	// remembers.
	current, err := scoped.GetRegisteredModel(ctx, name)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError("Cannot read the registered model", what.explain(err, workspaceOfState)+
			".\n\nThe registered model was removed on the server since the plan was made. Plan again: it will be "+
			"planned to be created.")
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the registered model", what.explain(err, workspaceOfState))
		return
	case isAnotherModel(state, current):
		resp.Diagnostics.AddError("The registered model was replaced on the server",
			fmt.Sprintf("The name %q now belongs to another object of the model registry, created at another time: "+
				"the model of this resource was deleted and something else was created under its name. Nothing "+
				"was changed. Plan again: the resource will be planned to be created.", name))
		return
	case current.IsPrompt():
		resp.Diagnostics.AddError("The registered model became a prompt", becamePrompt(name))
		return
	}

	changed := false
	if renamed := plan.Name.ValueString(); renamed != current.Name {
		failure, applied := renameModel(ctx, scoped, info, current, renamed)
		if applied {
			// The model answers to its new name only, from here on. The
			// state has to say so even when a later step of this update
			// fails: read under the old name, the model would be gone.
			name, changed = renamed, true
			state.Name = types.StringValue(renamed)
			resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		}
		if failure != nil {
			resp.Diagnostics.Append(failure)
			return
		}
	}
	// A description that is null reads as empty, and is sent as that: the
	// request that clears a description is one with an empty description.
	if description := plan.Description.ValueString(); description != current.Description {
		if err := scoped.SetRegisteredModelDescription(ctx, name, description); err != nil {
			resp.Diagnostics.AddError("Cannot change the description of the registered model",
				what.explain(err, workspaceOfState))
			return
		}
		changed = true
	}
	tagsChanged, err := writeTags(ctx, modelTags(scoped, name), current.Tags, wanted, previous)
	if err != nil {
		resp.Diagnostics.AddError("Cannot change the tags of the registered model", what.explain(err, workspaceOfState))
		return
	}
	if changed || tagsChanged {
		current, err = scoped.GetRegisteredModel(ctx, name)
		if err != nil {
			resp.Diagnostics.AddError("The registered model was changed and could not be read",
				what.explain(err, workspaceOfState))
			return
		}
	}
	next, diags := modelState(ctx, current, workspaceOf(scoped, info), plan.Tags, plan.ForceDestroy)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// modelTags is the two calls that change the tags of a registered model.
func modelTags(scoped *client.Client, name string) tagWriter {
	return tagWriter{
		set: func(ctx context.Context, key, value string) error {
			return scoped.SetRegisteredModelTag(ctx, name, key, value)
		},
		remove: func(ctx context.Context, key string) error {
			return scoped.DeleteRegisteredModelTag(ctx, name, key)
		},
	}
}

// renameModel renames a registered model and reports whether the model has
// its new name, together with what there is to say when the server did not
// answer with a success.
//
// The server tells that a name is taken in the words of its database, and
// under the basic-auth app a rename has a second step, the permissions
// that name the model, whose failure is answered after the model was
// renamed. So for a name that is said to be taken, for an answer that was
// lost and for an error of the database, the provider asks who holds the
// new name. The creation timestamp says whether that is the model it
// renamed. Nothing a database said is repeated.
func renameModel(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, model client.RegisteredModel, renamed string,
) (failure diag.Diagnostic, applied bool) {
	const summary = "Cannot rename the registered model"
	cause := scoped.RenameRegisteredModel(ctx, model.Name, renamed)
	if cause == nil {
		return nil, true
	}
	taken, ambiguous, refused := client.IsAlreadyExists(cause), client.IsAmbiguousWrite(cause), client.IsBadRequest(cause)
	if !taken && !ambiguous && !refused {
		return diag.NewErrorDiagnostic(summary, modelRefusal(info, cause, workspaceOfState)), false
	}
	what := registeredModelKind
	holder, err := scoped.GetRegisteredModel(ctx, renamed)
	switch {
	case err == nil && holder.CreationTimestamp == model.CreationTimestamp && ambiguous:
		// The answer was lost, and the rename was applied.
		return nil, true
	case err == nil && holder.CreationTimestamp == model.CreationTimestamp:
		return diag.NewErrorDiagnostic("The registered model was renamed, and the server reported an error",
			fmt.Sprintf("The registered model %q is now named %q, which is what the Terraform state holds, and "+
				"the server answered the rename with an error of its database. Under the basic-auth app a rename "+
				"is followed by a change of the permissions that name the model, and that is the step a "+
				"database can refuse after the model was renamed: check the permissions on the model. Apply "+
				"again for what was left of this update.", model.Name, renamed)), true
	case client.IsNotFound(err) && ambiguous:
		return diag.NewErrorDiagnostic(summary, cause.Error()+".\n\nThe server holds no registered model named "+
			fmt.Sprintf("%q, so the request was not applied. Apply again.", renamed)), false
	case client.IsNotFound(err) && refused:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf(
			"The database of the MLflow server refused to rename the registered model %q to %q, and nothing "+
				"holds that name. The name itself is then what the database does not take, for example because "+
				"it is too long for its column.", model.Name, renamed)), false
	case client.IsNotFound(err):
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf(
			"The server answered that the name %q is taken, and holds no registered model of that name when it "+
				"is asked for it: the holder may have been removed in between. Apply again.", renamed)), false
	case err != nil && ambiguous:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then looked for a registered "+
			"model named %q, to see whether the rename was applied, and that failed too: %s",
			what.explain(cause, workspaceOfState), renamed, err)), false
	case err != nil:
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf(
			"The server refused to rename the registered model %q to %q, as it does when the name is taken. "+
				"The provider then looked for the holder of the name, and that failed: %s",
			model.Name, renamed, what.explain(err, workspaceOfState))), false
	case holder.IsPrompt():
		return diag.NewErrorDiagnostic("The name is in use", fmt.Sprintf(
			"The registered model %q cannot be renamed to %q: that name belongs to a prompt. %s Choose another "+
				"name.", model.Name, renamed, promptsShareNames)), false
	}
	return diag.NewErrorDiagnostic("The name is in use", fmt.Sprintf(
		"The registered model %q cannot be renamed to %q: that name belongs to another registered model. Choose "+
			"another name.", model.Name, renamed)), false
}

func (r *registeredModelResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state registeredModelModel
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
	what := registeredModelKind
	name := state.Name.ValueString()

	// Whether the model has versions is part of what a read returns, and
	// under the basic-auth app only a read tells a model that is gone from
	// one the user may not delete.
	current, err := scoped.GetRegisteredModel(ctx, name)
	if err != nil && !client.IsNotFound(err) {
		resp.Diagnostics.AddError("Cannot read the registered model", what.explain(err, workspaceOfState))
		return
	}
	if modelDestroyed(state, current, err) {
		return
	}
	if current.IsPrompt() {
		resp.Diagnostics.AddError("The registered model became a prompt", becamePrompt(name))
		return
	}
	if !state.ForceDestroy.ValueBool() && current.LatestVersion > 0 {
		resp.Diagnostics.AddError("The registered model has versions",
			fmt.Sprintf("The registered model %q has at least one version (the newest is version %d) and "+
				"force_destroy is false. Destroying a registered model, which a replacement does too, removes "+
				"every version of it and its aliases for good; MLflow keeps nothing to restore. Nothing was "+
				"changed.\n\nTo destroy it all the same, set force_destroy = true, apply, and destroy again.",
				name, current.LatestVersion))
		return
	}
	// A model that went away between the read and this call is what the
	// destroy wanted.
	err = scoped.DeleteRegisteredModel(ctx, name)
	if err == nil || client.IsNotFound(err) {
		return
	}
	// Two answers do not say what became of the model. A write whose answer
	// was lost may have been applied. And the basic-auth app refuses a user
	// who is not an administrator in the same words for a model it may not
	// delete and for a model that does not exist, which this one is when the
	// client sent the delete again after an answer that came too late to
	// tell: MLflow's 503 for a busy database. A read tells, and without one
	// the diagnostic says nothing of what the server holds.
	detail := modelRefusal(info, err, workspaceOfState)
	if client.IsAmbiguousWrite(err) || client.IsPermissionDenied(err) {
		after, readErr := scoped.GetRegisteredModel(ctx, name)
		switch {
		case modelDestroyed(state, after, readErr):
			return
		case readErr != nil:
			detail += fmt.Sprintf("\n\nWhether the registered model is deleted is not known, because reading it "+
				"failed too: %s.", readErr)
		default:
			detail += "\n\nThe registered model is still there."
		}
	}
	resp.Diagnostics.AddError("Cannot delete the registered model", detail)
}

// modelDestroyed reports whether a read of the model says that there is
// nothing left for a destroy to do: the model is gone, or its name belongs
// to a model that is not this resource's to touch.
func modelDestroyed(state registeredModelModel, onServer client.RegisteredModel, err error) bool {
	if err != nil {
		return client.IsNotFound(err)
	}
	return isAnotherModel(state, onServer)
}

// ImportState takes the name of a registered model, or "<workspace>/<name>"
// on a server with workspaces. Neither part can hold a slash: MLflow
// allows none in the name of a model or of a workspace.
func (r *registeredModelResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 1, 2)
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the name of the registered model, such as fraud-detection, or on a server with "+
				"workspaces <workspace>/<name>, such as team-a/fraud-detection; got %q.", req.ID))
		return
	}
	name := parts[len(parts)-1]
	if len(parts) == 2 &&
		!importWorkspace(ctx, r.data, registeredModelKind, capability.Registry, req, resp, parts[0], name) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrName), name)...)
	// The switch exists only in Terraform; an imported model gets its
	// default, so that a configuration without it plans nothing.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrForceDestroy), false)...)
}
