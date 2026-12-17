package client

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

const (
	webhooksRoute = " /api/2.0/mlflow/webhooks"
	probeWebhook  = "362a60ac-5a8e-45d8-bc97-981bd4f29d21"
)

// probeSettings are the settings webhook-create.json was recorded with.
func probeSettings() WebhookSettings {
	return WebhookSettings{
		Name: "probe-hook", URL: "https://Example.com/Hook?b=2&a=1#Frag", Description: "A webhook for the probes.",
		Events: []WebhookEvent{{"MODEL_VERSION_TAG", "SET"}, {"REGISTERED_MODEL", "CREATED"}}, Status: WebhookActive,
	}
}

// probeSettingsJSON is how the settings travel: Go writes the ampersand of
// the URL as an escape, which is the same text to every reader of JSON.
const probeSettingsJSON = `"name":"probe-hook","url":"https://Example.com/Hook?b=2\u0026a=1#Frag",` +
	`"events":[{"entity":"MODEL_VERSION_TAG","action":"SET"},{"entity":"REGISTERED_MODEL","action":"CREATED"}],` +
	`"description":"A webhook for the probes.","status":"ACTIVE"`

func webhookCalls(t *testing.T) []apiCall {
	t.Helper()
	one := webhooksRoute + "/" + probeWebhook
	updated := testdata(t, "webhook-update.json")
	update := func(change WebhookChange) func(context.Context, *Client) error {
		return func(ctx context.Context, c *Client) error {
			return c.UpdateWebhook(ctx, probeWebhook, change)
		}
	}
	all := probeSettings()
	return []apiCall{
		{
			name: "CreateWebhook", route: "POST" + webhooksRoute,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateWebhook(ctx, probeSettings(), "s3cret")
				return err
			},
			wantBody: "{" + probeSettingsJSON + `,"secret":"s3cret"}`, success: testdata(t, "webhook-create.json"),
		},
		{
			name: "CreateWebhook without a secret", route: "POST" + webhooksRoute,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateWebhook(ctx, probeSettings(), "")
				return err
			},
			wantBody: "{" + probeSettingsJSON + "}", success: testdata(t, "webhook-create.json"),
		},
		{
			name: "GetWebhook", route: "GET" + one,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.GetWebhook(ctx, probeWebhook)
				return err
			},
			success: testdata(t, "webhook-create.json"), repeated: true,
		},
		{
			// Nothing but the status: above all not the URL, which the
			// server would check again.
			name: "UpdateWebhook to another status", route: "PATCH" + one, invoke: update(WebhookChange{Status: WebhookDisabled}),
			wantBody: `{"status":"DISABLED"}`, success: updated, repeated: true,
		},
		{
			name: "UpdateWebhook with everything", route: "PATCH" + one,
			invoke: update(WebhookChange{
				Name: &all.Name, URL: &all.URL, Events: all.Events, Description: &all.Description, Status: all.Status,
				Secret: new("s3cret"),
			}),
			wantBody: "{" + probeSettingsJSON + `,"secret":"s3cret"}`, success: updated, repeated: true,
		},
		{
			// What removes a description and a secret is an empty one, and
			// that has to be in the request.
			name: "UpdateWebhook to no description and no secret", route: "PATCH" + one,
			invoke:   update(WebhookChange{Description: new(""), Status: WebhookActive, Secret: new("")}),
			wantBody: `{"description":"","status":"ACTIVE","secret":""}`,
			success:  updated, repeated: true,
		},
		{
			name: "DeleteWebhook", route: "DELETE" + one,
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteWebhook(ctx, probeWebhook)
			},
			success: testdata(t, "empty.json"), repeated: true,
		},
		{
			name: "ListWebhooks", route: "GET" + webhooksRoute,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ListWebhooks(ctx)
				return err
			},
			wantQuery: "max_results=1000", success: testdata(t, "webhook-list-last.json"), repeated: true,
		},
		{
			name: "DeliverTestEvent", route: "POST" + one + "/test",
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.DeliverTestEvent(ctx, probeWebhook)
				return err
			},
			// Without a body of JSON the server refuses the request.
			wantBody: "{}", success: testdata(t, "webhook-test.json"),
		},
	}
}

func TestWebhookRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, webhookCalls(t))
}

func TestWebhookFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, webhookCalls(t))
}

// What the calls that return a webhook make of an answer. They read the
// same body, so one table serves the create and the read.
func TestWebhookAnswers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		answer  reply
		want    Webhook
		wantErr string // empty: success
		is      func(error) bool
		// lost says that the answer does not tell what became of a write.
		lost bool
	}{
		{
			name:   "every field",
			answer: reply{status: 200, body: testdata(t, "webhook-create.json")},
			want:   Webhook{ID: probeWebhook, WebhookSettings: probeSettings(), CreationTimestamp: 1797528322058},
		},
		{
			name:   "without a description",
			answer: reply{status: 200, body: testdata(t, "webhook-get-minimal.json")},
			want: Webhook{
				ID: "5e7168e2-8bd4-4f04-a635-513eb02bd4d3", CreationTimestamp: 1797528322122,
				WebhookSettings: WebhookSettings{
					Name: "probe-plain", URL: "https://example.com/hook",
					Events: []WebhookEvent{{"REGISTERED_MODEL", "CREATED"}}, Status: WebhookActive,
				},
			},
		},
		{
			name:    "the webhook does not exist",
			answer:  reply{status: 404, body: testdata(t, "webhook-not-found.json")},
			wantErr: "HTTP 404 RESOURCE_DOES_NOT_EXIST: Webhook with ID 00000000-0000-4000-8000-000000000000 not found.",
			is:      IsNotFound,
		},
		{
			name:    "a scheme the server does not call",
			answer:  reply{status: 400, body: testdata(t, "webhook-invalid-scheme.json")},
			wantErr: "HTTP 400 INVALID_PARAMETER_VALUE: Invalid webhook URL scheme: 'ftp'. Allowed schemes are: http, https.",
			is:      IsInvalidParameter,
		},
		{
			name:   "an action the entity does not have",
			answer: reply{status: 400, body: testdata(t, "webhook-invalid-event.json")},
			wantErr: "HTTP 400 INVALID_PARAMETER_VALUE: Invalid action 'updated' for entity 'registered_model'. " +
				"Valid actions are: ['created']",
			is: IsInvalidParameter,
		},
		{
			name:    "a name of an event the server does not know",
			answer:  reply{status: 500, body: testdata(t, "webhook-unknown-event.html")},
			wantErr: `HTTP 500, and the body is not an MLflow error: an HTML page titled "500 Internal Server Error"`,
			is:      IsCrash,
		},
		{
			name:    "a secret the server cannot decrypt",
			answer:  reply{status: 500, body: testdata(t, "webhook-secret-unreadable.json")},
			wantErr: "HTTP 500 INTERNAL_ERROR",
			is:      IsUnexplained,
		},
		{
			name:    "a URL longer than its column, on PostgreSQL",
			answer:  reply{status: 400, body: testdata(t, "webhook-url-too-long-postgres.json")},
			wantErr: "HTTP 400 BAD_REQUEST",
			is:      IsBadRequest,
		},
		{
			name:    "an answer without a webhook",
			answer:  reply{status: 200, body: "{}"},
			wantErr: `the answer has no "webhook" with an id`, lost: true,
		},
		{
			// It must not reach a state as a webhook with an empty id.
			name:    "a webhook without an id",
			answer:  reply{status: 200, body: `{"webhook": {"name": "x"}}`},
			wantErr: `the answer has no "webhook" with an id`, lost: true,
		},
		{
			name:    "an answer that is not JSON",
			answer:  reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantErr: "the answer is not the JSON MLflow sends", lost: true,
		},
	}
	calls := map[string]func(ctx context.Context, c *Client) (Webhook, error){
		"POST" + webhooksRoute: func(ctx context.Context, c *Client) (Webhook, error) {
			return c.CreateWebhook(ctx, probeSettings(), "s3cret")
		},
		"GET" + webhooksRoute + "/" + probeWebhook: func(ctx context.Context, c *Client) (Webhook, error) {
			return c.GetWebhook(ctx, probeWebhook)
		},
	}
	for _, tc := range tests {
		for route, call := range calls {
			t.Run(tc.name+": "+strings.Fields(route)[0], func(t *testing.T) {
				t.Parallel()
				routes := plainServer(t)
				routes[route] = tc.answer
				c, _ := newTestClient(t, newFake(t, routes).URL)

				got, err := call(t.Context(), c)
				if tc.wantErr == "" {
					if err != nil || !reflect.DeepEqual(got, tc.want) {
						t.Errorf("the call = %+v, %v\nwant %+v", got, err, tc.want)
					}
					return
				}
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("the call = %+v, %v; want an error with %q", got, err, tc.wantErr)
				}
				if tc.is != nil && !tc.is(err) {
					t.Errorf("%v is not of the class the caller looks for", err)
				}
				if ambiguous := IsAmbiguousWrite(err); ambiguous != (tc.lost && strings.HasPrefix(route, "POST")) {
					t.Errorf("IsAmbiguousWrite(%v) = %t", err, ambiguous)
				}
				if got.ID != "" {
					t.Errorf("the call returns the webhook %q with an error", got.ID)
				}
				for _, secret := range []string{"[SQL", "s3cret"} {
					if strings.Contains(err.Error(), secret) {
						t.Errorf("the error holds %q: %v", secret, err)
					}
				}
			})
		}
	}
}

// The error page and the error without a reason are classes of their own:
// neither takes in the other, nor any other answer with the status 500.
func TestServerErrorsWithoutAReason(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		answer          reply
		wantCrash       bool
		wantUnexplained bool
	}{
		{name: "the error page", answer: reply{status: 500, body: testdata(t, "webhook-unknown-event.html")}, wantCrash: true},
		{
			name:   "an internal error without a message",
			answer: reply{status: 500, body: testdata(t, "webhook-secret-unreadable.json")}, wantUnexplained: true,
		},
		{
			name:   "an internal error with a message",
			answer: reply{status: 500, body: `{"error_code": "INTERNAL_ERROR", "message": "disk full"}`},
		},
		{name: "an invalid state", answer: reply{status: 500, body: testdata(t, "invalid-state.json")}},
		{name: "a page with another status", answer: reply{status: 404, body: testdata(t, "missing-route.html")}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes["GET"+webhooksRoute+"/"+probeWebhook] = tc.answer
			c, _ := newTestClient(t, newFake(t, routes).URL)
			_, err := c.GetWebhook(t.Context(), probeWebhook)
			if got := IsCrash(err); got != tc.wantCrash {
				t.Errorf("IsCrash(%v) = %t, want %t", err, got, tc.wantCrash)
			}
			if got := IsUnexplained(err); got != tc.wantUnexplained {
				t.Errorf("IsUnexplained(%v) = %t, want %t", err, got, tc.wantUnexplained)
			}
		})
	}
}

// Every page is read, by the token of the page before.
func TestListWebhooks(t *testing.T) {
	t.Parallel()
	const second = "eyJvZmZzZXQiOiAxfQ=="
	newServer := func(answers map[string]reply) *fake {
		known := plainServer(t)
		return newFakeFunc(t, func(r *http.Request) reply {
			if answer, ok := known[r.Method+" "+r.URL.Path]; ok {
				return answer
			}
			if r.URL.Path != strings.TrimSpace(webhooksRoute) {
				return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
			}
			return answers[r.URL.Query().Get("page_token")]
		})
	}
	t.Run("two pages", func(t *testing.T) {
		t.Parallel()
		server := newServer(map[string]reply{
			"":     {status: 200, body: testdata(t, "webhook-list.json")},
			second: {status: 200, body: testdata(t, "webhook-list-last.json")},
		})
		c, _ := newTestClient(t, server.URL)
		got, err := c.ListWebhooks(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		names := make([]string, len(got))
		for i, webhook := range got {
			names[i] = webhook.Name
		}
		if want := []string{"probe-plain", "probe-renamed"}; !reflect.DeepEqual(names, want) {
			t.Errorf("ListWebhooks() returns %v, want %v", names, want)
		}
	})
	t.Run("no webhook", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t, newServer(map[string]reply{"": {status: 200, body: testdata(t, "empty.json")}}).URL)
		if got, err := c.ListWebhooks(t.Context()); err != nil || len(got) != 0 {
			t.Errorf("ListWebhooks() = %v, %v; want none", got, err)
		}
	})
	t.Run("the second page fails", func(t *testing.T) {
		t.Parallel()
		c, _ := newTestClient(t, newServer(map[string]reply{
			"":     {status: 200, body: testdata(t, "webhook-list.json")},
			second: {status: 403, body: testdata(t, "forbidden.txt")},
		}).URL)
		if got, err := c.ListWebhooks(t.Context()); !IsPermissionDenied(err) || got != nil {
			t.Errorf("ListWebhooks() = %v, %v; want the refusal and no part of the list", got, err)
		}
	})
}

func TestDeliverTestEvent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body string
		want       WebhookDelivery
		wantReason string
		wantErr    string
	}{
		{name: "delivered", body: testdata(t, "webhook-test.json"), want: WebhookDelivery{Success: true, ResponseStatus: 200}},
		{name: "not delivered", body: testdata(t, "webhook-test-failed.json"), wantReason: "Connection refused"},
		{name: "no result", body: "{}", wantErr: `the answer has no "result"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes["POST"+webhooksRoute+"/"+probeWebhook+"/test"] = reply{status: 200, body: tc.body}
			c, _ := newTestClient(t, newFake(t, routes).URL)
			got, err := c.DeliverTestEvent(t.Context(), probeWebhook)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("DeliverTestEvent() = %+v, %v; want an error with %q", got, err, tc.wantErr)
				}
				return
			}
			if !strings.Contains(got.ErrorMessage, tc.wantReason) {
				t.Errorf("ErrorMessage = %q, want it to say %q", got.ErrorMessage, tc.wantReason)
			}
			if tc.wantReason != "" {
				got.ErrorMessage = ""
			}
			if err != nil || got != tc.want {
				t.Errorf("DeliverTestEvent() = %+v, %v; want %+v", got, err, tc.want)
			}
		})
	}
}
