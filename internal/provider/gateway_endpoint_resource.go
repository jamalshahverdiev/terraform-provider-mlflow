package provider

import (
	"context"
	"fmt"
	"math"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-validators/float32validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/float32default"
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
	_ resource.ResourceWithConfigure        = (*gatewayEndpointResource)(nil)
	_ resource.ResourceWithImportState      = (*gatewayEndpointResource)(nil)
	_ resource.ResourceWithModifyPlan       = (*gatewayEndpointResource)(nil)
	_ resource.ResourceWithConfigValidators = (*gatewayEndpointResource)(nil)
)

type gatewayEndpointResource struct {
	data *providerData
}

func newGatewayEndpointResource() resource.Resource {
	return &gatewayEndpointResource{}
}

// gatewayEndpointModel is the state of an endpoint. The ids the server
// gives the mappings of its models are not in it: every write of the models
// makes new ones.
type gatewayEndpointModel struct {
	ID              types.String `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Models          types.List   `tfsdk:"models"`
	RoutingStrategy types.String `tfsdk:"routing_strategy"`
	Fallback        types.Object `tfsdk:"fallback"`
	UsageTracking   types.Bool   `tfsdk:"usage_tracking"`
	ExperimentID    types.String `tfsdk:"experiment_id"`
	Tags            types.Map    `tfsdk:"tags"`
	Workspace       types.String `tfsdk:"workspace"`
	CreatedAt       types.Int64  `tfsdk:"created_at"`
}

func (r *gatewayEndpointResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_gateway_endpoint"
}

func (r *gatewayEndpointResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "An endpoint of MLflow's AI Gateway: the name under which applications call a model " +
			"through the server, and the model definitions it routes those calls to. Everything changes in place " +
			"but the workspace, and the removal of the routing strategy or of the experiment.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Id the server gave the endpoint, `e-` and 32 hexadecimal digits. It is what a " +
					"budget policy names and what `terraform import` takes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the endpoint, unique in its workspace and a part of the "+
					"address it is called at: 1 to %d characters, which is what a server on PostgreSQL stores, of "+
					"letters from `a` to `z` in either case, digits and `.`, `_`, `-`.", maxEndpointNameLength),
				Validators: []validator.String{endpointName{}},
			},
			attrModels: schema.ListNestedAttribute{
				Required: true,
				MarkdownDescription: "Model definitions the endpoint routes to, each once for a `linkage_type` at " +
					"most, and at least one of them as `" + client.GatewayPrimary + "`. The order of the list means " +
					"nothing to the server, and a change of the order alone plans nothing.",
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1), listvalidator.NoNullValues(), distinctModels{}, withPrimary{},
				},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						attrModelDefinitionID: schema.StringAttribute{
							Required: true,
							MarkdownDescription: "Id of a model definition of the same workspace: the `id` of a " +
								"`mlflow_gateway_model_definition`.",
							Validators: []validator.String{notBlank{}},
						},
						attrLinkageType: schema.StringAttribute{
							Required: true,
							MarkdownDescription: "`" + client.GatewayPrimary + "` for a model that takes its share of " +
								"the calls, or `" + client.GatewayFallback + "` for one that is tried when a primary " +
								"model fails.",
							Validators: []validator.String{stringvalidator.OneOf(client.GatewayPrimary, client.GatewayFallback)},
						},
						attrWeight: schema.Float32Attribute{
							Optional: true,
							Computed: true,
							Default:  float32default.StaticFloat32(1),
							MarkdownDescription: "Share of the calls among the primary models, `0` or more; `1` by " +
								"default. The server keeps a 32-bit float, and a number that is too large for one " +
								"is an error.",
							Validators: []validator.Float32{float32validator.AtLeast(0)},
						},
						attrFallbackOrder: schema.Int64Attribute{
							Optional: true,
							MarkdownDescription: "Place of a fallback among the fallbacks: the lowest number is tried " +
								"first, and a fallback without one last. A number of 32 bits.",
							Validators: []validator.Int64{int64validator.Between(math.MinInt32, math.MaxInt32)},
						},
					},
				},
			},
			attrRoutingStrategy: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "How the calls are shared among the primary models. The tested MLflow releases " +
					"know " + codeList(knownRoutingStrategies) + ". Any other value is an error of the plan on a " +
					"server of one of these releases; a newer server decides itself. **Removing it replaces the " +
					"endpoint**, because no update takes it away.",
				Validators: []validator.String{choiceName{example: client.GatewayTrafficSplit}},
			},
			attrFallback: schema.SingleNestedAttribute{
				Optional: true,
				MarkdownDescription: "How the endpoint goes on to its `" + client.GatewayFallback + "` models: the " +
					"strategy, and how many of them it tries. The server tries the fallbacks of an endpoint without it " +
					"too, all of them.",
				Attributes: map[string]schema.Attribute{
					attrStrategy: schema.StringAttribute{
						Required: true,
						MarkdownDescription: "The tested MLflow releases know " + codeList(knownFallbackStrategies) +
							": one fallback after the other. Any other value is an error of the plan on a server of " +
							"one of these releases; a newer server decides itself.",
						Validators: []validator.String{choiceName{example: client.GatewaySequential}},
					},
					attrMaxAttempts: schema.Int64Attribute{
						Optional: true,
						MarkdownDescription: "How many fallbacks are tried at most, `1` or more. Unset, all of them " +
							"are.",
						Validators: []validator.Int64{int64validator.Between(1, math.MaxInt32)},
					},
				},
			},
			attrUsageTracking: schema.BoolAttribute{
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
				MarkdownDescription: "Whether the server traces the calls of the endpoint to an experiment. `false` " +
					"by default, unlike in MLflow's own API. `true` needs `" + attrExperimentID + "`. The server " +
					"counts what the calls cost only with usage tracking: without it they add nothing to any budget " +
					"policy.",
			},
			attrExperimentID: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: "Id of the experiment the calls are traced to, a number: the `id` of a " +
					"`mlflow_experiment`. Name an experiment of the workspace of the endpoint; the server does " +
					"not check that. It keeps the experiment while usage tracking is switched off. **Removing it " +
					"replaces the endpoint**, because no update takes it away.",
				Validators: []validator.String{experimentNumber{}},
			},
			attrTags: tagsAttribute(fmt.Sprintf("Tags of the endpoint. A key has 1 to %d characters, of letters, "+
				"digits and `_`, `-`, `.`, space, `:`, `/`. A value has at most %d characters, which is what a server "+
				"on PostgreSQL stores, and may be empty.", maxTagKeyLength, maxTagValueLength)),
			attrWorkspace: workspaceAttribute("Workspace the endpoint lives in, on a server that runs with " +
				"workspaces: the one of its model definitions. Unset, it is the workspace of the provider " +
				"configuration, or the server's `default` workspace. **A change of this attribute, or of the " +
				"provider's workspace while this attribute is unset, replaces the endpoint.** A server without " +
				"workspaces shows `default` and takes no other value."),
			attrCreatedAt: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the endpoint was created, in milliseconds since the Unix epoch.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

// ConfigValidators holds usage tracking to an experiment of the
// configuration, where both are known.
func (r *gatewayEndpointResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{trackedUsage{}}
}

// trackedUsage refuses usage tracking without an experiment at validate.
type trackedUsage struct{}

func (trackedUsage) Description(context.Context) string {
	return attrUsageTracking + " = true needs " + attrExperimentID
}

func (v trackedUsage) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (trackedUsage) ValidateResource(
	ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse,
) {
	var tracking types.Bool
	var experimentID types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrUsageTracking), &tracking)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrExperimentID), &experimentID)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if refusal := untrackedUsage(tracking, experimentID); refusal != nil {
		resp.Diagnostics.Append(refusal)
	}
}

func (r *gatewayEndpointResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// choices returns the settings of the plan that are a choice.
func (m gatewayEndpointModel) choices(ctx context.Context, diags *diag.Diagnostics) (routing, fallback choice) {
	routing = choice{
		attribute: path.Root(attrRoutingStrategy), what: "routing strategy", value: m.RoutingStrategy,
		known: knownRoutingStrategies,
	}
	fallback = choice{
		attribute: path.Root(attrFallback).AtName(attrStrategy), what: "fallback strategy", value: types.StringNull(),
		known: knownFallbackStrategies,
	}
	if planned := fallbackOf(ctx, m.Fallback, diags); planned != nil {
		fallback.value = planned.Strategy
	}
	return routing, fallback
}

// ModifyPlan settles what the attributes cannot settle alone: the
// workspace, the strategies the server has, the replacement for what no
// update takes away, and a list of models that differs from the state in
// nothing the server keeps.
func (r *gatewayEndpointResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var configured types.String
	var planned gatewayEndpointModel
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &planned)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Once more with the values of the plan: what was not known when the
	// configuration was validated is known now, or at the latest when
	// Terraform plans again during the apply.
	if refusal := untrackedUsage(planned.UsageTracking, planned.ExperimentID); refusal != nil {
		resp.Diagnostics.Append(refusal)
		return
	}
	planWorkspace(ctx, r.data, gatewayEndpointKind, capability.Gateway, req, resp, configured,
		func(_ *client.Client, info capability.ServerInfo) {
			routing, fallback := planned.choices(ctx, &resp.Diagnostics)
			planChoices(info, resp, routing, fallback)
		})
	if req.State.Raw.IsNull() || resp.Diagnostics.HasError() {
		return
	}
	var state gatewayEndpointModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	// The server has no request that takes either of these away again: an
	// update without the routing strategy keeps it, and one with an empty
	// experiment is an error. An endpoint without them is a new endpoint.
	planReplacementToClear(resp,
		clearable{attrRoutingStrategy, state.RoutingStrategy, planned.RoutingStrategy},
		clearable{attrExperimentID, state.ExperimentID, planned.ExperimentID})

	wanted, held := modelsOf(ctx, planned.Models, &resp.Diagnostics), modelsOf(ctx, state.Models, &resp.Diagnostics)
	open := slices.ContainsFunc(wanted, func(model endpointModelModel) bool { return !model.known() })
	if resp.Diagnostics.HasError() || open {
		return
	}
	if sameModels(wanted, held) {
		// The same models in another order, or a weight written with other
		// digits for the same float: the server holds what is asked for.
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root(attrModels), state.Models)...)
	}
}

// requestModels turns the models of a plan into the ones of a request.
func requestModels(models []endpointModelModel) []client.GatewayEndpointModel {
	sent := make([]client.GatewayEndpointModel, len(models))
	for i, model := range models {
		sent[i] = client.GatewayEndpointModel{
			ModelDefinitionID: model.ModelDefinitionID.ValueString(),
			LinkageType:       model.LinkageType.ValueString(),
			Weight:            model.Weight.ValueFloat32(),
			FallbackOrder:     model.FallbackOrder.ValueInt64Pointer(),
		}
	}
	return sent
}

// requestFallback turns the fallback of a plan into the one of a request:
// nil for none.
func requestFallback(fallback *fallbackModel) *client.GatewayFallbackConfig {
	if fallback == nil {
		return nil
	}
	return &client.GatewayFallbackConfig{
		Strategy: fallback.Strategy.ValueString(), MaxAttempts: fallback.MaxAttempts.ValueInt64Pointer(),
	}
}

// settings is everything a create says about the endpoint but its tags.
func (m gatewayEndpointModel) settings(ctx context.Context, diags *diag.Diagnostics) client.GatewayEndpointSettings {
	return client.GatewayEndpointSettings{
		Name:            m.Name.ValueString(),
		Models:          requestModels(modelsOf(ctx, m.Models, diags)),
		RoutingStrategy: m.RoutingStrategy.ValueString(),
		Fallback:        requestFallback(fallbackOf(ctx, m.Fallback, diags)),
		ExperimentID:    m.ExperimentID.ValueString(),
		UsageTracking:   m.UsageTracking.ValueBool(),
	}
}

// sendable checks, right before a write, what the validators could not see
// in values that were not known to them. It reports whether the write can
// go on.
func (m gatewayEndpointModel) sendable(ctx context.Context, diags *diag.Diagnostics) bool {
	if refusal := untrackedUsage(m.UsageTracking, m.ExperimentID); refusal != nil {
		diags.Append(refusal)
	}
	models := modelsOf(ctx, m.Models, diags)
	if first, second, found := repeatedModel(models); found {
		diags.AddAttributeError(path.Root(attrModels).AtListIndex(second), "The model definition is named twice",
			fmt.Sprintf("The elements %d and %d of %s both name %s as %s. Nothing was sent to the server.", first, second,
				attrModels, models[first].ModelDefinitionID.ValueString(), models[first].LinkageType.ValueString()))
	}
	if onlyFallbacks(models) {
		diags.AddAttributeError(path.Root(attrModels), "The endpoint has no primary model",
			noPrimaryModel+" Nothing was sent to the server.")
	}
	return !diags.HasError()
}

// endpointTags is the two calls that change the tags of an endpoint.
func endpointTags(scoped *client.Client, id string) tagWriter {
	return tagWriter{
		set: func(ctx context.Context, key, value string) error {
			return scoped.SetGatewayEndpointTag(ctx, id, key, value)
		},
		remove: func(ctx context.Context, key string) error {
			return scoped.DeleteGatewayEndpointTag(ctx, id, key)
		},
	}
}

func (r *gatewayEndpointResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan gatewayEndpointModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	settings := plan.settings(ctx, &resp.Diagnostics)
	tags := tagsOf(ctx, plan.Tags, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !plan.sendable(ctx, &resp.Diagnostics) {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)
	what := gatewayEndpointKind

	created, err := scoped.CreateGatewayEndpoint(ctx, settings)
	if err != nil {
		resp.Diagnostics.Append(endpointCreateFailure(ctx, scoped, info, settings, err, origin))
		return
	}
	// The endpoint exists from here on, and the calls that follow can fail.
	// Without it in the state the next apply would be told that its own
	// endpoint is in the way.
	write := func(endpoint client.GatewayEndpoint) {
		state, stateDiags := endpointState(ctx, endpoint, workspaceOf(scoped, info), plan)
		resp.Diagnostics.Append(stateDiags...)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
	}
	write(created)
	if resp.Diagnostics.HasError() {
		return
	}
	const inState = "It is in the Terraform state. "
	if _, err := writeTags(ctx, endpointTags(scoped, created.ID), created.Tags, tags, nil); err != nil {
		// With the tags the server took before it failed, if it says.
		if endpoint, readErr := scoped.GetGatewayEndpoint(ctx, created.ID); readErr == nil {
			write(endpoint)
		}
		resp.Diagnostics.AddError("The endpoint was created and its tags could not be written",
			fmt.Sprintf("The endpoint %q was created with the id %s. MLflow takes the tags of an endpoint in calls of "+
				"their own, and one of them failed: %s\n\n%s%s", settings.Name, created.ID,
				gatewayFailure(scoped, what, err, origin), inState, taintedNote))
		return
	}
	endpoint, err := scoped.GetGatewayEndpoint(ctx, created.ID)
	if err != nil {
		resp.Diagnostics.AddError("The endpoint was created and could not be read",
			fmt.Sprintf("The endpoint %q was created with the id %s, and reading it back failed: %s\n\n%s%s",
				settings.Name, created.ID, gatewayFailure(scoped, what, err, origin), inState, taintedNote))
		return
	}
	write(endpoint)
	resp.Diagnostics.Append(plan.strategiesKept(ctx, endpoint)...)
}

// strategiesKept reports the strategies of the plan that the server does not
// hold after a write. It answers one it does not know with a success: a
// create stores none, an update keeps the routing strategy the endpoint had,
// and takes the fallback configuration away for a fallback strategy.
func (m gatewayEndpointModel) strategiesKept(ctx context.Context, endpoint client.GatewayEndpoint) diag.Diagnostics {
	var diags diag.Diagnostics
	routing, fallback := m.choices(ctx, &diags)
	for _, lost := range []diag.Diagnostic{
		routing.kept(gatewayEndpointKind, endpoint.RoutingStrategy),
		fallback.kept(gatewayEndpointKind, endpoint.Fallback.Strategy),
	} {
		if lost != nil {
			diags.Append(lost)
		}
	}
	return diags
}

// endpointCreateFailure turns the error of a create into a diagnostic. The
// server tells that a name is taken in the words of its database, and in
// those words it also refuses an experiment it does not have. So the holder
// of the name is looked up, and then the experiment, before anything is
// said, and nothing a database said is repeated. A model definition the
// server does not have is answered in the code of an object that is gone:
// there is no endpoint yet that could be meant.
func endpointCreateFailure(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, settings client.GatewayEndpointSettings,
	cause error, origin workspaceOrigin,
) diag.Diagnostic {
	const summary = "Cannot create the endpoint"
	what := gatewayEndpointKind
	// The holder of the name is asked for once, whoever needs to know.
	lookup := endpointHolder(scoped, settings.Name)
	var holder string
	var lookupErr error
	asked, find := false, lookup.find
	lookup.find = func(ctx context.Context) (string, error) {
		if !asked {
			holder, lookupErr = find(ctx)
			asked = true
		}
		return holder, lookupErr
	}
	if client.IsBadRequest(cause) {
		// nameConflict has one sentence for whatever the database refused.
		// With the name free, it may be the experiment that is missing.
		if held, err := lookup.find(ctx); err == nil && held == "" {
			if missing := experimentMissing(ctx, scoped, settings.ExperimentID, "Nothing was created."); missing != nil {
				return missing
			}
		}
	}
	conflict := nameConflict(ctx, scoped, info, what, settings.Name, cause, origin, lookup)
	switch {
	case conflict != nil:
		return conflict
	case client.IsNotFound(cause):
		return modelDefinitionMissing(cause, origin, "Nothing was created.")
	case client.IsPermissionDenied(cause):
		detail := gatewayFailure(scoped, what, cause, origin) + " " + foreignModelDefinition
		if info.WorkspacesEnabled {
			detail += " " + needsARole(scoped, info)
		}
		return diag.NewErrorDiagnostic(summary, detail)
	}
	return diag.NewErrorDiagnostic(summary, gatewayFailure(scoped, what, cause, origin))
}

func (r *gatewayEndpointResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state gatewayEndpointModel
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
	// configured for today: looked for elsewhere, the endpoint would read as
	// gone.
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	origin := workspaceOfState
	if state.CreatedAt.IsNull() {
		// Only an import leaves the time of creation open: this is the read
		// that completes it.
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	endpoint, err := scoped.GetGatewayEndpoint(ctx, id)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the endpoint itself,
		// that it does not exist: this call names nothing else. A model
		// definition or an experiment that is gone is no such answer.
		tflog.Info(ctx, "the endpoint no longer exists and leaves the state", map[string]any{attrID: id})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the endpoint", gatewayFailure(scoped, gatewayEndpointKind, err, origin))
		return
	}
	next, diags := endpointState(ctx, endpoint, workspaceOf(scoped, info), state)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// endpointState is the state for an endpoint as the server returned it.
// reference is the plan or the last state. It says three things the server
// does not: the order of the models, which the server keeps none of, the
// digits a weight was written with, and which tags of MLflow's own
// namespace the configuration manages. The workspace is the one the request
// went to.
func endpointState(
	ctx context.Context, endpoint client.GatewayEndpoint, workspace string, reference gatewayEndpointModel,
) (gatewayEndpointModel, diag.Diagnostics) {
	var diags diag.Diagnostics
	models, modelDiags := modelsState(ctx, endpoint.Models, modelsOf(ctx, reference.Models, &diags))
	diags.Append(modelDiags...)
	fallback, fallbackDiags := fallbackState(ctx, endpoint.Fallback)
	diags.Append(fallbackDiags...)
	tags, tagDiags := managedTags(ctx, endpoint.Tags, reference.Tags)
	diags.Append(tagDiags...)
	return gatewayEndpointModel{
		ID:              types.StringValue(endpoint.ID),
		Name:            types.StringValue(endpoint.Name),
		Models:          models,
		RoutingStrategy: textOrNull(endpoint.RoutingStrategy),
		Fallback:        fallback,
		UsageTracking:   types.BoolValue(endpoint.UsageTracking),
		ExperimentID:    textOrNull(endpoint.ExperimentID),
		Tags:            tags,
		Workspace:       types.StringValue(workspace),
		CreatedAt:       types.Int64Value(int64(endpoint.CreatedAt)),
	}, diags
}

// changeTo is the update that makes the endpoint of the state the planned
// one: only what differs, with two exceptions that the server forces. The
// models travel with the fallback configuration, which the server resets in
// every update that carries models and none. And usage tracking is switched
// on together with its experiment, or the server would make one.
func (m gatewayEndpointModel) changeTo(
	ctx context.Context, planned gatewayEndpointModel, diags *diag.Diagnostics,
) client.GatewayEndpointChange {
	var change client.GatewayEndpointChange
	settings := planned.settings(ctx, diags)
	if !planned.Name.Equal(m.Name) {
		change.Name = &settings.Name
	}
	fallback := settings.Fallback
	if fallback == nil {
		// The empty one is what takes a fallback configuration away.
		fallback = &client.GatewayFallbackConfig{}
	}
	if !planned.Models.Equal(m.Models) {
		change.Models, change.Fallback = settings.Models, fallback
	}
	if !planned.Fallback.Equal(m.Fallback) {
		change.Fallback = fallback
	}
	if !planned.RoutingStrategy.Equal(m.RoutingStrategy) {
		change.RoutingStrategy = &settings.RoutingStrategy
	}
	if !planned.UsageTracking.Equal(m.UsageTracking) {
		change.UsageTracking = &settings.UsageTracking
	}
	if !planned.ExperimentID.Equal(m.ExperimentID) || (change.UsageTracking != nil && settings.UsageTracking) {
		change.ExperimentID = &settings.ExperimentID
	}
	return change
}

// emptyEndpointChange reports that an update has nothing to send: what
// changes is the tags, which travel in calls of their own.
func emptyEndpointChange(change client.GatewayEndpointChange) bool {
	return change.Name == nil && len(change.Models) == 0 && change.Fallback == nil && change.RoutingStrategy == nil &&
		change.UsageTracking == nil && change.ExperimentID == nil
}

func (r *gatewayEndpointResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state gatewayEndpointModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Gateway)
	resp.Diagnostics.Append(diags...)
	wanted := tagsOf(ctx, plan.Tags, &resp.Diagnostics)
	previous := tagsOf(ctx, state.Tags, &resp.Diagnostics)
	if resp.Diagnostics.HasError() || !plan.sendable(ctx, &resp.Diagnostics) {
		return
	}
	// The plan replaces the endpoint for these two. An apply gets here when
	// the attribute was not known to the plan and turned out to be null.
	for _, attribute := range []clearable{
		{attrRoutingStrategy, state.RoutingStrategy, plan.RoutingStrategy},
		{attrExperimentID, state.ExperimentID, plan.ExperimentID},
	} {
		if !attribute.held.IsNull() && attribute.planned.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root(attribute.name), "The server cannot remove this from an endpoint",
				fmt.Sprintf("%s has no value any more, and MLflow has no request that takes it away from an endpoint. "+
					"Nothing was sent to the server. Plan again: with the value known, the plan replaces the endpoint.",
					attribute.name))
		}
	}
	change := state.changeTo(ctx, plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	what := gatewayEndpointKind

	// The server applies all of a request or nothing, so after an error the
	// state stays what it was, the old name included.
	if !emptyEndpointChange(change) {
		if err := scoped.UpdateGatewayEndpoint(ctx, id, change); err != nil {
			resp.Diagnostics.Append(endpointUpdateFailure(ctx, scoped, info, state, plan, change, err))
			return
		}
	}
	// What the server holds decides which tags are written, not what the
	// state remembers.
	endpoint, err := scoped.GetGatewayEndpoint(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Cannot read the endpoint", gatewayFailure(scoped, what, err, workspaceOfState))
		return
	}
	write := func(endpoint client.GatewayEndpoint) {
		next, stateDiags := endpointState(ctx, endpoint, workspaceOf(scoped, info), plan)
		resp.Diagnostics.Append(stateDiags...)
		resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
	}
	tagsChanged, err := writeTags(ctx, endpointTags(scoped, id), endpoint.Tags, wanted, previous)
	if tagsChanged || err != nil {
		current, readErr := scoped.GetGatewayEndpoint(ctx, id)
		switch {
		case readErr == nil:
			endpoint = current
		case err == nil:
			resp.Diagnostics.AddError("The endpoint was changed and could not be read",
				gatewayFailure(scoped, what, readErr, workspaceOfState))
			return
		}
	}
	// Also after a tag that failed: the update itself was applied, and the
	// state says what the server has.
	write(endpoint)
	if err != nil {
		resp.Diagnostics.AddError("Cannot change the tags of the endpoint",
			gatewayFailure(scoped, what, err, workspaceOfState))
		return
	}
	resp.Diagnostics.Append(plan.strategiesKept(ctx, endpoint)...)
}

// endpointUpdateFailure turns the error of an update into a diagnostic.
// Three answers need a question to the server first. The error of the
// database is the one for a name that is taken and for an experiment the
// server does not have. And "not found" is the answer for an endpoint that
// is gone as well as for a model definition the request names: a read of
// the endpoint tells which, and only the first means that the resource is
// to be created again.
func endpointUpdateFailure(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, state, plan gatewayEndpointModel,
	change client.GatewayEndpointChange, cause error,
) diag.Diagnostic {
	const summary = "Cannot change the endpoint"
	const unchanged = "The endpoint was not changed."
	what := gatewayEndpointKind
	id, name := state.ID.ValueString(), state.Name.ValueString()
	switch {
	case client.IsBadRequest(cause):
		if change.Name != nil {
			renamed := plan.Name.ValueString()
			switch holder, err := endpointNamed(scoped, renamed)(ctx); {
			case err != nil:
				return diag.NewErrorDiagnostic(summary, fmt.Sprintf("The database of the MLflow server refused the "+
					"update, which also renames the endpoint %q to %q. The provider then looked for a holder of that "+
					"name, and that failed: %s", name, renamed, gatewayFailure(scoped, what, err, workspaceOfState)))
			case holder != "" && holder != id:
				return diag.NewErrorDiagnostic("The name is in use", fmt.Sprintf("The endpoint %q cannot be renamed to "+
					"%q: that name belongs to another endpoint%s, with the id %s. Nothing was changed, and the "+
					"Terraform state keeps the old name. Choose another name.",
					name, renamed, inTheWorkspace(scoped, info), holder))
			}
		}
		if change.ExperimentID != nil {
			if missing := experimentMissing(ctx, scoped, *change.ExperimentID, unchanged); missing != nil {
				return missing
			}
		}
	case client.IsNotFound(cause):
		_, err := scoped.GetGatewayEndpoint(ctx, id)
		switch {
		case client.IsNotFound(err):
			return diag.NewErrorDiagnostic(summary, sentence(what.explain(cause, workspaceOfState))+"\n\nThe endpoint "+
				"was removed on the server since the plan was made. Plan again: it will be planned to be created.")
		case err != nil:
			return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThat is the answer for an endpoint that is gone "+
				"and for a model definition the server does not have. The provider then read the endpoint, to tell "+
				"which, and that failed: %s",
				sentence(what.explain(cause, workspaceOfState)), gatewayFailure(scoped, what, err, workspaceOfState)))
		case len(change.Models) > 0:
			return modelDefinitionMissing(cause, workspaceOfState, unchanged)
		}
		return diag.NewErrorDiagnostic(summary, what.explain(cause, workspaceOfState))
	case client.IsAmbiguousWrite(cause):
		return diag.NewErrorDiagnostic("The change of the endpoint was not confirmed",
			sentence(what.explain(cause, workspaceOfState))+"\n\nThe Terraform state was not changed. Apply again: an "+
				"update sets values, so it does no harm when it arrives twice.")
	case client.IsPermissionDenied(cause) && len(change.Models) > 0:
		return diag.NewErrorDiagnostic(summary,
			gatewayFailure(scoped, what, cause, workspaceOfState)+" "+foreignModelDefinition)
	}
	return diag.NewErrorDiagnostic(summary, gatewayFailure(scoped, what, cause, workspaceOfState))
}

// Delete removes the endpoint, and says afterwards which budget policies it
// left without a target. The server deletes an endpoint that a policy
// names, and the provider does not stand against that either: a
// replacement of an endpoint destroys the old one before the policies of
// the same configuration are pointed at the new one, and a refusal would
// break that plan for everybody who has not asked for the reverse order.
// So the server is asked first which policies are for the endpoint.
func (r *gatewayEndpointResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state gatewayEndpointModel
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
	what := gatewayEndpointKind

	policies, policiesErr := policiesFor(ctx, scoped, id)
	err := scoped.DeleteGatewayEndpoint(ctx, id)
	if err != nil && !client.IsNotFound(err) {
		detail := gatewayFailure(scoped, what, err, workspaceOfState)
		// Two answers do not say what became of the endpoint: a write whose
		// answer was lost, and the refusal of the basic-auth app, which is
		// also its answer for an endpoint that is gone. A read tells, and
		// without one nothing is said of what the server holds.
		if !client.IsAmbiguousWrite(err) && !client.IsPermissionDenied(err) {
			resp.Diagnostics.AddError("Cannot delete the endpoint", detail)
			return
		}
		switch _, readErr := scoped.GetGatewayEndpoint(ctx, id); {
		case client.IsNotFound(readErr):
		case readErr != nil:
			resp.Diagnostics.AddError("Cannot delete the endpoint", fmt.Sprintf("%s\n\nWhether the endpoint is deleted "+
				"is not known, because reading it failed too: %s",
				sentence(detail), gatewayFailure(scoped, what, readErr, workspaceOfState)))
			return
		default:
			resp.Diagnostics.AddError("Cannot delete the endpoint", sentence(detail)+"\n\nThe endpoint is still there.")
			return
		}
	}
	name := state.Name.ValueString()
	switch {
	case policiesErr != nil:
		resp.Diagnostics.AddWarning("Budget policies may be left without an endpoint",
			fmt.Sprintf("The endpoint %q (%s) is deleted. Before that the provider asked the server which budget "+
				"policies are for it, and that failed: %s\n\nMLflow deletes an endpoint that a budget policy names and "+
				"leaves the policy as it is. %s", name, id,
				sentence(gatewayFailure(scoped, budgetPolicyKind, policiesErr, workspaceOfState)), withoutEndpoint))
	case len(policies) > 0:
		resp.Diagnostics.AddWarning("Budget policies are left without an endpoint",
			fmt.Sprintf("The endpoint %q (%s) is deleted, and these budget policies were for it: %s.\n\nMLflow "+
				"deletes an endpoint that a budget policy names and leaves the policy as it is. %s",
				name, id, policyList(policies), withoutEndpoint))
	}
}

// withoutEndpoint ends the warning of a destroy that left budget policies
// behind: what that means for them, and the ways on.
const withoutEndpoint = "Such a policy limits nothing: it is for an id that no endpoint will have again. If this " +
	"apply replaces the endpoint, and the policies take their target_value from this resource, they get the new id " +
	"before the apply is over. A replacement that also changes the name of the endpoint can avoid the gap: with " +
	"create_before_destroy in the lifecycle block of the endpoint, the new one is there before the old one goes. " +
	"Otherwise give each of them another target_value, or destroy them."

// policiesFor asks the server which budget policies are for an endpoint.
func policiesFor(ctx context.Context, scoped *client.Client, endpointID string) ([]client.BudgetPolicy, error) {
	policies, err := scoped.ListBudgetPolicies(ctx)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(policies, func(policy client.BudgetPolicy) bool {
		return policy.TargetScope != client.BudgetEndpoint || policy.TargetValue != endpointID
	}), nil
}

// ImportState takes the id of an endpoint, or "<workspace>/<id>" on a
// server with workspaces. A name is refused here instead of being looked
// up: the other objects of the gateway are imported by their ids, and only
// the newest tested release reads an endpoint by its name.
func (r *gatewayEndpointResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 1, 2)
	if !ok || !gatewayEndpointID.MatchString(parts[len(parts)-1]) {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the id of the endpoint, such as e-3f2b8c1e5d474a9b8e069c1d2f7a4b35, or on a "+
				"server with workspaces <workspace>/<id>; got %q. An endpoint cannot be imported by its name. The "+
				"server lists the endpoints with their ids at /api/3.0/mlflow/gateway/endpoints/list.", req.ID))
		return
	}
	id := parts[len(parts)-1]
	if len(parts) == 2 && !importWorkspace(ctx, r.data, gatewayEndpointKind, capability.Gateway, req, resp, parts[0], id) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrID), id)...)
}
