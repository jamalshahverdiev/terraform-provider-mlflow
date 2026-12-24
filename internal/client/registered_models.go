package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

// PromptTagPrefix starts the tag keys under which MLflow keeps what makes a
// registered model a prompt: its text, its type, and the tag below.
const PromptTagPrefix = "mlflow.prompt."

// PromptTag is the key of the tag that turns a registered model into a
// prompt. Prompts live in the model registry and share its names.
const PromptTag = PromptTagPrefix + "is_prompt"

// RegisteredModel is a registered model as the server returns it.
type RegisteredModel struct {
	Name string
	// Description is empty for a model without one: the server stores an
	// empty description as none.
	Description string
	// CreationTimestamp and LastUpdatedTimestamp are milliseconds since the
	// epoch. A model that is deleted and created again under its name has
	// another creation timestamp, which is the one thing that tells the
	// two apart.
	CreationTimestamp    int64
	LastUpdatedTimestamp int64
	// Tags holds every tag, those of MLflow's own namespace included.
	Tags map[string]string
	// Aliases maps each alias to the version it points to. The two older
	// tested releases keep an alias whose version was deleted, so a version
	// named here need not exist: GetModelVersion tells.
	Aliases map[string]int64
	// LatestVersion is the highest version number the model has, zero for
	// a model without versions. It is read off the server's
	// latest_versions, which lists the newest version of each stage of the
	// old stage workflow: every version is in exactly one stage, so the
	// highest of the list is the highest of the model.
	LatestVersion int64
}

// IsPrompt reports whether the server takes the model for a prompt. It
// does so for every model that carries the prompt tag, whatever its value:
// a create under the name of such a model is told that the name belongs to
// a prompt. Only the search is narrower and hides a model whose tag has
// the value "true".
func (m RegisteredModel) IsPrompt() bool {
	_, tagged := m.Tags[PromptTag]
	return tagged
}

// registeredModelJSON is a registered model on the wire. Lists that are
// empty are absent.
type registeredModelJSON struct {
	Name                 string    `json:"name"`
	Description          string    `json:"description"`
	CreationTimestamp    Int64     `json:"creation_timestamp"`
	LastUpdatedTimestamp Int64     `json:"last_updated_timestamp"`
	Tags                 []tagJSON `json:"tags"`
	Aliases              []struct {
		Alias   string `json:"alias"`
		Version Int64  `json:"version"`
	} `json:"aliases"`
	LatestVersions []struct {
		Version Int64 `json:"version"`
	} `json:"latest_versions"`
}

// registeredModelAnswer is the body of the calls that return a model.
type registeredModelAnswer struct {
	Model *registeredModelJSON `json:"registered_model"`
}

// model checks that the answer holds a registered model. A body that is
// JSON and is not this would otherwise read as a model without a name.
func (a registeredModelAnswer) model(r request) (RegisteredModel, error) {
	if a.Model == nil || a.Model.Name == "" {
		return RegisteredModel{}, unexpected(r, errors.New(`the answer has no "registered_model" with a name`))
	}
	return a.Model.model(), nil
}

// model is the registered model of the wire as the callers get it.
func (m registeredModelJSON) model() RegisteredModel {
	found := RegisteredModel{
		Name:                 m.Name,
		Description:          m.Description,
		CreationTimestamp:    int64(m.CreationTimestamp),
		LastUpdatedTimestamp: int64(m.LastUpdatedTimestamp),
		Tags:                 make(map[string]string, len(m.Tags)),
		Aliases:              make(map[string]int64, len(m.Aliases)),
	}
	for _, tag := range m.Tags {
		found.Tags[tag.Key] = tag.Value
	}
	for _, alias := range m.Aliases {
		found.Aliases[alias.Alias] = int64(alias.Version)
	}
	for _, latest := range m.LatestVersions {
		found.LatestVersion = max(found.LatestVersion, int64(latest.Version))
	}
	return found
}

// The fields of the registry's requests that more than one call names.
const (
	fieldName    = "name"
	fieldAlias   = "alias"
	fieldVersion = "version"
)

// CreateRegisteredModel creates a registered model and returns it as the
// server answered. An empty description is none. A name that a model or a
// prompt already holds is refused with an error that IsAlreadyExists
// recognises; GetRegisteredModel finds the holder, and its IsPrompt says
// which of the two it is.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the model may exist: look the name up before reporting. Under
// the basic-auth app the same holds for an error that IsBadRequest
// recognises: the app stores the model first and the creator's permission
// afterwards, and a database that refuses the second leaves the first.
func (c *Client) CreateRegisteredModel(
	ctx context.Context, name, description string, tags map[string]string,
) (RegisteredModel, error) {
	body := struct {
		Name        string    `json:"name"`
		Description string    `json:"description,omitempty"`
		Tags        []tagJSON `json:"tags,omitempty"`
	}{Name: name, Description: description, Tags: tagList(tags)}
	r := request{method: http.MethodPost, path: api2 + "/registered-models/create", body: body}
	var out registeredModelAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return RegisteredModel{}, err
	}
	return out.model(r)
}

// GetRegisteredModel reads a registered model by its name, in the client's
// workspace. A prompt is returned like any model, with its tag. A name
// nothing holds is answered with an error that IsNotFound recognises.
func (c *Client) GetRegisteredModel(ctx context.Context, name string) (RegisteredModel, error) {
	r := request{
		method: http.MethodGet, path: api2 + "/registered-models/get", query: url.Values{fieldName: {name}},
	}
	var out registeredModelAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return RegisteredModel{}, err
	}
	return out.model(r)
}

// SetRegisteredModelDescription writes the description of a model. The
// description is always sent, an empty one too: that clears it, and so
// would a request without the field.
func (c *Client) SetRegisteredModelDescription(ctx context.Context, name, description string) error {
	return c.call(ctx, request{
		method:     http.MethodPatch,
		path:       api2 + "/registered-models/update",
		body:       map[string]string{fieldName: name, "description": description},
		idempotent: true,
	}, nil)
}

// RenameRegisteredModel gives a model another name. Its versions, tags and
// aliases stay with it. A name that a model or a prompt holds is refused
// with an error that IsAlreadyExists recognises and that carries the words
// of the database: GetRegisteredModel finds the holder.
//
// The request is not sent twice: a second one would be told that the model
// the first one renamed does not exist. After an error that
// IsAmbiguousWrite recognises, read the new name before reporting.
func (c *Client) RenameRegisteredModel(ctx context.Context, name, newName string) error {
	return c.call(ctx, request{
		method: http.MethodPost,
		path:   api2 + "/registered-models/rename",
		body:   map[string]string{fieldName: name, "new_name": newName},
	}, nil)
}

// DeleteRegisteredModel removes a model for good, together with its
// versions, tags and aliases. The name goes in a JSON body: the server
// does not read it from the query. A model that is not there is answered
// with an error that IsNotFound recognises.
func (c *Client) DeleteRegisteredModel(ctx context.Context, name string) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       api2 + "/registered-models/delete",
		body:       map[string]string{fieldName: name},
		idempotent: true,
	}, nil)
}

// SetRegisteredModelTag writes one tag of a model, new or not.
func (c *Client) SetRegisteredModelTag(ctx context.Context, name, key, value string) error {
	return c.call(ctx, request{
		method:     http.MethodPost,
		path:       api2 + "/registered-models/set-tag",
		body:       map[string]string{fieldName: name, fieldKey: key, fieldValue: value},
		idempotent: true,
	}, nil)
}

// DeleteRegisteredModelTag removes one tag of a model. Unlike for an
// experiment, a tag that is not there is a success.
func (c *Client) DeleteRegisteredModelTag(ctx context.Context, name, key string) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       api2 + "/registered-models/delete-tag",
		body:       map[string]string{fieldName: name, fieldKey: key},
		idempotent: true,
	}, nil)
}

// SetRegisteredModelAlias points an alias of a model at a version. An
// alias that exists is moved without a word, so a caller that must not
// take one over reads the model first. The server answers a model that
// does not exist and a version that does not exist alike, with an error
// that IsNotFound recognises: GetRegisteredModel tells which it is.
func (c *Client) SetRegisteredModelAlias(ctx context.Context, name, alias string, version int64) error {
	return c.call(ctx, request{
		method: http.MethodPost,
		path:   api2 + "/registered-models/alias",
		// The server refuses a version that is a JSON number.
		body:       map[string]string{fieldName: name, fieldAlias: alias, fieldVersion: strconv.FormatInt(version, 10)},
		idempotent: true,
	}, nil)
}

// DeleteRegisteredModelAlias removes an alias of a model. An alias that is
// not there is a success; a model that is not there is answered with an
// error that IsNotFound recognises.
func (c *Client) DeleteRegisteredModelAlias(ctx context.Context, name, alias string) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       api2 + "/registered-models/alias",
		body:       map[string]string{fieldName: name, fieldAlias: alias},
		idempotent: true,
	}, nil)
}

// ModelVersion is a version of a registered model, as far as the provider
// and its tests look at one.
type ModelVersion struct {
	// Name is the name of the model. A rename of the model changes it.
	Name    string
	Version int64
	Source  string
}

// modelVersionAnswer is the body of the calls that return a version.
type modelVersionAnswer struct {
	Version *struct {
		Name    string `json:"name"`
		Version Int64  `json:"version"`
		Source  string `json:"source"`
	} `json:"model_version"`
}

func (a modelVersionAnswer) version(r request) (ModelVersion, error) {
	if a.Version == nil || a.Version.Version < 1 {
		return ModelVersion{}, unexpected(r, errors.New(`the answer has no "model_version" with a version`))
	}
	return ModelVersion{Name: a.Version.Name, Version: int64(a.Version.Version), Source: a.Version.Source}, nil
}

// GetModelVersion reads one version of a model. A version that does not
// exist, also because its model does not, is answered with an error that
// IsNotFound recognises. It is how the provider learns whether the version
// an alias points to is still there.
func (c *Client) GetModelVersion(ctx context.Context, name string, version int64) (ModelVersion, error) {
	r := request{
		method: http.MethodGet,
		path:   api2 + "/model-versions/get",
		query:  url.Values{fieldName: {name}, fieldVersion: {strconv.FormatInt(version, 10)}},
	}
	var out modelVersionAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return ModelVersion{}, err
	}
	return out.version(r)
}

// CreateModelVersion adds a version to a model and returns it. The
// provider manages no versions; its tests need one to see what the
// provider does with a model that holds data, and for an alias to point
// to. Every tested release accepts a source in an object store without a
// run, and fetches nothing from it.
func (c *Client) CreateModelVersion(ctx context.Context, name, source string) (ModelVersion, error) {
	r := request{
		method: http.MethodPost,
		path:   api2 + "/model-versions/create",
		body:   map[string]string{fieldName: name, "source": source},
	}
	var out modelVersionAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return ModelVersion{}, err
	}
	return out.version(r)
}

// DeleteModelVersion removes one version of a model. Like
// CreateModelVersion it is for tests. A version that is not there is
// answered with an error that IsNotFound recognises.
func (c *Client) DeleteModelVersion(ctx context.Context, name string, version int64) error {
	return c.call(ctx, request{
		method:     http.MethodDelete,
		path:       api2 + "/model-versions/delete",
		body:       map[string]string{fieldName: name, fieldVersion: strconv.FormatInt(version, 10)},
		idempotent: true,
	}, nil)
}

// promptsOnly is the filter of a search for the prompts of the registry,
// as MLflow's own client writes it.
const promptsOnly = "tags.`" + PromptTag + "` = 'true'"

// SearchRegisteredModels returns every registered model of the client's
// workspace, or with prompts every prompt. The server keeps both in the
// same place, and a search without the filter leaves out what carries the
// tag of a prompt with the value "true", so the whole of what a workspace
// holds there takes the two searches.
func (c *Client) SearchRegisteredModels(ctx context.Context, prompts bool) ([]RegisteredModel, error) {
	return collect(ctx, func(ctx context.Context, pageToken string) ([]RegisteredModel, string, error) {
		query := url.Values{fieldMaxResults: {strconv.Itoa(searchPageSize)}}
		if prompts {
			query.Set("filter", promptsOnly)
		}
		if pageToken != "" {
			query.Set(fieldPageToken, pageToken)
		}
		// Without a model the answer is an empty object.
		var page struct {
			Models        []registeredModelJSON `json:"registered_models"`
			NextPageToken string                `json:"next_page_token"`
		}
		err := c.call(ctx, request{method: http.MethodGet, path: api2 + "/registered-models/search", query: query}, &page)
		found := make([]RegisteredModel, len(page.Models))
		for i, model := range page.Models {
			found[i] = model.model()
		}
		return found, page.NextPageToken, err
	})
}
