package client

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"net/url"
	"slices"
)

// The routes of the AI Gateway. They exist under the newer API version
// only. A read takes its parameters in the query; a write, the deletes
// included, takes them in a JSON body and answers one that has them in the
// query as if they were missing.
const (
	gatewaySecretsPath          = api3 + "/gateway/secrets/"
	gatewayModelDefinitionsPath = api3 + "/gateway/model-definitions/"
	gatewayEndpointsPath        = api3 + "/gateway/endpoints/"
)

// The parameters by which the routes of the gateway take the id of an
// object, in a query and in a body alike.
const (
	secretIDParameter          = "secret_id"
	modelDefinitionIDParameter = "model_definition_id"
)

// ClearAuthConfig is the auth_config that takes the whole map away from a
// gateway secret. An empty map is no change to the server, and from MLflow
// 3.17.0 on it drops an empty api_base from the map it is given, and
// stores what is left, also when that is nothing. An older server stores the
// empty api_base, so this clears nothing there.
func ClearAuthConfig() map[string]string {
	return map[string]string{"api_base": ""}
}

// GatewaySecretSettings is what a gateway secret is created with, except
// for its value. None of it can be changed afterwards but AuthConfig: the
// server answers an update that names another name or provider with a
// success and keeps both.
type GatewaySecretSettings struct {
	// Name is unique in its workspace. The server validates nothing of it.
	Name string `json:"secret_name"`
	// Provider is free text, and empty for a secret without one.
	Provider string `json:"provider,omitempty"`
	// AuthConfig is what the provider needs besides the credentials, such
	// as a region. It is no secret: every read returns it.
	AuthConfig map[string]string `json:"auth_config,omitempty"`
}

// GatewaySecret is a secret of the AI Gateway as the server returns it. The
// value never comes back.
type GatewaySecret struct {
	// ID is "s-" and 32 hexadecimal digits. No call finds a secret by its
	// name.
	ID string `json:"secret_id"`
	GatewaySecretSettings
	// MaskedValues has the keys of the value. What it holds for each is
	// most of a short secret: the first three and the last four characters
	// of a value of eight or more, and "***" for a shorter one. The
	// provider keeps the keys and nothing else of it; the tests read the
	// masks.
	MaskedValues map[string]string `json:"masked_values"`
	// CreatedAt is in milliseconds since the epoch.
	CreatedAt Int64 `json:"created_at"`
}

// Keys returns the keys of the value of the secret, sorted.
func (s GatewaySecret) Keys() []string {
	return slices.Sorted(maps.Keys(s.MaskedValues))
}

// gatewaySecretAnswer is the body of the calls that return a secret.
type gatewaySecretAnswer struct {
	Secret *GatewaySecret `json:"secret"`
}

// secret checks that the answer holds a secret. A body that is JSON and is
// not this would otherwise read as a secret without an id.
func (a gatewaySecretAnswer) secret(r request) (GatewaySecret, error) {
	if a.Secret == nil || a.Secret.ID == "" {
		return GatewaySecret{}, unexpected(r, errors.New(`the answer has no "secret" with an id`))
	}
	return *a.Secret, nil
}

// CreateGatewaySecret creates a secret and returns it as the server
// answered. A name that is taken is answered with an error that
// IsAlreadyExists recognises.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the secret may exist: ListGatewaySecrets tells.
func (c *Client) CreateGatewaySecret(
	ctx context.Context, settings GatewaySecretSettings, value map[string]string,
) (GatewaySecret, error) {
	body := struct {
		GatewaySecretSettings
		Value map[string]string `json:"secret_value"`
	}{settings, value}
	r := request{method: http.MethodPost, path: gatewaySecretsPath + "create", body: body}
	var out gatewaySecretAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return GatewaySecret{}, err
	}
	return out.secret(r)
}

// GetGatewaySecret reads a secret by its id, in the client's workspace. One
// that does not exist, or exists in another workspace, is answered with an
// error that IsNotFound recognises.
func (c *Client) GetGatewaySecret(ctx context.Context, id string) (GatewaySecret, error) {
	r := request{method: http.MethodGet, path: gatewaySecretsPath + "get", query: url.Values{secretIDParameter: {id}}}
	var out gatewaySecretAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return GatewaySecret{}, err
	}
	return out.secret(r)
}

// GatewaySecretChange is what an update sets. A map that is empty is left
// out of the request, which is how the server takes an empty one anyway:
// as no change.
type GatewaySecretChange struct {
	// Value replaces the whole value: a key that is not in it is gone.
	Value map[string]string `json:"secret_value,omitempty"`
	// AuthConfig replaces the whole map. ClearAuthConfig takes it away.
	AuthConfig map[string]string `json:"auth_config,omitempty"`
}

// UpdateGatewaySecret changes the value of a secret, its auth_config, or
// both.
func (c *Client) UpdateGatewaySecret(ctx context.Context, id string, change GatewaySecretChange) error {
	body := struct {
		ID string `json:"secret_id"`
		GatewaySecretChange
	}{id, change}
	return c.call(ctx, request{
		method: http.MethodPost, path: gatewaySecretsPath + "update", body: body, idempotent: true,
	}, nil)
}

// DeleteGatewaySecret removes a secret for good. One that is not there is
// answered with an error that IsNotFound recognises. The server deletes a
// secret that model definitions use, and leaves them without one.
func (c *Client) DeleteGatewaySecret(ctx context.Context, id string) error {
	return c.call(ctx, request{
		method: http.MethodDelete, path: gatewaySecretsPath + "delete",
		body: map[string]string{secretIDParameter: id}, idempotent: true,
	}, nil)
}

// ListGatewaySecrets returns every secret of the client's workspace. The
// list is not paged.
func (c *Client) ListGatewaySecrets(ctx context.Context) ([]GatewaySecret, error) {
	// Without a secret the answer is an empty object.
	var out struct {
		Secrets []GatewaySecret `json:"secrets"`
	}
	err := c.call(ctx, request{method: http.MethodGet, path: gatewaySecretsPath + "list"}, &out)
	return out.Secrets, err
}

// GatewayModelDefinitionSettings is everything about a model definition
// that can be set. A create sends it as a whole.
type GatewayModelDefinitionSettings struct {
	// Name is unique in its workspace.
	Name string `json:"name"`
	// SecretID is the id of the gateway secret the model is called with. It
	// is empty in an answer when that secret was deleted.
	SecretID string `json:"secret_id"`
	// Provider and ModelName are free text to the server.
	Provider  string `json:"provider"`
	ModelName string `json:"model_name"`
}

// GatewayModelDefinition is a model definition of the AI Gateway as the
// server returns it.
type GatewayModelDefinition struct {
	// ID is "d-" and 32 hexadecimal digits.
	ID string `json:"model_definition_id"`
	GatewayModelDefinitionSettings
	// CreatedAt is in milliseconds since the epoch.
	CreatedAt Int64 `json:"created_at"`
}

// gatewayModelDefinitionAnswer is the body of the calls that return a model
// definition.
type gatewayModelDefinitionAnswer struct {
	ModelDefinition *GatewayModelDefinition `json:"model_definition"`
}

func (a gatewayModelDefinitionAnswer) modelDefinition(r request) (GatewayModelDefinition, error) {
	if a.ModelDefinition == nil || a.ModelDefinition.ID == "" {
		return GatewayModelDefinition{}, unexpected(r, errors.New(`the answer has no "model_definition" with an id`))
	}
	return *a.ModelDefinition, nil
}

// CreateGatewayModelDefinition creates a model definition and returns it as
// the server answered. A name that is taken is answered with an error that
// IsAlreadyExists recognises, and a secret the server does not have with
// one that IsNotFound recognises: there is nothing else yet that could be
// missing.
//
// The request is never sent twice. After an error that IsAmbiguousWrite
// recognises the model definition may exist: ListGatewayModelDefinitions
// tells.
func (c *Client) CreateGatewayModelDefinition(
	ctx context.Context, settings GatewayModelDefinitionSettings,
) (GatewayModelDefinition, error) {
	r := request{method: http.MethodPost, path: gatewayModelDefinitionsPath + "create", body: settings}
	var out gatewayModelDefinitionAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return GatewayModelDefinition{}, err
	}
	return out.modelDefinition(r)
}

// GetGatewayModelDefinition reads a model definition by its id, in the
// client's workspace. One that does not exist, or exists in another
// workspace, is answered with an error that IsNotFound recognises.
func (c *Client) GetGatewayModelDefinition(ctx context.Context, id string) (GatewayModelDefinition, error) {
	r := request{
		method: http.MethodGet, path: gatewayModelDefinitionsPath + "get",
		query: url.Values{modelDefinitionIDParameter: {id}},
	}
	var out gatewayModelDefinitionAnswer
	if err := c.call(ctx, r, &out); err != nil {
		return GatewayModelDefinition{}, err
	}
	return out.modelDefinition(r)
}

// GatewayModelDefinitionChange is what an update sets. A field that is nil
// is left out of the request, and the server keeps what it has. It does the
// same for a field that is empty, so nothing can be set to an empty text.
type GatewayModelDefinitionChange struct {
	Name      *string `json:"name,omitempty"`
	SecretID  *string `json:"secret_id,omitempty"`
	Provider  *string `json:"provider,omitempty"`
	ModelName *string `json:"model_name,omitempty"`
}

// UpdateGatewayModelDefinition changes a model definition. The server
// applies all of a request or nothing. It answers a name that is taken with
// an error that IsAlreadyExists recognises. An error that IsNotFound
// recognises is about the model definition or about the secret the request
// names, in the same code: only a read of the model definition tells which.
func (c *Client) UpdateGatewayModelDefinition(
	ctx context.Context, id string, change GatewayModelDefinitionChange,
) error {
	body := struct {
		ID string `json:"model_definition_id"`
		GatewayModelDefinitionChange
	}{id, change}
	return c.call(ctx, request{
		method: http.MethodPost, path: gatewayModelDefinitionsPath + "update", body: body, idempotent: true,
	}, nil)
}

// DeleteGatewayModelDefinition removes a model definition for good. One
// that is not there is answered with an error that IsNotFound recognises,
// and one that an endpoint uses with an error that IsInvalidState
// recognises, which is a refusal and no fault of the server.
func (c *Client) DeleteGatewayModelDefinition(ctx context.Context, id string) error {
	return c.call(ctx, request{
		method: http.MethodDelete, path: gatewayModelDefinitionsPath + "delete",
		body: map[string]string{modelDefinitionIDParameter: id}, idempotent: true,
	}, nil)
}

// ListGatewayModelDefinitions returns the model definitions of the client's
// workspace: those that use one secret, or all of them when secretID is
// empty. The list is not paged. A model definition whose secret was deleted
// uses none, and is in no list for a secret.
func (c *Client) ListGatewayModelDefinitions(ctx context.Context, secretID string) ([]GatewayModelDefinition, error) {
	var query url.Values
	if secretID != "" {
		query = url.Values{secretIDParameter: {secretID}}
	}
	// Without a model definition the answer is an empty object.
	var out struct {
		ModelDefinitions []GatewayModelDefinition `json:"model_definitions"`
	}
	err := c.call(ctx, request{method: http.MethodGet, path: gatewayModelDefinitionsPath + "list", query: query}, &out)
	return out.ModelDefinitions, err
}

// GatewayEndpoint is an endpoint of the AI Gateway, as far as the provider
// looks at one: which model definitions it uses.
type GatewayEndpoint struct {
	// ID is "e-" and 32 hexadecimal digits.
	ID   string `json:"endpoint_id"`
	Name string `json:"name"`
	// ModelMappings has one entry for each model definition of the endpoint.
	ModelMappings []GatewayModelMapping `json:"model_mappings"`
}

// GatewayModelMapping ties a model definition to an endpoint.
type GatewayModelMapping struct {
	ModelDefinitionID string `json:"model_definition_id"`
}

// Uses reports whether the endpoint calls a model definition.
func (e GatewayEndpoint) Uses(modelDefinitionID string) bool {
	return slices.ContainsFunc(e.ModelMappings, func(mapping GatewayModelMapping) bool {
		return mapping.ModelDefinitionID == modelDefinitionID
	})
}

// ListGatewayEndpoints returns every endpoint of the client's workspace,
// each with its model definitions. The list is not paged. The provider asks
// it which endpoints stand against the delete of a model definition.
func (c *Client) ListGatewayEndpoints(ctx context.Context) ([]GatewayEndpoint, error) {
	// Without an endpoint the answer is an empty object.
	var out struct {
		Endpoints []GatewayEndpoint `json:"endpoints"`
	}
	err := c.call(ctx, request{method: http.MethodGet, path: gatewayEndpointsPath + "list"}, &out)
	return out.Endpoints, err
}

// CreateGatewayEndpoint creates an endpoint that calls one model
// definition. The provider manages no endpoints; its tests need one to see
// what the server answers to the delete of a model definition that is in
// use.
//
// Two things are in the request for what the server does without them. The
// two older tested releases answer a model without a linkage type with an
// error after they have created an experiment. And with usage tracking,
// which is the default, every release creates an experiment named
// gateway/<name> that the delete of the endpoint leaves behind.
func (c *Client) CreateGatewayEndpoint(ctx context.Context, name, modelDefinitionID string) (GatewayEndpoint, error) {
	type modelConfig struct {
		ModelDefinitionID string `json:"model_definition_id"`
		LinkageType       string `json:"linkage_type"`
	}
	body := struct {
		Name          string        `json:"name"`
		ModelConfigs  []modelConfig `json:"model_configs"`
		UsageTracking bool          `json:"usage_tracking"`
	}{Name: name, ModelConfigs: []modelConfig{{ModelDefinitionID: modelDefinitionID, LinkageType: "PRIMARY"}}}
	r := request{method: http.MethodPost, path: gatewayEndpointsPath + "create", body: body}
	var out struct {
		Endpoint *GatewayEndpoint `json:"endpoint"`
	}
	if err := c.call(ctx, r, &out); err != nil {
		return GatewayEndpoint{}, err
	}
	if out.Endpoint == nil || out.Endpoint.ID == "" {
		return GatewayEndpoint{}, unexpected(r, errors.New(`the answer has no "endpoint" with an id`))
	}
	return *out.Endpoint, nil
}

// DeleteGatewayEndpoint removes an endpoint, like CreateGatewayEndpoint for
// the tests. One that is not there is answered with an error that
// IsNotFound recognises.
func (c *Client) DeleteGatewayEndpoint(ctx context.Context, id string) error {
	return c.call(ctx, request{
		method: http.MethodDelete, path: gatewayEndpointsPath + "delete",
		body: map[string]string{"endpoint_id": id}, idempotent: true,
	}, nil)
}
