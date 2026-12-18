# Contributing

Bug reports and pull requests are welcome. For a new resource or a change of how
an existing one behaves, open an issue first.

## Before you start

[AGENTS.md](AGENTS.md) is the development guide: the layout, what is generated,
what MLflow does that the code relies on, and which test holds which files
together. The tests it names fail when a step is forgotten.

You need Go, Docker with the compose plugin, Terraform or OpenTofu, and `jq`,
`curl` and `unzip`. `make docs` needs Terraform itself.

## Trying your build

`make build` writes the provider to `bin/`. Tell the CLI to take it from there, in a
file of its own, with the path of your clone:

```hcl
provider_installation {
  dev_overrides {
    "jamalshahverdiev/mlflow" = "/path/to/terraform-provider-mlflow/bin"
  }
  direct {}
}
```

Name that file in `TF_CLI_CONFIG_FILE`, and run `terraform plan` or `tofu plan` in a
directory whose `required_providers` has the source `jamalshahverdiev/mlflow`. Where
this is the only provider, leave `init` out: it would look for a release in the
registry. The plan warns that the override is in effect.

## The checks

```shell
make lint test      # the linter, the unit tests and the tests of the repository
make docs           # after a change to a schema, a template, an example or the capability table
```

The acceptance tests run the provider against real MLflow servers in containers.
Each start of the servers is an empty one:

```shell
make server-up
make testacc                   # with Terraform
make testacc TF_CLI=tofu       # with OpenTofu
make server-down
```

`MLFLOW_VERSION` selects the release of MLflow for `server-up` and for `testacc`,
and has to be the same for both. `TESTARGS` goes to `go test` and selects tests:

```shell
make server-up testacc MLFLOW_VERSION=3.15.2 TESTARGS='-run TestAccServerDataSource -v'
```

A run without `TESTARGS` is one of the whole suite. It fails when a test was
skipped or when the number of tests that passed is not the one in
`hack/testacc.sh`. One test, `TestAccReleasedState`, installs the last release of
the provider as the CLI does, so the suite needs the network for that one
download: the registry of the CLI, and `github.com` with the host it redirects a
download to, because that is where the registry has the archive.

## A pull request

- One change, with its tests. What a user can see gets a line under "Unreleased"
  in the [changelog](CHANGELOG.md).
- Commit what `make docs` writes, and never edit `docs/` by hand.
- CI runs the checks above on every tested release of MLflow, with both CLIs.
- The workflow "Upstream" compares what the provider calls with the newest
  release of MLflow, every day and for every pull request. When it fails for a
  pull request that did not change the client, it is about that release and
  not about the pull request.

Contributions are under the licence of the project, [Apache 2.0](LICENSE).
