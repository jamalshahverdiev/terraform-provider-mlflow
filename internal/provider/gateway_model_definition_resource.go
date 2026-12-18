package provider

import (
	"context"
	"fmt"
	"slices"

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
	_ resource.ResourceWithConfigure   = (*gatewayModelDefinitionResource)(nil)
	_ resource.ResourceWithImportState = (*gatewayModelDefinitionResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*gatewayModelDefinitionResource)(nil)
)

// attrModelName is the one attribute of a model definition that no other
// object has.
const attrModelName = "model_name"

type gatewayModelDefinitionResource struct {
	data *providerData
}

func newGatewayModelDefinitionResource() resource.Resource {
	return &gatewayModelDefinitionResource{}
}

// gatewayModelDefinitionModel is the state of a model definition. The name
// of its secret, which the server reports beside the id, is not in it: it
// would repeat an attribute of the secret, and change whenever secret_id
// does.
type gatewayModelDefinitionModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	SecretID    types.String `tfsdk:"secret_id"`
	LLMProvider types.String `tfsdk:"llm_provider"`
	ModelName   types.String `tfsdk:"model_name"`
	Workspace   types.String `tfsdk:"workspace"`
	CreatedAt   types.Int64  `tfsdk:"created_at"`
}

func (r *gatewayModelDefinitionResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_gateway_model_definition"
}

func (r *gatewayModelDefinitionResource) Schema(
	_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse,
) {
	// An empty text in an update is no change to the server, so nothing
	// could ever be set to one, and a blank one is as little a name.
	text := func(most int) []validator.String {
		return []validator.String{notBlank{}, stringvalidator.UTF8LengthAtMost(most)}
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A model definition of MLflow's AI Gateway: a model of a provider of models, and the " +
			"[gateway secret](gateway_secret.md) the server calls it with. The endpoints of the gateway route their " +
			"calls to model definitions. All four arguments change in place.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Id the server gave the model definition, `d-` and 32 hexadecimal digits. It is " +
					"what an endpoint names and what `terraform import` takes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the model definition, unique in its workspace, 1 to %d "+
					"characters, which is what a server on PostgreSQL stores, and not only white space.",
					maxGatewayNameLength),
				Validators: text(maxGatewayNameLength),
			},
			attrSecretID: schema.StringAttribute{
				Required: true,
				MarkdownDescription: "Id of the gateway secret the model is called with, a secret of the same " +
					"workspace: the `id` of a `mlflow_gateway_secret`.",
				Validators: []validator.String{notBlank{}},
			},
			attrLLMProvider: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Provider of the model, such as `openai`: any text of 1 to %d "+
					"characters, which is what a server on PostgreSQL stores, and not only white space. It is the "+
					"`provider` of MLflow's API.", maxLLMProviderLength),
				Validators: text(maxLLMProviderLength),
			},
			attrModelName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the model as its provider knows it, such as `gpt-4o-mini`: "+
					"any text of 1 to %d characters, which is what a server on PostgreSQL stores, and not only "+
					"white space.", maxGatewayModelLength),
				Validators: text(maxGatewayModelLength),
			},
			attrWorkspace: workspaceAttribute("Workspace the model definition lives in, on a server that runs " +
				"with workspaces: the one of its secret. Unset, it is the workspace of the provider configuration, " +
				"or the server's `default` workspace. **A change of this attribute, or of the provider's workspace " +
				"while this attribute is unset, replaces the model definition.** A server without workspaces shows " +
				"`default` and takes no other value."),
			attrCreatedAt: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the model definition was created, in milliseconds since the Unix epoch.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *gatewayModelDefinitionResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan settles what only the server can tell: whether there are
// workspaces at all, and with them which workspace a model definition
// without one in its configuration belongs to.
func (r *gatewayModelDefinitionResource) ModifyPlan(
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
	planWorkspace(ctx, r.data, gatewayModelDefinitionKind, capability.Gateway, req, resp, configured, nil)
}

// settings is everything a create says about the model definition.
func (m gatewayModelDefinitionModel) settings() client.GatewayModelDefinitionSettings {
	return client.GatewayModelDefinitionSettings{
		Name: m.Name.ValueString(), SecretID: m.SecretID.ValueString(),
		Provider: m.LLMProvider.ValueString(), ModelName: m.ModelName.ValueString(),
	}
}

// secretMissing is the error for a secret_id the server has no secret for.
// The server answers that in the code of an object that is gone, and it is
// never the model definition that is meant by it here.
func secretMissing(scoped *client.Client, info capability.ServerInfo, secretID, outcome string) string {
	return fmt.Sprintf("The server has no gateway secret with the id %q%s, which is what %s names. A model "+
		"definition is called with a secret of its own workspace. %s",
		secretID, inTheWorkspace(scoped, info), attrSecretID, outcome)
}

// foreignSecret follows a refusal of a write that names a secret. The
// basic-auth app refuses a user who is not an administrator the secret of
// somebody else, and on a server with workspaces also one that does not
// exist, in the words of every other refusal.
const foreignSecret = "A model definition can also only name a gateway secret that the provider's user may use: one " +
	"it created or was granted access to."

func (r *gatewayModelDefinitionResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan gatewayModelDefinitionModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)
	what := gatewayModelDefinitionKind
	settings := plan.settings()

	created, err := scoped.CreateGatewayModelDefinition(ctx, settings)
	if err != nil {
		const summary = "Cannot create the model definition"
		conflict := nameConflict(ctx, scoped, info, what, settings.Name, err, origin,
			modelDefinitionHolder(scoped, settings.Name))
		switch {
		case conflict != nil:
			resp.Diagnostics.Append(conflict)
		case client.IsNotFound(err):
			// There is no model definition yet that could be missing.
			resp.Diagnostics.AddAttributeError(path.Root(attrSecretID), "The gateway secret does not exist",
				secretMissing(scoped, info, settings.SecretID, "Nothing was created."))
		case client.IsPermissionDenied(err):
			resp.Diagnostics.AddError(summary, gatewayFailure(scoped, what, err, origin)+" "+foreignSecret)
		default:
			resp.Diagnostics.AddError(summary, gatewayFailure(scoped, what, err, origin))
		}
		return
	}
	definition, err := scoped.GetGatewayModelDefinition(ctx, created.ID)
	if err != nil {
		// The model definition exists. Without it in the state the next
		// apply would be told that its own model definition is in the way.
		resp.Diagnostics.Append(resp.State.Set(ctx, modelDefinitionState(created, workspaceOf(scoped, info)))...)
		resp.Diagnostics.AddError("The model definition was created and could not be read",
			fmt.Sprintf("The model definition %q was created with the id %s, and reading it back failed: %s\n\n"+
				"It is in the Terraform state. %s",
				settings.Name, created.ID, gatewayFailure(scoped, what, err, origin), taintedNote))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, modelDefinitionState(definition, workspaceOf(scoped, info)))...)
}

func (r *gatewayModelDefinitionResource) Read(
	ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse,
) {
	var state gatewayModelDefinitionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// In the workspace the state keeps, not in the one the provider is
	// configured for today: looked for elsewhere, the model definition would
	// read as gone.
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	origin := workspaceOfState
	if state.CreatedAt.IsNull() {
		// Only an import leaves the time of creation open: this is the read
		// that completes it.
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	definition, err := scoped.GetGatewayModelDefinition(ctx, id)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the model definition
		// itself, that it does not exist: this call names nothing else. A
		// secret that is gone is no such answer. The model definition is
		// then returned without one.
		tflog.Info(ctx, "the model definition no longer exists and leaves the state", map[string]any{attrID: id})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the model definition",
			gatewayFailure(scoped, gatewayModelDefinitionKind, err, origin))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, modelDefinitionState(definition, workspaceOf(scoped, info)))...)
}

// modelDefinitionState is the state for a model definition as the server
// returned it. The server does not say the workspace, which is the one the
// request went to. A model definition whose secret was deleted comes back
// without one, and has none in the state: the plan then shows the secret_id
// of the configuration as a change, and the apply sends it.
func modelDefinitionState(definition client.GatewayModelDefinition, workspace string) gatewayModelDefinitionModel {
	return gatewayModelDefinitionModel{
		ID:          types.StringValue(definition.ID),
		Name:        types.StringValue(definition.Name),
		SecretID:    textOrNull(definition.SecretID),
		LLMProvider: types.StringValue(definition.Provider),
		ModelName:   types.StringValue(definition.ModelName),
		Workspace:   types.StringValue(workspace),
		CreatedAt:   types.Int64Value(int64(definition.CreatedAt)),
	}
}

// changeTo is the update that makes the model definition of the state the
// planned one: only what differs.
func (m gatewayModelDefinitionModel) changeTo(planned gatewayModelDefinitionModel) client.GatewayModelDefinitionChange {
	var change client.GatewayModelDefinitionChange
	settings := planned.settings()
	if !planned.Name.Equal(m.Name) {
		change.Name = &settings.Name
	}
	if !planned.SecretID.Equal(m.SecretID) {
		change.SecretID = &settings.SecretID
	}
	if !planned.LLMProvider.Equal(m.LLMProvider) {
		change.Provider = &settings.Provider
	}
	if !planned.ModelName.Equal(m.ModelName) {
		change.ModelName = &settings.ModelName
	}
	return change
}

func (r *gatewayModelDefinitionResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state gatewayModelDefinitionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	change := state.changeTo(plan)

	// The server applies all of a request or nothing, so after an error the
	// state stays what it was, the old name included.
	if err := scoped.UpdateGatewayModelDefinition(ctx, id, change); err != nil {
		resp.Diagnostics.Append(modelDefinitionUpdateFailure(ctx, scoped, info, state, plan, change, err))
		return
	}
	definition, err := scoped.GetGatewayModelDefinition(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("The model definition was changed and could not be read",
			gatewayFailure(scoped, gatewayModelDefinitionKind, err, workspaceOfState))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, modelDefinitionState(definition, workspaceOf(scoped, info)))...)
}

// modelDefinitionUpdateFailure turns the error of an update into a
// diagnostic. Two answers need a question to the server first. A name that
// is taken is said with its holder, found through the list. And "not found"
// is the answer for a model definition that is gone as well as for a secret
// the request names and the server does not have: a read of the model
// definition tells which, and only the first means that the resource is to
// be created again.
func modelDefinitionUpdateFailure(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, state, plan gatewayModelDefinitionModel,
	change client.GatewayModelDefinitionChange, cause error,
) diag.Diagnostic {
	const summary = "Cannot change the model definition"
	what := gatewayModelDefinitionKind
	id, name := state.ID.ValueString(), state.Name.ValueString()
	switch {
	case client.IsAlreadyExists(cause):
		renamed := plan.Name.ValueString()
		holder, err := modelDefinitionNamed(scoped, renamed)(ctx)
		switch {
		case err != nil:
			return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server refused to rename the model definition "+
				"%q to %q because the name is taken. The provider then looked for the holder of the name, and that "+
				"failed: %s", name, renamed, gatewayFailure(scoped, what, err, workspaceOfState)))
		case holder == "":
			return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The server answered that the name %q is taken, and "+
				"holds no model definition of that name when it is asked for it: the holder may have been removed in "+
				"between. Apply again.", renamed))
		}
		return diag.NewErrorDiagnostic("The name is in use", fmt.Sprintf("The model definition %q cannot be renamed "+
			"to %q: that name belongs to another model definition%s, with the id %s. Nothing was changed, and the "+
			"Terraform state keeps the old name. Choose another name.",
			name, renamed, inTheWorkspace(scoped, info), holder))
	case client.IsNotFound(cause):
		_, err := scoped.GetGatewayModelDefinition(ctx, id)
		switch {
		case client.IsNotFound(err):
			return diag.NewErrorDiagnostic(summary, sentence(what.explain(cause, workspaceOfState))+"\n\nThe model "+
				"definition was removed on the server since the plan was made. Plan again: it will be planned to be "+
				"created.")
		case err != nil:
			return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThat is the answer for a model definition "+
				"that is gone and for a secret the server does not have. The provider then read the model "+
				"definition, to tell which, and that failed: %s",
				sentence(what.explain(cause, workspaceOfState)), gatewayFailure(scoped, what, err, workspaceOfState)))
		case change.SecretID != nil:
			return diag.NewAttributeErrorDiagnostic(path.Root(attrSecretID), "The gateway secret does not exist",
				secretMissing(scoped, info, *change.SecretID, "The model definition was not changed."))
		}
		return diag.NewErrorDiagnostic(summary, what.explain(cause, workspaceOfState))
	case client.IsAmbiguousWrite(cause):
		return diag.NewErrorDiagnostic("The change of the model definition was not confirmed",
			sentence(what.explain(cause, workspaceOfState))+"\n\nThe Terraform state was not changed. Apply again: an "+
				"update sets values, so it does no harm when it arrives twice.")
	case client.IsPermissionDenied(cause) && change.SecretID != nil:
		return diag.NewErrorDiagnostic(summary, gatewayFailure(scoped, what, cause, workspaceOfState)+" "+foreignSecret)
	}
	return diag.NewErrorDiagnostic(summary, gatewayFailure(scoped, what, cause, workspaceOfState))
}

func (r *gatewayModelDefinitionResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state gatewayModelDefinitionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	what := gatewayModelDefinitionKind

	err := scoped.DeleteGatewayModelDefinition(ctx, id)
	switch {
	case err == nil || client.IsNotFound(err):
		return
	case client.IsInvalidState(err):
		resp.Diagnostics.AddError("The model definition is still attached to an endpoint",
			attachedTo(ctx, scoped, state, err))
		return
	}
	detail := gatewayFailure(scoped, what, err, workspaceOfState)
	// Two answers do not say what became of the model definition: a write
	// whose answer was lost, and the refusal of the basic-auth app, which is
	// also its answer for a model definition that is gone. A read tells, and
	// without one nothing is said of what the server holds.
	if client.IsAmbiguousWrite(err) || client.IsPermissionDenied(err) {
		switch _, readErr := scoped.GetGatewayModelDefinition(ctx, id); {
		case client.IsNotFound(readErr):
			return
		case readErr != nil:
			detail = fmt.Sprintf("%s\n\nWhether the model definition is deleted is not known, because reading it "+
				"failed too: %s", sentence(detail), gatewayFailure(scoped, what, readErr, workspaceOfState))
		default:
			detail = sentence(detail) + "\n\nThe model definition is still there."
		}
	}
	resp.Diagnostics.AddError("Cannot delete the model definition", detail)
}

// attachedTo is the error for the delete of a model definition that an
// endpoint uses. MLflow answers it with the status of a fault of the
// server, and it is a refusal: nothing was changed, and nothing is sent
// again. The server does not say which endpoints stand against it. Their
// list does, in one request, each with the model definitions it routes to.
func attachedTo(
	ctx context.Context, scoped *client.Client, state gatewayModelDefinitionModel, cause error,
) string {
	id := state.ID.ValueString()
	text := fmt.Sprintf("%s\n\nMLflow does not delete a model definition that an endpoint of the AI Gateway routes "+
		"to. Nothing was changed: the model definition %q (%s) is as it was.",
		sentence(gatewayModelDefinitionKind.explain(cause, workspaceOfState)), state.Name.ValueString(), id)
	endpoints, err := scoped.ListGatewayEndpoints(ctx)
	if err != nil {
		return fmt.Sprintf("%s The provider then asked the server which endpoints use it, and that failed: %s\n\n"+
			"Take the model definition out of every endpoint that uses it, or delete those endpoints, and destroy again.",
			text, sentence(gatewayFailure(scoped, gatewayModelDefinitionKind, err, workspaceOfState)))
	}
	using := slices.DeleteFunc(endpoints, func(endpoint client.GatewayEndpoint) bool { return !endpoint.Uses(id) })
	if len(using) == 0 {
		return text + " The server lists no endpoint that uses it now: it may have been detached in between. " +
			"Destroy again."
	}
	return fmt.Sprintf("%s It is attached to: %s.\n\nTake the model definition out of these endpoints, or delete "+
		"them, and destroy again. %s", text,
		quoted(using, func(endpoint client.GatewayEndpoint) (string, string) { return endpoint.Name, endpoint.ID }),
		destroyedFirst)
}

// destroyedFirst ends the error of a model definition that is in use, for
// the one case in which the configuration is right and the apply fails all
// the same. Both CLIs destroy what left a configuration before they update
// what referred to it, so an endpoint that is to let go of a model
// definition in the same apply still routes to it when the delete arrives.
// create_before_destroy turns the order around, and for a resource that
// left the configuration both CLIs read it from the state: a line that is
// written together with the removal, or after this error, changes nothing.
// So the way that always works comes first.
const destroyedFirst = "When this apply was also to take the model definition out of an endpoint of the same " +
	"configuration: Terraform destroys a model definition before it updates such an endpoint. Put the model " +
	"definition back into the configuration, apply the change of the endpoint on its own, and remove the model " +
	"definition after that. With create_before_destroy in the lifecycle block of the model definition the endpoint " +
	"is updated first and one apply does both, but only when that line was applied while the model definition was " +
	"still in the configuration: for what left the configuration, Terraform reads it from the state."

// ImportState takes the id of a model definition, or "<workspace>/<id>" on
// a server with workspaces. A name is refused here instead of being looked
// up: the server reads a model definition by its id and by nothing else.
func (r *gatewayModelDefinitionResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 1, 2)
	if !ok || !gatewayModelDefinitionID.MatchString(parts[len(parts)-1]) {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the id of the model definition, such as d-3f2b8c1e5d474a9b8e069c1d2f7a4b35, or on a "+
				"server with workspaces <workspace>/<id>; got %q. A model definition cannot be imported by its name. "+
				"The server lists the model definitions with their ids at /api/3.0/mlflow/gateway/model-definitions/list.",
				req.ID))
		return
	}
	id := parts[len(parts)-1]
	if len(parts) == 2 &&
		!importWorkspace(ctx, r.data, gatewayModelDefinitionKind, capability.Gateway, req, resp, parts[0], id) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrID), id)...)
}
