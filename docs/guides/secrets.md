---
page_title: "Secrets"
subcategory: ""
description: |-
  How a secret gets to the MLflow server without staying in a plan or the state, how to change it, and what is in the state all the same.
---

# Secrets

The one secret this provider writes to the server is the one that signs the calls
of an [`mlflow_webhook`](../resources/webhook.md). It is a write-only attribute:
Terraform hands the value to the provider and keeps it in no plan and no state.

## The pattern

Two attributes belong together:

- `secret_wo` is the secret. It is sent when the webhook is created and when the
  other attribute changes, and at no other time.
- `secret_wo_version` is a number of your own. It is kept in the state and stands
  for the secret there.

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

## What no plan can show

MLflow never returns the secret, nor whether there is one. If somebody changes it
on the server, the plan stays empty and the calls are signed with a secret you do
not know. When in doubt, raise `secret_wo_version`: the apply sends your secret
again.

The same holds after an import. The webhook keeps the secret it had, and the
first apply with `secret_wo` and `secret_wo_version` in the configuration replaces
it.

## What is in the state all the same

- **The `url` of a webhook**, as plain text. Some services put a token into the
  address. `sensitive = true` on a variable keeps it off the screen, not out of
  the state. Prefer a receiver that checks the signature, and otherwise protect
  the state as you protect the token.
- **Descriptions and tags.** They are no place for a secret, on the server either.

## The login of the provider

The provider block is not kept in the state. For `password`, `token` and `headers`
the rule about variables is the same: an `ephemeral` variable, or the environment
variables that [Authentication](authentication.md) lists.

The provider logs the method, the path, the status and the duration of each
request, and neither headers nor bodies, also with `TF_LOG=TRACE`.
