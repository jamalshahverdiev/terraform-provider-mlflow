# Terraform provider for MLflow

A Terraform and OpenTofu provider for an MLflow server that you run yourself:
experiments, registered models and their aliases, webhooks, the secrets, model
definitions, endpoints and budget policies of the AI Gateway, and workspaces,
users, roles and permissions as code, with import for everything it manages.

This is an independent project. It is not affiliated with or endorsed by the
MLflow project. MLflow™ is a trademark of LF Projects, LLC.

## Installation

```terraform
terraform {
  required_providers {
    mlflow = {
      source  = "jamalshahverdiev/mlflow"
      version = "~> 0.4.0"
    }
  }
}
```

`terraform init` or `tofu init` then installs it from the
[Terraform Registry](https://registry.terraform.io/providers/jamalshahverdiev/mlflow)
or the [OpenTofu registry](https://search.opentofu.org/provider/jamalshahverdiev/mlflow).
The [changelog](CHANGELOG.md) says what each release brought.

## Example

```terraform
# The address of the server and the login come from MLFLOW_TRACKING_URI,
# MLFLOW_TRACKING_USERNAME and MLFLOW_TRACKING_PASSWORD, as for the mlflow
# command.
provider "mlflow" {}

resource "mlflow_experiment" "fraud" {
  name = "fraud-detection"

  tags = {
    team = "risk"
  }
}

resource "mlflow_registered_model" "fraud" {
  name        = "fraud-detection"
  description = "Scores card payments for fraud."
}
```

## What it manages

| Object | Resource | Data source |
|---|---|---|
| Experiments | [`mlflow_experiment`](docs/resources/experiment.md) | [`mlflow_experiment`](docs/data-sources/experiment.md) |
| Registered models | [`mlflow_registered_model`](docs/resources/registered_model.md) | [`mlflow_registered_model`](docs/data-sources/registered_model.md) |
| Aliases of registered models | [`mlflow_registered_model_alias`](docs/resources/registered_model_alias.md) | in the one of the model |
| Webhooks | [`mlflow_webhook`](docs/resources/webhook.md) | |
| Secrets of the AI Gateway | [`mlflow_gateway_secret`](docs/resources/gateway_secret.md) | [`mlflow_gateway_secret`](docs/data-sources/gateway_secret.md) |
| Model definitions of the AI Gateway | [`mlflow_gateway_model_definition`](docs/resources/gateway_model_definition.md) | [`mlflow_gateway_model_definition`](docs/data-sources/gateway_model_definition.md) |
| Endpoints of the AI Gateway | [`mlflow_gateway_endpoint`](docs/resources/gateway_endpoint.md) | [`mlflow_gateway_endpoint`](docs/data-sources/gateway_endpoint.md) |
| Budget policies of the AI Gateway | [`mlflow_gateway_budget_policy`](docs/resources/gateway_budget_policy.md) | |
| Workspaces | [`mlflow_workspace`](docs/resources/workspace.md) | [`mlflow_workspace`](docs/data-sources/workspace.md), [`mlflow_workspaces`](docs/data-sources/workspaces.md) |
| Users of the basic-auth app | [`mlflow_user`](docs/resources/user.md) | [`mlflow_user`](docs/data-sources/user.md) |
| Roles of the basic-auth app | [`mlflow_role`](docs/resources/role.md) | [`mlflow_role`](docs/data-sources/role.md) |
| Permissions of a role | [`mlflow_role_permission`](docs/resources/role_permission.md) | in the one of the role |
| Who holds a role | [`mlflow_role_assignment`](docs/resources/role_assignment.md) | |
| Permissions of a single user | [`mlflow_user_permission`](docs/resources/user_permission.md) | |
| The server itself | | [`mlflow_server`](docs/data-sources/server.md) |

An experiment, a registered model or a workspace that holds data is not destroyed
unless the configuration says so. The secret of a webhook, the value of a
gateway secret and the password of a user are in no plan and no state.

## Compatibility

The provider needs MLflow 3.14.0 or newer and refuses an older server. Every
change is tested against real servers of MLflow 3.14.0, 3.15.2 and 3.18.1:
without authentication, with the basic-auth app, and with the basic-auth app and
workspaces, each on SQLite, and the last one on PostgreSQL too. Every day the
routes the provider calls are compared with the ones that the newest release of
MLflow serves.

| CLI | Oldest supported release |
|---|---|
| Terraform | 1.17.1 |
| OpenTofu | 1.13.9 |

The [compatibility guide](docs/guides/compatibility.md) says what each object
needs from the server, what happens on a newer server, and what a user without
administrator rights can manage.

## Documentation

The registries show the documentation of each release. The same pages are in
this repository: [the provider](docs/index.md) and the guides
[Authentication](docs/guides/authentication.md),
[Compatibility](docs/guides/compatibility.md),
[Importing existing objects](docs/guides/importing.md),
[Experiments and soft delete](docs/guides/experiments-and-soft-delete.md),
[Workspaces](docs/guides/workspaces.md),
[Access management](docs/guides/access-management.md),
[Secrets](docs/guides/secrets.md) and [AI Gateway](docs/guides/ai-gateway.md).

## Reporting a problem

[Open an issue](https://github.com/jamalshahverdiev/terraform-provider-mlflow/issues/new/choose);
the form asks for the versions and the configuration that shows the problem.
Please leave passwords, tokens and state files out of it. For a vulnerability
see [SECURITY.md](SECURITY.md).

## Development

You need Go, Docker with the compose plugin, Terraform or OpenTofu, and `jq`,
`curl` and `unzip`, which the scripts of a release and their tests use. `make docs`
needs Terraform itself.

```shell
make build        # the provider binary in bin/
make lint test    # the linter, the unit tests and the tests of the repository; no server
make docs         # regenerate docs/ after a change to a schema, template or example

make server-up testacc server-down    # the acceptance tests, against MLflow servers in containers
```

[CONTRIBUTING.md](CONTRIBUTING.md) says how a change gets in,
[AGENTS.md](AGENTS.md) is the guide to the code, and
[RELEASING.md](RELEASING.md) has the steps of a release.

## Licence

Apache License 2.0, see [LICENSE](LICENSE).
