---
page_title: "Workspaces"
subcategory: ""
description: |-
  A workspace and what lives in it in one configuration, where an object lives on an MLflow server that runs with workspaces, what a change of the workspace does, and what the workspace attribute means on a server without them.
---

# Workspaces

On a server started with `--enable-workspaces` every experiment, registered model,
webhook, gateway secret, model definition, endpoint and budget policy lives in a
workspace, and under MLflow's basic-auth app so does every role and every
permission that a single user holds directly. An alias lives where its
registered model does, a model definition where its secret does, an endpoint
where its model definitions do, and the permissions and the assignments of a
role where the role does.

The workspace itself is the resource [`mlflow_workspace`](../resources/workspace.md).
Its page has what is about that resource alone: what a destroy does with what the
workspace holds, the workspace `default`, and what an administrator is needed for.
A workspace that somebody else manages is looked up with the data source
[`mlflow_workspace`](../data-sources/workspace.md), and
[`mlflow_workspaces`](../data-sources/workspaces.md) lists the workspaces the
server shows the provider's user.

## A workspace and what lives in it

One configuration creates a workspace and puts an experiment, a registered model,
a webhook and an endpoint of the AI Gateway with its budget into it. Each resource
takes its `workspace` from the workspace resource. That is what orders the apply,
and the destroy the other way round. The `workspace` of the provider block orders
nothing: a resource that takes its workspace from there is created beside the
workspace and not after it, and destroyed beside it.

```terraform
variable "openai_api_key" {
  description = "API key the AI Gateway calls the models of OpenAI with."
  type        = string
  ephemeral   = true
  sensitive   = true
}

resource "mlflow_workspace" "team_a" {
  name        = "team-a"
  description = "Models and experiments of team A."
}

resource "mlflow_experiment" "fraud" {
  name      = "fraud-detection"
  workspace = mlflow_workspace.team_a.name
}

resource "mlflow_registered_model" "fraud" {
  name      = "fraud-detection"
  workspace = mlflow_workspace.team_a.name
}

resource "mlflow_webhook" "deployments" {
  name      = "deployments"
  url       = "https://ci.example.com/hooks/mlflow"
  workspace = mlflow_workspace.team_a.name

  events = [
    { entity = "MODEL_VERSION_ALIAS", action = "CREATED" },
  ]
}

resource "mlflow_gateway_secret" "openai" {
  name         = "openai"
  llm_provider = "openai"
  workspace    = mlflow_workspace.team_a.name

  secret_value_wo = {
    api_key = var.openai_api_key
  }
  secret_value_wo_version = 1
}

resource "mlflow_gateway_model_definition" "gpt_4o_mini" {
  name         = "gpt-4o-mini"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4o-mini"
  workspace    = mlflow_workspace.team_a.name
}

resource "mlflow_experiment" "chat_usage" {
  name      = "chat-usage"
  workspace = mlflow_workspace.team_a.name
}

resource "mlflow_gateway_endpoint" "chat" {
  name      = "chat"
  workspace = mlflow_workspace.team_a.name

  models = [
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o_mini.id
      linkage_type        = "PRIMARY"
    },
  ]

  usage_tracking = true
  experiment_id  = mlflow_experiment.chat_usage.id
}

resource "mlflow_gateway_budget_policy" "team_a_monthly" {
  budget_amount  = 500
  duration_unit  = "MONTHS"
  duration_value = 1
  target_scope   = "WORKSPACE"
  budget_action  = "ALERT"
  workspace      = mlflow_workspace.team_a.name
}
```

The budget policy is for everything the endpoints of the workspace spend. The
server counts what a call costs only for an endpoint with usage tracking, which
is why the endpoint has it, and an experiment for its traces.

`terraform destroy` removes all of it in one run: the objects first, the
workspace last. The two experiments and the webhook are then deleted and not
gone: MLflow keeps a deleted experiment until `mlflow gc`, and a deleted webhook
for good. The workspace is destroyed all the same: the provider has the server
move what is left, which holds nothing, to the workspace `default`, and says so
in a warning. Had the experiments held runs, the destroy of the experiments
would have been refused first, and after `force_destroy` that of the workspace:
[`delete_mode`](../resources/workspace.md#what-a-destroy-does) says what is to
become of data.

The same configuration can be applied and destroyed again and again. The
deleted experiments get names of their own from the destroy, and so does the
deleted webhook, so nothing of one round is in the way of the next:
[what counts as empty](../resources/workspace.md#what-counts-as-empty) has the
details.

## A workspace that is replaced or deleted

The name of a workspace cannot change. Another `name` replaces the workspace, and
every resource that takes its `workspace` from it is replaced with it, in the
order that works: the objects are destroyed in the old workspace, the old
workspace goes, the new one comes, and the objects are created there. What
[a change of the workspace](#a-change-of-the-workspace-replaces-the-object) means
for each resource holds here too.

When somebody deletes a workspace on the server, its resource is planned to be
created again. The resources of what lived in it are not: the server answers
every request for a workspace it does not have in the same way, whatever was
asked, so their plans fail with an error that says that the workspace is
missing. What the workspace held was deleted with it or moved to the workspace
`default`, as the delete said. Take each of those resources out of the state with
`terraform state rm <address>`. The next apply then creates the workspace and
the objects again; what was moved can be imported from the workspace `default`
instead.

The roles of the workspace are the exception. The server deletes them with the
workspace, whatever the delete said, and with them their permissions, their
assignments and the permissions that single users held there. They are read
without a workspace, so to an administrator the
[`mlflow_role`](../resources/role.md),
[`mlflow_role_permission`](../resources/role_permission.md),
[`mlflow_role_assignment`](../resources/role_assignment.md) and
[`mlflow_user_permission`](../resources/user_permission.md) resources of that
workspace read as gone: they leave the state by themselves and are planned to
be created again. A user who managed the workspace through a role lost that
role with it, and is refused where an administrator is told that they are gone:
[Compatibility](compatibility.md#without-administrator-rights) has the way on.

## Which workspace an object is in

The attribute `workspace` of a resource names it. Unset, it is the workspace of the
provider configuration, or the server's `default` workspace.

The state keeps the workspace, and the provider reads and changes the object there,
whatever the provider is configured for at that moment.

## A change of the workspace replaces the object

MLflow cannot move an object to another workspace. A change of `workspace`, or of
the provider's workspace while `workspace` is unset, therefore shows as a
replacement: the object is destroyed in the old workspace and a new one is created
in the new.

| Resource | What the replacement means |
|---|---|
| [`mlflow_experiment`](../resources/experiment.md) | The runs stay with the old experiment, which is destroyed. Refused while it holds data, unless `force_destroy` is `true`. |
| [`mlflow_registered_model`](../resources/registered_model.md) | The versions are removed with the old model, for good. Refused while it has a version, unless `force_destroy` is `true`. |
| [`mlflow_registered_model_alias`](../resources/registered_model_alias.md) | The new workspace needs a model of that name, with the version. |
| [`mlflow_webhook`](../resources/webhook.md) | A secret that is not in the configuration is lost. |
| [`mlflow_gateway_secret`](../resources/gateway_secret.md) | The new secret gets the value of the configuration. The model definitions of the old workspace are left without a secret. |
| [`mlflow_gateway_model_definition`](../resources/gateway_model_definition.md) | The new workspace needs the secret. Refused while an endpoint uses the old model definition. |
| [`mlflow_gateway_endpoint`](../resources/gateway_endpoint.md) | The new workspace needs the model definitions. Budget policies that stay behind are left for an endpoint that is gone. |
| [`mlflow_gateway_budget_policy`](../resources/gateway_budget_policy.md) | A policy for an endpoint needs the endpoint in the new workspace. |
| [`mlflow_role`](../resources/role.md) | The old role is deleted with its permissions, and taken from the users who hold it. What takes its `role_id` from the resource is updated in place after that: the permission is added to the new role, and the user is given it. |
| [`mlflow_user_permission`](../resources/user_permission.md) | The permission is revoked in the old workspace and granted in the new one, where it gives something only for an object of that workspace. |

To keep an object where it is, name its workspace in the resource.

**A change of the provider's workspace reaches every object that names none.** When
the server does not have that workspace, as with a misspelt `MLFLOW_WORKSPACE`, the
plan fails: the apply would destroy the objects and then fail to create them. A
workspace that a resource names itself is not checked in the plan, because it may be
one that the same apply creates.

When the workspace of the state no longer exists on the server, reading the object is
an error and nothing is removed from the state:
[a workspace that is deleted](#a-workspace-that-is-replaced-or-deleted) has the way on.

## On a server without workspaces

Such a server reports the workspace `default` for everything it holds, and that is
what `workspace` shows. The attribute may be set to `default` there, as a
configuration does that Terraform generated from an import, and an import ID may
have `default` in front, where an ID has a workspace on a server with workspaces.
Either selects nothing. Any other name is an error.

## Who may work in a workspace

With MLflow's basic-auth app, a user who is not an administrator needs a role in
the workspace, and the workspace itself is created, changed and deleted by an
administrator alone. [Access management](access-management.md) brings a team
into a workspace in one configuration, with its role, its users and what each
may do, and says who can apply what.
[Compatibility](compatibility.md#without-administrator-rights) has what a user
without administrator rights can manage of the other resources.

A workspace that is deleted takes its roles along, and with them what its users
could do there.
