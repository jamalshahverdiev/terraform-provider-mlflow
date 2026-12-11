# Development guide

How this repository is laid out, what is generated, which test holds which
files together, and what to do after each kind of change. Read it before the
first change; the tests named here fail when a step is forgotten.

## Layout

```
main.go                       plugin server
internal/provider/            provider.go (schema, Configure, the address
                              registry.terraform.io/jamalshahverdiev/mlflow), config.go (provider block +
                              environment), <name>_data_source.go, <name>_resource.go, their tests
internal/client/              the HTTP client: do.go (the one request path), errors.go, retry.go,
                              paginate.go, server.go (what the server is), one file per API area
internal/client/testdata/     answers of real MLflow servers, byte for byte, replayed by the unit tests
internal/capability/          the table of what each group of objects needs from a server, the list of
                              tested MLflow releases, the oldest supported CLIs, and the guide rendered from them
internal/acctest/             what the acceptance tests share: the lane, the servers, provider blocks,
                              a second client, random names
internal/acctest/tally/       counts what a run of the acceptance tests did; hack/testacc.sh pipes into it
examples/                     provider/provider.tf, data-sources/<name>/data-source.tf,
                              resources/<name>/resource.tf and import.sh
templates/                    index.md.tmpl and guides/*.md.tmpl for the documentation generator
docs/                         generated; what the registries publish
test/server/                  compose.yaml and the auth app's configuration for the test servers
test/meta/                    tests of the repository itself: workflows, pins, docs, examples
hack/                         server.sh (test servers), testacc.sh (acceptance tests)
tools/                        a module of its own that pins the documentation generator
.github/workflows/            ci.yml, acceptance.yml, govulncheck.yml
```

Dependencies point one way: `provider` uses `client` and `capability`;
`client` uses `capability`; `capability` uses nothing. `internal/client` and
`internal/capability` import nothing of the Terraform plugin framework except
its logging library, because the acceptance tests use a second client as an
independent witness of what the server holds.

## Never edit by hand

| File | Made by | From |
|---|---|---|
| `docs/**` | `make docs` | the provider's schema, `templates/`, `examples/` |
| `templates/guides/compatibility.md.tmpl` | `make docs` | the tables in `internal/capability` |
| `go.sum`, `tools/go.sum` | `go mod tidy` | `go.mod`, `tools/go.mod` |

Reference text for an attribute is its `MarkdownDescription` in the schema.
Everything else in the docs is a template or an example. CI regenerates the
docs and fails on any difference.

## Kept in step by hand

These pairs have no generator. A test fails when they drift; it is named
here so that the failure is not a surprise.

| When you change | Also change | The test that fails otherwise |
|---|---|---|
| the tested MLflow releases (`internal/capability`) | the Makefile default, the matrix of `acceptance.yml`, README, anything else that names a release | `TestNothingPinsAnotherMLflowRelease`, `TestMakefileDefaultsToTheNewestTestedRelease`, `TestEveryTestedReleaseHasALane`, `TestReadmeNamesEveryTestedRelease` |
| the oldest supported Terraform or OpenTofu (`internal/capability`) | `hack/testacc.sh`, the matrix of `acceptance.yml`, README | `TestCLIFloorsAgree` |
| the capability table | run `make docs` | `TestCompatibilityGuideMatchesTheTable` |
| a provider attribute or its environment variable | its `MarkdownDescription` (name the variable), `EnvironmentVariables` in `config.go`, then `make docs` | `TestProviderDocsNameEveryAttributeAndEnvVar`, `TestEnvironmentVariables` |
| add a data source or resource | `examples/data-sources/<name>/data-source.tf`, or `examples/resources/<name>/resource.tf` and `import.sh`; then `make docs` | `TestEveryResourceHasExamplesAndImport`, `TestEverySchema` |
| a workflow | pin each action by commit hash with `# vX.Y.Z`, one `uses` to a line; keep `permissions: contents: read`, a timeout on each job, triggers on pull requests, main and schedules only; no secrets, no `continue-on-error`, no `|| true`, and no `if` beyond the ones the test lists | `TestActionsArePinnedByCommit`, `TestWorkflowsAreLeastPrivilegeAndBounded`, `TestWorkflowsCannotPassWithoutChecking` |
| the acceptance matrix | every lane is one row under `include` with `mlflow`, `cli` and `cli-version`; the job passes all three on | `TestLanesRunWhatTheyDeclare`, `TestEveryTestedReleaseHasALane`, `TestCLIFloorsAgree` |
| a Makefile target or a script under `hack/` | the workflows that call it; the recipes of `test`, `testacc`, `server-up` and `server-down` are spelt out in a test | `TestWorkflowsCallMakeTargetsThatExist`, `TestScriptsExistAndAreExecutable`, `TestMakefileRunsTheWholeSuite` |
| add or remove an acceptance test or subtest | `ACCEPTANCE_TESTS` in `hack/testacc.sh`; a full run prints the number | the run itself: `make testacc` fails on another number |
| which servers the acceptance tests run | nothing: CI always runs all three | `TestLanesDeclareAllServers`, `TestWorkflowsCannotPassWithoutChecking` |
| the provider's address | `Address` in `internal/provider/provider.go`, then the examples, the README and `make docs` | `TestProviderAddressIsTheSameEverywhere` |
| a Terraform or OpenTofu release named in the README, the changelog or the docs | it has to be one the acceptance matrix runs | `TestNothingNamesAnotherCLIRelease` |
| an `MLFLOW_` variable named in the README, the changelog or the docs | it has to be one the provider reads | `TestDocsNameOnlyVariablesTheProviderReads` |
| anything a user can see | a line under `## Unreleased` in `CHANGELOG.md` | `TestChangelogHasAnUnreleasedSection` |
| imports of `internal/client` or `internal/capability` | keep them free of the framework | `TestClientAndCapabilityStayFreeOfTheFramework` |

## Rules of the code

- **One request path.** Every HTTP request goes through `do` in
  `internal/client/do.go`; every API method goes through `call`, which first
  makes sure the server is one the provider accepts.
- **Errors are classified by MLflow's `error_code`, not by the HTTP status.**
  `RESOURCE_ALREADY_EXISTS` is a 400; `INVALID_STATE` and `FEATURE_DISABLED`
  are 500. A 404 without an `error_code` is a missing route
  (`IsRouteMissing`), never "the object is gone" (`IsNotFound`).
- **A write is never sent twice unless the answer proves it was not
  applied.** Only 429 proves that. See `retryable` in `retry.go`. Do not add
  500, 502 or 504 to the statuses a write is retried on. MLflow's own 503
  (`TEMPORARILY_UNAVAILABLE`) is retried only for a request marked
  `idempotent`: setting a value, deleting an object. Never mark a create.
- **A write whose fate is not known is resolved, not reported.** For such an
  error `client.IsAmbiguousWrite` is true. A resource that gets it from a
  create looks the object up by its name before it fails; otherwise the next
  run is told that the object the provider made already exists.
- **"Not found" is about the object only.** `IsNotFound` is what lets a Read
  drop a resource from state. It is false for a missing route
  (`IsRouteMissing`) and for a request that went to a workspace the server
  does not have (`IsWorkspaceMissing`): with a misspelt workspace every
  object would otherwise read as deleted. Calls about workspaces themselves
  are sent without a workspace.
- **A redirect is followed only when nothing changes.** Same host, never
  from https to http, and the same method: net/http would turn a redirected
  POST or DELETE into a GET and take its answer for the write's.
- **No error quotes the tracking URI as it was given.** In a shell set up
  for the `mlflow` command it is often a database address with a password.
- **Nothing secret is logged.** The client logs method, path, status and
  duration. Headers and bodies never.
- **`Configure` does not contact the server** and accepts values that are
  not known yet. The server is asked what it is on first use, once per
  provider (`Client.Server`). What it said is kept, also a refusal; a
  failure that says nothing about the server (no answer, 429, 5xx) is not,
  so the next call asks again.
- **A requirement is checked against the capability table**
  (`capability.Check`), which gives one sentence naming the requirement and
  what the server reported.
- Comments say why. Tests are table-driven and cover the error paths. No
  dead code and nothing left for later.

## What MLflow does that the code relies on

Observed on real servers of the tested releases; the bodies are in
`internal/client/testdata/`.

- The auth app answers 401 and 403 in plain text (`You are not
  authenticated...`, `Permission denied`), not as an MLflow error.
- Text and HTML answers alike carry `Content-Type: text/html`, the version at
  `GET /version` included. The client sniffs the body instead.
- `GET /api/3.0/mlflow/server-info` needs no login on the newest release and
  does need one on the two older ones. `features_enabled` is only in the
  newest; without it the gateway counts as on when the store is a database.
- `GET /api/2.0/mlflow/users/current` exists only with the auth app and
  answers `{"is_basic_auth": ..., "user": {"id", "username", "is_admin"}}`.
  Without the app the web framework answers with its 404 page.
- A server without workspaces fails every request that carries the
  `X-MLFLOW-WORKSPACE` header, `GET /version` included, with
  `FEATURE_DISABLED` as a 500. The three questions that identify a server
  are therefore sent without the header.
- On the newest release a user who is not an administrator gets 403 for a
  route that does not exist; on the older ones the 404 page.
- A request whose `Host` header is not on the server's list (by default
  localhost and the private networks) gets 403 `Invalid Host header ...` as
  `text/plain`, before the credentials are looked at. `/health` and
  `/version` are exempt, so the first request of the provider passes and the
  second one is refused (`IsHostRefused`).
- A route about workspaces on a server without them answers 503 in plain
  text (`Endpoint: ... disabled because the server is running without
  workspaces support`). It is the one 503 that is final and never retried
  (`IsFeatureDisabled`). Every user may
  read `server-info`, so a 403 there means that the tracking URI has a wrong
  path.
- With the auth app, a create stores the object and then writes the
  creator's permission to the auth database. When that second step fails on
  a busy database, the answer is 503 `TEMPORARILY_UNAVAILABLE` and the
  object exists (`temporarily-unavailable.json`).
- A request with the header of a workspace the server does not have is
  answered with `RESOURCE_DOES_NOT_EXIST` and the message `Workspace '<name>'
  not found`, whatever the call was (`workspace-not-found.json`). The client
  tells it from a missing object by that message.
- With `--static-prefix` the server has nothing at its root, the health
  route included.
- An "already exists" message carries the failed SQL statement and its
  parameters, for a user the password hash. The client cuts the message
  before the statement.
- A test server takes about ten seconds to start and about 450 MB of memory,
  with the job runner switched off as `test/server/compose.yaml` does.

## Tests

| Command | What it runs | Needs |
|---|---|---|
| `make test` | unit tests with the race detector, and `test/meta` | nothing |
| `make lint` | golangci-lint at the pinned version | nothing |
| `make docs` | the generators; CI fails on a difference | `terraform` on the PATH |
| `make govulncheck` | known vulnerabilities in reachable code | network |
| `make server-up`, `make testacc [TF_CLI=tofu]`, `make server-down` | the acceptance tests | Docker, Terraform or OpenTofu |

The acceptance tests (`TestAcc*`) run the provider of the working tree
inside the test process, driven by a real CLI, against the servers of
`test/server/compose.yaml`: `plain` (no authentication), `auth` (the
basic-auth app) and `authws` (the basic-auth app with workspaces, under the
static prefix `/mlflow`).

A run is a **lane**. It declares its MLflow release (`MLFLOW_VERSION`) and
its servers (`MLFLOW_ACC_SERVERS`); `make testacc` sets both. A lane of the
workflow matrix also declares the release of its CLI (`TF_CLI_VERSION`), and
`hack/testacc.sh` refuses to start with another. The rules, implemented in
`internal/acctest`:

- A test gets its server with `acctest.Use(t, acctest.Auth)`. If the lane
  declares the server and it is missing, unreachable or not what its name
  says (no auth app, no workspaces), the test **fails**. It never skips for
  that.
- A test for a feature newer than the lane's MLflow release skips, with the
  reason, through `acctest.Requires`. The decision is taken from the
  declared release and the capability table, never from what the server
  reports: otherwise a broken detection would skip the tests that prove it
  broken.
- `TestAccLaneServersAreWhatTheyClaim` checks the declaration against the
  servers, the release included.
- The run is counted. `hack/testacc.sh` pipes `go test -json` into
  `internal/acctest/tally`, which fails a run in which no acceptance test
  passed. A run of the whole suite (every server, no `TESTARGS`) also fails
  when a single test was skipped or when the number of tests that passed is
  not `ACCEPTANCE_TESTS` in the script: `go test` alone is as content with
  skipped tests as with passed ones.
- What the server cannot tell is read off a proxy between the provider and
  the server (`target.Recorded(t)`), and a check block of an example has to
  pass (`acctest.ChecksPass`): Terraform only warns when one fails.
- Every check in an acceptance test compares with the server, through the
  second client (`target.Client(t)`), not only with the state. For each
  check, ask what would make it fail.
- An address where nothing listens is `http://127.0.0.1:1`, never a test
  server that was started and closed: its port goes to the next server a
  parallel test starts.

Unit tests of the client replay recorded answers. When the client learns a
new call, record the real answers first (success and each error) and add
them to `internal/client/testdata/` with a line in its README.

## After a change

1. `make lint test`.
2. `make docs`, if a schema, a description, a template, an example or the
   capability table changed. Commit what it writes.
3. `make server-up testacc server-down`, at least for the default release;
   for a change in the client or in what a server is asked, for each tested
   release (`MLFLOW_VERSION=<release>`), and once with `TF_CLI=tofu`.
4. A line in `CHANGELOG.md` under `## Unreleased` for anything a user sees.

## A new MLflow release

1. Start the servers with it: `make server-up MLFLOW_VERSION=<release>`. If
   the image cannot start one of them, stop here and find out why.
2. Run the acceptance tests against it before changing anything:
   `make testacc MLFLOW_VERSION=<release>` fails in
   `TestAccLaneServersAreWhatTheyClaim` if the client no longer recognises
   the server.
3. Compare its answers with the recorded ones in
   `internal/client/testdata/` for anything the client reads: the three
   questions of `server.go`, the error bodies. Behaviour has changed in patch
   releases before.
4. Add the release to `tested` in `internal/capability/capability.go`, in
   place of the previous newest one unless that one marks a boundary worth
   keeping. The tests of "Kept in step by hand" then name every other place.
5. `make docs`, and the steps of "After a change".

Dropping the oldest release is the same in reverse: the first entry of
`tested` is the oldest release the provider accepts.

## Changes and releases

- One change, one branch, one pull request. The three workflows have to be
  green: checks (lint, unit tests, generated docs), acceptance (every tested
  MLflow release, both CLIs at their oldest supported and a current release)
  and vulnerabilities.
- The changelog is written with the change, not at release time.
- Nothing is published yet. There is no release workflow in this repository;
  tags and releases are made by the owner.
