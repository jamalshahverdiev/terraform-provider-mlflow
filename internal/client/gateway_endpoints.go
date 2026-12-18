package client

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
)

// endpointIDParameter is how the routes of the gateway take the id of an
// endpoint, in a query and in a body alike.
const endpointIDParameter = "endpoint_id"

// The values MLflow knows for the settings of an endpoint that are a
// choice, spelt as the server spells them. A linkage type it does not know
// is an error, on the two older tested releases one with the status of a
// fault of the server. A routing strategy or a fallback strategy it does
// not know is dropped without a word.
const (
	GatewayPrimary      = "PRIMARY"
	GatewayFallback     = "FALLBACK"
	GatewayTrafficSplit = "REQUEST_BASED_TRAFFIC_SPLIT"
	GatewaySequential   = "SEQUENTIAL"
)

// GatewayEndpointModel is one model definition an endpoint routes to, as a
// request names it and as the server returns it. The server gives each a
// mapping id that changes whenever the models of the endpoint are written,
// so nothing is known by it.
type GatewayEndpointModel struct {
	ModelDefinitionID string `json:"model_definition_id"`
	// LinkageType is GatewayPrimary or GatewayFallback. An endpoint takes a
	// model definition once for each.
	LinkageType string `json:"linkage_type"`
	// Weight is the share of the calls among the primary models. The server
	// keeps it as a 32-bit float, and takes it for 1 when it is not named.
	Weight float32 `json:"weight"`
	// FallbackOrder is the place of a fallback among the fallbacks, nil for
	// a model without one. The server keeps 32 bits of it and drops a
	// larger number without a word.
	FallbackOrder *int64 `json:"fallback_order,omitempty"`
}

// GatewayFallbackConfig says how an endpoint goes on to its fallback models.
// Either member can be missing in an answer.
type GatewayFallbackConfig struct {
	// Strategy is GatewaySequential, the one strategy the server knows.
	Strategy string `json:"strategy,omitempty"`
	// MaxAttempts is how many fallbacks are tried, nil for all of them.
	MaxAttempts *int64 `json:"max_attempts,omitempty"`
}

// IsZero reports that there is no fallback configuration: the server shows
// an endpoint without one sometimes without the object and sometimes with
// an empty one.
func (f GatewayFallbackConfig) IsZero() bool {
	return f.Strategy == "" && f.MaxAttempts == nil
}

// GatewayEndpointSettings is what an endpoint is created with. Its tags are
// not among it: the server takes them in calls of their own.
type GatewayEndpointSettings struct {
	// Name is unique in its workspace: letters and digits of ASCII, and
	// "_", "-", ".".
	Name string `json:"name"`
	// Models has at least one entry. The server keeps no order of them.
	Models []GatewayEndpointModel `json:"model_configs"`
	// RoutingStrategy is empty for an endpoint without one.
	RoutingStrategy string `json:"routing_strategy,omitempty"`
	// Fallback is nil for an endpoint without a fallback configuration.
	Fallback *GatewayFallbackConfig `json:"fallback_config,omitempty"`
	// ExperimentID is the experiment the calls are traced to. With
	// UsageTracking it has to be there: see CreateGatewayEndpoint.
	ExperimentID string `json:"experiment_id,omitempty"`
	// UsageTracking is in every request. Left out, the server takes it for
	// switched on.
	UsageTracking bool `json:"usage_tracking"`
}

// GatewayEndpoint is an endpoint of the AI Gateway as the server returns it.
type GatewayEndpoint struct {
	// ID is "e-" and 32 hexadecimal digits.
	ID   string `json:"endpoint_id"`
	Name string `json:"name"`
	// Models has one entry for each model definition and linkage type, in an
	// order that is the server's own: the one of the request on SQLite, and
	// another one on PostgreSQL. It is empty after the last model was
	// detached.
	Models          []GatewayEndpointModel `json:"model_mappings"`
	RoutingStrategy string                 `json:"routing_strategy"`
	Fallback        GatewayFallbackConfig  `json:"fallback_config"`
	// ExperimentID is empty for an endpoint that names no experiment. The
	// server keeps it when usage tracking is switched off.
	ExperimentID  string `json:"experiment_id"`
	UsageTracking bool   `json:"usage_tracking"`
	// Tags holds every tag. The server writes none of its own.
	Tags map[string]string `json:"-"`
	// CreatedAt is in milliseconds since the epoch.
	CreatedAt Int64 `json:"created_at"`
}

// Uses reports whether the endpoint calls a model definition.
func (e GatewayEndpoint) Uses(modelDefinitionID string) bool {
	return slices.ContainsFunc(e.Models, func(model GatewayEndpointModel) bool {
		return model.ModelDefinitionID == modelDefinitionID
	})
}

// endpointJSON is an endpoint as it travels: with its tags as a list.
type endpointJSON struct {
	GatewayEndpoint
	Tags []tagJSON `json:"tags"`
}

func (e endpointJSON) endpoint() GatewayEndpoint {
	endpoint := e.GatewayEndpoint
	endpoint.Tags = make(map[string]string, len(e.Tags))
	for _, tag := range e.Tags {
		endpoint.Tags[tag.Key] = tag.Value
	}
	return endpoint
}

// gatewayEndpointAnswer is the body of the calls that return an endpoint.
type gatewayEndpointAnswer struct {
	Endpoint *endpointJSON `json:"endpoint"`
}

// endpoint checks that the answer holds an endpoint. A body that is JSON
// and is not this would otherwise read as an endpoint without an id.
func (a gatewayEndpointAnswer) endpoint(r request) (GatewayEndpoint, error) {
	if a.Endpoint == nil || a.Endpoint.ID == "" {
		return GatewayEndpoint{}, unexpected(r, errors.New(`the answer has no "endpoint" with an id`))
	}
	return a.Endpoint.endpoint(), nil
}

// errUntrackedUsage refuses a request that switches usage tracking on
// without an experiment. The server would then find or make an experiment
// named gateway/<name of the endpoint>, which the endpoint does not own:
// it is not renamed with the endpoint and stays behind when the endpoint is
// deleted.
var errUntrackedUsage = errors.New("usage tracking needs the id of an experiment in the same request: " +
	"without one the MLflow server makes an experiment of its own that nothing owns")

// errFallbackReset refuses an update of the models that does not say what
// the fallback configuration is to be. The server resets it to none in
// every update that carries models and no fallback configuration.
var errFallbackReset = errors.New("an update of the models of an endpoint has to carry its fallback configuration: " +
	"the MLflow server resets the one it has otherwise")

// CreateGatewayEndpoint creates an endpoint and returns it as the server
// answered. Usage tracking without an experiment is refused before anything
// is sent.
//
// A name that is taken is answered in the words of the database, with an
// error that IsBadRequest recognises, and so are an experiment the server
// does not have and a model definition that is named twice with one linkage
// type. A model definition the server does not have is answered with one
// that IsNotFound recognises: there is no endpoint yet that could be
// missing.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the endpoint may exist: ListGatewayEndpoints tells.
func (c *Client) CreateGatewayEndpoint(ctx context.Context, settings GatewayEndpointSettings) (GatewayEndpoint, error) {
	if settings.UsageTracking && settings.ExperimentID == "" {
		return GatewayEndpoint{}, errUntrackedUsage
	}
	r := request{method: http.MethodPost, path: gatewayEndpointsPath + "create", body: settings}
	var out gatewayEndpointAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return GatewayEndpoint{}, err
	}
	return out.endpoint(r)
}

// GetGatewayEndpoint reads an endpoint by its id, in the client's workspace.
// One that does not exist, or exists in another workspace, is answered with
// an error that IsNotFound recognises. Only the newest tested release reads
// an endpoint by its name as well, so nothing here does: ListGatewayEndpoints
// finds the endpoint that has a name.
func (c *Client) GetGatewayEndpoint(ctx context.Context, id string) (GatewayEndpoint, error) {
	r := request{method: http.MethodGet, path: gatewayEndpointsPath + "get", query: url.Values{endpointIDParameter: {id}}}
	var out gatewayEndpointAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return GatewayEndpoint{}, err
	}
	return out.endpoint(r)
}

// GatewayEndpointChange is what an update sets. A field that is nil or
// empty is left out of the request, and the server keeps what it has.
type GatewayEndpointChange struct {
	Name *string `json:"name,omitempty"`
	// Models replaces every model of the endpoint. An empty list would be
	// no change to the server.
	Models []GatewayEndpointModel `json:"model_configs,omitempty"`
	// RoutingStrategy sets the strategy. Nothing takes it away again.
	RoutingStrategy *string `json:"routing_strategy,omitempty"`
	// Fallback replaces the fallback configuration, and one that is empty
	// takes it away. It has to be there whenever Models is.
	Fallback *GatewayFallbackConfig `json:"fallback_config,omitempty"`
	// ExperimentID names another experiment. Nothing takes the experiment
	// away again: an empty id is an error to the server.
	ExperimentID *string `json:"experiment_id,omitempty"`
	// UsageTracking, switched on, needs ExperimentID in the same request.
	UsageTracking *bool `json:"usage_tracking,omitempty"`
}

// UpdateGatewayEndpoint changes an endpoint. The server applies all of a
// request or nothing. Two requests are refused before anything is sent: one
// that switches usage tracking on without an experiment, and one that
// writes the models without the fallback configuration.
//
// A name that is taken and an experiment the server does not have are
// answered with an error that IsBadRequest recognises. An error that
// IsNotFound recognises is about the endpoint or about a model definition
// the request names, in the same code: only a read of the endpoint tells
// which.
func (c *Client) UpdateGatewayEndpoint(ctx context.Context, id string, change GatewayEndpointChange) error {
	if change.UsageTracking != nil && *change.UsageTracking && (change.ExperimentID == nil || *change.ExperimentID == "") {
		return errUntrackedUsage
	}
	if len(change.Models) > 0 && change.Fallback == nil {
		return errFallbackReset
	}
	body := struct {
		ID string `json:"endpoint_id"`
		GatewayEndpointChange
	}{id, change}
	return c.call(ctx, request{
		method: http.MethodPost, path: gatewayEndpointsPath + "update", body: body, idempotent: true,
	}, nil)
}

// DeleteGatewayEndpoint removes an endpoint for good, with its tags and its
// models. One that is not there is answered with an error that IsNotFound
// recognises. The model definitions stay, and so does a budget policy that
// names the endpoint, with a target that no longer exists.
func (c *Client) DeleteGatewayEndpoint(ctx context.Context, id string) error {
	return c.call(ctx, request{
		method: http.MethodDelete, path: gatewayEndpointsPath + "delete",
		body: map[string]string{endpointIDParameter: id}, idempotent: true,
	}, nil)
}

// ListGatewayEndpoints returns every endpoint of the client's workspace,
// each with its models. The list is not paged. It is how an endpoint is
// found by its name, and how the provider learns which endpoints stand
// against the delete of a model definition.
func (c *Client) ListGatewayEndpoints(ctx context.Context) ([]GatewayEndpoint, error) {
	// Without an endpoint the answer is an empty object.
	var out struct {
		Endpoints []endpointJSON `json:"endpoints"`
	}
	if err := c.call(ctx, request{method: http.MethodGet, path: gatewayEndpointsPath + "list"}, &out); err != nil {
		return nil, err
	}
	endpoints := make([]GatewayEndpoint, len(out.Endpoints))
	for i, listed := range out.Endpoints {
		endpoints[i] = listed.endpoint()
	}
	return endpoints, nil
}

// SetGatewayEndpointTag writes one tag of an endpoint, new or not. An
// endpoint is not created or updated with tags.
func (c *Client) SetGatewayEndpointTag(ctx context.Context, id, key, value string) error {
	return c.call(ctx, request{
		method: http.MethodPost, path: gatewayEndpointsPath + "set-tag", idempotent: true,
		body: map[string]string{endpointIDParameter: id, fieldKey: key, fieldValue: value},
	}, nil)
}

// DeleteGatewayEndpointTag removes one tag of an endpoint. A tag that is
// not there is a success to the server.
func (c *Client) DeleteGatewayEndpointTag(ctx context.Context, id, key string) error {
	return c.call(ctx, request{
		method: http.MethodDelete, path: gatewayEndpointsPath + "delete-tag", idempotent: true,
		body: map[string]string{endpointIDParameter: id, fieldKey: key},
	}, nil)
}

// DetachGatewayEndpointModel takes a model definition out of an endpoint,
// whatever linkage type it has there, and can leave the endpoint without a
// model. The provider writes the models of an endpoint as a whole and has
// no use for it; its tests do, to change an endpoint as the UI does. A
// model definition that is not attached is answered with an error that
// IsNotFound recognises, in the code of an endpoint that is gone.
func (c *Client) DetachGatewayEndpointModel(ctx context.Context, id, modelDefinitionID string) error {
	return c.call(ctx, request{
		method: http.MethodPost, path: gatewayEndpointsPath + "models/detach",
		body: map[string]string{endpointIDParameter: id, modelDefinitionIDParameter: modelDefinitionID},
	}, nil)
}

// InvokeGatewayEndpoint makes the server call the model behind an endpoint
// with one message, and returns the model the answer names. The provider
// never calls a model; its tests do, through an endpoint whose secret sends
// the call to a receiver of their own, because the call is the one thing
// that shows which value a secret has.
//
// The server keeps what an endpoint is called with, the value of its secret
// included, under the name of the endpoint for a minute: a call right after
// a change goes out with what was there before, also under a name the
// endpoint no longer has.
func (c *Client) InvokeGatewayEndpoint(ctx context.Context, name string) (string, error) {
	type message struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	r := request{
		method: http.MethodPost, path: "/gateway/" + url.PathEscape(name) + "/mlflow/invocations",
		body: map[string][]message{"messages": {{Role: "user", Content: "ping"}}},
	}
	var out struct {
		Model string `json:"model"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return "", err
	}
	if out.Model == "" {
		return "", unexpected(r, errors.New(`the answer names no "model"`))
	}
	return out.Model, nil
}
