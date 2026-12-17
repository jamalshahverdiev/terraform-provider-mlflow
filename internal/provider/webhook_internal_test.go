package provider

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/client"
)

func TestWebhookSchema(t *testing.T) {
	t.Parallel()
	var managed resource.SchemaResponse
	newWebhookResource().Schema(t.Context(), resource.SchemaRequest{}, &managed)
	got := map[string]flags{}
	for name, attribute := range managed.Schema.Attributes {
		got[name] = flags{attribute.IsRequired(), attribute.IsOptional(), attribute.IsComputed(), attribute.IsSensitive()}
		// A write-only value never reaches a plan or a state. The secret is
		// the only one, and losing the flag would write it into both.
		if writeOnly := attribute.IsWriteOnly(); writeOnly != (name == "secret_wo") {
			t.Errorf("%s is write-only: %t", name, writeOnly)
		}
	}
	// Without last_updated_timestamp: every update moves it, so it would be
	// unknown in every plan.
	want := map[string]flags{
		"id":                 {computed: true},
		"name":               {required: true},
		"url":                {required: true},
		"events":             {required: true},
		"description":        {optional: true},
		"status":             {optional: true, computed: true},
		"secret_wo":          {optional: true, sensitive: true},
		"secret_wo_version":  {optional: true},
		"workspace":          {optional: true, computed: true},
		"creation_timestamp": {computed: true},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("the webhook has\n  %v\nwant\n  %v", got, want)
	}
	events := managed.Schema.Attributes["events"].GetMarkdownDescription()
	for _, event := range eventNames(knownEvents) {
		if !strings.Contains(events, "`"+event+"`") {
			t.Errorf("the description of events does not name %q", event)
		}
	}
}

// What `terraform validate` says about a webhook, without a server.
func TestValidateWebhookConfig(t *testing.T) {
	t.Parallel()
	const nameRule = "must have 1 to 63 characters, only the letters a to z and A to Z, digits"
	tests := []struct {
		name    string
		changes attributes
		wantErr string // empty: valid
	}{
		{name: "the least there can be"},
		{name: "a name of one character", changes: attributes{"name": "7"}},
		{name: "a name with everything a name can have", changes: attributes{"name": "A.b_c--9"}},
		{name: "a name of 63 characters", changes: attributes{"name": strings.Repeat("n", 63)}},
		{name: "a name of 64 characters", changes: attributes{"name": strings.Repeat("n", 64)}, wantErr: nameRule},
		{name: "an empty name", changes: attributes{"name": ""}, wantErr: nameRule},
		{name: "a name that starts with a dash", changes: attributes{"name": "-a"}, wantErr: nameRule},
		{name: "a name that ends with a period", changes: attributes{"name": "a."}, wantErr: nameRule},
		{name: "a name with a space", changes: attributes{"name": "a b"}, wantErr: nameRule},
		{name: "a name with a letter of another alphabet", changes: attributes{"name": "aéb"}, wantErr: nameRule},
		{name: "a name that ends with a line break", changes: attributes{"name": "a\n"}, wantErr: nameRule},
		{name: "a name that is not known yet", changes: attributes{"name": unknown{}}},

		{name: "a URL the provider has no opinion about", changes: attributes{"url": " FTP://Host:99999/%zz?q=1#f "}},
		{name: "a URL of 500 characters", changes: attributes{"url": strings.Repeat("ü", 500)}},
		{
			name: "a URL of 501 characters", changes: attributes{"url": strings.Repeat("u", 501)},
			wantErr: "UTF-8 character count must be at most 500",
		},
		{name: "an empty URL", changes: attributes{"url": ""}, wantErr: "The value must not be empty or only white space."},
		{name: "a URL of white space", changes: attributes{"url": " \t\x1f"}, wantErr: "The value must not be empty or only white space."},

		{name: "no event", changes: attributes{"events": events{}}, wantErr: "set must contain at least 1 elements"},
		{name: "an event that is null", changes: attributes{"events": events{"null"}}, wantErr: "This attribute contains a null value"},
		{name: "an event in lower case", changes: attributes{"events": events{"registered_model CREATED"}}, wantErr: `The name "registered_model" must be in upper case`},
		{name: "an action in lower case", changes: attributes{"events": events{"PROMPT Created"}}, wantErr: `The name "Created" must be in upper case`},
		{name: "an action that is empty", changes: attributes{"events": events{"PROMPT "}}, wantErr: `The name "" must be in upper case`},
		{name: "an event of a later release", changes: attributes{"events": events{"GATEWAY2_ROUTE CREATED"}}},
		{name: "events that are not known yet", changes: attributes{"events": unknown{}}},
		{name: "an event whose action is not known yet", changes: attributes{"events": events{"PROMPT ?"}}},

		{name: "a description of 1000 characters", changes: attributes{"description": strings.Repeat("ü", 1000)}},
		{
			name: "a description of 1001 characters", changes: attributes{"description": strings.Repeat("d", 1001)},
			wantErr: "UTF-8 character count must be between 1 and 1000",
		},
		{name: "an empty description", changes: attributes{"description": ""}, wantErr: "UTF-8 character count must be between 1 and 1000, got: 0"},

		{name: "disabled", changes: attributes{"status": "DISABLED"}},
		{name: "a status the server would store as ACTIVE", changes: attributes{"status": "PAUSED"}, wantErr: `value must be one of: ["ACTIVE" "DISABLED"]`},
		{name: "a status in lower case", changes: attributes{"status": "disabled"}, wantErr: `value must be one of: ["ACTIVE" "DISABLED"]`},

		{name: "a secret and its version", changes: attributes{"secret_wo": "s3cret", "secret_wo_version": int64(1)}},
		{name: "a secret that is not known yet", changes: attributes{"secret_wo": unknown{}, "secret_wo_version": int64(1)}},
		{name: "a secret of 687 bytes", changes: attributes{"secret_wo": strings.Repeat("s", 687), "secret_wo_version": int64(1)}},
		{
			name:    "a secret of 344 characters that take two bytes each",
			changes: attributes{"secret_wo": strings.Repeat("é", 344), "secret_wo_version": int64(1)}, wantErr: "string length must be between 1 and 687",
		},
		{
			name: "an empty secret", changes: attributes{"secret_wo": "", "secret_wo_version": int64(1)},
			wantErr: "string length must be between 1 and 687, got: 0",
		},
		{
			name: "a secret without its version", changes: attributes{"secret_wo": "s3cret"},
			wantErr: `"secret_wo_version" must be specified when "secret_wo" is specified`,
		},
		{
			name: "a version without its secret", changes: attributes{"secret_wo_version": int64(1)},
			wantErr: `"secret_wo" must be specified when "secret_wo_version" is specified`,
		},
		{name: "an empty workspace", changes: attributes{"workspace": ""}, wantErr: "string length must be at least 1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			config := attributes{"name": "notify", "url": "https://example.com", "events": events{"PROMPT CREATED"}}
			maps.Copy(config, tc.changes)
			got := texts(newProtocol(t).validateResource(webhookType, config))
			if tc.wantErr == "" && got != "" {
				t.Errorf("a valid configuration is refused: %s", got)
			}
			if tc.wantErr != "" && !strings.Contains(got, tc.wantErr) {
				t.Errorf("diagnostics = %q, want %q", got, tc.wantErr)
			}
			if secret, ok := tc.changes["secret_wo"].(string); ok && secret != "" && strings.Contains(got, secret) {
				t.Errorf("the diagnostics show the secret: %s", got)
			}
		})
	}
}

// Every known event is there once, spelt as the validator wants it.
func TestKnownEvents(t *testing.T) {
	t.Parallel()
	names := eventNames(knownEvents)
	if unique := slices.Compact(slices.Sorted(slices.Values(names))); len(unique) != len(names) {
		t.Errorf("an event is listed twice: %v", names)
	}
	for _, event := range knownEvents {
		if !eventNamePattern.MatchString(event.Entity) || !eventNamePattern.MatchString(event.Action) {
			t.Errorf("the validator refuses the known event %v", event)
		}
	}
	if got := notKnown(knownEvents); len(got) > 0 {
		t.Errorf("notKnown() of the known events = %v", got)
	}
	strange := client.WebhookEvent{Entity: "REGISTERED_MODEL", Action: "UPDATED"}
	if got := notKnown([]client.WebhookEvent{knownEvents[0], strange}); !slices.Equal(got, []client.WebhookEvent{strange}) {
		t.Errorf("notKnown() = %v, want only %v", got, strange)
	}
}

// A webhook is offered for an import after a lost create only when nothing
// tells it from what was asked for. The next apply would otherwise write
// this configuration over the webhook of somebody else.
func TestSameSettings(t *testing.T) {
	t.Parallel()
	asked := func() client.WebhookSettings {
		return client.WebhookSettings{
			Name: "notify", URL: "https://example.com", Description: "One.", Status: client.WebhookActive,
			Events: []client.WebhookEvent{{Entity: "PROMPT", Action: actionCreated}, {Entity: "PROMPT_TAG", Action: actionSet}},
		}
	}
	tests := []struct {
		name   string
		change func(onServer *client.WebhookSettings)
		want   bool
	}{
		{name: "the same", change: func(*client.WebhookSettings) {}, want: true},
		{name: "the events in another order", change: func(s *client.WebhookSettings) { slices.Reverse(s.Events) }, want: true},
		{name: "another name", change: func(s *client.WebhookSettings) { s.Name = "notify2" }},
		{name: "another URL", change: func(s *client.WebhookSettings) { s.URL = "https://example.com/" }},
		{name: "another description", change: func(s *client.WebhookSettings) { s.Description = "" }},
		{name: "another status", change: func(s *client.WebhookSettings) { s.Status = client.WebhookDisabled }},
		{name: "another event", change: func(s *client.WebhookSettings) { s.Events[1].Action = actionDeleted }},
		{name: "an event less", change: func(s *client.WebhookSettings) { s.Events = s.Events[:1] }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			onServer := asked()
			tc.change(&onServer)
			if got := sameSettings(onServer, asked()); got != tc.want {
				t.Errorf("sameSettings(%+v, %+v) = %t, want %t", onServer, asked(), got, tc.want)
			}
		})
	}
}

func TestClearsWebhooks(t *testing.T) {
	t.Parallel()
	for version, want := range map[capability.Version]bool{
		{}: false, {Major: 3, Minor: 14}: false, {Major: 3, Minor: 15, Patch: 2}: false,
		{Major: 3, Minor: 16}: true, {Major: 3, Minor: 18, Patch: 1}: true, {Major: 4}: true,
	} {
		if got := clearsWebhooks(capability.ServerInfo{Version: version, StoreType: capability.SQLStore}); got != want {
			t.Errorf("clearsWebhooks(MLflow %q) = %t, want %t", version, got, want)
		}
	}
}

func TestWebhookKind(t *testing.T) {
	t.Parallel()
	if got := importedBy(webhookKind); got != "its id" {
		t.Errorf("importedBy = %q, want its id", got)
	}
	want := "The webhook is kept in the Terraform state. If the workspace was renamed or deleted, or the webhook was moved to another one"
	if got := webhookKind.originText(workspaceOfState); !strings.HasPrefix(got, want) {
		t.Errorf("originText = %q, want it to start with %q", got, want)
	}
	plain := errors.New("no class at all")
	if got := webhookFailure(plain, workspaceOfState, knownEvents); got != plain.Error() {
		t.Errorf("webhookFailure adds to an error it has nothing to say about: %q", got)
	}
}

// The validators of a webhook that other resources do not use leave a value
// that is not known yet alone, and say the same in both descriptions.
func TestWebhookValidatorDescriptions(t *testing.T) {
	t.Parallel()
	for _, validator := range []interface {
		Description(ctx context.Context) string
		MarkdownDescription(ctx context.Context) string
	}{webhookName{}, notBlank{}, eventName{}} {
		if got := validator.Description(t.Context()); got == "" || got != validator.MarkdownDescription(t.Context()) {
			t.Errorf("%T describes itself as %q and as %q", validator, got, validator.MarkdownDescription(t.Context()))
		}
	}
}
