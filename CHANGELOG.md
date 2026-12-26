# Changelog

Changes that a user of the provider can see, newest first. Each change adds
its line to "Unreleased"; a release turns that section into its notes.

## Unreleased

## v0.4.0

- Another `role_id` no longer replaces an `mlflow_role_assignment` or an
  `mlflow_role_permission`: it changes in place. A configuration whose plan
  listed a replacement for it with the last release lists an update in place
  now. The user is given the new role, or the new role the permission, before
  the old one is taken away, so nobody holds less in between than before or
  after. Where the old one cannot be taken away after that, the error names
  what is left and the request that removes it. Nothing is changed where the
  role of the state cannot be read, or is there without the user of the state
  among its holders, for which the error says to plan again.
- A `role_id` that the plan shows as `(known after apply)` is an update in
  place too, and sends nothing when the role turns out to be the one it was.
  Before, it replaced the resource: with the role looked up by a data source
  whose `workspace` refers to an `mlflow_workspace`, every change of that
  workspace, its description included, took the role from the user and gave it
  back, and left the user without it when the apply stopped in between. The
  guide to access management prints its configuration with that reference, and
  keeps the `terraform_data` resource in between for a plan that does not list
  the update.
- An `mlflow_role` that is replaced no longer has its `mlflow_role_permission`
  and `mlflow_role_assignment` resources replaced with it. Each of them that
  takes its `role_id` from the role is updated in place: the permission is
  added to the new role, and the user is given it. The same holds for the
  roles that the server makes with an `mlflow_workspace` that is replaced,
  where a data source looks them up. Both also work where the new role gets
  the `id` of the old one, as on a server whose database is SQLite. The plan
  of a role that is replaced says what becomes of its permissions and
  assignments, and no longer says that the new role has another `id`.
- A permission that gets another role, by another `role_id` or because its
  role is replaced, is no longer removed before a registered model that it
  names. From MLflow 3.18.1 on, which refuses to delete a model while a role
  holds a permission on exactly its name, an apply that also destroys or
  replaces that model under the same name can therefore be refused at the
  model. An apply with `-replace=mlflow_role_permission.<name>` removes the
  permission first and gets through, whatever the role is. Where the role from
  before is an `mlflow_role` that the apply replaces, as with another name for
  the workspace of both, `depends_on = [mlflow_registered_model.<name>]` in
  that role has the role deleted before the model; without it, and without
  `create_before_destroy` in the role, the refusal depends on which delete
  gets to the server first, and applying again completes the change. A role
  that the server made with the workspace goes only with the workspace, after
  the model: there every apply is refused until the permission is replaced.
  The error of the model names the `-replace` and the `depends_on`, and the
  page of
  [`mlflow_role_permission`](docs/resources/role_permission.md#a-registered-model-that-a-permission-names)
  has each case.
- A permission that has the number of its role written out as `role_id` is not
  made again by the apply that replaces that role: the next plan takes it out
  of the state and shows a create. The page of `mlflow_role_permission` says
  what such an apply does when it also changes `permission`. Take `role_id`
  from the resource of the role, and neither happens.
- An update of `mlflow_role_permission` or `mlflow_user_permission` fails with
  an error that says to plan again with a refresh, and sends nothing, when the
  permission has another `id` on the server than in the state: somebody removed
  it and added it again after the state was read, behind a plan that was saved
  or made without a refresh. Before, the change was sent, and Terraform and
  OpenTofu then reported `Provider produced inconsistent result after apply`,
  because the plan had the `id` from before.
- The import of an `mlflow_user_permission` by an administrator reads the user
  and takes the permission of the role that the server named after the `id` of
  that user. A permission that the user holds only in the role of another
  user's own permissions, which the server gives to whoever it is asked to, is
  refused with an error that names the role and says whose permission it is.
  Before, it was imported with the `user_id` of the other user, and a change of
  it changed what that user holds.
- The create of an `mlflow_user_permission` by an administrator reads the user
  before it grants, which is one more request, and the state is the permission
  of the role that the server named after the `id` of that user. That decides
  something for a user who also holds the role of another user's own
  permissions, with a permission for the same type and pattern in it. Before,
  the state was then the permission of the other user: Terraform and OpenTofu
  reported `Provider produced inconsistent result after apply` where the two
  permissions let something else, and a later change went to what the other
  user holds where they let the same. The server tells the `id` of a user to
  an administrator alone. A provider whose user manages the workspace and is
  no administrator cannot tell the two permissions apart: for such a user its
  create takes the permission back, and fails with an error that names the two
  roles and says what to do.
- An `mlflow_workspace` whose `default_artifact_root` is a relative path, which
  a server before MLflow 3.17.0 stores, can be kept as it is after an import:
  with `ignore_changes` on the attribute, a change of the description sends the
  description alone. Before, the apply refused the root although the plan left
  it as it was.
- On a server without workspaces an import ID takes `default` in front, the one
  workspace such a server reports, wherever an ID takes a workspace in front on
  a server with workspaces, as the attribute `workspace` takes that name there.
  The state is the one of an import without it. Before, only
  `mlflow_user_permission` took it, and every other name in front is still an
  error.
- The plan that deletes an `mlflow_user`, by a destroy or by another
  `username`, reads the user before it says what goes with it, which is one
  more request, and says nothing of what an account holds that somebody created
  again under the name: the destroy deletes nothing of that account.
- The descriptions of `role_workspace` of `mlflow_role_permission` and of
  `mlflow_role_assignment` say that a role of the server's own, `__user_<id>__`,
  under the `role_id` is another role as well, and the page of `mlflow_role`
  says both occasions on which the server makes such a role.

## v0.3.0

- A destroy of `mlflow_webhook` disables the webhook and gives it the name
  `deleted-<id>` before it deletes it. MLflow keeps a deleted webhook for good,
  shows it nowhere, and refuses to move a workspace to the workspace `default`
  while a webhook of the one has the name of a webhook of the other, the deleted
  ones included. Under the name it had, a webhook that was destroyed once stood
  in the way of every later workspace with a webhook of that name. A webhook
  that an older version of the provider destroyed keeps its name on the server.
- The error for a registered model that the server refuses to rename or destroy
  because of a permission also covers a rename to a name that a user holds a
  permission for (MLflow 3.18.0 on), and says when Terraform takes a permission
  of the same configuration out of the way by itself: when its
  `resource_pattern` is a reference to the name of the model.
- The error for a resource that needs an administrator, on a server that does
  not say who the provider's user is, says that instead of naming a user
  without a name.
- The error for an object whose workspace the server no longer has says that
  the next apply can create the object again, besides importing it from where
  it is now.
- Resource `mlflow_workspace`: a workspace of a server that runs with
  workspaces, with its name, description and default artifact root. One
  configuration can now create a workspace and what lives in it, and one
  destroy removes both: see [Workspaces](docs/guides/workspaces.md).
  `delete_mode` says what a destroy does with what the workspace holds:
  `RESTRICT`, the default, refuses and says what is there, `SET_DEFAULT` moves it
  to the workspace `default`, and `CASCADE` deletes it for good. What a destroy
  of `mlflow_experiment` or `mlflow_webhook` leaves on the server does not
  count, although the server counts it: a deleted experiment that holds
  nothing, and a deleted webhook. Such a workspace is destroyed, and they are
  moved to the workspace `default`. What the provider does not manage counts as
  well: prompts, evaluation datasets, guardrails, MCP servers and skills. The
  workspace `default` can be imported and changed and is never deleted. Where
  the basic-auth app runs, only an administrator can create, change or delete a
  workspace. Its roles are `mlflow_role` resources, and its trace archival
  configuration is not managed.
- Resource `mlflow_user`: a user of MLflow's basic-auth app, with its name,
  its password and whether it is an administrator. The password is write-only
  and in no plan and no state, has at least 12 characters on every release of
  MLflow, and is sent when the user is created and when `password_wo_version`
  changes. A user that was imported can be managed without a password and keeps
  the one it has; with a password in the configuration, the first apply after
  the import sets it. The provider neither changes the password of the user it
  logs in as, nor takes its administrator rights away, nor deletes it: each is
  an error of the plan. The server deletes the roles of a user and the
  permissions of its own with it: the plan of a destroy, and of another
  `username`, which replaces the user, says in a warning which those are, and
  the destroy says it once more. Another `username` that a user of the server
  already has is an error of the plan, before the user is deleted. A user is in
  no workspace, and its import ID is its name. Only an administrator can manage
  users.
- Resource `mlflow_role`: a role of MLflow's basic-auth app, with its name, its
  workspace and its description. A new name is an update in place, and the role
  keeps its id, its permissions and the users who hold it; another workspace
  replaces it. The provider asks the server for the workspace before it creates
  a role in it: a release before MLflow 3.18.0 stores a role for a workspace it
  does not have. The server deletes the permissions of a role with it and takes
  it from the users who hold it: the plan of a destroy, and of another
  `workspace`, says in a warning what the role has and how many users hold it,
  and the destroy says it once more. A name that a role of the workspace has is
  an error with the import command of that role. The roles `admin` and `user`
  that the server makes for a workspace can be imported and managed like any
  other; a role `__user_<id>__`, in which the server keeps the permissions of a
  single user, cannot. The import ID is the id of the role, with the workspace
  in front on a server that has workspaces. An administrator can manage every
  role, and a user who holds `MANAGE` on a workspace the roles of that
  workspace. A role whose id the server gave to
  a role of another workspace after it was deleted, as a server on SQLite does,
  leaves the state with a warning, and neither an update nor a destroy touches
  the other role.
- Resource `mlflow_role_permission`: one permission of a role, with the type of
  the objects it is for, the pattern that says which of them, and what it lets.
  The permission changes in place, and everything else replaces it. A pattern
  is `*` or the id or the name of one object, which the server compares
  exactly; the id of an experiment is held to the form the server gives it out
  in, on every release. The plan refuses a type and a permission that the
  release of the server does not have, such as `DENY` before MLflow 3.17.0. A
  second permission for a type and a pattern that the role has already is an
  error with the import command of the first. The import ID is the id of the
  role, the type and the pattern, such as `5/registered_model/fraud-detection`.
  `role_workspace` is the workspace of the role, by which the provider knows the
  role: a permission whose `role_id` the server gave to a role of another
  workspace leaves the state with a warning, and what that role holds is neither
  changed nor removed.
- Resource `mlflow_role_assignment`: the assignment of a role of MLflow's
  basic-auth app to a user, by the name of the user and the id of the role. Both
  replace it, and nothing of it changes in place. It is in the workspace of its
  role and has no `workspace` to set. A user who holds the role already is an
  error with the import command, and a role `__user_<id>__`, in which the server
  keeps the permissions of a single user, is given to nobody. The server deletes
  an assignment with its user, with its role and with the workspace of its role,
  and such an assignment leaves the state. `user_id` and `role_workspace` are
  how the provider tells the user and the role from ones that were created
  after them under the same name or the same id: a user that somebody deleted
  and created again is another account, and its assignment is neither read as
  the one of the state nor taken away by a destroy. The import ID is the id of
  the role and the name of the user, such as `5/alice`. An administrator can
  manage every assignment, and a user who holds `MANAGE` on a workspace those
  of the roles of that workspace; the import needs an administrator. To a user
  who no longer manages the workspace of the role, the server answers as if
  the role had been taken from the user: the plan fails with an error that
  says so, and the assignment stays in the state.
- Resource `mlflow_user_permission`: one permission that a single user holds
  directly, with its workspace, the type of the objects it is for, the pattern
  that says which of them, and what it lets. The permission changes in place,
  without a moment in which the user holds nothing, and everything else
  replaces it. The types, the permissions and the forms of a pattern are those
  of `mlflow_role_permission`, without the type `workspace`, which the server
  keeps for roles: the plan refuses what the release of the server does not
  have. A user who holds a permission for the type and the pattern already is
  an error with the import command, which is how the `MANAGE` that the server
  gives the creator of an object comes under Terraform. The import ID is the
  name of the user, the type and the pattern, such as `alice/experiment/12`,
  with the workspace in front on a server that has workspaces: an ID of more
  than three parts always starts with a workspace, so every ID has one reading.
  An administrator can manage every permission, and a user who holds `MANAGE`
  on a workspace those for the objects of that workspace that exist. A user who
  manages a single object can grant through the API and cannot read what it
  granted: the create takes the permission back and says that the resource is
  not for such a user. `user_id` is the id of the user, which the server has
  in the name of the role it keeps the permission in: a user that somebody
  deleted and created again is another account, and a permission that it was
  granted is neither read as the one of the state, changed nor revoked. To a
  user who no longer manages the workspace, the server leaves out what the
  user holds there: the permission is read off the roles of the workspace
  where the server shows those, and the plan fails with an error where it does
  not; it is never taken for a permission that is gone.
- Data source `mlflow_role`: a role of MLflow's basic-auth app, looked up by its
  workspace and its name, with its `id`, its description and what it lets:
  `permissions`, sorted by type and pattern. It is how a configuration gets the
  `id` of a role it does not manage, such as the roles `admin` and `user` that
  the server makes for every workspace, to give the role to a user with an
  `mlflow_role_assignment`. The server shows the roles of a workspace to an
  administrator and to every user who holds a role there; for everybody else
  the error says whether the server has no such workspace or the provider's
  user holds no role in it. A role `__user_<id>__`, in which the server keeps
  the permissions of a single user, is not looked up.
- Data source `mlflow_user`: a user of MLflow's basic-auth app, looked up by its
  name, with its `id` and whether it is an administrator. It asks for no
  administrator, unlike the resource: every user reads itself with it, and an
  administrator every user.
- Data source `mlflow_workspace`: a workspace, looked up by its name among the
  workspaces the server shows the provider's user, with its description and its
  default artifact root. It works for a member of a workspace on every
  supported release, also on the releases of MLflow from 3.16.0 on and before
  3.18.0, which refuse a holder of a role the read of a single workspace. For
  a workspace that is not shown, the
  error says whether it does not exist or the provider's user has no role in
  it.
- Data source `mlflow_workspaces`: the workspaces the server shows the
  provider's user, sorted by name, each with its description and its default
  artifact root: every workspace for an administrator, and for another user
  those in which it was given a role.
- A guide, [Access management](docs/guides/access-management.md): a team with
  its workspace, its role, its users and what each may do in one configuration,
  when the role that the server made for a workspace is looked up, who can
  apply what, and how the people who are on a server already come under
  Terraform. The guide to importing has an import block for each resource of
  access management, and one that imports a role by its name through the data
  source.

## v0.2.0

- Resource `mlflow_gateway_secret`: the credentials of a provider of models for
  MLflow's AI Gateway, with its name, provider, `auth_config` and workspace. The
  value is write-only and in no plan and no state, and neither is what the server
  shows of it: the state has the names of its keys. An import does not bring the
  value, so the first apply after one sends the value of the configuration. See
  [Secrets](docs/guides/secrets.md).
- Resource `mlflow_gateway_model_definition`: a model of a provider of models and
  the gateway secret it is called with. Name, secret, provider and model name
  change in place. One that an endpoint uses is not destroyed, and the error names
  the endpoints and says in which order Terraform changes the two.
- Resource `mlflow_gateway_endpoint`: what applications call, and the model
  definitions it routes their calls to, each with a linkage type, a weight and a
  place among the fallbacks, and at least one of them primary, with a routing
  strategy, a fallback configuration and tags. Usage tracking is off unless the
  configuration switches it on, and then needs an experiment of the
  configuration: the provider never lets the server make one of its own, which
  no destroy would remove. A destroy says which budget policies it left without
  an endpoint.
- Resource `mlflow_gateway_budget_policy`: what the calls through the gateway may
  cost in a span of time of at most 1000 years, for everything, a workspace, an
  endpoint or a user, and whether the server alerts or refuses when they cost
  more; the server counts only the calls of endpoints with usage tracking. The
  plan says in one sentence when the server is too old for a scope. Only an
  administrator can manage budget policies under MLflow's basic-auth app.
- Data source `mlflow_gateway_endpoint`: an endpoint by its id or its name.
- Data source `mlflow_gateway_model_definition`: a model definition by its id or
  its name, for an endpoint of another configuration.
- Data source `mlflow_gateway_secret`: a gateway secret by its id or its name,
  with the keys of its value and nothing else of it.
- Guide [AI Gateway](docs/guides/ai-gateway.md): one configuration with
  everything, what the server has to be started with, the order of things when
  a model definition leaves an endpoint, and when a change reaches the calls.
- A user of MLflow's basic-auth app who is not an administrator can manage the
  gateway secrets, model definitions and endpoints it created; see
  [Compatibility](docs/guides/compatibility.md).

## v0.1.0

The first release: experiments, registered models, their aliases and webhooks of
an MLflow server that you run yourself, for Terraform and OpenTofu.

- Provider configuration: the address of the server, HTTP Basic credentials for
  MLflow's basic-auth app, a Bearer token or extra headers for a proxy, a
  workspace, a private certificate authority, a client certificate, a timeout and
  a retry limit. Most of it can come from the environment variables of MLflow's
  own client; see [the provider](docs/index.md) and
  [Authentication](docs/guides/authentication.md).
- Resource `mlflow_experiment`: an experiment with its name, tags, artifact
  location and workspace. Destroying one leaves a deleted experiment
  `<name>-deleted-<id>` that can be restored, and frees the name. An experiment
  that holds runs, traces or logged models is not destroyed unless
  `force_destroy` is `true`. See
  [Experiments and soft delete](docs/guides/experiments-and-soft-delete.md).
- Resource `mlflow_registered_model`: a registered model with its name,
  description, tags and workspace. A change of the name keeps the versions. A
  model with a version is not destroyed unless `force_destroy` is `true`, because
  MLflow then removes the versions for good. Prompts, which MLflow keeps in the
  same registry, are left alone.
- Resource `mlflow_registered_model_alias`: an alias such as `champion` and the
  version it points to. Promoting another version is a change of one number.
- Resource `mlflow_webhook`: a URL the server calls for events of the model
  registry. Its secret is in no plan and no state; see
  [Secrets](docs/guides/secrets.md). Where the basic-auth app runs, only an
  administrator can manage webhooks.
- Data source `mlflow_experiment`: an experiment by its name or its id.
- Data source `mlflow_registered_model`: a registered model by its name, with its
  aliases and its highest version.
- Data source `mlflow_server`: the release of the server, what is switched on
  there, and who the provider is to it.
- Every resource can be imported, also with generated configuration. None takes
  over an object that exists: where the name of an experiment, a registered model or
  an alias is taken, the error gives the import command. Names of webhooks are not
  unique, so import one that exists before the first apply. See
  [Importing existing objects](docs/guides/importing.md).
- On a server with workspaces every resource can name its workspace; see
  [Workspaces](docs/guides/workspaces.md).
- Supported: MLflow 3.14.0 and newer, tested with 3.14.0, 3.15.2 and 3.18.1, on
  SQLite and on PostgreSQL; Terraform 1.17.1 and newer, OpenTofu 1.13.9 and
  newer. See [Compatibility](docs/guides/compatibility.md).
- Binaries for Linux (amd64, arm64 and arm), macOS (amd64 and arm64), Windows
  (amd64) and FreeBSD (amd64), with signed checksums.
