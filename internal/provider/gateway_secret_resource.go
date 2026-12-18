package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework-validators/mapvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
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
	_ resource.ResourceWithConfigure   = (*gatewaySecretResource)(nil)
	_ resource.ResourceWithImportState = (*gatewaySecretResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*gatewaySecretResource)(nil)
)

// The attributes of a gateway secret that no other object has.
const (
	attrSecretValueWO        = "secret_value_wo"
	attrSecretValueWOVersion = "secret_value_wo_version"
	attrSecretValueKeys      = "secret_value_keys"
	attrAuthConfig           = "auth_config"
)

type gatewaySecretResource struct {
	data *providerData
}

func newGatewaySecretResource() resource.Resource {
	return &gatewaySecretResource{}
}

// gatewaySecretModel is the state of a gateway secret. SecretValueWO is null
// in every state and every plan: Terraform hands the value of a write-only
// attribute to the provider in the configuration only, and the code reads it
// from there.
//
// What the server shows of the value is not in it. A read returns each
// value masked, and for a value of eight characters the mask is seven of
// them. The state keeps the keys, which are names.
type gatewaySecretModel struct {
	ID                   types.String `tfsdk:"id"`
	Name                 types.String `tfsdk:"name"`
	LLMProvider          types.String `tfsdk:"llm_provider"`
	SecretValueWO        types.Map    `tfsdk:"secret_value_wo"`
	SecretValueWOVersion types.Int64  `tfsdk:"secret_value_wo_version"`
	SecretValueKeys      types.Set    `tfsdk:"secret_value_keys"`
	AuthConfig           types.Map    `tfsdk:"auth_config"`
	Workspace            types.String `tfsdk:"workspace"`
	CreatedAt            types.Int64  `tfsdk:"created_at"`
}

func (r *gatewaySecretResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_gateway_secret"
}

func (r *gatewaySecretResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	clearing, _ := capability.Lookup(capability.GatewaySecretClearing)
	resp.Schema = schema.Schema{
		MarkdownDescription: "A secret of MLflow's AI Gateway: the credentials of a provider of models, such as an " +
			"API key, which the server keeps encrypted and uses when it calls a model. A model definition names " +
			"the secret it is called with. The value is write-only: it is sent to the server and is in no plan and " +
			"no state.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Id the server gave the secret, `s-` and 32 hexadecimal digits. It is what a " +
					"model definition names and what `terraform import` takes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the secret, unique in its workspace, 1 to %d characters: "+
					"what a server on PostgreSQL stores. **Changing it replaces the secret.**", maxGatewayNameLength),
				Validators:    []validator.String{stringvalidator.UTF8LengthBetween(1, maxGatewayNameLength)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrLLMProvider: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("Provider of models the credentials are for, such as `openai`: any "+
					"text of 1 to %d characters, which is what a server on PostgreSQL stores. It is the `provider` "+
					"of MLflow's API. **Changing it replaces the secret.**", maxLLMProviderLength),
				Validators:    []validator.String{stringvalidator.UTF8LengthBetween(1, maxLLMProviderLength)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrSecretValueWO: schema.MapAttribute{
				ElementType: types.StringType,
				Required:    true,
				Sensitive:   true,
				WriteOnly:   true,
				MarkdownDescription: fmt.Sprintf("The credentials, by the names the provider of models gives them, "+
					"such as `api_key`: at least one. The keys together are limited: MLflow keeps them with a masked "+
					"form of each value in a column of %d characters. The map is write-only, and is sent as a whole "+
					"when the secret is created or `%s` changes.", maxMaskedValuesLength, attrSecretValueWOVersion),
				Validators: []validator.Map{mapvalidator.SizeAtLeast(1), mapvalidator.NoNullValues(), secretValue{}},
			},
			attrSecretValueWOVersion: schema.Int64Attribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("A number of your own that stands for the value of `%s`. Terraform "+
					"cannot see that a write-only value changed, so change this number together with the value: any "+
					"other number sends the whole map again.", attrSecretValueWO),
			},
			attrSecretValueKeys: schema.SetAttribute{
				ElementType: types.StringType,
				Computed:    true,
				MarkdownDescription: fmt.Sprintf("Names of the keys of the value the server holds, and nothing of "+
					"the values. It changes when somebody replaces the secret on the server by one with other keys; "+
					"only another `%s` sends yours again.", attrSecretValueWOVersion),
				PlanModifiers: []planmodifier.Set{keysOfSentValue{}},
			},
			attrAuthConfig: schema.MapAttribute{
				ElementType: types.StringType,
				Optional:    true,
				MarkdownDescription: fmt.Sprintf("What the provider of models needs besides the credentials and is "+
					"no secret, such as `auth_mode` and `aws_region_name`: at least one entry. It is shown in "+
					"plans and kept in the state as plain text. An `%s` is not empty and has no white space around "+
					"it; which addresses the server accepts there is its own decision. Removing the attribute "+
					"updates the secret in place from MLflow %s on, and replaces it on an older server, which "+
					"cannot remove the map.", apiBase, clearing.Since),
				Validators: []validator.Map{mapvalidator.SizeAtLeast(1), mapvalidator.NoNullValues(), authConfig{}},
			},
			attrWorkspace: workspaceAttribute("Workspace the secret lives in, on a server that runs with " +
				"workspaces: only the model definitions of that workspace can use it. Unset, it is the workspace of " +
				"the provider configuration, or the server's `default` workspace. **A change of this attribute, or of " +
				"the provider's workspace while this attribute is unset, replaces the secret.** A server without " +
				"workspaces shows `default` and takes no other value."),
			attrCreatedAt: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the secret was created, in milliseconds since the Unix epoch.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

// keysOfSentValue plans the keys of the value: those the state has, as long
// as the value is not sent again, which is when its version changes. They
// are what the server answers after a create or such an update, and not
// known before.
//
// It never plans a change on its own. The keys do not tell whether the
// server holds the value of the configuration, so they decide nothing: what
// sends the value is its version and nothing else.
type keysOfSentValue struct{}

func (keysOfSentValue) Description(context.Context) string {
	return "The keys stay as they are unless the value of the secret is sent again."
}

func (m keysOfSentValue) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (keysOfSentValue) PlanModifySet(ctx context.Context, req planmodifier.SetRequest, resp *planmodifier.SetResponse) {
	if req.State.Raw.IsNull() {
		return
	}
	var held, planned types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root(attrSecretValueWOVersion), &held)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root(attrSecretValueWOVersion), &planned)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if held.Equal(planned) {
		resp.PlanValue = req.StateValue
		return
	}
	resp.PlanValue = types.SetUnknown(types.StringType)
}

func (r *gatewaySecretResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// clearsAuthConfig reports whether the server takes the auth_config away
// from a secret when it is told to. An older one has no request for that.
// A server whose release is not known counts as an older one: the
// replacement that is planned then works on every server.
func clearsAuthConfig(info capability.ServerInfo) bool {
	return !info.Version.IsZero() && capability.Check(info, capability.GatewaySecretClearing) == nil
}

// ModifyPlan settles what only the server can tell: the workspace, and
// whether an update can take the auth_config away from the secret.
func (r *gatewaySecretResource) ModifyPlan(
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
	var state, planned gatewaySecretModel
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		resp.Diagnostics.Append(req.Plan.Get(ctx, &planned)...)
	}
	// The attributes that may take a replacement, and of which the plan
	// cannot tell yet.
	var open []string
	planWorkspace(ctx, r.data, gatewaySecretKind, capability.Gateway, req, resp, configured,
		func(_ *client.Client, info capability.ServerInfo) {
			if !clearsAuthConfig(info) && !req.State.Raw.IsNull() {
				// The new secret gets the value of the configuration, which
				// it needs anyway: nothing is lost with the old one but its id.
				open = planReplacementToClear(resp, clearable{attrAuthConfig, state.AuthConfig, planned.AuthConfig})
			}
		})
	if req.State.Raw.IsNull() || resp.Diagnostics.HasError() {
		return
	}
	// The replacements that the attributes decide themselves are not in the
	// response.
	var workspace types.String
	resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, path.Root(attrWorkspace), &workspace)...)
	replaced := len(resp.RequiresReplace) > 0 || !workspace.Equal(state.Workspace) ||
		!planned.Name.Equal(state.Name) || !planned.LLMProvider.Equal(state.LLMProvider)
	if !replaced {
		warnOfOpenReplacement(gatewaySecretKind, capability.GatewaySecretClearing, open, resp)
	}
}

// valueToSend reads the value of the secret from the configuration, the one
// place it is in. The validators have seen that it is there, but what was
// not known to them can still turn out to be null or empty: the server
// would take an empty value for no change in an update, and store a secret
// without a value in a create.
func valueToSend(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) map[string]string {
	var configured types.Map
	diags.Append(config.GetAttribute(ctx, path.Root(attrSecretValueWO), &configured)...)
	value := map[string]string{}
	if !configured.IsNull() && !configured.IsUnknown() {
		diags.Append(configured.ElementsAs(ctx, &value, false)...)
	}
	if len(value) == 0 && !diags.HasError() {
		diags.AddAttributeError(path.Root(attrSecretValueWO), "The value of the secret is missing",
			fmt.Sprintf("%s turned out to be null or empty. Nothing was sent to the server. A secret needs at least "+
				"one key.", attrSecretValueWO))
	}
	return value
}

// settings is what a create says about the secret besides its value.
func (m gatewaySecretModel) settings(ctx context.Context, diags *diag.Diagnostics) client.GatewaySecretSettings {
	settings := client.GatewaySecretSettings{Name: m.Name.ValueString(), Provider: m.LLMProvider.ValueString()}
	if !m.AuthConfig.IsNull() {
		settings.AuthConfig = tagsOf(ctx, m.AuthConfig, diags)
	}
	return settings
}

func (r *gatewaySecretResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan gatewaySecretModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	settings := plan.settings(ctx, &resp.Diagnostics)
	value := valueToSend(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)
	what := gatewaySecretKind

	created, err := scoped.CreateGatewaySecret(ctx, settings, value)
	if err != nil {
		conflict := nameConflict(ctx, scoped, info, what, settings.Name, err, origin, secretHolder(scoped, settings.Name))
		if conflict == nil {
			detail := gatewayFailure(scoped, what, err, origin)
			if client.IsPermissionDenied(err) && info.WorkspacesEnabled {
				detail += " " + needsARole(scoped, info)
			}
			conflict = diag.NewErrorDiagnostic("Cannot create the gateway secret", detail)
		}
		resp.Diagnostics.AddError(conflict.Summary(), withoutValues(conflict.Detail(), value))
		return
	}
	secret, err := scoped.GetGatewaySecret(ctx, created.ID)
	if err != nil {
		// The secret exists. Without it in the state the next apply would be
		// told that its own secret is in the way.
		state, stateDiags := gatewaySecretState(ctx, created, workspaceOf(scoped, info), plan.SecretValueWOVersion)
		resp.Diagnostics.Append(stateDiags...)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		resp.Diagnostics.AddError("The gateway secret was created and could not be read",
			fmt.Sprintf("The gateway secret %q was created with the id %s, and reading it back failed: %s\n\n"+
				"It is in the Terraform state. %s",
				settings.Name, created.ID, gatewayFailure(scoped, what, err, origin), taintedNote))
		return
	}
	state, diags := gatewaySecretState(ctx, secret, workspaceOf(scoped, info), plan.SecretValueWOVersion)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *gatewaySecretResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state gatewaySecretModel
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
	// configured for today: looked for elsewhere, the secret would read as
	// gone.
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	origin := workspaceOfState
	if state.CreatedAt.IsNull() {
		// Only an import leaves the time of creation open: this is the read
		// that completes it.
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	secret, err := scoped.GetGatewaySecret(ctx, id)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the secret itself, that
		// it does not exist. Nothing else is taken for that: not a 404 page,
		// not a refusal, not a workspace that is missing, not a gateway that
		// is switched off.
		tflog.Info(ctx, "the gateway secret no longer exists and leaves the state", map[string]any{attrID: id})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the gateway secret", gatewayFailure(scoped, gatewaySecretKind, err, origin))
		return
	}
	next, diags := gatewaySecretState(ctx, secret, workspaceOf(scoped, info), state.SecretValueWOVersion)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// gatewaySecretState is the state for a secret as the server returned it.
// Two things the server does not say: the workspace, which is the one the
// request went to, and the value. Of the value the state has the keys the
// server names, and the version the configuration gave it.
func gatewaySecretState(
	ctx context.Context, secret client.GatewaySecret, workspace string, version types.Int64,
) (gatewaySecretModel, diag.Diagnostics) {
	// A secret without a value has no keys, and the server leaves them out
	// of its answer. That is an empty set and not null, which is what the
	// framework makes of a list that is nil.
	keys, diags := types.SetValueFrom(ctx, types.StringType, append([]string{}, secret.Keys()...))
	// A secret without an auth_config has none in the state either: null,
	// which is what a configuration without the attribute plans.
	authConfig := types.MapNull(types.StringType)
	if len(secret.AuthConfig) > 0 {
		value, mapDiags := types.MapValueFrom(ctx, types.StringType, secret.AuthConfig)
		diags.Append(mapDiags...)
		authConfig = value
	}
	return gatewaySecretModel{
		ID:                   types.StringValue(secret.ID),
		Name:                 types.StringValue(secret.Name),
		LLMProvider:          textOrNull(secret.Provider),
		SecretValueWO:        types.MapNull(types.StringType),
		SecretValueWOVersion: version,
		SecretValueKeys:      keys,
		AuthConfig:           authConfig,
		Workspace:            types.StringValue(workspace),
		CreatedAt:            types.Int64Value(int64(secret.CreatedAt)),
	}, diags
}

// Update sends what changed, each as a whole: the value when its version
// changed, which is all that the state and the plan have of it, and the
// auth_config when it differs. The name and the provider are not among it:
// the server would answer with a success and keep both, so the plan
// replaces the secret for them.
func (r *gatewaySecretResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state gatewaySecretModel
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
	var change client.GatewaySecretChange
	if !plan.SecretValueWOVersion.Equal(state.SecretValueWOVersion) {
		change.Value = valueToSend(ctx, req.Config, &resp.Diagnostics)
	}
	switch {
	case plan.AuthConfig.Equal(state.AuthConfig):
	case !plan.AuthConfig.IsNull():
		change.AuthConfig = tagsOf(ctx, plan.AuthConfig, &resp.Diagnostics)
	case clearsAuthConfig(info):
		change.AuthConfig = client.ClearAuthConfig()
	default:
		// The plan replaces the secret for this. An apply gets here when the
		// attribute was not known to the plan and turned out to be null.
		clearing, _ := capability.Lookup(capability.GatewaySecretClearing)
		resp.Diagnostics.AddAttributeError(path.Root(attrAuthConfig), "The server cannot remove the auth_config",
			fmt.Sprintf("%s has no value any more, and a server older than MLflow %s cannot take the map away from a "+
				"secret. Nothing was sent to the server. Plan the replacement of the secret, with the -replace option.",
				attrAuthConfig, clearing.Since))
	}
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	what := gatewaySecretKind

	err := scoped.UpdateGatewaySecret(ctx, id, change)
	// Whatever the server says of a request that carried the value goes into
	// a diagnostic without it.
	said := func(text string) string { return withoutValues(text, change.Value) }
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError("Cannot change the gateway secret",
			said(sentence(what.explain(err, workspaceOfState)))+"\n\nThe secret was removed on the server since the "+
				"plan was made. Plan again: it will be planned to be created.")
		return
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.AddError("The change of the gateway secret was not confirmed",
			said(sentence(what.explain(err, workspaceOfState)))+"\n\nThe Terraform state was not changed. Apply again: "+
				"an update sets values, so it does no harm when it arrives twice.")
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot change the gateway secret",
			said(gatewayFailure(scoped, what, err, workspaceOfState)))
		return
	}
	secret, err := scoped.GetGatewaySecret(ctx, id)
	if err != nil {
		// The state stays as it was, the version of the value included: the
		// next apply sends again what it may have sent already.
		resp.Diagnostics.AddError("The gateway secret was changed and could not be read",
			gatewayFailure(scoped, what, err, workspaceOfState))
		return
	}
	next, diags := gatewaySecretState(ctx, secret, workspaceOf(scoped, info), plan.SecretValueWOVersion)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// Delete removes the secret, and says afterwards which model definitions
// it left without one. The server deletes a secret that is in use, and the
// provider does not stand against that either: a replacement of a secret
// destroys the old one before the model definitions of the same
// configuration are pointed at the new one, and a refusal would break that
// plan for everybody who has not asked for the reverse order. So the
// server is asked first who uses the secret, which it can no longer tell
// once the secret is gone.
func (r *gatewaySecretResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state gatewaySecretModel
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
	what := gatewaySecretKind

	users, usersErr := scoped.ListGatewayModelDefinitions(ctx, id)
	err := scoped.DeleteGatewaySecret(ctx, id)
	if err != nil && !client.IsNotFound(err) {
		detail := gatewayFailure(scoped, what, err, workspaceOfState)
		// Two answers do not say what became of the secret. A write whose
		// answer was lost may have been applied. And the basic-auth app
		// refuses a user who is not an administrator in the same words for a
		// secret it may not delete and for one that does not exist, which
		// this one is when the client sent the delete again after MLflow's
		// 503. A read tells, and without one nothing is said of what the
		// server holds.
		if !client.IsAmbiguousWrite(err) && !client.IsPermissionDenied(err) {
			resp.Diagnostics.AddError("Cannot delete the gateway secret", detail)
			return
		}
		switch _, readErr := scoped.GetGatewaySecret(ctx, id); {
		case client.IsNotFound(readErr):
		case readErr != nil:
			resp.Diagnostics.AddError("Cannot delete the gateway secret", fmt.Sprintf("%s\n\nWhether the secret is "+
				"deleted is not known, because reading it failed too: %s",
				sentence(detail), gatewayFailure(scoped, what, readErr, workspaceOfState)))
			return
		default:
			resp.Diagnostics.AddError("Cannot delete the gateway secret", sentence(detail)+"\n\nThe secret is still there.")
			return
		}
	}
	name := state.Name.ValueString()
	switch {
	case usersErr != nil:
		resp.Diagnostics.AddWarning("Model definitions may be left without a secret",
			fmt.Sprintf("The gateway secret %q (%s) is deleted. Before that the provider asked the server which model "+
				"definitions use it, and that failed: %s\n\nMLflow deletes a secret that is in use and leaves its "+
				"model definitions without one. %s", name, id,
				sentence(gatewayFailure(scoped, gatewayModelDefinitionKind, usersErr, workspaceOfState)), withoutSecret))
	case len(users) > 0:
		resp.Diagnostics.AddWarning("Model definitions are left without a secret",
			fmt.Sprintf("The gateway secret %q (%s) is deleted, and these model definitions used it: %s.\n\nMLflow "+
				"deletes a secret that is in use and leaves its model definitions without one. %s", name, id,
				quoted(users, func(user client.GatewayModelDefinition) (string, string) { return user.Name, user.ID }),
				withoutSecret))
	}
}

// withoutSecret ends the warning of a destroy that left model definitions
// behind: what that means for them, and the two ways on.
const withoutSecret = "A model that is called through such a model definition fails until it has a secret again. " +
	"If this apply replaces the secret, and the model definitions take their secret_id from this resource, they " +
	"get the new one before the apply is over. A replacement that also changes the name of the secret can avoid " +
	"the gap: with create_before_destroy in the lifecycle block of the secret, the new one is there before the " +
	"old one goes. Otherwise give each of them another secret_id."

// ImportState takes the id of a secret, or "<workspace>/<id>" on a server
// with workspaces. A name is refused here instead of being looked up: the
// server reads a secret by its id and by nothing else.
func (r *gatewaySecretResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 1, 2)
	if !ok || !gatewaySecretID.MatchString(parts[len(parts)-1]) {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the id of the gateway secret, such as s-3f2b8c1e5d474a9b8e069c1d2f7a4b35, or on a "+
				"server with workspaces <workspace>/<id>; got %q. A secret cannot be imported by its name. The "+
				"server lists the secrets with their ids at /api/3.0/mlflow/gateway/secrets/list.", req.ID))
		return
	}
	id := parts[len(parts)-1]
	if len(parts) == 2 &&
		!importWorkspace(ctx, r.data, gatewaySecretKind, capability.Gateway, req, resp, parts[0], id) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrID), id)...)
}
