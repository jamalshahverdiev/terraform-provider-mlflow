---
page_title: "mlflow_experiment Resource - mlflow"
subcategory: ""
description: |-
  An MLflow experiment, the container of runs and traces. Destroying one renames it and marks it as deleted, which is all MLflow offers, and is refused while the experiment holds runs, traces or logged models unless force_destroy is set; a change of artifact_location or workspace replaces the experiment in the same way.
---

# mlflow_experiment (Resource)

An MLflow experiment, the container of runs and traces. Destroying one renames it and marks it as deleted, which is all MLflow offers, and is refused while the experiment holds runs, traces or logged models unless `force_destroy` is set; a change of `artifact_location` or `workspace` replaces the experiment in the same way.

## Example Usage

```terraform
resource "mlflow_experiment" "this" {
  name = "fraud-detection"

  tags = {
    team = "risk"
    # The description the MLflow UI shows for the experiment.
    "mlflow.note.content" = "Models that score card payments."
  }
}

# The artifacts of this experiment's runs go to a bucket of their own. The
# location cannot be changed later: another value here replaces the
# experiment, and the provider refuses that while the experiment holds runs,
# traces or logged models, unless force_destroy is true.
resource "mlflow_experiment" "archive" {
  name              = "fraud-detection-archive"
  artifact_location = "s3://example-artifacts/fraud-detection"
}
```

## Destroying an experiment

MLflow does not remove an experiment that is deleted. It marks the experiment
and all of its runs as deleted, and the experiment keeps its name: nothing
else can use that name, and a deleted experiment cannot be renamed. Without
more, `terraform destroy` followed by `terraform apply` would fail, and so
would every replacement.

The provider therefore renames the experiment to `<name>-deleted-<id>` and
deletes it then. The name is free at once. The experiment can still be
restored on the server, under its new name, until an administrator runs
`mlflow gc`, which removes deleted experiments for good together with their
runs and the artifacts of those runs. A name close to the limit of 256
characters is cut so that the new name fits.

Because a destroy can end in the loss of what the experiment collected, the
provider refuses to destroy an experiment that holds a run, a trace or a
logged model, and says what it found. Deleted runs count, because they come
back with the experiment. Set `force_destroy = true` and apply to allow it.
The switch is read from the state at the time of the destroy, so it has to be
applied before.

The provider looks for these three and for nothing else. What an experiment
holds besides, such as registered scorers, is removed with it by `mlflow gc`
whatever `force_destroy` says. An evaluation dataset is not part of an
experiment and stays.

**A change of `artifact_location` or of `workspace` replaces the experiment.**
MLflow can change neither. The old experiment is destroyed as described here,
with the same protection, and the new one starts empty: the runs stay with
the old one.

An experiment that somebody deleted on the server holds its name there. When
such an experiment is destroyed, or replaced, the provider restores it, renames
it and deletes it again, so that the name is free as after any other destroy.
The same protection applies, before anything is changed. A user who may not
restore the experiment cannot destroy it; `removed` with `destroy = false`, or
`terraform state rm`, takes it out of the state as it is.

## An experiment that was deleted on the server

When somebody deletes the experiment in the UI or with the CLI, it stays in the
Terraform state with `lifecycle_stage = "deleted"`. The next plan shows
`lifecycle_stage` going back to `"active"`, an update in place, and the apply
restores the experiment under the name of the configuration. MLflow restores
its runs with it, also runs that had been deleted one by one before.

When the experiment was removed for good, the plan shows that it will be
created again. A server on SQLite gives the id of an experiment that is gone to
the next experiment anybody creates. The provider notices by the creation time
that this is not its experiment and leaves it alone.

## Tags

Terraform manages every tag whose key does not start with `mlflow.`. A tag of
that kind that somebody adds on the server shows as drift, and the next apply
removes it. MLflow has no tag without a value: a value that is null, as
`owner = var.owner` is when the variable is, is an error at plan time. Leave
the key out, or use `""`.

Keys that start with `mlflow.` belong to MLflow and its UI. The description
shown in the UI, for example, is the tag `mlflow.note.content`. Such a tag is
managed only when it is in the configuration; otherwise the provider neither
shows nor touches it. One consequence: after an import, a `mlflow.` tag of the
configuration is planned as an addition once, also when the server has it
already.

## Artifact location

Unset, the server chooses the location, and `artifact_location` shows what it
chose. Removing the attribute from the configuration later changes nothing.

The value has to be a URI with a scheme, such as `s3://bucket/prefix`, or an
absolute path. MLflow resolves a relative path against the working directory
of the server process and stores the result, which no configuration could
match. It does the same with a location whose scheme is `file` in any other
spelling than lower case, such as `FILE:///tmp/x`.

A server that runs with workspaces stores the artifacts of every experiment
under the artifact root of its workspace and refuses a location of the
experiment's own. Setting `artifact_location` there is an error at plan time.

## Workspaces

On a server started with `--enable-workspaces` every experiment lives in a
workspace. `workspace` names it; unset, it is the workspace of the provider
configuration, or the server's `default` workspace. The state keeps the
workspace, and the provider reads and changes the experiment there, whatever
the provider is configured for at that moment.

An experiment cannot move. When the provider is pointed at another workspace
while `workspace` is unset, the plan therefore shows a replacement: the
experiment is not looked for in the new workspace, found missing and created a
second time. To keep an experiment where it is, name its workspace in the
resource.

Such a replacement follows from the provider's workspace alone, for every
experiment that names none. When the server does not have that workspace, as
with a misspelt `MLFLOW_WORKSPACE`, the plan fails instead: the apply would
destroy the experiments and then fail to create them. A workspace that a
resource names itself is not checked in the plan, because it may be one that
the same apply creates.

When the workspace of the state no longer exists on the server, reading the
experiment is an error and nothing is removed from the state.

## A server that is not there yet

A configuration may start the MLflow server and create experiments on it in
one apply. When the server does not answer while the plan is made, the plan of
an experiment that is yet to be created goes on with a warning, and shows
`workspace` as known after apply. What the server refuses of the
configuration, such as a `workspace` other than `default` on a server without
workspaces, is then
reported during the apply, before the experiment is created. An experiment
that is already in the state needs its server for every plan.

## Without administrator rights

Under MLflow's basic-auth app, a user who is not an administrator can create
experiments and manage the ones it created. It can read the experiments of
other users, and so import them, but cannot change or destroy them: the server
answers `Permission denied`, also for an experiment that no longer exists.

On a server with workspaces such a user needs a role in the workspace first.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `name` (String) Name of the experiment, unique in its workspace and case-sensitive. 1 to 256 characters: MLflow itself lets longer names pass, and a server on PostgreSQL or MySQL then fails to store them. Changing it renames the experiment.

### Optional

- `artifact_location` (String) Where the artifacts of the experiment's runs are stored, such as `s3://bucket/prefix`. Unset, the server chooses, and the attribute shows what it chose. MLflow cannot change the location of an existing experiment, so **changing the value replaces the experiment**: the old one is destroyed as described above, and the new one starts without runs. Removing the attribute from the configuration changes nothing. The value must be a URI with a scheme or an absolute path, because the server stores a relative path as a path under its own working directory; the scheme `file` has to be in lower case. A server that runs with workspaces decides the location itself and refuses the attribute, so setting it there is an error.
- `force_destroy` (Boolean) Whether the experiment may be destroyed, or replaced, while it holds runs, traces or logged models. Defaults to `false`: the provider then refuses, and says what it found. Deleted runs count too, because they come back when the experiment is restored. Nothing else is looked for: what an experiment holds besides, such as registered scorers, is removed with it by `mlflow gc` whatever this says. The value is read from the state when the experiment is destroyed, so set it to `true` and apply before the destroy.
- `tags` (Map of String) Tags of the experiment. Terraform manages every tag whose key does not start with `mlflow.`: a tag of that kind that is added on the server shows as drift and is removed. Keys that start with `mlflow.` belong to MLflow and its UI, for example `mlflow.note.content`, the description shown in the UI: such a tag is managed only when it is in the configuration, and is otherwise left alone and not shown. After an import, a `mlflow.` tag of the configuration is therefore planned as an addition once. Keys have 1 to 250 characters, of letters, digits and `_-. :/`; values at most 5000 characters, the limit of the oldest supported MLflow release. An empty value is kept; a value that is null is an error, because MLflow has no tag without a value.
- `workspace` (String) Workspace the experiment lives in, on a server that runs with workspaces. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. The state keeps the workspace, and the experiment is always read and changed there, whatever the provider is configured for at that moment. An experiment cannot move: **a change of this attribute, or of the provider's workspace while this attribute is unset, replaces the experiment**, which destroys it in the old workspace as described above and creates an empty one in the new. A server without workspaces shows what it reports, `default`, and any other value is an error there.

### Read-Only

- `creation_time` (Number) When the experiment was created, in milliseconds since the Unix epoch. The provider also uses it to recognise its experiment: a server on SQLite gives the id of an experiment that was removed for good to the next new one, and an id that suddenly belongs to an experiment with another creation time is treated as an experiment that is gone.
- `id` (String) The `experiment_id` the server gave the experiment, a number in a string. It is what `terraform import` takes.
- `lifecycle_stage` (String) `active`, or `deleted` when the experiment was deleted on the server and can still be restored. The plan always shows `active`: applying it restores a deleted experiment.

## Import

An experiment is imported by its id. On a server that runs with workspaces the
workspace can go in front; without it, the experiment is looked for in the
workspace of the provider configuration.

```shell
# By the id of the experiment, which the MLflow UI shows in the address of
# the experiment's page and `mlflow experiments search` lists.
terraform import mlflow_experiment.this 12

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_experiment.this team-a/12
```

An experiment that is deleted on the server can be imported. The next apply
restores it.
