---
page_title: "mlflow_gateway_budget_policy Resource - mlflow"
subcategory: ""
description: |-
  A budget policy of MLflow's AI Gateway: what the calls through the gateway may cost in a span of time, and what the server does when they cost more. A policy has no name, and any number of policies may have the same settings. Where the server runs MLflow's basic-auth app, only an administrator can manage budget policies.
---

# mlflow_gateway_budget_policy (Resource)

A budget policy of MLflow's AI Gateway: what the calls through the gateway may cost in a span of time, and what the server does when they cost more. A policy has no name, and any number of policies may have the same settings. Where the server runs MLflow's basic-auth app, only an administrator can manage budget policies.

## Example Usage

```terraform
# What the calls of one endpoint may cost in a day. Once they have cost that
# much, the server refuses the calls that follow until the day is over. It
# counts what the calls of an endpoint cost only with usage tracking, which
# the endpoint therefore has.
resource "mlflow_gateway_budget_policy" "chat_daily" {
  budget_amount  = 50
  duration_unit  = "DAYS"
  duration_value = 1
  target_scope   = "ENDPOINT"
  target_value   = mlflow_gateway_endpoint.chat.id
  budget_action  = "REJECT"
}

# And what the calls of all endpoints with usage tracking together may cost
# in a month before the server calls the webhooks that listen for it.
resource "mlflow_gateway_budget_policy" "monthly_alert" {
  budget_amount  = 1000
  duration_unit  = "MONTHS"
  duration_value = 1
  target_scope   = "GLOBAL"
  budget_action  = "ALERT"
}

resource "mlflow_gateway_endpoint" "chat" {
  name = "chat"

  models = [{
    model_definition_id = mlflow_gateway_model_definition.gpt_4o_mini.id
    linkage_type        = "PRIMARY"
  }]

  usage_tracking = true
  experiment_id  = mlflow_experiment.chat_usage.id
}

resource "mlflow_experiment" "chat_usage" {
  name = "chat-usage"
}

resource "mlflow_gateway_model_definition" "gpt_4o_mini" {
  name         = "gpt-4o-mini"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4o-mini"
}

resource "mlflow_gateway_secret" "openai" {
  name         = "openai"
  llm_provider = "openai"

  secret_value_wo = {
    api_key = var.openai_api_key
  }
  secret_value_wo_version = 1
}

variable "openai_api_key" {
  description = "API key the AI Gateway calls the models of OpenAI with."
  type        = string
  ephemeral   = true
  sensitive   = true
}
```

## What a policy counts

The server counts what a call costs only when the endpoint has
[`usage_tracking`](gateway_endpoint.md#usage-tracking). The calls of an endpoint
without it add nothing to any policy, so a policy for such an endpoint never
alerts, and refuses only with the amount `0`. The endpoint of the example
therefore has usage tracking and an experiment. The calls of a model that MLflow
has no price for add nothing either, with usage tracking or without.

A `REJECT` policy that is used up refuses the calls of every endpoint it is for,
with usage tracking or without. One with the scope `GLOBAL` or `WORKSPACE` that
other endpoints have used up refuses the calls of an endpoint without usage
tracking too.

## Scopes

`target_scope` says whose spending the policy counts. Not every release of MLflow
has every scope, and a server that lacks one is told so by the plan, in one
sentence, before anything is sent.

| `target_scope` | `target_value` | MLflow |
|---|---|---|
| `GLOBAL` | none | every supported release |
| `WORKSPACE` | none | every supported release |
| `ENDPOINT` | the `id` of an [endpoint](gateway_endpoint.md) | 3.15.0 or newer |
| `USER` | the name of a user | 3.16.0 or newer, with the basic-auth app |

The server does not check the name of a user. For an endpoint, take the id from
the resource, as the example does: Terraform then creates the endpoint first and
destroys the policy first.

MLflow deletes an endpoint that a policy is for and leaves the policy as it is.
Such a policy limits nothing, and no plan of the policy shows it: the server
returns it as it was. The destroy of an
[`mlflow_gateway_endpoint`](gateway_endpoint.md) warns with the policies it
leaves.

## No name

A budget policy has no name, and nothing about it is unique: any number of
policies can have the same settings, and each is known by its id alone. So no
create ever fails because a policy "is there already". Import a policy that
exists before the first apply, or the apply makes a second one beside it.

When the answer to a create is lost, the provider cannot tell which policy is its
own. The error then lists the policies that have exactly the settings of the
resource, each with the time it was created and its import command, and the
provider takes over none of them.

## Workspaces

On a server started with `--enable-workspaces` a budget policy lives in a
workspace, whatever its scope, and cannot move: a change of the workspace
replaces it. The guide [Workspaces](../guides/workspaces.md) has the rules, and
what a misspelt workspace does.

## Administrator rights

Under MLflow's basic-auth app every user can read the budget policies, and only
an administrator can create, change or delete one. The provider says so before it
sends anything when its user is not an administrator.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `budget_action` (String) What the server does once the budget is used up: with `ALERT` it calls the webhooks that listen for the event `BUDGET_POLICY` `EXCEEDED`, and with `REJECT` it refuses the calls that follow. The tested MLflow releases know `ALERT`, `REJECT`. Any other value is an error of the plan on a server of one of these releases; a newer server decides itself.
- `budget_amount` (Number) What may be spent in one span of time, in `budget_unit`: `0` or more. With `0` and the action `REJECT` the server refuses every call.
- `duration_unit` (String) Unit of the span of time the amount is for. The tested MLflow releases know `MINUTES`, `HOURS`, `DAYS`, `WEEKS`, `MONTHS`. Any other value is an error of the plan on a server of one of these releases; a newer server decides itself.
- `duration_value` (Number) Number of those units, `1` or more: `1` and `DAYS` make a budget for each day. At most `525600000` `MINUTES`, `8760000` `HOURS`, `365000` `DAYS`, `52000` `WEEKS` or `12000` `MONTHS`, about 1000 years each: MLflow stores a longer span too, and with one that goes beyond the year 9999 it counts neither for that policy nor for any that is created after it, without an error.
- `target_scope` (String) Whose spending counts: `GLOBAL` for all of it, `WORKSPACE` for that of the workspace, `ENDPOINT` for that of one endpoint, from MLflow 3.15.0 on, and `USER` for that of one user, from MLflow 3.16.0 on and with the basic-auth app. Any other value is an error of the plan on a server of a tested release; a newer server decides itself.

### Optional

- `budget_unit` (String) Unit of the amount; `USD` by default. The tested MLflow releases know `USD`. Any other value is an error of the plan on a server of one of these releases; a newer server decides itself. **Changing it replaces the budget policy**, because no update changes it.
- `target_value` (String) For the scope `ENDPOINT` the id of the endpoint, the `id` of a `mlflow_gateway_endpoint`; for the scope `USER` the name of the user, which the server does not check, of at most 255 characters: what a server on PostgreSQL stores. Required for these two scopes and not allowed for the others.
- `workspace` (String) Workspace the budget policy lives in, on a server that runs with workspaces, whatever its scope. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the budget policy.** A server without workspaces shows `default` and takes no other value.

### Read-Only

- `created_at` (Number) When the budget policy was created, in milliseconds since the Unix epoch.
- `id` (String) Id the server gave the budget policy, `bp-` and 32 hexadecimal digits. It is all that identifies the policy and what `terraform import` takes.

## Import

A budget policy is imported by its id: nothing else identifies one. On a server
that runs with workspaces the workspace can go in front; without it, the policy
is looked for in the workspace of the provider configuration. A server without workspaces takes
`default` in front, the one workspace it reports, and no other name.

```shell
# By the id of the budget policy. Nothing else identifies one: it has no name,
# and several policies can have the same settings.
terraform import mlflow_gateway_budget_policy.chat_daily bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_gateway_budget_policy.chat_daily team-a/bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35
```

The guide [Importing existing objects](../guides/importing.md) has the request
that lists the ids, import blocks and generated configuration.
