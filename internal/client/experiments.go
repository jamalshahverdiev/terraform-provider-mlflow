package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// DefaultWorkspace is the workspace of a request that names none, on a
// server with workspaces. A server without them reports it as the workspace
// of every experiment.
const DefaultWorkspace = "default"

// The lifecycle stages of an experiment.
const (
	StageActive  = "active"
	StageDeleted = "deleted"
)

// Experiment is an experiment as the server returns it.
type Experiment struct {
	// ID is a decimal integer in a string. The server reads "041" as 41 and
	// answers with "41", so the ID of an answer is the one to keep.
	ID               string
	Name             string
	ArtifactLocation string
	// LifecycleStage is StageActive or StageDeleted. A deleted experiment
	// is still returned, by id and by name, and keeps its name.
	LifecycleStage string
	// CreationTime and LastUpdateTime are milliseconds since the epoch.
	CreationTime   int64
	LastUpdateTime int64
	// Tags holds every tag, those the server and its UI wrote included.
	Tags map[string]string
	// Workspace is DefaultWorkspace on a server without workspaces.
	Workspace string
}

// experimentJSON is an experiment on the wire.
type experimentJSON struct {
	ID               string    `json:"experiment_id"`
	Name             string    `json:"name"`
	ArtifactLocation string    `json:"artifact_location"`
	LifecycleStage   string    `json:"lifecycle_stage"`
	CreationTime     Int64     `json:"creation_time"`
	LastUpdateTime   Int64     `json:"last_update_time"`
	Tags             []tagJSON `json:"tags"`
	Workspace        string    `json:"workspace"`
}

// fieldExperimentID is the name of the experiment's id in every request.
const fieldExperimentID = "experiment_id"

// fieldKey and fieldValue are the names of the key and of the value of a
// tag in every request that sets one.
const (
	fieldKey   = "key"
	fieldValue = "value"
)

type tagJSON struct {
	Key   string `json:"key"`
	Value string `json:"value"`
}

// tagList turns a map into the list the API takes, sorted so that the same
// tags always make the same request.
func tagList(tags map[string]string) []tagJSON {
	list := make([]tagJSON, 0, len(tags))
	for key, value := range tags {
		list = append(list, tagJSON{Key: key, Value: value})
	}
	slices.SortFunc(list, func(a, b tagJSON) int { return strings.Compare(a.Key, b.Key) })
	return list
}

// experimentAnswer is the body of the two calls that return an experiment.
type experimentAnswer struct {
	Experiment *experimentJSON `json:"experiment"`
}

// experiment checks that the answer holds an experiment. A body that is
// JSON and is not this would otherwise read as an experiment without an id.
func (a experimentAnswer) experiment(r request) (Experiment, error) {
	if a.Experiment == nil || a.Experiment.ID == "" {
		return Experiment{}, unexpected(r, errors.New(`the answer has no "experiment" with an id`))
	}
	return a.Experiment.experiment(), nil
}

// experiment is the experiment of the wire as the callers get it.
func (e experimentJSON) experiment() Experiment {
	found := Experiment{
		ID:               e.ID,
		Name:             e.Name,
		ArtifactLocation: e.ArtifactLocation,
		LifecycleStage:   e.LifecycleStage,
		CreationTime:     int64(e.CreationTime),
		LastUpdateTime:   int64(e.LastUpdateTime),
		Tags:             make(map[string]string, len(e.Tags)),
		Workspace:        e.Workspace,
	}
	for _, tag := range e.Tags {
		found.Tags[tag.Key] = tag.Value
	}
	return found
}

// CreateExperiment creates an experiment and returns its id. An empty
// artifact location leaves the choice to the server. A name that an
// experiment already holds, a deleted one included, is refused with an
// error that IsAlreadyExists recognises; GetExperimentByName finds the
// holder.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the experiment may exist: look the name up before reporting.
func (c *Client) CreateExperiment(
	ctx context.Context, name, artifactLocation string, tags map[string]string,
) (string, error) {
	body := struct {
		Name             string    `json:"name"`
		ArtifactLocation string    `json:"artifact_location,omitempty"`
		Tags             []tagJSON `json:"tags,omitempty"`
	}{Name: name, ArtifactLocation: artifactLocation, Tags: tagList(tags)}
	r := request{method: http.MethodPost, path: api2 + "/experiments/create", body: body}
	var out struct {
		ID string `json:"experiment_id"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return "", err
	}
	if out.ID == "" {
		return "", unexpected(r, errors.New(`the answer has no "experiment_id"`))
	}
	return out.ID, nil
}

// GetExperiment reads an experiment by its id. It is the one call that
// tells the three states of an experiment apart: active, deleted (returned
// with that stage) and gone (IsNotFound). Deleting and restoring answer a
// deleted, an active and a missing experiment alike.
func (c *Client) GetExperiment(ctx context.Context, id string) (Experiment, error) {
	return c.getExperiment(ctx, "/experiments/get", fieldExperimentID, id)
}

// GetExperimentByName reads the experiment that holds a name in the
// client's workspace. A deleted experiment holds its name and is returned.
func (c *Client) GetExperimentByName(ctx context.Context, name string) (Experiment, error) {
	return c.getExperiment(ctx, "/experiments/get-by-name", "experiment_name", name)
}

func (c *Client) getExperiment(ctx context.Context, route, parameter, value string) (Experiment, error) {
	r := request{method: http.MethodGet, path: api2 + route, query: url.Values{parameter: {value}}}
	var out experimentAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return Experiment{}, err
	}
	return out.experiment(r)
}

// RenameExperiment gives an active experiment another name; the name is
// the one thing of an experiment the API can change. A name that another
// experiment holds is refused with an error that IsBadRequest recognises
// and that does not say why: GetExperimentByName finds the holder. A
// deleted experiment is refused with an error that IsInvalidState
// recognises.
func (c *Client) RenameExperiment(ctx context.Context, id, name string) error {
	return c.call(ctx, request{
		method:     http.MethodPost,
		path:       api2 + "/experiments/update",
		body:       map[string]string{fieldExperimentID: id, "new_name": name},
		idempotent: true,
	}, nil)
}

// DeleteExperiment marks an active experiment and all of its runs as
// deleted. The experiment keeps its name and can be restored. The server
// answers an experiment that is deleted already like one that does not
// exist, with an error that IsNotFound recognises.
func (c *Client) DeleteExperiment(ctx context.Context, id string) error {
	return c.call(ctx, request{
		method:     http.MethodPost,
		path:       api2 + "/experiments/delete",
		body:       map[string]string{fieldExperimentID: id},
		idempotent: true,
	}, nil)
}

// RestoreExperiment makes a deleted experiment active again, and with it
// every run it holds, also the runs that were deleted one by one before.
// The server answers an experiment that is active like one that does not
// exist, so the call is not repeated on its own: the second answer would
// say that the experiment the first one restored is missing.
func (c *Client) RestoreExperiment(ctx context.Context, id string) error {
	return c.call(ctx, request{
		method: http.MethodPost,
		path:   api2 + "/experiments/restore",
		body:   map[string]string{fieldExperimentID: id},
	}, nil)
}

// SetExperimentTag writes one tag of an active experiment, new or not.
func (c *Client) SetExperimentTag(ctx context.Context, id, key, value string) error {
	return c.call(ctx, request{
		method:     http.MethodPost,
		path:       api2 + "/experiments/set-experiment-tag",
		body:       map[string]string{fieldExperimentID: id, fieldKey: key, fieldValue: value},
		idempotent: true,
	}, nil)
}

// DeleteExperimentTag removes one tag of an active experiment. A tag that
// is not there is answered like an experiment that is not there, with an
// error that IsNotFound recognises.
func (c *Client) DeleteExperimentTag(ctx context.Context, id, key string) error {
	return c.call(ctx, request{
		method:     http.MethodPost,
		path:       api2 + "/experiments/delete-experiment-tag",
		body:       map[string]string{fieldExperimentID: id, fieldKey: key},
		idempotent: true,
	}, nil)
}

// searchPageSize is the size of a page of the searches that list what a
// workspace holds: the largest one that every search of the tested
// releases takes.
const searchPageSize = 1000

// fieldPageToken names the page of a search that a request asks for.
const fieldPageToken = "page_token"

// SearchExperiments returns every experiment of the client's workspace,
// the deleted ones included: a deleted experiment stays on the server until
// it is removed for good, and counts as something the workspace holds.
func (c *Client) SearchExperiments(ctx context.Context) ([]Experiment, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]Experiment, string, error) {
		body := map[string]any{fieldMaxResults: searchPageSize, "view_type": "ALL"}
		if pageToken != "" {
			body[fieldPageToken] = pageToken
		}
		// Without an experiment the answer is an empty object.
		var page struct {
			Experiments   []experimentJSON `json:"experiments"`
			NextPageToken string           `json:"next_page_token"`
		}
		err := c.call(ctx, request{
			method: http.MethodPost, path: api2 + "/experiments/search", body: body, reads: true,
		}, &page)
		found := make([]Experiment, len(page.Experiments))
		for i, experiment := range page.Experiments {
			found[i] = experiment.experiment()
		}
		return found, page.NextPageToken, err
	})
}
