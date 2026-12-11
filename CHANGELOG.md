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
- Resource `mlflow_experiment`: an experiment with its name, tags, artifact
  location and, on a server with workspaces, its workspace. Import by the id
  of the experiment, or by `<workspace>/<id>`.
  - Destroying an experiment renames it to `<name>-deleted-<id>` and deletes
    it, which in MLflow marks it as deleted: the name is free at once, and
    the experiment can be restored on the server until `mlflow gc` removes
    it. An experiment that holds runs, traces or logged models is not
    destroyed, and not replaced, unless `force_destroy` is `true`. An
    experiment that somebody deleted on the server is restored, renamed and
    deleted again, so that its name is free too.
  - An experiment that was deleted on the server stays in the state with
    `lifecycle_stage = "deleted"`, and the next apply restores it. One that
    was removed for good is created again.
  - A name that another experiment holds is an error that gives the
    `terraform import` command for that experiment, which is `tofu import`
    with the same arguments under OpenTofu; nothing is taken over.
  - Tags whose key starts with `mlflow.` are managed only when they are in
    the configuration, so what the MLflow UI writes is not drift.
  - The workspace is kept in the state. Pointing the provider at another
    workspace plans a replacement of the experiment instead of losing it, and
    at a workspace the server does not have fails the plan.
  - An experiment that is yet to be created is planned with a warning when
    the server does not answer, so that one apply can start the server and
    create experiments on it.
  - A user who is not an administrator of the basic-auth app can manage the
    experiments it created.
- Data source `mlflow_experiment`: an experiment looked up by its name or by
  its id, with every tag, its artifact location, its workspace and whether it
  is deleted.
- Data source `mlflow_server`: the release of the server, its kind of store,
  whether workspaces, the AI Gateway and the basic-auth app are on, and who
  the provider is to the server.
- Supported servers: MLflow 3.14.0 and newer. An older server is refused on
  first use with an error that names both releases. Tested on every change
  against MLflow 3.14.0, 3.15.2 and 3.18.1, on SQLite and on PostgreSQL.
- Supported CLIs: Terraform 1.17.1 and newer, OpenTofu 1.13.9 and newer.
