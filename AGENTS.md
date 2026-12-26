# Development guide

How this repository is laid out, what is generated, which test holds which
files together, and what to do after each kind of change. Read it before the
first change; the tests named here fail when a step is forgotten.

## Layout

```
main.go                       plugin server
internal/provider/            provider.go (schema, Configure, the address
                              registry.terraform.io/jamalshahverdiev/mlflow), config.go (provider block +
                              environment, and what a provider keeps for as long as it is configured: the
                              client, and the roles and workspaces it deleted), <name>_data_source.go,
                              <name>_resource.go, their tests;
                              what the resources share: object.go (the kinds of objects and the
                              sentences that are the same for all of them), workspace.go (the
                              workspace of an object, in the plan, the state and an import ID),
                              workspace_content.go (what a workspace holds, as the destroy of
                              mlflow_workspace asks the server for it),
                              clearing.go (the replacement for a value an older server cannot take
                              away), gateway.go (what the resources and data sources of the AI
                              Gateway share), gateway_endpoint.go (the models of an endpoint, for
                              its resource and its data source), choice.go (a value out of a list
                              that a newer server may have made longer, and a number as the server
                              keeps it), role_permission_resource.go (the types and the permissions
                              of a role permission, each with the release it came with, and the
                              forms of a pattern, which a permission of a single user shares),
                              role_assignment_resource.go (what the plan of a permission and of an
                              assignment leaves open of their role, and when an update is a move),
                              tags.go, validators.go
internal/client/              the HTTP client: do.go (the one request path), errors.go, retry.go,
                              paginate.go, server.go (what the server is), one file per API area
internal/client/testdata/     answers of real MLflow servers, byte for byte, replayed by the unit tests,
                              and the routes of each tested release (routes-<release>.txt)
internal/capability/          the table of what each group of objects needs from a server, the list of
                              tested MLflow releases, the oldest supported CLIs, and the guide rendered from them
internal/acctest/             what the acceptance tests share: the lane, the servers, provider blocks,
                              a second client, random names, users and workspaces for one test, the
                              table of the nine proofs every resource owes, the inbox for webhook
                              deliveries and for the calls of an endpoint to its model
                              (receiver.go), the CLI run as a user runs it (cli.go), and the last
                              release of the provider, installed from the registry (released.go)
internal/acctest/tally/       counts what a run of the acceptance tests did; hack/testacc.sh pipes into it
examples/                     provider/provider.tf, data-sources/<name>/data-source.tf,
                              resources/<name>/resource.tf and import.sh
templates/                    index.md.tmpl, guides/*.md.tmpl and resources/<name>.md.tmpl for the
                              documentation generator, and data-sources/<name>.md.tmpl for a data
                              source whose page says more than its description and its example
docs/                         generated; what the registries publish
test/server/                  compose.yaml and the auth app's configuration for the test servers, and
                              receiver.py, which records the webhook deliveries of the servers and
                              answers the call of an endpoint as a provider of models would
test/meta/                    tests of the repository itself: workflows, pins, docs, examples
hack/                         server.sh (test servers, and `mlflow gc` inside one), testacc.sh
                              (acceptance tests), and for a release: release.sh (the changelog and
                              the tag), archives.sh (checks and tries what was built),
                              check-install.sh (installs one version as a user does),
                              publish-release.sh (builds, signs, publishes), verify-release.sh
                              (waits for the registries); and for MLflow itself: mlflow-routes.sh
                              with mlflow-routes.py (the routes of a release, read off its image),
                              mlflow-upstream.sh (the newest release of MLflow, and its routes
                              against the client)
tools/                        a module of its own that pins the documentation generator
.github/workflows/            ci.yml, acceptance.yml, govulncheck.yml, upstream.yml (every day, against
                              the newest MLflow release), and release.yml for a pushed tag
.goreleaser.yml               what a release is built of; terraform-registry-manifest.json goes with it
RELEASING.md                  for the owner: the setup, the steps of a release, what to do when one fails
CONTRIBUTING.md, SECURITY.md  for everybody else; with .github/ISSUE_TEMPLATE/ and the pull request template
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
| the tested MLflow releases (`internal/capability`) | the Makefile default, the matrix of `acceptance.yml`, README, anything else that names a release; and the routes of each: `hack/mlflow-routes.sh <release> > internal/client/testdata/routes-<release>.txt` for a release that comes, and the file removed for one that goes | `TestNothingPinsAnotherMLflowRelease`, `TestMakefileDefaultsToTheNewestTestedRelease`, `TestEveryTestedReleaseHasALane`, `TestReadmeNamesEveryTestedRelease`, `TestEveryTestedReleaseHasItsRoutes`, `TestEveryRouteOfTheClientIsOneTheTestedReleasesServe` |
| add a call to the client, or change the path of one | its entry in the table of calls of its test file (`experimentCalls` and its neighbours), and a new table in `everyCall` of `routes_test.go`. A path of a part of the API that the client did not call before gets its row of the capability table in `areas` there. A route that a tested release does not have is a call the provider must not send to it: the capability table says from which release on, and the resource asks before it calls. A second path for the same call is a second function with a literal of its own, never a branch in the first | `TestEveryRequestOfTheClientIsSentByATest`, `TestEveryRouteOfTheClientIsOneTheTestedReleasesServe` |
| the oldest supported Terraform or OpenTofu (`internal/capability`) | `hack/testacc.sh`, the matrix of `acceptance.yml`, README | `TestCLIFloorsAgree` |
| the capability table | run `make docs` | `TestCompatibilityGuideMatchesTheTable` |
| a provider attribute or its environment variable | its `MarkdownDescription` (name the variable), `EnvironmentVariables` in `config.go`, then `make docs` | `TestProviderDocsNameEveryAttributeAndEnvVar`, `TestEnvironmentVariables` |
| add a data source or resource | `examples/data-sources/<name>/data-source.tf`, or `examples/resources/<name>/resource.tf` and `import.sh`, which has two commands: an id the resource takes, and the same id behind `team-a/`; then `make docs`. The code lives in `internal/provider/<name>_data_source.go` or `<name>_resource.go`, and every operation starts with `data.server(ctx, capability.<Feature>)`. A resource gets its `kind` in `object.go`, and what it shares with the others (`workspaceAttribute`, `planWorkspace`, `importWorkspace`, `tagsAttribute`, `writeTags`) it takes from there and does not copy | `TestEveryResourceHasExamplesAndImport`, `TestImportExamplesAreIDsTheResourcesTake`, `TestEverySchema`, `TestEveryOperationAsksWhatTheServerIs` |
| add a resource whose objects are in no workspace, as `mlflow_workspace` and `mlflow_user` are, or one that names none because its object is in the workspace of another one that it names by an id, as `mlflow_role_permission` and `mlflow_role_assignment` are | `notInAWorkspace` in `internal/provider/provider_test.go`; its `import.sh` has one command, the id alone, and its `ImportState` refuses a workspace in front. It has no `workspace` attribute and its calls are `bare`. Where the id is a name that may hold any character, a slash included, as the name of a user, nothing can be refused: the resource goes into `importedWhole` there as well, with the attribute the id goes to, and its `ImportState` takes all of such a text as the name | `TestImportExamplesAreIDsTheResourcesTake` |
| the shortest password or the longest name of a user (`minPasswordLength`, `maxUsernameLength` in `internal/provider/user_resource.go`) | the cases at the limits in the three unit tests, and the lengths in `TestAccUserResource_limits`; the descriptions and the errors read the constants; then `make docs` | `TestUserValidate`, `TestUserApplyRefusesWhatNoPlanKnew` and `TestUserImport`, which hold the provider to the constants. `TestAccUserResource_limits` holds the server on PostgreSQL to the same numbers, asked directly: it does not fail for a constant that lets more through |
| a call of the client that writes to a user or to what a user holds (a role that is given or taken, a permission that is granted or revoked), or a helper of the acceptance tests that puts a user into a configuration | `writesToAUser` in `test/meta/users_test.go`: a function of the acceptance tests that calls one of them, or that has a block of `mlflow_user`, of `mlflow_role_assignment` or of `mlflow_user_permission` (`userResourceTypes`, for a resource that is new to them), names the administrator of the test servers nowhere but in a read or a login (`namesAUserFreely`, and a call that is handed `AdminPassword`). A new call that only reads or logs in goes into that list, as `userDataBlock` is, which renders the data source of a user: a lookup of the administrator changes nothing. A configuration that is a constant or a variable of the package is read as a function is, and the helper that gives it its users is in `writesToAUser`, as `withNames` of the test of the released state is: the function that applies such a configuration has no user in its own text | `TestNoTestChangesTheAdministratorOfATestServer`, and `TestAdministratorIsSeenInAFunctionThatWritesToAUser`, which holds it to the detours it sees: a variable, a text that is put together, a block written by hand, a configuration of the package |
| a group of objects of the basic-auth app gets its first resource | the label of its row of the capability table, which names what has a resource and nothing else: `capability.Auth` for what an administrator alone manages, `capability.Roles` for what a user who may manage a workspace manages too; and the sentences of `internal/capability/guide.go`, of `templates/index.md.tmpl` and of the pages of `mlflow_user` and `mlflow_role` that say what is not managed; then `make docs` | `TestCompatibilityGuideMatchesTheTable` |
| the types or the permissions of a role permission (`roleResourceTypes`, `rolePermissions` in `internal/provider/role_permission_resource.go`), or the row of the capability table that says from which release on a server has one | the lists in `TestAccRolePermission_choices` and in `TestReleasedOn`, the table of patterns in `templates/resources/role_permission.md.tmpl` for a type whose pattern has a form of its own, then `make docs`: the descriptions of `resource_type` and of `permission` are written from the two lists, for `mlflow_role_permission` and for `mlflow_user_permission`, which has the same types without `workspace` (`userResourceTypes`) | the acceptance test, which holds its lists to the docs and to what the server of the lane lists itself; `TestReleasedOn`; `TestUserResourceTypes` |
| the longest name or description of a role, or the longest pattern of a permission (`maxRoleNameLength`, `maxRoleDescriptionLength`, `maxResourcePatternLength`) | the cases at the limits in `TestRoleValidate` and `TestRolePermissionValidate`, and the lengths in `TestAccRoleResources_limits`; the descriptions and the errors read the constants; then `make docs` | `TestRoleValidate` and `TestRolePermissionValidate`, which hold the provider to the constants. `TestAccRoleResources_limits` holds the server on PostgreSQL to the same numbers, asked directly with one character more: it does not fail for a constant that lets more through |
| the release from which the basic-auth app refuses to rename, or to delete, a registered model that a permission of a role names, and to rename one to a name that a user holds a permission for (`capability.ModelGrantsChecked`) | the sentences about it in `templates/resources/registered_model.md.tmpl`, in `templates/resources/role_permission.md.tmpl` and in `templates/resources/user_permission.md.tmpl`, then `make docs` | `TestAccRolePermission_modelOrder`, which expects each refusal from its release on, and before it a model that is renamed or deleted with the permission left behind; for a permission that goes to another role beside a model that is replaced, the refusal from the release that refuses a delete on, and before it the apply that goes through |
| the release from which a server refuses a workspace an artifact root that is a relative path (`capability.WorkspaceRootChecked`) | the paragraph about such a root in `templates/resources/workspace.md.tmpl`, then `make docs` | `TestWorkspacePageDatesTheRelativeRoot`, which holds the sentence of the page to it; `TestAccWorkspaceResource_nameConflict`, which has the second client store such a root on a lane before that release, and expects the refusal of the server from it on |
| the release from which the basic-auth app checks who reads, changes or deletes a workspace (`capability.WorkspaceAccessChecked`), or the one from which it lets a holder of a role read one (`capability.WorkspaceReadWithARole`) | the paragraph about it in `templates/resources/workspace.md.tmpl`; the compatibility guide, the sentence of `workspaceFailure` and `TestAccWorkspaceResource_notAnAdministrator` read both; then `make docs` | `TestCompatibilityGuideMatchesTheTable`, `TestWorkspaceRead` |
| add a resource that exists only with the basic-auth app and whose import with a workspace in front asks the server what it is | `needTheAuthApp` in `internal/provider/provider_test.go` | `TestImportExamplesAreIDsTheResourcesTake` |
| what the server lets a user who manages a workspace grant to a single user (seen by hand, release by release) | the table under "Who can manage permissions" in `templates/resources/user_permission.md.tmpl`, and the items about it under "What MLflow does"; then `make docs` | nothing: no lane has the releases in between, and the provider passes the server's refusal on |
| what the destroy of a workspace asks the server for (`lookInto` in `workspace_content.go`) | `listedKinds` and `comparedTables` there, the list under "What counts as empty" in `templates/resources/workspace.md.tmpl`, then `make docs`. A kind that only newer releases have gets a row of the capability table with `NotManaged`, and its path a line in `areas` of `routes_test.go`. A request that is new to the look gets its case in `TestWorkspaceDeleteStopsAtAQuestionThatFails` and its kinds in `TestWorkspacePageNamesEveryKindOfTheLook` | `TestWorkspaceDelete`, which holds the requests of a look and the sentence; `TestWorkspaceDeleteStopsAtAQuestionThatFails`, which has every request of a look fail once; `TestWorkspacePageNamesEveryKindOfTheLook`, which holds the list of the page and `listedKinds` to what a look finds; `TestEveryRouteOfTheClientIsOneTheTestedReleasesServe` |
| add a data source for a type that has a resource, or an attribute to one of the two; or an attribute that takes the value of an attribute of another type | what only one of the two has, in `both` of `TestDataSourcesAgreeWithTheirResources` (`internal/provider/provider_test.go`), and the pair of the two attributes there | `TestDataSourcesAgreeWithTheirResources` |
| add a resource, or rename one of its acceptance tests | its row in `internal/acctest/proofs.go`: the test that holds each of the nine proofs. A test that holds the import of several resources has an import step for each, with `ImportStateVerify` | `TestEveryResourceHasTheNineProofs`, which counts those steps and, for every other proof, reads names alone: it does not tell for which of the resources of such a test a step is |
| a workflow | pin each action by commit hash with `# vX.Y.Z`, one `uses` to a line; keep `permissions: contents: read`, a timeout on each job, triggers on pull requests, main and schedules only; no secrets, no `continue-on-error`, no `|| true`, no `if` beyond the ones the test lists, no environment, no expression but the ones the test lists, and none but `matrix.*` inside a script. A key that no workflow had before, such as `shell` or `defaults`, is refused until the types of the test have it: add it there together with a check of what it may say | `TestActionsArePinnedByCommit`, `TestWorkflowsAreLeastPrivilegeAndBounded`, `TestWorkflowsCannotPassWithoutChecking`, `TestWorkflowsReadNoSecret`, `TestNoExpressionOfTheEventReachesAShell`, `TestUnknownKeysOfAWorkflowAreRefused` |
| `release.yml` | it alone starts for a tag, and its job `publish` alone has `contents: write`, the environment `release`, the two secrets and the token. What each job runs and waits for, and the inputs of its checkout and of setup-go, are spelt out in the test | `TestReleaseWorkflowPublishesOnlyWhatWasChecked` |
| the interval, the number of questions or the number of tries of `hack/verify-release.sh` (the defaults of `VERIFY_INTERVAL`, `VERIFY_ATTEMPTS` and `VERIFY_INSTALL_ATTEMPTS`), or the timeout of the two jobs of `release.yml` that run it | the other of the two: the script sleeps between two questions and between two tries, and five minutes of the job are left over. The workflow sets none of the three variables, so its jobs run with the defaults; the numbers and the arithmetic in the header of the script; the minutes in step 7 of `RELEASING.md`, and the tries under "A registry lists a version and the CLI does not install it" there | `TestVerifyReleaseFitsItsJobs` |
| the exit status of `hack/check-install.sh` for an `init` that failed | `NOT_INSTALLED` in `hack/verify-release.sh`, which tries again after that status and after no other | `TestCheckInstall`, `TestVerifyRelease` |
| the heading of `RELEASING.md` about a version that a registry lists and the CLI does not install | `UNINSTALLED` in `hack/verify-release.sh`, whose way on names it | `TestVerifyRelease` |
| a key of `.goreleaser.yml` that was not there before | `goreleaserConfig` in the test. Many keys of goreleaser run a command or publish somewhere else, and none of those belongs here | `TestGoreleaserRunsNothingElse` |
| the newest Terraform or OpenTofu of the acceptance matrix | every other workflow that installs one | `TestWorkflowsInstallTheNewestCLIOfTheMatrix` |
| the platforms or the file names of a release (`.goreleaser.yml`) | `PLATFORMS` in `hack/archives.sh`, the list in the test, and the number of archives in `RELEASING.md`. The changelog gets a line as for any change, which no test asks for | `TestArchivesAreWhatTheRegistriesRead` |
| the protocol `main.go` serves, or its variable `version` | `terraform-registry-manifest.json`; the linker flag in `.goreleaser.yml` | `TestManifestNamesTheProtocolThatIsServed`, `TestArchivesAreWhatTheRegistriesRead` |
| a Makefile target, a script or a secret that `RELEASING.md` names | `RELEASING.md` | `TestReleasingNamesWhatExists` |
| the commands that tag a release | the block in `RELEASING.md`, joined with `&&`: whatever can refuse the tag runs before the push | `TestReleasingChecksTheTagBeforeThePush` |
| the step that compares the generated files, in `ci.yml` or `release.yml` | `generatedFilesCheck` in the test | `TestChecksWorkflowKeepsItsChecks`, `TestReleaseWorkflowPublishesOnlyWhatWasChecked` |
| the acceptance matrix | every lane is one row under `include` with `mlflow`, `cli` and `cli-version`; the job passes all three on | `TestLanesRunWhatTheyDeclare`, `TestEveryTestedReleaseHasALane`, `TestCLIFloorsAgree` |
| a Makefile target or a script under `hack/` | the workflows that call it; the recipes of `test`, `testacc`, `server-up` and `server-down` are spelt out in a test | `TestWorkflowsCallMakeTargetsThatExist`, `TestScriptsExistAndAreExecutable`, `TestMakefileRunsTheWholeSuite` |
| add or remove an acceptance test or subtest | `ACCEPTANCE_TESTS` in `hack/testacc.sh`; a full run prints the number | the run itself: `make testacc` fails on another number |
| add a test whose name starts with `TestAcc` | it is an acceptance test: it asks for a server of the lane (`acctest.Use`), or, where it drives the CLI against none of them, whether the run is one of the acceptance tests (`acctest.Enabled`). A unit test gets another name, `TestAccess...` included | `TestOnlyAcceptanceTestsStartWithTestAcc` |
| a release of the provider is published | in the first pull request after it: `LastRelease` in `internal/acctest/released.go`, and the resources and data sources of that release in `releasedConfiguration` of `internal/provider/released_state_test.go`, each with every attribute a configuration can set, and each resource a second time without them; a resource that only an import leaves without them gets an `import` block and is made by the test, a resource that a place of the test cannot have goes into the part of the configuration that `released.on` gives to the places that can, and a data source that reads an object of the configuration refers to its resource; the entries of `upgraded` there go, for the schema versions that the release has. Not in the pull request that prepares the release: no registry has the version then | `TestReleasedStateTestFollowsTheLastRelease`, which fails when the release after it is prepared, a pre-release of it included; `TestAccReleasedState`, which holds the configuration to the schema that the installed release gives and names each entry of `upgraded` that is left over |
| add a state upgrader and a schema version | its entry in `upgraded` of `internal/provider/released_state_test.go`: the resource, the attribute as the last release wrote it, the name it has now (none when it is gone), how its value is written now, and the schema version | `TestAccReleasedState`, which otherwise reports the attribute as lost or changed |
| `upstream.yml`, `hack/mlflow-upstream.sh`, `hack/mlflow-routes.sh` or `hack/mlflow-routes.py` | the workflow runs `make upstream-routes` and names no release and no variable; the script names the test of the client it runs (`ROUTES_TEST`), which is the one test that reads the list the script writes, and waits for the line in which that test says what it compared (the release, and the number of routes that the script wrote); a list starts with the release that the MLflow of the image says it is; a release from outside is three numbers before it is used | `TestUpstreamWorkflowLooksAtTheNewestRelease`, `TestUpstreamRoutesCannotPassWithoutComparing`, `TestUpstreamFindsTheNewestFullReleaseWithAnImage`, `TestRoutesScriptAsksTheReleaseForItsRoutes`, `TestMakefileRunsTheWholeSuite` |
| which servers the acceptance tests run | nothing: CI always runs all four | `TestLanesDeclareAllServers`, `TestWorkflowsCannotPassWithoutChecking` |
| add a test server | `Servers()` and what its name promises in `internal/acctest/lane.go`, `ALL_SERVERS` and its address in `hack/testacc.sh`, the default of `hack/server.sh up` and its `gc`, `MLFLOW_ACC_SERVERS` in the Makefile, the service in `test/server/compose.yaml` | `TestLanesDeclareAllServers`, `TestMakefileRunsTheWholeSuite`, `TestTestaccSetsUpTheRun`, `TestServerScriptRemovesAnExperimentForGood`, `TestComposeServersAreWhatTheirNamesPromise` |
| what a server of `test/server/compose.yaml` is started with (database, static prefix, administrator, workspaces) | `gc` in `hack/server.sh`, which gives the same to `mlflow gc`, and `--workspace default` for a server with workspaces | `TestServerScriptRemovesAnExperimentForGood` |
| the receiver of the webhooks: its port, its name on the network of the servers, its program | `receiver.py`, `compose.yaml`, `receiverInside` in `internal/acctest/receiver.go`, the address in `hack/testacc.sh` | `TestReceiverIsWhereTheServersAndTheTestsLookForIt` |
| the port or the static prefix of a test server, its administrator, or the configuration of its auth app (`test/server/*.ini`) | the address in `hack/testacc.sh`; `AdminUsername`, `AdminPassword` and `ChecksEveryLogin` in `internal/acctest/lane.go` | `TestTestServersAreReachedAsTheyAreStarted` |
| the provider's address | `Address` in `internal/provider/provider.go`, then the examples, the README and `make docs` | `TestProviderAddressIsTheSameEverywhere` |
| a Terraform or OpenTofu release named in the README, the changelog or the docs | it has to be one the acceptance matrix runs | `TestNothingNamesAnotherCLIRelease` |
| an `MLFLOW_` variable named in the README, the changelog or the docs | it has to be one the provider reads, or one of the few settings of the server that the test lists. The test servers are started with each of those but the switch of the AI Gateway, which a server names itself in the recorded answer `gateway-disabled.json` | `TestDocsNameOnlyVariablesTheProviderReads` |
| an MLflow release named in a page | it has to be a tested one, or the release of a row of the capability table | `TestNothingPinsAnotherMLflowRelease` |
| what the test servers take as the address of a gateway secret (`MLFLOW_GATEWAY_API_BASE_ALLOWED_SCHEMES` and `MLFLOW_GATEWAY_API_BASE_ALLOW_PRIVATE_IPS` in `compose.yaml`) | nothing: every server takes `http` and private addresses, for the receiver, and the guide to the AI Gateway names both settings | `TestReceiverIsWhereTheServersAndTheTestsLookForIt`, `TestDocsNameOnlyVariablesTheProviderReads` |
| the release a scope of a budget policy starts with (`capability.GatewayBudgetEndpointScope`, `GatewayBudgetUserScope`) | the table of scopes in `templates/resources/gateway_budget_policy.md.tmpl` and the description of `target_scope`, then `make docs` | `TestNothingPinsAnotherMLflowRelease`, which lets a page name the release of a row and no other |
| what is left to a server newer than the tested releases: a function with the condition `capability.Newest().Less(...)`, or a `choice` | the paragraph about such a server in `internal/capability/guide.go`, which names each by the `what` of its `choice`, then `make docs`; a file that is new to the condition goes into the test as well | `TestCompatibilityGuideNamesWhatIsLeftToANewerServer` |
| the units of the span of time of a budget policy (`client.BudgetDurationUnits`) | `longestSpan` in `internal/provider/gateway_budget_policy_resource.go`: 1000 years in the new unit, which the description of `duration_value` lists from there and calls about 1000 years; then `make docs` | `TestLongestSpanIsAThousandYearsInEveryUnit` |
| a row of the capability table that asks for a database, for a group of objects that had none | the description of `store_type` of the `mlflow_server` data source, then `make docs` | `TestStoreTypeSaysWhatNeedsADatabase` |
| a configuration of a page that has a budget policy (an example, a guide, the README) | each of its endpoints has `usage_tracking = true` and an experiment: the server counts nothing for an endpoint without it | `TestBudgetsOfThePagesCountSomething` |
| the description of a resource or a data source (the `MarkdownDescription` of its schema) | no link to a page in it; the text of its template links | `TestNoFrontMatterNamesAFile` |
| the events of a webhook (`knownEvents` in `internal/provider/webhook.go`) | the list in `TestAccWebhookResource_events`, then `make docs` | the acceptance test, which holds its list to the docs and to the server |
| a value of a setting of the gateway that is a choice (`knownRoutingStrategies`, `knownFallbackStrategies`, `knownBudgetUnits`, `knownBudgetActions`, `knownTargetScopes`, `client.BudgetDurationUnits`) | the lists in `TestAccGatewayEndpoints_choices`, then `make docs` | the acceptance test, which holds its lists to the docs and to the server |
| the provider of models of a test that has a server call an endpoint (`InvokeGatewayEndpoint`) | `modelProviderHosts` in `test/meta/server_test.go`, with the host MLflow calls for that provider when a secret names none, and the same host under `extra_hosts` in `compose.yaml` | `TestOnlyTheReceiverIsCalledAsAModel`, `TestReceiverIsWhereTheServersAndTheTestsLookForIt` |
| anything a user can see | a line under `## Unreleased` in `CHANGELOG.md` | `TestChangelogHasAnUnreleasedSection` |
| the version constraint in the README, or its note that nothing is published yet | nothing: `hack/release.sh prepare` writes the one and takes out the other. No other page or example has a constraint | `TestReadmeSaysWhatIsReleased`, `TestNoVersionConstraintIsWrittenByHand` |
| the path or the body of the call that takes a role from a user or removes a permission of a role (`UnassignRole`, `RemoveRolePermission` in `internal/client/roles.go`) | the request that the error of a move names for what it left on the server (`unassignRequest`, `removeRequest` in `internal/provider`), and the two paths in `templates/resources/role_assignment.md.tmpl` and `role_permission.md.tmpl`, then `make docs` | `TestRequestsThatAMoveNamesAreTheOnesItSends`, which holds the two texts to what the provider sent; nothing holds the pages |
| a file name or a heading of a page | the links to it. In `docs/` a link goes to another page of `docs/`, relative and with `.md` | `TestLinksLeadSomewhere` |
| add a page to `docs/` (a guide, a data source, a resource) | a link to it in `templates/index.md.tmpl` and in the README | `TestIndexLinksToEveryPage` |
| a configuration in the README, on the index page or in the guides to importing, soft delete, secrets, workspaces, the AI Gateway and access management | the test that runs it, when a value changes that the test replaces. The guide to access management also has the values of its variables, a block in `hcl` that the test writes into `terraform.tfvars`; its test makes later changes by replacing texts of the page (the description of the workspace, the entry of one member, and the lookup of the role, in whose place it puts the fragment in `hcl` that the page has with a `terraform_data` resource), holds the lookup of that fragment to the lookup of the configuration, and plans the import blocks that the guide to importing has for the resources of access management: a block that is added there, or an id of one, is added to the test | `TestAccDocs_*` in `internal/provider/docs_test.go` |
| what the data source of a user asks of a server (`capability.UserRead`), or who the server shows a user, the roles of a workspace or the list of the workspaces | the sentences about it in `internal/capability/guide.go`, in the descriptions of the four data sources of access management and in the table of `templates/guides/access-management.md.tmpl`, then `make docs` | `TestCompatibilityGuideMatchesTheTable`; the sentences of the errors are held by `TestRoleDataSourceRead`, `TestUserDataSourceRead` and `TestWorkspaceDataSourceRead`, and nothing holds the table of the guide |
| what the issue forms ask | nothing, but both ask for the versions and for how the server is deployed | `TestIssueFormsAskWhatDecidesABug` |
| add a data source or resource | its name in the README, and an entry in the changelog that starts with ``- Resource `<name>` `` or ``- Data source `<name>` `` | `TestReadmeAndChangelogNameEveryResource` |
| add or remove a file of `internal/client/testdata` | its row in the README of that directory | `TestEveryRecordedAnswerIsListed` |
| imports of `internal/client` or `internal/capability` | keep them free of the framework | `TestClientAndCapabilityStayFreeOfTheFramework` |

## Rules of the code

- **One request path.** Every HTTP request goes through `do` in
  `internal/client/do.go`; every API method goes through `call`, which first
  makes sure the server is one the provider accepts.
- **A request is written as a literal, one to a function.** `request{...}` is
  how the tests find every request the client can send, and the function it
  is in is how they tell that a test sent it. Each is held to the routes of
  every tested release (`routes_test.go`): MLflow removes and moves routes
  between releases, and a route that is gone is otherwise found by the apply
  of a user.
- **The method and the path of a request are in its literal**, written from
  constants, the parameters of the function and the helpers that build a
  path. A function that chose between two paths in a branch would be run by
  a test for one of them, and the other would be held to no list. So a path
  that MLflow moved gets a function of its own for the releases that have
  it, with its call in the tables. Nothing outside `do.go` makes or sends a
  request of `net/http`.
- **Errors are classified by MLflow's `error_code`, not by the HTTP status.**
  `RESOURCE_ALREADY_EXISTS` is a 400; `INVALID_STATE` and `FEATURE_DISABLED`
  are 500. A 404 without an `error_code` is a missing route
  (`IsRouteMissing`), never "the object is gone" (`IsNotFound`).
- **A write is never sent twice unless the answer proves it was not
  applied.** Only 429 proves that. See `retryable` in `retry.go`. Do not add
  500, 502 or 504 to the statuses a write is retried on. MLflow's own 503
  (`TEMPORARILY_UNAVAILABLE`) is retried only for a request marked
  `idempotent`: setting a value, deleting an object. Never mark a create.
  A search that MLflow takes as a POST is no write: it is marked `reads`
  and is repeated, and reported, as a GET is.
- **A write whose fate is not known is resolved, not reported.** For such an
  error `client.IsAmbiguousWrite` is true. A resource that gets it from a
  create looks the object up by its name before it fails; otherwise the next
  run is told that the object the provider made already exists. When the
  name is held, the error says so and gives the import command: the provider
  cannot tell whether its own request made the object, and takes over
  nothing on a guess. A destroy that gets it from the delete reads the
  object before it says what became of it: no diagnostic states what the
  server was not asked. A destroy that the basic-auth app refuses reads the
  object too: the 403 is also its answer for an object that is gone, which
  the object is when the client sent the delete a second time after
  MLflow's 503.
- **A create never adopts.** A name that is taken is an error with the exact
  `terraform import` command for the holder, found by a lookup and never
  read out of the server's message. The provider is not told which CLI runs
  it, so the command is followed by the note that OpenTofu's is
  `tofu import` (`importCommandNote`). Where the API would overwrite
  without a word, as it moves an alias that exists, the create asks first
  whether there is something to overwrite, and refuses.
- **An error can come after the write was applied.** Under the basic-auth
  app a create and a rename of a registered model have a second step, the
  permissions that name the model, and its failure is answered after the
  model was stored or renamed: with MLflow's 503, which
  `client.IsAmbiguousWrite` recognises, or with the error of the database
  (`client.IsBadRequest`). For both the resource asks the server what it
  holds before it reports, as for a lost answer.
- **A rename is an update in place** where the API has one and a
  replacement would lose data: a registered model keeps its versions. The
  state gets the new name as soon as the server has it, also when a later
  step of the same update fails: read under the old name, the object would
  be gone and the next plan would create a second one.
- **An attribute `id` is for an id the server gives.** A registered model
  is known by its name, which can change, and an alias by the name of its
  model and its own: neither resource has an `id`, which would be a copy of
  other attributes. The import ID is built from those attributes, and
  `ImportStateVerifyIdentifierAttribute` names one of them in the tests.
- **A prompt is not a registered model to the provider.** MLflow keeps
  prompts in the model registry, as registered models that carry the tag
  `mlflow.prompt.is_prompt`, with whatever value
  (`RegisteredModel.IsPrompt`). The provider never creates over one,
  imports one, changes one or deletes one, and refuses the tag keys that
  would make one. It neither creates nor imports an alias of one. The data
  source reads one as what it is.
- **The state after a create or an update is a read of the server**, never
  the plan. A create that succeeded and could not be read back still writes
  the id to the state, with its error. An alias has no id and its write
  answers nothing: what the server confirmed is written as it was sent
  (`pointAlias`). The same holds when the read was cut short by Ctrl-C.
- **A Read drops a resource from the state for one reason only:**
  `client.IsNotFound`, or an id that now belongs to another object: for an
  experiment an id with another creation time, for a registered model a
  name with another creation timestamp, which the read says in a warning,
  because the create that the plan then shows will find the name taken.
  An alias is gone when its model is, when the model does not list it, and
  when the version it points to answers `client.IsNotFound`: the two older
  tested releases keep listing such an alias. It also leaves the state,
  with a warning, when its model was created at another time than the state
  says (`model_creation_timestamp`): an alias is known by the name of its
  model and its own, and the alias of a model that took the name is
  somebody else's. Update and Delete read the model first and neither move
  nor delete such an alias. Never for a 403, a 404 page or a missing
  workspace.
- **The workspace of an object is kept in its state** and every call for the
  object goes there (`inWorkspace`), not to the workspace the provider is
  configured for at that moment. A change of either is a replacement in the
  plan (`ModifyPlan` of the resource), never a search in the new workspace.
  A replacement that follows from the provider's workspace alone would hit
  every object that names none, so the plan first asks whether the server
  has that workspace (`PingWorkspace`) and fails when it does not. A
  workspace that the resource names itself is not asked for: the same apply
  may create it.
- **An error about a workspace the server does not have says where the name
  came from** (`workspaceOrigin`): the resource, the data source, the import
  ID or the provider. Only for a resource that is in the state does it speak
  of the state. The sentence, like the one about a refusal of the basic-auth
  app, is written once and names the object through its `kind`
  (`kind.explain`).
- **A refusal for a resource that is in the state names the way out of the
  state.** On a server with workspaces the basic-auth app refuses a user who
  is not an administrator to read what does not exist, so a resource whose
  object is gone fails every plan there and never reads as gone. The
  explanation of a 403 then names `terraform state rm`; for a create, an
  import or a data source it does not. It names the command and no
  `removed` block, which OpenTofu answers with the same refused read.
- **An object whose answers do not name its workspace is in the workspace
  the request went to** (`workspaceOf`): a registered model, unlike an
  experiment, is returned without one. On a server without workspaces that
  is `default`, as the server reports for an experiment.
- **On a server without workspaces `workspace` may be `default` and nothing
  else** (`withoutWorkspaces`). It is what the state shows there, so it is
  what `terraform plan -generate-config-out` writes and what
  `workspace = <resource>.workspace` evaluates to. It selects nothing: no
  request carries the header. An import ID may have it in front there, where
  an ID has a workspace on a server with workspaces (`importWorkspace`), and
  the state of the import is the one of the ID without it: the read writes the
  name. Any other name in front is the error it is for the attribute.
- **The plan of an object that does not exist yet does not need the
  server.** When the server does not answer, or a proxy answers for it
  (`client.IsPassing`), `ModifyPlan` warns and leaves open what only the
  server can tell: the same apply may start the server, and Terraform plans
  the object again during the apply, before the create. A refusal of the
  server, and any failure for an object that is in the state, is an error.
- **A destroy that can lose data needs `force_destroy`.** A replacement is a
  destroy. What counts as data is named in the description of the attribute,
  and is asked for before anything is changed, so that a refusal leaves the
  server as it was. For a registered model that is a version, read off the
  model itself.
- **A refusal of the server that the provider can name is named.** The
  newest tested release does not rename or delete a registered model while
  a role holds a permission on exactly its name, and says so as
  `INVALID_PARAMETER_VALUE` (`client.IsInvalidParameter`). With the names
  the validators let through, that is what such an answer to a rename or a
  delete means under the auth app, and the diagnostic says what to remove
  (`modelRefusal`). The same release answers in that code a rename to a
  name that a user holds a permission for directly, and the sentence covers
  both.
- **A destroy ends in one state or fails.** An experiment is left deleted
  under its tombstone name, also when somebody had deleted it before: it is
  then restored, renamed and deleted again. There is no destroy that
  succeeds with a warning and leaves the name in use.
- **No statement of the server's database reaches a diagnostic**, and where
  MLflow tells in the words of its database that a name is taken (a create,
  a rename), none of those words do. The client cuts every message before
  the statement. The resource asks the server who holds the name and writes
  its own sentence, also when that question fails or finds nobody.
- **A length is counted in characters**, as MLflow and its database count
  (`stringvalidator.UTF8Length...`), not in bytes.
- **"Not found" is about the object only.** `IsNotFound` is what lets a Read
  drop a resource from state. It is false for a missing route
  (`IsRouteMissing`) and for a request that went to a workspace the server
  does not have (`IsWorkspaceMissing`): with a misspelt workspace every
  object would otherwise read as deleted. Calls about workspaces themselves
  are sent without a workspace.
- **An idle connection is dropped before the server drops it**
  (`idleConnTimeout`). MLflow's web server closes one after 5 seconds, or
  after 2 with gunicorn. A write that is sent at that moment ends with `EOF`,
  and nobody can tell whether it was applied.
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
- **What an older server cannot do is planned, never sent in vain.** Before
  MLflow 3.16.0 an update cannot take the description or the secret away from
  a webhook: the server answers with a success and keeps both. Before 3.17.0
  no update takes the `auth_config` away from a gateway secret. The rows
  `capability.WebhookClearing` and `capability.GatewaySecretClearing` say from
  which release on a server can, and for an older server, or one that does not
  tell its release, the plan is a replacement (`planReplacementToClear`).
  Whether a value that is not known yet turns out to be null no plan can tell,
  and an apply cannot turn its update into a replacement, so the plan warns of
  it (`warnOfOpenReplacement`). An update of a gateway secret that gets there
  all the same sends nothing: the older server would store the request that
  clears the map on a newer one.
- **A replacement says what it may lose without a trace.** The server does not
  tell whether a webhook has a secret, and the state knows only of one that the
  configuration gave it. A plan that replaces a webhook whose state and
  configuration have no `secret_wo_version`, for whatever reason, warns that
  the new one will not sign its calls (`warnOfLostSecret`).
- **A secret is a write-only attribute, `<x>_wo`, with a number
  `<x>_wo_version`.** The code reads the value from the configuration and from
  nowhere else, sends it on a create and when the version changed, and at no
  other time. The state keeps the version. The two attributes need each other,
  and a version whose secret turns out to be null at the apply is an error
  before anything is sent. After an import the state has no version, so a
  secret in the configuration is planned and sent. When an update was not
  confirmed, or not read back, the state keeps the old version: the next apply
  sends the secret again. The value of a gateway secret is required, so there
  every import ends with an apply that sends the value of the configuration.
  The password of a user is the one secret that a create needs and an import
  must not: see the rules about users.
- **What the server shows of a secret is no more in the state than the secret.**
  MLflow answers every read of a gateway secret with its values masked, and the
  mask of a value of eight characters is seven of them. The state has the keys
  (`secret_value_keys`), which are names. They decide nothing: a plan keeps
  them as the state has them unless the version of the value changes
  (`keysOfSentValue`), so other keys on the server show after a refresh and
  plan no update. Neither the keys nor a mask tell whether the server holds the
  value of the configuration. A secret without a value has no keys, which is
  an empty set in the state of the resource and of the data source, and never
  null: `length()` of null is an error (`gatewaySecretState`).
- **No value of a secret reaches a diagnostic.** The provider writes none into
  its own sentences, and what a server says after a request that carried one
  goes through `withoutValues`.
- **What has no unique name is never looked up by one.** The id of a webhook is
  in the answer to its create and nowhere else. When that answer is lost, the
  error lists the webhooks with exactly the settings that were asked for, each
  with its time of creation and its import command, and the provider takes over
  none of them, not even a single one (`unconfirmedWebhook`). A list without
  such a webhook does not prove that the create was not applied: when a proxy
  gave up, the server may still be at work on it. The error says so, and does
  not say to apply again.
- **A success that is not in MLflow's words is no success.** The login page of
  a proxy, or JSON without the id of the new object, is a `client.AnswerError`.
  To a write it is the same as an answer that was lost
  (`client.IsAmbiguousWrite`).
- **An object of the AI Gateway that has a name is found through the list.**
  MLflow reads a secret and a model definition by their ids and by nothing
  else, and an endpoint by its name on the newest tested release alone. A
  create whose name is taken, whose answer was lost or that the database
  refused looks the holder up in the list of its workspace (`nameConflict`),
  and so does a rename onto a name that is taken. These lists are not paged.
  What a refusal of the database leaves open depends on the server. MLflow
  creates an object of the gateway in one transaction, so without the
  basic-auth app the refusal stored nothing and the holder was there before:
  that is how such a server says that the name of an endpoint is taken, and
  the error is "already exists". With the app the refusal can come from the
  step after the object was stored, and the error leaves open whose it is.
  A data source that is given a name does the same and then reads what it
  found by its id (`lookUp`): the list shows a user what the read refuses,
  and the error then says that, and not that there is no such object.
- **An import command is given for what the provider's user can read.** The
  basic-auth app does not filter the lists of the gateway by owner, and on a
  server with workspaces it refuses a user who is not an administrator the
  read of what somebody else created. So a create reads the holder it found
  in the list by its id before it names the import (`holderLookup`): after a
  refusal the error names the holder and gives no command, which the server
  would refuse in the same way.
- **A refused create of a gateway secret on a server with workspaces names the
  role.** A secret names nothing of somebody else, so the one reason for the
  refusal is a user without a role in the workspace, which the sentences
  about every refusal do not mention (`needsARole`).
- **"Not found" is about the object the call was for, and a write that names a
  second object asks which.** A model definition is created and updated with
  the id of a secret, and MLflow answers a secret it does not have in the code
  of an object that is gone. For a create that can only be the secret. For an
  update the model definition is read: it is gone only when that read says so
  (`modelDefinitionUpdateFailure`). The Read of a model definition names
  nothing but itself, and a model definition whose secret was deleted comes
  back without one, which is a change the plan shows.
- **A secret that is in use is deleted, and the destroy says whom it left.**
  MLflow does not refuse the delete, and neither does the provider: Terraform
  replaces a secret by destroying the old one before the model definitions of
  the same configuration get the new one, and a refusal would break that for
  everybody who has not asked for `create_before_destroy`, which works only
  with another name. The destroy asks first which model definitions use the
  secret, which the server no longer knows afterwards, and warns with their
  names when it is done.
- **A model definition that an endpoint uses is not deleted, and that is no
  fault of the server.** MLflow says so as `INVALID_STATE` with the status
  500: it is sent once, nothing was applied, and the diagnostic names the
  endpoints, which their list tells in one request (`attachedTo`).
- **A gateway that is switched off is said in one sentence that names the
  setting.** Where the server reports the switch, the capability check says
  it before anything is sent. Where it does not, every route of the gateway
  answers 501 `NOT_IMPLEMENTED` (`client.IsNotImplemented`), which is final
  and never "the object is gone" (`gatewayFailure`).
- **An update of a webhook sends what changed, and always the status**
  (`client.WebhookChange`). The server checks a URL whenever an update carries
  one, and resolves its host: with the URL in every update a webhook whose
  receiver is gone could not be disabled any more. The status is the one
  setting that must not be left out: before MLflow 3.16.0 an update without it
  makes a disabled webhook active again.
- **The list of events is closed for the releases that were tested and open for
  newer ones.** The server answers an event it does not know with a 500 page in
  the middle of an apply, so the plan refuses one for a server that is no newer
  than the newest tested release (`planEvents`). A newer server may have more,
  and decides itself; when it refuses, the error names the events the tested
  releases have. The spelling in upper case is validated everywhere.
- **The models of an endpoint are a set that is written as a list.** The
  server keeps no order: SQLite returns them as they were sent, PostgreSQL
  in another order. The state has them in the order of the plan or of the
  state before, and what the server has beyond those at the end
  (`modelsState`); a plan whose models are the ones of the state in another
  order keeps the state (`ModifyPlan`). A model is the same when its
  definition, its linkage type, its fallback order and its weight as a
  32-bit float are (`endpointModelModel.same`).
- **A number comes back as the server keeps it.** A weight is a 32-bit float
  and an amount a 64-bit one. The state gets the shortest decimal that names
  that float, parsed as Terraform parses a number of a configuration
  (`float32Value`, `float64Value`): `0.3` then plans nothing, and neither
  does `1 / 3`.
- **Usage tracking is never switched on without an experiment.** With it and
  no experiment MLflow finds or makes `gateway/<name>` and leaves it behind.
  The attribute is `false` by default, `true` without `experiment_id` is an
  error of the configuration and of the plan (`untrackedUsage`), every
  request for an endpoint says `usage_tracking`, and the client refuses to
  send a create that would make the server do it (`errUntrackedUsage`).
- **An update that carries the models of an endpoint carries its fallback
  configuration.** The server resets that configuration whenever an update
  has models, and nothing else. The client refuses the request without it
  (`errFallbackReset`); an endpoint that has none sends the empty one.
- **What no update takes away from an endpoint is a replacement in the
  plan**: the experiment and the routing strategy (`planReplacementToClear`).
  An update that gets there all the same is an error before anything is sent.
- **A value out of a list of the server is closed for the tested releases and
  open for newer ones** (`choice`, `planChoices`): a routing strategy, a
  fallback strategy, the unit, the action, the scope and the unit of time of
  a budget policy. The server stores an unknown strategy as none and answers
  an unknown value of an update of a policy with a success that changes
  nothing. So after a write to a newer server the provider says when a value
  that no tested release has was not kept (`choice.kept`).
- **A scope of a budget policy that the server does not have is said by the
  plan** (`planScope`), from the rows of the capability table: a policy for an
  endpoint, and one for a user, which also needs the auth app.
- **A budget policy has no name, and is never looked up by its settings.**
  When the answer to its create is lost, the error lists the policies with
  exactly the settings that were asked for, each with its import command, and
  the provider takes over none (`unconfirmedBudgetPolicy`), as for a webhook.
- **The span of time of a budget policy is at most 1000 years**, in each unit
  the tested releases have (`longestSpan`): of 12 months, of 52 weeks or of
  365 days, so only the months make 1000 years of the calendar, and what a
  user reads says "about 1000 years". The server stores any span of 32
  bits, and with one that ends after the year 9999 it counts neither for
  that policy nor for any that is created after it, without a word. A longer
  span is an error of the configuration, of the plan, and of a write whose
  unit or number no plan knew, before anything is sent (`overlongSpan`,
  `refusals`). A unit that no tested release has has no bound: how long its
  spans may be is for the server that has it to say.
- **An update of a budget policy names its target only when the target or the
  scope changes** (`changeTo`). The server looks an endpoint up whenever an
  update names one, so a policy whose endpoint is gone could otherwise not be
  changed at all.
- **The destroy of an endpoint says which budget policies it left.** MLflow
  deletes an endpoint that policies are for and keeps them, for an endpoint
  that is gone. The destroy asks before the delete (`policiesFor`) and warns
  when it is done; it warns too when it could not ask.
- **An error about a model definition or an experiment that an endpoint names
  is about that object.** The server answers a model definition it does not
  have in the code of an object that is gone, and an experiment it does not
  have with a constraint of its database. The resource says which attribute
  it is about (`modelDefinitionMissing`, `experimentMissing`), and a Read
  alone lets an endpoint leave the state.
- **The error for a model definition that an endpoint uses says how Terraform
  orders the change** (`destroyedFirst`): both CLIs destroy what left the
  configuration before they update what referred to it. The way out it names
  first is the one that works after the error: the model definition back in
  the configuration, the endpoint changed on its own, the model definition
  removed then. `create_before_destroy` is named for what it is, a line that
  has to be applied before the removal.
- **An endpoint has a primary model.** The server stores one whose models are
  all fallbacks and answers every call of it with an error, so the
  configuration is refused (`withPrimary`), and so is a write whose linkage
  types no plan knew (`sendable`).
- **The experiment of an endpoint is a number as the server gives it out**
  (`experimentNumber`). The server reads it as a number: what is none is a
  fault of the server on the two older tested releases, and a number written
  another way, such as `007`, is stored as the number, which is not what the
  plan said.
- **A workspace is in no workspace.** `mlflow_workspace` has no `workspace`
  attribute and no `id`: its name is its identity and its import ID, alone.
  Every call about a workspace is `bare`, whatever workspace the provider is
  configured for. A change of the name is a replacement, because the server
  has no rename and ignores a name in an update.
- **Every write of a workspace needs an administrator, on every release**,
  and the plan says so (`capability.WorkspaceWrites` in `ModifyPlan`): the two
  older tested releases would let any user change and delete any workspace.
  A read does not (`capability.Workspaces`), so that a user with a role in a
  workspace can plan a configuration that leaves it as it is. A plan that
  changes nothing asks nobody. A refused read says that it is also the answer
  for a workspace that does not exist (`workspaceFailure`), and never takes
  the resource out of the state.
- **The default workspace is never created and never deleted.** A create
  under its name is an error of the plan with the import command, a destroy
  an error of the plan that names `terraform state rm` and the `removed`
  block, both before anything is sent, and both once more in the apply.
  Another name for the resource that manages it is a replacement, which is a
  destroy, and the plan refuses it in the same words.
- **What a workspace has no value for is null in the state.** The server
  keeps a description that was taken away as an empty text, and an artifact
  root that was taken away not at all: both are null, and an empty string is
  an error of the configuration. A value that leaves the configuration is
  sent as an empty text, on every tested release, so nothing is ever a
  replacement. The artifact root is validated as the newest tested release
  takes it (`artifactRoot`): the server cuts white space around it, and the
  older releases store a relative path. A fragment is refused, as every
  tested release refuses it. What a setting of the server decides is left to
  the server, whose sentence is passed on: the length of a root, and the
  schemes it takes.
- **An update holds the root of a workspace to those rules only where it
  changes** (`workspaceModel.refusals`). A root that the plan leaves as the
  state has it is not sent, so there is nothing to refuse: a workspace that
  a release before `capability.WorkspaceRootChecked` stored with a relative
  path is imported with it, and keeps it while the configuration ignores the
  attribute (`ignore_changes`) and its description changes. The validator of
  the configuration takes no such root, on any release.
- **An update of a workspace sends what changed and nothing else**
  (`workspaceModel.changeTo`). The server keeps what a request leaves out,
  which is what keeps the trace archival configuration of a workspace as
  somebody set it: the provider does not manage it and no request of the
  provider names it. The server refuses an update that names nothing, so a
  change of `delete_mode` alone sends nothing.
- **A name that an older release refuses is refused by the plan, from the
  capability table** (`refusedWorkspaceName`, `capability.WorkspaceDoubleHyphen`):
  the server's own sentence quotes a pattern. A server that does not tell its
  release answers for itself.
- **`delete_mode` is a setting of the destroy, and `RESTRICT` is the
  provider's word, not the server's** (`doomedWorkspace.restricted`). The
  server's own RESTRICT is sent first: it counts every table. When it
  refuses, the provider lists what the workspace holds (`lookInto`) and
  refuses in one sentence that names it. What the destroys of the provider's
  own resources leave on the server is no content: an experiment that is
  deleted under its tombstone name and holds nothing, and a deleted webhook,
  which no list shows and which the provider knows of only because the
  server's refusal names its table (`client.NonEmptyTable`) while the list of
  webhooks is empty. A workspace with nothing else is deleted with the
  server's SET_DEFAULT (`moveLeftOvers`), which moves them to the default
  workspace.
- **A webhook is disabled and given a name of its own before it is deleted**
  (`deletedWebhookName`, `deleted-<id>`). The server keeps the row of a
  deleted webhook for good and goes on comparing its name in every move of a
  workspace to the default one. Under the name it had, the deleted webhook of
  one destroy would refuse the move of every later workspace with a webhook of
  that name, the provider's own move of left-overs included, and nothing could
  remove it. The request before the delete names the status, as every update
  of a webhook does, and the status is `DISABLED`: a webhook on its way out is
  called for nothing. When that request is not confirmed, the delete is not
  sent on a guess. A destroy that fails after it says under which name the
  webhook is now.
- **The delete of a workspace is sent once** (`DeleteWorkspace` is not
  `idempotent`, unlike the other deletes). Sent again after MLflow's 503,
  which can follow a delete that was applied, it is answered as for a
  workspace that never was there, and the destroy would end without the
  warning about what the first delete took along. The destroy reads the
  workspace after such an answer (`doomedWorkspace.remove`).
- **An error that names a delete mode as the way on says that the mode is
  read from the state** (`modeOfTheState`). With another `name` in the
  configuration, an apply of the new mode is the replacement again, and its
  destroy still finds the old mode. The plan of a replacement that also
  changes the mode warns of it (`modeOfAReplacementSummary`).
- **The look asks for every kind that the tested releases keep in a
  workspace and have a list for**, also for those the provider does not
  manage: prompts, evaluation datasets, the guardrails of the gateway, MCP
  servers and skills. The server names one table in its refusal, the first
  that has a row, and the left-overs are in two of the first four: whatever
  is behind them is seen by the look or by nobody, and what nobody sees is
  moved to the default workspace with the left-overs. MCP servers and skills
  are asked for from the release that has their routes (`capability.MCPServers`,
  `capability.Skills`); a server that does not tell its release is asked, and
  one without the route has none. Two things stay unseen, and the warning
  after a move says what was asked for instead of saying that there was
  nothing else: the records of the server's jobs, which have a route under
  `/ajax-api` alone, and whatever a release newer than the tested ones keeps.
- **The provider never chooses the mode that deletes for good.** Of the two
  modes that delete a workspace with something in it, SET_DEFAULT cannot lose
  what somebody writes into the workspace between the look and the delete.
  When the server refuses that move, which it does for a deleted webhook whose
  name a webhook of the default workspace has, the error passes on the
  sentence of the server, which alone names that webhook, names
  `delete_mode = "CASCADE"`, and nothing is sent after it. A webhook that the
  provider destroyed has a name of its own and is never that webhook; one
  that was deleted by a release of the provider up to 0.2.0, or by anybody
  else, is.
- **A deleted experiment that holds data, or that somebody deleted on the
  server under its own name, is content**, and so is everything the provider
  cannot ask for: with a gateway that is switched off nothing is taken for
  left-overs (`workspaceContent.unlisted`).
- **Whatever the mode, a destroy that takes content along says what it was**,
  in a warning, asked before the delete. A look that fails does not stop a
  delete that the configuration asked for with `CASCADE` or `SET_DEFAULT`;
  the warning then says that nobody knows what went. A delete that the server
  answers as one of a workspace it does not have took nothing along, and says
  nothing (`removal`): somebody deleted the workspace first.
- **A name that is taken in the default workspace is named by the provider.**
  The server refuses a SET_DEFAULT for it in other words from release to
  release, for a gateway secret in those of its database. The provider has
  what the workspace holds, asks for what the default one holds, and names
  what both have (`namesTaken`).
- **A user is in no workspace either.** `mlflow_user` has no `workspace`
  attribute, every call about a user is `bare`, and its import ID is its
  name, all of it: a name may hold any character but NUL, a slash included,
  so no part of the id is ever read as a workspace. A NUL is refused by the
  validator, by the import and once more by the apply (`withoutNUL`): the
  newest tested release refuses it, and the older ones leave it to the
  database, where PostgreSQL answers with a fault of the server. The server compares a name
  exactly, white space and the case of the letters included, and so does
  the provider. The import command of an error is one word of a shell,
  whatever the name holds (`shellWord`).
- **A user has an `id`, and it does not identify the user.** The server
  gives every user a number, which the attribute `id` has as a number, and
  names other objects after it. What every call names a user by is its
  name, and so does every resource that refers to one: it takes
  `username`, which orders its create after the user's and its destroy
  before it.
- **Users belong to the administrators** (`capability.Auth`), for the read
  as for every write: the app lets every other user read itself alone, and
  lets a holder of `MANAGE` on a workspace create a user that it can then
  neither read nor delete. A server that runs the app and does not say who
  the provider's user is has no administrator to the provider, and the
  check says that it said nothing.
- **A new user needs a password, and a user that was imported does not.**
  `password_wo` is optional in the schema. A plan that creates a user, which
  a replacement does too, is an error without it, before anything is sent
  (`newUserNeedsPassword`); the provider invents no password. A user whose
  state has no version and whose configuration has no password is managed
  without one, and no request names its password: that is how the people
  who are already on a server are imported. With a password in the
  configuration the rule of the other secrets holds: the state of an import
  has no version, so the password is planned and sent, which resets it.
- **Nothing takes a password away.** A version that leaves the configuration
  is an update that sends nothing: the state loses the version, the plan
  warns that the user keeps its password, and the next plan is empty.
- **A password has twelve characters on every release, for a change too**,
  counted in characters. The two older tested releases hold a change to
  nothing, and would store an empty password. The validator says it, and
  the apply once more for a value that no plan knew (`passwordToSend`),
  with no value in any diagnostic. What the server says after a request
  that carried a password goes through `withoutPassword`.
- **An administrator is created with two requests**, because the server
  ignores the flag in a create. After the first the user is in the state,
  as what it is, whatever becomes of the second (`promote`): a lost answer
  is resolved by a read, and a failure is an error beside the state.
- **The provider does three things to no user that is its own**: it sends
  no new password, takes no administrator rights away, and does not delete
  it, which a replacement would (`ownUserRefusals`). Who the provider is,
  the server said when it was asked what it is (`ServerInfo.CurrentUser`).
  Each is an error of the plan in the provider's own sentence, and of the
  apply once more for what no plan knew. The server would ask for the
  current password, which leaves the provider with a wrong one in the
  middle of an apply; would take the rights from its last administrator
  without a word; and refuses the delete. A create of that user is an
  error with the import command: the server answered it, so it exists.
  Imported as the administrator it is, and without a password, it plans
  nothing.
- **A name under another id is another account.** A user has no time of
  creation, so the id is all that tells a user from one that somebody
  deleted and created again, with another password and without its roles.
  A Read that finds the name under another id than the state has takes the
  resource out of the state, with a warning that says why and what the
  create of the next plan will be told: the name is taken, and nothing is
  taken over. An Update and a Delete name a user by its name and nothing
  else, so both read the user first and hold it to the id of the state
  (`userModel.anotherAccount`), for a plan that was saved or made without a
  refresh, and for an account that changed since: an Update for another
  account is an error that says to plan again, a Delete of one deletes
  nothing and warns, and a read that fails sends nothing. SQLite gives the
  id of its newest user to the next one, and then nothing tells the two
  apart.
- **The destroy of a user says what the server deleted with it**: the
  roles it was given and the permissions it held directly, asked for in one
  request before the delete (`heldByUser`), because the server no longer
  knows afterwards. A question that fails does not stop the delete, and the
  warning then says that nobody knows. What the user created stays, and
  the warning says who can still change it. A role of the server's own
  that holds nothing is no reason for a warning (`holdsAnything`): the
  server leaves one behind when the last permission in it is revoked,
  which is what the destroy of every `mlflow_user_permission` of a
  configuration ends with.
- **The plan that deletes a user says it first** (`warnOfWhatGoes`): the
  plan of a destroy, and of another `username`, which is a replacement,
  asks the same question and warns with the same list, while there is still
  a choice. It names everything the user holds then, also what the same
  configuration manages as `mlflow_role_assignment` and
  `mlflow_user_permission` resources and destroys first, and says so: a
  provider is not told what else a plan does. `mlflow_user` has no
  `force_destroy`: what goes with a user are
  rights, which can be given again, and nothing that the user created; and
  every user that created anything holds a permission of its own, so the
  switch would be set on every user. The look is no condition: a server
  that cannot be asked, or that the destroy will refuse, is left to the
  destroy. A replacement that Terraform decides on its own, of a resource
  that is tainted or named with `-replace`, is not told to the provider
  that plans it: there the destroy alone says what went.
- **The plan that deletes a user reads the user first**, as the Delete
  does, which is one more GET for every plan of a destroy and of another
  `username`. A plan that was made without a refresh may find the name with
  another account than the state has (`userModel.anotherAccount`): the
  destroy deletes nothing of that account, so the plan says nothing of what
  it holds and does not ask for it, as the plan of `mlflow_role` says
  nothing for a role that is not the one of the state. A read that fails
  decides nothing: the plan then says what the user of the name holds, as
  it did without the read.
- **A replacement of a user by a name that is taken is refused by the
  plan** (`heldName`). Terraform destroys before it creates, so the apply
  would delete the user, with its roles and permissions, and then be told
  that the name is taken. The plan reads the new name, which an
  administrator may do for every user, and a read that fails is an error:
  no plan deletes a user on a guess. A name that is not known yet, and one
  that is taken between the plan and the apply, still end with the create
  that fails after the delete.
- **A role is in a workspace, and no header selects it.** The workspace of
  a role is a field of the request that creates it and of every answer about
  it. The header does nothing on the routes of the roles but break them: with
  the header of a workspace the server does not have, every route answers
  that the workspace is missing, and on a server without workspaces every
  request with the header is a 500. So every call about a role and its
  permissions is `bare`, the state keeps the workspace as the server names
  it for the role, and the resource has the `workspace` attribute of every
  other one (`workspaceAttribute`, `planWorkspace`, `importWorkspace`). A
  server without workspaces stores any text as the workspace of a role; the
  provider creates roles in `default` there and nowhere else.
- **A role is created in a workspace that exists.** A server before MLflow
  3.18.0 stores a role for a workspace it does not have. The create asks
  for the workspace first (`PingWorkspace`), on every release, and fails
  with the sentence about where the name came from. The plan does not ask:
  the workspace may be one that the same apply creates. A refusal of that
  question is no answer about the workspace and does not stop the create:
  MLflow 3.16.0 refuses it to everybody but an administrator for a workspace
  it has, and a user who manages the workspace creates roles there. The
  server holds the create itself to what the user may do in the workspace.
  Every other failure of the question stops it, with nothing sent.
- **Roles and their permissions belong to whoever may manage the
  workspace** (`capability.Roles`, `kind.ofManagers`). The basic-auth app
  lets an administrator manage every role, and a user who holds `MANAGE` on
  a workspace through a role those of that workspace, on every tested
  release, with and without workspaces. So the row asks for no
  administrator, and the server says what it refuses. It refuses in the
  words it has for a role that does not exist, to everybody but an
  administrator: the refusal never takes a role or a permission out of the
  state, and the explanation names `terraform state rm`.
- **The server's own roles are not managed as roles.** In a role named
  `__user_<id>__` the server keeps what one user holds directly; it makes,
  finds and deletes such a role itself. The validator refuses the prefix
  (`roleName`), the import of such a role is an error
  (`serversOwnRole`), and so is a permission for one: the create of a
  permission reads its role first, because the server would add it. The
  roles `admin` and `user` that the server makes with a workspace are roles
  like any other, to the server and to the provider.
- **An id of a role that now belongs to another role.** A role has no time
  of creation, and SQLite gives the id of its newest role to the next one.
  A Read that finds the id in another workspace takes the resource out of
  the state with a warning: nothing moves a role. So does one that finds
  the id with a role of the server's own, `__user_<id>__`, in whatever
  workspace: no state has such a role and no rename makes one, so it is no
  role of the state under another name, and its permissions and its holder
  are those of one user (`givenAgain`, which the permission and the
  assignment of a role say too, `notTheRoleKept`). One that finds another
  name in the same workspace cannot tell a rename from another role, so it
  keeps the resource, with a warning that says both and what to do in the
  second case. An Update and a Delete name a role by its id and nothing
  else, so both read the role first (`roleModel.anotherRole`): one that
  finds the id in another workspace, or with a role of the server's own,
  changes and deletes nothing, also for a plan that was made without a
  refresh. A read that fails sends nothing. The one failure that a Delete
  goes on after is a refusal of the basic-auth app, which is also what the
  app answers the delete with: the next rule has what follows. The plan of
  a destroy that finds such a role warns of nothing that the role holds
  (`warnOfWhatGoes`): the destroy deletes none of it.
- **A destroy that the basic-auth app refuses asks the list of the
  workspace** (`roleOrGone`). To everybody but an administrator the app
  answers the read of a role that is gone with the refusal it has for a
  role the user may not read. A user who manages a workspace would be left
  with a role in the state for good when MLflow answers a delete that it
  applied with its 503: the client sends the delete again, which is refused
  because the role is gone, and so is the read. The list of the workspace
  is shown to everybody with a role there, with the permissions of each
  role, and a role that the list of its workspace does not have does not
  exist, because nothing moves one. The Delete of a role and of a permission
  ask it after a read that was refused, and for no other error. A Read
  never does: a refusal there is an error, as the fixed rule about a Read
  says, and what a destroy concludes is about a delete that the
  configuration asked for.
- **The holder of the name of a role is found through the list of its
  workspace** (`roleNamed`, and `nameConflict` as for the objects of the
  gateway): the server reads a role by its id alone. A create whose name is
  taken, whose answer was lost or that the database refused looks the holder
  up before it says anything, and a rename onto a name that is taken names
  the holder and its import command.
- **The destroy of a role says what the server deleted with it**
  (`lookAtRole`): its permissions, and the assignments of its holders, of
  which the server tells the ids of the users and nothing else, so the
  warning counts them. The plan of a destroy, and of another `workspace`,
  which is a replacement, warns with the same list while there is still a
  choice. It names every permission the role has then, also those that the
  same configuration manages and destroys first: a provider is not told
  what else a plan does. Before a replacement nothing is destroyed: the
  `role_id` of a permission and of an assignment changes in place, so what
  takes it from the role is made on the new role by an update, and the plan
  of a replacement says that in the place of the sentence about what is
  destroyed first. It says so in words that hold for both orders of a
  replacement, and names neither: a provider is not told of
  `create_before_destroy`, with which the old role is destroyed after those
  updates and not before them. `mlflow_role` has no `force_destroy`, for
  the reason `mlflow_user` has none.
- **A permission is read off its role** (`permissionOf`). The server has no
  call for one permission, and `GET roles/get` has the role with all of
  them. The permission of the state is the one the role has for its type
  and its pattern, of which a role has one at most, under whatever id: a
  permission that somebody removed and added again is the same permission
  under another id, and the id of the state follows. The id finds nothing
  that the type and the pattern do not, and on SQLite it goes to the next
  permission, of any role, so it is not looked for. After an import there
  is only the type and the pattern. A role that is gone took its
  permissions along.
- **A permission knows its role by the workspace of the role**
  (`role_workspace`, `rolePermissionModel.anotherRole`). The state of a
  permission names its role by an id, which SQLite gives to the next role
  when the role is deleted, and every workspace that the server creates
  gets roles with a permission for the workspace: a role under the id of
  the state easily has a permission for the same type and pattern. The
  state keeps the workspace that the server named for the role when the
  permission was created, imported or read, in a computed attribute.
  Nothing moves a role, so a role under `role_id` in another workspace is
  another role, and so is a role of the server's own in whatever workspace:
  the Read takes the permission out of the state with a warning, as the
  Read of `mlflow_role` does for the role, and what that role holds is
  neither read as the permission of the state, changed nor removed. Any
  other role that took the id in the same workspace cannot be told apart,
  as for the role itself.
- **An update and a delete of a permission read the role first, and name
  the id that this read gave.** The two requests name a permission by its
  id and nothing else. The id of the state may be that of another
  permission by then, of the same role or of another one. So the role is
  read, held to its workspace, and the permission it has for the type and
  the pattern is the one that is changed or removed; where the role or the
  permission is gone, an update is an error that says to plan again and a
  destroy has nothing left to do. A read that fails sends nothing.
- **An update of a permission that has another id than the state is refused
  before anything is sent** (`underAnotherID`), for a permission of a role
  and for one of a single user. The plan of an update keeps the `id` of the
  state. Where somebody removed the permission and added it again since the
  state was read, behind a plan that was saved or made without a refresh,
  the state after the update would have the id of today, and both CLIs
  report a state that is not the planned one as a fault of the provider,
  after the change was made. The error says to plan again, and names the
  refresh: the read before that plan has the id, and a plan that is made
  with `-refresh=false` once more ends with the same error. A destroy plans
  no state, and removes the permission under the id it has. Neither does
  the plan of another `role_id` have an id: a move adds a permission, whose
  id is the one the server gives.
- **`role_id` of a permission and of an assignment changes in place, and
  the new one is made first** (`move` of each resource). The permission is
  added to the new role, with what the plan says it lets, or the user is
  given the new role, and the one of the state is removed or taken away
  after that: nobody holds less in between than before or after, and an
  apply that stops between the two leaves both. Before anything is sent the
  new role is asked what a create asks (`roleToAddTo`, `roleToGive`): it
  exists and is no role of the server's own. What is there already is not
  taken over, as in a create, and the error names the request that removes
  it and no import command: the resource is in the state, with the role it
  had.
- **The state of a move is the new one as soon as the server has it**, read
  from the server, also when what follows fails, as for a rename: read
  under the old `role_id`, the next plan would add what is there. Where the
  old one cannot be removed after that, the update fails beside the new
  state with an error that names what is left and the one request that
  removes it (`movedPermissionLeftSummary`, `movedAssignmentLeftSummary`,
  `removeRequest`, `unassignRequest`): the next plan is empty, and nothing
  else would say it.
- **The old one of a move is removed as a destroy removes it**, by the code
  of the Delete (`rolePermissionModel.remove`;
  `roleAssignmentModel.before` and `takeAway`), with every check a destroy
  has. Where a destroy would have nothing to do, a move has nothing to take
  away, and says what the destroy warns of or nothing. The one exception is
  an assignment whose role is there and has no holder with the `user_id` of
  the state: a destroy has nothing to do, and a move sends nothing at all,
  as the rule after the next one says.
- **The role of the state is read before a move sends anything, and for a
  permission once more after the add.** The first read is the one of a
  destroy (`roleOrGone`), and a read that fails ends the move with nothing
  sent. The server lets a user who manages the workspace of the new role
  add the permission there, and refuses that user the role of another
  workspace: read only after the add, the old role would be left with a
  permission that the provider's user cannot remove. A role that is gone at
  that read, or is another role, is one that the move removes nothing from,
  and it is not asked for again. The second read gives the id under which
  the permission is removed. SQLite gives the id of a permission that
  somebody removed to the next one, which is the one the move adds: an id
  that was read before the add could be the id of the new permission by
  the time it is removed. An assignment is taken away by the name of the
  user and the id of the role, which no add changes, so its role is read
  once.
- **A move of an assignment sends nothing where the role of the state is
  there and has no holder with the `user_id` of the state.** Such a holder
  is all that holds the user of the name to the account of the state, and
  it is what a destroy asks for (`before`). Where that role is there and
  has no such holder, somebody took the role from the user, or the user of
  the name is another account,
  which was given the role again (`assignmentOfAnotherAccount`) or holds
  nothing (`assignmentNotHeld`). An account that was created again holds
  nothing until somebody gives it something, so the roles of the user do
  not tell the last two apart, and neither does a failure to read them. The
  move sends nothing in each of these cases and says to plan again, where
  a destroy has nothing to do: the read before that plan takes the
  assignment out of the state, and the create that the plan shows is one
  that somebody looked at. A role of the state that is gone, that is
  another role, or that this provider deleted has no holders to ask for,
  and the user of the name is given the new role, as by such a create.
- **What a permission and an assignment compute from their role is open in
  the plan unless the role is the one of the state**
  (`openWhatFollowsTheRole`): `role_workspace`, the `id` of a permission
  and the `user_id` of an assignment are kept from the state while
  `role_id` is the one of the state, and are unknown for another one and
  for one that the plan does not know. A value that a plan has is a promise
  to both CLIs, and no update returns another one for it. The plan is made
  that way before anything asks for a client: a provider block that waits
  for values of the apply plans too.
- **An update with the role of the state sends nothing for an assignment,
  and for a permission only what it lets, where that differs from what the
  server holds.** No plan of a `role_id` that it knows gets there for an
  assignment, and both CLIs leave out the apply of a resource whose
  `role_id` turned out to be the one of the state: it is what the provider
  owes to the protocol. The assignment is read as a Read reads it (`look`),
  and where it is not there any more, or belongs to another account or
  another role, the update is an error that says to plan again: an update
  cannot take a resource out of the state.
- **A role that the provider deleted since it was configured is gone,
  whatever has its id now** (`providerData.deletedRole`, written down by the
  Delete of `mlflow_role` for the id of the role, and by the Delete of
  `mlflow_workspace` for every role of the workspace, which a state names
  by `role_workspace`). A CLI configures a provider once for an apply.
  SQLite gives the id of the role that was deleted last to the next one, so
  a role that an apply replaces comes back under the id it had, two that it
  replaces can come back under each other's, and the roles that the server
  makes with a workspace come back under the ids of those of the workspace
  that the apply replaced. The server deleted the permissions and the
  assignments of the old role with it, and to both CLIs the `role_id` of
  what refers to the role is the one of the state again: neither asks the
  provider to apply anything, and the state would go on saying what the
  server no longer holds. So the plan leaves open what follows from the
  role of such a state (`openWhatFollowsTheRole`), which makes it an
  update, and the update is a move onto the role under the id
  (`onAnotherRole`) that asks nothing of the role of the state and removes
  nothing: what the role under that id holds is what this apply gave it. A
  move away from such an id removes nothing either. A Delete that found
  another role under the id deleted nothing and writes nothing down: that
  role is alive, and somebody else's. A permission or an assignment that
  has the number of the role written out gets no update during such an
  apply where its plan had nothing to do, so nothing makes it again: its
  state is corrected by the read before the next plan, which takes it out
  with the warning about another role, as before.
- **The plan after such a delete breaks a plan from before it that had
  something to do, and nothing in the provider can help it.** A permission
  whose `role_id` the first plan knew, a number written out, and whose
  `permission` changes has a first plan that kept the `id` and the
  `role_workspace` of the state. When the same apply deletes that role
  before the CLI plans the permission once more, as it always does where
  the permission has `depends_on = [mlflow_role.<name>]`, the plan during
  the apply leaves both open, and both CLIs end the apply of the permission
  with "Provider produced inconsistent final plan", before anything is sent
  for it. A provider is not handed the first plan when it plans again, and
  the request is the one of a `role_id` that the first plan did not know,
  for which the values have to be open: kept there, a permission that takes
  its `role_id` from the role would get no update, or one that can return
  no other values. Up to 0.3.0 the same apply ended with the error of the
  update about a role that is gone or another one. Without an order between
  the two, which a number written out does not give, the second plan
  usually comes before the delete, and the update is the one of 0.3.0: it
  goes to the permission of the old role, which the server deletes with the
  role, and ends without an error, with "The role permission was changed
  and could not be read" where the role is gone by the read after it, or
  with the error that says to plan again where the role went before the
  request arrived. The way on is the same in each case, the next plan, and
  the page of the resource says to take `role_id` from the role. The
  alternative, a plan of every update of a permission that keeps neither
  value, was not taken: every change of `permission` would show `id` as
  known after apply.
- **The import ID of a permission is what the server holds unique**:
  `<role_id>/<resource_type>/<resource_pattern>`, the pattern last and
  whole, because it may have a slash in it. It has no workspace in front,
  and a text with one is refused, because the id of a role is a number.
- **The types and the permissions of a role permission are what the release
  of the server has** (`releasedOn`, `rolePermissionModel.choices`), and so
  are those of a permission of a single user, without the type of a
  workspace (`userResourceTypes`). Each
  name that came after the oldest supported release names the row of the
  capability table that dates it, and the plan refuses for a server no newer
  than the tested releases what its release lacks. A newer server answers
  for itself, as for every `choice`. What a release says itself about a type
  it has, such as a type that takes `*` alone, is passed on: those sentences
  list what the server takes.
- **A pattern is held to the form the newest tested release takes, on every
  release** (`brokenTarget`, for a role and for a single user): for an experiment `*` or its id
  as the server gives it out, for a scorer the id of its experiment, a slash
  and its name as a URL has it, for a skill its name or
  `@organization/name`, for a workspace `*` alone, and never an empty one.
  The name of a scorer has one spelling, the one the server writes
  (`scorerKey`): what is written is read back to the name, and has to be
  what `scorerNameAsStored` makes of that name. So a sequence for a
  character that the server leaves as it is, one with a digit in lower
  case, and one that is no text in UTF-8 are refused like a name that is
  written as it is: every release stores such a pattern, for nothing. The
  error says how the server has the name (`scorerNameHint`), for both
  readings where its sequences read as a text. The newest release stores the
  id of an experiment as the number it is, which no plan could follow, and
  the older ones store any text and compare it exactly, so a pattern in
  another form gives nothing there.
- **The refusal for a registered model that a permission names says when
  Terraform orders the change itself** (`grantsBlock`): when the pattern of
  an `mlflow_role_permission` or an `mlflow_user_permission` is a reference
  to the name of the model and the permission has no
  `create_before_destroy`. The model cannot tell whether such a permission
  is a resource of its configuration, so the sentence is a condition and
  not a finding. It names the one permission with a reference that is not
  out of the way: that of a role whose `role_id` changes in the apply that
  destroys or replaces the model, which is updated in place, and no update
  is sent before the destroy of what the permission refers to. A new name
  for the model is no such apply: it replaces the permission, whatever
  becomes of `role_id`. The sentence names `-replace` for the permission
  without a condition, because that gets through whatever the role from
  before is, and the `depends_on` on the model for an `mlflow_role` that
  the same apply replaces. It does not say to apply again, which completes
  the change for such a role alone, and only without
  `create_before_destroy`: the model cannot tell that role from one that
  stays, or from one that the server made with the workspace, for which
  every apply is refused. The plan is not changed for it: a replacement of
  such a permission could not tell a role that is replaced from a `role_id`
  that a data source reads late, and would take the permission away for
  both, which is what `role_id` in place is there to end.
- **An assignment is in the workspace of its role, and names its user both
  ways.** `mlflow_role_assignment` has no `workspace` attribute and no
  `id`: the server gives an assignment a number that no call takes, and the
  role is taken from a user by the name of the user and the id of the role,
  which are its two arguments. The state keeps `role_workspace`, for the
  reason a role permission does, and `user_id`, which the answer to the
  assign has: the server lists the holders of a role by their ids alone.
- **The Read of an assignment asks two questions, and a refusal decides
  neither** (`roleAssignmentResource.Read`). The roles of the user, asked
  for by its name, say whether that user holds the role, and have the role
  with its workspace. The server refuses that question to a user who is no
  administrator for a user who holds nothing in a workspace that user
  manages, which is what a user looks like whose one role there was taken
  away: so after a refusal the holders of the role decide, and an
  assignment leaves the state when the role has no holder with the id of
  the state. A refusal of both questions is an error.
- **An answer about the roles of a user is complete for an administrator,
  for the user itself, and for a workspace of which it has a role**
  (`rolesShown`). To everybody else the server shows the roles of the
  workspaces that the asker manages and leaves out the others without a
  word: once the provider's user lost a workspace, the roles of a user
  there read as if they had been taken away. Neither resource takes such an
  answer for an object that is gone. The Read of an assignment asks who
  holds the role, which is answered to whoever manages its workspace and to
  whom the first answer had everything, and a refusal is an error. A
  permission of a single user asks for the roles of the workspace, which
  everybody with a role there is shown with their permissions: the role
  that is named after the `user_id` of the state has the permission or the
  user does not hold it, and a refusal is an error (`lookFor`,
  `notShownError`). Without that id, which only an import and a create that
  was not read back leave open, nothing tells, and that is an error too.
  A create whose grant is answered that way takes the grant back, as after
  a refusal.
- **A refusal for the roles of a user is asked about in the same way, and
  only "gone" is concluded from it** (`lookFor`). To a user who is no
  administrator the refusal is also the answer for a user that does not
  exist, which is what an administrator leaves of a user it deleted. The
  server keeps a permission of a single user in the role that is named
  after the id of the user and nowhere else, so the roles of the workspace
  decide: without that role, or without the permission in it, the
  permission is gone, for the Read, the Update and the Delete, and a user
  who manages a workspace is not left with a permission that every plan
  and every destroy is refused. Where that role has the permission, the
  refusal stands as the error it is: it does not tell whose account the
  name is, and the id in the name of a role may be that of another user by
  then. Where the roles of the workspace are refused too, the provider's
  user has no role there, and the refusal stands as well.
- **A user under another id is another account, for an assignment too.**
  Where the user of the name holds the role and the role has no holder with
  the `user_id` of the state, somebody deleted the user, created it again
  and gave it the role: the assignment leaves the state with a warning, and
  the create that the plan shows is told that the user holds the role.
  SQLite gives the id of its newest user to the next one, and then nothing
  tells the two apart, as for `mlflow_user`. The Delete holds the user to
  that id as well, because its request names the user by its name: it asks
  who holds the role first, and where the role has no holder with the
  `user_id` of the state it sends nothing, and warns when the user of the
  name holds the role. An update that moves the assignment asks the same
  before it gives the new role, and sends nothing and says to plan again
  where the role of the state has no holder with that id, whether the user
  of the name holds the role or holds nothing.
- **A permission of a single user knows its account by the role it is in.**
  The server names the role `__user_<id>__` after the id of the user, and
  the roles of a user are asked for by its name, so that name is all an
  answer tells of the account (`client.Role.DirectUser`). The state keeps
  it as `user_id`. A permission for the type and the pattern in a role that
  is named after another id belongs to another account: the Read takes the
  resource out of the state with a warning and the import command, an
  Update is an error that says to plan again, and a Delete revokes nothing
  and warns (`anotherAccount`). So the Delete reads before it revokes, and
  a read that fails sends nothing. The server gives the role of one user's
  own permissions to another user when it is asked to: where a user holds
  several such roles in a workspace, the one of its own id comes first
  (`directPermission`).
- **The import of a permission of a single user by an administrator reads
  the user.** The read that completes an import has no `user_id` in its
  state, and the first role `__user_<id>__` of the workspace that has the
  type and the pattern may be the role of another user's own permissions,
  which the user of the import ID was given. So an administrator reads the
  user (`GetUser`), as the import of an assignment does, and the permission
  that counts is the one of the role named after that id. One that the user
  holds in a role named after another id alone is an error that names the
  role and says whose permission it is (`anothersOwn`): imported, the state
  would have the id of the other user, an update would change what that one
  holds, and the resource of that user would manage the same row. The
  server tells the id of a user to an administrator alone, so the import of
  a user who manages a workspace goes by the roles and takes the first such
  role.
- **The create of a permission of a single user by an administrator reads
  the user first, and reads back the permission of the role named after
  that id.** The server stores what a grant gives in the role of the user's
  own, also for a user who holds the role of another user's own permissions
  with a permission for the same type and pattern in it, and lists that
  role first when the user was given it first. Read back by the roles
  alone, the state was the row of the other user: an apply that both CLIs
  report as a fault of the provider where the two rows let something else,
  and a state whose update changes what the other user holds where they let
  the same. So the user is read before the grant (`GetUser`), which is one
  more GET for every create and sends nothing where it fails, and a
  permission in a role that is named after another id is none that the
  grant stored, in the read-back and in the look after a grant that failed
  (`grantFailure`). A user who manages a workspace is not told the id: where
  the read-back finds the type and the pattern in more than one role of the
  server's own, the create takes the grant back, as after a refusal, and
  says which roles they are and what to do (`heldTwice`). With one such
  role it is the one that the grant stored in.
- **The import of an assignment needs an administrator.** The id of the
  user is read with the user (`GetUser`), which the server refuses to
  everybody else, and the error says so in one sentence
  (`importNeedsAdministrator`). The error of a create that names the import
  command says it too, to a provider that is no administrator.
- **A role of the server's own is given to nobody.** The server would
  assign a role `__user_<id>__` to another user. The create reads the role
  first and refuses, and so does the import (`serversOwnRole`).
- **An assign that is answered "not found" asks which.** The server
  answers a user and a role it does not have in the same code, so the role
  is read once more: the error is about `role_id` when it is gone, and
  about `username` otherwise (`assignFailure`).
- **A permission of a single user is one of a role of the server's own, in
  the workspace of its requests.** `mlflow_user_permission` has the
  `workspace` attribute of every resource that lives in one, and its grant
  and its revoke carry the header; the roles of a user, which is how it is
  read, are asked for without one. The row that counts is one of a role
  `__user_<id>__` that the user holds in the workspace of the state
  (`directPermission`), never one that another role gives. The attribute is
  `resource_pattern`, as for a role permission, though the server calls the
  field `resource_id` in the two requests.
- **A permission of a single user has the `id` of the row in that role**,
  which the update names: the server has no call that changes a grant, and
  a second grant is refused, but the call that changes a permission of a
  role changes this one, for an administrator and for whoever manages the
  workspace (`SetRolePermission`). So `permission` changes in place, and the
  user is never without it. The update reads the roles of the user first
  and names the id that this read gave, which has to be the one of the
  state, as for a permission of a role. The state after it is a second
  read, as after every write.
- **A grant is not looked for before it is sent, and one that cannot be
  read is taken back.** The server shows a user who is no administrator
  nothing of a user who holds nothing in its workspace, which is every user
  before its first permission there, so there is no look before the grant.
  A user who manages a single object and not its workspace may grant for
  it and is not shown what the other user holds: the create revokes what it
  granted and says that the resource is not for such a user. When the
  revoke fails too, the permission is in the state as it was sent
  (`asSent`), with its error. The one read before a grant is that of the
  user by an administrator, for its id.
- **A workspace is not granted to a single user.** The server refuses the
  type in every request, and the configuration is refused before a server
  is asked, with the resources that give a workspace to a user
  (`userPermissionModel.broken`).
- **The import ID of a permission of a single user has one reading, by the
  number of its parts.** `<username>/<resource_type>/<resource_pattern>` is
  a permission in the workspace of the provider, and an ID of more than
  three parts starts with a workspace: a pattern with a slash in it, which
  comes last and is taken whole, is written with its workspace on every
  server, and a server without workspaces takes `default` for it. A user,
  a workspace and a type can have the same names, and a pattern can have a
  slash, so nothing else tells where an ID begins. In the name of the user
  a slash is `%2F` and a percent sign `%25` (`escapedName`); any other
  percent sign is refused, so that a name has one spelling, and nothing of
  a pattern is rewritten, because the pattern of a scorer has such
  sequences of its own. What the provider prints in an error reads back to
  the same permission (`TestUserPermissionImportIDReadsBack`).
- **A data source says what the server shows the provider's user, and an
  error says who is shown what.** A Read never invents: what is not shown is
  an error, never an empty object, and where the server answers in one
  sentence for "you may not see it" and for "it is not there", the error
  says both, or asks the one question that tells them apart. That question
  is `PingWorkspace`, which every user may send on all but one release: a
  workspace the server does not have is answered as missing to everybody.
- **A role is looked up through the list of its workspace, and that list is
  all the data source reads** (`roleNamed`). The server shows the list, with
  the permissions of each role, to exactly those it lets read a role: an
  administrator and every user who holds a role in the workspace, one of the
  server's own included. So there is no second read by the id, unlike for
  the objects of the gateway, whose lists show more than their reads. The
  list of a workspace the server does not have is empty for an
  administrator and refused to everybody else, and before MLflow 3.18.0 a
  role can be stored for such a workspace: after a name that was not found,
  and after a refusal, the workspace is asked for (`rolesNotShown`), and a
  missing one is an error about the workspace, with where its name came
  from. That error is one of the attribute `workspace` only when the data
  source names the workspace itself (`addWorkspaceError`): the CLI prints
  the line of the attribute, which did not give a name that came from the
  provider. Every other failure of the question leaves it open, and the
  error about the name that was not found says so, with what the server
  answered: that is how a server answers a name that it takes for no name
  of a workspace. A refusal of the question is not read as "the server has
  the workspace", though it is that on the one release that refuses it
  (`capability.WorkspaceQuestionRefused`): the error has both readings. A
  name of the server's own roles is refused before anything is sent
  (`notLookedUp`), with the resource that manages what such a role holds.
  The data source takes every other name that is not empty: older releases
  stored names that the resource refuses.
- **The permissions of a role are listed by their type and their pattern**
  (`permissionRows`). The server returns them as its database does, and
  PostgreSQL returns a permission that was updated in another place. A role
  has one permission at most for a type and a pattern, so the two are what
  a reader finds an entry by. The list is never null.
- **The data source of a user asks for the basic-auth app and for no
  administrator** (`capability.UserRead`), where the resource asks for one:
  every user reads itself, and the server refuses the rest, in the words it
  has for a user that does not exist. The error says both, and names the
  provider's user where the server said who that is. The data source takes
  every name that is not empty and has no NUL character
  (`lookedUpUsername`), and not the length the resource holds a name to: the
  two older tested releases leave the length to their database, and SQLite
  stores a longer name.
- **A workspace is looked up in the list of the workspaces, never read by
  its name**, by both data sources of workspaces. The list has all that they
  return, and the server answers it in the same way on every supported
  release: with every workspace for an administrator, and for every other
  user with the workspaces in which somebody gave the user a role. The read
  of a single workspace is refused to the holders of its roles from
  `capability.WorkspaceAccessChecked` up to `capability.WorkspaceReadWithARole`,
  and given to users without any role before the first of the two. A
  workspace that is not in the list of an administrator, or of a server
  without the app, does not exist; for every other user the workspace is
  asked for (`workspaceNotListed`). The list is sorted by name in the
  provider, whatever a server does.
- **A server without workspaces has no workspaces to look up or to list.**
  The two data sources fail with the sentence of the capability check
  (`capability.Workspaces`). They do not return the one workspace `default`,
  which is what such a server reports for what it holds and what every
  resource shows there: no request reads it.
- **What a data source and its resource both say of an object has one name
  and one type, and so has what one type takes from another**
  (`TestDataSourcesAgreeWithTheirResources`). The test reads the schemas of
  every type name that is both a data source and a resource, the members of
  the attributes that hold objects included, and lists what only one of the
  two has. It reads them as the framework has them (`schemaTypes`), where an
  integer, a 32-bit float and a 64-bit float are three types: the protocol
  has one number for all of them, and would let a weight be a 64-bit float
  in one of the two. It also holds the pairs that refer across types: the
  `id` of a role and of a user is a number, which is what `role_id` and
  `user_id` of an assignment and of a permission are, without a conversion;
  the rows of `permissions` of the data source `mlflow_role` have the
  attributes of an `mlflow_role_permission`; and the rows of
  `mlflow_workspaces` those of an `mlflow_workspace`.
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

Experiments:

- Deleting an experiment only marks it, and its runs, as deleted. It keeps
  its name, by id and by name it is still returned, and it can be neither
  renamed (`INVALID_STATE`, a 500) nor tagged (400). `experiments/delete`
  answers a deleted experiment, and `experiments/restore` an active one, with
  the 404 of an experiment that does not exist. Only a GET tells the three
  states apart, so Update and Delete read first.
- A rename onto a name that is taken is not `RESOURCE_ALREADY_EXISTS` but
  400 `BAD_REQUEST` with the error of the database, and so is a name that
  does not fit its column (`IsBadRequest`).
- MLflow accepts a name of 500 characters; the column holds 256. SQLite
  stores the longer name, PostgreSQL refuses it. The provider validates to
  256 and cuts the name it gives an experiment before deleting it.
- `mlflow gc` removes a deleted experiment for good. SQLite then gives its
  id, when it was the highest, to the next experiment; PostgreSQL does not.
  The creation time tells the two experiments apart.
- A relative `artifact_location` is stored as a path under the working
  directory of the server. A server with workspaces refuses the attribute.
- The server and its UI write tags under `mlflow.` on their own. A tag key
  is letters, digits and `_-. :/`, at most 250 characters, and must not
  change when it is cleaned as a path. A value is at most 5000 characters on
  the two older releases and 20000 on the newest.
- A search that finds nothing answers `{}`, without the list. With one trace
  and `max_results` 1 the two older releases add a page token; whether an
  experiment holds something is read off the list.
- Under the auth app a user who is not an administrator may create
  experiments and change the ones it created. For those of others every
  write is a 403, also when the experiment does not exist; on a server with
  workspaces a read is, too, and such a user needs a role in a workspace
  before it can create anything there.
- The two older releases reach PostgreSQL through another driver than the
  newest, and its messages set the statement off with an empty line.
- With `auth_cache_ttl_seconds` set, which is off by default, the auth app
  answers a Bearer token with a 500 instead of its 401.
- A logged model can be added to an experiment without a run. Deleting the
  experiment leaves its logged models and its traces as they are, and
  `mlflow gc` removes them with it, as it removes its runs and its
  registered scorers. An evaluation dataset that is linked to the experiment
  stays.
- The three searches that say whether an experiment holds something
  (`runs/search` with `run_view_type` `ALL`, the trace search,
  `logged-models/search`) answer a deleted experiment as they answer an
  active one. The list of its scorers does not: it is a 400 for a deleted
  experiment.
- `GET /version` with the header of a workspace is answered as every other
  request is: as always for a workspace the server has, whoever asks, and
  with `Workspace '<name>' not found` for one it does not have. The route
  about a workspace itself, `GET workspaces/<name>`, is a 403 for a user
  without a role in it, whether the workspace exists or not.
- Only `file` in lower case is the scheme MLflow knows: it stores
  `FILE:///tmp/x` as `file:///FILE:/tmp/x`, like a relative path.
- Writes that arrive at the same moment were not seen to fail on a server
  with SQLite, on the oldest and on the newest tested release: not from four
  applies of 30 experiments each, side by side at a parallelism of 30, and
  not while `mlflow gc` worked on the same database from a process of its
  own.

Registered models, versions and aliases:

- A registered model has no id. Its name is its identity, it can be renamed
  (`registered-models/rename`), and a rename keeps its versions, tags,
  aliases and creation timestamp. Deleting it removes all of them for good;
  a model created under the name afterwards starts at version 1 with a new
  creation timestamp. The answers carry no workspace.
- Every `DELETE` of the registry (a model, a tag, an alias, a version)
  reads its parameters from a JSON body. In the query they are answered as
  missing (400).
- The name: one that is empty once Python has stripped the white space
  around it is refused as missing, `/` and `:` as invalid, and `.` and
  whatever starts with `..` as a name that changes when it is read as a
  path. Everything else passes MLflow's own validation, at any length. The
  column holds 256 characters, and the auth app writes the name into one of
  255: on PostgreSQL a name of 256 is answered with `BAD_REQUEST` after the
  model was stored, and a rename to such a name after the model was
  renamed. The description and a tag value are stored up to 5000 characters
  by PostgreSQL, on the oldest and the newest tested release alike; SQLite
  stores what it is given.
- `*` as a name is accepted without the auth app and by the two older
  releases with it. The newest refuses it under the auth app, on create and
  on rename, because a permission on `*` is one on every model.
- An empty description is stored as none and comes back absent. `PATCH
  registered-models/update` clears the description when the field is
  empty, null or missing.
- A name that is taken: `registered-models/create` answers
  `RESOURCE_ALREADY_EXISTS` in MLflow's own words, and says "taken by a
  prompt" when the holder carries the tag `mlflow.prompt.is_prompt`, with
  any value. `registered-models/rename` answers the same code with the
  error of the database and its statement. The search is narrower than the
  create: it hides a model only when the tag is `true`.
- Deleting a tag that is not there is a success, unlike for an experiment.
  For a model that is not there it is a 404.
- `registered-models/alias` (POST) moves an alias that exists without a
  word. It answers a model that does not exist and a version that does not
  exist in the same words, `Model Version (name=..., version=...) not
  found`. Deleting an alias that is not there is a success; for a model
  that is not there it is a 404. `GET registered-models/alias` answers a
  missing alias with 400, so the provider reads the model instead.
- An alias takes letters and digits of any script, `_` and `-`, up to 255
  characters; a combining mark is neither. `latest` is refused in any case,
  and `v` or `V` followed only by decimal digits, of any script too.
- When the version an alias points to is deleted, the newest release
  removes the alias. The two older ones keep it in the list of the model,
  pointing at nothing; `model-versions/get` answers the version with
  `RESOURCE_DOES_NOT_EXIST` on all three.
- `latest_versions` of a model is not one version: it is the newest version
  of each stage of the old stage workflow. Every version is in one stage,
  so the highest of the list is the highest version of the model, and the
  list is absent exactly when the model has none. A deleted version is not
  in it.
- `model-versions/create` accepts a source such as `s3://bucket/path/model`
  without a run on every release and fetches nothing from it.
- Under the auth app a user who is not an administrator may create
  registered models and manage the ones it created; its rights follow a
  rename. A write to the model of somebody else is a 403 in plain text,
  and so is a write to a model that does not exist: after a rename,
  deleting an alias under the old name is a 403 for such a user and a 404
  for an administrator. `model-versions/get` for a model that does not
  exist is a 404 on the two older releases and a 403 on the newest, for
  such a user.
- What such a user may read depends on workspaces. Without them every
  model can be read, the one of somebody else too. With them the user
  needs a role in the workspace, and a read of the model of somebody else,
  of its versions, and of a model that does not exist is a 403, also for a
  holder of the role `user`: the answer never says that a model is gone.
- A workspace that the server creates gets two roles, `admin` and `user`;
  the default workspace has none. `GET roles/list?workspace=<name>` lists
  them, for an unknown workspace as an empty list, and `POST roles/assign`
  gives one to a user. A holder of `user` creates experiments and
  registered models in the workspace and manages the ones it created.
- MLflow's 503 for a busy database can follow a delete that was applied. A
  delete is sent again after it, and under the auth app the second one is
  a 403 for a user who is not an administrator, because the model is gone.
- On the newest release the auth app refuses to rename or delete a model
  while a role holds a permission whose pattern is exactly the name of the
  model, with `INVALID_PARAMETER_VALUE` and a message that names the role.
  The two older releases rename and delete, and the permission keeps the
  old name. "Roles of the basic-auth app and their permissions" has the
  release each refusal starts with.

The AI Gateway:

- Its routes are under `/api/3.0/mlflow/gateway/` only. Every success is a 200.
  A read takes its parameters in the query and every write in a JSON body, the
  deletes included: an id in the query of a delete is answered as missing. A
  list without an entry is `{}`, and none of the lists of secrets, model
  definitions and endpoints is paged. The list of the budget policies is, in
  pages of 1000 unless the request asks for another size, of 50000 at most.
  The answers carry no workspace.
- A server from MLflow 3.17.0 on reports `features_enabled.gateway`, and one
  that is started with `MLFLOW_ENABLE_AI_GATEWAY=false` answers every route of
  the gateway, whatever the method and the body, with 501 `NOT_IMPLEMENTED`
  and a message that names the variable. The two older tested releases have
  neither the key nor the switch.
- A secret has the id `s-` and 32 hexadecimal digits, a model definition `d-`,
  an endpoint `e-`. The names of secrets and of model definitions are unique in
  their workspace, and free again after a delete. A name that is taken is
  `RESOURCE_ALREADY_EXISTS` in MLflow's own words, on a create and on the
  rename of a model definition.
- Nothing is validated but that the name is not empty: a name of white space,
  with slashes, colons, quotes or another script is stored as it is, and so
  are the provider and the model name. PostgreSQL stores a name of 255
  characters for both, a provider of 64 and a model name of 256; one more is
  `BAD_REQUEST` with the words of the database, whose statement has the
  encrypted value in it.
- A secret without a provider comes back without the field, and so does one
  that was created with an empty one. An update answers a new name or provider
  with a success and keeps both.
- The value of a secret never comes back. Every read has `masked_values`, with
  the keys of the value: `***` for a value of less than eight characters, and
  for a longer one its first three and its last four around three dots, so
  seven of the eight characters of the shortest. The order of the keys is not
  stable. MLflow keeps this map as JSON written by Python in a column of 500
  characters, which is the one limit on the keys of a value; the values
  themselves, and `auth_config`, have none.
- An update replaces the value as a whole, and `auth_config` as a whole. An
  empty map of either is no change. A create with an empty value stores a
  secret without one, and every answer about such a secret is without
  `masked_values`, seen on the newest tested release
  (`gateway-secret-get-without-value.json`). MLflow's own list of providers
  has ways to log in whose credentials are all in the `auth_config`.
- From MLflow 3.17.0 on, seen on 3.17.0 itself and not on 3.16.1, the server
  cuts the white space around `auth_config.api_base`, drops an address that is
  empty then, and stores what is left of the map, also when that is nothing:
  `{"api_base": ""}` takes the whole map away, whether there was an address or
  not. It also checks an address: `https` only, a host that resolves, a public
  IP address, each refusal a 400 with a sentence that can be passed on. Before
  3.17.0 the address is stored as it is sent, an empty one included, and no
  update takes the map away. Every other value is stored as it is on every
  release, empty ones and empty keys too.
- The server deletes a secret that model definitions use. They stay, are
  returned without `secret_id`, and are in no list for a secret any more. An
  update with a `secret_id` gives them one again.
- A model definition is created with all four of its texts. An update changes
  what it is given and takes an empty text for no change; it is applied as a
  whole or not at all. A `secret_id` the server does not have is answered with
  `RESOURCE_DOES_NOT_EXIST` and `GatewaySecret not found`, on a create and on
  an update, and so is the id of a secret of another workspace.
- The delete of a model definition that an endpoint uses is `INVALID_STATE`
  with the status 500. The list of the endpoints has each with the model
  definitions it routes to.
- An endpoint that is created without `usage_tracking` set to `false` and
  without an experiment gets the experiment `gateway/<name>`, which the server
  finds or makes, and which the delete of the endpoint leaves behind. With an
  `experiment_id` in the request the server makes none. The two older tested
  releases answer a model without a `linkage_type` with a 500 after they made
  that experiment.
- An endpoint keeps its experiment when usage tracking is switched off, and no
  request takes it away: an empty `experiment_id` is a 400 on the newest
  release and a 500 on the two older ones. An experiment nothing has is
  `BAD_REQUEST` with the constraint of the database. An endpoint can trace to
  the experiment of another user. When `mlflow gc` removes the experiment, the
  endpoint is left with usage tracking and without one.
- The server reads the `experiment_id` of an endpoint as a number and does not
  hold it to the workspace of the endpoint: the id of an experiment of another
  workspace is stored, seen on the oldest and the newest tested release. `00`,
  ` 0` and `+0` are stored as `0`. What is no number is
  `INVALID_PARAMETER_VALUE` on the newest release and `INTERNAL_ERROR` with
  the status 500 on the two older ones.
- A secret, a model definition and an endpoint are each created in one
  transaction of the database, read in the source of the oldest and the
  newest tested release: an error of the database is the end of a create that
  stored nothing. Under the auth app the permission of the creator is a step
  of its own after that.
- The name of an endpoint is letters of ASCII, digits and `.`, `_`, `-`, in
  any place, and is a part of the address the endpoint is called at.
  PostgreSQL stores 255 characters, and for a tag a key of 250 and a value of
  5000; one more is `BAD_REQUEST`. A name that is taken is not
  `RESOURCE_ALREADY_EXISTS` but `BAD_REQUEST` with the words of the database,
  on a create and on a rename. The server writes no tags of its own.
- `GET gateway/endpoints/get` takes `name` in the place of the id on the
  newest tested release only; the two older ones answer it as a request
  without an id.
- The models of an endpoint come back as `model_mappings`, on SQLite in the
  order of the request and on PostgreSQL in another. A weight is kept as a
  32-bit float. A weight of zero and a `fallback_order` of zero are stored as
  what they are; a weight that a request does not name is 1. A
  `fallback_order` or a `max_attempts` beyond 32 bits is dropped without a
  word. One model definition can be there once for each
  linkage type; twice for one is `BAD_REQUEST`. A model definition nothing
  has is `RESOURCE_DOES_NOT_EXIST`, in other words on a create than on an
  update.
- An update of an endpoint changes what it is given. With `model_configs` it
  replaces the models as a whole and resets the fallback configuration, which
  then has to come with them; an empty list of models is no change. The
  routing strategy, usage tracking and the experiment stay as they are when
  the request leaves them out. A create stores a strategy the server does not
  know as none, with a success. An update with such a routing strategy is a
  success that keeps the one the endpoint had, and one with such a fallback
  strategy leaves the endpoint without a fallback configuration. An endpoint
  without a fallback configuration comes back without the key or with an
  empty one.
- A call of an endpoint, `POST /gateway/<name>/mlflow/invocations` under the
  address of the server, goes to a primary model and then to the fallbacks,
  the lowest `fallback_order` first, also when the endpoint has no fallback
  configuration. `max_attempts` is how many fallbacks are tried: with 1, a
  call whose primary model and first fallback fail is a 500. For the
  provider `openai` the server posts to `<api_base>/chat/completions` with the
  `api_key` of the secret as a Bearer token. An endpoint whose models are all
  fallbacks is stored like any other, and every call of it is a 404, `has no
  PRIMARY models configured`, without a call to a model.
- The server keeps what an endpoint is called with for a minute, under the
  name of the endpoint: the models, and the values of their secrets. After an
  update of a secret the old value goes out until then, and an endpoint that
  was renamed is answered under the name it had as well. One that was deleted
  is a 404 at once, under every name.
- From MLflow 3.17.0 on the `api_base` of a secret is checked against two
  settings of the server, `MLFLOW_GATEWAY_API_BASE_ALLOWED_SCHEMES` (`https`)
  and `MLFLOW_GATEWAY_API_BASE_ALLOW_PRIVATE_IPS` (off). The test servers
  take `http` and private addresses, for the receiver.
- A budget policy has the id `bp-` and 32 hexadecimal digits, no name, and
  nothing that is unique. Its amount is a 64-bit float, zero and negative
  ones included; the duration is a unit and a positive number of 32 bits,
  which an update takes together or not at all. An update changes what it is
  given and answers an action, a scope or a unit of the amount that it does
  not know with a success that changes nothing; a create answers one with
  `INVALID_PARAMETER_VALUE`, and so do a create and an update with a unit of
  the duration it does not know.
- The scopes `GLOBAL` and `WORKSPACE` take no `target_value`, and a change to
  one of them drops the one a policy had. The scope `ENDPOINT` is there from
  MLflow 3.15.0 on, seen on 3.15.0 itself and not on 3.14.0, which also
  ignores a `target_value`; it takes the id of an endpoint that exists in the
  workspace of the policy, and answers the id of an endpoint of another
  workspace with `RESOURCE_DOES_NOT_EXIST` and `GatewayEndpoint not found`,
  seen on 3.15.2 and on the newest tested release. The scope `USER` is there
  from 3.16.0 on, seen on 3.16.0 itself and not on 3.15.2, and only with the
  auth app; the name of the user is not checked, and PostgreSQL stores 255
  characters of it.
- The delete of an endpoint leaves the policies that are for it. Such a policy
  is read and listed as before and can be changed, but an update that names
  the endpoint again, the same id included, is `RESOURCE_DOES_NOT_EXIST` with
  `GatewayEndpoint not found`.
- The server counts what a call costs only for an endpoint with usage
  tracking: read in the source of the three tested releases, where the cost
  is taken from the trace of the call, and seen on the oldest and the newest
  at the receiver, where a call costs nobody anything. One call of an
  endpoint with usage tracking, of the model `gpt-4o-mini` with one token in
  and one out, was written into its trace as 0.00000075 USD and added to the
  policies it was for (`GET gateway/budgets/windows`). With a `REJECT` policy
  of a smaller amount the call after it was a 429 that reached no model. The
  calls of an endpoint without usage tracking added nothing: on the newest
  release to a policy for that endpoint, on the oldest to one for everything,
  and none of them was refused for what they cost. A call of a model that
  MLflow has no price for added nothing either, with usage tracking, and a
  `REJECT` policy of a tiny amount for its endpoint never refused one: seen
  on the newest release. Read in the source of the three tested releases: a
  call whose cost is not above zero is not recorded, and a model without a
  price has no cost.
- Whether a call is refused does not depend on usage tracking, read in the
  source of the three tested releases. A `REJECT` policy whose amount is
  reached refuses every call it is for: a policy for everything that the
  call of one endpoint had used up refused the calls of an endpoint without
  usage tracking, seen on the oldest and the newest tested release, and so
  did one with the amount zero, which is used up from the start, seen on all
  three. The refusal is a 429 before any model is called.
- A call of an endpoint with usage tracking leaves a trace in the experiment
  of the endpoint, a moment after the answer, and so does a call that a
  budget refused, with the state `ERROR`: seen on the oldest and the newest
  tested release. An experiment with a trace holds data to the provider.
- What the server does with the action `ALERT` was read in its source and
  not seen: it calls the webhooks when the cost of a call takes a policy over
  its amount, which the call of an endpoint without usage tracking never
  does.
- The server works out the windows of all its policies in one pass, read in
  its source, and the pass fails as a whole when one window ends after the
  year 9999. With a policy of 3000000 `DAYS`, which the server stores with a
  success, that policy and a policy created after it got no window, the
  window of a policy from before stayed, and after the delete of the long one
  every policy had its window again: seen on the three tested releases. Read
  in the source and not seen: the failure is logged at the debug level alone,
  and a server that starts with such a policy has no window at all. The
  longest spans the provider takes, 525600000 `MINUTES`, 8760000 `HOURS`,
  365000 `DAYS`, 52000 `WEEKS` and 12000 `MONTHS`, each got a window on the
  oldest and the newest tested release, from 1970 to 2969, 2966 for the
  weeks and 2970 for the months.
- The values are encrypted under a key derived from
  `MLFLOW_CRYPTO_KEK_PASSPHRASE`. Without the variable the server works, on
  the oldest and the newest tested release, with a passphrase that is built
  into MLflow, and logs a warning. A server that is started with another
  passphrase than its secrets were stored under answers every call about them
  as before, and a call to a model through one of them fails with `Failed to
  decrypt secret`.
- Under the auth app a user who is not an administrator creates secrets and
  model definitions and manages the ones it created. Those of others it reads
  on a server without workspaces and does not on one with them, where every
  call that names one by its id is a 403 in plain text, as for what does not
  exist. The lists are not filtered by owner: on a server with workspaces the
  lists of secrets, of model definitions and of endpoints show a holder of the
  role `user` what everybody created in the workspace, the ids and the masked
  values included. The oldest tested release lists the secrets for a user
  without a role as well, whom the newest answers with an empty list. A model
  definition that names the secret of somebody else is a 403 on both. Without
  a role in a workspace the newest release refuses such a user the create of a
  secret there, and the two older ones do not.
- An endpoint is as a model definition under the auth app: a user who is not
  an administrator creates endpoints and manages the ones it created, reads
  those of others on a server without workspaces and gets a 403 for them, and
  for one that does not exist, on a server with them. An endpoint over the
  model definition of somebody else is a 403.
- A budget policy is read and listed by every user, and created, changed and
  deleted by an administrator alone: for every other user each of those is a
  403 in plain text, on every tested release and on a server with workspaces
  for a holder of a role too. A user without a role in a workspace gets a 403
  for the list there on the newest release.

Workspaces:

- A workspace has a name, a description, a default artifact root and a trace
  archival configuration, and neither an id nor a time of creation. Its
  routes are under `/api/3.0/mlflow/workspaces`: a create answers 201 with
  the workspace, a delete 204 without a body. Nothing renames one: a `PATCH`
  ignores a name.
- The name is 2 to 63 characters of lower-case letters of ASCII, digits and
  inner hyphens, and none of `workspaces`, `api`, `ajax-api` and
  `static-files`. Two hyphens in a row are a name from MLflow 3.16.0 on, seen
  on 3.16.0 itself and not on 3.15.2, which refuses such a name in every
  request, the read and the delete of a workspace included, with a 400.
  `default` exists on every server: creating it and deleting it are a 400.
- A `PATCH` changes the keys it names and keeps the rest: the description, the
  artifact root and the trace archival configuration each stay unless the
  request names them. One that names none is a 400. A `null` is a 400.
- A description is stored as it is sent, white space included. An empty one
  is stored as an empty text, by a create and by an update, and no request
  makes it absent again. PostgreSQL stores a description of 8 million
  characters: the column has no limit.
- The server cuts the white space around an artifact root. An empty one, or
  one of white space, takes the root away. A fragment is a 400, and so is a
  root of more than 2048 characters, which is a setting of the server,
  named in its answer, and no limit of a database. A fragment is a `#` with
  something after it, behind a URI or a path: a `#` at the very end is
  stored. Params, a `;` and what follows it, are a 400 in the same words for
  a path and for a root of `http`, and are stored for one of `s3`: seen on
  the three tested releases, which hand the root to Python's `urlparse`. On
  3.18.1 a root of a scheme that names a host,
  seen for `http`, `https` and `ftp`, is a 400 unless a setting of the server
  allows the scheme; the two older tested releases have no such check, read
  in their source. From
  MLflow 3.17.0 on, read in the source of 3.16.1 and 3.17.0 and seen on
  3.18.1 and not on 3.16.0, a root that is neither a URI with a scheme of more
  than one letter nor an absolute path is a 400; before, it is stored.
- Read in the source of 3.18.1 and not seen, because the test servers have
  one worker each: a worker process keeps the artifact root of a workspace
  for a minute, unless a setting of the server says another time. An update
  and a delete correct the copy of the process that
  served them, and the others answer from theirs until it is a minute old.
- Creating a workspace needs an administrator on every release. From MLflow
  3.16.0 on, seen on 3.16.0 itself and not on 3.15.2, a `PATCH` and a `DELETE`
  do too, and the `GET` of a single workspace is checked: without a role in
  the workspace it is a 403 in plain text, whether the workspace exists or
  not. On 3.16.0, 3.16.1 and 3.17.0 it is that 403 for a holder of a role
  too, seen for the roles `user` and `admin` of the workspace: nobody but an
  administrator reads a single workspace there. From 3.18.0 on, seen on
  3.18.0 and 3.18.1, a holder of either role reads it. On every release from
  3.16.0 on a holder of the role `admin` is refused the `PATCH` and the
  `DELETE` like any other user, and the list of the workspaces shows a user
  those it has a role in. Before 3.16.0 the server checks none of the three:
  a user without any role reads, changes and deletes every workspace.
- The server takes a workspace for empty when none of its tables has a row
  for it, and its delete in the mode `RESTRICT`, which is the default,
  answers `INVALID_STATE` with the status 500 and the name of the first table
  that has one. The tables, in that order, on the three tested releases:
  registered models (prompts are among them), experiments, evaluation
  datasets, webhooks, gateway secrets, endpoints, model definitions, budget
  policies, guardrails, jobs; on 3.15.2 and 3.18.1 also MCP servers, and on
  3.18.1 skills. The roles of a workspace are no content, and go with it in every
  mode.
- The roles that go with a workspace are all of them: those somebody created
  there, with their permissions and their assignments, and those named
  `__user_<id>__`, with what single users hold in the workspace. Afterwards
  the read of such a role, and the list of its holders, are
  `RESOURCE_DOES_NOT_EXIST`, and the roles of a user are answered without
  it: seen on 3.14.0 with SQLite, for a delete with `CASCADE` and one with
  `SET_DEFAULT`, and on 3.18.1 with SQLite and with PostgreSQL, in each of
  the three modes, for a workspace that held nothing else.
- Each of those kinds but the jobs has a list under `/api`. The lists of the
  guardrails (`GET gateway/guardrails/list`), of the MCP servers
  (`GET mcp-servers`) and of the skills (`GET skills`) are paged, with
  `max_results` and `page_token`; the last two take 1000 at most and end with
  a token that is `null`, and the first is `{}` when there is none. MCP
  servers have their routes from MLflow 3.15.0 on and skills from 3.18.0 on,
  read off the routes of 3.14.0, 3.15.0, 3.17.2 and 3.18.0. An MCP server is
  registered with a name of the form `com.example/slug`, a skill with any
  name, and a skill is known by its organization and its name together. The
  jobs have a search under `/ajax-api` alone, `POST jobs/search`: the test
  server of 3.18.1 answers it, and those of 3.14.0 and 3.15.2 answer with
  the 404 page, although their lists of routes have it.
- `CASCADE` fails, with `INVALID_STATE` and the words of the database, for a
  workspace with a guardrail whose scorer belongs to an experiment of the
  same workspace: seen on 3.14.0 and 3.18.1 with SQLite. The guardrails have
  to go first. `SET_DEFAULT` moves such a workspace.
- Two of those tables keep what was deleted. An experiment that is deleted
  counts until `mlflow gc` removes it. **A webhook that is deleted counts for
  good**: the server marks the row and keeps it, no list and no read shows
  it, and `mlflow gc` does not touch it. Everything else the provider manages
  is deleted for good by its delete.
- `CASCADE` deletes every row of those tables, for good: an experiment is
  gone with its id, which SQLite then gives to the next experiment.
  `SET_DEFAULT` moves every row to the workspace `default`, as it is: an
  experiment keeps its id, its stage and its artifact location, which names
  the workspace it came from; an endpoint keeps its models, and a budget
  policy its endpoint.
- `SET_DEFAULT` moves nothing while a row of the workspace has the name of a
  row of the same table in the default workspace, and answers `INVALID_STATE`
  with the names. It compares the names of webhooks, which are not unique
  otherwise, and those of deleted webhooks on both sides: the answer then
  names a webhook that no list shows. A budget policy has no name and is
  always moved. On 3.14.0 and 3.15.2 the name of a gateway secret is not
  compared in advance: the move fails on it in the database, and the answer
  has the words of the database. Read in the source of 3.18.1 and not seen:
  a skill whose version keeps its content in MLflow's own artifact store
  stops the move as well.
- The tombstone that a destroy of `mlflow_experiment` leaves has its id in
  its name, so no name stands against its move. Moved to the default
  workspace it is removed by `mlflow gc --experiment-ids`, on SQLite and on
  PostgreSQL, and a workspace and an experiment of the same names can be
  created again at once.
- A webhook that was renamed before its delete is kept under the new name:
  two workspaces in each of which a webhook of one name was renamed to
  `deleted-<id>` and deleted were both moved to the default workspace, and so
  was a third with a webhook of that name in use. Without the rename the
  second move is refused. Seen on the three tested releases.
- **An experiment that `SET_DEFAULT` moves is cut off from the artifacts that
  the server serves.** It keeps its artifact location, and where the server
  serves the artifacts itself that is `mlflow-artifacts:/workspaces/<name>/<id>`.
  The server answers every request for such a path from the default workspace
  with a 400, `Artifact path targets workspace '<name>' but the workspace
  specified in the request is 'default'`: the list of the artifacts of a run
  that was moved, and the upload for a new run of the moved experiment, whose
  artifacts get a path under the old name too. A workspace with an artifact
  root of its own gives its experiments a location under that root, such as
  `s3://bucket/prefix/<id>`, which the server does not serve. Seen on the
  three tested releases.
- **`mlflow gc` fails from then on, for every experiment of the server**, once
  a run of such an experiment is deleted: the command removes the deleted runs
  of every experiment, asks the server to delete the artifacts of each, and
  stops at the 400. It does so with `--workspace default`, with
  `--all-workspaces` and without either. Nothing that the API has removes such
  a run. Before the workspace is deleted, `mlflow gc --workspace <name>
  --experiment-ids <id>` removes a deleted experiment with its runs. Seen on
  the three tested releases.
- `GET workspaces` is refused to nobody and is not paged. Seen the same on
  3.14.0, 3.15.2, 3.16.0, 3.17.0, 3.18.0 and 3.18.1: an administrator is
  listed every workspace, sorted by name, each with its description and its
  artifact root as the read of one has them; every other user is listed the
  workspaces in which somebody gave it a role, whatever that role lets, a
  role without a permission and a role of the workspace `default` included,
  and `{}` when there is none. A user who holds nothing in a workspace but a
  role `__user_<id>__` of the server's own is not listed that workspace, and
  is shown its roles all the same. The server makes no role for the
  workspace `default`; a user who is given one that somebody created there
  is listed that workspace, seen on 3.14.0, 3.15.2 and 3.18.1.
- `GET /version` with the header of a workspace the server has is a 403 on
  3.16.0 for a user who is not an administrator, as that release answers
  every question about its version to such a user, and a 200 on 3.14.0,
  3.15.2, 3.16.1, 3.17.0, 3.18.0 and 3.18.1. With the header of a workspace
  the server does not have it is `Workspace '<name>' not found` on all
  seven, for every user. With a header that is no name of a workspace, such
  as `UPPER`, it is a 400 `INVALID_PARAMETER_VALUE` that quotes the pattern
  of a name (`workspace-invalid-name.json`), and the list of the roles of
  such a workspace is empty for an administrator: seen on 3.18.1.
- Without `--workspace`, `mlflow gc` opens the database as one without
  workspaces and refuses to start while a single experiment is in another
  workspace than the default one (`Cannot disable workspaces because
  experiments exist outside the default workspace`). With `--workspace
  default` it removes what is deleted in the default workspace, whatever the
  other workspaces hold. Seen on the three tested releases.

Users of the basic-auth app:

- A user is `{"id", "username", "is_admin"}`, under `/api/2.0/mlflow/users/`
  on every tested release, and has no time of creation. `POST users/create`
  and `GET users/get` answer `{"user": {...}}`; `PATCH users/update-password`,
  `PATCH users/update-admin` and `DELETE users/delete` answer `{}`. Nothing
  renames a user. The server does not look at a workspace for these calls,
  but for one it does not have: then it answers every one of them with
  `Workspace '<name>' not found`.
- A create ignores `is_admin`: every new user is none, and `PATCH
  users/update-admin` makes one. It also takes the flag away, from every
  user: from the one that sent the request, and from the last administrator,
  after which nobody can give it back.
- The name is any text that is not empty: white space, a slash, a colon, a
  line break and a name of white space alone are stored as they are, and
  compared exactly, the case of the letters included. An empty one is a 400
  in plain text, `Username and password cannot be empty.` A user whose name
  has a colon cannot log in, because HTTP Basic authentication ends the
  name there. The newest tested release holds a name to 255 characters; the
  two older ones leave that to the database, where SQLite stores 256 and
  PostgreSQL answers `BAD_REQUEST` with its statement, which has the hash of
  the password.
- A NUL character in a name is refused by the newest tested release, on
  SQLite and on PostgreSQL, with `INVALID_PARAMETER_VALUE` and `'Username'
  cannot contain NUL (0x00) characters`. The two older ones leave it to the
  database: SQLite stores the name, and PostgreSQL answers `INTERNAL_ERROR`
  as a 500, `A string literal cannot contain NUL (0x00) characters.`
- A password has at least 12 characters, counted in characters, on every
  tested release when a user is created: 12 letters of two bytes each are
  taken, and 6 are not. It is stored as it is sent, white space included,
  and one of 5000 characters is taken. Only the newest tested release holds
  `PATCH users/update-password` to the same: the two older ones store 11
  characters, and an empty password.
- A name that is taken is `RESOURCE_ALREADY_EXISTS`. The two older tested
  releases end that message with the statement of the database, whose
  parameters are the hash of the password that was sent.
- For the user that sends the request, `PATCH users/update-password` needs
  `current_password` as well, and is a 400 without it, with a wrong one and
  with a new password that is the current one; `DELETE users/delete` is a
  400 `BAD_REQUEST`, `Users cannot delete their own account`. An
  administrator sets the password of another user without it, to the one
  that user has as well.
- Who may do what is the same on the three tested releases, with and
  without workspaces. A user who is not an administrator reads itself, the
  list of its own roles, and changes its own password; every other call
  about a user is a 403 in plain text, also for a user that does not exist.
  The one exception is a holder of `MANAGE` on a workspace: `POST
  users/create` answers it with a success, with and without the header of
  that workspace, and it can neither read nor delete the user it made.
- `GET /api/3.0/mlflow/users/roles/list?username=` has every role of a user,
  each with its workspace and its permissions: the ones an assignment gave,
  and the roles named `__user_<id>__`, one in each workspace, in which the
  server keeps the permissions the user holds directly. It makes such a
  role, with `MANAGE`, when the user creates an experiment, a registered
  model or a gateway secret, and refuses the prefix `__user_` to every role
  somebody creates.
- Deleting a user deletes its assignments and its `__user_<id>__` roles with
  their permissions. What the user created stays, and what let the user
  change it is gone. A budget policy of the AI Gateway for the user names it
  and stays too. A user created again under the name gets nothing back: no
  role, no permission, and no more right to what the user of before created
  than any other user has, which on a server with workspaces is none.
- SQLite gives the id of the user with the highest id to the next user once
  that one is deleted; PostgreSQL gives no id twice.
- The basic-auth app answers a Bearer token as it answers no credentials,
  the question who the user is included. A provider that is configured with
  a token gets to that question only through a proxy that logs in for it.

Roles of the basic-auth app and their permissions:

- A role is `{"id", "name", "workspace", "description", "permissions"}`,
  under `/api/3.0/mlflow/roles/`, and has no time of creation. `POST
  roles/create` and `GET roles/get?role_id=` answer `{"role": {...}}`, the
  second with every permission of the role; `PATCH roles/update` answers the
  same and `DELETE roles/delete` answers `{}`. There is no read by name:
  `GET roles/list?workspace=` has the roles of a workspace, those the server
  made included, and is not paged. Seen the same on 3.14.0, 3.15.2, 3.16.0,
  3.16.1, 3.17.0, 3.18.0 and 3.18.1 but for what the next items say.
- The workspace of a role is a field of the create and is required there;
  the header does not replace it. With the header of a workspace the server
  has, every route of the roles answers as without it; with one it does not
  have, every route is `Workspace '<name>' not found`; on a server without
  workspaces every request with the header is `FEATURE_DISABLED`.
- From MLflow 3.18.0 on, seen on 3.18.0 itself and not on 3.17.0, and absent
  from the source of 3.17.2, a server with workspaces answers the create of
  a role for a workspace it does not have with `INVALID_PARAMETER_VALUE`,
  `Workspace '<name>' does not exist.` Before, it stores the role. A server
  without workspaces stores any text that is not empty as the workspace of a
  role, on every release, and looks for the roles of a user in `default`
  alone: a role of another workspace gives nothing there.
- A name is unique in its workspace and compared exactly. An empty one, and
  one of white space alone, is a 400, and so is one that starts with
  `__user_`, on a create and on a rename. From 3.18.0 on the server holds a
  name to 255 characters and a description to 1024, and refuses a NUL
  character in a name. Before, it leaves all three to the database: SQLite
  stores what it is given, and PostgreSQL, whose columns hold 255 and 1024
  characters, answers `BAD_REQUEST` with its own words, and a NUL character
  with a 500.
- A role without a description has `null` for it. An empty description is
  stored as an empty text, by a create and by an update, and no request
  makes it `null` again: an update with `null` counts as one without the
  field. An update that names neither the name nor the description is a
  400. It ignores a `workspace`.
- A name that is taken: the create answers `RESOURCE_ALREADY_EXISTS`, before
  3.18.0 with the words of the database after MLflow's own; the rename
  answers the same code in MLflow's own words on every release.
- The server deletes a role with its permissions and its assignments, and
  refuses nothing: a seeded role, a role that users hold, and the role with
  which the user that sends the delete manages the workspace. `GET
  roles/users/list?role_id=` has the assignments of a role, each with the id
  of its user and no name.
- For every workspace it is asked to create the server makes the roles
  `admin`, with `MANAGE` on the workspace, and `user`, with `USE` on it. It
  never looks for either by its name: a user is let into a workspace by a
  permission, whatever the role is called. Both can be renamed and deleted,
  the server does not make them again, and a role of either name can be
  created afterwards.
- A role `__user_<id>__` can be renamed and deleted by an administrator like
  any other. Renamed, it is an ordinary role that its user holds, and the
  server makes a new one of the old name the next time the user creates
  something. Deleted, it takes along the right of the user to what it
  created.
- SQLite gives the id of the role with the highest id to the next role once
  that one is deleted, and the same for a permission; PostgreSQL gives no
  id twice.
- A permission of a role is `{"id", "role_id", "resource_type",
  "resource_pattern", "permission"}`. `POST roles/permissions/add` and
  `PATCH roles/permissions/update` answer `{"role_permission": {...}}`,
  `DELETE roles/permissions/remove` answers `{}`, and nothing reads one
  permission: `GET roles/permissions/list?role_id=` and the role itself have
  them all. An update changes the permission and ignores a type and a
  pattern. A role has one permission for a type and a pattern: a second one
  is `RESOURCE_ALREADY_EXISTS`, whatever it lets, before 3.18.0 with the
  words of the database. A permission can be added to a role
  `__user_<id>__`, and is then one that its user holds directly.
- The types: 3.14.0 has `experiment`, `gateway_endpoint`,
  `gateway_model_definition`, `gateway_secret`, `prompt`,
  `registered_model`, `scorer` and `workspace`. `mcp_server` is there from
  3.15.0 on, read in the source of 3.15.0 and seen on 3.15.2. From 3.17.0
  on, seen on 3.17.0 itself and not on 3.16.1, there are also `assessment`,
  `logged_model`, `mcp_server_version`, `prompt_version`,
  `registered_model_version`, `review_queue`, `run`, `scorer_version` and
  `trace`, each of which takes the pattern `*` and no other. `skill` is
  there from 3.18.0 on. A type is in lower case; the answer to one the
  release does not have lists the ones it has.
- The permissions are `READ`, `USE`, `EDIT` and `MANAGE`, and from 3.17.0
  on, seen on 3.17.0 itself and not on 3.16.1, `DENY`. `NO_PERMISSIONS` is a
  word every release knows and stores for no role. A `workspace` takes `USE`
  and `MANAGE` alone, and a `skill` takes no `USE`. Seen on 3.18.1 for an
  experiment: `READ` and `USE` read it, `EDIT` also logs a run to it and
  tags it, `MANAGE` also deletes it, and a `DENY` of one role for a
  registered model takes away what the `MANAGE` of another role on every
  model gives.
- **A pattern is compared exactly.** It is `*`, for every object of the type
  in the workspace of the role, or the id or the name of one: read in the
  source of the oldest and the newest tested release, and seen on 3.14.0,
  3.17.0, 3.18.0 and 3.18.1, where a permission for `mod*` let a user read
  the model of exactly that name and not the model `mod1`. An experiment is
  named by its id, a registered model and a prompt by their names, an object
  of the gateway by its id, a scorer by the id of its experiment, a slash
  and its name.
- The name of a scorer in such a pattern is percent-encoded. Seen on 3.14.0
  and 3.18.1, with two scorers that the second client of a probe registered
  by hand: a permission for `1/plain` let a user read the scorer `plain` of
  the experiment 1; for the scorer `my scorer/v2` a permission for `1/my
  scorer/v2` was stored and gave nothing, and one for `1/my%20scorer%2Fv2`
  let the user read it. Which characters stay as they are is read in the
  source of both and not seen for each: the server writes the name with
  Python's `quote` and no safe character, which leaves letters, digits, `-`,
  `.`, `_` and `~` and writes the hexadecimal digits in upper case
  (`scorerNameAsStored`). No acceptance test registers a scorer.
- Before 3.18.0 every pattern but the one of a `workspace` is stored as it
  is sent, an empty one and one of white space included, and a permission
  for the experiment `04` gives nothing for the experiment 4. From 3.18.0
  on, seen on 3.18.0 itself and not on 3.17.0, the pattern of an experiment
  is `*` or what Python reads as an integer, stored as that integer: `077`,
  ` 78`, `+5` and `1_0` are stored as `77`, `78`, `5` and `10`, and any other
  text is a 400. The same is done to the part of a scorer's pattern in front
  of its first slash. A `skill` takes `*`, a name without a slash, or
  `@organization/name`. A registered model still takes any text, an empty one
  included. The column of a pattern holds 255 characters on PostgreSQL, on
  the oldest and the newest tested release, which no release checks itself.
- The server takes a permission for an object that does not exist, and
  keeps the permission of an experiment that is deleted.
- Who may do what is the same on those seven releases. An administrator may
  do everything. A user who holds `MANAGE` on a workspace through a role,
  the seeded `admin` or any other, creates roles in that workspace, reads,
  lists, renames and deletes them, adds, changes and removes their
  permissions, lists their holders and assigns them, and gets a 403 in
  plain text for all of that in another workspace, and for a role or a
  permission that does not exist. So a role that such a user deleted is a
  403 to it from then on, for the read and for a second delete, where an
  administrator gets the 404 of a role that is gone; the list of the
  workspace answers the user without the role. Seen on the oldest and the
  newest tested release. A user with another role in the workspace
  reads its roles and their permissions and gets a 403 for everything else,
  the list of the holders included. A user without a role in the workspace
  gets a 403 for every call. The list of all roles, without a workspace, is
  for an administrator alone. On a server without workspaces the workspace
  is `default`, with the same rules.
- From MLflow 3.18.0 on, seen on 3.18.0 itself and not on 3.17.0, the
  basic-auth app refuses to rename a registered model while a role of its
  workspace holds a permission whose pattern is exactly the name of the
  model. The delete of such a model is refused from 3.18.1 on: 3.18.0
  deletes it. A permission for `*`, and one of a role of another
  workspace, stands against neither.
- A change of a permission is in force with the next request, also on the
  test servers that keep a checked password for a minute.
- The permissions of a role come back in the order of the database, in
  `roles/get` and in `roles/list` alike. SQLite returns them as they were
  added. PostgreSQL returned a permission that was updated behind the
  others: seen on 3.18.1 on a server that a run of the acceptance tests had
  filled, and not on servers that were just started.
- `GET roles/list?workspace=` is answered to an administrator and to every
  user who holds a role in the workspace, one of the server's own included,
  and is a 403 for everybody else, also for a workspace the server does not
  have, where an administrator gets an empty list. On a server without
  workspaces a user who is not an administrator and holds no role in
  `default` gets the 403 for that workspace. Seen the same on 3.14.0,
  3.15.2, 3.16.0, 3.17.0, 3.18.0 and 3.18.1.
- `USE` on a workspace lets a user in and shows it nothing of what others
  created there: a holder of a role with that permission alone was refused
  the read of an experiment that the administrator had created in the
  workspace, read it with `READ` on every experiment in the same role, and
  tagged it only with `EDIT` on that experiment as a permission of its own.
  Seen on 3.14.0, 3.15.2 and 3.18.1.

Who holds a role, seen the same on 3.14.0, 3.15.2, 3.16.0, 3.16.1, 3.17.0,
3.18.0 and 3.18.1, with and without workspaces:

- `POST roles/assign` takes the name of a user and the id of a role and
  answers `{"assignment": {"id", "role_id", "user_id"}}`. A user who holds
  the role already is `RESOURCE_ALREADY_EXISTS`, in MLflow's own words, with
  the two ids. A user and a role that do not exist are both
  `RESOURCE_DOES_NOT_EXIST`, in other words each. The server assigns every
  role, a role `__user_<id>__` of another user included, whose permissions
  the user then holds.
- `DELETE roles/unassign` takes the same two in a JSON body or in the query
  and answers `{}`. A user who does not hold the role, and a role that does
  not exist, are `RESOURCE_DOES_NOT_EXIST` with `User role assignment
  (user_id=..., role_id=...) not found`, and so is a user that does not
  exist, with the words about the user. A `POST` is a 405.
- A user who was given the role `__user_<id>__` of another user is listed
  that role among its own, by `GET users/roles/list?username=`, with the
  permissions of the other user in it and under the name that has the id of
  the other user: seen on the three tested releases, with and without
  workspaces. A grant for such a user, for a type and a pattern that the
  role of the other user has a permission for, is a success and stores a
  second permission, in the role of the user's own, which the server makes
  then; the roles of the user have the one it was given first in front. A
  revoke for such a user who has no permission of its own for the type and
  the pattern is `RESOURCE_DOES_NOT_EXIST`, `Permission for user=... not
  found`, and the role of the other user keeps what it had. Seen on the
  three tested releases with SQLite.
- An assignment has an id that no call takes. `GET roles/users/list` has it
  with the ids of the role and of the user, and no name; `GET
  users/roles/list?username=` has the roles of a user, each with its
  workspace and its permissions, and no assignment.
- Who may do what: an administrator everything. A user who holds `MANAGE`
  on a workspace through a role assigns and unassigns the roles of that
  workspace and lists their holders; for a role of another workspace, and
  for one that does not exist, each of those is a 403 in plain text. Such a
  user is shown the roles and the permissions of a user who holds a role in
  that workspace, a role `__user_<id>__` there included, and gets a 403 for
  a user who holds nothing there and for one that does not exist. Its
  assign and its unassign of a user that does not exist are the 404 of an
  administrator. Every other user reads its own roles and gets a 403 for
  the rest.
- **The roles of a user are answered in part, without a word.** `GET
  users/roles/list?username=` gives an administrator, and the user itself,
  every role. Everybody else gets a 403 unless the asker manages a
  workspace in which the user holds something, and then a 200 with the
  roles of the workspaces that the asker manages and no other: read in the
  source of 3.18.1 (`list_user_roles`), and seen on the three tested
  releases, where a user who managed two workspaces and lost one was
  answered with the roles that another user held in the one it kept. The
  holders of a role of the workspace it lost, the roles of that workspace
  and the role itself were a 403 to it then; with another role in that
  workspace it read the roles of the workspace, those named `__user_<id>__`
  with their permissions included, and the holders stayed a 403.
- An assignment is in force with the next request of the user, and so is
  its end: on a server with workspaces a user without a role creates
  nothing in a workspace, creates an experiment there with the role `user`,
  and is refused again once the role is taken away.

Permissions that a single user holds directly:

- `POST /api/3.0/mlflow/users/permissions/grant` takes `username`,
  `resource_type`, `resource_id` and `permission`, and `POST
  users/permissions/revoke` the first three; both answer `{}`, and a
  `DELETE` is a 405. The server keeps the permission as one of a role named
  `__user_<id>__`, after the id of the user, in the workspace of the header
  of the request, the default one without a header. It makes that role, and
  the assignment of the user to it, with the first permission, and leaves
  the role behind, empty, when the last one is revoked. A server without
  workspaces fails both requests when they carry the header.
- What it calls `resource_id` in those two requests it lists as
  `resource_pattern`: in `GET users/permissions/list?username=`, which has
  every permission the user holds through any role, each with the name and
  the workspace of its role and without an id, and in the roles of the user,
  which have the ids.
- A user holds one permission for a type and a pattern in a workspace: a
  second grant is `RESOURCE_ALREADY_EXISTS`, whatever it lets, in MLflow's
  own words on every tested release. The creator of an experiment, a
  registered model or an object of the gateway is granted `MANAGE` on it by
  the server, administrators included, so a grant for the creator is
  answered that way. A revoke of what is not there is
  `RESOURCE_DOES_NOT_EXIST`, and so are a grant and a revoke for a user that
  does not exist.
- The types and the permissions are those of a role for the release, but
  `workspace`, which is a 400 with a sentence of its own on every release.
  A pattern is stored as the call that adds a permission to a role stores
  it, with one difference: from MLflow 3.18.0 on, seen on 3.18.0 itself and
  not on 3.17.0, the id of an experiment is stored as the number it is,
  `0777` as `777`, and the same part of the pattern of a scorer, but a text
  that is no number is stored as it is, where the call for a role refuses
  it. An empty pattern is stored on every release. PostgreSQL holds a
  pattern to 255 characters, with `BAD_REQUEST` and the words of the
  database for one more.
- A permission in a workspace that is not the one of the object is stored
  and gives nothing: a user with `MANAGE` on an experiment through a grant
  in another workspace is refused the read of it.
- The call that changes a permission of a role, `PATCH
  roles/permissions/update`, changes a permission of a role `__user_<id>__`
  by its id, for an administrator and for a user who holds `MANAGE` on the
  workspace, on the seven releases; and the call that removes one removes
  it.
- Who may grant and revoke: an administrator everything, for objects that
  do not exist too. A user who holds `MANAGE` on a workspace through a role
  grants for an experiment and for a registered model there that exist, on
  the seven releases, with and without workspaces. For one that does not
  exist such a user is refused with a 403 on a server with workspaces, on
  all seven; without workspaces on 3.14.0, and not from 3.15.2 on. For
  every object of a type, `*`, it is refused with workspaces before 3.17.0,
  and without them on 3.14.0 alone. For every prompt and for every scorer
  it is a 400, `resource_type '...' is not supported by the per-user
  permission convenience APIs`, before 3.17.0, and for one prompt by its
  name on all seven. A user who holds `MANAGE` on a single object, as its
  creator does, grants and revokes for that object and is refused for every
  other and for `*`.
- Who may read: an administrator, the user itself, and a user who holds
  `MANAGE` on a workspace for a user who holds something in that workspace.
  A user who manages a single object gets a 403 for the roles and the
  permissions of another user, and for the call that changes a permission
  of a role. Every user with a role in a workspace reads the roles of that
  workspace, those named `__user_<id>__` with their permissions included.
- A rename of a registered model moves the permissions that users hold for
  its name to the new name, and a delete removes them; those for an
  experiment stay when the experiment is deleted. A permission of a single
  user on the name a model has stands against neither its rename nor its
  delete. A rename to a name that a user holds a permission for is another
  matter: from MLflow 3.18.0 on it is `INVALID_PARAMETER_VALUE`, `Cannot
  rename ... because users already have permissions on ...`, and the model
  keeps its name; before, the model is renamed and the answer is
  `BAD_REQUEST` with the words of the database.
- A user who is taken out of its own role `__user_<id>__` holds none of
  the permissions in it, and the role keeps them: a grant for one of them
  is then `RESOURCE_ALREADY_EXISTS`, and a grant for another gives the user
  the role again.
- A grant and a revoke are in force with the next request of the user.

Terraform and OpenTofu, with a registered model and a permission that names it:

- With the pattern of the permission written as a reference to the name of
  the model, a new name for the model replaces the permission, and both
  CLIs destroy the old permission, then rename the model, then create the
  new permission: seen in every run, on both.
- With `create_before_destroy` on the permission the model is renamed
  first, while the permission for the old name is there, which a server
  that guards the model refuses. For a resource that is in the
  configuration both CLIs read that line from the configuration: taken away
  in the same change as the new name, the order is the one from before.
- A model and its permission that leave the configuration together are
  destroyed in the order permission, model.
- With the name written out in the pattern there is no order between the
  two, and a rename or a destroy of the model alone is sent while the
  permission is there.
- A permission whose `role_id` changes is updated in place, and neither CLI
  sends an update before the destroy of what the resource refers to. With
  the role and the model both replaced in one apply, as for another name of
  the workspace of both, the destroy of the role, which takes the
  permission along, and the destroy of the model are side by side. On
  MLflow 3.18.1 the delete of the model was refused in 30 of 32 such
  applies, 16 of 17 with Terraform and 14 of 15 with OpenTofu, and went
  through where the delete of the role was answered first. The role was
  gone after every refusal, and the second apply completed. Up to 0.3.0 the
  permission was replaced, and removed first in every run. On MLflow 3.14.0
  the apply goes through, as that release deletes such a model.
- With `depends_on = [mlflow_registered_model.<name>]` in the role, both
  CLIs destroy the role before the model: 14 of 14 applies with each. The
  line orders the two also when it is written in the change that replaces
  them, without an apply before it: 3 of those 14.
- With the permission moved between two roles that both stay, and the model
  replaced in the same apply, the update of the permission waits for the
  new model, and the delete of the model was refused in every apply, 4 of 4
  with each CLI, the second apply as the first. With `-replace` for the
  permission in that apply both CLIs destroy the permission, destroy and
  create the model and create the permission for the new role, and the plan
  after it is empty (`TestAccRolePermission_modelOrder`).
- With the role one that the server made with the workspace, looked up by
  a data source whose `workspace` refers to the workspace, and another name
  for that workspace, the role goes only with the workspace, which both
  CLIs destroy after the model: on MLflow 3.18.1 the delete of the model
  was refused in every apply, 4 of 4 with Terraform and 2 of 2 with
  OpenTofu, the second apply as the first, and no resource takes a
  `depends_on`. The released 0.3.0 replaced the permission and applied the
  same change.
- With `create_before_destroy` in the role and another name for the
  workspace of the role and the model, the old role is destroyed after the
  update of the permission, which waits for the new model, and the delete
  of the model was refused in every apply, 4 of 4 with Terraform and 2 of 2
  with OpenTofu. With the `depends_on` on the model in that role as well,
  both CLIs take the model along: new workspace, new model, new role, the
  update of the permission, then the old role, the old model and the old
  workspace, and the plan after it is empty.
- `-replace` for the permission gets through in each of those cases, on
  both CLIs: the permission is destroyed before the model, and the plan
  after the apply is empty. After a refusal that the delete of a replaced
  role came too late for, the role is gone and the read before the plan
  takes the permission out of the state: an apply with `-replace` for it
  then lists a create and completes, 3 of 3 with each CLI. Neither CLI
  minds a `-replace` for a resource that is in the configuration and not in
  the state.
- A permission of a single user goes the same way with a reference: both
  CLIs revoke it, rename the model and grant it for the new name, the plan
  after it is empty, and a model that leaves the configuration with its
  permission is destroyed after it. With the name written out the model is
  renamed alone, the server moves the permission to the new name, and the
  resource, which still asks for the old one, reads as gone: the create
  that follows for the new name is told that the user holds one, and the
  import ends in an empty plan.
- With `create_before_destroy` on a permission of a single user whose
  pattern is the reference, the new permission waits for the new name, so
  both CLIs rename the model first: no server refuses that, the server
  moves the permission, and the create is told that the user holds one. The
  state keeps the permission of the old name, which the next refresh finds
  gone, and the import of the one the server moved ends in an empty plan:
  seen on both CLIs.
- An import writes down nothing of what a resource refers to. The state has
  the model among the dependencies of an imported permission only after an
  apply, also one that changes nothing, and until then a model and its
  permission that leave the configuration together are destroyed side by
  side, in whatever order they end: seen with Terraform, in a lane where
  the model went first. A test that expects an order of a destroy applies
  after its import (`TestAccUserPermission_modelOrder`).

Terraform and OpenTofu, with a computed attribute that the plan keeps from
the state, seen on both CLIs with the `id` of `mlflow_role_permission` and of
`mlflow_user_permission` before their updates refused it:

- A plan modifier that keeps the value of the state (`UseStateForUnknown`)
  makes that value a part of the plan. An apply that returns another one, as
  for a permission that was removed and added again behind a saved plan, ends
  with `Provider produced inconsistent result after apply`, `.id: was ...,
  but now ...`, and "This is a bug in the provider". The request of the
  update was sent by then, and the server holds the change.
- `plan -refresh=false` and `apply -refresh=false` make such a plan from the
  state as it is, without a saved plan: that is how the tests get an update
  or a destroy to a state that a read would have corrected.

Terraform and OpenTofu, with a data source that looks into a workspace of
the same configuration, seen on both CLIs with `mlflow_role`:

- A data source is read while the plan is made, before anything is created,
  unless one of its arguments refers to a managed resource that the plan
  changes: then it is read during the apply, after that resource, and the
  plan says "will be read during apply (depends on a resource or a module
  with changes pending)" and shows what it computes as known after apply.
- So `workspace = mlflow_workspace.<name>.name` orders the lookup of a role
  that the server makes with a workspace after the create of that
  workspace, in one apply. A name that is written out, or that comes
  through a local value, does not: the first plan looks into a workspace
  that is not there, and fails.
- Every later change of that workspace, such as another description, has
  the lookup wait again. The `role_id` that an `mlflow_role_assignment`
  takes from it is then not known to the plan, and a value that is not
  known is a change to both CLIs: the plan lists the assignment as an
  update in place, with `role_id`, `role_workspace` and `user_id` as known
  after apply, and says "Plan: 0 to add, 2 to change, 0 to destroy." for
  the workspace and the assignment. While `role_id` replaced, which it did
  up to 0.3.0, the same plan was a replacement of the assignment, and the
  apply took the role from the user and gave it back.
- With a `terraform_data` between the two, whose `input` is the name of the
  workspace and whose `output` the data source takes, the first apply goes
  in the right order, and a change of the workspace that leaves its name
  alone is no change of that resource: the role is read while the plan is
  made. The first plan then says "will be read during apply (config refers
  to values not yet known)", because the `output` of a resource that is not
  there yet is not known. The guide to access management prints its
  configuration with the reference to the workspace itself and has that
  resource as a fragment, and `TestAccDocs_accessManagement` goes both
  ways: it applies a new description with the reference, and plans the next
  one with the resource in between, which is one update of the workspace.
- The `id` of an import block takes the `id` of the data source, a number,
  as it is: both CLIs convert it.

Terraform and OpenTofu, with a value that the plan did not know, seen on
both CLIs with the `role_id` of `mlflow_role_assignment` and of
`mlflow_role_permission`:

- During the apply both plan a resource once more, when they know the
  values that the plan left open, and apply what that second plan says.
  Where it is the state, they do not ask the provider to apply at all: for
  an assignment whose `role_id` turned out to be the one of the state, no
  request of an apply was logged, the output has no "Modifying..." line for
  it, and the summary counts it nowhere, "Resources: 0 added, 1 changed, 0
  destroyed." for a plan of two updates.
- An attribute that the plan left open may come back from the apply with
  any value, the one of the state included: a move within one workspace
  returns the `role_workspace` and the `user_id` from before.
- A role that is replaced is destroyed before the new one is created, and
  what refers to it is updated after that: the destroy of the role, its
  create, and then the updates of its permission and its assignment, in
  one apply.
- With `create_before_destroy` on the role the new role is created first,
  the two updates follow, each a move that adds or assigns for the new
  role and then removes or unassigns for the old one, and the old role is
  destroyed last, as a deposed object. The plan after it is empty. Seen on
  both CLIs.
- On the test server with SQLite, with no other test beside it, the role
  that such an apply created had the id of the one it had destroyed. Both
  CLIs then took the `role_id` of the permission and of the assignment for
  the one of the state, and sent nothing for either, while the server had
  deleted both with the old role: `TestAccRoleResources_replace` found no
  request that adds a permission. With what `providerData.deletedRole` has,
  the second plan leaves `role_workspace` open, both updates are asked for,
  and the plan after the apply is empty.
- The same was seen for a workspace that is replaced, as by another name,
  and the role `admin` that the server makes with it, looked up by a data
  source and given to a user: the role of the new workspace had the id of
  the one of the old workspace, the apply ended with "Resources: 1 added, 0
  changed, 1 destroyed.", and the next plan created the assignment that the
  state had kept. With the name of the workspace written down by its
  destroy, the assignment is updated in the same apply.
- A resource whose plan had nothing to do gets no update during the apply,
  whatever the provider would plan for it by then: a permission that has
  the id of such a role written out, with a postcondition and a
  `depends_on` that names the role, stayed in the state as it was, on both
  CLIs and without an error, and the read before the next plan took it out.
- A resource whose plan had something to do is planned once more during the
  apply, and the second plan is held to the first: a value that the first
  one had may not be open in the second. The same permission, with the id
  written out and a `depends_on` that names the role, and with another
  `permission` in the apply that replaced the role, was planned as an
  update in place with its `id` kept. After the role was destroyed and
  created again, under the id it had, both CLIs ended the apply with
  "Provider produced inconsistent final plan", once for `.id` and once for
  `.role_workspace`, each "was known, but now unknown", and "This is a bug
  in the provider". No request was sent for the permission, and the plan
  after it took the permission out of the state, with the warning about
  another role, and showed a create.
- Without the `depends_on` nothing orders the update of that permission and
  the destroy of the role, and both CLIs start the two side by side. On
  MLflow 3.18.1 the update went first in 16 of 16 applies, 8 with each CLI:
  the `PATCH` was answered for the permission of the old role, the role was
  deleted after it, and the apply ended without an error, as it did with
  the released 0.3.0. With a stand-in for the server that holds its answers
  back, the same apply also ended with "The role permission was changed and
  could not be read", where the role was gone by the read after the
  `PATCH`; with the error of the update that says to plan again, where the
  role went before the request arrived; and with "Provider produced
  inconsistent final plan", where the role was gone before the second plan,
  which without a `depends_on` was seen in a few applies whose answers were
  not held back, and with `-parallelism=1`. The plan after each took the
  permission out of the state and showed a create.

Terraform and OpenTofu, with the objects of the gateway:

- Both destroy a resource that left the configuration, or that is replaced,
  before they update a resource that referred to it. A model definition that
  is taken out of an endpoint and out of the configuration in one change is
  therefore deleted while the endpoint routes to it, which the server
  refuses. With `create_before_destroy` on the model definition the endpoint
  is updated first, also when the line was added by an apply that changed
  nothing else.
- Both keep `create_before_destroy` in the state and read it from there for a
  resource that left the configuration. A line that is written together with
  the removal, or after the apply that failed, changes nothing: it has to be
  applied while the resource is still in the configuration.
- `create_before_destroy` goes on to what a resource depends on: from an
  endpoint to its model definitions, and from a model definition to its
  secret.

Webhooks:

- A webhook has a UUID for its id. Names are not unique, the server gives no
  way to look one up by its name, and a delete is for good to every route
  about webhooks. In its database the server keeps the row, marked as
  deleted: see "Workspaces" for what that does to the workspace of the
  webhook. The list
  (`GET webhooks`) has the newest first, in pages of at most 1000, and is
  `{}` when there is none.
- The name is letters of ASCII, digits, `.`, `_` and `-`, starts and ends with
  a letter or digit, and has at most 63 characters, although the message of the
  server says "less than 63". The URL is stored byte for byte. PostgreSQL
  stores a URL of 500 characters, a description of 1000 and a secret of 687
  bytes, whose encrypted form fills a column of 1000; one more is `BAD_REQUEST`
  with the words of the database.
- The events come back sorted, each a pair of an entity and an action in upper
  case. A pair the server does not have is a 400 with the valid actions. A name
  it does not know, or one in lower case, is the 500 page of the web framework
  (`IsCrash`). An unknown status is stored as `ACTIVE`. The tested releases all
  have the same events.
- An empty description is stored as none. From MLflow 3.16.0 on, seen on 3.16.0
  itself, `PATCH` with an empty description or secret removes it, and one
  without a status keeps the status. Before, an empty value changes nothing, and
  a `PATCH` without a status sets the webhook to `ACTIVE`. Every other field
  that a `PATCH` leaves out stays as it is, on every tested release.
- No answer says whether a webhook has a secret. `POST webhooks/<id>/test` makes
  the server call the webhook at once, also when it is disabled, and the
  signature of that call is the one way to see the secret:
  `X-MLflow-Signature: v1,<base64>` is the HMAC-SHA256 of the delivery id, the
  timestamp and the raw body, joined by periods. Without a secret the header is
  absent. A receiver that fails is tried four times, which takes seven seconds.
  The calls for real events come from a list of webhooks that the server keeps
  for a minute, so no test looks at those after a change.
- The server encrypts the secrets with a key. Without
  `MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY` every worker process makes its own when
  it starts. Every call about a webhook whose secret it cannot decrypt, the
  delete and the list included, is then answered with `INTERNAL_ERROR` as a 500
  with an empty message (`IsUnexplained`), and no webhook is called for an event
  that such a webhook listens for. With the default number of workers this
  happens right after the create.
- By default the server calls only `https` and only public addresses, and
  resolves the host when the webhook is created and on every `PATCH` that has
  the URL in it, changed or not. Every refusal, the one of a host that does not
  resolve included, is a 400 with a sentence that can be passed on.
- Webhooks live in a workspace, and their answers do not name it. Under the auth
  app every call about one is a 403 for a user who is not an administrator, on
  every tested release.

## Tests

| Command | What it runs | Needs |
|---|---|---|
| `make test` | unit tests with the race detector, and `test/meta` | nothing |
| `make lint` | golangci-lint at the pinned version | nothing |
| `make docs` | the generators; CI fails on a difference | `terraform` on the PATH |
| `make govulncheck` | known vulnerabilities in reachable code | network |
| `make server-up`, `make testacc [TF_CLI=tofu]`, `make server-down` | the acceptance tests | Docker, Terraform or OpenTofu, and for one test the registry of that CLI |
| `make upstream-routes` | the routes the client calls against those of the newest MLflow release | Docker, `curl`, `jq`, network |

The acceptance tests (`TestAcc*`) run the provider of the working tree
inside the test process, driven by a real CLI, against the servers of
`test/server/compose.yaml`: `plain` (no authentication), `auth` (the
basic-auth app), `authws` (the basic-auth app with workspaces, under the
static prefix `/mlflow`) and `authws-pg` (the basic-auth app with workspaces,
on PostgreSQL). The first three keep their data in SQLite, which stores what
does not fit a column; a test of a limit runs against `authws-pg`. `auth` and
`authws` keep a checked password for a minute, because the check costs 0.2 s
a request; `authws-pg` answers credentials as MLflow does by default, and a
test of what the auth app does with credentials runs there.

A run is a **lane**. It declares its MLflow release (`MLFLOW_VERSION`) and
its servers (`MLFLOW_ACC_SERVERS`); `make testacc` sets both. A lane of the
workflow matrix also declares the release of its CLI (`TF_CLI_VERSION`), and
`hack/testacc.sh` refuses to start with another. The rules, implemented in
`internal/acctest`:

- A test gets its server with `acctest.Use(t, acctest.Auth)`. If the lane
  declares the server and it is missing, unreachable or not what its name
  says (no auth app, no workspaces, a database that stores a name too long
  for its column), the test **fails**. It never skips for that.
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
- `TestAcc` starts the name of an acceptance test and of no other test:
  `hack/testacc.sh` runs every test whose name starts with it, and counts it.
  A unit test of that prefix, as `TestAccessOfSomething` would be one, is
  counted as an acceptance test that passed, on a lane whose servers it
  never asked. `TestOnlyAcceptanceTestsStartWithTestAcc` of `test/meta`
  holds every test of the module with that prefix to a call of
  `acctest.Use`, or of `acctest.Enabled` for the few that drive the CLI
  against no server of the lane, in the test or in a function of its
  package that it calls. It reads names: a test that asks and does nothing
  with the answer passes it.
- What the server cannot tell is read off a proxy between the provider and
  the server (`target.Recorded(t)`), and a check block of an example has to
  pass (`acctest.ChecksPass`): Terraform only warns when one fails.
- Every check in an acceptance test compares with the server, through the
  second client (`target.Client(t)`), not only with the state. For each
  check, ask what would make it fail.
- An address where nothing listens is `http://127.0.0.1:1`, never a test
  server that was started and closed: its port goes to the next server a
  parallel test starts.
- A resource is tested in every place it can be managed in: without
  authentication, as the administrator, as a user who is not one
  (`target.User(t)`), in the default workspace and in a workspace of the
  test's own (`target.Workspace(t)`). The servers and the places of one
  server all run side by side, and so do the tests that run in every place
  (`everywhere` in `places_test.go`): they start when the tests that run
  one after another are through. A test that needs a server to itself is
  therefore not one of them, and names a single place. Call `acctest.Use`
  before `t.Parallel`.
- A webhook can be managed by an administrator only, so its tests run in the
  places of `asAdministrator`, and one test shows what any other user is told.
- A workspace is managed by an administrator on the two servers that run with
  workspaces (`withWorkspaces` in `workspace_acc_test.go`). What a database
  does not decide runs on the one with SQLite alone (`onePlaceWithWorkspaces`):
  `authws-pg` checks every password anew, and a step there costs many times
  what it costs on `authws`. One test shows what a member of a workspace and
  a user without a role are told, and one what a server without workspaces
  says. Every workspace of a test has a random name (`s.workspaceName(t)`)
  and is removed after the test with all it holds. The example of the docs
  has the fixed names `team-a` and `research`, which no other acceptance
  test gives a workspace.
- A user is managed by an administrator on the three servers that run the
  basic-auth app (`withUsers` in `user_acc_test.go`). What neither a database
  nor the check of a password decides runs on `auth` alone
  (`onePlaceWithUsers`), and what rests on the refusal of a password, or on an
  id that no user gets twice, on `authws-pg` alone
  (`whereEveryLoginIsChecked`). One test shows what a user who is not an
  administrator is told, and one what a server without the app says. Every
  user of a test has a random name (`s.userName(t)`) and is deleted after the
  test; the example of the docs has the fixed names `training-pipeline` and
  `operations`, which no other acceptance test gives a user.
- A role and its permissions are managed on the two servers that run the
  basic-auth app on SQLite (`withRoles` in `role_acc_test.go`): by the
  administrator on `auth`, where every role is in `default`, and on
  `authws` in the default workspace and in a workspace of the test's own;
  and there also by a user who is no administrator and holds the role
  `admin` of that workspace (`asManager`, `target.Manager`). The two
  resources go through their lives in one test, each step with its checks
  for both. What no place decides runs in one (`onePlaceWithRoles`). To the
  manager the server answers a role that is gone with a refusal, so the
  tests whose steps end with "it is gone" leave that place out
  (`asAdministratorOfRoles`), and one test shows what the refusal leaves to
  do. One test shows what a member of a workspace is told, and one what a
  server without the app says. Every role of a test has a random name
  (`s.roleName(t)`) and is deleted after the test, from the default
  workspace too; the examples of the docs have the fixed names
  `ml-platform`, `engineers`, `model-reviewers` and `demand-forecast`, which
  no other acceptance test gives a workspace, a role or a registered model.
- What a database decides about roles runs on the server it is about. That
  PostgreSQL stores the longest name, description and pattern, refuses each
  with one character more when the second client asks for it directly, and
  gives no id twice, is shown on `authws-pg`
  (`TestAccRoleResources_limits`). That SQLite gives the id of a role that
  was deleted to the next one is shown on `authws`
  (`TestAccRoleResource_idGivenAgain`): the id is given again only while
  nobody else created a role in between, and the tests beside it do, so
  that test tries until the role it creates has the id. Its configuration
  has a permission too, and the role that took the id is given one for the
  same type and pattern: the test holds that role to what it was after the
  plan, the apply and the destroy.
- The refusal that a manager gets for a role that is gone is shown for the
  role and for its permission in a plan each
  (`TestAccRoleResources_goneForAManager`): a plan stops at the role and
  does not get to the permission, which is refreshed once the role has
  left the state.
- A search of the requests of the provider for something that was not sent
  first finds something that was: `TestAccRolePermission_refused` starts
  with a permission that every release stores and looks for its request,
  and `TestAccRoleResource_workspaceMissing` ends with a role in a
  workspace the server has, whose create is the one request the search may
  find.
- No lane tells the releases between the two newest tested ones apart. That
  `DENY` and the types of the parts of an object came with MLflow 3.17.0,
  and `skill` with 3.18.0, was seen by hand on those releases and on the
  ones before them, and is in the rows of the capability table; the unit
  tests (`TestReleasedOn`, `TestRolePermissionPlan`) hold the provider to
  the table and restate it, and `TestAccRolePermission_choices` holds the
  table to the servers of the lanes, which can tell neither date from one
  a release earlier or later. The same holds for the release from which a
  holder of a role reads its workspace (`capability.WorkspaceReadWithARole`,
  3.18.0): `TestAccWorkspaceResource_notAnAdministrator` decides from the
  declared release and goes the same way for that date and for one a
  release earlier, and the unit tests hold the sentences to it
  (`TestWorkspaceRead`, `TestCompatibilityGuideMatchesTheTable`).
- A permission is proven by what it does: a user who holds the role does
  what the permission lets and is refused what it does not
  (`TestAccRolePermission_works`), in a workspace of the test's own, where a
  user without a role can do nothing. A change of a permission is in force
  at once on every test server.
- The types and the permissions of a role permission have their lists in
  `TestAccRolePermission_choices`, which holds them to the docs and to what
  the server of the lane lists in its own refusal. What the plan refuses
  for the release of a lane is decided from the declared release and the
  capability table (`site.since`), and a lane whose release has a value
  shows that the server stores it (`TestAccRolePermission_refused`).
- What a warning of a plan or of a destroy says is read off the output of
  the CLI (`TestAccRoleResources_destroyed`, `TestAccUserResource_withTheCLI`):
  the steps of the framework show no diagnostics of a step that succeeded.
  Both tests have an assignment that the configuration manages beside what
  was given behind Terraform's back, so that the plan names more than the
  destroy does.
- An assignment and a permission of a single user go through their lives in
  one test, for the same user, in the places of a role (`withRoles`): each
  step has its checks for both (`s.assignmentIs`, `s.grantIs`), which ask
  the server both ways, by the name of the user and by the holders of the
  role. Their user is made behind Terraform's back (`s.madeUser`) and named
  by its name, because only an administrator manages a user as a resource
  and the tests also run as the manager of a workspace. In that place the
  one step it cannot take, the import of an assignment, is a step that
  expects the refusal. What ends
  with "it is gone" runs as the manager too (`TestAccUserAccess_drift`): an
  assignment and a permission whose user is gone both read as gone there,
  each through its second question. An assignment whose role is gone is
  refused to the manager as the role and its permission are, in the test
  that shows that for them (`TestAccRoleResources_goneForAManager`).
- A move to another role is a step of the two tests of a life, in every
  place of a role, the one of the manager included: the step of
  `TestAccUserAccess_basic` that changes the permission of the user also
  gives the assignment the `id` of a second role of the configuration, and
  the step of `TestAccRoleResources_basic` that changes the role and its
  permissions also moves one permission to a second role, where it lets
  something else. Each step is held to three things. The plan is an update.
  The server says both ways what became of both roles (`s.holdsOnly`, and
  the permissions of the two roles). And the provider sent the request that
  makes the new one before the request that removes the old one, each once,
  which is read off the proxy from the number of requests it had when the
  step began (`givenBeforeTaken`, `addedBeforeRemoved`): what a user who
  holds the role can do in between is not asked for.
- A role that is replaced under a permission and an assignment that take
  its `role_id` is `TestAccRoleResources_replace`, in one place, and so is
  a workspace that is replaced under the assignment of the role `admin`
  that the server made with it and a data source looks up. All three are
  updates whose `role_id` the plan does not know
  (`plancheck.ExpectUnknownValue`), and the provider sends the one request
  that adds and the two that assign, and none that removes or takes away.
  The test holds for a new role under another id and for one under the id
  of the old one, which SQLite gives it unless a test beside it created a
  role in between: nothing in the test depends on which of the two it was.
  Run alone, it is the second, and the test fails without what the
  provider writes down of its deletes.
- Three things about a move are held by the unit tests alone
  (`TestRoleAssignmentMove`, `TestRolePermissionMove`), and were run by
  hand with both CLIs on the newest tested release. A user who manages the
  workspace of the new role and not that of the old one moves a permission:
  nothing is sent after the refused read of the old role. An assignment
  whose user was deleted and created again behind the state, moved by an
  apply with `-refresh=false`: nothing is sent, whether the new account
  holds the old role or nothing. And a role with `create_before_destroy`
  that is replaced under a permission and an assignment. Each needs a
  second user or a state that no step of the framework leaves, and a lane
  would pay for the steps in every place.
- A user who manages two workspaces and loses one is a test of its own
  (`TestAccUserAccess_workspaceLost`), with roles that the test made behind
  Terraform's back, because a role of the configuration would stop the plan
  before it gets to the two. The server then answers with the roles that
  the user of the test holds in the workspace that was kept: both reads
  fail, and both resources are in the state when the workspace is managed
  again. The same test has what only a manager is told about an import,
  and the move of an assignment to a role whose id is written out. Its
  first step also has the create of a permission for a user who was given
  the role of another user's own permissions, with a permission for the
  same model in it: the manager's create takes its grant back, which the
  next step shows by creating the permission.
- A permission that is not the one of the state is put beside it where a
  test can tell: `TestAccUserAccess_taken` gives the role of the user a
  permission for the same model, and on the server with workspaces grants
  the user one for a model of that name in the default workspace, before
  the model is created, so that the server lists both in front of the
  permission the test is about.
- Two errors with the same sentence are asked for twice
  (`inAnyOrder(gone, gone)` in `TestAccUserAccess_drift`): a pattern that
  one of them satisfies says nothing of the other.
- What an assignment and a permission of a single user give is proven by
  what the user does (`TestAccUserAccess_works`), on the server with
  workspaces, where a user without either is refused: an experiment that
  only a holder of the role creates, a model of somebody else that only the
  permission lets it read, and both refused again after the destroy. The
  experiment that the user created there stays its own, with the `MANAGE`
  the server gave it, so the check after the destroy looks for what the
  configuration gave and not for a user that holds nothing.
- What PostgreSQL alone decides about the two is shown on `authws-pg`: the
  longest pattern of a permission of a single user, in the test of the
  limits of a role, and a user that was created again under another id
  (`TestAccRoleAssignment_anotherAccount`), with the CLI, whose output has
  the warnings: of the read of each, and of a destroy without a refresh,
  after which the new account holds what it was given.
- The role that SQLite gives its id again is one with a holder
  (`TestAccRoleResource_idGivenAgain`): the user of the configuration is
  given the role that took the id, behind Terraform's back, and that
  assignment is neither read as the one of the state nor taken away, also
  by a destroy without a refresh (`-refresh=false`), which is the one way
  to get a Delete to a state that a read would have emptied.
- What a write does with a state that a read would have corrected is shown
  with the CLI and `-refresh=false`: the steps of the framework refresh
  before every plan. A user that is another account than the one of the
  state is planned to be destroyed and destroyed that way on `auth`
  (`TestAccUserResource_withoutARefresh`): the plan says nothing of what the
  new account holds, where the same plan named the role of the account of
  the state, and the destroy deletes nothing. A permission that was removed
  and added again is updated that way, for a role on `auth`
  (`TestAccRoleResources_destroyed`) and for a single user on `authws-pg`
  (`TestAccRoleAssignment_anotherAccount`): the update is refused, and the
  server holds what it held.
- SQLite gives the id of its newest user, role and permission to the next
  one. A test on SQLite that needs another id for what it creates again
  creates something of the same kind in between and leaves it there, and
  fails when the id is the same all the same.
- A user is given the role of another user's own permissions by the second
  client alone (`TestAccUserAccess_taken`), for the import that refuses what
  the user then holds and for the create of a permission of its own beside
  it, and the role is taken away again in the step after those: the check
  after the destroy expects a user that holds nothing. The step of the
  create fails when the server does not list the role of the other user in
  front of the user's own, because it would show nothing then. The
  permission of that user has a block of its own, `other`, which stays in
  the configuration to the end of the test. Its check holds the state to
  the role that is named after the id of the user, as `grantIs` does for
  every permission of a single user.
- A step that is about a server without workspaces has `SkipFunc:
  s.hasWorkspaces`, in a test that runs in every place: the framework leaves
  such a step out and skips no test, which a full run would fail on. The
  import with `default` in front is such a step, with `ImportStateVerify`,
  after the import by the id alone that is verified against the same state
  (`TestAccExperimentResource_basic`, `TestAccRoleResources_basic`).
- **No test changes the administrator of a test server**, neither its
  password nor its flag: every other test of the lane logs in as that user.
  What the provider refuses for its own user is shown with a second
  administrator that the test creates and logs in as
  (`TestAccUserResource_ownUser`).
- A password is proven by what it does: a client of its own logs in with it
  and asks the server who it is (`s.logsIn`). That the password from before
  is refused is checked where the server checks every login, and nowhere
  else (`s.refuses`): `auth` and `authws` keep a checked password for a
  minute. That no request named a password is read off the proxy
  (`passwordsSent`).
- A workspace with a relative path for its artifact root is made by the
  second client, on the lanes whose release stores one, decided from the
  declared release (`capability.WorkspaceRootChecked`). On the other lanes
  the same request has to be refused in the sentence of the server, and the
  workspace of the test has an absolute path
  (`TestAccWorkspaceResource_nameConflict`). No lane has a workspace that an
  older release stored with such a root and a newer one serves: the provider
  sends nothing about a root that does not change, on any release.
- No database limits what a workspace is given: PostgreSQL stores a
  description of any length, and the server itself holds the artifact root
  to 2048 characters, a setting of its own. `TestAccWorkspaceResource_limits`
  shows both on `authws-pg`, where a limit of a column would show.
- What a workspace keeps and the provider does not manage is put there by
  the second client: an evaluation dataset on every lane, an MCP server and a
  skill on the lanes whose release has them, decided from the declared
  release and the capability table
  (`TestAccWorkspaceResource_besideWhatADestroyLeft`). That test also asks the
  server of the lane which of the two it has a route for, and fails when the
  capability table says otherwise. A guardrail needs a
  scorer, and no acceptance test makes one: its list is replayed by the unit
  tests, and asked of every lane by each destroy that looks into a workspace.
- A destroy of a workspace can move a deleted experiment to the default
  workspace. Nothing but `mlflow gc` removes it from there, so the one test
  that has experiments moved (`TestAccDocs_workspaces`) removes them with
  `s.removeForGood` and is a test function that runs beside no other; every
  other test of a workspace with an experiment in it gives the workspace
  `delete_mode = "CASCADE"`, or keeps the experiment out. A deleted webhook
  that a destroy moved there stays: no command removes one. It has the name
  that the destroy gave it, `deleted-<id>`, or the random name of a test that
  deleted it through the second client, and no list shows it.
- **No test has an experiment with a run moved to the default workspace.**
  The test servers serve their artifacts themselves, so the server refuses
  the artifacts of such a run from then on, and once the run is deleted
  `mlflow gc` fails for every experiment of that server: for
  `TestAccExperimentResource_removedForGood`, for `TestAccDocs_workspaces`
  and for every run of the suite after it, until the servers are started
  anew. Nothing removes such a run, so no test can show what follows and
  leave the server as it was: "What MLflow does" has what was seen by hand.
  A test of `SET_DEFAULT` moves what can be deleted where it went, and
  `acctest.RemoveForGood` names this cause when it meets it.
- `hack/server.sh gc` tells `mlflow gc` the workspace on a server with
  workspaces, the default one: without the option the command refuses to
  start while an experiment is in another workspace, which a test that was
  cut short leaves behind.
- A workspace of a test is removed with `acctest.RemoveWorkspace`, which
  reads the workspace when the answer to the delete leaves open whether it
  was applied: the client sends that delete once.
- No lane has a server with workspaces and without the auth app, which
  `mlflow server --enable-workspaces` alone gives: a fifth server would cost
  its memory and its time on every lane. There nobody is an administrator,
  and the row `capability.WorkspaceWrites` asks for none. The unit tests of
  the plan and of the destroy of a workspace have such a server
  (`TestWorkspacePlan`, `TestWorkspaceDelete`), and the create and the
  update run against one without the app as well.
- **A check of what a test left behind belongs in a step that applies.**
  The framework runs `CheckDestroy` only for a test that came to have a
  state. In a test whose steps all end with an error it is never asked, and
  a check there cannot fail: such a test ends with a step that applies the
  provider block alone and has the check
  (`TestAccUserAccess_notAManager`, `TestAccRoleResources_notAManager`).
  That was found by leaving a permission behind on purpose, which the test
  then did not notice.
- A step that only plans (`PlanOnly`) is planned without a refresh: it says
  what the plan says, also where the read of the resource would be refused.
- An error about a name that is taken is matched with
  `acctest.ErrorPatternWithoutDatabase` where the provider says in its own
  words who holds the name: the whole output of the step has to be free of
  the statement of a database and of the words in front of it.
- A user who is not an administrator on the server with workspaces is a
  place of its own (`asMember` in `places_test.go`, with
  `target.Member(t, workspace)`): the server refuses such a user to read
  what is gone or belongs to somebody else, so the steps that end with "it
  is gone" elsewhere end with a refusal there. A test whose steps go the
  same way for a member runs there too (`everywhereAndAsMember`); what a
  refusal leaves to do has tests of its own.
- A resource that can no longer be read leaves the state of a test through
  `acctest.StateRm`, which runs the `state rm` command of the CLI in the
  working directory of the test. The framework has no step for it, and a
  `removed` block is none: Terraform forgets the resource without reading
  it, OpenTofu reads it first.
- What a test creates behind Terraform's back for the provider to manage
  belongs to the user the provider is (`site.asOwner`): a user who is not an
  administrator may not change what the administrator created.
- The servers with the auth app are what a run waits for: each has one
  worker, which the tests keep busy. A step more in a test that runs in
  every place is paid four times there. Put a second case into a test that
  is already there, and leave out the step that proves nothing new.
- Every resource owes nine proofs: create, an empty plan after apply and
  after a refresh, import with `ImportStateVerify` and an import that plans
  nothing, update in place, replacement, drift that is undone, an object
  deleted behind Terraform's back, destroy as seen on the server, and
  destroy followed by create under the same name.
  `internal/acctest/proofs.go` names the test of each.
- A data source owes five: it finds its object, with every attribute
  compared with the server through the second client; an object that is not
  there is an error; what the server refuses is an error that says who is
  shown what; an object with nothing optional has nulls, and an empty list
  where the page says so; and the plan after the apply is empty, which the
  steps of the framework hold for every configuration. No table names
  their tests.
- The data sources of access management run where the server shows their
  objects, decided from who may read. `mlflow_role`: as the administrator
  wherever a role is managed (`withRoles`), and on `authws` as the manager
  and as a member of a workspace. `mlflow_user`: as the administrator on
  the three servers with the app (`withUsers`), and as a user who is none
  and reads itself, on `auth` and as a member and a manager on `authws`.
  `mlflow_workspace` and `mlflow_workspaces`: as the administrator on the
  two servers with workspaces, and as a member and a manager on `authws`.
  An administrator is listed the workspaces of the tests beside it, so its
  list is held to what it has to contain and to its order; the list of a
  user who is none is held to the workspaces of the test and no other, and
  to what the server lists for that user when it is asked directly. One
  test each shows what a user is told whom the server shows nothing
  (`TestAccRoleDataSource_notShown`, `TestAccUserDataSource_ownUser`,
  `TestAccWorkspaceDataSources_notShown`), and one what a server says that
  has no app or no workspaces (`TestAccAccessDataSources_serverWithout`).
  The first and the last of those three expect the sentence that says that
  the server has the workspace, and on a release that refuses the question
  about a workspace to such a user the error with both readings, decided
  from the declared release (`capability.WorkspaceQuestionRefused`). No lane
  of the matrix has that release, MLflow 3.16.0: the two tests were run
  against it by hand.
  The examples of their pages have the fixed names `pricing`, `noor`,
  `audit-bot`, `claims-triage`, `price-elasticity` and `sandbox`, and the
  guide to access management `demand-planning`, `planners`, `amara`,
  `jonas`, `mei` and `demand-baseline`, which no other acceptance test
  gives a workspace, a role, a user or an experiment.
- **The steps of the framework do not run a configuration whose resources
  have a `for_each`.** When a test is over the framework reads the state in
  the form the oldest CLIs wrote it, which has no such resource, and fails
  the test, whatever its steps checked. Such a configuration runs with the
  CLI itself (`acctest.NewCLI`), as the example of `mlflow_workspaces` and
  the guide to access management do.
- A test of the guide to access management must leave no run in the
  experiment of the guide, and no experiment of its own in the workspace:
  the destroy of the experiment, and then of the workspace, would be
  refused for the data. What a user may do is tried with a tag that is set
  and taken away again.
- A test that needs an experiment removed for good calls
  `target.RemoveForGood(t, id)`, which runs `mlflow gc` in the server's
  container through `hack/server.sh gc`. That also removes every deleted run
  of the server's other experiments, so such a test is a test function of
  its own, and no test that runs beside it may rely on deleted runs. It
  removes their artifacts too, and fails on a run whose artifacts are in a
  store the container cannot reach: a test that leaves a deleted run behind
  keeps its experiment in the location the server chose, never in `s3://`.
- A secret is proven by what it does. `acctest.NewInbox(t)` gives a test an
  address at the receiver of the test servers, `s.delivered` makes the server
  call the webhook now and returns the call, and `SignedWith` checks its
  signature. Every delivery goes to the receiver: one that fails blocks the
  only worker of the server for seven seconds. A webhook of a test listens for
  events that no test causes (`quietEvent`), or the server calls it for what a
  test beside it does. That a secret is in no file is
  looked for in what the framework writes (`acctest.FilesOfTestWith`) and once
  with the provider as a program of its own and `TF_LOG=TRACE`
  (`acctest.NewCLI`), because the framework runs the provider inside the test,
  where that log does not exist. The search also looks into values in base64,
  which is how a state keeps the private data of a resource. A search for
  something that must not be there first shows that it finds something that is.
- What differs between the releases of the lanes is decided from the declared
  release and the capability table, as `clearingAction` does, and never from
  what the server reports: every lane then proves the behaviour of its kind.
- The value of a gateway secret has no delivery to be seen in. What a test
  proves of it is read off two things. The server shows the keys and a mask of
  each value to the second client, and the values of a test are random and long
  enough for their masks to differ (`masked`, `secretIs`). And a proxy between
  the provider and the server writes down every request with its body
  (`target.Sent(t)`, `site.through`): that no update was sent, and that one
  carried no value. Neither shows that the server can call a model with the
  value.
- That the server calls a model with the value of the configuration is seen
  at the receiver (`TestAccGatewaySecretResource_reachesTheModel`). The
  secret names an address of the test's inbox as its `api_base`, the second
  client calls the endpoint through the server (`InvokeGatewayEndpoint`), and
  the receiver, which answers as a provider of models does, shows the one
  call it got. Its credentials are compared there (`CalledWithKey`), as the
  signature of a webhook is, and no value is in what a failure reports. The
  endpoint gets another name with each step, because the server keeps what an
  endpoint is called with for a minute under its name.
- **No test makes a server call a real provider of models.** An endpoint is
  called only when its secret names the receiver, and
  `TestOnlyTheReceiverIsCalledAsAModel` holds every test that calls one to
  that. Every other secret of a test may name what it likes: nothing calls
  its endpoint. That is the text of a test, and a test learns where a call
  went only after the server made it. So such a test names no provider but
  those of `modelProviderHosts`, and every test server resolves the host of
  each of them to itself (`extra_hosts` in `compose.yaml`), where nothing
  listens: a secret that lost its address, or a release that does not read
  it, fails the test and reaches nobody.
- What somebody changed behind Terraform's back is looked for in the state
  the plan is made from (`refreshed`), with the checks of a state
  (`endpointIs`, `budgetIs`) and before the apply. The action of the plan does
  not show it: one update undoes many changes, and an update that one
  attribute asks for sends others along, which repairs what a Read missed.
- The settings of the gateway that are a choice have their lists in
  `TestAccGatewayEndpoints_choices`, which holds them to the docs and to the
  server of the lane, and shows that the server does not take what the
  provider refuses for a tested release.
- The resources of the AI Gateway run in every place, the one of a member
  included, but the budget policy, which an administrator alone can manage:
  its tests run in the places of `asAdministrator`, and one test shows what
  any other user is told. Every endpoint of a test has usage tracking off or
  an experiment of the test, and the tests look for the experiment that the
  server would otherwise leave behind (`noExperimentOfTheServer`).
- A budget policy has no name to find it by. A test gives each of its
  policies an amount of its own (`randomAmount`) and finds them by that
  (`policiesWith`), or by the endpoint they are for.
- A scope that the release of a lane does not have is no reason to skip: a
  full run fails on a skipped test. On such a lane the test shows that the
  plan says so and that nothing was sent (`site.hasScope`).
- What only the CLI decides, such as the order of a destroy and an update, is
  tested with the CLI itself and not with the steps of the framework
  (`TestAccGatewayEndpointResource_withEverything`), on both CLIs.
- A server whose gateway is switched off is in no lane. Its answers were
  recorded from one that was started by hand (`gateway-disabled.json`,
  `server-info-gateway-off.json`), and the unit tests of the client and of the
  resources and data sources of the gateway replay them.
- A server that the apply itself starts is `target.StartedLater(t)`: a
  proxy that answers 502 until the test says that the server is up.
- One test needs the registry of the CLI: `TestAccReleasedState` applies a
  configuration with the last release of the provider and then runs it with
  the provider of the working tree. `acctest.Released(t)` downloads that
  release once for the test, with `providers mirror` of the CLI, from the
  Terraform Registry or, under OpenTofu, from its registry; every place of
  the test installs it from that directory, so a lane makes one download of
  some megabytes. The registry says where the archive is, and that is
  GitHub for both: the download needs the registry of the CLI, `github.com`
  and the host that `github.com` redirects the download of a release to. A
  download that fails fails the test with a sentence that says so; it never
  skips. Nothing else of the suite needs a network beyond the test servers.
- That test sets two variables of the process, the settings file of the CLI
  and `TF_ACC_PROVIDER_NAMESPACE`, under which the framework offers the
  provider of the working tree: a state names its provider by the address of
  the registry, and the framework's own namespace is `hashicorp`. The test
  compares the address in the state of its two steps. So it does not run
  beside other tests, and its places run one after the other.
- What that test rests on, it checks itself. Which provider sent a request is
  read off the request at the proxy, where each names itself and its version
  (`sentByTheRelease`, `readByTheTree`): the step that writes the state is
  the release's, and everything after it the working tree's. The
  configuration is held to the schema that the installed release gives
  (`covers`): every resource and data source of the release, every attribute
  a configuration can set, the members of an object inside an attribute
  included, between the places, and each resource once without everything
  that a configuration may leave out. What a release has and `covers` does
  not read, it names as well: a block inside a schema, and a kind of object
  that is neither a resource nor a data source. And every block of the
  configuration is in the state that is compared (`blocksIn`). The
  comparison of the two states (`unchanged`, `lostOrChanged`) is the one
  check that finds an attribute that was renamed without an upgrader where
  no helper of its resource reads the attribute: the framework reads a state
  without what the schema no longer has, and the plan is empty.
- A resource of the release that a place of that test cannot have is in the
  configuration of the places that can, and in no other. Users, roles, what
  users hold and workspaces need the basic-auth app and a server with
  workspaces, so the place on `plain` applies none of them and the place on
  `authws` all (`released.on`). `covers` is given the configurations of
  every place, and what a lane of the newest tested release applied in its
  places is held to the release on its own: a place that applied the
  configuration of another one would otherwise take all of them out of
  every state without a word.
- A resource that only an import leaves without the attributes a
  configuration may leave out is in that configuration with an `import`
  block: a user without a password, which no plan creates. The test makes
  the user behind Terraform's back, and the release imports it in its
  apply. The steps of the framework take a configuration with an `import`
  block as any other, and both CLIs take the block for a resource that is
  in the state as nothing to do: the working tree plans nothing with the
  same configuration, and destroys the user at the end.
- A data source of that configuration that reads an object of it refers to
  the resource of the object, and names in a `depends_on` what else decides
  its answer: the permissions of a role, and for the list of the workspaces
  the workspaces of the configuration. One that does neither is read while
  the release plans, before anything is created, and is in the state of the
  release with less than the refresh of the working tree finds, or fails the
  plan for an object that is not there yet. Two read what no resource of the
  configuration is: the server, and the secret that the test made. What a
  list has in the order of the server is added in an order that a
  `depends_on` gives, and in the one that the data source does not promise:
  the two permissions of the role, which the CLI would otherwise add side by
  side, in the order of the data source in one run and not in the next. The
  list of the workspaces has every workspace of the server for the
  administrator, so it is held to what it has to contain: a workspace that
  a run left behind is in both states. Nothing else changes the list
  between the two steps, because the tests that run side by side wait for
  this one, and no other package of the tests makes a workspace.
- What the server removes with another object, the provider of the working
  tree has to have removed itself (`removedByTheTree`): a permission goes
  with its role or its user, an assignment with either, and a role with its
  workspace, so after the destroy the server has none of them whatever the
  provider sent. A provider that reads the state of the last release in
  another way may send nothing for one, because it holds each of them to
  what the state says before it removes it. The requests are counted at the
  proxy, against the blocks of the configuration. When the step of the
  release fails, the release is what destroys, and the check says nothing.
- An attribute of the release that not every tested MLflow release takes is
  in the configuration of the lanes whose release takes it, and in no other:
  the target of a budget policy, which the oldest tested release has no
  scope for (`released.scoped`). Which of the two a lane applies is decided
  from its declared release and the capability table (`targeted`), and
  `covers` is given what the lanes of the tested releases apply between
  them, so the configuration is held to all the release takes on every
  lane. The lanes of the oldest release leave the state of such an attribute
  to the others. A lane of the newest tested release leaves nothing to
  another: what it applied in the places is held to the release on its own.
  A lane that applied the wrong variant would otherwise take the attribute
  out of every state without a word.
- A value that the provider writes only for an object it does not create is
  put there by the test: a gateway secret without a value, made behind
  Terraform's back and read by a data source, is the one object whose keys
  are an empty set in a state. And what a data source writes for a setting
  that an object does not have is in a state only when a data source reads
  such an object: one reads the endpoint that leaves out all it may.
- What a test creates behind Terraform's back it puts out of the way again,
  under a name that frees the one it had: the servers of a lane have to
  serve a second run of the suite.

Unit tests of the client replay recorded answers. When the client learns a
new call, record the real answers first (success and each error) and add
them to `internal/client/testdata/` with a line in its README. A call is
tested twice: for what it sends, and against every answer a real server
gives to such a call (`checkRequests` and `checkFailures` in
`experiments_test.go`).

The same tables say which routes the client calls. `routes_test.go` makes
every call of every table once and writes down what leaves the client, with
the functions that were on the stack; the source says which functions build
a request. A function that builds one and was on no stack is a call without
a test, and fails. What was sent is held to the routes of each tested
release, which `hack/mlflow-routes.sh` read off the image of the release:
it builds there the application that `mlflow server` would serve, without
authentication, with the basic-auth app and with workspaces, and lists what
it routes. Nothing is started. The lists say which routes there are, not
what they answer: a route is listed also when a setting of the server
switches it off, and a route that keeps its path may take other parameters.
A route that only newer releases have is not looked for in the list of an
older one when the capability table says so (`areas` gives every path its
row); there is no list of exceptions.

A list starts with the release it was read off, `# MLflow <release>`, as the
MLflow of the image names itself: `hack/mlflow-routes.py` lists for no other
release than the one it was asked for, and the tests hold that line to the
name of the file. No route went away between the tested releases, so the
list of one would otherwise pass for the list of another.

What the tables send is not all that the code could send, and the source is
held to what keeps the difference small (`readSource`). A stack says that a
function ran, not which route it chose: so a literal that takes its method
or its path from a variable the function sets itself is refused, and so is a
path that is set after the literal. A request that does not go through `do`
would be seen by no test: so the names of `net/http` that make or send a
request are refused outside `do.go`, and the HTTP client of the provider is
made in `client.go` alone. Two things stay open. A path that a helper or a
caller of the function chooses in a branch is sent for the values the tables
give it, and for no other. And a request that another package sends for the
provider is not looked for at all: every request of the provider is one of
`internal/client`.

`make upstream-routes` does the same for a release that is not a tested
one: the newest full release of MLflow that has an image, which
`hack/mlflow-upstream.sh` asks the package index and the registry of the
images for, without a token. The workflow `Upstream` runs it every day and
for every pull request, and says in its log which release it looked at. The
script is green only when the one test of the client that reads its list
says what it compared: that release, the number of routes the script wrote,
and no request of the client without a route. A test that passed without
saying so compared something else, or nothing.
When it fails:

- It names a route and the release: MLflow removed or moved what the client
  calls, and the first user of that release gets an error page for it. Find
  where the route went, and begin with "A new MLflow release".
- A failure that names the package index or the registry is not about
  MLflow: the release could not be found. The next run asks again.
- On a pull request it is about MLflow unless the pull request changed the
  client or its tests: the last run on the schedule tells which.

The target pulls the image of that release, which is some gigabytes: remove
it afterwards on a machine with a small disk.

The acceptance tests are not run against that release. A release that is
newer than the newest tested one is a server the provider treats in another
way on purpose: what the tested releases refuse in the plan, such as an
event of a webhook that they do not have, is left to such a server. The
tests of those refusals (`TestAccWebhookResource_refused`,
`TestAccGatewayEndpointResource_refused`) expect the sentence of the plan,
so a lane of such a release fails in them, and in nothing else as long as
MLflow answers as before. A release older than the newest tested one runs
as any lane: `make server-up testacc server-down MLFLOW_VERSION=<release>`.
One of them does not pass: a lane of MLflow 3.16.0 fails in
`TestAccServerDataSource_nonAdmin`, and in nothing else. That release
refuses a user who is not an administrator every question for its version,
so the data source `mlflow_server` has no version for such a user there,
which the test expects of every release.

Unit tests of a resource talk to the provider as Terraform does, without
Terraform (`protocol_test.go`), against a server that answers from a script
of recorded answers and writes down what it was asked. They cover what no
real server can be made to do on demand: a lost answer, a refusal in the
middle of an operation, an id that was given away.

The scripted server writes down every request but the three questions about
what the server is. The first request for the version is one of those, and
every later one is a call of a resource, also without the header of a
workspace: that is the question about the workspace of a provider that names
none (`defaultWorkspaceAsked`), and a test that says "nothing is asked" is
held to it.

## Pages for users

- Both registries show `docs/` and nothing else of the repository. They resolve
  a relative link to another page as GitHub does, and strip the `.md`, also on
  the index page (read in the source of both frontends). A link to a file outside
  of `docs/` leads nowhere there.
- A block in `terraform` is a whole configuration: formatted, and valid once its
  variables are declared. `TestAccDocs_everyConfigurationIsValid` runs each of
  them. A fragment, or one that needs another provider, is a block in `hcl`, and
  was run before it was written down. Three of them a test runs as the page has
  them: the lookup through `terraform_data` of the guide to access management
  (`TestAccDocs_accessManagement`), the lookup of the role `user` on the page of
  `mlflow_role_assignment`, which is applied with the example of that page
  (`TestAccRoleAssignmentResource_example`), and the values of the variables of
  that guide. The `depends_on` on the page of `mlflow_role_permission` is one
  line of a role, which `TestAccRolePermission_modelOrder` writes into the role
  of its own configuration.
- What a resource page says is not repeated in a guide. A guide has the steps that
  go over several pages, and links. What is the same for several resources is in a
  guide alone, and their pages link to it: the rules of the workspaces, and what a
  user without administrator rights can do.
- The description of an attribute has the rule and its one consequence, such as a
  replacement. The reasons are in the text of the page.
- The description of a resource or a data source has no link to a page. The
  generator writes it into the front matter of the page as plain text, and makes
  of a link its text followed by a file name. The text of the page has the links.
- A data source has a template of its own only when its page says more than its
  description and its example: who is shown what, and what orders a lookup.
- The server's own list of something is a `curl` on a page only where no data
  source gives the same: what a user holds, and every role of a workspace. The
  id of one role comes from the data source `mlflow_role`.
- A configuration with a budget policy shows its endpoints with usage tracking and
  an experiment. A page says what the policy does, and the server counts nothing
  for an endpoint without usage tracking.
- A limit of a database is stated for the one it was seen on, which is PostgreSQL.
- A page says nothing about objects that the provider does not manage. A row of
  the capability table for such objects has `NotManaged`, and the compatibility
  guide leaves it out; the first resource takes the mark away. A row that
  several kinds of objects share is labelled with the ones that have a
  resource: the row of the basic-auth app says "Users" until its roles have
  one.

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
   the server. One test of the suite has a server call a model, at the
   receiver. Should the release not read the address of a gateway secret any
   more, that call ends at the server itself (`extra_hosts` in
   `compose.yaml`) and `TestAccGatewaySecretResource_reachesTheModel` fails:
   find out where the release looks for the address before anything else, and
   leave the entry where it is. A release that is newer than the tested ones
   also fails in `TestAccWebhookResource_refused` and
   `TestAccGatewayEndpointResource_refused`, and those failures are expected
   until step 4: the provider leaves to such a server what it refuses in the
   plan for a tested one.
3. Compare its answers with the recorded ones in
   `internal/client/testdata/` for anything the client reads: the three
   questions of `server.go`, the error bodies. Behaviour has changed in patch
   releases before.
4. Add the release to `tested` in `internal/capability/capability.go`, in
   place of the previous newest one unless that one marks a boundary worth
   keeping. The tests of "Kept in step by hand" then name every other place.
5. Record its routes, and remove the list of a release that is no longer
   tested:
   `hack/mlflow-routes.sh <release> > internal/client/testdata/routes-<release>.txt`.
   The unit tests of the client then say which of its calls the release has
   no route for. The daily run of `make upstream-routes` has said the same
   since the day the release came out.
6. Read which tables the release counts when it deletes a workspace:
   `_WORKSPACE_ROOT_MODELS` in `mlflow/store/workspace/sqlalchemy_store.py`
   of its image. A table that is new there is a kind of object that a destroy
   of `mlflow_workspace` does not ask for yet: beside what destroys left it
   would be moved to the default workspace without a word. Give it a list in
   the client, a row of the capability table and its place in `lookInto`. No
   test finds this.
7. `make docs`, and the steps of "After a change".

Dropping the oldest release is the same in reverse: the first entry of
`tested` is the oldest release the provider accepts.

## Changes and releases

- One change, one branch, one pull request. The three workflows have to be
  green: checks (lint, unit tests, generated docs, the archives of a release
  built and installed), acceptance (every tested
  MLflow release, both CLIs at their oldest supported and a current release)
  and vulnerabilities. A fourth, `Upstream`, compares the routes of the newest
  release of MLflow, which is not a tested one, with what the client calls:
  "Tests" says what its failure means.
- **A schema that is released is in the state of every user.** An attribute
  may be added, optional or computed, and a description, a validator that
  refuses what the server refused anyway, or a plan modifier may change. What
  changes how a state of the last release is read needs a state upgrader and
  a new schema version, in the same change: an attribute that is renamed,
  removed or gets another type; another format of an `id`; a computed value
  that is written in another form. Two changes no upgrader covers, and they
  wait for a major version: an import ID that no longer takes the form the
  docs gave, and a default that changes what a configuration without the
  attribute means. `TestAccReleasedState` is how the rule is held: it applies
  a configuration with the last release from the registry, with every
  resource and data source of that release, each once with everything set
  and once with nothing but what is required, and the provider of the working
  tree then has to plan nothing, keep every value of that state, send nothing
  but reads, and destroy what the release created and the user that it
  imported. A change that fails it is not released as it is.
- **A state upgrader says in the test what it does.** To the comparison of
  the two states, an attribute that an upgrader renamed is one that is gone.
  So the change that brings the upgrader adds an entry to `upgraded` in
  `internal/provider/released_state_test.go`: the resource, the attribute as
  the last release wrote it, its name now, the form of its value now, and
  the schema version. The test then expects exactly that: the value under
  its new name, the old name gone, a state of that version. It fails for an
  entry that no upgrader acted on, and for one whose version the last
  release already wrote, which is how the entry goes in the first pull
  request after the release.
- That test follows the last release, and no older one. `LastRelease` in
  `internal/acctest/released.go` names it, and moves in the first pull
  request after a release, together with the new resources in the
  configuration of the test (`internal/provider/released_state_test.go`). A
  pre-release moves nothing, and the release after a full one, a pre-release
  of it too, is not prepared before the pin has moved.
  Once there are schema versions, the states of older releases are the
  business of the unit tests of the upgraders: each upgrader is tested with a
  state as its release wrote it, and the acceptance test proves the newest
  step with a real one.
- The changelog is written with the change, not at release time.
- A release is the pull request that `make release-prepare` writes, and a tag
  that the owner pushes. `RELEASING.md` has the steps, and what only the owner
  can do. Nothing else publishes: no Makefile target and no other workflow.
- A published version cannot be changed or withdrawn. So whatever can be
  wrong is looked for before the draft is made public, which is the last
  command of `hack/publish-release.sh`; a new check goes before it. No step
  changes a release that is public, and no tag is moved.
- **The check of a published release tries again what a registry is late
  with, and nothing else.** `hack/verify-release.sh` waits until the registry
  lists the version and offers its package, and tries again an `init` that
  fails after that, a bounded number of times. It asks a registry as both
  CLIs do, with `Accept-Encoding: gzip`: the Terraform Registry keeps another
  copy of an answer for a request without it, and the two do not change at
  the same moment. Both registries answer through a cache, and a version
  that is on its way is answered in more than one way, so the script matches
  no words of a CLI: `hack/check-install.sh` tells an `init` that failed from
  everything else by its exit status. What it finds after an `init` that
  worked fails at once, because no wait changes it: a version that was
  installed without a checked signature, a provider that does not start,
  another schema. So does an install from the archives of a build
  (`hack/archives.sh try`), where nothing is on its way.
- The version is written by `hack/release.sh` alone: as a heading of the
  changelog, and as the constraint in the README, which is the newest full
  release and its patches, or the newest pre-release while there is no full one.
  Tags are `vX.Y.Z` and `vX.Y.Z-(alpha|beta|rc).N`.
- A full release takes in the sections of its pre-releases, so that its notes
  hold everything since the last full one.
- What is released is what was prepared. `hack/release.sh check` refuses a tree
  in which anything but the changelog and the README changed after the commit
  that wrote the heading of the release: the notes would not name it. The way
  on, as after a release that failed before it was published, is to revert the
  pull request of the release and to prepare again.
- A build of a tag is reproducible, and `release.yml` relies on it: the job
  that publishes builds the archives again and publishes them only when they
  have the checksums of those that were tried. No time, path or host name may
  get into a build. Neither build uses the cache of the workflows, which any run
  on `main` can write.
- A commit can have two tags. goreleaser is told which one it builds
  (`GORELEASER_CURRENT_TAG`), because it takes the highest one when it is left to
  itself. Go does the same with the version of the module it writes into a
  binary, which `-buildvcs=false` switches off: a tag that is added later would
  otherwise change the files.
- What a build calls itself is asked of the provider, with its flag `-version`.
  A search for the version in the file can find that of a dependency.
- goreleaser ignores `--release-notes` when `changelog.disable` is set, and
  without that setting it makes notes from the commits. The notes are
  therefore written by `hack/publish-release.sh`, with the request that makes
  the release public.
- **The notes of a release are its section of the changelog with each
  paragraph on one line** (`joined` in `hack/release.sh`). GitHub shows
  every line break in the body of a release as a break, and the changelog
  is wrapped as every file here is: sent as it is, each entry is a column
  of short lines, as on the page of the release 0.3.0, which nobody can
  change. A line that goes on with a paragraph is put behind the line
  before it, whatever its indentation, and before the links are rewritten.
  What is no text of a paragraph comes through as it is: an item of a list,
  a heading, a fenced block, an indented one, a table, a quote, a line of
  HTML, and a line break that the text asks for. What follows a table, a
  quote or a line of HTML is left alone up to the next empty line, item of
  a list or heading: the entries have no empty line between them, and an
  entry with a table would otherwise leave every entry behind it wrapped. A
  line that looks like the start of one of those forms is taken for it, and
  the worst it gets is the break it had. Two forms are not seen for what
  they are, and no section has had either: a block of HTML that goes on
  behind an empty line, as one of `<pre>` does, has its lines behind that
  one joined, and the head of a table that is written without a bar in
  front, right behind a line of a paragraph, is put behind that line.
  `CHANGELOG.md` is never rewritten for it.
  `TestReleaseNotesHaveEachParagraphOnOneLine` has a section of each form,
  and `TestReleaseNotesOfThisTreeLoseNoWord` holds the notes of every
  section of the changelog to its words, and to one line for each entry
  with the plain text right behind it. It holds a section to no more than
  that, so that a form which is left alone on purpose fails nothing. The
  script runs with the `awk` of the machine, which is another program from
  one system to the next: it keeps to what every one of them has, without a
  count in a pattern.
- The scripts of a release are tested with stand-ins for `git`, `gh`, `gpg`,
  `goreleaser` and the CLIs, and against a local server in the place of a
  registry (`release_test.go` and `publish_test.go` in `test/meta`).
- A file that a test of `test/meta` goes on to run is written by `writeToRun`,
  which lets no process start while the file is open: the tests start
  processes side by side, and a process that was forked at that moment keeps
  the file open for writing, which makes its run end with "Text file busy".
