package client

import (
	"context"
	"net/http"
)

// ListGatewayGuardrails returns the names of the guardrails of the client's
// workspace. The provider manages none. A workspace keeps them, and they
// count when it is deleted, so the provider asks for them before it deletes
// one.
func (c *Client) ListGatewayGuardrails(ctx context.Context) ([]string, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]string, string, error) {
		// Without a guardrail the answer is an empty object.
		var page struct {
			Guardrails []struct {
				Name string `json:"name"`
			} `json:"guardrails"`
			NextPageToken string `json:"next_page_token"`
		}
		err := c.call(ctx, request{
			method: http.MethodGet, path: api3 + "/gateway/guardrails/list", query: pageOf(pageToken),
		}, &page)
		names := make([]string, len(page.Guardrails))
		for i, guardrail := range page.Guardrails {
			names[i] = guardrail.Name
		}
		return names, page.NextPageToken, err
	})
}
