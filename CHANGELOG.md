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
    at a workspace the server does not have fails the plan. On a server
    without workspaces `workspace` shows `default` and may be set to it, as a
    generated configuration does; any other name is an error there.
  - An experiment that is yet to be created is planned with a warning when
    the server does not answer, so that one apply can start the server and
    create experiments on it.
  - A user who is not an administrator of the basic-auth app can manage the
    experiments it created.
- Data source `mlflow_experiment`: an experiment looked up by its name or by
  its id, with every tag, its artifact location, its workspace and whether it
  is deleted.
- Resource `mlflow_registered_model`: a registered model of the model
  registry with its name, description, tags and, on a server with workspaces,
  its workspace. Import by the name of the model, or by `<workspace>/<name>`.
  - A change of `name` renames the model in place and keeps its versions, tags
    and aliases; only a change of the workspace replaces it.
  - Destroying a registered model removes it for good, with every version. A
    model that has a version is not destroyed, and not replaced, unless
    `force_destroy` is `true`.
  - A name that another registered model holds is an error that gives the
    `terraform import` command for that model. A name that a prompt holds is
    an error that says so: MLflow keeps prompts in the model registry, and
    the provider neither imports nor changes one. Tag keys under
    `mlflow.prompt.` are refused, because they turn a model into a prompt.
  - A model that somebody deleted and created again under its name is told
    from the one Terraform made by its creation timestamp, and is not taken
    over.
  - The name is limited to 255 characters and the description and each tag
    value to 5000, which is what a server on PostgreSQL stores.
  - A user who is not an administrator of the basic-auth app can manage the
    registered models it created. Where the server refuses to rename or
    delete a model because a role holds a permission on its name, the error
    says so. On a server with workspaces such a user is refused to read a
    model that is gone, so the error of a resource in the state names
    `terraform state rm` as the way on.
- Resource `mlflow_registered_model_alias`: an alias of a registered model,
  such as `champion`, and the version it points to. A change of `version`
  moves the alias in place. Import by `<name>/<alias>`, or by
  `<workspace>/<name>/<alias>`.
  - An alias that already exists is not taken over by a create, which MLflow
    itself would do without a word: the error gives the `terraform import`
    command for it.
  - An alias whose version was deleted is planned to be created again on
    every supported MLflow release, also on those that keep listing it.
  - An alias of a prompt is neither created nor imported.
  - An alias of the same name on a model that somebody created under the name
    of a deleted one is told from the alias Terraform made by
    `model_creation_timestamp`, and is neither moved nor deleted.
  - On a server without workspaces `workspace` may be set to `default`, so
    that `workspace = mlflow_registered_model.<name>.workspace` works on every
    server.
  - Renaming a registered model whose alias refers to its name works in one
    apply. With `create_before_destroy` on the alias it does not: the apply
    fails with the import command for the alias, which the server has moved
    with the model.
- Resource `mlflow_webhook`: a URL the server calls when something happens in
  the model registry, with its events, description, status, secret and, on a
  server with workspaces, its workspace. Import by the id of the webhook, or by
  `<workspace>/<id>`; names are not unique.
  - The secret is a write-only attribute, `secret_wo`: it is sent to the
    server and is in no plan and no state. It is sent when the webhook is
    created and when `secret_wo_version` changes. The server never returns it,
    so a change of the secret on the server is not seen.
  - Removing the description or the secret from the configuration removes it on
    the server, in place from MLflow 3.16.0 on. An older server cannot do that,
    and the plan replaces the webhook. A plan that replaces a webhook without
    `secret_wo` warns that a secret set on the server is lost with it.
  - An update sends only what changed, so a webhook can be disabled or renamed
    when the host of its URL no longer resolves.
  - A webhook that is `DISABLED` stays so through every update, also on the
    MLflow releases that would make it active again.
  - An event that no supported release has is an error of the plan. On a server
    that is newer than the tested releases the server decides.
  - A create whose answer was lost, or is not one of MLflow, is never taken for
    a success on a guess: the error lists the webhooks it could have made, each
    with its import command, or says to look again before the next apply.
  - A server that cannot decrypt the secret of a webhook gives no reason for its
    error; the provider names the cause and the setting of the server.
  - Under the basic-auth app only an administrator can manage webhooks, and the
    plan of any other user says so.
- Data source `mlflow_registered_model`: a registered model looked up by its
  name, with its description, every tag, its aliases with their versions,
  its highest version and its workspace.
- Data source `mlflow_server`: the release of the server, its kind of store,
  whether workspaces, the AI Gateway and the basic-auth app are on, and who
  the provider is to the server.
- Supported servers: MLflow 3.14.0 and newer. An older server is refused on
  first use with an error that names both releases. Tested on every change
  against MLflow 3.14.0, 3.15.2 and 3.18.1, on SQLite and on PostgreSQL.
- Supported CLIs: Terraform 1.17.1 and newer, OpenTofu 1.13.9 and newer.
