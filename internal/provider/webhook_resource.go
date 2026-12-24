package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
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
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

var (
	_ resource.ResourceWithConfigure   = (*webhookResource)(nil)
	_ resource.ResourceWithImportState = (*webhookResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*webhookResource)(nil)
)

// The attributes of a webhook that no other object has.
const (
	attrURL             = "url"
	attrEvents          = "events"
	attrEntity          = "entity"
	attrAction          = "action"
	attrStatus          = "status"
	attrSecretWO        = "secret_wo"
	attrSecretWOVersion = "secret_wo_version"
)

type webhookResource struct {
	data *providerData
}

func newWebhookResource() resource.Resource {
	return &webhookResource{}
}

// webhookModel is the state of a webhook. SecretWO is null in every state
// and every plan: Terraform hands the value of a write-only attribute to
// the provider in the configuration only, and the code reads it from there.
type webhookModel struct {
	ID                types.String `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	URL               types.String `tfsdk:"url"`
	Events            types.Set    `tfsdk:"events"`
	Description       types.String `tfsdk:"description"`
	Status            types.String `tfsdk:"status"`
	SecretWO          types.String `tfsdk:"secret_wo"`
	SecretWOVersion   types.Int64  `tfsdk:"secret_wo_version"`
	Workspace         types.String `tfsdk:"workspace"`
	CreationTimestamp types.Int64  `tfsdk:"creation_timestamp"`
}

func (r *webhookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_webhook"
}

func (r *webhookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	clearing, _ := capability.Lookup(capability.WebhookClearing)
	resp.Schema = schema.Schema{
		MarkdownDescription: "A webhook of the MLflow server: a URL that the server calls when something happens in " +
			"the model registry, such as a new version of a registered model. With a secret the server signs every " +
			"call, so that the receiver can tell it from one of somebody else. Where the server runs MLflow's " +
			"basic-auth app, only an administrator can manage webhooks.",
		Attributes: map[string]schema.Attribute{
			attrID: schema.StringAttribute{
				Computed: true,
				MarkdownDescription: "Id the server gave the webhook, a UUID. It is what identifies the webhook and " +
					"what `terraform import` takes.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			attrName: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Name of the webhook. It does not identify the webhook: any number "+
					"of webhooks may have the same name. 1 to %d characters, of letters from `a` to `z` in either "+
					"case, digits and `.`, `_`, `-`, starting and ending with a letter or a digit.",
					maxWebhookNameLength),
				Validators: []validator.String{webhookName{}},
			},
			attrURL: schema.StringAttribute{
				Required: true,
				MarkdownDescription: fmt.Sprintf("Address the server calls, at most %d characters, which is what a "+
					"server on PostgreSQL stores. The server keeps it exactly as it is written, and decides itself "+
					"which addresses it calls: by default only `https`, and no address that is not public. It is "+
					"shown in plans and kept in the state as plain text.", maxWebhookURLLength),
				Validators: []validator.String{notBlank{}, stringvalidator.UTF8LengthAtMost(maxWebhookURLLength)},
			},
			attrEvents: schema.SetNestedAttribute{
				Required: true,
				MarkdownDescription: "Events the server calls the webhook for, at least one. The tested MLflow " +
					"releases know these, each an `entity` and an `action`: " + codeList(eventNames(knownEvents)) +
					". Any other is an error of the plan on a server of one of these releases; a newer server " +
					"decides itself, when the webhook is written.",
				Validators: []validator.Set{setvalidator.SizeAtLeast(1), setvalidator.NoNullValues()},
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						attrEntity: schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "What the event is about, in upper case, such as `MODEL_VERSION`.",
							Validators:          []validator.String{eventName{}},
						},
						attrAction: schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "What happened to it, in upper case, such as `CREATED`.",
							Validators:          []validator.String{eventName{}},
						},
					},
				},
			},
			attrDescription: schema.StringAttribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("Description of the webhook, 1 to %d characters: what a server on "+
					"PostgreSQL stores. MLflow keeps an empty description as none, so an empty string is an error; "+
					"leave the attribute out for a webhook without a description. Removing it from the "+
					"configuration updates the webhook in place from MLflow %s on, and replaces it on an older "+
					"server, which cannot remove a description.", maxWebhookDescriptionLength, clearing.Since),
				Validators: []validator.String{stringvalidator.UTF8LengthBetween(1, maxWebhookDescriptionLength)},
			},
			attrStatus: schema.StringAttribute{
				Optional:            true,
				Computed:            true,
				Default:             stringdefault.StaticString(client.WebhookActive),
				MarkdownDescription: "Whether the server calls the webhook: `ACTIVE`, the default, or `DISABLED`.",
				Validators: []validator.String{
					stringvalidator.OneOf(client.WebhookActive, client.WebhookDisabled),
				},
			},
			attrSecretWO: schema.StringAttribute{
				Optional:  true,
				Sensitive: true,
				WriteOnly: true,
				MarkdownDescription: fmt.Sprintf("Secret the server signs its calls with, 1 to %d bytes: what a "+
					"server on PostgreSQL stores, where the secret is kept encrypted. It is write-only: it is sent "+
					"to the server and is in no plan and no state. Needs `%s`, and is sent only when the webhook "+
					"is created or that attribute changes.", maxWebhookSecretBytes, attrSecretWOVersion),
				Validators: []validator.String{
					stringvalidator.LengthBetween(1, maxWebhookSecretBytes),
					stringvalidator.AlsoRequires(path.MatchRoot(attrSecretWOVersion)),
				},
			},
			attrSecretWOVersion: schema.Int64Attribute{
				Optional: true,
				MarkdownDescription: fmt.Sprintf("A number of your own that stands for the value of `%s`. Terraform "+
					"cannot see that a write-only value changed, so change this number together with the secret: "+
					"any other number sends the secret again. Needs `%s`. Removing both from the configuration "+
					"removes the secret, in place from MLflow %s on, and with a replacement of the webhook on an "+
					"older server, which cannot remove a secret.", attrSecretWO, attrSecretWO, clearing.Since),
				Validators: []validator.Int64{int64validator.AlsoRequires(path.MatchRoot(attrSecretWO))},
			},
			attrWorkspace: workspaceAttribute("Workspace the webhook lives in, on a server that runs with " +
				"workspaces: it is called for the events of that workspace. Unset, it is the workspace of the " +
				"provider configuration, or the server's `default` workspace. **A change of this attribute, or of " +
				"the provider's workspace while this attribute is unset, replaces the webhook.** A server without " +
				"workspaces shows `default` and takes no other value."),
			attrCreationTimestamp: schema.Int64Attribute{
				Computed:            true,
				MarkdownDescription: "When the webhook was created, in milliseconds since the Unix epoch.",
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *webhookResource) Configure(
	_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse,
) {
	r.data = providerDataFrom(req.ProviderData, &resp.Diagnostics)
}

// ModifyPlan settles what only the server can tell: the workspace, whether
// its release has the events of the configuration, and whether it can take
// the description or the secret away from the webhook.
func (r *webhookResource) ModifyPlan(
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
	// The attributes that may take a replacement, and of which the plan
	// cannot tell yet.
	var open []string
	planWorkspace(ctx, r.data, webhookKind, capability.Webhooks, req, resp, configured,
		func(_ *client.Client, info capability.ServerInfo) {
			planEvents(ctx, info, resp)
			if !clearsWebhooks(info) && !req.State.Raw.IsNull() {
				open = planWebhookReplacementToClear(ctx, req, resp)
			}
		})
	if req.State.Raw.IsNull() || resp.Diagnostics.HasError() {
		return
	}
	var state, planned webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(resp.Plan.Get(ctx, &planned)...)
	// The replacement for another workspace that the configuration names is
	// decided by the attribute itself, and the response does not show it.
	replaced := len(resp.RequiresReplace) > 0 || !planned.Workspace.Equal(state.Workspace)
	switch {
	case replaced && state.SecretWOVersion.IsNull() && planned.SecretWOVersion.IsNull():
		warnOfLostSecret(state, resp)
	case !replaced:
		warnOfOpenReplacement(webhookKind, capability.WebhookClearing, open, resp)
	}
}

// warnOfLostSecret says what a replacement may lose that no plan shows: a
// secret that somebody set on the server, before an import for example. The
// new webhook would not sign its calls, and a receiver that checks the
// signature would refuse every one of them.
func warnOfLostSecret(state webhookModel, resp *resource.ModifyPlanResponse) {
	resp.Diagnostics.AddWarning("The new webhook will have no secret",
		fmt.Sprintf("This plan replaces the webhook %q (%s), and the configuration has no secret for it. MLflow does "+
			"not tell whether a webhook has a secret. If this one has, set on the server by somebody else, the new "+
			"webhook will not have it: the server will not sign its calls, and a receiver that checks the signature "+
			"will refuse them.\n\nTo give the new webhook a secret, set %s and %s.",
			state.Name.ValueString(), state.ID.ValueString(), attrSecretWO, attrSecretWOVersion))
}

// planEvents refuses the events that the server is known not to have: it
// is no newer than the newest tested release, and none of those has them.
// Such a server would answer a misspelt name with an error page, in the
// middle of the apply. A newer server is left to judge for itself, so that
// an event that MLflow adds can be used at once.
func planEvents(ctx context.Context, info capability.ServerInfo, resp *resource.ModifyPlanResponse) {
	if info.Version.IsZero() || capability.Newest().Less(info.Version) {
		return
	}
	var planned types.Set
	resp.Diagnostics.Append(resp.Plan.GetAttribute(ctx, path.Root(attrEvents), &planned)...)
	strange := notKnown(eventsOf(ctx, planned, &resp.Diagnostics))
	if len(strange) == 0 {
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root(attrEvents), "The server does not have this event",
		fmt.Sprintf("MLflow %s, which the server runs, does not have the event %s. It has: %s.",
			info.Version, strings.Join(eventNames(strange), ", "), strings.Join(eventNames(knownEvents), ", ")))
}

// planWebhookReplacementToClear plans a replacement where the configuration
// no longer has the description or the secret and the server cannot take
// it away. An update would be answered with a success and change nothing:
// the description would show as a difference for ever, and the secret would
// go on signing without anybody knowing. What is lost with the old webhook
// is its id, and a secret that the state does not know of: see
// warnOfLostSecret.
//
// The version of the secret stands for the secret here, because it is what
// the state has.
func planWebhookReplacementToClear(
	ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse,
) (open []string) {
	var state, planned webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(resp.Plan.Get(ctx, &planned)...)
	return planReplacementToClear(resp,
		clearable{attrDescription, state.Description, planned.Description},
		clearable{attrSecretWOVersion, state.SecretWOVersion, planned.SecretWOVersion})
}

// settings is everything a create says about the webhook but its secret.
func (m webhookModel) settings(ctx context.Context, diags *diag.Diagnostics) client.WebhookSettings {
	return client.WebhookSettings{
		Name:   m.Name.ValueString(),
		URL:    m.URL.ValueString(),
		Events: eventsOf(ctx, m.Events, diags),
		// A description that is null is sent as an empty one, which is how
		// the server is told that there is none.
		Description: m.Description.ValueString(),
		Status:      m.Status.ValueString(),
	}
}

// secretToSend reads the secret from the configuration, the one place it
// is in. The validators hold it and its version together, but a value that
// was not known to them can still turn out to be null: the version would
// then stand for a secret the server was never given.
func secretToSend(
	ctx context.Context, config tfsdk.Config, version types.Int64, diags *diag.Diagnostics,
) types.String {
	var secret types.String
	diags.Append(config.GetAttribute(ctx, path.Root(attrSecretWO), &secret)...)
	if !version.IsNull() && secret.IsNull() {
		diags.AddAttributeError(path.Root(attrSecretWO), "The secret is missing",
			fmt.Sprintf("%s is set and %s turned out to be null. Nothing was sent to the server. Set both, or "+
				"neither.", attrSecretWOVersion, attrSecretWO))
	}
	return secret
}

func (r *webhookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan webhookModel
	var configured types.String
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(attrWorkspace), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Webhooks)
	resp.Diagnostics.Append(diags...)
	settings := plan.settings(ctx, &resp.Diagnostics)
	secret := secretToSend(ctx, req.Config, plan.SecretWOVersion, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, plan.Workspace)
	origin := namedOrProvider(configured, workspaceOfResource)

	created, err := scoped.CreateWebhook(ctx, settings, secret.ValueString())
	switch {
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.Append(unconfirmedWebhook(ctx, scoped, info, settings, err, origin))
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot create the webhook", webhookFailure(err, origin, settings.Events))
		return
	}
	webhook, err := scoped.GetWebhook(ctx, created.ID)
	if err != nil {
		// The webhook exists, and its id is in no other place than this
		// answer: without it in the state nobody would know which of the
		// webhooks of that name it is.
		state, stateDiags := webhookState(ctx, created, workspaceOf(scoped, info), plan.SecretWOVersion)
		resp.Diagnostics.Append(stateDiags...)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		resp.Diagnostics.AddError("The webhook was created and could not be read",
			fmt.Sprintf("The webhook %q was created with the id %s, and reading it back failed: %s\n\n"+
				"It is in the Terraform state. %s",
				settings.Name, created.ID, webhookFailure(err, origin, nil), taintedNote))
		return
	}
	state, diags := webhookState(ctx, webhook, workspaceOf(scoped, info), plan.SecretWOVersion)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *webhookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Webhooks)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	// In the workspace the state keeps, not in the one the provider is
	// configured for today: looked for elsewhere, the webhook would read as
	// gone.
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	origin := workspaceOfState
	if state.CreationTimestamp.IsNull() {
		// Only an import leaves the creation timestamp open: this is the
		// read that completes it.
		origin = namedOrProvider(state.Workspace, workspaceOfImportID)
	}
	webhook, err := scoped.GetWebhook(ctx, id)
	switch {
	case client.IsNotFound(err):
		// The server says, as an MLflow error about the webhook itself,
		// that it does not exist. Nothing else is taken for that.
		tflog.Info(ctx, "the webhook no longer exists and leaves the state", map[string]any{attrID: id})
		resp.State.RemoveResource(ctx)
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot read the webhook", webhookFailure(err, origin, nil))
		return
	}
	next, diags := webhookState(ctx, webhook, workspaceOf(scoped, info), state.SecretWOVersion)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// webhookState is the state for a webhook as the server returned it. Two
// things the server does not say: the workspace, which is the one the
// request went to, and whether there is a secret. The version the
// configuration gave the secret is all the state has of it.
func webhookState(
	ctx context.Context, webhook client.Webhook, workspace string, secretVersion types.Int64,
) (webhookModel, diag.Diagnostics) {
	events := make([]eventModel, len(webhook.Events))
	for i, event := range webhook.Events {
		events[i] = eventModel{Entity: types.StringValue(event.Entity), Action: types.StringValue(event.Action)}
	}
	set, diags := types.SetValueFrom(ctx, eventType, events)
	description := types.StringNull()
	if webhook.Description != "" {
		description = types.StringValue(webhook.Description)
	}
	return webhookModel{
		ID:                types.StringValue(webhook.ID),
		Name:              types.StringValue(webhook.Name),
		URL:               types.StringValue(webhook.URL),
		Events:            set,
		Description:       description,
		Status:            types.StringValue(webhook.Status),
		SecretWO:          types.StringNull(),
		SecretWOVersion:   secretVersion,
		Workspace:         types.StringValue(workspace),
		CreationTimestamp: types.Int64Value(int64(webhook.CreationTimestamp)),
	}, diags
}

// changeTo is the update that makes the webhook of the state the planned
// one, without its secret. Only what differs is in it, and the status: see
// client.WebhookChange for why each of the two matters.
func (m webhookModel) changeTo(
	ctx context.Context, planned webhookModel, diags *diag.Diagnostics,
) client.WebhookChange {
	settings := planned.settings(ctx, diags)
	change := client.WebhookChange{Status: settings.Status}
	if !planned.Name.Equal(m.Name) {
		change.Name = &settings.Name
	}
	if !planned.URL.Equal(m.URL) {
		change.URL = &settings.URL
	}
	if !planned.Events.Equal(m.Events) {
		change.Events = settings.Events
	}
	if !planned.Description.Equal(m.Description) {
		change.Description = &settings.Description
	}
	return change
}

// Update sends what changed. The secret is sent when its version changed,
// which is all that the state and the plan have of it.
func (r *webhookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state webhookModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Webhooks)
	resp.Diagnostics.Append(diags...)
	change := state.changeTo(ctx, plan, &resp.Diagnostics)
	if !plan.SecretWOVersion.Equal(state.SecretWOVersion) {
		// Without a version there is no secret either, and an empty one is
		// what removes it. The plan of a server that cannot do that has
		// replaced the webhook instead.
		secret := secretToSend(ctx, req.Config, plan.SecretWOVersion, &resp.Diagnostics).ValueString()
		change.Secret = &secret
	}
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()

	err := scoped.UpdateWebhook(ctx, id, change)
	switch {
	case client.IsNotFound(err):
		resp.Diagnostics.AddError("Cannot change the webhook", webhookKind.explain(err, workspaceOfState)+
			"\n\nThe webhook was removed on the server since the plan was made. Plan again: it will be planned to "+
			"be created.")
		return
	case client.IsAmbiguousWrite(err):
		resp.Diagnostics.AddError("The change of the webhook was not confirmed",
			sentence(webhookKind.explain(err, workspaceOfState))+"\n\nThe Terraform state was not changed. Apply "+
				"again: an update sets values, so it does no harm when it arrives twice.")
		return
	case err != nil:
		resp.Diagnostics.AddError("Cannot change the webhook", webhookFailure(err, workspaceOfState, change.Events))
		return
	}
	webhook, err := scoped.GetWebhook(ctx, id)
	if err != nil {
		// The state stays as it was, the version of the secret included:
		// the next apply sends again what it may have sent already.
		resp.Diagnostics.AddError("The webhook was changed and could not be read",
			webhookFailure(err, workspaceOfState, nil))
		return
	}
	next, diags := webhookState(ctx, webhook, workspaceOf(scoped, info), plan.SecretWOVersion)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

func (r *webhookResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state webhookModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	mlflow, info, diags := r.data.server(ctx, capability.Webhooks)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	scoped := inWorkspace(mlflow, info, state.Workspace)
	id := state.ID.ValueString()
	const summary = "Cannot delete the webhook"
	// The name goes first: see deletedWebhookName. Disabled, the webhook is
	// called for nothing between the two requests, nor after a delete that
	// fails.
	tombstone := deletedWebhookName(id)
	err := scoped.UpdateWebhook(ctx, id, client.WebhookChange{Name: &tombstone, Status: client.WebhookDisabled})
	switch {
	case client.IsNotFound(err):
		return
	case err != nil:
		detail := sentence(webhookFailure(err, workspaceOfState, nil)) + "\n\nThat was the request before the delete, " +
			"which disables the webhook and gives it a name of its own: the server keeps a webhook that is deleted, " +
			"and goes on comparing its name. The webhook was not deleted."
		if client.IsAmbiguousWrite(err) {
			detail += fmt.Sprintf(" If the server applied the request all the same, the webhook is disabled now and "+
				"has the name %q: %s", tombstone, afterAnUnfinishedDestroy)
		}
		resp.Diagnostics.AddError(summary, detail)
		return
	}
	err = scoped.DeleteWebhook(ctx, id)
	if err == nil || client.IsNotFound(err) {
		return
	}
	detail := webhookFailure(err, workspaceOfState, nil)
	if client.IsAmbiguousWrite(err) {
		// The delete may have been applied although its answer was lost. A
		// read tells, and without one nothing is said of what the server
		// holds.
		switch _, readErr := scoped.GetWebhook(ctx, id); {
		case client.IsNotFound(readErr):
			return
		case readErr != nil:
			detail = fmt.Sprintf("%s\n\nWhether the webhook is deleted is not known, because reading it failed too: %s",
				sentence(detail), webhookFailure(readErr, workspaceOfState, nil))
		default:
			detail = sentence(detail) + "\n\nThe webhook is still there."
		}
	}
	resp.Diagnostics.AddError(summary, fmt.Sprintf("%s\n\nBefore the delete the provider disabled the webhook and gave "+
		"it the name %q. If the webhook is still there: %s", sentence(detail), tombstone, afterAnUnfinishedDestroy))
}

// afterAnUnfinishedDestroy says what follows for a webhook that a destroy
// renamed and did not delete.
const afterAnUnfinishedDestroy = "the next destroy deletes it, and an apply gives it its settings back."

// deletedWebhookName is the name a webhook is given before it is deleted.
//
// The server deletes a webhook by marking it. It keeps the row for good,
// shows it in no list, and goes on comparing its name: when a workspace is
// deleted with SET_DEFAULT, nothing is moved while a webhook of it has the
// name of a webhook of the default workspace, the deleted ones on both
// sides included. Under the name it had, a deleted webhook would stand in
// the way of every such move of a webhook of that name, for good, and
// nobody could remove it. A name made of the id is in nobody's way, and is
// a name as the server wants one: 44 characters of the 63 it takes.
func deletedWebhookName(id string) string {
	return "deleted-" + id
}

// ImportState takes the id of a webhook, or "<workspace>/<id>" on a server
// with workspaces. A name is refused here instead of being looked up in
// vain: several webhooks can have it.
func (r *webhookResource) ImportState(
	ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse,
) {
	parts, ok := splitImportID(req.ID, 1, 2)
	if !ok || !webhookID.MatchString(parts[len(parts)-1]) {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("Expected the id of the webhook, a UUID such as 3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35, or on "+
				"a server with workspaces <workspace>/<id>; got %q. A webhook cannot be imported by its name, "+
				"because names are not unique. `MlflowClient().list_webhooks()` shows the id of every webhook.",
				req.ID))
		return
	}
	id := parts[len(parts)-1]
	if len(parts) == 2 && !importWorkspace(ctx, r.data, webhookKind, capability.Webhooks, req, resp, parts[0], id) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(attrID), id)...)
}
