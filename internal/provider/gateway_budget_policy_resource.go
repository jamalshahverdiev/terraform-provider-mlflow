package provider

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-validators/float64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure        = (*gatewayBudgetPolicyResource)(nil)
	_ resource.ResourceWithImportState      = (*gatewayBudgetPolicyResource)(nil)
	_ resource.ResourceWithModifyPlan       = (*gatewayBudgetPolicyResource)(nil)
	_ resource.ResourceWithConfigValidators = (*gatewayBudgetPolicyResource)(nil)
)

// The attributes of a budget policy.
const (
	attrBudgetAmount  = "budget_amount"
	attrBudgetUnit    = "budget_unit"
	attrDurationUnit  = "duration_unit"
	attrDurationValue = "duration_value"
	attrTargetScope   = "target_scope"
	attrTargetValue   = "target_value"
	attrBudgetAction  = "budget_action"
)

// maxBudgetTargetLength is the longest target a server on PostgreSQL stores
// for a budget policy.
const maxBudgetTargetLength = 255

// What the tested MLflow releases know for the settings of a budget policy
// that are a choice. The scopes are those of the newest one: the older
// releases lack some, which the capability table says for each.
var (
	knownBudgetUnits   = []string{client.BudgetUSD}
	knownBudgetActions = []string{client.BudgetAlert, client.BudgetReject}
	knownTargetScopes  = []string{client.BudgetGlobal, client.BudgetWorkspace, client.BudgetEndpoint, client.BudgetUser}
)

// longestSpan is the longest span of time the provider takes for a budget
// policy, in each unit of the tested releases: 1000 years of 12 months, of
// 52 weeks or of 365 days, which is 1000 years of the calendar for the
// months and a little less for every other unit. MLflow stores any span of
// 32 bits and cannot work out the end of one that goes beyond the year 9999.
// It then fails whenever it reads its policies, and tells nobody: it counts
// neither for that policy nor for any that is created after it. Each of
// these spans still gets its window, on the oldest and on the newest tested
// release.
var longestSpan = map[string]int64{
	"MINUTES": 525600000, "HOURS": 8760000, "DAYS": 365000, "WEEKS": 52000, "MONTHS": 12000,
}

// longestSpans renders longestSpan for a description, from the shortest
// unit to the longest: "a, b or c".
func longestSpans() string {
	units := client.BudgetDurationUnits()
	spans := make([]string, len(units))
	for i, unit := range units {
		spans[i] = fmt.Sprintf("`%d` `%s`", longestSpan[unit], unit)
	}
	last := len(spans) - 1
	return strings.Join(spans[:last], ", ") + " or " + spans[last]
}

// scopeFeatures names, for each scope that not every supported release has,
// the row of the capability table that says which server has it.
var scopeFeatures = map[string]capability.Feature{
	client.BudgetEndpoint: capability.GatewayBudgetEndpointScope,
	client.BudgetUser:     capability.GatewayBudgetUserScope,
}

type gatewayBudgetPolicyResource struct {
	data *providerData
}

func newGatewayBudgetPolicyResource() resource.Resource {
	return &gatewayBudgetPolicyResource{}
}

// gatewayBudgetPolicyModel is the state of a budget policy.
type gatewayBudgetPolicyModel struct {
	ID            types.String  `tfsdk:"id"`
	BudgetAmount  types.Float64 `tfsdk:"budget_amount"`
	BudgetUnit    types.String  `tfsdk:"budget_unit"`
	DurationUnit  types.String  `tfsdk:"duration_unit"`
	DurationValue types.Int64   `tfsdk:"duration_value"`
	TargetScope   types.String  `tfsdk:"target_scope"`
	TargetValue   types.String  `tfsdk:"target_value"`
	BudgetAction  types.String  `tfsdk:"budget_action"`
	Workspace     types.String  `tfsdk:"workspace"`
	CreatedAt     types.Int64   `tfsdk:"created_at"`
}

func (r *gatewayBudgetPolicyResource) Metadata(
	_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse,
) {
	resp.TypeName = req.ProviderTypeName + "_gateway_budget_policy"
}

func (r *gatewayBudgetPolicyResource) Schema(
	_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse,
) {
	endpointScope, _ := capability.Lookup(capability.GatewayBudgetEndpointScope)
	userScope, _ := capability.Lookup(capability.GatewayBudgetUserScope)
	// The same sentence for each attribute that is a choice.
	choiceOf := func(known []string) string {
		return "The tested MLflow releases know " + codeList(known) + ". Any other value is an error of the plan on " +
			"a server of one of these releases; a newer server decides itself."
	}
	resp.Schema = schema.Schema{
		MarkdownDescription: "A budget policy of MLflow's AI Gateway: what the calls through the gateway may cost in " +
			"a span of time, and what the server does when they cost more. A policy has no name, and any number of " +
			"policies may have the same settings. Where the server runs MLflow's basic-auth app, only an " +
			"administrator can manage budget policies.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Id the server gave the budget policy, `bp-` and 32 hexadecimal digits. It is all " +
					"that identifies the policy and what `terraform import` takes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrBudgetAmount: schema.Float64Attribute{
				Required: true,
				MarkdownDescription: "What may be spent in one span of time, in `" + attrBudgetUnit + "`: `0` or more. " +
					"With `0` and the action `" + client.BudgetReject + "` the server refuses every call.",
				Validators:    []validator.Float64{float64validator.AtLeast(0)},
				PlanModifiers: []planmodifier.Float64{sameNumber{}},
			},
			attrBudgetUnit: schema.StringAttribute{
				Optional: true,
				Computed: true,
				Default:  stringdefault.StaticString(client.BudgetUSD),
				MarkdownDescription: "Unit of the amount; `" + client.BudgetUSD + "` by default. " + choiceOf(knownBudgetUnits) +
					" **Changing it replaces the budget policy**, because no update changes it.",
				Validators:    []validator.String{choiceName{example: client.BudgetUSD}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			attrDurationUnit: schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "Unit of the span of time the amount is for. " + choiceOf(client.BudgetDurationUnits()),
				Validators:          []validator.String{choiceName{example: "DAYS"}},
			},
			attrDurationValue: schema.Int64Attribute{
				Required: true,
				MarkdownDescription: "Number of those units, `1` or more: `1` and `DAYS` make a budget for each day. " +
					"At most " + longestSpans() + ", about 1000 years each: MLflow stores a longer span too, and with " +
					"one that goes beyond the year 9999 it counts neither for that policy nor for any that is " +
					"created after it, without an error.",
				Validators: []validator.Int64{int64validator.Between(1, math.MaxInt32)},
			},
			attrTargetScope: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Whose spending counts: `%s` for all of it, `%s` for that of the "+
					"workspace, `%s` for that of one endpoint, from MLflow %s on, and `%s` for that of one user, from "+
					"MLflow %s on and with the basic-auth app. Any other value is an error of the plan on a server of a "+
					"tested release; a newer server decides itself.",
					client.BudgetGlobal, client.BudgetWorkspace, client.BudgetEndpoint, endpointScope.Since,
					client.BudgetUser, userScope.Since),
				Validators: []validator.String{choiceName{example: client.BudgetGlobal}},
			},
			attrTargetValue: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("For the scope `%s` the id of the endpoint, the `id` of a "+
					"`mlflow_gateway_endpoint`; for the scope `%s` the name of the user, which the server does not "+
					"check, of at most %d characters: what a server on PostgreSQL stores. Required for these two scopes "+
					"and not allowed for the others.", client.BudgetEndpoint, client.BudgetUser, maxBudgetTargetLength),
				Validators: []validator.String{notBlank{}, stringvalidator.UTF8LengthAtMost(maxBudgetTargetLength)},
			},
			attrBudgetAction: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("What the server does once the budget is used up: with `%s` it calls "+
					"the webhooks that listen for the event `BUDGET_POLICY` `EXCEEDED`, and with `%s` it refuses the "+
					"calls that follow. %s", client.BudgetAlert, client.BudgetReject, choiceOf(knownBudgetActions)),
				Validators: []validator.String{choiceName{example: client.BudgetAlert}},
			},
			attrWorkspace: workspaceAttribute("Workspace the budget policy lives in, on a server that runs with " +
				"workspaces, whatever its scope. Unset, it is the workspace of the provider configuration, or the " +
				"server's `default` workspace. **A change of this attribute, or of the provider's workspace while " +
				"this attribute is unset, replaces the budget policy.** A server without workspaces shows `default` " +
				"and takes no other value."),
			attrCreatedAt: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the budget policy was created, in milliseconds since the Unix epoch.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

// ConfigValidators holds the target of a policy to its scope, and its span
// of time to what the server can count for, where the two values of each
// are known.
func (r *gatewayBudgetPolicyResource) ConfigValidators(context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{scopedTarget{}, boundedSpan{}}
}

// boundedSpan refuses a span of time that is longer than longestSpan has
// for its unit.
type boundedSpan struct{}

func (boundedSpan) Description(context.Context) string {
	return attrDurationValue + " and " + attrDurationUnit + " together are at most about 1000 years"
}

func (v boundedSpan) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (boundedSpan) ValidateResource(
	ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse,
) {
	var unit types.String
	var value types.Int64
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrDurationUnit), &unit)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrDurationValue), &value)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if refusal := overlongSpan(unit, value); refusal != nil {
		resp.Diagnostics.Append(refusal)
	}
}

// overlongSpan returns the error for a span of time that is longer than
// longestSpan has for its unit, and nil for every other. Values that are not
// known yet say nothing, and neither does a unit that no tested release has:
// how long its spans may be is for the server that has it to say.
func overlongSpan(unit types.String, value types.Int64) diag.Diagnostic {
	if !isSet(unit) || value.IsNull() || value.IsUnknown() {
		return nil
	}
	most, bounded := longestSpan[unit.ValueString()]
	if !bounded || value.ValueInt64() <= most {
		return nil
	}
	return diag.NewAttributeErrorDiagnostic(path.Root(attrDurationValue), "The span of time is too long",
		fmt.Sprintf("%s is %d and %s is %s, which is a longer span than the provider takes: at most %d %s, about "+
			"1000 years. MLflow stores a longer span too. With one that goes beyond the year 9999 it counts neither "+
			"for that policy nor for any that is created after it, and says nothing of it.",
			attrDurationValue, value.ValueInt64(), attrDurationUnit, unit.ValueString(), most, unit.ValueString()))
}

// refusals returns the errors for what a policy cannot be written with: a
// target that does not fit its scope, and a span of time that is too long.
// A write asks once more, because a value that no plan knew is known then.
func (m gatewayBudgetPolicyModel) refusals() diag.Diagnostics {
	var refusals diag.Diagnostics
	if refusal := misfitTarget(m.TargetScope, m.TargetValue); refusal != nil {
		refusals.Append(refusal)
	}
	if refusal := overlongSpan(m.DurationUnit, m.DurationValue); refusal != nil {
		refusals.Append(refusal)
	}
	return refusals
}

// scopedTarget refuses a target for a scope that has none, and a scope that
// needs a target without one.
type scopedTarget struct{}

func (scopedTarget) Description(context.Context) string {
	return fmt.Sprintf("%s is required for the scopes %s and %s and not allowed for any other",
		attrTargetValue, client.BudgetEndpoint, client.BudgetUser)
}

func (v scopedTarget) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (scopedTarget) ValidateResource(
	ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse,
) {
	var scope, target types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrTargetScope), &scope)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrTargetValue), &target)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if refusal := misfitTarget(scope, target); refusal != nil {
		resp.Diagnostics.Append(refusal)
	}
}

// misfitTarget returns the error for a target that does not fit its scope,
// and nil when the two fit. Values that are not known yet say nothing, and
// neither does a scope that no tested release has: what goes with it is
// for the server that has it to say.
func misfitTarget(scope, target types.String) diag.Diagnostic {
	if scope.IsUnknown() || target.IsUnknown() || scope.IsNull() {
		return nil
	}
	_, targeted := scopeFeatures[scope.ValueString()]
	switch {
	case targeted && target.IsNull():
		return diag.NewAttributeErrorDiagnostic(path.Root(attrTargetValue), "The scope needs a target",
			fmt.Sprintf("%s is %s and %s is not set. A policy with this scope is for one endpoint or one user: name "+
				"it in %s.", attrTargetScope, scope.ValueString(), attrTargetValue, attrTargetValue))
	case !targeted && !target.IsNull() &&
		(scope.ValueString() == client.BudgetGlobal || scope.ValueString() == client.BudgetWorkspace):
		return diag.NewAttributeErrorDiagnostic(path.Root(attrTargetValue), "The scope has no target",
			fmt.Sprintf("%s is %s, and %s is only for the scopes %s and %s. Remove it.", attrTargetScope,
				scope.ValueString(), attrTargetValue, client.BudgetEndpoint, client.BudgetUser))
	}
	return nil
}

func (r *gatewayBudgetPolicyResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// choices returns the settings of a policy that are a choice.
func (m gatewayBudgetPolicyModel) choices() []choice {
	return []choice{
		{attribute: path.Root(attrBudgetUnit), what: "budget unit", value: m.BudgetUnit, known: knownBudgetUnits},
		{
			attribute: path.Root(attrDurationUnit), what: "duration unit", value: m.DurationUnit,
			known: client.BudgetDurationUnits(),
		},
		{attribute: path.Root(attrTargetScope), what: "target scope", value: m.TargetScope, known: knownTargetScopes},
		{attribute: path.Root(attrBudgetAction), what: "budget action", value: m.BudgetAction, known: knownBudgetActions},
	}
}

// ModifyPlan settles what only the server can tell: the workspace, and
// whether its release has the unit, the action and the scope of the
// configuration.
func (r *gatewayBudgetPolicyResource) ModifyPlan(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var configured types.String
	var planned gatewayBudgetPolicyModel
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &planned)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Once more with the values of the plan: what was not known when the
	// configuration was validated is known now, or at the latest when
	// Terraform plans again during the apply.
	if refusals := planned.refusals(); refusals.HasError() {
		resp.Diagnostics.Append(refusals...)
		return
	}
	planWorkspace(ctx, r.data, budgetPolicyKind, capability.GatewayBudgets, req, resp, configured,
		func(_ *client.Client, info capability.ServerInfo) {
			planChoices(info, resp, planned.choices()...)
			planScope(info, resp, planned.TargetScope)
		})
}

// planScope refuses a scope that the server is too old for, or that needs
// the basic-auth app on a server without it, in the one sentence of the
// capability table. The server itself answers such a scope as a name it
// does not know, without saying what it would take.
func planScope(info capability.ServerInfo, resp *resource.ModifyPlanResponse, scope types.String) {
	feature, gated := scopeFeatures[scope.ValueString()]
	if !isSet(scope) || !gated {
		return
	}
	if err := capability.Check(info, feature); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root(attrTargetScope), "The server does not have this target scope",
			sentence(err.Error()))
	}
}

// settings is everything a create says about the policy.
func (m gatewayBudgetPolicyModel) settings() client.BudgetPolicySettings {
	return client.BudgetPolicySettings{
		Unit: m.BudgetUnit.ValueString(), Amount: m.BudgetAmount.ValueFloat64(),
		Duration:    client.BudgetDuration{Unit: m.DurationUnit.ValueString(), Value: m.DurationValue.ValueInt64()},
		TargetScope: m.TargetScope.ValueString(), TargetValue: m.TargetValue.ValueString(),
		Action: m.BudgetAction.ValueString(),
	}
}

// budgetFailure turns the error of a call about a budget policy into the
// text of a diagnostic. MLflow answers a name it does not know with a
// number, "Invalid target_scope: 0", so what the tested releases have is
// said after it, and for a scope which release has it.
func budgetFailure(scoped *client.Client, err error, origin workspaceOrigin, sent gatewayBudgetPolicyModel) string {
	text := gatewayFailure(scoped, budgetPolicyKind, err, origin)
	if !client.IsInvalidParameter(err) {
		return text
	}
	if strange := strangeChoices(sent.choices()...); strange != "" {
		return sentence(text) + "\n\n" + strange
	}
	if feature, gated := scopeFeatures[sent.TargetScope.ValueString()]; gated {
		row, _ := capability.Lookup(feature)
		text = fmt.Sprintf("%s\n\nMLflow answers a name it does not know in this way. The target scope %s needs MLflow "+
			"%s or newer.", sentence(text), sent.TargetScope.ValueString(), row.Since)
	}
	return text
}

// targetMissing is the error for a policy whose endpoint the server does
// not have. The server answers that in the code of an object that is gone,
// and it is never the policy that is meant by it here.
func targetMissing(scoped *client.Client, info capability.ServerInfo, endpointID, outcome string) diag.Diagnostic {
	return diag.NewAttributeErrorDiagnostic(path.Root(attrTargetValue), "The endpoint does not exist",
		fmt.Sprintf("The server has no endpoint with the id %q%s, which is what %s names. A budget policy with the "+
			"scope %s is for an endpoint of its own workspace. %s",
			endpointID, inTheWorkspace(scoped, info), attrTargetValue, client.BudgetEndpoint, outcome))
}

func (r *gatewayBudgetPolicyResource) Create(
	ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse,
) {
	var plan gatewayBudgetPolicyModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.GatewayBudgets)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals()...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)
	settings := plan.settings()

	created, err := scoped.CreateBudgetPolicy(ctx, settings)
	switch {
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.Append(unconfirmedBudgetPolicy(ctx, scoped, info, settings, err, origin))
		return
	case client.IsNotFound(err):
		// There is no policy yet that could be missing.
		resp.Diagnostics.Append(targetMissing(scoped, info, settings.TargetValue, "Nothing was created."))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot create the budget policy", budgetFailure(scoped, err, origin, plan))
		return
	}
	policy, err := scoped.GetBudgetPolicy(ctx, created.ID)
	if err != nil {
		// The policy exists, and its id is in no other place than this
		// answer: without it in the state nobody would know which of the
		// policies with these settings it is.
		resp.Diagnostics.Append(resp.State.Set(ctx, budgetPolicyState(ctx, created, workspaceOf(scoped, info), plan))...)
		resp.Diagnostics.AddError("The budget policy was created and could not be read",
			fmt.Sprintf("The budget policy was created with the id %s, and reading it back failed: %s\n\n"+
				"It is in the Terraform state. %s", created.ID, budgetFailure(scoped, err, origin, plan), taintedNote))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, budgetPolicyState(ctx, policy, workspaceOf(scoped, info), plan))...)
}

func (r *gatewayBudgetPolicyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state gatewayBudgetPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.GatewayBudgets)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// In the workspace the state keeps, not in the one the provider is
	// configured for today: looked for elsewhere, the policy would read as
	// gone.
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	origin := workspaceOfState
	if state.CreatedAt.IsNull() {
		// Only an import leaves the time of creation open: this is the read
		// that completes it.
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	policy, err := scoped.GetBudgetPolicy(ctx, id)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the policy itself, that
		// it does not exist: this call names nothing else. A policy whose
		// endpoint is gone is no such answer. It is returned as it was.
		tflog.Info(ctx, "the budget policy no longer exists and leaves the state", map[string]any{attrID: id})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the budget policy", budgetFailure(scoped, err, origin, state))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, budgetPolicyState(ctx, policy, workspaceOf(scoped, info), state))...)
}

// budgetPolicyState is the state for a budget policy as the server returned
// it. The server does not say the workspace, which is the one the request
// went to. reference is the plan or the last state: an amount that is the
// float of reference is written with the digits of reference.
func budgetPolicyState(
	ctx context.Context, policy client.BudgetPolicy, workspace string, reference gatewayBudgetPolicyModel,
) gatewayBudgetPolicyModel {
	amount := float64Value(ctx, policy.Amount)
	wanted := reference.BudgetAmount
	if !wanted.IsNull() && !wanted.IsUnknown() && wanted.ValueFloat64() == policy.Amount {
		amount = wanted
	}
	return gatewayBudgetPolicyModel{
		ID:            types.StringValue(policy.ID),
		BudgetAmount:  amount,
		BudgetUnit:    types.StringValue(policy.Unit),
		DurationUnit:  types.StringValue(policy.Duration.Unit),
		DurationValue: types.Int64Value(policy.Duration.Value),
		TargetScope:   types.StringValue(policy.TargetScope),
		TargetValue:   textOrNull(policy.TargetValue),
		BudgetAction:  types.StringValue(policy.Action),
		Workspace:     types.StringValue(workspace),
		CreatedAt:     types.Int64Value(int64(policy.CreatedAt)),
	}
}

// changeTo is the update that makes the policy of the state the planned
// one: only what differs. The target is among it only when it changes,
// because the server looks for the endpoint whenever a request names one:
// a policy whose endpoint was deleted could not be changed at all
// otherwise. A scope that changes takes its target along.
func (m gatewayBudgetPolicyModel) changeTo(planned gatewayBudgetPolicyModel) client.BudgetPolicyChange {
	var change client.BudgetPolicyChange
	settings := planned.settings()
	if !planned.BudgetAmount.Equal(m.BudgetAmount) {
		change.Amount = &settings.Amount
	}
	if !planned.DurationUnit.Equal(m.DurationUnit) || !planned.DurationValue.Equal(m.DurationValue) {
		change.Duration = &settings.Duration
	}
	if !planned.BudgetAction.Equal(m.BudgetAction) {
		change.Action = &settings.Action
	}
	scopeChanges := !planned.TargetScope.Equal(m.TargetScope)
	if scopeChanges {
		change.TargetScope = &settings.TargetScope
	}
	if !planned.TargetValue.IsNull() && (scopeChanges || !planned.TargetValue.Equal(m.TargetValue)) {
		change.TargetValue = &settings.TargetValue
	}
	return change
}

func (r *gatewayBudgetPolicyResource) Update(
	ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse,
) {
	var plan, state gatewayBudgetPolicyModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.GatewayBudgets)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(plan.refusals()...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	what := budgetPolicyKind
	change := state.changeTo(plan)

	err := scoped.UpdateBudgetPolicy(ctx, id, change)
	switch {
	case client.IsNotFound(err):
		// The answer for a policy that is gone and for an endpoint the
		// request names and the server does not have: a read of the policy
		// tells which.
		_, readErr := scoped.GetBudgetPolicy(ctx, id)
		switch {
		case client.IsNotFound(readErr):
			resp.Diagnostics.AddError("Cannot change the budget policy", sentence(what.explain(err, workspaceOfState))+
				"\n\nThe budget policy was removed on the server since the plan was made. Plan again: it will be "+
				"planned to be created.")
		case readErr != nil:
			resp.Diagnostics.AddError("Cannot change the budget policy", fmt.Sprintf("%s\n\nThat is the answer for a "+
				"budget policy that is gone and for an endpoint the server does not have. The provider then read the "+
				"policy, to tell which, and that failed: %s",
				sentence(what.explain(err, workspaceOfState)), budgetFailure(scoped, readErr, workspaceOfState, plan)))
		case change.TargetValue != nil:
			resp.Diagnostics.Append(targetMissing(scoped, info, *change.TargetValue, "The budget policy was not changed."))
		default:
			resp.Diagnostics.AddError("Cannot change the budget policy", what.explain(err, workspaceOfState))
		}
		return
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.AddError("The change of the budget policy was not confirmed",
			sentence(what.explain(err, workspaceOfState))+"\n\nThe Terraform state was not changed. Apply again: an "+
				"update sets values, so it does no harm when it arrives twice.")
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot change the budget policy", budgetFailure(scoped, err, workspaceOfState, plan))
		return
	}
	policy, err := scoped.GetBudgetPolicy(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("The budget policy was changed and could not be read",
			budgetFailure(scoped, err, workspaceOfState, plan))
		return
	}
	next := budgetPolicyState(ctx, policy, workspaceOf(scoped, info), plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
	// The server answers a name it does not know with a success in an
	// update, and keeps what it had.
	held := []string{policy.Unit, policy.Duration.Unit, policy.TargetScope, policy.Action}
	for i, sent := range plan.choices() {
		if lost := sent.kept(what, held[i]); lost != nil {
			resp.Diagnostics.Append(lost)
		}
	}
}

func (r *gatewayBudgetPolicyResource) Delete(
	ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse,
) {
	var state gatewayBudgetPolicyModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.GatewayBudgets)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	err := scoped.DeleteBudgetPolicy(ctx, id)
	if err == nil || client.IsNotFound(err) {
		return
	}
	detail := budgetFailure(scoped, err, workspaceOfState, state)
	if client.IsAmbiguousWrite(err) {
		// The delete may have been applied although its answer was lost. A
		// read tells, and without one nothing is said of what the server
		// holds.
		switch _, readErr := scoped.GetBudgetPolicy(ctx, id); {
		case client.IsNotFound(readErr):
			return
		case readErr != nil:
			detail = fmt.Sprintf("%s\n\nWhether the budget policy is deleted is not known, because reading it failed "+
				"too: %s", sentence(detail), budgetFailure(scoped, readErr, workspaceOfState, state))
		default:
			detail = sentence(detail) + "\n\nThe budget policy is still there."
		}
	}
	resp.Diagnostics.AddError("Cannot delete the budget policy", detail)
}

// policyText renders the settings of a policy for a sentence.
func policyText(settings client.BudgetPolicySettings) string {
	text := fmt.Sprintf("%s %s in %d %s, %s, %s", strconv.FormatFloat(settings.Amount, 'f', -1, 64), settings.Unit,
		settings.Duration.Value, settings.Duration.Unit, settings.TargetScope, settings.Action)
	if settings.TargetValue != "" {
		text += ", for " + settings.TargetValue
	}
	return text
}

// policyList renders budget policies for a sentence, each with its id and
// its settings: a policy has no name.
func policyList(policies []client.BudgetPolicy) string {
	parts := make([]string, len(policies))
	for i, policy := range policies {
		parts[i] = fmt.Sprintf("%s (%s)", policy.ID, policyText(policy.BudgetPolicySettings))
	}
	return strings.Join(parts, "; ")
}

// unconfirmedBudgetPolicy is the error for a create whose answer was lost.
// The id of the policy, if there is one, was in that answer, and nothing
// else identifies a budget policy: it has no name, and any number of
// policies may have the same settings. So the provider lists the policies
// that could be the one and takes over none of them, not even a single one,
// which somebody else may have made. Nor does a list without one prove that
// there will be none: what gave up waiting may have been a proxy, with the
// server still at work on the request.
func unconfirmedBudgetPolicy(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, asked client.BudgetPolicySettings,
	cause error, origin workspaceOrigin,
) diag.Diagnostic {
	const summary = "The creation of the budget policy was not confirmed"
	what := budgetPolicyKind
	const oneMore = "another apply creates one more, because nothing about a budget policy is unique"
	listed, err := scoped.ListBudgetPolicies(ctx)
	if err != nil {
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then asked for the budget policies of "+
			"the server, to see whether the request was applied, and that failed too: %s\n\nBefore the next apply, "+
			"check on the server whether a budget policy with these settings exists%s (%s): %s.",
			sentence(what.explain(cause, origin)), sentence(gatewayFailure(scoped, what, err, origin)),
			inTheWorkspace(scoped, info), policyText(asked), oneMore))
	}
	var candidates []string
	for _, policy := range listed {
		if policy.BudgetPolicySettings != asked {
			continue
		}
		created := time.UnixMilli(int64(policy.CreatedAt)).UTC().Format(time.RFC3339)
		command := what.importCommand(importIDIn(info, workspaceOf(scoped, info), policy.ID))
		candidates = append(candidates, fmt.Sprintf("  created %s:  %s", created, command))
	}
	if len(candidates) == 0 {
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe server holds no budget policy with these "+
			"settings now (%s). That does not prove that there will be none: the server may still be working on the "+
			"request.\n\nBefore the next apply, look at the budget policies of the server again%s, at "+
			"/api/3.0/mlflow/gateway/budgets/list. If the policy is there by then, import it by its id or delete it: %s.",
			sentence(what.explain(cause, origin)), policyText(asked), inTheWorkspace(scoped, info), oneMore))
	}
	return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nBudget policies on the server with exactly the settings "+
		"of this resource: %d. The provider cannot tell whether this request created one or whether it was there "+
		"before: a budget policy has no name, and the id was in the answer that was lost. It takes over nothing on a "+
		"guess, and %s.\n\nCompare the time of creation. If this run created one, import it, or delete it on the "+
		"server before the next apply:\n\n%s\n\n%s",
		sentence(what.explain(cause, origin)), len(candidates), oneMore, strings.Join(candidates, "\n"),
		importCommandNote))
}

// ImportState takes the id of a budget policy, or "<workspace>/<id>" on a
// server with workspaces. Nothing else identifies one.
func (r *gatewayBudgetPolicyResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 1, 2)
	if !ok || !budgetPolicyID.MatchString(parts[len(parts)-1]) {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the id of the budget policy, such as bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35, or on a "+
				"server with workspaces <workspace>/<id>; got %q. The server lists the budget policies with their ids "+
				"at /api/3.0/mlflow/gateway/budgets/list.", req.ID))
		return
	}
	id := parts[len(parts)-1]
	if len(parts) == 2 &&
		!importWorkspace(ctx, r.data, budgetPolicyKind, capability.GatewayBudgets, req, resp, parts[0], id) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrID), id)...)
}
