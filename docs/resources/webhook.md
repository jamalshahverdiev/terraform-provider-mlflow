---
page_title: "mlflow_webhook Resource - mlflow"
subcategory: ""
description: |-
  A webhook of the MLflow server: a URL that the server calls when something happens in the model registry, such as a new version of a registered model. With a secret the server signs every call, so that the receiver can tell it from one of somebody else. Where the server runs MLflow's basic-auth app, only an administrator can manage webhooks.
---

# mlflow_webhook (Resource)

A webhook of the MLflow server: a URL that the server calls when something happens in the model registry, such as a new version of a registered model. With a secret the server signs every call, so that the receiver can tell it from one of somebody else. Where the server runs MLflow's basic-auth app, only an administrator can manage webhooks.

## Example Usage

```terraform
# Tells the deployment pipeline about every new version of a registered
# model, and about every alias that is set. The server signs each call with
# the secret.
resource "mlflow_webhook" "deployments" {
  name        = "deployments"
  description = "Starts the deployment pipeline."
  url         = "https://ci.example.com/hooks/mlflow"

  events = [
    { entity = "MODEL_VERSION", action = "CREATED" },
    { entity = "MODEL_VERSION_ALIAS", action = "CREATED" },
  ]

  # The secret is sent to the server and is kept in no plan and no state. To
  # send another one, change the number together with the secret.
  secret_wo         = var.deployments_secret
  secret_wo_version = 1
}

variable "deployments_secret" {
  description = "Secret the calls to the deployment pipeline are signed with."
  type        = string
  ephemeral   = true
  sensitive   = true
}
```

## The secret

With a secret the server signs every call of the webhook. The receiver computes
the same signature and refuses a call that does not carry it, which is how it
knows that the call came from your MLflow server. Each call has these headers:

- `X-MLflow-Delivery-Id`, an id of the call;
- `X-MLflow-Timestamp`, the time of the call in seconds since the Unix epoch;
- `X-MLflow-Signature`, only with a secret: `v1,` and, in base64, the
  HMAC-SHA256 under the secret of the delivery id, the timestamp and the raw
  body of the request, joined by periods.

`secret_wo` is a write-only attribute. Terraform passes its value to the
provider and keeps it in no plan and no state, so it can come from an ephemeral
variable or an ephemeral resource. The price is that Terraform cannot compare
it with anything. `secret_wo_version` stands for it: a number that you choose,
and that is in the plan and in the state.

- To set another secret, change `secret_wo` and `secret_wo_version` together.
  The change of the number is what sends the secret.
- A change of `secret_wo` alone does nothing, and no plan shows it.
- To remove the secret, remove both attributes.

Every release of Terraform and OpenTofu that this provider supports has write-only
attributes.

The guide [Secrets](../guides/secrets.md) has the steps to change a secret without a
gap, and a secret that comes from a secret store.

**The server never returns the secret**, nor whether there is one. When somebody
changes it on the server, no plan can show that. To be sure of the secret, send
it again by changing `secret_wo_version`.

## Removing the description or the secret

From MLflow 3.16.0 on, the server can take the description or the secret away
from a webhook, and the plan shows an update in place. An older server answers
such a request with a success and keeps both. There the plan **replaces** the
webhook: the old one is deleted and a new one is created, with another `id`.

The same happens on such a server when somebody gives the webhook a description
there and the configuration has none, and after the import of a webhook whose
description the configuration leaves out.

On such a server it can also happen that the plan cannot tell: when the
description or `secret_wo_version` is known only during the apply. The plan then
shows an update, with a warning. If the value turns out to be null, the apply
fails with `Provider produced inconsistent final plan` and leaves the webhook as
it is. Plan again if the value is known by then; otherwise plan the replacement
yourself, with the `-replace` option.

## Replacement and the secret

The secret does not move from a webhook to the one that replaces it. A secret
that is in the configuration is sent again. One that was set on the server, or
that the webhook had before it was imported, is **lost**: the new webhook does
not sign its calls, and a receiver that checks the signature refuses them. The
server does not tell whether there is such a secret, so every plan that replaces
a webhook without `secret_wo` warns of it, whatever the reason for the
replacement is: a change of the workspace, or the removal of the description on
an older server. A replacement that you ask for yourself, with the `-replace`
option, loses the secret in the same way and without that warning.

## Addresses the server calls

MLflow checks `url` when the webhook is created and when `url` changes, and the
provider passes its reason on when it refuses one. Any other change, such as
disabling a webhook whose receiver is gone, does not depend on the address.

By default the server calls only `https` addresses whose host resolves to a
public IP address. Two environment variables of the MLflow server change that:

- `MLFLOW_WEBHOOK_ALLOWED_SCHEMES`, such as `http,https`, allows plain `http`.
- `MLFLOW_WEBHOOK_ALLOW_PRIVATE_IPS`, set to `true`, allows addresses that are
  not public, such as a receiver in the same cluster.

The URL is kept exactly as it is written. It is no secret to Terraform: it shows
in plans and is in the state. Where the address itself is what grants access, as
with the incoming webhooks of some chat services, protect the state accordingly.

## The encryption key of the server

MLflow keeps the secrets of webhooks encrypted. Unless the server is started
with `MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY`, each of its worker processes makes
a key of its own when it starts. A secret that one worker stored can then not be
read by another one, nor by any after a restart. MLflow runs several workers by
default.

A server that cannot decrypt a secret answers every call about that webhook with
an error without a reason, the call that deletes it included, and stops calling
the other webhooks of the workspace that listen for the same event. So set the
variable, to the same fixed key for every process, before the first webhook with
a secret. The key is a Fernet key: 32 random bytes in URL-safe base64, such as
`openssl rand -base64 32 | tr '+/' '-_'` prints.

## Events

The server may take up to a minute to act on a change: it keeps the list of its
webhooks for that long. A webhook that was just disabled can still be called.

The server returns the events in an order of its own, and the order in which a
configuration lists them means nothing.

Which events there are depends on the release of the server. The releases this
provider is tested with all have the same ones, listed under `events` below. On
such a server the plan refuses any other, because MLflow answers a name it does
not know with an error page. On a newer server the provider leaves the decision
to the server, so that an event that MLflow adds can be used at once.

## Workspaces

On a server started with `--enable-workspaces` a webhook lives in a workspace and is
called for the events of that workspace. A webhook cannot move: a change of the
workspace replaces it. The guide [Workspaces](../guides/workspaces.md) has the rules,
and what a misspelt workspace does.

## What a destroy does

MLflow deletes a webhook by marking it. No list and no read shows it any more,
and the server keeps the row for good and goes on comparing its name: with the
webhooks of the workspace `default`, whenever a workspace is deleted and what it
holds is moved there. So a destroy first disables the webhook and gives it the
name `deleted-<id>`, which is in the way of nothing, and then deletes it. A
destroy that fails between the two leaves the webhook disabled and under that
name: the next destroy deletes it, and an apply gives it its settings back.
[`mlflow_workspace`](workspace.md#what-counts-as-empty) has what a deleted
webhook means for the workspace it was in.

## Administrator rights

Under MLflow's basic-auth app only an administrator can read, create, change or
delete a webhook, on every supported release. For any other user every plan with
a webhook fails with an error that says so.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `events` (Attributes Set) Events the server calls the webhook for, at least one. The tested MLflow releases know these, each an `entity` and an `action`: `REGISTERED_MODEL CREATED`, `MODEL_VERSION CREATED`, `MODEL_VERSION_TAG SET`, `MODEL_VERSION_TAG DELETED`, `MODEL_VERSION_ALIAS CREATED`, `MODEL_VERSION_ALIAS DELETED`, `PROMPT CREATED`, `PROMPT_VERSION CREATED`, `PROMPT_TAG SET`, `PROMPT_TAG DELETED`, `PROMPT_VERSION_TAG SET`, `PROMPT_VERSION_TAG DELETED`, `PROMPT_ALIAS CREATED`, `PROMPT_ALIAS DELETED`, `BUDGET_POLICY EXCEEDED`. Any other is an error of the plan on a server of one of these releases; a newer server decides itself, when the webhook is written. (see [below for nested schema](#nestedatt--events))
- `name` (String) Name of the webhook. It does not identify the webhook: any number of webhooks may have the same name. 1 to 63 characters, of letters from `a` to `z` in either case, digits and `.`, `_`, `-`, starting and ending with a letter or a digit.
- `url` (String) Address the server calls, at most 500 characters, which is what a server on PostgreSQL stores. The server keeps it exactly as it is written, and decides itself which addresses it calls: by default only `https`, and no address that is not public. It is shown in plans and kept in the state as plain text.

### Optional

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `description` (String) Description of the webhook, 1 to 1000 characters: what a server on PostgreSQL stores. MLflow keeps an empty description as none, so an empty string is an error; leave the attribute out for a webhook without a description. Removing it from the configuration updates the webhook in place from MLflow 3.16.0 on, and replaces it on an older server, which cannot remove a description.
- `secret_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Secret the server signs its calls with, 1 to 687 bytes: what a server on PostgreSQL stores, where the secret is kept encrypted. It is write-only: it is sent to the server and is in no plan and no state. Needs `secret_wo_version`, and is sent only when the webhook is created or that attribute changes.
- `secret_wo_version` (Number) A number of your own that stands for the value of `secret_wo`. Terraform cannot see that a write-only value changed, so change this number together with the secret: any other number sends the secret again. Needs `secret_wo`. Removing both from the configuration removes the secret, in place from MLflow 3.16.0 on, and with a replacement of the webhook on an older server, which cannot remove a secret.
- `status` (String) Whether the server calls the webhook: `ACTIVE`, the default, or `DISABLED`.
- `workspace` (String) Workspace the webhook lives in, on a server that runs with workspaces: it is called for the events of that workspace. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the webhook.** A server without workspaces shows `default` and takes no other value.

### Read-Only

- `creation_timestamp` (Number) When the webhook was created, in milliseconds since the Unix epoch.
- `id` (String) Id the server gave the webhook, a UUID. It is what identifies the webhook and what `terraform import` takes.

<a id="nestedatt--events"></a>
### Nested Schema for `events`

Required:

- `action` (String) What happened to it, in upper case, such as `CREATED`.
- `entity` (String) What the event is about, in upper case, such as `MODEL_VERSION`.

## Import

A webhook is imported by its id. The name is not enough, because several
webhooks can have the same one. For the same reason no create fails because the
webhook is there already: **import it before the first apply**, or the server has two
and calls the receiver twice. On a server that runs with workspaces the
workspace can go in front; without it, the webhook is looked for in the
workspace of the provider configuration. A server without workspaces takes
`default` in front, the one workspace it reports, and no other name.

The guide [Importing existing objects](../guides/importing.md) has the command that
lists the ids, import blocks and generated configuration.

```shell
# By the id of the webhook. Its name is not enough: several webhooks can have
# the same one.
terraform import mlflow_webhook.deployments 3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_webhook.deployments team-a/3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35
```

The secret is not imported, because the server does not tell it. Without
`secret_wo` in the configuration the webhook keeps the secret it has for as long
as no plan replaces it, as described above. To manage the secret here, set
`secret_wo` and `secret_wo_version`: the next plan shows the new number, and the
apply sends the secret, which replaces the one the webhook had.
