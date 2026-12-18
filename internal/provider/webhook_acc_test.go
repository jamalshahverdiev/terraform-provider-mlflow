package provider_test

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	framework "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/provider"
)

const (
	webhookType    = "mlflow_webhook"
	webhookAddress = "mlflow_webhook.this"
)

var webhookIDPath = tfjsonpath.New("id")

// webhook is a configuration with the provider block and one webhook.
func (s site) webhook(name, url string, events []string, more ...string) string {
	return s.provider + s.webhookBlock("this", name, url, events, more...)
}

// webhookBlock renders one webhook. The events are "ENTITY ACTION" each, in
// the order they are to be written in.
func (s site) webhookBlock(label, name, url string, events []string, more ...string) string {
	written := make([]string, len(events))
	for i, event := range events {
		entity, action, _ := strings.Cut(event, " ")
		written[i] = fmt.Sprintf("{ entity = %q, action = %q }", entity, action)
	}
	lines := append([]string{
		fmt.Sprintf("url = %q", url), "events = [" + strings.Join(written, ", ") + "]",
	}, more...)
	return block(webhookType, label, s.lines(name, lines...)...)
}

// signed returns the two attributes of a secret.
func signed(secret string, version int) []string {
	return []string{fmt.Sprintf("secret_wo = %q", secret), fmt.Sprintf("secret_wo_version = %d", version)}
}

// heldWebhook is what a test expects the server to hold for a webhook.
type heldWebhook struct {
	name, url   string
	events      []string
	description string
	// status is ACTIVE when it is empty.
	status string
	// secretVersion is what the state has to say about the secret, which no
	// answer of the server mentions; zero for none.
	secretVersion int
	// workspace is the workspace; empty stands for the one of the site.
	workspace string
}

// webhookIs is a state check with two halves. The server, asked through the
// second client for the id in the state, has to hold what the test expects;
// and the state has to say what the server says, attribute by attribute.
func (s site) webhookIs(address string, want heldWebhook) statecheck.StateCheck {
	return webhookIs{site: s, address: address, want: want}
}

type webhookIs struct {
	site    site
	address string
	want    heldWebhook
}

func (c webhookIs) CheckState(
	ctx context.Context, req statecheck.CheckStateRequest, resp *statecheck.CheckStateResponse,
) {
	resp.Error = c.check(ctx, req.State)
}

func (c webhookIs) check(ctx context.Context, state *tfjson.State) error {
	attributes, err := attributesOf(state, c.address)
	if err != nil {
		return err
	}
	workspace := c.want.workspace
	if workspace == "" {
		workspace = c.site.workspace
	}
	wantStatus := c.want.status
	if wantStatus == "" {
		wantStatus = client.WebhookActive
	}
	id := fmt.Sprint(attributes["id"])
	onServer, err := c.site.in(workspace).GetWebhook(ctx, id)
	if err != nil {
		return fmt.Errorf("%s: the server does not return the webhook %q of the state: %w", c.address, id, err)
	}

	var problems []string
	differ := func(what string, got, want any) {
		if fmt.Sprint(got) != fmt.Sprint(want) {
			problems = append(problems, fmt.Sprintf("%s: %v, want %v", what, got, want))
		}
	}
	// The server against what the test expects.
	wantEvents := slices.Sorted(slices.Values(c.want.events))
	differ("name on the server", onServer.Name, c.want.name)
	differ("url on the server", onServer.URL, c.want.url)
	differ("events on the server", eventsOnServer(onServer), wantEvents)
	differ("description on the server", onServer.Description, c.want.description)
	differ("status on the server", onServer.Status, wantStatus)

	// The state against the server. A webhook without a description has
	// none in the state either: null, not an empty string.
	var description, version any
	if onServer.Description != "" {
		description = onServer.Description
	}
	if c.want.secretVersion != 0 {
		version = c.want.secretVersion
	}
	differ("name in the state", attributes["name"], onServer.Name)
	differ("url in the state", attributes["url"], onServer.URL)
	differ("events in the state", eventsInState(attributes["events"]), eventsOnServer(onServer))
	differ("description in the state", attributes["description"], description)
	differ("status in the state", attributes["status"], onServer.Status)
	differ("workspace in the state", attributes["workspace"], workspace)
	differ("creation_timestamp in the state", attributes["creation_timestamp"], onServer.CreationTimestamp)
	differ("secret_wo_version in the state", attributes["secret_wo_version"], version)
	differ("secret_wo in the state", attributes["secret_wo"], nil)
	if len(problems) > 0 {
		return fmt.Errorf("%s (webhook %q):\n  %s", c.address, id, strings.Join(problems, "\n  "))
	}
	return nil
}

func eventsOnServer(webhook client.Webhook) []string {
	names := make([]string, len(webhook.Events))
	for i, event := range webhook.Events {
		names[i] = event.Entity + " " + event.Action
	}
	slices.Sort(names)
	return names
}

func eventsInState(value any) []string {
	elements, _ := value.([]any)
	names := make([]string, len(elements))
	for i, element := range elements {
		event, _ := element.(map[string]any)
		names[i] = fmt.Sprintf("%v %v", event["entity"], event["action"])
	}
	slices.Sort(names)
	return names
}

// documentedEvents returns the events that the description of the events
// attribute lists, which are the ones the provider lets through to a server
// of a tested release.
func documentedEvents(t *testing.T) []string {
	t.Helper()
	matches := documentedEvent.FindAllStringSubmatch(describedAs(t, webhookType, "events"), -1)
	names := make([]string, len(matches))
	for i, match := range matches {
		names[i] = match[1]
	}
	slices.Sort(names)
	return names
}

// describedAs returns what the docs say of an attribute of a resource: its
// description in the schema, which the generator prints. A second name is
// an attribute of the object the first one is.
func describedAs(t *testing.T, typeName, attribute string, nested ...string) string {
	t.Helper()
	var managed framework.SchemaResponse
	for _, build := range provider.New("test")().Resources(t.Context()) {
		candidate := build()
		var metadata framework.MetadataResponse
		candidate.Metadata(t.Context(), framework.MetadataRequest{ProviderTypeName: "mlflow"}, &metadata)
		if metadata.TypeName == typeName {
			candidate.Schema(t.Context(), framework.SchemaRequest{}, &managed)
		}
	}
	described, ok := managed.Schema.Attributes[attribute]
	for _, name := range nested {
		object, isObject := described.(schema.SingleNestedAttribute)
		if !ok || !isObject {
			t.Fatalf("the provider has no %s with an object %s", typeName, attribute)
		}
		described, ok = object.Attributes[name]
		attribute += "." + name
	}
	if !ok {
		t.Fatalf("the provider has no %s with %s", typeName, attribute)
	}
	return described.GetMarkdownDescription()
}

// documentedEvent is how a description writes an event.
var documentedEvent = regexp.MustCompile("`([A-Z_]+ [A-Z_]+)`")

// webhooksNamed asks the server for the webhooks of the site with a name.
func (s site) webhooksNamed(t *testing.T, name string) []client.Webhook {
	t.Helper()
	all, err := s.server().ListWebhooks(t.Context())
	if err != nil {
		t.Fatalf("list the webhooks: %v", err)
	}
	return slices.DeleteFunc(all, func(webhook client.Webhook) bool { return webhook.Name != name })
}

// theWebhook is webhooksNamed for a name that one webhook has.
func (s site) theWebhook(t *testing.T, name string) client.Webhook {
	t.Helper()
	found := s.webhooksNamed(t, name)
	if len(found) != 1 {
		t.Fatalf("the server holds %d webhooks named %q, want one: %+v", len(found), name, found)
	}
	return found[0]
}

// createWebhook makes a webhook behind Terraform's back and removes it when
// the test is over if it is still there.
func (s site) createWebhook(t *testing.T, settings client.WebhookSettings, secret string) client.Webhook {
	t.Helper()
	server := s.server()
	created, err := server.CreateWebhook(t.Context(), settings, secret)
	if err != nil {
		t.Fatalf("create the webhook %q behind Terraform's back: %v", settings.Name, err)
	}
	cleanup := context.WithoutCancel(t.Context())
	t.Cleanup(func() {
		if err := server.DeleteWebhook(cleanup, created.ID); err != nil && !client.IsNotFound(err) &&
			!client.IsWorkspaceMissing(err) {
			t.Errorf("delete the webhook %q: %v", created.ID, err)
		}
	})
	return created
}

// webhooksDestroyed is the CheckDestroy of a webhook: none of the last
// state is left on the server.
func (s site) webhooksDestroyed(state *terraform.State) error {
	checked := 0
	for address, resource := range state.RootModule().Resources {
		if resource.Type != webhookType {
			continue
		}
		attributes := resource.Primary.Attributes
		found, err := s.in(attributes["workspace"]).GetWebhook(context.Background(), attributes["id"])
		switch {
		case err == nil:
			return fmt.Errorf("%s: the webhook is still on the server: %+v", address, found)
		case !client.IsNotFound(err):
			return fmt.Errorf("%s: the webhook on the server: %w", address, err)
		}
		checked++
	}
	if checked == 0 {
		return errors.New("the last state holds no webhook, so the destroy was not checked")
	}
	return nil
}

// delivered makes the server call the one webhook of that name now and
// returns the call as the receiver got it. It is the only thing that shows
// which secret a webhook has: no answer of the server does. The webhook has
// to listen for an event that nothing else causes, or a call for what
// another test did would arrive in between.
func (s site) delivered(t *testing.T, inbox acctest.Inbox, name string) acctest.Delivery {
	t.Helper()
	before, err := inbox.Deliveries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.server().DeliverTestEvent(t.Context(), s.theWebhook(t, name).ID)
	if err != nil || !result.Success {
		t.Fatalf("the test delivery of the webhook %q: %+v, %v", name, result, err)
	}
	after, err := inbox.Deliveries(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before)+1 {
		t.Fatalf("the receiver got %d calls from one test delivery of the webhook %q", len(after)-len(before), name)
	}
	return after[len(after)-1]
}

// signsWith is the check of a step that the calls of a webhook are signed
// with one secret and with none of the others.
func (s site) signsWith(
	t *testing.T, inbox acctest.Inbox, name, secret string, notWith ...string,
) func(*terraform.State) error {
	return func(*terraform.State) error {
		delivery := s.delivered(t, inbox, name)
		if !delivery.SignedWith(secret) {
			return fmt.Errorf("the call of the webhook %q is not signed with the secret %q: %v", name, secret, delivery.Headers)
		}
		for _, other := range notWith {
			if delivery.SignedWith(other) {
				return fmt.Errorf("the call of the webhook %q is signed with the secret %q", name, other)
			}
		}
		return nil
	}
}

// signsNot is the check of a step that a webhook has no secret.
func (s site) signsNot(t *testing.T, inbox acctest.Inbox, name string) func(*terraform.State) error {
	return func(*terraform.State) error {
		if delivery := s.delivered(t, inbox, name); delivery.Signed() {
			return fmt.Errorf("the call of the webhook %q is signed, and it should have no secret: %v", name, delivery.Headers)
		}
		return nil
	}
}

// inNoFile is the check of a step that no file Terraform wrote for this
// test holds a secret, and that the search looks where it should: the state
// holds the name of the webhook.
func inNoFile(t *testing.T, name string, secrets ...string) func(*terraform.State) error {
	return func(*terraform.State) error {
		if found := acctest.FilesOfTestWith(t, name, name); !slices.Contains(found, "terraform.tfstate") {
			return fmt.Errorf("the search for secrets does not see the state: the name of the webhook is in %v", found)
		}
		for _, secret := range secrets {
			if found := acctest.FilesOfTestWith(t, name, secret); len(found) > 0 {
				return fmt.Errorf("the secret %q is in %v", secret, found)
			}
		}
		return nil
	}
}

// all runs the checks of a step one after another.
func all(checks ...func(*terraform.State) error) func(*terraform.State) error {
	return func(state *terraform.State) error {
		for _, check := range checks {
			if err := check(state); err != nil {
				return err
			}
		}
		return nil
	}
}

// clearingAction is what the plan does to a webhook whose description or
// secret leaves the configuration. It is read from the release the lane
// declares and the capability table, never from what the server reports.
func (s site) clearingAction() (action plancheck.ResourceActionType, inPlace bool) {
	if capability.Check(s.target.Declared, capability.WebhookClearing) == nil {
		return plancheck.ResourceActionUpdate, true
	}
	return plancheck.ResourceActionReplace, false
}
