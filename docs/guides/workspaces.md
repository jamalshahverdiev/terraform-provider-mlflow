---
page_title: "Workspaces"
subcategory: ""
description: |-
  Where an object lives on an MLflow server that runs with workspaces, what a change of the workspace does, and what the workspace attribute means on a server without them.
---

# Workspaces

On a server started with `--enable-workspaces` every experiment, registered model,
webhook, gateway secret, model definition, endpoint and budget policy lives in a
workspace. An alias lives where its registered model does, a model definition
where its secret does, and an endpoint where its model definitions do.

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

To keep an object where it is, name its workspace in the resource.

**A change of the provider's workspace reaches every object that names none.** When
the server does not have that workspace, as with a misspelt `MLFLOW_WORKSPACE`, the
plan fails: the apply would destroy the objects and then fail to create them. A
workspace that a resource names itself is not checked in the plan, because it may be
one that the same apply creates.

When the workspace of the state no longer exists on the server, reading the object is
an error and nothing is removed from the state.

## On a server without workspaces

Such a server reports the workspace `default` for everything it holds, and that is
what `workspace` shows. The attribute may be set to `default` there, as a
configuration does that Terraform generated from an import. Any other name is an
error.

## Who may work in a workspace

With MLflow's basic-auth app, a user who is not an administrator needs a role in the
workspace.
[Compatibility](compatibility.md#without-administrator-rights) says how to get one
and what such a user can manage.
