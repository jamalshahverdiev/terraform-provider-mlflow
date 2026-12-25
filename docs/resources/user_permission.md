---
page_title: "mlflow_user_permission Resource - mlflow"
subcategory: ""
description: |-
  One permission that a single user of MLflow's basic-auth app holds directly, and not through a role: what the user may do with the objects of one type in a workspace, with all of them or with one. A user holds one such permission at most for a type and a pattern in a workspace, and whoever creates an object holds one for it from then on.
---

# mlflow_user_permission (Resource)

One permission that a single user of MLflow's basic-auth app holds directly, and not through a role: what the user may do with the objects of one type in a workspace, with all of them or with one. A user holds one such permission at most for a type and a pattern in a workspace, and whoever creates an object holds one for it from then on.

**Whoever creates an object holds `MANAGE` on it already.** The server gives
that permission itself, to the user that created an experiment, a registered
model or an object of the AI Gateway, administrators included. So a permission
for the creator of an object on that object is not created: the create fails
because the user holds one, and the error gives the command that imports it.

A permission for many users belongs in a role: an
[`mlflow_role_permission`](role_permission.md) on an [`mlflow_role`](role.md)
that each of them holds through an
[`mlflow_role_assignment`](role_assignment.md).

## Example Usage

```terraform
resource "mlflow_experiment" "returns" {
  name = "returns-forecast"
}

resource "mlflow_user" "auditor" {
  username = "returns-auditor"

  password_wo         = var.auditor_password
  password_wo_version = 1
}

# One experiment, named by its id, for one user. The permission is in the
# workspace of the experiment: with the references the two stay together, and
# Terraform revokes the permission before it destroys the experiment or the
# user.
resource "mlflow_user_permission" "read_returns" {
  username         = mlflow_user.auditor.username
  workspace        = mlflow_experiment.returns.workspace
  resource_type    = "experiment"
  resource_pattern = mlflow_experiment.returns.id
  permission       = "READ"
}

variable "auditor_password" {
  description = "Password of the user, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}
```

## The workspace of a permission

On a server that runs with workspaces, a permission is in one workspace, and
it has to be the workspace of the objects it is for. **The server does not
check that**: it stores a permission for an experiment in any workspace, and in
another one than that of the experiment it gives the user nothing. Take the
`workspace` from the resource of the object, as the example does, and the two
stay together. Where it is unset, the permission is in the workspace of the
provider configuration. The [guide to workspaces](../guides/workspaces.md) has
the rules that hold for every resource.

A server without workspaces shows `default`, and that is what the reference of
the example evaluates to there.

## What a permission says

`resource_type`, `resource_pattern` and `permission` mean what they mean for a
[permission of a role](role_permission.md#what-a-permission-says), and a
pattern is written [in the same way](role_permission.md#what-a-pattern-is):
`*` for every object of the type in the workspace, or the id or the name of
one, which the server compares exactly. Two things differ.

- **There is no type `workspace`.** The server keeps the permission for a
  workspace in a role and refuses one for a single user, and so does the
  provider, before anything is sent. A user comes into a workspace through a
  role.
- **The server names the pattern `resource_id`** in the request that grants a
  permission, and `resource_pattern` wherever it lists what it stored. This
  resource has the one name for it that
  [`mlflow_role_permission`](role_permission.md) has.

What a user may do with an object is the strongest of what its own permission
and the permissions of its roles let, unless one of them is `DENY`.

**The server does not check that the object exists** when an administrator
grants. Take the pattern from the resource of the object, as the example does.

## One permission for a type and a pattern

A user holds one permission at most for a type and a pattern in a workspace,
whatever it lets. When the user holds one already, the create fails, and the
error gives the command that imports it: the provider does not take over a
permission it did not create. That is so for the `MANAGE` of the creator of an
object as well.

A change of `permission` is an update in place: the user is at no moment
without the permission, and `id` stays what it was. Everything else replaces
the permission, which revokes it first.

A permission that somebody revokes on the server and grants again has another
`id`. The read before the next plan finds it under that one, and the plan shows
what differs. An update whose plan was saved, or made with `-refresh=false`,
before the permission was granted again has the `id` from before in it: the
apply fails with an error that says to plan again with a refresh, and sends
nothing. A plan that is made with `-refresh=false` once more has that `id` once
more.

## A registered model that a permission names

The server moves the permissions that users hold directly for a registered
model along when the model is renamed, and removes them when the model is
deleted. A configuration follows that when the pattern is a reference:

```hcl
resource_pattern = mlflow_registered_model.forecast.name
```

- **A new name for the model** replaces the permission. Terraform and OpenTofu
  revoke the permission first, then rename the model, then grant the
  permission for the new name.
- **A model that leaves the configuration together with its permission** is
  destroyed after the permission.

Two things break it, in the same way: the model is renamed while the
permission for its old name is there, and the server moves that permission to
the new name.

- **With the name written out in the pattern**, the configuration still asks
  for a permission for the old name. The resource reads as gone, and the create
  that the plan shows for the name the configuration is given next fails
  because the user holds a permission for it.
- **With `create_before_destroy` in the `lifecycle` block of the permission**,
  the new permission waits for the new name, so Terraform and OpenTofu rename
  the model first. The create that follows fails because the user holds the
  permission that the server moved, and the state keeps the permission of the
  old name until the next plan finds it gone. Leave the line out of a
  permission whose pattern is the name of a model.

The way on is the same for both: the error gives the command that imports the
permission the server moved, and the plan after the import is empty. After the
second one, run `terraform apply -refresh-only` first, so that the permission
of the old name has left the state when the import takes its place.

A rename to a name that a user already holds a permission for is another
matter, and one that a configuration does not come to by itself: somebody
granted it for a name that no model had yet. From MLflow 3.18.0 on the server
refuses such a rename, and MLflow 3.14.0 and 3.15.2 rename the model and then
answer with an error of their database.

Unlike a [permission of a role](role_permission.md#a-registered-model-that-a-permission-names),
a permission of a single user on the name a model has stands against neither
its rename nor its delete.

The server keeps the permissions for an experiment when the experiment is
deleted, and those for an object that never existed.

## When the user is deleted

The server deletes a user with the permissions it holds directly. A permission
whose user is gone leaves the state at the next plan. A user that is created
again under the same name holds none of them.

**`user_id`** is how the provider tells such a user from the one before. The
server keeps the permissions of a user in roles that it names after the `id`
of the user, and the state has that `id`. Where the user of the name holds a
permission for the same type and pattern in a role that is named after another
`id`, it is another account that somebody granted the same: the resource
leaves the state with a warning, the plan shows a create, and the apply fails
because the user holds a permission. Import that one, or revoke it on the
server. A destroy and a change of `permission` leave it alone. PostgreSQL gives
no `id` twice. SQLite gives the `id` of its newest user to the next one when
that user is deleted, and such an account cannot be told from the one before.

In a configuration that manages the user, Terraform revokes the permission
first. The page of [`mlflow_user`](user.md#what-a-destroy-does) has what its
plan and its destroy say of the permissions that are left.

## The roles the server keeps them in

The server keeps the permissions that a user holds directly in roles of its
own, named `__user_<id>__` after the `id` of the user, one in each workspace
where the user holds such a permission. It makes such a role with the first
permission and leaves it behind, empty, when the last one is revoked. `id` is
the number the permission has in that role.

Those roles are the server's own business. [`mlflow_role`](role.md) and
[`mlflow_role_permission`](role_permission.md) do not import them, and
[`mlflow_role_assignment`](role_assignment.md) gives them to nobody.

**The server itself gives such a role to whoever it is asked to**, through its
API. A user who was given the role of another user holds what that user holds
directly, and none of it is a permission of its own: this resource neither
reads nor imports it as one, and a permission of the user's own for the same
type and pattern can be created beside it. The `id` of the user says which role
is its own, and the server tells the `id` of a user to an administrator alone.

- **An administrator** creates such a permission like any other. The provider
  reads the user before it grants, which is one request more for every create,
  and the state has the permission of the role that is named after the `id` of
  the user.
- **A user who manages the workspace** is shown two roles `__user_<id>__` with
  a permission for the type and the pattern after the grant, and nothing that
  says which of them it granted. The create takes the permission back and fails
  with an error that names the roles. Take the role of the other user away from
  the user on the server, with `DELETE /api/3.0/mlflow/roles/unassign`, or
  apply as an administrator.

## Who can manage permissions

An **administrator** grants every permission, and reads those of every user.

A user who holds **`MANAGE` on the workspace** through a role, such as the role
`admin` that the server makes for each workspace, manages this resource for
the objects of that workspace, within what the server lets such a user grant:

| A permission for | Without workspaces | With workspaces |
|---|---|---|
| one experiment or registered model that exists | every tested release | every tested release |
| one that does not exist | MLflow 3.15.2 or newer | no tested release |
| every object of a type, `*` | MLflow 3.15.2 or newer | MLflow 3.17.0 or newer |
| every prompt or every scorer, `*` | MLflow 3.17.0 or newer | MLflow 3.17.0 or newer |
| one prompt, by its name | no tested release | no tested release |

The server refuses the rest, and the error passes its sentence on.

A permission whose user is gone leaves the state for such a user as it does
for an administrator. The server shows it the permissions of a user who holds
something in its workspace, and refuses everything else with `Permission
denied`, also for a user that does not exist. After that refusal the provider
asks for the roles of the workspace, which the server shows to everybody with
a role there: without a role `__user_<id>__` for the `user_id` of the state,
or without the permission in it, the permission is gone. Only where the
provider's user has no role in the workspace any more does every plan fail
with the refusal, until it is given one or the resource is taken out of the
state with `terraform state rm <address>`.

**A user who no longer manages the workspace is refused nothing by the
server, and is not shown the permission either.** Asked what another user
holds, the server answers with the roles of the workspaces that the asker
manages and leaves out the others without a word, which reads as a user who
holds nothing there. The provider does not take that for a permission that is
gone. It asks for the roles of the workspace, which the server shows to
everybody with a role there: where they have the permission, the resource
reads as it is, and every change of it is refused by the server; where the
server refuses them too, the plan fails with an error that says so. Give the
provider's user `MANAGE` on the workspace again, or take the resource out of
the state.

A user who holds **`MANAGE` on a single object**, such as the creator of an
experiment, can grant and revoke permissions for that object through the API
of the server, and cannot read what another user holds. The provider cannot
manage what it cannot read, so **this resource is not for such a user**: the
create takes the permission back and fails with an error that says so.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `permission` (String) What the user may do, in upper case as the server spells it. The tested MLflow releases have `READ`, `USE`, `EDIT`, `MANAGE`, `DENY`; a newer server may have more. Of these, `DENY` needs MLflow 3.17.0 or newer. It changes in place.
- `resource_pattern` (String) Which objects of the type: `*` for every one of them, in the workspace of the permission, or the id or the name of one, 1 to 255 characters, which is what a server on PostgreSQL stores. The server compares it exactly: a `*` beside other characters stands for itself. For an `experiment` it is the id as the server gives it out, a number without leading zeros; for a `scorer` the id of its experiment, a `/` and its name, percent-encoded as in a URL where it has other characters than letters, digits, `-`, `.`, `_` and `~`; for a `skill` its name, or `@organization/name`. The server calls this value `resource_id` where it is asked to grant a permission, and `resource_pattern` where it lists what it stored. **A change replaces the permission.**
- `resource_type` (String) Type of the objects the permission is for, in lower case as the server spells it. The tested MLflow releases have `assessment`, `experiment`, `gateway_endpoint`, `gateway_model_definition`, `gateway_secret`, `logged_model`, `mcp_server`, `mcp_server_version`, `prompt`, `prompt_version`, `registered_model`, `registered_model_version`, `review_queue`, `run`, `scorer`, `scorer_version`, `skill`, `trace`; a newer server may have more. Of these, `mcp_server` needs MLflow 3.15.0 or newer; `assessment`, `logged_model`, `mcp_server_version`, `prompt_version`, `registered_model_version`, `review_queue`, `run`, `scorer_version`, `trace` need MLflow 3.17.0 or newer; `skill` needs MLflow 3.18.0 or newer. A `workspace` is not among them: the server keeps the permission for a workspace in a role. **A change replaces the permission.**
- `username` (String) Name of the user who holds the permission, 1 to 255 characters: the `username` of an `mlflow_user`. The server compares a name exactly. **A change replaces the permission.**

### Optional

- `workspace` (String) Workspace the permission is in, on a server that runs with workspaces: it has to be the workspace of the objects it is for, because the server takes a permission in any workspace and it gives the user nothing in another one. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the permission.** A server without workspaces shows `default` and takes no other value.

### Read-Only

- `id` (Number) Number the server gave the permission. It is not what `terraform import` takes: that is the user, the type and the pattern.
- `user_id` (Number) Number the server gave the user, which is the `id` of the `mlflow_user`. The server names the role in which it keeps the permission after it, and it is how the provider recognises the account: a user that somebody deleted and created again under the same name is another account, which holds none of the permissions of the one before.

## Import

A permission is imported by the name of its user, its type and its pattern,
with a `/` between them, and on a server with workspaces with the workspace in
front.

```shell
# By the name of the user, the type and the pattern. Put a pattern of * in
# quotes, so that the shell leaves it alone.
terraform import mlflow_user_permission.read_returns returns-auditor/experiment/12

# On a server that runs with workspaces, with the workspace in front. An ID of
# more than three parts always starts with a workspace, so a pattern with a
# slash in it is written this way on every server.
terraform import mlflow_user_permission.read_returns team-a/returns-auditor/experiment/12
```

**The number of parts says whether a workspace is in front.** An ID of three
parts is a permission in the workspace of the provider configuration. An ID of
more than three parts starts with a workspace, and the pattern, which comes
last, is everything after the type. So a pattern with a `/` in it, as that of
a scorer, is written with its workspace on every server. A server without
workspaces takes `default` in front, the one workspace it reports, and no other
name:

```shell
terraform import mlflow_user_permission.relevance default/alice/scorer/12/relevance
```

In the name of the user a `/` is written `%2F` and a `%` is written `%25`.
Nothing else of an ID is written in another way than it is.

This is how the `MANAGE` that the server gave the creator of an object comes
under Terraform. The server lists what a user holds, each permission with its
workspace and with the role it comes from; those of the role `__user_<id>__`
that is named after the `id` of the user are the ones this resource imports:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/users/permissions/list?username=alice"
```

**A permission in the role of another user is not imported.** The server gives
every role to whoever it is asked to, a role `__user_<id>__` included, and a
user who was given the one of another user holds what that user holds directly.
The import of an administrator reads the user for its `id` and takes the
permission of the role that is named after it. Where the user holds the
permission in the role of another `id` alone, the import fails with an error
that names the role and says whose permission it is: imported for this user, a
change of it would change what the other user holds, and its destroy would
revoke nothing, because the server looks for the permission to revoke in the
role of the user that the request names. The server tells the `id` of a user to
an administrator alone, so the import of a user who manages the workspace goes
by the roles the user holds, and takes the first role `__user_<id>__` of the
workspace that has the permission.

Where the configuration names no `workspace`, the permission belongs to the
workspace of the provider configuration: one that was imported from another
workspace is planned to be replaced. Write its `workspace` into the
configuration.
