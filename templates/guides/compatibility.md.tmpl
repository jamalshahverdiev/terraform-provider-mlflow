---
page_title: "Compatibility"
subcategory: ""
description: |-
  The MLflow, Terraform and OpenTofu releases the provider supports, and what each group of objects needs.
---

# Compatibility

<!-- Generated from the table in internal/capability. Change the table and run "make docs". -->

## MLflow

The provider needs MLflow 3.14.0 or newer. It asks the server for its version on
first use and refuses an older one.

Every change to the provider is tested against real servers of these releases,
with and without the basic-auth app, with workspaces, on SQLite and on
PostgreSQL:

- MLflow 3.14.0
- MLflow 3.15.2
- MLflow 3.18.1

Releases in between and newer ones are expected to work. They are not tested
until this list names them.

## Terraform and OpenTofu

| CLI | Oldest supported release |
|---|---|
| Terraform | 1.17.1 |
| OpenTofu | 1.13.9 |

The acceptance tests run with the oldest supported and with a current release
of both.

## What each group of objects needs

A resource or data source whose requirement is not met fails with one
sentence that names the requirement and what the server reported. The
`mlflow_server` data source shows what the provider found.

| Objects | In MLflow since | The server also needs |
|---|---|---|
| Experiments | every supported release | nothing more |
| Registered models and aliases | 2.3.0 | a database as the backend store |
| Webhooks | 3.3.0 | a database as the backend store; an administrator as the provider's user where the basic-auth app runs |
| Removing the description or the secret of a webhook in place | 3.16.0 | a database as the backend store; an administrator as the provider's user where the basic-auth app runs |
| AI Gateway secrets, model definitions and endpoints | 3.8.0 | a database as the backend store; the AI Gateway enabled |
| AI Gateway budget policies | 3.11.1 | a database as the backend store; the AI Gateway enabled |
| Workspaces | 3.10.0 | workspaces (`--enable-workspaces`) |
| Users, roles and permissions | 3.13.0 | the basic-auth app; an administrator as the provider's user |

One row is no requirement. Where the server cannot remove the description or
the secret of a webhook, the plan replaces the `mlflow_webhook` resource
instead.
