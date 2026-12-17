package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
)

// The status of a webhook, spelt as the server does. It stores any other
// value as active, without a word.
const (
	WebhookActive   = "ACTIVE"
	WebhookDisabled = "DISABLED"
)

// WebhookEvent is something that happens on the server and that a webhook
// is called for, in the names of the API: the entity REGISTERED_MODEL and
// the action CREATED, for example.
type WebhookEvent struct {
	Entity string `json:"entity"`
	Action string `json:"action"`
}

// WebhookSettings is everything about a webhook that can be set, except
// for its secret. A create sends it as a whole, an update only what changes:
// see WebhookChange.
type WebhookSettings struct {
	// Name does not identify a webhook. Any number of them may share it.
	Name string `json:"name"`
	// URL is stored by the server byte for byte.
	URL string `json:"url"`
	// Events holds each event once. The server returns them in an order of
	// its own.
	Events []WebhookEvent `json:"events"`
	// Description is empty for a webhook without one.
	Description string `json:"description"`
	Status      string `json:"status"`
}

// Webhook is a webhook as the server returns it. No answer of the server
// says whether the webhook has a secret, or what it is.
type Webhook struct {
	// ID is a UUID. It is all that identifies a webhook.
	ID string `json:"webhook_id"`
	WebhookSettings
	// CreationTimestamp is in milliseconds since the epoch.
	CreationTimestamp Int64 `json:"creation_timestamp"`
}

// webhookAnswer is the body of the calls that return a webhook.
type webhookAnswer struct {
	Webhook *Webhook `json:"webhook"`
}

// webhook checks that the answer holds a webhook. A body that is JSON and
// is not this would otherwise read as a webhook without an id.
func (a webhookAnswer) webhook(r request) (Webhook, error) {
	if a.Webhook == nil || a.Webhook.ID == "" {
		return Webhook{}, unexpected(r, errors.New(`the answer has no "webhook" with an id`))
	}
	return *a.Webhook, nil
}

const webhooksPath = api2 + "/webhooks"

func webhookPath(id string) string {
	return webhooksPath + "/" + url.PathEscape(id)
}

// CreateWebhook creates a webhook and returns it as the server answered.
// An empty secret is none.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the webhook may exist, and nothing tells it for certain from
// another one with the same settings: names are not unique, and the id is
// in the answer that was lost. ListWebhooks finds the ones it could be.
func (c *Client) CreateWebhook(ctx context.Context, settings WebhookSettings, secret string) (Webhook, error) {
	body := struct {
		WebhookSettings
		Secret string `json:"secret,omitempty"`
	}{settings, secret}
	r := request{method: http.MethodPost, path: webhooksPath, body: body}
	var out webhookAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return Webhook{}, err
	}
	return out.webhook(r)
}

// GetWebhook reads a webhook by its id, in the client's workspace. One that
// does not exist, or exists in another workspace, is answered with an error
// that IsNotFound recognises.
func (c *Client) GetWebhook(ctx context.Context, id string) (Webhook, error) {
	r := request{method: http.MethodGet, path: webhookPath(id)}
	var out webhookAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return Webhook{}, err
	}
	return out.webhook(r)
}

// WebhookChange is what an update sets. A field that is nil is left out of
// the request, and the server keeps what it has.
//
// What does not change has to be left out. The server checks a URL whenever
// an update carries one, and by default resolves its host: with the URL in
// it, every update of a webhook whose receiver is gone would be refused,
// the one that disables it included.
type WebhookChange struct {
	Name   *string        `json:"name,omitempty"`
	URL    *string        `json:"url,omitempty"`
	Events []WebhookEvent `json:"events,omitempty"`
	// Description removes the description when it is empty. That works from
	// MLflow 3.16.0 on: an older server answers with a success and keeps
	// the one it has.
	Description *string `json:"description,omitempty"`
	// Status is in every request, also when it stays as it is: before
	// MLflow 3.16.0 an update that does not name it makes the webhook
	// active again.
	Status string `json:"status"`
	// Secret removes the secret when it is empty, on the releases that can
	// remove a description.
	Secret *string `json:"secret,omitempty"`
}

// UpdateWebhook changes a webhook.
func (c *Client) UpdateWebhook(ctx context.Context, id string, change WebhookChange) error {
	return c.call(ctx, request{method: http.MethodPatch, path: webhookPath(id), body: change, idempotent: true}, nil)
}

// DeleteWebhook removes a webhook for good. One that is not there is
// answered with an error that IsNotFound recognises.
func (c *Client) DeleteWebhook(ctx context.Context, id string) error {
	return c.call(ctx, request{method: http.MethodDelete, path: webhookPath(id), idempotent: true}, nil)
}

// webhooksPerPage is the most webhooks the server puts on one page.
const webhooksPerPage = "1000"

// ListWebhooks returns every webhook of the client's workspace, the newest
// first.
func (c *Client) ListWebhooks(ctx context.Context) ([]Webhook, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]Webhook, string, error) {
		query := url.Values{"max_results": {webhooksPerPage}}
		if pageToken != "" {
			query.Set("page_token", pageToken)
		}
		// Without a webhook the answer is an empty object.
		var page struct {
			Webhooks      []Webhook `json:"webhooks"`
			NextPageToken string    `json:"next_page_token"`
		}
		err := c.call(ctx, request{method: http.MethodGet, path: webhooksPath, query: query}, &page)
		return page.Webhooks, page.NextPageToken, err
	})
}

// WebhookDelivery is how a delivery went that the server was asked for.
type WebhookDelivery struct {
	// Success says that the receiver answered with a status of a success.
	Success bool `json:"success"`
	// ResponseStatus is the status the receiver answered with, zero when no
	// answer arrived.
	ResponseStatus int `json:"response_status"`
	// ErrorMessage says why no answer arrived.
	ErrorMessage string `json:"error_message"`
}

// DeliverTestEvent makes the server call a webhook at once, with an example
// of one of its events and signed with its secret, also when the webhook is
// disabled. The provider has no use for it; its tests do, because a
// delivery is the only thing that shows which secret a webhook has. A
// receiver that does not answer keeps the server busy for seconds.
func (c *Client) DeliverTestEvent(ctx context.Context, id string) (WebhookDelivery, error) {
	r := request{method: http.MethodPost, path: webhookPath(id) + "/test", body: struct{}{}}
	var out struct {
		Result *WebhookDelivery `json:"result"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return WebhookDelivery{}, err
	}
	if out.Result == nil {
		return WebhookDelivery{}, unexpected(r, errors.New(`the answer has no "result"`))
	}
	return *out.Result, nil
}
