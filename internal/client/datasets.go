package client

import (
	"context"
	"fmt"
	"net/http"
)

// SearchEvaluationDatasets returns the names of the evaluation datasets of
// the client's workspace. The provider manages none. A workspace keeps
// them, and they count when it is deleted, so the provider asks for them
// before it deletes one.
func (c *Client) SearchEvaluationDatasets(ctx context.Context) ([]string, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]string, string, error) {
		body := map[string]any{fieldMaxResults: searchPageSize}
		if pageToken != "" {
			body[fieldPageToken] = pageToken
		}
		// Without a dataset the answer is an empty object.
		var page struct {
			Datasets []struct {
				Name string `json:"name"`
			} `json:"datasets"`
			NextPageToken string `json:"next_page_token"`
		}
		err := c.call(ctx, request{
			method: http.MethodPost, path: api3 + "/datasets/search", body: body, reads: true,
		}, &page)
		names := make([]string, len(page.Datasets))
		for i, dataset := range page.Datasets {
			names[i] = dataset.Name
		}
		return names, page.NextPageToken, err
	})
}

// CreateEvaluationDataset creates an evaluation dataset without a record
// in the client's workspace. It is for the tests, which put into a
// workspace what the provider does not manage.
func (c *Client) CreateEvaluationDataset(ctx context.Context, name string) error {
	r := request{method: http.MethodPost, path: api3 + "/datasets/create", body: map[string]string{fieldName: name}}
	var created struct {
		Dataset struct {
			Name string `json:"name"`
		} `json:"dataset"`
	}
	if err := c.call(ctx, r, &created); err != nil {
		return err
	}
	if created.Dataset.Name != name {
		return unexpected(r, fmt.Errorf(`the answer has no "dataset" named %q`, name))
	}
	return nil
}
