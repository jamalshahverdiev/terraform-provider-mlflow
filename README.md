# Terraform provider for MLflow

A Terraform and OpenTofu provider for an MLflow server that you run yourself:
experiments, registered models and their aliases, and webhooks as code, with
import for everything it manages.

> Work in progress. Nothing is published yet. What exists today is the
> provider configuration, the resources `mlflow_experiment`,
> `mlflow_registered_model`, `mlflow_registered_model_alias` and
> `mlflow_webhook`, and the data sources `mlflow_experiment`,
> `mlflow_registered_model` and `mlflow_server`.

This is an independent project. It is not affiliated with or endorsed by the
MLflow project. MLflow is a trademark of LF Projects, LLC.

## Example

```terraform
terraform {
  required_providers {
    mlflow = {
      source = "jamalshahverdiev/mlflow"
    }
  }
}

provider "mlflow" {
  tracking_uri = "https://mlflow.example.com"
  username     = "terraform"
  password     = var.mlflow_password
}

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

# What loads models:/fraud-detection@champion gets this version, which
# training code has registered. Promoting another one is a change of the
# number, reviewed like any other change.
resource "mlflow_registered_model_alias" "champion" {
  name    = mlflow_registered_model.fraud.name
  alias   = "champion"
  version = 3
}

# Calls the deployment pipeline when a version is registered or an alias is
# set. The secret signs the calls and is kept in no plan and no state.
resource "mlflow_webhook" "deployments" {
  name = "deployments"
  url  = "https://ci.example.com/hooks/mlflow"

  events = [
    { entity = "MODEL_VERSION", action = "CREATED" },
    { entity = "MODEL_VERSION_ALIAS", action = "CREATED" },
  ]

  secret_wo         = var.deployments_secret
  secret_wo_version = 1
}
```

The provider reads the environment variables of MLflow's own client
(`MLFLOW_TRACKING_URI`, `MLFLOW_TRACKING_USERNAME`, `MLFLOW_TRACKING_PASSWORD`
and the others), so in a shell where the `mlflow` command works an empty
`provider "mlflow" {}` block is enough. The [docs](docs/index.md) describe
every attribute, and the [authentication guide](docs/guides/authentication.md)
every way to log in.

## Compatibility

The provider needs MLflow 3.14.0 or newer and refuses an older server. Every
change is tested against real servers of MLflow 3.14.0, 3.15.2 and 3.18.1,
each without authentication, with the basic-auth app, and with the basic-auth
app and workspaces, on SQLite and on PostgreSQL.

| CLI | Oldest supported release |
|---|---|
| Terraform | 1.17.1 |
| OpenTofu | 1.13.9 |

The [compatibility guide](docs/guides/compatibility.md) lists what each group
of objects needs from the server.

## Development

You need Go, Docker with the compose plugin, and Terraform or OpenTofu.

```shell
make build        # the provider binary in bin/
make lint         # golangci-lint, at the version the Makefile pins
make test         # unit tests and the tests of the repository itself; no server
make docs         # regenerate docs/ after a change to a schema, template or example
```

The acceptance tests drive a real Terraform or OpenTofu against real MLflow
servers in containers: one without authentication, one with the basic-auth
app, one with the basic-auth app and workspaces behind a static prefix, and
one with the basic-auth app and workspaces on PostgreSQL. Next to them runs a
small receiver for the webhooks the servers call. Each start is an empty
server.

```shell
make server-up                 # start the four servers and wait until they are healthy
make testacc                   # with Terraform
make testacc TF_CLI=tofu       # with OpenTofu
make server-down
```

`MLFLOW_VERSION` selects the MLflow release for both `server-up` and
`testacc`, for example `make server-up testacc MLFLOW_VERSION=3.15.2`.
`TESTARGS` is passed to `go test`, for example
`make testacc TESTARGS='-run TestAccServerDataSource -v'`. A run without it
is a run of the whole suite: it fails when a test was skipped, or when the
number of tests that passed is not the one `hack/testacc.sh` expects.

[AGENTS.md](AGENTS.md) is the guide to the code: the layout, what is
generated, and which test holds which files together.

## Licence

Apache License 2.0, see [LICENSE](LICENSE).
