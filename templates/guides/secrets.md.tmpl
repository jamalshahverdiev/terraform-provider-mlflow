---
page_title: "Secrets"
subcategory: ""
description: |-
  How a secret gets to the MLflow server without staying in a plan or the state, how to change it, and what is in the state all the same.
---

# Secrets

This provider writes three secrets to the server: the one that signs the calls of an
[`mlflow_webhook`](../resources/webhook.md), the value of an
[`mlflow_gateway_secret`](../resources/gateway_secret.md), which is the credentials
the AI Gateway calls a provider of models with, and the password of an
[`mlflow_user`](../resources/user.md). Each is a write-only attribute:
Terraform hands the value to the provider and keeps it in no plan and no state.

## The pattern

Two attributes belong together:

- The one that ends in `_wo` is the secret. It is sent when the object is created
  and when the other attribute changes, and at no other time.
- The one that ends in `_wo_version` is a number of your own. It is kept in the
  state and stands for the secret there.

| Resource | The secret | Its number |
|---|---|---|
| `mlflow_webhook` | `secret_wo`, a text; optional | `secret_wo_version` |
| `mlflow_gateway_secret` | `secret_value_wo`, a map of texts; required | `secret_value_wo_version` |
| `mlflow_user` | `password_wo`, a text; needed for a new user, optional for one that was imported | `password_wo_version` |

```terraform
variable "deployments_secret" {
  type      = string
  ephemeral = true
  sensitive = true
}

resource "mlflow_webhook" "deployments" {
  name = "deployments"
  url  = "https://ci.example.com/hooks/mlflow"

  events = [
    { entity = "MODEL_VERSION", action = "CREATED" },
  ]

  secret_wo         = var.deployments_secret
  secret_wo_version = 1
}
```

Mark the variable `ephemeral`. `sensitive` alone hides a value on the screen, but
Terraform writes the value of such a variable into a saved plan. In a pipeline
the value can come from the environment, as `TF_VAR_deployments_secret`. With a
saved plan it has to be there for the apply too.

The value of a gateway secret is a map, because some providers of models take
credentials of several parts. Each of its values can be a variable of its own:

```terraform
variable "openai_api_key" {
  type      = string
  ephemeral = true
  sensitive = true
}

resource "mlflow_gateway_secret" "openai" {
  name         = "openai"
  llm_provider = "openai"

  secret_value_wo = {
    api_key = var.openai_api_key
  }
  secret_value_wo_version = 1
}
```

## From a secret store

Where the provider of your secret store has an ephemeral resource, the value needs
no variable. With HashiCorp Vault:

```hcl
ephemeral "vault_kv_secret_v2" "deployments" {
  mount = "secret"
  name  = "mlflow/deployments-webhook"
}

resource "mlflow_webhook" "deployments" {
  # ...
  secret_wo         = ephemeral.vault_kv_secret_v2.deployments.data.secret
  secret_wo_version = 1
}
```

A data source also reads the secret, but a data source is kept in the state, and
the secret with it.

## Changing the secret

1. Let the receiver accept the new secret next to the old one.
2. Set the new value, and raise `secret_wo_version` in the same change. The plan
   shows the number; a new value without a new number is not sent, and no plan
   mentions it.
3. Apply, and give the server a minute to act on it.
4. Let the receiver refuse the old secret.

For a gateway secret it is the second step alone: the new value and a higher
`secret_value_wo_version` in one change. The map is sent as a whole, so a key
that is no longer in it is gone from the server.

For a user it is the same one step, with `password_wo` and
`password_wo_version`. The password it had is refused from then on. Removing
both attributes sends nothing: nothing takes a password away from a user, and
the user keeps the one it has.

## What no plan can show

MLflow never returns the secret, nor whether there is one. If somebody changes it
on the server, the plan stays empty and the calls are signed with a secret you do
not know. When in doubt, raise `secret_wo_version`: the apply sends your secret
again.

The same holds for a gateway secret. The server shows a masked form of each of
its values, which for a short value is most of it, so the provider keeps none of
that either. The state has the names of the keys, in `secret_value_keys`. A value
that somebody replaced by one with other keys shows there after a refresh, and
the plan stays empty all the same: only a higher `secret_value_wo_version` sends
your value again.

A password is the same, and every user can change its own. Where the password
of an account has to be the one of the configuration, raise
`password_wo_version`.

## After an import

No secret is imported, because the server returns none. The state then has no
number for it, and the first apply with a number in the configuration sends the
secret of the configuration, which replaces the one the server had.

- **A webhook** keeps the secret it had for as long as the configuration has
  neither `secret_wo` nor `secret_wo_version`.
- **A gateway secret** needs both of its attributes, so every import of one ends
  in this way. The plan after the import shows `secret_value_wo_version` as a
  change and `secret_value_keys` as known after the apply, because the value is
  sent again. OpenTofu has a line for `secret_value_wo` as well, which says
  `(write-only attribute)` and nothing of the value. Have the value that the
  secret is meant to have in the configuration before you apply: afterwards the
  server has that one.
- **A user** keeps the password it had for as long as the configuration has
  neither `password_wo` nor `password_wo_version`, which is how the people who
  are already on the server are imported. With both in the configuration, the
  first apply sets that password on the account.

## What is in the state all the same

- **The `url` of a webhook**, as plain text. Some services put a token into the
  address. `sensitive = true` on a variable keeps it off the screen, not out of
  the state. Prefer a receiver that checks the signature, and otherwise protect
  the state as you protect the token.
- **The `auth_config` of a gateway secret**, as plain text, and the names of the
  keys of its value. Credentials belong in `secret_value_wo`.
- **Descriptions and tags.** They are no place for a secret, on the server either.

## The login of the provider

The provider block is not kept in the state. For `password`, `token` and `headers`
the rule about variables is the same: an `ephemeral` variable, or the environment
variables that [Authentication](authentication.md) lists.

The password the provider logs in with is not one it changes. For the user it
logs in as, a new password in an [`mlflow_user`](../resources/user.md#the-user-the-provider-logs-in-as)
is an error of the plan.

The provider logs the method, the path, the status and the duration of each
request, and neither headers nor bodies, also with `TF_LOG=TRACE`.
