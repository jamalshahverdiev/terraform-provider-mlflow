---
page_title: "Importing existing objects"
subcategory: ""
description: |-
  How to bring experiments, registered models, aliases, webhooks, the objects of the AI Gateway, workspaces, users, roles, their permissions and their holders that already exist under Terraform: the ids, import blocks, generated configuration, and what to look at afterwards.
---

# Importing existing objects

Everything this provider manages can be imported. The provider never takes over
an object on its own. Where the name of an experiment, a registered model, an
alias, a gateway secret, a model definition, an endpoint, a workspace, a user or a role is taken, the create fails, and the
error gives the import command for the object that holds it. So does the create of a permission that its role has already, of the assignment of a role that the user holds already, and of a permission that a single user holds already. The command is missing where the provider's user may not read
that object, which on a server with workspaces is so for what other users created.

**Import a webhook and a budget policy before the first apply.** Neither has a name
that is unique, so nothing fails when one is there already: the apply creates a second
one, and the server calls the receiver of the webhook twice.

## The id of each object

| Resource | Id | Example |
|---|---|---|
| [`mlflow_experiment`](../resources/experiment.md) | the id of the experiment | `12` |
| [`mlflow_registered_model`](../resources/registered_model.md) | the name of the model | `fraud-detection` |
| [`mlflow_registered_model_alias`](../resources/registered_model_alias.md) | the name of the model and the alias | `fraud-detection/champion` |
| [`mlflow_webhook`](../resources/webhook.md) | the id of the webhook, a UUID | `3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35` |
| [`mlflow_gateway_secret`](../resources/gateway_secret.md) | the id of the secret | `s-3f2b8c1e5d474a9b8e069c1d2f7a4b35` |
| [`mlflow_gateway_model_definition`](../resources/gateway_model_definition.md) | the id of the model definition | `d-3f2b8c1e5d474a9b8e069c1d2f7a4b35` |
| [`mlflow_gateway_endpoint`](../resources/gateway_endpoint.md) | the id of the endpoint | `e-3f2b8c1e5d474a9b8e069c1d2f7a4b35` |
| [`mlflow_gateway_budget_policy`](../resources/gateway_budget_policy.md) | the id of the budget policy | `bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35` |
| [`mlflow_workspace`](../resources/workspace.md) | the name of the workspace | `team-a` |
| [`mlflow_user`](../resources/user.md) | the name of the user | `alice` |
| [`mlflow_role`](../resources/role.md) | the id of the role, a number | `5` |
| [`mlflow_role_permission`](../resources/role_permission.md) | the id of the role, the type and the pattern | `5/registered_model/fraud-detection` |
| [`mlflow_role_assignment`](../resources/role_assignment.md) | the id of the role and the name of the user | `5/alice` |
| [`mlflow_user_permission`](../resources/user_permission.md) | the name of the user, the type and the pattern | `alice/experiment/12` |

The MLflow UI shows the id of an experiment in the address of its page. MLflow's
own command lists all of them:

```shell
mlflow experiments search
```

The id of a webhook comes from MLflow's Python client, which returns them in pages.
Several webhooks can have one name, so look at the address as well:

```shell
python -c 'from mlflow import MlflowClient
token, more = None, True
while more:
    page = MlflowClient().list_webhooks(page_token=token)
    for hook in page:
        print(hook.webhook_id, hook.name, hook.url)
    token = page.token
    more = bool(token)'
```

Both read the same environment variables as the provider, `MLFLOW_TRACKING_URI`
and the others. On a server with workspaces they show one workspace, the one in
`MLFLOW_WORKSPACE`, or else `default`.

The ids of the objects of the AI Gateway come from the API of the server, which
lists each kind with one request. Each entry has its id, and its name where it
has one:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/gateway/secrets/list"
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/gateway/model-definitions/list"
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/gateway/endpoints/list"
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/gateway/budgets/list"
```

On a server with workspaces the requests show the default workspace, and another
one with the header `X-MLFLOW-WORKSPACE: <name>`.

## Workspaces

On a server that runs with workspaces the id of everything that lives in a
workspace can have the name of that workspace
in front: `team-a/12`, `team-a/fraud-detection`,
`team-a/fraud-detection/champion`, `team-a/s-3f2b8c1e5d474a9b8e069c1d2f7a4b35`. Without it, the object is looked for in the
workspace of the provider configuration. A role is the exception: its id finds
it in whatever workspace it is, `workspace` in the state is the one the server
names for it, and a workspace in front is only checked against that one. A
workspace and a user are in no
workspace, and their ids take nothing in front: the name of a user may have a
slash in it, and all of the id is read as the name. The ids of a permission of a
role and of an assignment take nothing in front either: both are in the
workspace of their
role. After an import with a workspace in
front, or of a role that is in another workspace than the provider's, set
`workspace` in the resource to that name: otherwise the next plan
wants to replace the object with one in the provider's workspace.

On a server without workspaces, leave it out, or write `default`: that is the
one workspace such a server reports, and with it in front an import makes the
state that the id alone makes. Any other name in front is an error there. One ID
needs it: that of an
[`mlflow_user_permission`](../resources/user_permission.md#import) whose pattern
has a slash, because an ID of more than three parts always starts with a
workspace.

The workspace itself is an [`mlflow_workspace`](../resources/workspace.md),
imported by its name. The data source
[`mlflow_workspaces`](../data-sources/workspaces.md) lists the ones the server
shows the provider's user:

```terraform
import {
  to = mlflow_workspace.team_a
  id = "team-a"
}
```

## With import blocks

An import block is part of the configuration, so the import shows in the plan
before anything happens:

```terraform
import {
  to = mlflow_experiment.fraud
  id = "12"
}

import {
  to = mlflow_registered_model.fraud
  id = "fraud-detection"
}

import {
  to = mlflow_registered_model_alias.champion
  id = "fraud-detection/champion"
}

import {
  to = mlflow_webhook.deployments
  id = "3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35"
}

import {
  to = mlflow_gateway_secret.openai
  id = "s-3f2b8c1e5d474a9b8e069c1d2f7a4b35"
}

import {
  to = mlflow_gateway_model_definition.gpt_4o_mini
  id = "d-3f2b8c1e5d474a9b8e069c1d2f7a4b35"
}

import {
  to = mlflow_gateway_endpoint.chat
  id = "e-3f2b8c1e5d474a9b8e069c1d2f7a4b35"
}

import {
  to = mlflow_gateway_budget_policy.monthly_alert
  id = "bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35"
}
```

Terraform can write the resources for them. The file must not exist yet:

```shell
terraform plan -generate-config-out=generated.tf
```

Then, before the apply:

1. Edit `generated.tf`. Replace names and ids that are written out with
   references, such as `name = mlflow_registered_model.fraud.name` in the alias,
   `secret_id = mlflow_gateway_secret.openai.id` in the model definition and
   `model_definition_id = mlflow_gateway_model_definition.gpt_4o_mini.id` in the
   endpoint, so that Terraform knows the order.
2. On a server with workspaces, delete the line `artifact_location` of each
   experiment. The server chooses the location there and the provider refuses
   the attribute, so the command above ends with an error that says so. The file
   is written all the same.
3. Give each gateway secret its value. No server returns one, so the file has
   `secret_value_wo = null` and `secret_value_wo_version = null`, and the command
   above ends with an error that says that both are required. The file is written
   all the same. Put the map of the value and a number in their place.
4. Run `terraform plan` again. It should show imports and nothing to add or
   destroy, and one change for each gateway secret: its
   `secret_value_wo_version`. The apply sends the value of the configuration,
   which replaces the one the server has.
5. Run `terraform apply`. The import blocks can be removed afterwards.

An experiment can be imported by its name, with the data source that looks it up.
Add the tags it has to the resource, or the apply removes them:

```terraform
data "mlflow_experiment" "churn" {
  name = "churn-model"
}

import {
  to = mlflow_experiment.churn
  id = data.mlflow_experiment.churn.id
}

resource "mlflow_experiment" "churn" {
  name = "churn-model"
}
```

## With the command

The resource has to be in the configuration first. Each command changes the state
at once, without a plan:

```shell
terraform import mlflow_experiment.fraud 12
terraform import mlflow_registered_model.fraud fraud-detection
terraform import mlflow_registered_model_alias.champion fraud-detection/champion
terraform import mlflow_webhook.deployments 3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35
terraform import mlflow_gateway_secret.openai s-3f2b8c1e5d474a9b8e069c1d2f7a4b35
terraform import mlflow_gateway_model_definition.gpt_4o_mini d-3f2b8c1e5d474a9b8e069c1d2f7a4b35
terraform import mlflow_gateway_endpoint.chat e-3f2b8c1e5d474a9b8e069c1d2f7a4b35
terraform import mlflow_gateway_budget_policy.monthly_alert bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35
```

## Users

A user of MLflow's basic-auth app is imported by its name. The server lists
them, with what else it knows of each:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/2.0/mlflow/users/list"
```

Whether the import leaves the password of the account alone is decided by the
configuration. Without `password_wo` the user keeps the password it has, and
the provider never sends one:

```terraform
import {
  to = mlflow_user.alice
  id = "alice"
}

resource "mlflow_user" "alice" {
  username = "alice"
}
```

With `password_wo` and `password_wo_version` in the resource, the first apply
sets that password, and the one the account had is gone. For an administrator,
`is_admin = true` belongs in the resource before the first apply: without it
the plan takes the rights away. [`mlflow_user`](../resources/user.md#import) has
the rest, and what holds for the user the provider itself logs in as.


## Roles and their permissions

A role of MLflow's basic-auth app is imported by its id, a number, and a
permission by the id of its role, its type and its pattern. The server lists the
roles of a workspace, each with its id and its permissions, and on a server
without workspaces the workspace is `default`:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/roles/list?workspace=team-a"
```

The list also has the roles `__user_<id>__`, in which the server keeps what a
single user holds directly. Those are not imported as roles. A role keeps the
users who hold it through an import, and nothing of them shows in its state.

```terraform
import {
  to = mlflow_role.analysts
  id = "5"
}

import {
  to = mlflow_role_permission.read_experiments
  id = "5/experiment/*"
}
```

A role cannot be imported by its name, but the data source
[`mlflow_role`](../data-sources/role.md) finds its id by its name, also for the
roles `admin` and `user` that the server made with a workspace:

```terraform
data "mlflow_role" "member" {
  name      = "user"
  workspace = "team-a"
}

import {
  to = mlflow_role.member
  id = data.mlflow_role.member.id
}

resource "mlflow_role" "member" {
  name        = "user"
  workspace   = "team-a"
  description = data.mlflow_role.member.description
}
```

The `permissions` of the data source are what the role lets, each of them an
`mlflow_role_permission` that is imported by the id of the role, its type and its
pattern. A permission that is not imported stays on the server as it is.
[`mlflow_role`](../resources/role.md#import) and
[`mlflow_role_permission`](../resources/role_permission.md#import) have the rest.

## Who holds a role, and what a single user holds

The server lists the roles of a user, each with its id, its workspace and its
permissions:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/users/roles/list?username=alice"
```

Each role in that list that somebody gave the user is an
[`mlflow_role_assignment`](../resources/role_assignment.md#import), imported by
the id of the role and the name of the user, such as `5/alice`. That import
needs an administrator.

Each permission of the role `__user_<id>__` in it that is named after the `id`
of the user is one that the user holds directly, and an
[`mlflow_user_permission`](../resources/user_permission.md#import), imported
by the name of the user, the type and the pattern, such as
`alice/experiment/12`, with the workspace of that role in front on a server
with workspaces. The server gives such a permission, `MANAGE`, to whoever
creates an experiment, a registered model or an object of the AI Gateway, so a
user has one for everything it created. To manage one of those, import it: a
create is told that the user holds a permission for the object already.

```terraform
import {
  to = mlflow_role_assignment.alice_analyst
  id = "5/alice"
}

import {
  to = mlflow_user_permission.alice_experiment
  id = "team-a/alice/experiment/12"
}
```

The name of the user is written in two ways in these IDs. In the ID of an
assignment, as in that of an [`mlflow_user`](../resources/user.md#import), it
comes last and is taken as it is, a `/` in it included. In the ID of a
permission it comes first, where a `/` ends a part: there a `/` of the name is
written `%2F` and a `%` is written `%25`, and nowhere else. The commands that
the errors of the provider print have each name in the form its ID takes.

## What to look at after an import

- **What the configuration leaves out is removed by the next apply**: every tag whose
  key does not start with `mlflow.`, and the description of a registered model or a
  webhook. The plan shows them with a minus. Copy them from there into the
  configuration before you apply, or let Terraform generate it.
- **`force_destroy` is `false`**, whatever the object holds. Setting it to `true`
  shows as a change that touches only the state.
- **Tags under `mlflow.`**, such as the description of an experiment in the UI,
  are not in the state and not in a generated configuration. Those that you write
  into the configuration are planned as an addition once.
- **The location of an experiment** cannot change. Leave `artifact_location` out,
  or write exactly what the server has: any other value plans a replacement.
- **A deleted experiment** can be imported, and the next apply restores it. See
  [Experiments and soft delete](experiments-and-soft-delete.md).
- **The secret of a webhook** is not imported, and nothing says whether there is
  one. See [Secrets](secrets.md).
- **The password of a user** is not imported, and stays as it is for as long
  as the configuration has none. With one in the configuration, the first apply
  sets it. See [Users](#users).
- **The value of a gateway secret** is not imported either, and the first apply
  after the import sends the one of the configuration. The plan shows that as a
  change of `secret_value_wo_version`. See [Secrets](secrets.md#after-an-import).
- **An endpoint with usage tracking** names an experiment. One that was created
  with MLflow's defaults has the experiment `gateway/<name>`, which the server
  made for it: write its id into `experiment_id`, or import it as an
  `mlflow_experiment` and refer to that.
- **A prompt** lives in the model registry next to the registered models and is
  refused.

If the plan shows a replacement after an import, stop and compare: the
configuration says something that the server cannot change on the object.

## OpenTofu

Everything here works with `tofu` in place of `terraform`. The errors of the
provider always spell the command `terraform import`; the arguments are the same.
