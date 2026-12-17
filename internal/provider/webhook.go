package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

// The entities and actions of the events of a webhook, as far as more than
// one event has them.
const (
	actionCreated = "CREATED"
	actionDeleted = "DELETED"
	actionSet     = "SET"
)

// knownEvents is every event the tested MLflow releases accept, the same
// on all of them. It says what to choose from in the docs and in errors,
// and a server of a tested release, or an older one, is not asked for any
// other. A newer server is: it may have learnt more.
var knownEvents = []client.WebhookEvent{
	{Entity: "REGISTERED_MODEL", Action: actionCreated},
	{Entity: "MODEL_VERSION", Action: actionCreated},
	{Entity: "MODEL_VERSION_TAG", Action: actionSet},
	{Entity: "MODEL_VERSION_TAG", Action: actionDeleted},
	{Entity: "MODEL_VERSION_ALIAS", Action: actionCreated},
	{Entity: "MODEL_VERSION_ALIAS", Action: actionDeleted},
	{Entity: "PROMPT", Action: actionCreated},
	{Entity: "PROMPT_VERSION", Action: actionCreated},
	{Entity: "PROMPT_TAG", Action: actionSet},
	{Entity: "PROMPT_TAG", Action: actionDeleted},
	{Entity: "PROMPT_VERSION_TAG", Action: actionSet},
	{Entity: "PROMPT_VERSION_TAG", Action: actionDeleted},
	{Entity: "PROMPT_ALIAS", Action: actionCreated},
	{Entity: "PROMPT_ALIAS", Action: actionDeleted},
	{Entity: "BUDGET_POLICY", Action: "EXCEEDED"},
}

// eventNames renders events for a sentence, each as "ENTITY ACTION".
func eventNames(events []client.WebhookEvent) []string {
	names := make([]string, len(events))
	for i, event := range events {
		names[i] = event.Entity + " " + event.Action
	}
	return names
}

// notKnown returns the events that no tested release has.
func notKnown(events []client.WebhookEvent) []client.WebhookEvent {
	return slices.DeleteFunc(slices.Clone(events), func(event client.WebhookEvent) bool {
		return slices.Contains(knownEvents, event)
	})
}

// eventModel is one element of the events attribute.
type eventModel struct {
	Entity types.String `tfsdk:"entity"`
	Action types.String `tfsdk:"action"`
}

var eventType = types.ObjectType{AttrTypes: map[string]attr.Type{
	attrEntity: types.StringType,
	attrAction: types.StringType,
}}

// eventsOf reads the events attribute. Those that are not known yet, while
// a plan is made, are left out.
func eventsOf(ctx context.Context, value types.Set, diags *diag.Diagnostics) []client.WebhookEvent {
	if value.IsNull() || value.IsUnknown() {
		return nil
	}
	var events []client.WebhookEvent
	for _, element := range value.Elements() {
		object, ok := element.(types.Object)
		if !ok || object.IsUnknown() {
			continue
		}
		var event eventModel
		diags.Append(object.As(ctx, &event, basetypes.ObjectAsOptions{})...)
		if event.Entity.IsUnknown() || event.Action.IsUnknown() {
			continue
		}
		events = append(events, client.WebhookEvent{
			Entity: event.Entity.ValueString(), Action: event.Action.ValueString(),
		})
	}
	// In one order, so that the same set is the same request every time.
	slices.SortFunc(events, compareEvents)
	return events
}

func compareEvents(a, b client.WebhookEvent) int {
	return strings.Compare(a.Entity+" "+a.Action, b.Entity+" "+b.Action)
}

// clearsWebhooks reports whether the server takes the description and the
// secret away from a webhook when it is told to. An older one answers with
// a success and keeps them. A server whose release is not known counts as
// an older one: the replacement that is planned then works on every server,
// and the update that does nothing would be found out by nobody.
func clearsWebhooks(info capability.ServerInfo) bool {
	return !info.Version.IsZero() && capability.Check(info, capability.WebhookClearing) == nil
}

// unreadableSecret explains the one error MLflow gives no reason for and
// that a user meets in normal use. Observed on every tested release: the
// answer is a 500 with an empty message, to every call about the webhook
// and to the list that would hold it.
const unreadableSecret = "The server gives no reason. For a webhook MLflow answers in this way when it cannot " +
	"decrypt the secret of the webhook. Unless the server is started with MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY, " +
	"each of its worker processes makes a key of its own when it starts, and a secret that another worker stored, " +
	"or the same one before a restart, can no longer be read. Give every process of the server the same fixed key. " +
	"A webhook whose key is lost can be neither read, changed nor deleted through the API: its row has to be " +
	"removed from the table `webhooks` of the server's database, after which the next plan creates it again."

// webhookFailure turns the error of a call about a webhook into the text of
// a diagnostic. Where MLflow gives its reason, such as an address it does
// not call, that reason is in the text as it stands. Three answers carry
// none that helps: the error of its database, the page for an error it did
// not expect, and the empty error for a secret it cannot read.
//
// events are the events the request carried, empty for a request without.
func webhookFailure(err error, origin workspaceOrigin, events []client.WebhookEvent) string {
	text := webhookKind.explain(err, origin)
	switch {
	case client.IsBadRequest(err):
		return "The database of the MLflow server refused to store the webhook. A value of the webhook is then what " +
			"the database does not take, for example because it is too long for its column."
	case client.IsUnexplained(err):
		return sentence(strings.TrimRight(text, " :")) + "\n\n" + unreadableSecret
	case client.IsCrash(err):
		text = sentence(text) + "\n\nThe server gives no reason; its log does."
		if len(notKnown(events)) > 0 {
			text += " It is how MLflow answers an event whose entity or action it does not know."
		}
	case !client.IsInvalidParameter(err):
		return text
	}
	if strange := notKnown(events); len(strange) > 0 {
		text = fmt.Sprintf("%s\n\nThe MLflow releases this provider is tested with do not have the event %s. "+
			"They have: %s.",
			sentence(text), strings.Join(eventNames(strange), ", "), strings.Join(eventNames(knownEvents), ", "))
	}
	return text
}

// sameSettings reports whether a webhook of the server is set as a create
// asked for.
func sameSettings(onServer, asked client.WebhookSettings) bool {
	held, wanted := slices.Clone(onServer.Events), slices.Clone(asked.Events)
	slices.SortFunc(held, compareEvents)
	slices.SortFunc(wanted, compareEvents)
	return onServer.Name == asked.Name && onServer.URL == asked.URL && onServer.Description == asked.Description &&
		onServer.Status == asked.Status && slices.Equal(held, wanted)
}

// unconfirmedWebhook is the error for a create whose answer was lost. The
// id of the webhook, if there is one, was in that answer, and nothing else
// identifies a webhook: names are not unique. So the provider lists the
// webhooks that could be the one and takes over none of them, not even a
// single one, which somebody else may have made. Nor does a list without
// one prove that there will be none: what gave up waiting may have been a
// proxy, with the server still at work on the request.
func unconfirmedWebhook(
	ctx context.Context, scoped *client.Client, info capability.ServerInfo, asked client.WebhookSettings, cause error,
	origin workspaceOrigin,
) diag.Diagnostic {
	const summary = "The creation of the webhook was not confirmed"
	listed, err := scoped.ListWebhooks(ctx)
	if err != nil {
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe provider then asked for the webhooks of the "+
			"server, to see whether the request was applied, and that failed too: %s\n\nBefore the next apply, check "+
			"on the server whether a webhook named %q exists%s: another apply creates one more, because the names of "+
			"webhooks are not unique.",
			sentence(webhookKind.explain(cause, origin)), sentence(webhookFailure(err, origin, nil)), asked.Name,
			inTheWorkspace(scoped, info)))
	}
	var candidates []string
	for _, webhook := range listed {
		if !sameSettings(webhook.WebhookSettings, asked) {
			continue
		}
		created := time.UnixMilli(int64(webhook.CreationTimestamp)).UTC().Format(time.RFC3339)
		command := webhookKind.importCommand(importIDIn(info, workspaceOf(scoped, info), webhook.ID))
		candidates = append(candidates, fmt.Sprintf("  created %s:  %s", created, command))
	}
	if len(candidates) == 0 {
		return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nThe server holds no webhook named %q with these "+
			"settings now. That does not prove that there will be none: the server may still be working on the "+
			"request.\n\nBefore the next apply, look at the webhooks of the server again%s, for example with "+
			"`MlflowClient().list_webhooks()`. If the webhook is there by then, import it by its id or delete it. "+
			"Another apply creates one more, because the names of webhooks are not unique.",
			sentence(webhookKind.explain(cause, origin)), asked.Name, inTheWorkspace(scoped, info)))
	}
	return diag.NewErrorDiagnostic(summary, fmt.Sprintf("%s\n\nWebhooks on the server with exactly the settings of "+
		"this resource: %d. The provider cannot tell whether this request created one or whether it was there "+
		"before: the names of webhooks are not unique, and the id was in the answer that was lost. It takes over "+
		"nothing on a guess, and another apply creates one more.\n\nCompare the time of creation. If this run "+
		"created one, import it, or delete it on the server before the next apply:\n\n%s\n\n%s",
		sentence(webhookKind.explain(cause, origin)), len(candidates), strings.Join(candidates, "\n"),
		importCommandNote))
}

// webhookID is the form of the id the server gives a webhook.
var webhookID = regexp.MustCompile(`^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`)
