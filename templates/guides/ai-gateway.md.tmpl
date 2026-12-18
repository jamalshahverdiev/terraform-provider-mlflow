---
page_title: "AI Gateway"
subcategory: ""
description: |-
  A whole configuration for MLflow's AI Gateway, what the server has to be started with, the order in which its objects change, and when a change reaches the calls.
---

# AI Gateway

MLflow's AI Gateway puts the server between applications and the providers of
models. An application calls an endpoint of the server. The server routes the
call to a model definition and calls the provider of that model with a secret
that it keeps. A budget policy limits what the calls may cost.

| Object | Resource | Data source |
|---|---|---|
| The credentials of a provider of models | [`mlflow_gateway_secret`](../resources/gateway_secret.md) | [`mlflow_gateway_secret`](../data-sources/gateway_secret.md) |
| A model of a provider | [`mlflow_gateway_model_definition`](../resources/gateway_model_definition.md) | [`mlflow_gateway_model_definition`](../data-sources/gateway_model_definition.md) |
| What applications call | [`mlflow_gateway_endpoint`](../resources/gateway_endpoint.md) | [`mlflow_gateway_endpoint`](../data-sources/gateway_endpoint.md) |
| What the calls may cost | [`mlflow_gateway_budget_policy`](../resources/gateway_budget_policy.md) | |

## One configuration

An endpoint that sends four of five calls to one model and the fifth to another,
goes on to the second when the first fails, traces every call to an experiment,
and is refused once its calls have cost 50 dollars in a day:

```terraform
variable "openai_api_key" {
  description = "API key the AI Gateway calls the models of OpenAI with."
  type        = string
  ephemeral   = true
  sensitive   = true
}

resource "mlflow_gateway_secret" "openai" {
  name         = "openai"
  llm_provider = "openai"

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
}

resource "mlflow_gateway_model_definition" "gpt_4o" {
  name         = "gpt-4o"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4o"
}

resource "mlflow_experiment" "chat_usage" {
  name = "chat-usage"
}

resource "mlflow_gateway_endpoint" "chat" {
  name = "chat"

  models = [
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o_mini.id
      linkage_type        = "PRIMARY"
      weight              = 0.8
    },
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o.id
      linkage_type        = "PRIMARY"
      weight              = 0.2
    },
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o.id
      linkage_type        = "FALLBACK"
      fallback_order      = 1
    },
  ]

  routing_strategy = "REQUEST_BASED_TRAFFIC_SPLIT"
  fallback = {
    strategy = "SEQUENTIAL"
  }

  usage_tracking = true
  experiment_id  = mlflow_experiment.chat_usage.id
}

resource "mlflow_gateway_budget_policy" "chat_daily" {
  budget_amount  = 50
  duration_unit  = "DAYS"
  duration_value = 1
  target_scope   = "ENDPOINT"
  target_value   = mlflow_gateway_endpoint.chat.id
  budget_action  = "REJECT"
}
```

Every object takes the id it needs from the resource that has it, so one apply
creates them in their order and one destroy removes them in the reverse one. An
application then calls the endpoint through the server, at
`/gateway/chat/mlflow/invocations` under the address of the server.

The budget policy counts what the calls of the endpoint cost because the endpoint
has `usage_tracking`: the calls of an endpoint without it add nothing to any
policy. A policy for one endpoint needs MLflow 3.15.0 or newer. On 3.14.0 write
the scope `GLOBAL` or `WORKSPACE` without `target_value`, which counts the calls
of every endpoint, or of every endpoint of the workspace, and not of this one
alone.

Once the endpoint was called, its experiment holds the traces of the calls, and
is destroyed only with `force_destroy = true`; see
[`mlflow_experiment`](../resources/experiment.md).

## The server

The gateway needs a database as the backend store and must not be switched off;
the guide [Compatibility](compatibility.md) has what each object needs, and the
release each scope of a budget policy starts with. Two things are set where the
server is started:

- The passphrase that the values of the secrets are encrypted under. See
  [The key of the server](../resources/gateway_secret.md#the-key-of-the-server).
- From MLflow 3.17.0 on, which addresses a secret may name in the `api_base` of
  its `auth_config`. By default the server takes only an `https` address whose
  host resolves to a public IP address. A model that you host yourself needs
  `MLFLOW_GATEWAY_API_BASE_ALLOWED_SCHEMES`, such as `http,https`, for plain
  `http`, and `MLFLOW_GATEWAY_API_BASE_ALLOW_PRIVATE_IPS`, set to `true`, for an
  address of your own network.

## The order of things

Terraform orders what it does by the references between the resources. That is
right for a create and for a destroy of everything. Where one object is replaced
or leaves the configuration while the others stay, the server has a say:

- **A secret is replaced.** MLflow deletes a secret that model definitions use.
  See [Replacement and model definitions](../resources/gateway_secret.md#replacement-and-model-definitions).
- **An endpoint is replaced.** MLflow deletes an endpoint that a budget policy is
  for. See [What replaces an endpoint](../resources/gateway_endpoint.md#what-replaces-an-endpoint).
- **A model definition leaves an endpoint.** MLflow does not delete a model
  definition that an endpoint routes to. Both Terraform and OpenTofu destroy what
  left a configuration before they update what referred to it. So when a model
  definition is taken out of `models` and out of the configuration in one change,
  its delete arrives while the endpoint still routes to it: the apply fails with
  the name of the endpoint, and changes nothing.

For the third, two applies always work: first the endpoint without the model,
then the configuration without the model definition. After an apply that failed
in this way, put the model definition back into the configuration for the first
of the two.

One line in the model definition lets a single apply do both, because the
endpoint is then updated first:

```hcl
resource "mlflow_gateway_model_definition" "gpt_4o" {
  # ...
  lifecycle {
    create_before_destroy = true
  }
}
```

The line has to be applied while the model definition is still in the
configuration. Terraform and OpenTofu keep it in the state, and read it from there
for a resource that left the configuration: written together with the removal,
or after the apply that failed, it changes nothing.

The same line lets a model definition be replaced under an endpoint, which only
another `workspace` or the `-replace` option asks for; the new one then needs
another `name`. Terraform passes `create_before_destroy` on to what the resource
depends on, which is its secret: a replacement of that secret then needs another
`name` as well.

## When a change reaches the calls

The server keeps what an endpoint is called with for a minute, under the name of
the endpoint: its models, and the values of their secrets. No plan shows that.

- After a change of the value of a secret, the calls of an endpoint that was
  called before go out with the old value for up to a minute.
- An endpoint that was renamed is answered under the name it had as well, for
  up to a minute. One that was destroyed is not.
