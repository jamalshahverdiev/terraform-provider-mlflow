package client

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// fieldMaxResults is the size of a page in every search. Whether an
// experiment holds something is a page of one.
const fieldMaxResults = "max_results"

// experimentLocation is how the trace API names an experiment.
type experimentLocation struct {
	Type       string `json:"type"`
	Experiment struct {
		ID string `json:"experiment_id"`
	} `json:"mlflow_experiment"`
}

func locationOf(experimentID string) experimentLocation {
	location := experimentLocation{Type: "MLFLOW_EXPERIMENT"}
	location.Experiment.ID = experimentID
	return location
}

// ExperimentHasRuns reports whether an experiment holds a run, deleted runs
// included: they come back when the experiment is restored, and are removed
// for good with it. An experiment that does not exist holds none.
func (c *Client) ExperimentHasRuns(ctx context.Context, experimentID string) (bool, error) {
	var out struct {
		Runs []json.RawMessage `json:"runs"`
	}
	err := c.call(ctx, request{
		method: http.MethodPost,
		path:   api2 + "/runs/search",
		body: map[string]any{
			"experiment_ids": []string{experimentID},
			fieldMaxResults:  1,
			"run_view_type":  "ALL",
		},
		reads: true,
	}, &out)
	// The list decides. A page token says nothing: some releases send one
	// with the only item there is.
	return len(out.Runs) > 0, err
}

// ExperimentHasTraces reports whether an experiment holds a trace. Deleting
// an experiment leaves its traces untouched, so a deleted experiment
// answers like an active one.
func (c *Client) ExperimentHasTraces(ctx context.Context, experimentID string) (bool, error) {
	var out struct {
		Traces []json.RawMessage `json:"traces"`
	}
	err := c.call(ctx, request{
		method: http.MethodPost,
		path:   api3 + "/traces/search",
		body: map[string]any{
			"locations":     []experimentLocation{locationOf(experimentID)},
			fieldMaxResults: 1,
		},
		reads: true,
	}, &out)
	return len(out.Traces) > 0, err
}

// ExperimentHasLoggedModels reports whether an experiment holds a logged
// model. A model can be logged without a run, so the runs do not tell.
// Like its traces, the logged models of an experiment stay as they are
// when it is deleted, and are removed for good with it.
func (c *Client) ExperimentHasLoggedModels(ctx context.Context, experimentID string) (bool, error) {
	var out struct {
		Models []json.RawMessage `json:"models"`
	}
	err := c.call(ctx, request{
		method: http.MethodPost,
		path:   api2 + "/logged-models/search",
		body: map[string]any{
			"experiment_ids": []string{experimentID},
			fieldMaxResults:  1,
		},
		reads: true,
	}, &out)
	return len(out.Models) > 0, err
}

// CreateRun starts a run in an experiment and returns its id. The provider
// manages no runs; its tests need one to see what the provider does with
// an experiment that holds data.
func (c *Client) CreateRun(ctx context.Context, experimentID string) (string, error) {
	r := request{
		method: http.MethodPost,
		path:   api2 + "/runs/create",
		body:   map[string]string{fieldExperimentID: experimentID},
	}
	var out struct {
		Run struct {
			Info struct {
				ID string `json:"run_id"`
			} `json:"info"`
		} `json:"run"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return "", err
	}
	if out.Run.Info.ID == "" {
		return "", errors.New(r.method + " " + r.path + `: the answer has no "run_id"`)
	}
	return out.Run.Info.ID, nil
}

// DeleteRun marks a run as deleted, as the UI does. The run stays in its
// experiment and comes back when it, or the experiment, is restored. Like
// CreateRun it is for tests.
func (c *Client) DeleteRun(ctx context.Context, runID string) error {
	return c.call(ctx, request{
		method:     http.MethodPost,
		path:       api2 + "/runs/delete",
		body:       map[string]string{"run_id": runID},
		idempotent: true,
	}, nil)
}

// CreateLoggedModel adds a logged model without a run to an experiment and
// returns its id; the server chooses its name. Like CreateRun it is for
// tests.
func (c *Client) CreateLoggedModel(ctx context.Context, experimentID string) (string, error) {
	r := request{
		method: http.MethodPost,
		path:   api2 + "/logged-models",
		body:   map[string]string{fieldExperimentID: experimentID},
	}
	var out struct {
		Model struct {
			Info struct {
				ID string `json:"model_id"`
			} `json:"info"`
		} `json:"model"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return "", err
	}
	if out.Model.Info.ID == "" {
		return "", errors.New(r.method + " " + r.path + `: the answer has no "model_id"`)
	}
	return out.Model.Info.ID, nil
}

// CreateTrace records an empty trace in an experiment and returns its id,
// which the caller of this API chooses. Like CreateRun it is for tests.
func (c *Client) CreateTrace(ctx context.Context, experimentID string) (string, error) {
	random := make([]byte, 16)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("choose a trace id: %w", err)
	}
	id := "tr-" + hex.EncodeToString(random)

	var body struct {
		Trace struct {
			Info struct {
				ID          string             `json:"trace_id"`
				Location    experimentLocation `json:"trace_location"`
				RequestTime string             `json:"request_time"`
				Duration    string             `json:"execution_duration"`
				State       string             `json:"state"`
			} `json:"trace_info"`
		} `json:"trace"`
	}
	body.Trace.Info.ID = id
	body.Trace.Info.Location = locationOf(experimentID)
	body.Trace.Info.RequestTime = time.Now().UTC().Format(time.RFC3339)
	body.Trace.Info.Duration = "1s"
	body.Trace.Info.State = "OK"

	r := request{method: http.MethodPost, path: api3 + "/traces", body: body}
	var out struct {
		Trace struct {
			Info struct {
				ID string `json:"trace_id"`
			} `json:"trace_info"`
		} `json:"trace"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return "", err
	}
	if out.Trace.Info.ID != id {
		return "", fmt.Errorf("%s %s: the answer is about the trace %q, not about %q",
			r.method, r.path, out.Trace.Info.ID, id)
	}
	return id, nil
}
