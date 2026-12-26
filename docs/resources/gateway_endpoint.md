---
page_title: "mlflow_gateway_endpoint Resource - mlflow"
subcategory: ""
description: |-
  An endpoint of MLflow's AI Gateway: the name under which applications call a model through the server, and the model definitions it routes those calls to. Everything changes in place but the workspace, and the removal of the routing strategy or of the experiment.
---

# mlflow_gateway_endpoint (Resource)

An endpoint of MLflow's AI Gateway: the name under which applications call a model through the server, and the model definitions it routes those calls to. Everything changes in place but the workspace, and the removal of the routing strategy or of the experiment.

## Example Usage

```terraform
# An endpoint that shares its calls between two models, goes on to a third
# when one of them fails, and traces every call to an experiment of this
# configuration.
resource "mlflow_gateway_endpoint" "chat" {
  name = "chat"

  models = [
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o_mini.id
      linkage_type        = "PRIMARY"
      weight              = 0.7
    },
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o.id
      linkage_type        = "PRIMARY"
      weight              = 0.3
    },
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4_1_mini.id
      linkage_type        = "FALLBACK"
      fallback_order      = 1
    },
  ]

  routing_strategy = "REQUEST_BASED_TRAFFIC_SPLIT"
  fallback = {
    strategy     = "SEQUENTIAL"
    max_attempts = 1
  }

  usage_tracking = true
  experiment_id  = mlflow_experiment.chat_usage.id

  tags = {
    team = "platform"
  }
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

resource "mlflow_gateway_model_definition" "gpt_4o" {
  name         = "gpt-4o"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4o"
}

resource "mlflow_gateway_model_definition" "gpt_4_1_mini" {
  name         = "gpt-4.1-mini"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4.1-mini"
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

## Models

Each element of `models` is a [model definition](gateway_model_definition.md) and
what the endpoint does with it. Take `model_definition_id` from the resource, as
the example does: Terraform then creates the model definitions first and destroys
them last.

- A `PRIMARY` model takes its share of the calls, by its `weight` among the
  weights of the primary models. The server does not check the weights: they need
  not add up to anything. An endpoint needs at least one: the server stores an
  endpoint that has only fallbacks, and answers every call of it with an error.
- A `FALLBACK` model is tried when a primary model fails, the one with the lowest
  `fallback_order` first. `fallback` says how many of them the server tries; an
  endpoint without that attribute tries them all.
- One model definition can be in the list once as `PRIMARY` and once as
  `FALLBACK`.

The server keeps no order of the models, so the order of the list means nothing,
and a change of the order alone plans nothing. The state then keeps the order the
models were last written in, so an index such as `models[0]` is not tied to the
order of the configuration. The server keeps a weight as a 32-bit float.
`weight = 1 / 3` is stored as `0.33333334`, which is the same weight to the
provider, and plans nothing either.

The guide [AI Gateway](../guides/ai-gateway.md#the-order-of-things) says what
Terraform does when a model definition of an endpoint is replaced or leaves the
configuration, which needs a word in the configuration.

## Usage tracking

With usage tracking the server traces every call of the endpoint to an
experiment. In MLflow's own API it is switched on unless a request says
otherwise, and an endpoint that is created without an experiment then gets one
that the server finds or makes itself, named `gateway/<name of the endpoint>`.
The endpoint does not own that experiment. It keeps its name when the endpoint is
renamed, it stays behind when the endpoint is deleted, the next endpoint of that
name takes it over, and an experiment of that name that was there before, deleted
or not, is taken as it is.

This provider never lets the server do that. `usage_tracking` is `false` unless
the configuration says `true`, and `true` needs `experiment_id`: an experiment of
your own, such as an [`mlflow_experiment`](experiment.md) of the same
configuration. So every object is in a Terraform state, and a destroy leaves
nothing behind.

The server keeps the experiment of an endpoint when usage tracking is switched
off, and has no request that takes it away:

| Change | Plan |
|---|---|
| `usage_tracking` to `false`, `experiment_id` kept | update in place |
| another `experiment_id` | update in place |
| `experiment_id` removed | **replacement** |

## What replaces an endpoint

Everything changes in place but three things: the `workspace`, and the removal of
`routing_strategy` or of `experiment_id`, which the server cannot take away from
an endpoint. The new endpoint has another `id`.

MLflow deletes an endpoint that a [budget policy](gateway_budget_policy.md) is
for, and leaves the policy as it is, for an endpoint that is gone. A policy that
takes its `target_value` from this resource gets the new id in the same apply. In
between it limits nothing, and the destroy of the old endpoint warns with the
policies it left. A replacement that changes `name` can avoid the gap, with
`create_before_destroy = true` in a `lifecycle` block of the endpoint.

## Workspaces

On a server started with `--enable-workspaces` an endpoint lives in a workspace,
the one of its model definitions. Give it an experiment of that workspace too:
the server takes the id of any experiment it has, whatever workspace that is in.
An endpoint cannot move: a change of the workspace replaces it. The guide
[Workspaces](../guides/workspaces.md) has the rules, and what a misspelt workspace
does.

## Without administrator rights

Under MLflow's basic-auth app a user who is not an administrator manages the
endpoints it created, and can route them only to model definitions that it may
use. The guide
[Compatibility](../guides/compatibility.md#without-administrator-rights) says what
such a user can do with those of others.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `models` (Attributes List) Model definitions the endpoint routes to, each once for a `linkage_type` at most, and at least one of them as `PRIMARY`. The order of the list means nothing to the server, and a change of the order alone plans nothing. (see [below for nested schema](#nestedatt--models))
- `name` (String) Name of the endpoint, unique in its workspace and a part of the address it is called at: 1 to 255 characters, which is what a server on PostgreSQL stores, of letters from `a` to `z` in either case, digits and `.`, `_`, `-`.

### Optional

- `experiment_id` (String) Id of the experiment the calls are traced to, a number: the `id` of a `mlflow_experiment`. Name an experiment of the workspace of the endpoint; the server does not check that. It keeps the experiment while usage tracking is switched off. **Removing it replaces the endpoint**, because no update takes it away.
- `fallback` (Attributes) How the endpoint goes on to its `FALLBACK` models: the strategy, and how many of them it tries. The server tries the fallbacks of an endpoint without it too, all of them. (see [below for nested schema](#nestedatt--fallback))
- `routing_strategy` (String) How the calls are shared among the primary models. The tested MLflow releases know `REQUEST_BASED_TRAFFIC_SPLIT`. Any other value is an error of the plan on a server of one of these releases; a newer server decides itself. **Removing it replaces the endpoint**, because no update takes it away.
- `tags` (Map of String) Tags of the endpoint. A key has 1 to 250 characters, of letters, digits and `_`, `-`, `.`, space, `:`, `/`. A value has at most 5000 characters, which is what a server on PostgreSQL stores, and may be empty.
- `usage_tracking` (Boolean) Whether the server traces the calls of the endpoint to an experiment. `false` by default, unlike in MLflow's own API. `true` needs `experiment_id`. The server counts what the calls cost only with usage tracking: without it they add nothing to any budget policy.
- `workspace` (String) Workspace the endpoint lives in, on a server that runs with workspaces: the one of its model definitions. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the endpoint.** A server without workspaces shows `default` and takes no other value.

### Read-Only

- `created_at` (Number) When the endpoint was created, in milliseconds since the Unix epoch.
- `id` (String) Id the server gave the endpoint, `e-` and 32 hexadecimal digits. It is what a budget policy names and what `terraform import` takes.

<a id="nestedatt--models"></a>
### Nested Schema for `models`

Required:

- `linkage_type` (String) `PRIMARY` for a model that takes its share of the calls, or `FALLBACK` for one that is tried when a primary model fails.
- `model_definition_id` (String) Id of a model definition of the same workspace: the `id` of a `mlflow_gateway_model_definition`.

Optional:

- `fallback_order` (Number) Place of a fallback among the fallbacks: the lowest number is tried first, and a fallback without one last. A number of 32 bits.
- `weight` (Number) Share of the calls among the primary models, `0` or more; `1` by default. The server keeps a 32-bit float, and a number that is too large for one is an error.


<a id="nestedatt--fallback"></a>
### Nested Schema for `fallback`

Required:

- `strategy` (String) The tested MLflow releases know `SEQUENTIAL`: one fallback after the other. Any other value is an error of the plan on a server of one of these releases; a newer server decides itself.

Optional:

- `max_attempts` (Number) How many fallbacks are tried at most, `1` or more. Unset, all of them are.

## Import

An endpoint is imported by its id. On a server that runs with workspaces the
workspace can go in front; without it, the endpoint is looked for in the
workspace of the provider configuration. A server without workspaces takes
`default` in front, the one workspace it reports, and no other name.

```shell
# By the id of the endpoint.
terraform import mlflow_gateway_endpoint.chat e-3f2b8c1e5d474a9b8e069c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_gateway_endpoint.chat team-a/e-3f2b8c1e5d474a9b8e069c1d2f7a4b35
```

After an import the plan is empty for a configuration that says what the server
has, in whatever order it lists the models. That includes `usage_tracking = true`
and the `experiment_id` of an endpoint that was created with MLflow's defaults:
the experiment `gateway/<name>` can be imported as an
[`mlflow_experiment`](experiment.md) too, or the endpoint be given another one.

The guide [Importing existing objects](../guides/importing.md) has the request
that lists the ids, import blocks and generated configuration.
