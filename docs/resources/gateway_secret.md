---
page_title: "mlflow_gateway_secret Resource - mlflow"
subcategory: ""
description: |-
  A secret of MLflow's AI Gateway: the credentials of a provider of models, such as an API key, which the server keeps encrypted and uses when it calls a model. A model definition names the secret it is called with. The value is write-only: it is sent to the server and is in no plan and no state.
---

# mlflow_gateway_secret (Resource)

A secret of MLflow's AI Gateway: the credentials of a provider of models, such as an API key, which the server keeps encrypted and uses when it calls a model. A model definition names the secret it is called with. The value is write-only: it is sent to the server and is in no plan and no state.

## Example Usage

```terraform
# The API key the server calls the models of one provider with.
resource "mlflow_gateway_secret" "openai" {
  name         = "openai"
  llm_provider = "openai"

  # The value is sent to the server and is kept in no plan and no state. To
  # send another one, change the number together with the value.
  secret_value_wo = {
    api_key = var.openai_api_key
  }
  secret_value_wo_version = 1
}

# Credentials of several parts, and what the provider of models needs
# besides them, which is no secret.
resource "mlflow_gateway_secret" "bedrock" {
  name         = "bedrock"
  llm_provider = "bedrock"

  secret_value_wo = {
    aws_access_key_id     = var.aws_access_key_id
    aws_secret_access_key = var.aws_secret_access_key
  }
  secret_value_wo_version = 1

  auth_config = {
    auth_mode       = "access_keys"
    aws_region_name = "eu-central-1"
  }
}

variable "openai_api_key" {
  description = "API key the AI Gateway calls the models of OpenAI with."
  type        = string
  ephemeral   = true
  sensitive   = true
}

variable "aws_access_key_id" {
  description = "Id of the access key the AI Gateway calls Amazon Bedrock with."
  type        = string
  ephemeral   = true
  sensitive   = true
}

variable "aws_secret_access_key" {
  description = "Secret access key that belongs to the id."
  type        = string
  ephemeral   = true
  sensitive   = true
}
```

## The value

`secret_value_wo` is a write-only attribute. Terraform passes it to the provider
and keeps it in no plan and no state, so its values can come from ephemeral
variables or an ephemeral resource. The price is that Terraform cannot compare
it with anything. `secret_value_wo_version` stands for it: a number that you
choose, and that is in the plan and in the state.

- To set another value, change `secret_value_wo` and `secret_value_wo_version`
  together. The change of the number is what sends the value.
- A change of `secret_value_wo` alone does nothing, and no plan shows it.
- The map is sent as a whole. A key that is no longer in it is gone from the
  server after the next change of the number.
- An endpoint that was called before goes on with the old value for up to a
  minute; see [When a change reaches the calls](../guides/ai-gateway.md#when-a-change-reaches-the-calls).

The guide [Secrets](../guides/secrets.md) has the pattern with a variable and
with a secret store. Every release of Terraform and OpenTofu that this provider
supports has write-only attributes.

**The server never returns the value.** It returns each value masked, and the
provider keeps nothing of that either: the mask of a value of eight characters
is seven of them. What the state has is `secret_value_keys`, the names of the
keys. When somebody replaces the value on the server, no plan can show it; when
the new value has other keys, `secret_value_keys` shows those after the next
refresh, and the plan stays empty all the same. To be sure of the value, send it
again by changing `secret_value_wo_version`.

## auth_config

`auth_config` is for what a provider of models needs besides the credentials,
and it is no secret: the server returns it, plans show it, and it is in the
state. The server replaces the whole map on every change.

From MLflow 3.17.0 on the server looks at the entry `api_base`. By default it
accepts only an `https` address whose host resolves to a public IP address, and
the provider passes its reason on when it refuses one. An older server checks
nothing. The guide [AI Gateway](../guides/ai-gateway.md#the-server) has the two
settings of the server that widen what it accepts.

## Removing auth_config

From MLflow 3.17.0 on, the server can take the map away from a secret, and the
plan shows an update in place. An older server cannot. There the plan
**replaces** the secret: the old one is deleted and a new one is created, with
another `id` and the value of the configuration. Removing one entry of several
is an update in place everywhere.

On an older server the plan cannot tell when `auth_config` is known only during
the apply. It then shows an update, with a warning. If the value turns out to be
null, the apply fails and leaves the secret as it is. Plan again if the value is
known by then; otherwise plan the replacement yourself, with the `-replace`
option.

## Replacement and model definitions

A change of `name`, `llm_provider` or `workspace` replaces the secret, because
the server cannot change them. MLflow deletes a secret that
[model definitions](gateway_model_definition.md) use, and leaves them without
one. A model definition that takes its `secret_id` from this resource gets the
new secret in the same apply. In between, calls to its model fail, and the
destroy of the old secret warns with the names of the model definitions it left.

A replacement that changes `name` can avoid the gap, with
`create_before_destroy = true` in a `lifecycle` block of the secret: the new
secret is created first, the model definitions move to it, and the old one goes
last. With the name unchanged that order fails, because two secrets cannot have
one name.

Destroying a secret for good is the same to the server: it does not refuse, and
the model definitions that used it stay, without a secret.

## The key of the server

MLflow keeps the values encrypted under a key it derives from the passphrase in
`MLFLOW_CRYPTO_KEK_PASSPHRASE`. A server that is started without that variable
uses a passphrase that is built into MLflow and the same for every installation,
and logs a warning: whoever can read its database can then read the secrets. Set
the variable before the first secret.

A server that is started with another passphrase than the one its secrets were
stored under still answers every call about them, and cannot decrypt them: a
call to a model fails with `Failed to decrypt secret`. No plan shows that. Send
the values again, by changing `secret_value_wo_version`.

## Workspaces

On a server started with `--enable-workspaces` a secret lives in a workspace, and
only the model definitions of that workspace can use it. A secret cannot move: a
change of the workspace replaces it. The guide
[Workspaces](../guides/workspaces.md) has the rules, and what a misspelt workspace
does.

## Without administrator rights

Under MLflow's basic-auth app a user who is not an administrator manages the
secrets it created. The guide
[Compatibility](../guides/compatibility.md#without-administrator-rights) says what
such a user can do with those of others.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `name` (String) Name of the secret, unique in its workspace, 1 to 255 characters: what a server on PostgreSQL stores. **Changing it replaces the secret.**
- `secret_value_wo` (Map of String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) The credentials, by the names the provider of models gives them, such as `api_key`: at least one. The keys together are limited: MLflow keeps them with a masked form of each value in a column of 500 characters. The map is write-only, and is sent as a whole when the secret is created or `secret_value_wo_version` changes.
- `secret_value_wo_version` (Number) A number of your own that stands for the value of `secret_value_wo`. Terraform cannot see that a write-only value changed, so change this number together with the value: any other number sends the whole map again.

### Optional

- `auth_config` (Map of String) What the provider of models needs besides the credentials and is no secret, such as `auth_mode` and `aws_region_name`: at least one entry. It is shown in plans and kept in the state as plain text. An `api_base` is not empty and has no white space around it; which addresses the server accepts there is its own decision. Removing the attribute updates the secret in place from MLflow 3.17.0 on, and replaces it on an older server, which cannot remove the map.
- `llm_provider` (String) Provider of models the credentials are for, such as `openai`: any text of 1 to 64 characters, which is what a server on PostgreSQL stores. It is the `provider` of MLflow's API. **Changing it replaces the secret.**
- `workspace` (String) Workspace the secret lives in, on a server that runs with workspaces: only the model definitions of that workspace can use it. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the secret.** A server without workspaces shows `default` and takes no other value.

### Read-Only

- `created_at` (Number) When the secret was created, in milliseconds since the Unix epoch.
- `id` (String) Id the server gave the secret, `s-` and 32 hexadecimal digits. It is what a model definition names and what `terraform import` takes.
- `secret_value_keys` (Set of String) Names of the keys of the value the server holds, and nothing of the values. It changes when somebody replaces the secret on the server by one with other keys; only another `secret_value_wo_version` sends yours again.

## Import

A secret is imported by its id: the server reads one by nothing else. On a
server that runs with workspaces the workspace can go in front; without it, the
secret is looked for in the workspace of the provider configuration. A server without workspaces takes
`default` in front, the one workspace it reports, and no other name.

```shell
# By the id of the secret. The server reads a secret by nothing else.
terraform import mlflow_gateway_secret.openai s-3f2b8c1e5d474a9b8e069c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_gateway_secret.openai team-a/s-3f2b8c1e5d474a9b8e069c1d2f7a4b35
```

**The value is not imported, and the first apply after an import replaces it.**
The server does not return a value, so the state has no
`secret_value_wo_version` after an import. The configuration has to have one,
and the plan shows it as a change: the apply sends `secret_value_wo`, and the
server then holds that value in the place of the one it had. Have the value the
secret is meant to have in the configuration before that apply.

The guide [Importing existing objects](../guides/importing.md) has the request
that lists the ids, import blocks and generated configuration.
