# Changelog

Changes that a user of the provider can see, newest first. Each change adds
its line to "Unreleased"; a release turns that section into its notes.

## Unreleased

## v0.2.0

- Resource `mlflow_gateway_secret`: the credentials of a provider of models for
  MLflow's AI Gateway, with its name, provider, `auth_config` and workspace. The
  value is write-only and in no plan and no state, and neither is what the server
  shows of it: the state has the names of its keys. An import does not bring the
  value, so the first apply after one sends the value of the configuration. See
  [Secrets](docs/guides/secrets.md).
- Resource `mlflow_gateway_model_definition`: a model of a provider of models and
  the gateway secret it is called with. Name, secret, provider and model name
  change in place. One that an endpoint uses is not destroyed, and the error names
  the endpoints and says in which order Terraform changes the two.
- Resource `mlflow_gateway_endpoint`: what applications call, and the model
  definitions it routes their calls to, each with a linkage type, a weight and a
  place among the fallbacks, and at least one of them primary, with a routing
  strategy, a fallback configuration and tags. Usage tracking is off unless the
  configuration switches it on, and then needs an experiment of the
  configuration: the provider never lets the server make one of its own, which
  no destroy would remove. A destroy says which budget policies it left without
  an endpoint.
- Resource `mlflow_gateway_budget_policy`: what the calls through the gateway may
  cost in a span of time of at most 1000 years, for everything, a workspace, an
  endpoint or a user, and whether the server alerts or refuses when they cost
  more; the server counts only the calls of endpoints with usage tracking. The
  plan says in one sentence when the server is too old for a scope. Only an
  administrator can manage budget policies under MLflow's basic-auth app.
- Data source `mlflow_gateway_endpoint`: an endpoint by its id or its name.
- Data source `mlflow_gateway_model_definition`: a model definition by its id or
  its name, for an endpoint of another configuration.
- Data source `mlflow_gateway_secret`: a gateway secret by its id or its name,
  with the keys of its value and nothing else of it.
- Guide [AI Gateway](docs/guides/ai-gateway.md): one configuration with
  everything, what the server has to be started with, the order of things when
  a model definition leaves an endpoint, and when a change reaches the calls.
- A user of MLflow's basic-auth app who is not an administrator can manage the
  gateway secrets, model definitions and endpoints it created; see
  [Compatibility](docs/guides/compatibility.md).

## v0.1.0

The first release: experiments, registered models, their aliases and webhooks of
an MLflow server that you run yourself, for Terraform and OpenTofu.

- Provider configuration: the address of the server, HTTP Basic credentials for
  MLflow's basic-auth app, a Bearer token or extra headers for a proxy, a
  workspace, a private certificate authority, a client certificate, a timeout and
  a retry limit. Most of it can come from the environment variables of MLflow's
  own client; see [the provider](docs/index.md) and
  [Authentication](docs/guides/authentication.md).
- Resource `mlflow_experiment`: an experiment with its name, tags, artifact
  location and workspace. Destroying one leaves a deleted experiment
  `<name>-deleted-<id>` that can be restored, and frees the name. An experiment
  that holds runs, traces or logged models is not destroyed unless
  `force_destroy` is `true`. See
  [Experiments and soft delete](docs/guides/experiments-and-soft-delete.md).
- Resource `mlflow_registered_model`: a registered model with its name,
  description, tags and workspace. A change of the name keeps the versions. A
  model with a version is not destroyed unless `force_destroy` is `true`, because
  MLflow then removes the versions for good. Prompts, which MLflow keeps in the
  same registry, are left alone.
- Resource `mlflow_registered_model_alias`: an alias such as `champion` and the
  version it points to. Promoting another version is a change of one number.
- Resource `mlflow_webhook`: a URL the server calls for events of the model
  registry. Its secret is in no plan and no state; see
  [Secrets](docs/guides/secrets.md). Where the basic-auth app runs, only an
  administrator can manage webhooks.
- Data source `mlflow_experiment`: an experiment by its name or its id.
- Data source `mlflow_registered_model`: a registered model by its name, with its
  aliases and its highest version.
- Data source `mlflow_server`: the release of the server, what is switched on
  there, and who the provider is to it.
- Every resource can be imported, also with generated configuration. None takes
  over an object that exists: where the name of an experiment, a registered model or
  an alias is taken, the error gives the import command. Names of webhooks are not
  unique, so import one that exists before the first apply. See
  [Importing existing objects](docs/guides/importing.md).
- On a server with workspaces every resource can name its workspace; see
  [Workspaces](docs/guides/workspaces.md).
- Supported: MLflow 3.14.0 and newer, tested with 3.14.0, 3.15.2 and 3.18.1, on
  SQLite and on PostgreSQL; Terraform 1.17.1 and newer, OpenTofu 1.13.9 and
  newer. See [Compatibility](docs/guides/compatibility.md).
- Binaries for Linux (amd64, arm64 and arm), macOS (amd64 and arm64), Windows
  (amd64) and FreeBSD (amd64), with signed checksums.
