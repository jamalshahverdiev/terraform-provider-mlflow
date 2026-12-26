---
page_title: "mlflow_workspace Resource - mlflow"
subcategory: ""
description: |-
  A workspace of an MLflow server that was started with --enable-workspaces: a space of its own for experiments, registered models, webhooks and the objects of the AI Gateway, with roles of its own. Where the server runs MLflow's basic-auth app, only an administrator can create, change or delete a workspace.
---

# mlflow_workspace (Resource)

A workspace of an MLflow server that was started with `--enable-workspaces`: a space of its own for experiments, registered models, webhooks and the objects of the AI Gateway, with roles of its own. Where the server runs MLflow's basic-auth app, only an administrator can create, change or delete a workspace.

The other resources of the provider take the workspace an object lives in as
their attribute `workspace`. The guide [Workspaces](../guides/workspaces.md) has the
rules that are the same for all of them, and one configuration that creates a
workspace and fills it.

## Example Usage

```terraform
resource "mlflow_workspace" "team_a" {
  name        = "team-a"
  description = "Models and experiments of team A."
}

# What lives in the workspace takes its name from the resource, so that the
# workspace is created first and destroyed last.
resource "mlflow_registered_model" "fraud" {
  name      = "fraud-detection"
  workspace = mlflow_workspace.team_a.name
}

# The experiments of this workspace keep their artifacts in a bucket of their
# own. A destroy moves whatever the workspace still holds to the workspace
# "default" instead of refusing.
resource "mlflow_workspace" "research" {
  name                  = "research"
  default_artifact_root = "s3://example-artifacts/research"
  delete_mode           = "SET_DEFAULT"
}
```

What a root may be beyond the rules of the attribute is for the server to say,
and the apply passes on its sentence. The server holds a root to 2048
characters unless one of its settings says otherwise. MLflow 3.18.1 also refuses
a root whose scheme names a host for the server to connect to, such as `http`,
`https` or `ftp`, unless the server is set to allow that scheme; the two older
tested releases store such a root.

**A relative path that an older server stored.** A server before MLflow 3.17.0
stores a relative path as a root. A workspace with such a root can be imported,
and the state shows the root as it is, but no configuration can say it: the
attribute is held to what the newest tested release takes, on every release. To
keep the root, leave the attribute out and have the plan ignore it:

```hcl
lifecycle {
  ignore_changes = [default_artifact_root]
}
```

A change of the description then sends the description alone, and the root
stays what it is. To give the workspace another root, take the `lifecycle`
block out and set the attribute: while the plan ignores the attribute, a value
in the configuration changes nothing.

A `default_artifact_root` is for the experiments that are created after it was
set: an experiment keeps the location it was created with. Each worker process
of an MLflow server remembers the root of a workspace for a minute. On a server
with several of them, an experiment that is created right after the root was
changed, or right after a workspace was created again under the name of one that
was deleted, can still get the root from before.

## What a destroy does

A workspace is deleted together with its roles. What becomes of what it holds
is the setting `delete_mode`, which a replacement of the workspace uses as well:

| `delete_mode` | A workspace that holds something |
|---|---|
| `RESTRICT`, the default | is not destroyed. The error says what the workspace holds. |
| `SET_DEFAULT` | is destroyed, and everything it held is moved to the workspace `default`. |
| `CASCADE` | is destroyed, and everything it held is deleted **for good**: experiments with their runs, registered models with their versions, and the rest. |

Whenever a destroy moves or deletes something, it says in a warning what that
was.

`delete_mode` is a setting of the destroy alone. A change of it is an update
that sends nothing to the server, and it has to be applied before the destroy
it is for: a destroy reads the mode from the state.

**A new mode and a new `name` are two applies.** Another `name` replaces the
workspace, and the destroy of that replacement reads the mode that is in the
state, whatever the configuration says by then: the plan warns of it. Apply the
mode first, with the name unchanged, and change the name after that. The same
holds after a destroy that was refused in the middle of a replacement: put the
name from before back, set `delete_mode`, apply, and then change the name.

`SET_DEFAULT` needs the names to be free: the server moves nothing when an
experiment, a registered model, a webhook or an object of the AI Gateway has a
name that is taken in the workspace `default`. The error names those. The
server compares the names of deleted webhooks too, which no list shows: the
error then passes on what the server said.

### Experiments that are moved, and their artifacts

An experiment that `SET_DEFAULT` moves keeps the artifact location it was
created with. Where the clients of MLflow reach that location themselves, as
with a `default_artifact_root` of the workspace such as `s3://bucket/prefix`,
the move changes nothing. Where the MLflow server serves the artifacts itself,
the location is `mlflow-artifacts:/workspaces/<name>/...`, which names the
workspace that is gone, and the server refuses every request for it from the
workspace `default`: the artifacts of the runs that were moved can no longer be
read through the server, and a new run of such an experiment cannot store any.
Once a run of such an experiment is deleted, `mlflow gc` fails on its
artifacts, for every experiment of the server and not only for that one.

So on such a server, do not move experiments that hold runs:

- delete the workspace with `CASCADE`, when the runs are to go;
- or remove what is deleted first, with
  `mlflow gc --workspace <name> --experiment-ids <ids>` on the server, while
  the workspace is still there, and keep the experiments that are in use out
  of a workspace that is to be moved.

The deleted experiments that the provider has moved for a `RESTRICT` destroy,
[as described below](#what-counts-as-empty), hold no run, and `mlflow gc`
removes them from the workspace `default` as it removes any other.

### What counts as empty

MLflow deletes two kinds of object by marking them, and counts them all the
same when it decides whether a workspace is empty:

- an experiment, which stays on the server until an administrator runs
  `mlflow gc`;
- a webhook, which the server keeps for good, and which no list shows any more.

That is also what a destroy of [`mlflow_experiment`](experiment.md) and of
[`mlflow_webhook`](webhook.md) leaves behind, so the server alone would never
delete a workspace in which Terraform once destroyed one of them.

The provider therefore does not count them: an experiment that a destroy left
deleted, under the name `<name>-deleted-<id>` that a destroy gives it, and that
holds no run, no trace and no logged model; and a deleted webhook. With
`RESTRICT`, a workspace that holds nothing else is destroyed. The provider has
the server move what is left to the workspace `default`, where it stays deleted,
and says so in a warning. It moves and does not delete, so that nothing is lost
if somebody writes into the workspace at that moment: that would be moved as
well.

The server moves nothing while something of the workspace has a name that is
taken in the workspace `default`, and it compares the names of deleted webhooks
too. A destroy of `mlflow_webhook` therefore gives the webhook a name of its
own, `deleted-<id>`, before it deletes it, and such a webhook is in the way of
no move: a configuration with a workspace and a webhook in it can be applied
and destroyed again and again. A webhook that was deleted in another way keeps
its name: by version 0.2.0 of the provider or an older one, in the UI, or by a
client of MLflow. Where a workspace has one whose name a webhook of the workspace
`default` has too, a deleted one included, the server refuses the move, and the
workspace is not destroyed with `RESTRICT`: the error passes on what the server
said, which names the webhook, and names the way on, which is
`delete_mode = "CASCADE"`.

Everything else counts, and is named by the error of a `RESTRICT` destroy:

- experiments, deleted experiments that hold data, and experiments that were
  deleted on the server, under their own name;
- registered models and prompts, and evaluation datasets;
- webhooks;
- gateway secrets, model definitions, endpoints, budget policies and guardrails;
- MCP servers and skills, on a server whose release has them.

An experiment that was destroyed with `force_destroy` while it held runs is such
a deleted experiment that holds data. To destroy its workspace, give the
workspace the `delete_mode` that says what is to become of the runs.

That list is what the provider asks the server for. MLflow also keeps the
records of its jobs in a workspace, which the provider cannot list, and a
release newer than the tested ones may keep more. The server counts those too.
Alone, they keep a workspace from being destroyed with `RESTRICT`, and the error
passes on what the server said. Beside what a destroy left, they are moved to
the workspace `default` with it.

## The default workspace

Every server that runs with workspaces has the workspace `default`. The
provider does not create it, and no request deletes it. It can be imported, and
its description and its artifact root can be managed like those of any other
workspace:

```shell
terraform import mlflow_workspace.default default
```

A destroy of that resource is an error, of the plan already, and so is another
`name` for it, which would replace it. To stop managing the workspace, take the
resource out of the state with `terraform state rm <address>`.

## What is not managed

- **The roles.** The server makes two roles for every workspace it creates,
  `admin` and `user`, and none for the workspace `default`. They are deleted
  with the workspace, as every role of it is. This resource neither reads nor
  changes them: a role is an [`mlflow_role`](role.md), and one that the server
  made can be imported there, or looked up with the data source
  [`mlflow_role`](../data-sources/role.md) to give it to a user, as
  [Access management](../guides/access-management.md) does.
- **The trace archival configuration** of a workspace. No request of the
  provider names it, so one that somebody set on the server stays as it is,
  through every change of this resource.

## Administrator rights

Under MLflow's basic-auth app only an administrator creates, changes or deletes
a workspace. The provider says so in the plan, before anything is sent, on every
supported release.

A user who is not an administrator can read a workspace on most releases, so a
configuration that leaves its workspace as it is can be planned and applied by
such a user. Before MLflow 3.16.0 the server lets every user read every
workspace. From MLflow 3.18.0 on that needs a role in the workspace: without
one the server refuses the read, in the same words as for a workspace that
does not exist. In between, from MLflow 3.16.0 on, the server refuses the read
to every user but an administrator, a holder of a role included.
[Compatibility](../guides/compatibility.md#without-administrator-rights) has
more.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `name` (String) Name of the workspace. It is what identifies the workspace and what `terraform import` takes: 2 to 63 characters, of the letters `a` to `z` in lower case, digits and `-`, starting and ending with a letter or a digit, and none of `workspaces`, `api`, `ajax-api`, `static-files`, which the server keeps for itself. Two `-` in a row need MLflow 3.16.0 or newer. The server has no way to rename a workspace: **a change of this attribute replaces the workspace**, and with it, one after the other, every resource that takes its `workspace` from this attribute.

### Optional

- `default_artifact_root` (String) Where the experiments of the workspace keep their artifacts: a URI with a scheme, such as `s3://bucket/prefix`, or an absolute path, without white space around it and without a fragment (a `#` with something after it). Unset, the workspace uses the artifact root of the server. A change is for the experiments that are created after it: an experiment keeps the location it was created with.
- `delete_mode` (String) What a destroy of this resource does with what the workspace holds, which a replacement is too. `RESTRICT`, the default, refuses to destroy a workspace that holds something. `SET_DEFAULT` moves everything to the workspace `default`. `CASCADE` deletes everything, for good. The roles of the workspace are deleted in each case. The setting exists only in Terraform: a change of it changes nothing on the server, and it has to be applied before the destroy it is for.
- `description` (String) Description of the workspace, at least one character. Leave the attribute out for a workspace without one: an empty string is an error. Removing it from the configuration empties the description on the server.

## Import

A workspace is imported by its name. It is in no workspace itself, so nothing
goes in front of the name.

```shell
# By the name of the workspace. A workspace is in no workspace, so the name
# stands alone.
terraform import mlflow_workspace.team_a team-a
```

`delete_mode` exists only in Terraform. After an import it is `RESTRICT`, so
that a configuration without the attribute plans nothing.
