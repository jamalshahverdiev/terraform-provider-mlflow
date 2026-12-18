package provider

import (
	"context"
	"fmt"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// The attributes of an endpoint that no other object has.
const (
	attrModels            = "models"
	attrModelDefinitionID = "model_definition_id"
	attrLinkageType       = "linkage_type"
	attrWeight            = "weight"
	attrFallbackOrder     = "fallback_order"
	attrRoutingStrategy   = "routing_strategy"
	attrFallback          = "fallback"
	attrStrategy          = "strategy"
	attrMaxAttempts       = "max_attempts"
	attrUsageTracking     = "usage_tracking"
	attrExperimentID      = "experiment_id"
)

// What the tested MLflow releases know for the settings of an endpoint that
// are a choice, the same on all of them. They say what to choose from in the
// docs and in errors, and a server of a tested release, or an older one, is
// not asked for any other. A newer server is: it may have learnt more.
var (
	knownRoutingStrategies  = []string{client.GatewayTrafficSplit}
	knownFallbackStrategies = []string{client.GatewaySequential}
)

// endpointModelModel is one element of the models attribute.
type endpointModelModel struct {
	ModelDefinitionID types.String  `tfsdk:"model_definition_id"`
	LinkageType       types.String  `tfsdk:"linkage_type"`
	Weight            types.Float32 `tfsdk:"weight"`
	FallbackOrder     types.Int64   `tfsdk:"fallback_order"`
}

// known reports that nothing of the model waits for the apply.
func (m endpointModelModel) known() bool {
	return !m.ModelDefinitionID.IsUnknown() && !m.LinkageType.IsUnknown() && !m.Weight.IsUnknown() &&
		!m.FallbackOrder.IsUnknown()
}

// key is what the server knows a model of an endpoint by: it takes a model
// definition once for each linkage type.
func (m endpointModelModel) key() string {
	return m.LinkageType.ValueString() + " " + m.ModelDefinitionID.ValueString()
}

// same reports whether two models are the same to the server, which keeps a
// weight as a 32-bit float.
func (m endpointModelModel) same(other endpointModelModel) bool {
	return m.key() == other.key() && m.Weight.ValueFloat32() == other.Weight.ValueFloat32() &&
		m.FallbackOrder.Equal(other.FallbackOrder)
}

var endpointModelType = types.ObjectType{AttrTypes: map[string]attr.Type{
	attrModelDefinitionID: types.StringType,
	attrLinkageType:       types.StringType,
	attrWeight:            types.Float32Type,
	attrFallbackOrder:     types.Int64Type,
}}

// fallbackModel is the fallback attribute.
type fallbackModel struct {
	Strategy    types.String `tfsdk:"strategy"`
	MaxAttempts types.Int64  `tfsdk:"max_attempts"`
}

var fallbackType = types.ObjectType{AttrTypes: map[string]attr.Type{
	attrStrategy:    types.StringType,
	attrMaxAttempts: types.Int64Type,
}}

// modelsOf reads the models attribute.
func modelsOf(ctx context.Context, value types.List, diags *diag.Diagnostics) []endpointModelModel {
	var models []endpointModelModel
	if !value.IsNull() && !value.IsUnknown() {
		diags.Append(value.ElementsAs(ctx, &models, false)...)
	}
	return models
}

// fallbackOf reads the fallback attribute; nil stands for none.
func fallbackOf(ctx context.Context, value types.Object, diags *diag.Diagnostics) *fallbackModel {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	var fallback fallbackModel
	diags.Append(value.As(ctx, &fallback, basetypes.ObjectAsOptions{})...)
	return &fallback
}

// sameModels reports whether two lists hold the same models, in whatever
// order: the server keeps none. On SQLite it answers in the order of the
// request, and on PostgreSQL in another one.
func sameModels(one, other []endpointModelModel) bool {
	if len(one) != len(other) {
		return false
	}
	left := slices.Clone(other)
	for _, model := range one {
		index := slices.IndexFunc(left, model.same)
		if index < 0 {
			return false
		}
		left = slices.Delete(left, index, index+1)
	}
	return true
}

// modelsState is the models attribute for what the server holds, in an
// order Terraform can compare: the one of reference, which is the plan or
// the last state, and after it what reference does not have, as the server
// returned it. The server's own order means nothing, and it has one only on
// SQLite, where it is the order of the request. A weight that is the float
// of reference is written with the digits of reference, so that a third
// stays what the configuration says and does not become 0.33333334.
func modelsState(
	ctx context.Context, onServer []client.GatewayEndpointModel, reference []endpointModelModel,
) (types.List, diag.Diagnostics) {
	held := make([]endpointModelModel, len(onServer))
	for i, model := range onServer {
		held[i] = endpointModelModel{
			ModelDefinitionID: types.StringValue(model.ModelDefinitionID),
			LinkageType:       types.StringValue(model.LinkageType),
			Weight:            float32Value(ctx, model.Weight),
			FallbackOrder:     types.Int64PointerValue(model.FallbackOrder),
		}
	}
	ordered := make([]endpointModelModel, 0, len(held))
	for _, wanted := range reference {
		index := slices.IndexFunc(held, func(model endpointModelModel) bool { return model.key() == wanted.key() })
		if index < 0 {
			continue
		}
		found := held[index]
		weight := wanted.Weight
		if !weight.IsNull() && !weight.IsUnknown() && weight.ValueFloat32() == found.Weight.ValueFloat32() {
			found.Weight = weight
		}
		ordered = append(ordered, found)
		held = slices.Delete(held, index, index+1)
	}
	return types.ListValueFrom(ctx, endpointModelType, append(ordered, held...))
}

// fallbackState is the fallback attribute for what the server holds: null
// for an endpoint without a fallback configuration, which the server shows
// without the object or with an empty one.
func fallbackState(ctx context.Context, onServer client.GatewayFallbackConfig) (types.Object, diag.Diagnostics) {
	if onServer.IsZero() {
		return types.ObjectNull(fallbackType.AttrTypes), nil
	}
	return types.ObjectValueFrom(ctx, fallbackType.AttrTypes, fallbackModel{
		Strategy: textOrNull(onServer.Strategy), MaxAttempts: types.Int64PointerValue(onServer.MaxAttempts),
	})
}

// distinctModels refuses a list that names a model definition twice with
// one linkage type, which the database of the server refuses in its own
// words. A model that is not known yet is left to the apply.
type distinctModels struct{}

func (distinctModels) Description(context.Context) string {
	return "must not name a model definition twice with the same linkage_type"
}

func (v distinctModels) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v distinctModels) ValidateList(ctx context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	models := modelsOf(ctx, req.ConfigValue, &resp.Diagnostics)
	if first, second, found := repeatedModel(models); found {
		resp.Diagnostics.AddAttributeError(req.Path.AtListIndex(second), "The model definition is named twice",
			fmt.Sprintf("The list %s. The elements %d and %d both name %s as %s. An endpoint routes to a model "+
				"definition once as %s and once as %s at most.", v.Description(ctx), first, second,
				models[first].ModelDefinitionID.ValueString(), models[first].LinkageType.ValueString(),
				client.GatewayPrimary, client.GatewayFallback))
	}
}

// noPrimaryModel says why an endpoint needs a primary model. The server
// stores an endpoint whose models are all fallbacks, and answers every call
// of it with the error that it has no primary model.
const noPrimaryModel = "None of the " + attrModels + " has the " + attrLinkageType + " " + client.GatewayPrimary +
	". MLflow stores such an endpoint and answers every call of it with an error: a " + client.GatewayFallback +
	" model is tried only after a primary model failed."

// withPrimary refuses a list of models without a primary one. A list with a
// linkage type that is not known yet is left to the apply.
type withPrimary struct{}

func (withPrimary) Description(context.Context) string {
	return "must have at least one model with the linkage_type " + client.GatewayPrimary
}

func (v withPrimary) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (withPrimary) ValidateList(ctx context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if onlyFallbacks(modelsOf(ctx, req.ConfigValue, &resp.Diagnostics)) {
		resp.Diagnostics.AddAttributeError(req.Path, "The endpoint has no primary model", noPrimaryModel)
	}
}

// onlyFallbacks reports that a list has models and every one of them is a
// fallback. A linkage type that is not known yet may turn out to be the
// primary one, and an empty list or a linkage type that is neither of the
// two is another validator's to refuse.
func onlyFallbacks(models []endpointModelModel) bool {
	for _, model := range models {
		if model.LinkageType.IsUnknown() || model.LinkageType.ValueString() != client.GatewayFallback {
			return false
		}
	}
	return len(models) > 0
}

// repeatedModel finds two models of a list that the server would take for
// the same one, among those that are known.
func repeatedModel(models []endpointModelModel) (first, second int, found bool) {
	seen := map[string]int{}
	for index, model := range models {
		if model.ModelDefinitionID.IsUnknown() || model.LinkageType.IsUnknown() ||
			model.ModelDefinitionID.IsNull() || model.LinkageType.IsNull() {
			continue
		}
		if earlier, repeated := seen[model.key()]; repeated {
			return earlier, index, true
		}
		seen[model.key()] = index
	}
	return 0, 0, false
}

// ownExperiment says why usage tracking needs an experiment of the
// configuration, in every place that refuses it without one.
const ownExperiment = "With usage tracking and no experiment, MLflow finds or makes an experiment named " +
	"gateway/<name of the endpoint> on its own. The endpoint does not own that experiment: it is not renamed " +
	"with the endpoint, stays behind when the endpoint is deleted, and is in no Terraform state. So this provider " +
	"never switches usage tracking on without an experiment_id: create an mlflow_experiment and name its id here."

// untrackedUsage returns the error for usage tracking without an
// experiment, and nil when the two fit. Values that are not known yet say
// nothing.
func untrackedUsage(tracking types.Bool, experimentID types.String) diag.Diagnostic {
	if tracking.IsUnknown() || experimentID.IsUnknown() || !tracking.ValueBool() || !experimentID.IsNull() {
		return nil
	}
	return diag.NewAttributeErrorDiagnostic(path.Root(attrExperimentID), "Usage tracking needs an experiment",
		fmt.Sprintf("%s is true and %s is not set. Nothing was sent to the server.\n\n%s",
			attrUsageTracking, attrExperimentID, ownExperiment))
}

// foreignModelDefinition follows a refusal of a write that names model
// definitions. The basic-auth app refuses a user who is not an
// administrator the model definition of somebody else, and on a server with
// workspaces also one that does not exist, in the words of every other
// refusal.
const foreignModelDefinition = "An endpoint can also only route to model definitions that the provider's user may " +
	"use: those it created or was granted access to."

// modelDefinitionMissing is the error for a model_definition_id the server
// has no model definition for. The server answers that in the code of an
// object that is gone, and names the ids itself.
func modelDefinitionMissing(cause error, origin workspaceOrigin, outcome string) diag.Diagnostic {
	return diag.NewAttributeErrorDiagnostic(path.Root(attrModels), "A model definition does not exist",
		fmt.Sprintf("%s\n\nThat is about %s of %s, and not about the endpoint: an endpoint routes to model "+
			"definitions of its own workspace. %s",
			sentence(gatewayEndpointKind.explain(cause, origin)), attrModelDefinitionID, attrModels, outcome))
}

// experimentMissing asks the server for the experiment a write named, after
// the database refused the write, and returns the error for an experiment
// the server does not have: the database says so as a constraint that
// failed, which no reader can act on. It returns nil when the experiment is
// there, or when the question fails.
func experimentMissing(ctx context.Context, scoped *client.Client, experimentID, outcome string) diag.Diagnostic {
	if experimentID == "" {
		return nil
	}
	if _, err := scoped.GetExperiment(ctx, experimentID); !client.IsNotFound(err) {
		return nil
	}
	return diag.NewAttributeErrorDiagnostic(path.Root(attrExperimentID), "The experiment does not exist",
		fmt.Sprintf("The server has no experiment with the id %q, which is what %s names. An endpoint traces its "+
			"calls to an experiment of its own workspace. %s", experimentID, attrExperimentID, outcome))
}
