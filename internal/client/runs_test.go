package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
)

const (
	runsSearch   = "POST /api/2.0/mlflow/runs/search"
	tracesSearch = "POST /api/3.0/mlflow/traces/search"
	modelsSearch = "POST /api/2.0/mlflow/logged-models/search"
	runsCreate   = "POST /api/2.0/mlflow/runs/create"
	runsDelete   = "POST /api/2.0/mlflow/runs/delete"
	tracesCreate = "POST /api/3.0/mlflow/traces"
	modelsCreate = "POST /api/2.0/mlflow/logged-models"
)

func runCalls(t *testing.T) []apiCall {
	t.Helper()
	return []apiCall{
		{
			name: "ExperimentHasRuns", route: runsSearch,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ExperimentHasRuns(ctx, "23")
				return err
			},
			// Deleted runs too, one result, and the id as a string: the
			// server refuses a number.
			wantBody: `{"experiment_ids":["23"],"max_results":1,"run_view_type":"ALL"}`,
			success:  testdata(t, "runs-search-one.json"), repeated: true, reads: true,
		},
		{
			name: "ExperimentHasTraces", route: tracesSearch,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ExperimentHasTraces(ctx, "23")
				return err
			},
			wantBody: `{"locations":[{"type":"MLFLOW_EXPERIMENT","mlflow_experiment":{"experiment_id":"23"}}],"max_results":1}`,
			success:  testdata(t, "traces-search-one.json"), repeated: true, reads: true,
		},
		{
			name: "ExperimentHasLoggedModels", route: modelsSearch,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.ExperimentHasLoggedModels(ctx, "23")
				return err
			},
			wantBody: `{"experiment_ids":["23"],"max_results":1}`,
			success:  testdata(t, "logged-models-search-one.json"), repeated: true, reads: true,
		},
		{
			name: "CreateRun", route: runsCreate,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateRun(ctx, "23")
				return err
			},
			wantBody: `{"experiment_id":"23"}`, success: testdata(t, "runs-create.json"),
		},
		{
			name: "DeleteRun", route: runsDelete,
			invoke: func(ctx context.Context, c *Client) error {
				return c.DeleteRun(ctx, "da9b2338bf4148fdb5777e965aa78b00")
			},
			wantBody: `{"run_id":"da9b2338bf4148fdb5777e965aa78b00"}`, success: testdata(t, "empty.json"), repeated: true,
		},
		{
			name: "CreateLoggedModel", route: modelsCreate,
			invoke: func(ctx context.Context, c *Client) error {
				_, err := c.CreateLoggedModel(ctx, "23")
				return err
			},
			wantBody: `{"experiment_id":"23"}`, success: testdata(t, "logged-models-create.json"),
		},
	}
}

func TestRunRequests(t *testing.T) {
	t.Parallel()
	checkRequests(t, runCalls(t))
}

func TestRunFailures(t *testing.T) {
	t.Parallel()
	calls := append(runCalls(t), apiCall{
		name: "CreateTrace", route: tracesCreate,
		invoke: func(ctx context.Context, c *Client) error {
			_, err := c.CreateTrace(ctx, "23")
			return err
		},
	})
	checkFailures(t, calls)
}

// A search is a POST that changes nothing. It is repeated as a GET is, also
// after the answers no write is repeated after, and its failure is never
// reported as a request that may have been applied: the destroy of an
// experiment asks these three questions before it changes anything.
func TestSearchesAreRepeatedLikeReads(t *testing.T) {
	t.Parallel()
	searches := map[string]func(c *Client) error{
		runsSearch: func(c *Client) error {
			_, err := c.ExperimentHasRuns(t.Context(), "23")
			return err
		},
		tracesSearch: func(c *Client) error {
			_, err := c.ExperimentHasTraces(t.Context(), "23")
			return err
		},
		modelsSearch: func(c *Client) error {
			_, err := c.ExperimentHasLoggedModels(t.Context(), "23")
			return err
		},
	}
	for route, search := range searches {
		for _, status := range []int{
			http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout,
		} {
			t.Run(fmt.Sprintf("%s answered with %d", route, status), func(t *testing.T) {
				t.Parallel()
				routes := plainServer(t)
				routes[route] = reply{status: status, body: "<html><title>proxy</title></html>"}
				server := newFake(t, routes)
				c, _ := newTestClient(t, server.URL)

				err := search(c)
				if err == nil || IsAmbiguousWrite(err) || strings.Contains(err.Error(), "may have applied") {
					t.Errorf("the search = %v, want an error that is not about a write", err)
				}
				method, path, _ := strings.Cut(route, " ")
				if got := server.count(method, path); got != 1+DefaultMaxRetries {
					t.Errorf("the search was sent %d times, want %d", got, 1+DefaultMaxRetries)
				}
			})
		}
		t.Run(route+" without an answer", func(t *testing.T) {
			t.Parallel()
			identified := newFake(t, plainServer(t))
			c, pauses := newTestClient(t, identified.URL)
			if _, err := c.Server(t.Context()); err != nil {
				t.Fatal(err)
			}
			// The same client, with what it learnt about the server, at an
			// address where nothing listens.
			gone := *c
			base := *c.base
			base.Host = "127.0.0.1:1"
			gone.base = &base

			err := search(&gone)
			if _, noAnswer := errors.AsType[*RequestError](err); !noAnswer || IsAmbiguousWrite(err) ||
				strings.Contains(err.Error(), "may have applied") {
				t.Errorf("the search = %v, want a request error that is not about a write", err)
			}
			if got := len(pauses.all()); got != DefaultMaxRetries {
				t.Errorf("the client paused %d times, want %d", got, DefaultMaxRetries)
			}
		})
	}
}

// Whether an experiment holds anything is read off the list. A page token
// says nothing: the older releases send one with the only trace there is.
func TestExperimentHolds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		route   string
		answer  reply
		want    bool
		wantErr string // empty: success
	}{
		{name: "no run: an empty object, without the list", route: runsSearch, answer: reply{status: 200, body: testdata(t, "empty.json")}},
		{name: "a run", route: runsSearch, answer: reply{status: 200, body: testdata(t, "runs-search-one.json")}, want: true},
		{
			name: "a run that is deleted, and comes back with the experiment", route: runsSearch,
			answer: reply{status: 200, body: testdata(t, "runs-search-deleted.json")}, want: true,
		},
		{
			name: "a page token and no run", route: runsSearch,
			answer: reply{status: 200, body: `{"next_page_token":"eyJvZmZzZXQiOiAxfQ=="}`},
		},
		{name: "an empty list of runs", route: runsSearch, answer: reply{status: 200, body: `{"runs":[]}`}},
		{name: "no trace", route: tracesSearch, answer: reply{status: 200, body: testdata(t, "empty.json")}},
		{
			name: "a trace, as the newest release answers", route: tracesSearch,
			answer: reply{status: 200, body: testdata(t, "traces-search-one.json")}, want: true,
		},
		{
			name: "a trace, as the oldest release answers, with a page token", route: tracesSearch,
			answer: reply{status: 200, body: testdata(t, "traces-search-one-3.14.0.json")}, want: true,
		},
		{
			name: "a page token and no trace", route: tracesSearch,
			answer: reply{status: 200, body: `{"next_page_token":"eyJvZmZzZXQiOiAxfQ=="}`},
		},
		{name: "no logged model", route: modelsSearch, answer: reply{status: 200, body: testdata(t, "empty.json")}},
		{
			name: "a logged model", route: modelsSearch,
			answer: reply{status: 200, body: testdata(t, "logged-models-search-one.json")}, want: true,
		},
		{
			name: "a page token and no logged model", route: modelsSearch,
			answer: reply{status: 200, body: `{"next_page_token":"eyJvZmZzZXQiOiAxfQ=="}`},
		},
		{
			name: "logged models: an answer that is not JSON", route: modelsSearch,
			answer:  reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantErr: "the answer is not the JSON MLflow sends",
		},
		{
			name: "runs: an answer that is not JSON", route: runsSearch,
			answer:  reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantErr: "the answer is not the JSON MLflow sends",
		},
		{
			name: "traces: an answer that is not JSON", route: tracesSearch,
			answer:  reply{status: 200, body: "<html><title>Sign in</title></html>"},
			wantErr: "the answer is not the JSON MLflow sends",
		},
		{
			name: "traces: a server without the route", route: tracesSearch,
			answer:  reply{status: 404, body: testdata(t, "missing-route.html")},
			wantErr: "POST /api/3.0/mlflow/traces/search: HTTP 404, and the body is not an MLflow error",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[tc.route] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			holds := map[string]func(context.Context, string) (bool, error){
				runsSearch: c.ExperimentHasRuns, tracesSearch: c.ExperimentHasTraces, modelsSearch: c.ExperimentHasLoggedModels,
			}[tc.route]
			got, err := holds(t.Context(), "23")
			switch {
			case tc.wantErr == "" && (err != nil || got != tc.want):
				t.Errorf("got %t, %v; want %t", got, err, tc.want)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("got %t, %v; want an error with %q", got, err, tc.wantErr)
			case tc.wantErr != "" && got:
				t.Error("an error must not come with the answer that the experiment holds something")
			}
		})
	}
}

func TestCreateRun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		answer  reply
		want    string
		wantErr string // empty: success
	}{
		{name: "created", answer: reply{status: 200, body: testdata(t, "runs-create.json")}, want: "da9b2338bf4148fdb5777e965aa78b00"},
		{
			name: "an answer without a run", answer: reply{status: 200, body: "{}"},
			wantErr: `POST /api/2.0/mlflow/runs/create: the answer has no "run_id"`,
		},
		{
			name:    "the experiment is deleted",
			answer:  reply{status: 400, body: testdata(t, "experiment-tag-on-deleted.json")},
			wantErr: "HTTP 400 INVALID_PARAMETER_VALUE: The experiment 24 must be in the 'active' state.",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[runsCreate] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			got, err := c.CreateRun(t.Context(), "23")
			switch {
			case tc.wantErr == "" && (err != nil || got != tc.want):
				t.Errorf("CreateRun() = %q, %v; want %q", got, err, tc.want)
			case tc.wantErr != "" && (err == nil || got != "" || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("CreateRun() = %q, %v; want an error with %q", got, err, tc.wantErr)
			}
		})
	}
}

func TestCreateLoggedModel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		answer  reply
		want    string
		wantErr string // empty: success
	}{
		{
			name: "created", answer: reply{status: 200, body: testdata(t, "logged-models-create.json")},
			want: "m-2a287037605b4f7197a697f457071e67",
		},
		{
			name: "an answer without a model", answer: reply{status: 200, body: "{}"},
			wantErr: `POST /api/2.0/mlflow/logged-models: the answer has no "model_id"`,
		},
		{
			name:    "the experiment does not exist",
			answer:  reply{status: 404, body: testdata(t, "not-found.json")},
			wantErr: "POST /api/2.0/mlflow/logged-models: HTTP 404 RESOURCE_DOES_NOT_EXIST",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			routes := plainServer(t)
			routes[modelsCreate] = tc.answer
			server := newFake(t, routes)
			c, _ := newTestClient(t, server.URL)

			got, err := c.CreateLoggedModel(t.Context(), "23")
			switch {
			case tc.wantErr == "" && (err != nil || got != tc.want):
				t.Errorf("CreateLoggedModel() = %q, %v; want %q", got, err, tc.want)
			case tc.wantErr != "" && (err == nil || got != "" || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("CreateLoggedModel() = %q, %v; want an error with %q", got, err, tc.wantErr)
			}
		})
	}
}

// The id of a trace is chosen by the caller of the API, so the fake server
// answers like the real one: with the trace it was sent.
func TestCreateTrace(t *testing.T) {
	t.Parallel()
	recorded := testdata(t, "traces-create.json")
	const recordedID = "tr-0123456789abcdef0123456789abcdef"
	if !strings.Contains(recorded, recordedID) {
		t.Fatalf("testdata/traces-create.json is not about the trace %s", recordedID)
	}
	tests := []struct {
		name string
		// answer makes the body from the id that was sent.
		answer  func(sentID string) reply
		wantErr string // empty: success
	}{
		{
			name: "created",
			answer: func(sentID string) reply {
				return reply{status: 200, body: strings.ReplaceAll(recorded, recordedID, sentID)}
			},
		},
		{
			name:    "an answer about another trace",
			answer:  func(string) reply { return reply{status: 200, body: recorded} },
			wantErr: `the answer is about the trace "` + recordedID + `", not about "tr-`,
		},
		{
			name:    "the experiment does not exist",
			answer:  func(string) reply { return reply{status: 404, body: testdata(t, "not-found.json")} },
			wantErr: "POST /api/3.0/mlflow/traces: HTTP 404 RESOURCE_DOES_NOT_EXIST",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var sent struct {
				Trace struct {
					Info struct {
						ID       string `json:"trace_id"`
						Location struct {
							Type       string `json:"type"`
							Experiment struct {
								ID string `json:"experiment_id"`
							} `json:"mlflow_experiment"`
						} `json:"trace_location"`
						RequestTime string `json:"request_time"`
						Duration    string `json:"execution_duration"`
						State       string `json:"state"`
					} `json:"trace_info"`
				} `json:"trace"`
			}
			identity := plainServer(t)
			server := newFakeFunc(t, func(r *http.Request) reply {
				if answer, ok := identity[r.Method+" "+r.URL.Path]; ok {
					return answer
				}
				if r.Method+" "+r.URL.Path != tracesCreate {
					return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
				}
				if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
					return reply{status: http.StatusBadRequest, body: err.Error()}
				}
				return tc.answer(sent.Trace.Info.ID)
			})
			c, _ := newTestClient(t, server.URL)

			got, err := c.CreateTrace(t.Context(), "23")
			switch {
			case tc.wantErr == "" && (err != nil || got != sent.Trace.Info.ID):
				t.Errorf("CreateTrace() = %q, %v; want the id that was sent, %q", got, err, sent.Trace.Info.ID)
			case tc.wantErr != "" && (err == nil || got != "" || !strings.Contains(err.Error(), tc.wantErr)):
				t.Errorf("CreateTrace() = %q, %v; want an error with %q", got, err, tc.wantErr)
			}
			info := sent.Trace.Info
			if !regexp.MustCompile(`^tr-[0-9a-f]{32}$`).MatchString(info.ID) {
				t.Errorf("trace_id = %q, want tr- and 32 hexadecimal digits", info.ID)
			}
			if info.Location.Type != "MLFLOW_EXPERIMENT" || info.Location.Experiment.ID != "23" {
				t.Errorf("trace_location = %+v, want the experiment 23", info.Location)
			}
			if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(info.RequestTime) {
				t.Errorf("request_time = %q, want a time in UTC to the second", info.RequestTime)
			}
			if info.Duration != "1s" || info.State != "OK" {
				t.Errorf("execution_duration = %q and state = %q, want 1s and OK", info.Duration, info.State)
			}
		})
	}
}

// Two traces of one test must not get the same id.
func TestCreateTraceChoosesAnotherIDEachTime(t *testing.T) {
	t.Parallel()
	identity := plainServer(t)
	ids := make([]string, 0, 3)
	server := newFakeFunc(t, func(r *http.Request) reply {
		if answer, ok := identity[r.Method+" "+r.URL.Path]; ok {
			return answer
		}
		if r.Method+" "+r.URL.Path != tracesCreate {
			return reply{status: http.StatusNotFound, body: testdata(t, "missing-route.html")}
		}
		var sent struct {
			Trace struct {
				Info struct {
					ID string `json:"trace_id"`
				} `json:"trace_info"`
			} `json:"trace"`
		}
		if err := json.NewDecoder(r.Body).Decode(&sent); err != nil {
			return reply{status: http.StatusBadRequest, body: err.Error()}
		}
		return reply{status: 200, body: `{"trace":{"trace_info":{"trace_id":"` + sent.Trace.Info.ID + `"}}}`}
	})
	c, _ := newTestClient(t, server.URL)
	for range 3 {
		id, err := c.CreateTrace(t.Context(), "23")
		if err != nil {
			t.Fatal(err)
		}
		for _, earlier := range ids {
			if earlier == id {
				t.Fatalf("the id %s was chosen twice", id)
			}
		}
		ids = append(ids, id)
	}
}
