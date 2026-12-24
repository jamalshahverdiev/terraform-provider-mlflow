package client

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

const datasetsSearch = "POST /api/3.0/mlflow/datasets/search"

func datasetCalls(t *testing.T) []apiCall {
	t.Helper()
	return []apiCall{
		{
			// A search that is a POST and changes nothing.
			name: "SearchEvaluationDatasets", route: datasetsSearch,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.SearchEvaluationDatasets(ctx)
				return err
			},
			wantBody: `{"max_results":1000}`, success: testdata(t, "datasets-search.json"), repeated: true, reads: true,
		},
	}
}

func TestDatasetRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, datasetCalls(t))
}

func TestDatasetFailures(t *testing.T) {
	t.Parallel()
	checkFailures(t, datasetCalls(t))
}

// searchPages answers a search that is a POST from a table of pages, by
// the page token of the request.
func searchPages(t *testing.T, route string, pages map[string]reply) *fake {
	t.Helper()
	known := plainServer(t)
	return newFakeFunc(t, func(r *http.Request) reply {
		if answer, ok := known[r.Method+" "+r.URL.Path]; ok {
			return answer
		}
		if r.Method+" "+r.URL.Path != route {
			return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
		}
		var asked struct {
			PageToken string `json:"page_token"`
		}
		if r.Method == http.MethodGet {
			asked.PageToken = r.URL.Query().Get("page_token")
		} else if err := json.NewDecoder(r.Body).Decode(&asked); err != nil {
			t.Errorf("the body of the search is no JSON: %v", err)
		}
		return pages[asked.PageToken]
	})
}

func TestSearchEvaluationDatasets(t *testing.T) {
	t.Parallel()
	t.Run("one dataset", func(t *testing.T) {
		t.Parallel()
		server := searchPages(t, datasetsSearch, map[string]reply{"": {status: 200, body: testdata(t, "datasets-search.json")}})
		c, _ := newTestClient(t, server.URL)
		got, err := c.SearchEvaluationDatasets(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"probe-dataset"}; !reflect.DeepEqual(got, want) {
			t.Errorf("SearchEvaluationDatasets() = %v, want %v", got, want)
		}
	})
	// As a real server cut the list of two datasets into pages of one.
	const second = "eyJvZmZzZXQiOiAxfQ=="
	t.Run("two pages", func(t *testing.T) {
		t.Parallel()
		server := searchPages(t, datasetsSearch, map[string]reply{
			"":     {status: 200, body: testdata(t, "datasets-search-first.json")},
			second: {status: 200, body: testdata(t, "datasets-search-last.json")},
		})
		c, _ := newTestClient(t, server.URL)
		got, err := c.SearchEvaluationDatasets(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{"probe-second", "probe-dataset"}; !reflect.DeepEqual(got, want) {
			t.Errorf("SearchEvaluationDatasets() = %v, want %v", got, want)
		}
	})
	t.Run("the second page fails", func(t *testing.T) {
		t.Parallel()
		server := searchPages(t, datasetsSearch, map[string]reply{
			"":     {status: 200, body: testdata(t, "datasets-search-first.json")},
			second: {status: 403, body: testdata(t, "forbidden.txt")},
		})
		c, _ := newTestClient(t, server.URL)
		if got, err := c.SearchEvaluationDatasets(t.Context()); !IsPermissionDenied(err) {
			t.Errorf("SearchEvaluationDatasets() = %v, %v; want the refusal of the second page", got, err)
		}
	})
	t.Run("no dataset", func(t *testing.T) {
		t.Parallel()
		server := searchPages(t, datasetsSearch, map[string]reply{"": {status: 200, body: testdata(t, "empty.json")}})
		c, _ := newTestClient(t, server.URL)
		if got, err := c.SearchEvaluationDatasets(t.Context()); err != nil || len(got) != 0 {
			t.Errorf("SearchEvaluationDatasets() = %v, %v; want none", got, err)
		}
	})
}

// The two searches that list what the model registry and the tracking
// store keep in a workspace, each over two pages as a real server cut
// them, and with the second page failing.
func TestSearchesOfAWorkspace(t *testing.T) {
	t.Parallel()
	const second = "eyJvZmZzZXQiOiAyfQ=="
	const secondModels = "eyJvZmZzZXQiOiAxfQ=="
	experiments := func(ctx context.Context, c *Client) ([]string, error) {
		found, err := c.SearchExperiments(ctx)
		names := make([]string, len(found))
		for i, experiment := range found {
			names[i] = experiment.Name + " " + experiment.LifecycleStage + " " + experiment.ID
		}
		return names, err
	}
	models := func(ctx context.Context, c *Client) ([]string, error) {
		found, err := c.SearchRegisteredModels(ctx, false)
		names := make([]string, len(found))
		for i, model := range found {
			names[i] = model.Name
		}
		return names, err
	}
	tests := []struct {
		name   string
		route  string
		pages  map[string]reply
		search func(ctx context.Context, c *Client) ([]string, error)
		want   []string
		// wantForbidden: the search fails with the refusal of a page.
		wantForbidden bool
	}{
		{
			name: "experiments over two pages", route: "POST /api/2.0/mlflow/experiments/search",
			pages: map[string]reply{
				"":     {status: 200, body: testdata(t, "experiments-search.json")},
				second: {status: 200, body: testdata(t, "experiments-search-last.json")},
			},
			search: experiments,
			want:   []string{"probe-third deleted 3", "probe-gone-deleted-2 deleted 2", "probe-active active 1"},
		},
		{
			name: "no experiment", route: "POST /api/2.0/mlflow/experiments/search",
			pages:  map[string]reply{"": {status: 200, body: testdata(t, "empty.json")}},
			search: experiments, want: []string{},
		},
		{
			name: "the second page of the experiments fails", route: "POST /api/2.0/mlflow/experiments/search",
			pages: map[string]reply{
				"":     {status: 200, body: testdata(t, "experiments-search.json")},
				second: {status: 403, body: testdata(t, "forbidden.txt")},
			},
			search: experiments, wantForbidden: true,
		},
		{
			name: "registered models over two pages", route: "GET /api/2.0/mlflow/registered-models/search",
			pages: map[string]reply{
				"":           {status: 200, body: testdata(t, "registered-models-search.json")},
				secondModels: {status: 200, body: testdata(t, "registered-models-search-last.json")},
			},
			search: models, want: []string{"probe-model", "probe-second"},
		},
		{
			name: "no registered model", route: "GET /api/2.0/mlflow/registered-models/search",
			pages:  map[string]reply{"": {status: 200, body: testdata(t, "empty.json")}},
			search: models, want: []string{},
		},
		{
			name: "the second page of the models fails", route: "GET /api/2.0/mlflow/registered-models/search",
			pages: map[string]reply{
				"":           {status: 200, body: testdata(t, "registered-models-search.json")},
				secondModels: {status: 403, body: testdata(t, "forbidden.txt")},
			},
			search: models, wantForbidden: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, _ := newTestClient(t, searchPages(t, tc.route, tc.pages).URL)
			got, err := tc.search(t.Context(), c)
			if tc.wantForbidden {
				if !IsPermissionDenied(err) {
					t.Errorf("the search = %v, want the refusal of the second page", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("the search returns %q, want %q", got, tc.want)
			}
		})
	}
}

// A prompt is a registered model with a tag, and the search for prompts
// returns it as one that IsPrompt recognises.
func TestSearchRegisteredModelsForPrompts(t *testing.T) {
	t.Parallel()
	server := searchPages(t, "GET /api/2.0/mlflow/registered-models/search", map[string]reply{
		"": {status: 200, body: testdata(t, "registered-models-search-prompts.json")},
	})
	c, _ := newTestClient(t, server.URL)
	got, err := c.SearchRegisteredModels(t.Context(), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "probe-prompt" || !got[0].IsPrompt() {
		t.Errorf("SearchRegisteredModels(prompts) = %+v, want the prompt probe-prompt", got)
	}
}
