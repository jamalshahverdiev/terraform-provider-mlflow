# Changelog

Changes that a user of the provider can see, newest first. Each change adds
its line to "Unreleased"; a release turns that section into its notes.

## Unreleased

- Provider configuration: the address of the server, HTTP Basic credentials
  for MLflow's basic-auth app, a Bearer token or extra headers for a server
  behind a proxy, a workspace, a private certificate authority and a client
  certificate for mutual TLS, a request timeout and a retry limit. Every
  attribute that MLflow's own client reads from the environment can come from
  the same variable (`MLFLOW_TRACKING_URI`, `MLFLOW_TRACKING_USERNAME`,
  `MLFLOW_TRACKING_PASSWORD`, `MLFLOW_TRACKING_TOKEN`, `MLFLOW_WORKSPACE`,
  `MLFLOW_TRACKING_SERVER_CERT_PATH`, `MLFLOW_TRACKING_CLIENT_CERT_PATH`,
  `MLFLOW_TRACKING_INSECURE_TLS`).
- Data source `mlflow_server`: the release of the server, its kind of store,
  whether workspaces, the AI Gateway and the basic-auth app are on, and who
  the provider is to the server.
- Supported servers: MLflow 3.14.0 and newer. An older server is refused on
  first use with an error that names both releases. Tested on every change
  against MLflow 3.14.0, 3.15.2 and 3.18.1.
- Supported CLIs: Terraform 1.17.1 and newer, OpenTofu 1.13.9 and newer.
