# Changelog

Changes that a user of the provider can see, newest first. Each change adds
its line to "Unreleased"; a release turns that section into its notes.

## Unreleased

- Resource `mlflow_gateway_secret`: the credentials of a provider of models for
  MLflow's AI Gateway, with its name, provider, `auth_config` and workspace. The
  value is write-only and in no plan and no state, and neither is what the server
  shows of it: the state has the names of its keys. An import does not bring the
  value, so the first apply after one sends the value of the configuration. See
  [Secrets](docs/guides/secrets.md).
- Resource `mlflow_gateway_model_definition`: a model of a provider of models and
  the gateway secret it is called with. Name, secret, provider and model name
  change in place. One that an endpoint uses is not destroyed, and the error names
  the endpoints.
- A user of MLflow's basic-auth app who is not an administrator can manage the
  gateway secrets and model definitions it created; see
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
