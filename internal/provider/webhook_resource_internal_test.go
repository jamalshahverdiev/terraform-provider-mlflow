package provider

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

const (
	webhookType = "mlflow_webhook"

	// The webhook of webhook-create.json.
	probeWebhook = "362a60ac-5a8e-45d8-bc97-981bd4f29d21"

	webhooksRoute       = " /api/2.0/mlflow/webhooks"
	webhookCreateRoute  = "POST" + webhooksRoute
	webhookListRoute    = "GET" + webhooksRoute
	webhookGetRoute     = "GET" + webhooksRoute + "/" + probeWebhook
	webhookUpdateRoute  = "PATCH" + webhooksRoute + "/" + probeWebhook
	webhookDeleteRoute  = "DELETE" + webhooksRoute + "/" + probeWebhook
	webhookRead         = "webhooks/" + probeWebhook
	webhookList         = "webhooks?max_results=1000"
	webhookDeleteLine   = "DELETE " + webhookRead
	probeSecret         = "a-secret-nobody-may-see"
	webhookNeedsAnAdmin = "Webhooks: the provider's user must be an administrator"
)

// webhookConfig is a configuration of the webhook of webhook-create.json,
// with the events in another order than the server gives them.
func webhookConfig(changes attributes) attributes {
	config := attributes{
		"name": "probe-hook", "url": "https://Example.com/Hook?b=2&a=1#Frag", "description": "A webhook for the probes.",
		"events": events{"REGISTERED_MODEL CREATED", "MODEL_VERSION_TAG SET"},
	}
	maps.Copy(config, changes)
	return config
}

// webhookProbe is the state of that webhook.
func webhookProbe(changes attributes) attributes {
	state := attributes{
		"id": probeWebhook, "name": "probe-hook", "url": "https://Example.com/Hook?b=2&a=1#Frag",
		"events":      events{"MODEL_VERSION_TAG SET", "REGISTERED_MODEL CREATED"},
		"description": "A webhook for the probes.", "status": "ACTIVE", "secret_wo": nil, "secret_wo_version": nil,
		"workspace": "default", "creation_timestamp": int64(1797528322058),
	}
	maps.Copy(state, changes)
	return state
}

// probeRequest is the body of a create of that webhook, and of an update
// that changes everything.
func probeRequest(more ...string) string {
	return changeRequest(append([]string{
		`"name":"probe-hook"`, `"url":"https://Example.com/Hook?b=2\u0026a=1#Frag"`,
		`"events":[{"entity":"MODEL_VERSION_TAG","action":"SET"},{"entity":"REGISTERED_MODEL","action":"CREATED"}]`,
		`"description":"A webhook for the probes."`, `"status":"ACTIVE"`,
	}, more...)...)
}

// changeRequest is the body of an update, which has what changes and the
// status.
func changeRequest(members ...string) string {
	return " {" + strings.Join(members, ",") + "}"
}

// webhookBody is a webhook in forms no recording has: another id, another
// status, other settings.
func webhookBody(id, name, description, status string, created int64) string {
	text := ""
	if description != "" {
		text = fmt.Sprintf(`"description":%q,`, description)
	}
	return fmt.Sprintf(`{"webhook_id":%q,"name":%q,%s"url":"https://Example.com/Hook?b=2&a=1#Frag",`+
		`"events":[{"entity":"MODEL_VERSION_TAG","action":"SET"},{"entity":"REGISTERED_MODEL","action":"CREATED"}],`+
		`"status":%q,"creation_timestamp":%d,"last_updated_timestamp":%d}`, id, name, text, status, created, created+1)
}

func oneWebhook(webhook string) answer {
	return ok(`{"webhook":` + webhook + `}`)
}

func webhookFound(t *testing.T) answer {
	t.Helper()
	return ok(recorded(t, "webhook-create.json"))
}

func webhookNotFound(t *testing.T) answer {
	t.Helper()
	return answer{status: http.StatusNotFound, body: recorded(t, "webhook-not-found.json")}
}

func refusedWith(t *testing.T, status int, file string) answer {
	t.Helper()
	return answer{status: status, body: recorded(t, file)}
}

// noSecret fails when a secret of the tests is in a diagnostic, and when
// there are diagnostics and no secret that could be in them: the look for
// it would then prove nothing.
func noSecret(t *testing.T, config attributes, diagnostics []*tfprotov6.Diagnostic) {
	t.Helper()
	got := texts(diagnostics)
	if got != "" && config["secret_wo"] != probeSecret {
		t.Error("the case ends with diagnostics, and its configuration has no secret to look for in them")
	}
	if strings.Contains(got, probeSecret) {
		t.Errorf("the diagnostics show the secret:\n%s", got)
	}
}

func TestWebhookCreate(t *testing.T) {
	withSecret := attributes{"secret_wo": probeSecret, "secret_wo_version": int64(7)}
	// with is the configuration with changes and a secret. Every case that
	// ends with an error has one, so that noSecret has something to find.
	with := func(changes attributes) attributes {
		config := webhookConfig(withSecret)
		maps.Copy(config, changes)
		return config
	}
	const createLine = "POST webhooks"
	secretMember := fmt.Sprintf(`"secret":%q`, probeSecret)
	twin := func(id, name, status string) string {
		return webhookBody(id, name, "A webhook for the probes.", status, 1797528322058)
	}
	tests := []struct {
		name         string
		workspaces   bool
		version      string
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			name: "created: the state is what the server returns, the events in any order", config: webhookConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, webhookFound(t)).on(webhookGetRoute, webhookFound(t))
			},
			wantState:    webhookProbe(nil),
			wantRequests: []string{createLine + probeRequest(), webhookRead},
		},
		{
			name: "created with a secret: sent once, and only its version is in the state", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, webhookFound(t)).on(webhookGetRoute, webhookFound(t))
			},
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(7)}),
			wantRequests: []string{createLine + probeRequest(secretMember), webhookRead},
		},
		{
			name: "every attribute of the state is the server's, and none the plan's", config: webhookConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, webhookFound(t)).
					on(webhookGetRoute, oneWebhook(webhookBody("the-id", "as-the-server-has-it", "", "DISABLED", 7)))
			},
			wantState: webhookProbe(attributes{
				"id": "the-id", "name": "as-the-server-has-it", "description": nil, "status": "DISABLED", "creation_timestamp": int64(7),
			}),
			wantRequests: []string{createLine + probeRequest(), webhookRead},
		},
		{
			name: "in a workspace", workspaces: true, config: webhookConfig(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, webhookFound(t)).on(webhookGetRoute, webhookFound(t))
			},
			wantState:    webhookProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{createLine + probeRequest() + " [in team-a]", webhookRead + " [in team-a]"},
		},
		{
			name: "created and not read back: in the state all the same, with what the create answered", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, webhookFound(t)).on(webhookGetRoute, badGateway)
			},
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(7)}),
			wantRequests: []string{createLine + probeRequest(secretMember), webhookRead},
			wantErrors: []string{
				"The webhook was created and could not be read", "was created with the id " + probeWebhook, "It is in the Terraform state.",
				"tainted",
			},
		},
		{
			// A server whose workers do not share a key: another worker
			// cannot read what this one stored.
			name: "created with a secret that the server cannot read back", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, webhookFound(t)).
					on(webhookGetRoute, refusedWith(t, http.StatusInternalServerError, "webhook-secret-unreadable.json"))
			},
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(7)}),
			wantRequests: []string{createLine + probeRequest(secretMember), webhookRead},
			wantErrors:   []string{"The webhook was created and could not be read", "HTTP 500 INTERNAL_ERROR.", "The server gives no reason.", "MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY"},
		},
		{
			name: "an address the server does not call: its own sentence", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusBadRequest, "webhook-invalid-scheme.json"))
			},
			wantRequests: []string{createLine + probeRequest(secretMember)},
			wantErrors:   []string{"Cannot create the webhook", "Invalid webhook URL scheme: 'ftp'. Allowed schemes are: http, https."},
			wantAbsent:   []string{"do not have the event"},
		},
		{
			name: "an event that a newer server does not know either: more than its error page", version: "3.99.0",
			config: with(attributes{"events": events{"REGISTERED_MODEL CREATED", "NOTHING CREATED"}}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusInternalServerError, "webhook-unknown-event.html"))
			},
			wantRequests: []string{"POST webhooks" + strings.Replace(probeRequest(secretMember), `{"entity":"MODEL_VERSION_TAG","action":"SET"}`, `{"entity":"NOTHING","action":"CREATED"}`, 1)},
			wantErrors: []string{
				"Cannot create the webhook", "It is how MLflow answers an event whose entity or action it does not know.",
				"do not have the event NOTHING CREATED. They have: REGISTERED_MODEL CREATED, MODEL_VERSION CREATED,",
			},
		},
		{
			name: "a pair that a newer server refuses with a reason", version: "3.99.0",
			config: with(attributes{"events": events{"MODEL_VERSION_TAG SET", "REGISTERED_MODEL UPDATED"}}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusBadRequest, "webhook-invalid-event.json"))
			},
			wantRequests: []string{"POST webhooks" + strings.Replace(probeRequest(secretMember), `"REGISTERED_MODEL","action":"CREATED"`, `"REGISTERED_MODEL","action":"UPDATED"`, 1)},
			wantErrors: []string{
				"Invalid action 'updated' for entity 'registered_model'. Valid actions are: ['created']",
				"do not have the event REGISTERED_MODEL UPDATED.",
			},
			wantAbsent: []string{"The server gives no reason"},
		},
		{
			name: "an error page for events the server has: nothing is said about them", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusInternalServerError, "webhook-unknown-event.html"))
			},
			wantRequests: []string{createLine + probeRequest(secretMember)},
			wantErrors:   []string{"Cannot create the webhook", `an HTML page titled "500 Internal Server Error"`, "The server gives no reason; its log does."},
			wantAbsent:   []string{"event"},
		},
		{
			name: "a value the database does not take: without its words", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusBadRequest, "webhook-url-too-long-postgres.json"))
			},
			wantRequests: []string{createLine + probeRequest(secretMember)},
			wantErrors:   []string{"Cannot create the webhook", "The database of the MLflow server refused to store the webhook."},
			wantAbsent:   []string{"character varying", "psycopg"},
		},
		{
			name: "refused", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{createLine + probeRequest(secretMember)},
			wantErrors:   []string{"The server refuses this to the provider's user.", "lets only an administrator read, create, change or delete webhooks."},
			wantAbsent:   []string{"it created or was granted access to", "state rm"},
		},
		{
			// The event is one the provider does not know, and has nothing
			// to do with the refusal.
			name: "refused by a newer server, with an event of its own", version: "3.99.0",
			config: with(attributes{"events": events{"REGISTERED_MODEL CREATED", "NOTHING CREATED"}}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusForbidden, "forbidden.txt"))
			},
			wantRequests: []string{createLine + strings.Replace(probeRequest(secretMember), `{"entity":"MODEL_VERSION_TAG","action":"SET"}`, `{"entity":"NOTHING","action":"CREATED"}`, 1)},
			wantErrors:   []string{"The server refuses this to the provider's user."},
			wantAbsent:   []string{"do not have the event", "NOTHING"},
		},
		{
			name: "a workspace the server does not have", workspaces: true, config: with(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusNotFound, "workspace-not-found.json"))
			},
			wantRequests: []string{createLine + probeRequest(secretMember) + " [in team-a]"},
			wantErrors:   []string{"Cannot create the webhook", "The workspace is the one the workspace attribute of this resource names."},
		},
		{
			// A proxy that gave up says nothing about the server, which may
			// store the webhook a moment later.
			name: "the answer is lost, and no webhook has these settings: there may be one yet", workspaces: true,
			config: with(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				// One with another name, one with another status.
				server.on(webhookCreateRoute, badGateway).on(webhookListRoute,
					ok(`{"webhooks":[`+twin("a", "another", "ACTIVE")+","+twin("b", "probe-hook", "DISABLED")+`]}`))
			},
			wantRequests: []string{createLine + probeRequest(secretMember) + " [in team-a]", webhookList + " [in team-a]"},
			wantErrors: []string{
				"The creation of the webhook was not confirmed", "the server may have applied the request all the same",
				`The server holds no webhook named "probe-hook" with these settings now.`, "the server may still be working on the request",
				`Before the next apply, look at the webhooks of the server again in the workspace "team-a"`, "Another apply creates one more",
			},
			wantAbsent: []string{"terraform import", "was not applied", "Apply again"},
		},
		{
			name: "a success that is the page of a proxy: the same as an answer that is lost", config: webhookConfig(withSecret),
			script: func(_ *testing.T, server *scripted) {
				server.on(webhookCreateRoute, ok("<html><title>Sign in</title></html>")).
					on(webhookListRoute, ok(`{"webhooks":[`+twin("the-first", "probe-hook", "ACTIVE")+`]}`))
			},
			wantRequests: []string{createLine + probeRequest(secretMember), webhookList},
			wantErrors: []string{
				"The creation of the webhook was not confirmed", "the answer is not the JSON MLflow sends",
				"terraform import mlflow_webhook.<name> the-first",
			},
		},
		{
			name: "a success without the id of the webhook: the same", config: webhookConfig(withSecret),
			script: func(_ *testing.T, server *scripted) {
				server.on(webhookCreateRoute, ok(`{"webhook":{"name":"probe-hook"}}`)).
					on(webhookListRoute, ok(`{"webhooks":[`+twin("the-first", "probe-hook", "ACTIVE")+`]}`))
			},
			wantRequests: []string{createLine + probeRequest(secretMember), webhookList},
			wantErrors:   []string{"The creation of the webhook was not confirmed", "terraform import mlflow_webhook.<name> the-first"},
		},
		{
			name: "the answer is lost, and a webhook has these settings: named, and not taken over", workspaces: true,
			config: with(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, refusedWith(t, http.StatusServiceUnavailable, "temporarily-unavailable.json")).
					on(webhookListRoute, ok(`{"webhooks":[`+twin("the-first", "probe-hook", "ACTIVE")+","+twin("b", "another", "ACTIVE")+`]}`))
			},
			wantRequests: []string{createLine + probeRequest(secretMember) + " [in team-a]", webhookList + " [in team-a]"},
			wantErrors: []string{
				"The creation of the webhook was not confirmed", "with exactly the settings of this resource: 1.",
				"cannot tell whether this request created one", "another apply creates one more",
				"created 2026-12-17T17:25:22Z:  terraform import mlflow_webhook.<name> team-a/the-first", "`tofu import`",
			},
			wantAbsent: []string{"team-a/b"},
		},
		{
			name: "the answer is lost, and two webhooks have these settings", config: webhookConfig(withSecret),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, badGateway).
					on(webhookListRoute, ok(`{"webhooks":[`+twin("the-first", "probe-hook", "ACTIVE")+","+twin("the-second", "probe-hook", "ACTIVE")+`]}`))
			},
			wantRequests: []string{createLine + probeRequest(secretMember), webhookList},
			wantErrors: []string{
				"with exactly the settings of this resource: 2.",
				"terraform import mlflow_webhook.<name> the-first", "terraform import mlflow_webhook.<name> the-second",
			},
		},
		{
			name: "the answer is lost, and the list too", config: webhookConfig(withSecret),
			script: func(_ *testing.T, server *scripted) {
				server.on(webhookCreateRoute, badGateway).on(webhookListRoute, badGateway)
			},
			wantRequests: []string{createLine + probeRequest(secretMember), webhookList},
			wantErrors: []string{
				"The creation of the webhook was not confirmed", "The provider then asked for the webhooks of the server",
				`check on the server whether a webhook named "probe-hook" exists: another apply creates one more`,
			},
		},
		{
			// One webhook whose secret the server cannot read, and the
			// list of all of them fails.
			name: "the answer is lost, and the list fails on the secret of another webhook", workspaces: true,
			config: with(attributes{"workspace": "team-a"}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookCreateRoute, badGateway).
					on(webhookListRoute, refusedWith(t, http.StatusInternalServerError, "webhook-secret-unreadable.json"))
			},
			wantRequests: []string{createLine + probeRequest(secretMember) + " [in team-a]", webhookList + " [in team-a]"},
			wantErrors: []string{
				"The creation of the webhook was not confirmed", "MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY",
				`check on the server whether a webhook named "probe-hook" exists in the workspace "team-a": another apply creates one more`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, version: tc.version}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(webhookType, nil, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			noSecret(t, tc.config, diagnostics)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

func TestWebhookRead(t *testing.T) {
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		answer     func(t *testing.T) answer
		// wantState nil: the webhook left the state.
		wantState   attributes
		wantRequest string
		// wantErrors are errors, after which the state is what it was.
		wantErrors []string
		wantAbsent []string
	}{
		{
			name: "as it was; the version of the secret is kept", state: webhookProbe(attributes{"secret_wo_version": int64(3)}),
			answer: webhookFound, wantState: webhookProbe(attributes{"secret_wo_version": int64(3)}), wantRequest: webhookRead,
		},
		{
			name: "changed on the server", state: webhookProbe(nil),
			answer: func(t *testing.T) answer {
				return ok(strings.Replace(recorded(t, "webhook-update.json"), "Another description.", "Changed.", 1))
			},
			wantState: webhookProbe(attributes{
				"name": "probe-renamed", "url": "https://example.org/x", "events": events{"PROMPT CREATED"}, "description": "Changed.",
				"status": "DISABLED",
			}),
			wantRequest: webhookRead,
		},
		{
			name: "in the workspace of the state", workspaces: true, state: webhookProbe(attributes{"workspace": "team-a"}),
			answer: webhookFound, wantState: webhookProbe(attributes{"workspace": "team-a"}), wantRequest: webhookRead + " [in team-a]",
		},
		{name: "gone", state: webhookProbe(nil), answer: webhookNotFound, wantRequest: webhookRead},
		{
			name: "the 404 page of a proxy is not gone", state: webhookProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "missing-route.html") },
			wantState: webhookProbe(nil), wantRequest: webhookRead, wantErrors: []string{"Cannot read the webhook", "HTTP 404"},
		},
		{
			name: "refused is not gone", state: webhookProbe(nil),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantState: webhookProbe(nil), wantRequest: webhookRead,
			wantErrors: []string{"Cannot read the webhook", "lets only an administrator"}, wantAbsent: []string{"state rm"},
		},
		{
			name: "a workspace that is missing is not gone", workspaces: true, state: webhookProbe(attributes{"workspace": "team-a"}),
			answer:    func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			wantState: webhookProbe(attributes{"workspace": "team-a"}), wantRequest: webhookRead + " [in team-a]",
			wantErrors: []string{"Cannot read the webhook", "The webhook is kept in the Terraform state."},
		},
		{
			name: "a secret the server cannot decrypt is not gone", state: webhookProbe(nil),
			answer: func(t *testing.T) answer {
				return refusedWith(t, http.StatusInternalServerError, "webhook-secret-unreadable.json")
			},
			wantState: webhookProbe(nil), wantRequest: webhookRead,
			wantErrors: []string{
				"Cannot read the webhook", "HTTP 500 INTERNAL_ERROR.", "The server gives no reason.", "cannot decrypt the secret",
				"MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY",
			},
		},
		{
			name: "the read that completes an import", workspaces: true,
			state: attributes{"id": probeWebhook, "workspace": "team-a"}, answer: webhookFound,
			wantState: webhookProbe(attributes{"workspace": "team-a"}), wantRequest: webhookRead + " [in team-a]",
		},
		{
			name: "an import into a workspace that is missing", workspaces: true, state: attributes{"id": probeWebhook, "workspace": "team-a"},
			answer:      func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			wantRequest: webhookRead + " [in team-a]",
			wantErrors:  []string{"The workspace is the one the import ID names"}, wantAbsent: []string{"is kept in the Terraform state"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(webhookGetRoute, tc.answer(t))
			state, diagnostics := server.configured(nil).refresh(webhookType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			if tc.wantState != nil || len(tc.wantErrors) == 0 {
				wantState(t, state, tc.wantState)
			}
			wantRequests(t, server, tc.wantRequest)
		})
	}
}

func TestWebhookUpdate(t *testing.T) {
	const updateLine = "PATCH " + webhookRead
	const (
		active     = `"status":"ACTIVE"`
		nameMember = `"name":"probe-hook"`
		urlMember  = `"url":"https://Example.com/Hook?b=2\u0026a=1#Frag"`
	)
	secretMember := fmt.Sprintf(`"secret":%q`, probeSecret)
	found := func(t *testing.T, server *scripted) {
		server.on(webhookUpdateRoute, webhookFound(t)).on(webhookGetRoute, webhookFound(t))
	}
	versioned := func(version int64) attributes {
		return attributes{"secret_wo": probeSecret, "secret_wo_version": version}
	}
	// before is the state before an update that changes one attribute and
	// the secret.
	before := func(attribute string, value any) attributes {
		return webhookProbe(attributes{attribute: value, "secret_wo_version": int64(1)})
	}
	tests := []struct {
		name         string
		version      string
		workspaces   bool
		state        attributes
		config       attributes
		script       func(t *testing.T, server *scripted)
		wantState    attributes
		wantRequests []string
		wantErrors   []string
		wantAbsent   []string
	}{
		{
			// MLflow before 3.16.0 makes a webhook active again when an
			// update leaves the status out.
			name: "only the name changes: the status is sent with it, and no secret", version: "3.14.0",
			state:  webhookProbe(attributes{"name": "before", "status": "DISABLED", "secret_wo_version": int64(1)}),
			config: webhookConfig(attributes{"status": "DISABLED", "secret_wo": probeSecret, "secret_wo_version": int64(1)}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, webhookFound(t)).
					on(webhookGetRoute, oneWebhook(webhookBody(probeWebhook, "probe-hook", "A webhook for the probes.", "DISABLED", 1797528322058)))
			},
			wantState:    webhookProbe(attributes{"status": "DISABLED", "secret_wo_version": int64(1)}),
			wantRequests: []string{updateLine + changeRequest(`"name":"probe-hook"`, `"status":"DISABLED"`), webhookRead},
		},
		{
			// The server checks a URL whenever an update carries one, and
			// resolves its host: with it in the request, a webhook whose
			// receiver is gone could not be disabled any more.
			name: "only the status changes: nothing else is sent, and above all not the URL", state: webhookProbe(nil),
			config: webhookConfig(attributes{"status": "DISABLED"}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, webhookFound(t)).
					on(webhookGetRoute, oneWebhook(webhookBody(probeWebhook, "probe-hook", "A webhook for the probes.", "DISABLED", 1797528322058)))
			},
			wantState:    webhookProbe(attributes{"status": "DISABLED"}),
			wantRequests: []string{updateLine + changeRequest(`"status":"DISABLED"`), webhookRead},
		},
		{
			name: "everything changes: everything is sent", state: webhookProbe(attributes{
				"name": "before", "url": "https://example.org", "events": events{"PROMPT CREATED"}, "description": "Before.",
				"status": "DISABLED", "secret_wo_version": int64(1),
			}),
			config: webhookConfig(versioned(2)), script: found,
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(2)}),
			wantRequests: []string{updateLine + probeRequest(secretMember), webhookRead},
		},
		{
			name:  "every attribute of the state is the server's, and none the plan's",
			state: webhookProbe(attributes{"url": "https://example.org"}), config: webhookConfig(nil),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, webhookFound(t)).
					on(webhookGetRoute, oneWebhook(webhookBody("the-id", "as-the-server-has-it", "", "DISABLED", 7)))
			},
			wantState: webhookProbe(attributes{
				"id": "the-id", "name": "as-the-server-has-it", "description": nil, "status": "DISABLED", "creation_timestamp": int64(7),
			}),
			wantRequests: []string{updateLine + changeRequest(urlMember, active), webhookRead},
		},
		{
			name: "another version of the secret: sent", state: webhookProbe(attributes{"secret_wo_version": int64(2)}),
			config: webhookConfig(versioned(1)), script: found,
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(1)}),
			wantRequests: []string{updateLine + changeRequest(active, secretMember), webhookRead},
		},
		{
			name: "a secret for a webhook that had none, as after an import: sent", state: webhookProbe(nil),
			config: webhookConfig(versioned(1)), script: found,
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(1)}),
			wantRequests: []string{updateLine + changeRequest(active, secretMember), webhookRead},
		},
		{
			name: "the secret leaves the configuration: an empty one is sent", state: webhookProbe(attributes{"secret_wo_version": int64(1)}),
			config: webhookConfig(nil), script: found,
			wantState:    webhookProbe(nil),
			wantRequests: []string{updateLine + changeRequest(active, `"secret":""`), webhookRead},
		},
		{
			name: "the description leaves the configuration: an empty one is sent", state: webhookProbe(nil),
			config: webhookConfig(attributes{"description": nil}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, webhookFound(t)).
					on(webhookGetRoute, oneWebhook(webhookBody(probeWebhook, "probe-hook", "", "ACTIVE", 1797528322058)))
			},
			wantState:    webhookProbe(attributes{"description": nil}),
			wantRequests: []string{updateLine + changeRequest(`"description":""`, active), webhookRead},
		},
		{
			name: "in the workspace of the state", workspaces: true, state: webhookProbe(attributes{"name": "before", "workspace": "team-a"}),
			config: webhookConfig(attributes{"workspace": "team-a"}), script: found,
			wantState:    webhookProbe(attributes{"workspace": "team-a"}),
			wantRequests: []string{updateLine + changeRequest(nameMember, active) + " [in team-a]", webhookRead + " [in team-a]"},
		},
		{
			name: "gone since the plan", state: before("name", "before"), config: webhookConfig(versioned(2)),
			script:       func(t *testing.T, server *scripted) { server.on(webhookUpdateRoute, webhookNotFound(t)) },
			wantState:    before("name", "before"),
			wantRequests: []string{updateLine + changeRequest(nameMember, active, secretMember)},
			wantErrors:   []string{"Cannot change the webhook", "was removed on the server since the plan was made. Plan again"},
		},
		{
			name: "an address the server does not call", state: before("url", "https://example.org"), config: webhookConfig(versioned(2)),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, refusedWith(t, http.StatusBadRequest, "webhook-invalid-scheme.json"))
			},
			wantState:    before("url", "https://example.org"),
			wantRequests: []string{updateLine + changeRequest(urlMember, active, secretMember)},
			wantErrors:   []string{"Cannot change the webhook", "Invalid webhook URL scheme: 'ftp'."},
		},
		{
			name: "a value the database does not take: without its words", state: before("url", "https://example.org"),
			config: webhookConfig(versioned(2)),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, refusedWith(t, http.StatusBadRequest, "webhook-url-too-long-postgres.json"))
			},
			wantState:    before("url", "https://example.org"),
			wantRequests: []string{updateLine + changeRequest(urlMember, active, secretMember)},
			wantErrors:   []string{"Cannot change the webhook", "The database of the MLflow server refused to store the webhook."},
			wantAbsent:   []string{"character varying", "psycopg"},
		},
		{
			name: "an event that a newer server does not know either", version: "3.99.0", state: before("name", "probe-hook"),
			config: webhookConfig(attributes{"events": events{"NOTHING CREATED"}, "secret_wo": probeSecret, "secret_wo_version": int64(2)}),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, refusedWith(t, http.StatusInternalServerError, "webhook-unknown-event.html"))
			},
			wantState:    before("name", "probe-hook"),
			wantRequests: []string{updateLine + changeRequest(`"events":[{"entity":"NOTHING","action":"CREATED"}]`, active, secretMember)},
			wantErrors: []string{
				"Cannot change the webhook", "It is how MLflow answers an event whose entity or action it does not know.",
				"do not have the event NOTHING CREATED.",
			},
		},
		{
			// A server whose workers do not share a key.
			name: "changed, with a secret that the server cannot read back", state: before("name", "before"),
			config: webhookConfig(versioned(2)),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, webhookFound(t)).
					on(webhookGetRoute, refusedWith(t, http.StatusInternalServerError, "webhook-secret-unreadable.json"))
			},
			wantState:    before("name", "before"),
			wantRequests: []string{updateLine + changeRequest(nameMember, active, secretMember), webhookRead},
			wantErrors:   []string{"The webhook was changed and could not be read", "MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY"},
		},
		{
			// The old version stays in the state, so the secret is sent
			// again by the next apply.
			name:  "the answer is lost: the state keeps the version the server certainly has",
			state: webhookProbe(attributes{"secret_wo_version": int64(1)}), config: webhookConfig(versioned(2)),
			script:       func(_ *testing.T, server *scripted) { server.on(webhookUpdateRoute, badGateway) },
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(1)}),
			wantRequests: []string{updateLine + changeRequest(active, secretMember)},
			wantErrors:   []string{"The change of the webhook was not confirmed", "The Terraform state was not changed. Apply again"},
		},
		{
			name:  "changed and not read back: the same",
			state: webhookProbe(attributes{"secret_wo_version": int64(1)}), config: webhookConfig(versioned(2)),
			script: func(t *testing.T, server *scripted) {
				server.on(webhookUpdateRoute, webhookFound(t)).on(webhookGetRoute, badGateway)
			},
			wantState:    webhookProbe(attributes{"secret_wo_version": int64(1)}),
			wantRequests: []string{updateLine + changeRequest(active, secretMember), webhookRead},
			wantErrors:   []string{"The webhook was changed and could not be read"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, version: tc.version}
			tc.script(t, server)
			state, diagnostics := server.configured(nil).apply(webhookType, tc.state, tc.config)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			noSecret(t, tc.config, diagnostics)
			wantState(t, state, tc.wantState)
			wantRequests(t, server, tc.wantRequests...)
		})
	}
}

// A version with a secret that turns out to be null at the apply, after
// the validators saw a value that was not known: nothing is sent, because
// the state would then claim a secret the webhook does not have.
func TestWebhookSecretThatTurnsOutNull(t *testing.T) {
	for name, prior := range map[string]attributes{"create": nil, "update": webhookProbe(nil)} {
		t.Run(name, func(t *testing.T) {
			server := &scripted{t: t}
			_, diagnostics := server.configured(nil).apply(webhookType, prior, webhookConfig(attributes{"secret_wo_version": int64(1)}))
			wantDiagnostics(t, diagnostics, "The secret is missing", "secret_wo_version is set and secret_wo turned out to be null.")
			wantRequests(t, server)
		})
	}
}

// A destroy disables the webhook and gives it a name of its own, and then
// deletes it: the server keeps a deleted webhook and goes on comparing its
// name, with the webhooks of the default workspace when a workspace is
// moved there.
func TestWebhookDelete(t *testing.T) {
	const (
		tombstone  = "deleted-" + probeWebhook
		renameLine = "PATCH " + webhookRead + ` {"name":"` + tombstone + `","status":"DISABLED"}`
	)
	renamed := func(*testing.T) answer {
		return oneWebhook(webhookBody(probeWebhook, tombstone, "A webhook for the probes.", "DISABLED", 1797528322058))
	}
	lost := func(*testing.T) answer { return badGateway }
	tests := []struct {
		name       string
		workspaces bool
		state      attributes
		// renamed is the answer to the request before the delete.
		renamed func(t *testing.T) answer
		deleted func(t *testing.T) answer // nil: not sent
		read    func(t *testing.T) answer // nil: not asked for
		// in is the workspace the requests go to, when they name one.
		in           string
		wantRequests []string
		wantErrors   []string // empty: destroyed
		wantAbsent   []string
	}{
		{
			name: "renamed and disabled, then deleted", state: webhookProbe(nil), renamed: renamed, deleted: emptyAnswer,
			wantRequests: []string{renameLine, webhookDeleteLine},
		},
		{
			// The request names the status whatever the webhook had: an
			// older server sets a webhook active whose update does not.
			name: "a webhook that was disabled already", state: webhookProbe(attributes{"status": "DISABLED"}),
			renamed: renamed, deleted: emptyAnswer, wantRequests: []string{renameLine, webhookDeleteLine},
		},
		{
			name: "in the workspace of the state", workspaces: true, state: webhookProbe(attributes{"workspace": "team-a"}),
			renamed: renamed, deleted: emptyAnswer, in: "team-a", wantRequests: []string{renameLine, webhookDeleteLine},
		},
		{name: "gone already", state: webhookProbe(nil), renamed: webhookNotFound, wantRequests: []string{renameLine}},
		{
			name: "gone between the two requests", state: webhookProbe(nil), renamed: renamed, deleted: webhookNotFound,
			wantRequests: []string{renameLine, webhookDeleteLine},
		},
		{
			name: "refused", state: webhookProbe(nil),
			renamed:      func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantRequests: []string{renameLine},
			wantErrors: []string{
				"Cannot delete the webhook", "lets only an administrator",
				"That was the request before the delete, which disables the webhook and gives it a name of its own",
				"The webhook was not deleted.",
			},
			// Nothing was applied, so nothing is said of another name.
			wantAbsent: []string{tombstone},
		},
		{
			name: "a workspace that is missing", workspaces: true, state: webhookProbe(attributes{"workspace": "team-a"}),
			renamed: func(t *testing.T) answer { return refusedWith(t, http.StatusNotFound, "workspace-not-found.json") },
			in:      "team-a", wantRequests: []string{renameLine},
			wantErrors: []string{"Cannot delete the webhook", "The webhook is kept in the Terraform state."},
		},
		{
			name: "a secret the server cannot decrypt", state: webhookProbe(nil),
			renamed: func(t *testing.T) answer {
				return refusedWith(t, http.StatusInternalServerError, "webhook-secret-unreadable.json")
			},
			wantRequests: []string{renameLine},
			wantErrors:   []string{"Cannot delete the webhook", "its row has to be removed from the table `webhooks`"},
		},
		{
			// Whether the webhook has the new name nobody knows, and the
			// delete is not sent on a guess: the next destroy renames again.
			name: "the answer to the request before the delete is lost", state: webhookProbe(nil), renamed: lost,
			wantRequests: []string{renameLine},
			wantErrors: []string{
				"Cannot delete the webhook", "The webhook was not deleted.",
				"If the server applied the request all the same, the webhook is disabled now and has the name " +
					`"` + tombstone + `": the next destroy deletes it, and an apply gives it its settings back.`,
			},
		},
		{
			name: "the delete is refused: the webhook has its other name", state: webhookProbe(nil), renamed: renamed,
			deleted:      func(t *testing.T) answer { return refusedWith(t, http.StatusForbidden, "forbidden.txt") },
			wantRequests: []string{renameLine, webhookDeleteLine},
			wantErrors: []string{
				"Cannot delete the webhook", "lets only an administrator",
				`Before the delete the provider disabled the webhook and gave it the name "` + tombstone + `".`,
				"If the webhook is still there: the next destroy deletes it, and an apply gives it its settings back.",
			},
		},
		{
			name: "the answer is lost, and the webhook is gone", state: webhookProbe(nil), renamed: renamed,
			deleted: lost, read: webhookNotFound, wantRequests: []string{renameLine, webhookDeleteLine, webhookRead},
		},
		{
			name: "the answer is lost, and the webhook is there", state: webhookProbe(nil), renamed: renamed,
			deleted: lost, read: renamed, wantRequests: []string{renameLine, webhookDeleteLine, webhookRead},
			wantErrors: []string{"Cannot delete the webhook", "The webhook is still there.", "Before the delete the provider disabled"},
		},
		{
			name: "the answer is lost, and the read too", state: webhookProbe(nil), renamed: renamed,
			deleted: lost, read: lost, wantRequests: []string{renameLine, webhookDeleteLine, webhookRead},
			wantErrors: []string{"Whether the webhook is deleted is not known, because reading it failed too"},
			wantAbsent: []string{"The webhook is still there."},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			server.on(webhookUpdateRoute, tc.renamed(t))
			if tc.deleted != nil {
				server.on(webhookDeleteRoute, tc.deleted(t))
			}
			if tc.read != nil {
				server.on(webhookGetRoute, tc.read(t))
			}
			state, diagnostics := server.configured(nil).destroy(webhookType, tc.state)
			wantDiagnostics(t, diagnostics, tc.wantErrors...)
			wantAbsent(t, diagnostics, tc.wantAbsent...)
			want := tc.state
			if len(tc.wantErrors) == 0 {
				want = nil
			}
			wantState(t, state, want)
			requests := slices.Clone(tc.wantRequests)
			if tc.in != "" {
				for i := range requests {
					requests[i] += " [in " + tc.in + "]"
				}
			}
			wantRequests(t, server, requests...)
		})
	}
}

// The name a webhook is deleted under is one the server takes: at most 63
// characters, of which an id that is a UUID leaves 19.
func TestDeletedWebhookName(t *testing.T) {
	t.Parallel()
	got := deletedWebhookName(probeWebhook)
	if want := "deleted-362a60ac-5a8e-45d8-bc97-981bd4f29d21"; got != want {
		t.Errorf("deletedWebhookName(%q) = %q, want %q", probeWebhook, got, want)
	}
	if diagnostics := newProtocol(t).validateResource(webhookType, webhookConfig(attributes{"name": got})); len(diagnostics) > 0 {
		t.Errorf("the name %q is none the provider's own validation takes: %s", got, texts(diagnostics))
	}
}

func TestWebhookImport(t *testing.T) {
	none := attributes{}
	for name := range webhookProbe(nil) {
		none[name] = nil
	}
	with := func(changes attributes) attributes {
		state := maps.Clone(none)
		maps.Copy(state, changes)
		return state
	}
	tests := []struct {
		name       string
		workspaces bool
		id         string
		want       attributes
		wantErr    string
	}{
		{name: "an id", id: probeWebhook, want: with(attributes{"id": probeWebhook})},
		{
			name: "a workspace and an id", workspaces: true, id: "team-a/" + probeWebhook,
			want: with(attributes{"id": probeWebhook, "workspace": "team-a"}),
		},
		{
			name: "a workspace, on a server without them", id: "team-a/" + probeWebhook,
			wantErr: "Import the webhook by its id alone: " + probeWebhook + ".",
		},
		{name: "a name", id: "notify", wantErr: "A webhook cannot be imported by its name, because names are not unique."},
		{name: "nothing after the workspace", id: "team-a/", wantErr: "Invalid import ID"},
		{name: "more than two parts", id: "a/b/" + probeWebhook, wantErr: "Invalid import ID"},
		{name: "more than an id", id: probeWebhook + "x", wantErr: "Invalid import ID"},
		{name: "a way out of the route", id: "..", wantErr: "Invalid import ID"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces}
			state, diagnostics := server.configured(nil).importing(webhookType, tc.id)
			if tc.wantErr != "" {
				wantDiagnostics(t, diagnostics, tc.wantErr)
				return
			}
			wantDiagnostics(t, diagnostics)
			wantState(t, state, tc.want)
			wantRequests(t, server)
		})
	}
}

func TestWebhookPlan(t *testing.T) {
	const (
		descriptionPath = `AttributeName("description")`
		versionPath     = `AttributeName("secret_wo_version")`
		workspacePath   = `AttributeName("workspace")`
		lostSecret      = "The new webhook will have no secret"
		openReplacement = "The apply may need another plan"
	)
	hasSecret := attributes{"secret_wo_version": int64(1)}
	tests := []struct {
		name       string
		version    string
		workspaces bool
		provider   string
		state      attributes
		config     attributes
		// want are the planned values the case is about.
		want         attributes
		wantReplaces []string
		wantRequests []string
		wantWarnings []string
		wantError    string
		wantAbsent   string
	}{
		{
			name: "created: active unless the configuration says otherwise", config: webhookConfig(nil),
			want: attributes{"status": "ACTIVE", "id": unknown{}, "creation_timestamp": unknown{}, "workspace": unknown{}},
		},
		{
			name: "created with a secret: the plan has its version and not the secret", config: webhookConfig(attributes{"secret_wo": probeSecret, "secret_wo_version": int64(4)}),
			want: attributes{"secret_wo": nil, "secret_wo_version": int64(4)},
		},
		{name: "the events in another order: nothing to do", state: webhookProbe(nil), config: webhookConfig(nil), want: webhookProbe(nil)},
		{
			name:   "another secret under the same version: nothing to do",
			state:  webhookProbe(hasSecret),
			config: webhookConfig(attributes{"secret_wo": "another secret", "secret_wo_version": int64(1)}), want: webhookProbe(hasSecret),
		},
		{
			name: "everything that can change changes in place", version: "3.14.0", state: webhookProbe(hasSecret),
			config: attributes{
				"name": "other", "url": "https://example.org", "events": events{"PROMPT CREATED"}, "description": "Other.",
				"status": "DISABLED", "secret_wo": probeSecret, "secret_wo_version": int64(2),
			},
			want: webhookProbe(attributes{
				"name": "other", "url": "https://example.org", "events": events{"PROMPT CREATED"}, "description": "Other.",
				"status": "DISABLED", "secret_wo_version": int64(2),
			}),
		},
		{
			name: "the status leaves the configuration: the default comes back", state: webhookProbe(attributes{"status": "DISABLED"}),
			config: webhookConfig(nil), want: webhookProbe(nil),
		},
		{
			name: "no description any more, where the server can remove one", version: "3.16.0", state: webhookProbe(nil),
			config: webhookConfig(attributes{"description": nil}), want: webhookProbe(attributes{"description": nil}),
		},
		{
			name: "no description any more, where the server cannot: a replacement", version: "3.15.2", state: webhookProbe(hasSecret),
			config:       webhookConfig(attributes{"description": nil, "secret_wo": probeSecret, "secret_wo_version": int64(1)}),
			wantReplaces: []string{descriptionPath},
		},
		{
			// As after an import: nobody can tell whether there is a
			// secret, and the new webhook would have none.
			name: "a replacement of a webhook that may have a secret the state does not know", version: "3.15.2",
			state: webhookProbe(nil), config: webhookConfig(attributes{"description": nil}), wantReplaces: []string{descriptionPath},
			wantWarnings: []string{lostSecret, `"probe-hook" (` + probeWebhook + ")", "set secret_wo and secret_wo_version"},
		},
		{
			name: "such a replacement with a secret in the configuration", version: "3.15.2", state: webhookProbe(nil),
			config:       webhookConfig(attributes{"description": nil, "secret_wo": probeSecret, "secret_wo_version": int64(1)}),
			wantReplaces: []string{descriptionPath},
		},
		{
			name: "no secret any more, where the server can remove one", version: "3.16.0", state: webhookProbe(hasSecret),
			config: webhookConfig(nil), want: webhookProbe(nil),
		},
		{
			name: "no secret any more, where the server cannot: a replacement", version: "3.15.2", state: webhookProbe(hasSecret),
			config: webhookConfig(nil), wantReplaces: []string{versionPath},
		},
		{
			name: "a description that may turn out to be none: no replacement, and a warning", version: "3.14.0", state: webhookProbe(nil),
			config: webhookConfig(attributes{"description": unknown{}}), want: attributes{"description": unknown{}, "id": probeWebhook},
			// The sentence is shared with the gateway secret, which gives it
			// another noun and another release.
			wantWarnings: []string{
				openReplacement, "The value of description is known only during the apply.",
				"the webhook has to be replaced, because a server older than MLflow 3.16.0 cannot remove it",
				"and leaves the webhook as it is.", "-replace",
			},
		},
		{
			name: "a secret that may turn out to be none: the same", version: "3.14.0", state: webhookProbe(hasSecret),
			config:       webhookConfig(attributes{"secret_wo": unknown{}, "secret_wo_version": unknown{}}),
			want:         attributes{"secret_wo_version": unknown{}, "id": probeWebhook},
			wantWarnings: []string{openReplacement, "The value of secret_wo_version is known only during the apply."},
		},
		{
			name: "such a description, where the server can remove one", version: "3.16.0", state: webhookProbe(nil),
			config: webhookConfig(attributes{"description": unknown{}}), want: attributes{"description": unknown{}, "id": probeWebhook},
		},
		{
			name: "such a description for a webhook that has none", version: "3.14.0", state: webhookProbe(attributes{"description": nil}),
			config: webhookConfig(attributes{"description": unknown{}}), want: attributes{"description": unknown{}, "id": probeWebhook},
		},
		{
			name: "such a description for a webhook that is replaced anyway", version: "3.14.0", workspaces: true,
			state:        webhookProbe(attributes{"workspace": "team-a", "secret_wo_version": int64(1)}),
			config:       webhookConfig(attributes{"description": unknown{}, "workspace": "team-b", "secret_wo": probeSecret, "secret_wo_version": int64(1)}),
			wantReplaces: []string{workspacePath},
		},
		{
			name: "another workspace: a replacement", workspaces: true, state: webhookProbe(attributes{"workspace": "team-a"}),
			config: webhookConfig(attributes{"workspace": "team-b"}), wantReplaces: []string{workspacePath},
			wantWarnings: []string{lostSecret},
		},
		{
			name: "the provider was pointed at another workspace: a replacement", workspaces: true, provider: "team-b",
			state: webhookProbe(attributes{"workspace": "team-a"}), config: webhookConfig(nil),
			wantReplaces: []string{workspacePath}, wantRequests: []string{"/version [in team-b]"},
			wantWarnings: []string{lostSecret},
		},
		{
			name: "a pair that no release up to this one has", version: "3.17.0",
			config:     webhookConfig(attributes{"events": events{"PROMPT CREATED", "REGISTERED_MODEL UPDATED"}}),
			wantError:  "MLflow 3.17.0, which the server runs, does not have the event REGISTERED_MODEL UPDATED. It has: REGISTERED_MODEL CREATED,",
			wantAbsent: "the event PROMPT CREATED",
		},
		{
			name: "a pair that a newer release may have: the server decides", version: "3.18.2",
			config: webhookConfig(attributes{"events": events{"REGISTERED_MODEL UPDATED"}}), want: attributes{"events": events{"REGISTERED_MODEL UPDATED"}},
		},
		{
			// GET /version answered with something that is no release.
			name: "a server that does not tell its release: it decides", version: "unknown",
			config: webhookConfig(attributes{"events": events{"REGISTERED_MODEL UPDATED"}}), want: attributes{"events": events{"REGISTERED_MODEL UPDATED"}},
		},
		{
			name:   "an event whose action is not known yet",
			config: webhookConfig(attributes{"events": events{"REGISTERED_MODEL ?"}}), want: attributes{"events": events{"?"}},
		},
		{
			name: "a workspace on a server without them", config: webhookConfig(attributes{"workspace": "team-a"}),
			wantError: "runs without workspaces",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := &scripted{t: t, workspaces: tc.workspaces, version: tc.version}
			var settings map[string]any
			if tc.provider != "" {
				settings = map[string]any{"workspace": tc.provider}
			}
			plan, diagnostics := server.configured(settings).plan(webhookType, tc.state, tc.config)
			wantRequests(t, server, tc.wantRequests...)
			if tc.wantError != "" {
				wantDiagnostics(t, diagnostics, tc.wantError)
				if tc.wantAbsent != "" {
					wantAbsent(t, diagnostics, tc.wantAbsent)
				}
				return
			}
			wantDiagnostics(t, diagnostics, tc.wantWarnings...)
			if hasError(diagnostics) {
				t.Fatalf("the plan fails: %s", texts(diagnostics))
			}
			for name, want := range tc.want {
				if got := plan.state[name]; fmt.Sprintf("%#v", got) != fmt.Sprintf("%#v", want) {
					t.Errorf("planned %s = %#v, want %#v", name, got, want)
				}
			}
			if !slices.Equal(plan.replaces, tc.wantReplaces) {
				t.Errorf("the plan replaces because of %v, want %v", plan.replaces, tc.wantReplaces)
			}
		})
	}
}

// Every operation asks first what the server is and who the provider is to
// it, and stops there when that cannot work.
func TestWebhookStopsAtAServerItCannotUse(t *testing.T) {
	operations := map[string]func(mlflow *protocol) []*tfprotov6.Diagnostic{
		"plan": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.plan(webhookType, nil, webhookConfig(nil))
			return diagnostics
		},
		"read": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.refresh(webhookType, webhookProbe(nil))
			return diagnostics
		},
		"destroy": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.destroy(webhookType, webhookProbe(nil))
			return diagnostics
		},
		"import with a workspace": func(mlflow *protocol) []*tfprotov6.Diagnostic {
			_, diagnostics := mlflow.importing(webhookType, "team-a/"+probeWebhook)
			return diagnostics
		},
	}
	for name, operation := range operations {
		t.Run(name+", a server that is too old", func(t *testing.T) {
			server := &scripted{t: t, version: "3.13.0"}
			wantDiagnostics(t, operation(server.configured(nil)), "runs MLflow 3.13.0, which is older than 3.14.0")
			wantRequests(t, server)
		})
		t.Run(name+", a server on a file store", func(t *testing.T) {
			server := &scripted{t: t, storeType: "FileStore"}
			wantDiagnostics(t, operation(server.configured(nil)), "Webhooks: a database as the backend store is needed")
			wantRequests(t, server)
		})
		t.Run(name+", a user who is not an administrator", func(t *testing.T) {
			server := &scripted{t: t, auth: true, nonAdmin: true}
			wantDiagnostics(t, operation(server.configured(nil)), "The MLflow server does not support this", webhookNeedsAnAdmin)
			wantRequests(t, server)
		})
	}
}
