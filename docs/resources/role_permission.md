---
page_title: "mlflow_role_permission Resource - mlflow"
subcategory: ""
description: |-
  One permission of a role of MLflow's basic-auth app: what the users who hold the role may do with the objects of one type, with all of them or with one. It is in the workspace of its role. A role has one permission at most for a type and a pattern.
---

# mlflow_role_permission (Resource)

One permission of a role of MLflow's basic-auth app: what the users who hold the role may do with the objects of one type, with all of them or with one. It is in the workspace of its role. A role has one permission at most for a type and a pattern.

The role is an [`mlflow_role`](role.md), and `role_id` takes its `id`: with the
reference, Terraform creates the role first and destroys it last.

## Example Usage

```terraform
resource "mlflow_role" "reviewers" {
  name        = "model-reviewers"
  description = "Reviews the models before they go to production."
}

resource "mlflow_registered_model" "forecast" {
  name = "demand-forecast"
}

# One registered model, named by its name. With the reference Terraform takes
# the permission away before it renames or destroys the model, and gives it
# to the new name afterwards.
resource "mlflow_role_permission" "edit_forecast" {
  role_id          = mlflow_role.reviewers.id
  resource_type    = "registered_model"
  resource_pattern = mlflow_registered_model.forecast.name
  permission       = "EDIT"
}

# Every experiment of the workspace the role is in.
resource "mlflow_role_permission" "read_experiments" {
  role_id          = mlflow_role.reviewers.id
  resource_type    = "experiment"
  resource_pattern = "*"
  permission       = "READ"
}
```

This resource has no `workspace` attribute to set. A permission is in the
workspace of its role and is for the objects of that workspace, and
`role_workspace` shows which one that is.

## What a permission says

`resource_type` is the kind of object, `resource_pattern` says which objects of
that kind, and `permission` what the users who hold the role may do with them.

| `permission` | Its holders may |
|---|---|
| `READ` | read the object |
| `USE` | read it and use it |
| `EDIT` | also change it, which for an experiment is what logs a run to it |
| `MANAGE` | also delete it, and say who else may do what with it |
| `DENY` | do none of it, whatever a permission of another role says |

A user who holds several roles may do what the strongest of their permissions
for an object lets, unless one of them is `DENY`.

The type `workspace` is the workspace of the role itself. `USE` lets the holders
into the workspace, where they create experiments and registered models and
manage the ones they created. `MANAGE` lets them manage everything in it, its
roles included. Its pattern is `*`.

The lists of the types and of the permissions grow with the releases of MLflow,
and the schema below says which release has what. The plan refuses a type or a
permission that the release of the server does not have. A server newer than
the tested releases is left to judge for itself, and its own sentence is passed
on.

## What a pattern is

`*` is every object of the type in the workspace of the role. Anything else
names one object, **exactly**: the server compares the pattern with the id or
the name of the object, character by character. A `*` beside other characters
stands for itself, so `fraud-*` is the one model of that name and not every
model whose name starts with `fraud-`.

| `resource_type` | A pattern for one object |
|---|---|
| `experiment` | its id, a number as the server gives it out |
| `registered_model`, `prompt` | its name |
| `gateway_secret`, `gateway_model_definition`, `gateway_endpoint` | its id |
| `scorer` | the id of its experiment, a `/` and its name, such as `12/relevance` |
| `mcp_server` | its name |
| `skill` | its name, or `@organization/name` |

The name of a scorer is written as a URL has it: every character but letters,
digits, `-`, `.`, `_` and `~` as a `%` and two hexadecimal digits in upper case,
so that the scorer `my scorer/v2` of the experiment 12 is `12/my%20scorer%2Fv2`.
The server stores a pattern with the name as it is, and that permission is for
nothing. The error for such a pattern says how to write it.

The provider holds a pattern to the form the newest tested release takes, on
every release. That release stores the id of an experiment as the number it is,
`077` as `77`, which no plan could follow; the older ones store whatever they
are given, and a pattern in another form is a permission for nothing there.

**The server does not check that the object exists.** A permission for an
experiment that nobody created is stored, and gives nothing. Take the pattern
from the resource of the object, as the example does, and the two stay together.

## A registered model that a permission names

From MLflow 3.18.0 on the server refuses to rename a registered model while a
role has a permission whose pattern is exactly the name of the model, and
MLflow 3.18.1 refuses to delete one too: the permission would otherwise come to
apply to the next model of that name. Before, the server renames and deletes
such a model, and leaves the permission with the old name.

A configuration gets through this when the pattern is a reference:

```hcl
resource_pattern = mlflow_registered_model.forecast.name
```

- **A new name for the model** replaces the permission. Terraform and OpenTofu
  remove the permission first, then rename the model, then add the permission
  for the new name.
- **A model that leaves the configuration together with its permission** is
  destroyed after the permission.

Two things break it. With the name written out in the pattern, the CLI knows of
no order, and the rename is refused. And with `create_before_destroy` in the
`lifecycle` block of the permission, the permission for the old name is still
there when the rename arrives. Take that line away in the same change as the
new name: for a resource that is in the configuration, both CLIs read it from
there.

And the reference does not help a permission that gets another role in the
apply that destroys or replaces the model under the same name. `role_id`
[changes in place](#another-role), and an update is not sent before the destroy
of what the permission refers to: the model is deleted while the role from
before may still have the permission, which MLflow 3.18.1 refuses.

An apply with `-replace=mlflow_role_permission.edit_forecast` gets through,
whatever the role from before is. It replaces the permission as well: the
permission is removed first, and added to its new role when the model is there
again.

Where the role from before is an `mlflow_role` that the same apply replaces, as
the role and the model both are for another `name` of their workspace, nothing
orders the destroy of the role and that of the model. The server deletes a role
with its permissions, so the model is deleted where the delete of the role got
to the server first, and refused otherwise. The role is gone after such a
refusal, and applying again completes the change. A `depends_on` in the role
has both CLIs destroy the role before the model, also when it is written in the
change that replaces the two:

```hcl
resource "mlflow_role" "reviewers" {
  name        = "model-reviewers"
  description = "Reviews the models before they go to production."

  depends_on = [mlflow_registered_model.forecast]
}
```

Applying again does not help with two other roles. With
`create_before_destroy` in its `lifecycle` block, the role from before is
destroyed after the update of the permission, which waits for the new model:
without the `depends_on`, the delete of the model is refused in every apply.
And a role that the server made with the workspace, and that a data source
looks up, goes only with the workspace, after the model, and has no resource to
write the line into. There, and where the role from before stays, the delete of
the model is refused until the permission is replaced.

## One permission for a type and a pattern

A role has one permission at most for a type and a pattern, whatever it lets.
When the role has one already, the create fails, and the error gives the
command that imports it: the provider does not take over a permission it did
not create. To let the holders do something else with the same objects, change
`permission`, which is an update in place.

Another `role_id`, which [changes in place](#another-role), fails too where the
new role has such a permission already, with nothing changed. Its error names
the request that removes that permission, after which the next apply adds it.

## Another role

`role_id` changes in place, alone or together with `permission`. The provider
adds the permission to the new role first, with what `permission` says, and
removes it from the role that had it after that, so the holders of the two
roles never hold less in between than before or after: an apply that stops
between the two leaves both roles with the permission. In the new role the
permission has another `id`.

Before anything is sent, the new role is asked for as a create asks for it, and
the role that has the permission is read. Where the provider's user cannot read
that role, as a user who manages the workspace of the new role and not that of
the old one, the update fails with nothing changed: such a user could add the
permission, and could not remove the one that the other role has.

Once the new role has the permission, the state has that one. Where the one
from before cannot be removed after that, the apply fails with an error that
names the role that still has it and the request that removes it,
`DELETE /api/3.0/mlflow/roles/permissions/remove`: the next plan is empty, and
nothing else would say it.

A `role_id` that the plan shows as `(known after apply)` is an update in place
too, with `id` and `role_workspace` left open. That is the plan for a role that
a data source looks up during the apply, as in
[Access management](../guides/access-management.md#the-roles-the-server-made-and-when-they-are-looked-up).
When the id turns out to be the one of the state, nothing is sent for a
permission that lets what the configuration says.

An [`mlflow_role`](role.md) that is replaced, as for another `workspace`, is
destroyed before the new one is created, and the server deletes a role with its
permissions. A permission that takes its `role_id` from that role is then
updated in place: it is added to the new role, and there is nothing left to
remove. The same holds for a role that the server made with an
[`mlflow_workspace`](workspace.md) that is replaced, as for another `name`, and
that a data source looks up in the new one. Both also hold where the new role
has the `id` of the old one, as on a server whose database is SQLite.

With `create_before_destroy` in the `lifecycle` block of the role, the new role
is created first and the old one destroyed last. The update in between is a
move like any other: the permission is added to the new role and removed from
the old one.

None of this holds for a permission that has the number of such a role written
out as its `role_id`. With nothing else to change, it gets no update in the
apply that replaces its role: it stays in the state as it was, and leaves it at
the next plan. With another `permission` in the same apply, nothing orders the
update of the permission and the replacement of the role, and what the apply
ends with depends on which of the two the CLI gets to first. Where the update
comes first, the change is sent to the permission of the old role, which the
server then deletes with that role: the apply of the permission ends without an
error, or with one that says that the permission was changed and could not be
read. Where the role is deleted while the update is on its way, the update
fails with an error of the provider that says to plan again. And where the role
is deleted before the CLI plans the permission once more, as it always is where
the permission has `depends_on = [mlflow_role.<name>]`, both CLIs end the apply
of the permission with `Provider produced inconsistent final plan`, before
anything is sent for it, and call it a bug in the provider: the plan had kept
the `id` and the `role_workspace` of a role that the apply went on to delete,
and the provider cannot plan those for a role that it deleted itself. In each
case the next plan takes the permission out of the state and shows a create.
Take `role_id` from the resource of the role, or from a data source whose
`workspace` refers to the resource of the workspace, and none of this happens.

## When the role is deleted

The server deletes a role with its permissions. A permission whose role is gone
leaves the state at the next plan, and is planned to be created again when its
role is.

A role is known by its `id`, which SQLite gives to the next role when the role
is deleted, so `role_id` can come to name another role. That role may well have
a permission for the same type and pattern: every workspace the server creates
gets roles with a permission for the workspace. The provider tells the two
roles apart by `role_workspace`, the workspace the server named for the role of
this permission, because nothing moves a role to another workspace. Where the
role under `role_id` is in another one, the permission leaves the state with a
warning, and neither an update nor a destroy touches what that role holds. The
same holds where it is a role `__user_<id>__` of the server's own, in whatever
workspace: nobody can rename a role into one, and what it holds is what one
user holds directly. Where it is any other role in the same workspace, nothing
tells the two roles apart:
[`mlflow_role`](role.md#a-role-that-was-deleted-and-created-again-on-the-server)
has what to do then.

## The id of a permission

`id` is a number the server gives a permission. The update and the delete name
it, and nothing else does: `terraform import` takes the role, the type and the
pattern, which is what the server holds unique. So when somebody removes a
permission on the server and adds one for the same type and pattern again, this
resource goes on with that one, under its new `id`: the read before the next
plan finds it, and the plan shows what differs.

An update and a destroy read the role first, and go to the permission the role
has for the type and the pattern then. A destroy removes it under whatever `id`
it has. An update does not, where that `id` is another one than the state has:
its plan was saved, or made with `-refresh=false`, before the permission was
added again, and has the `id` from before in it. The apply fails with an error
that says to plan again with a refresh, and sends nothing: a plan that is made
with `-refresh=false` once more has that `id` once more.

## Who can manage permissions

Whoever can manage the role: an administrator, and a user who holds `MANAGE` on
the workspace of the role. [`mlflow_role`](role.md#who-can-manage-roles) has the
rest, and what a refusal means for a resource that is in the state.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `permission` (String) What the holders of the role may do, in upper case as the server spells it. The tested MLflow releases have `READ`, `USE`, `EDIT`, `MANAGE`, `DENY`; a newer server may have more. Of these, `DENY` needs MLflow 3.17.0 or newer. A `workspace` takes `USE` and `MANAGE` and no other. It changes in place.
- `resource_pattern` (String) Which objects of the type: `*` for every one of them, in the workspace of the role, or the id or the name of one, 1 to 255 characters, which is what a server on PostgreSQL stores. The server compares it exactly: a `*` beside other characters stands for itself. For an `experiment` it is the id as the server gives it out, a number without leading zeros; for a `scorer` the id of its experiment, a `/` and its name, percent-encoded as in a URL where it has other characters than letters, digits, `-`, `.`, `_` and `~`; for a `skill` its name, or `@organization/name`; for a `workspace` it is `*` and nothing else. **A change replaces the permission.**
- `resource_type` (String) Type of the objects the permission is for, in lower case as the server spells it. The tested MLflow releases have `assessment`, `experiment`, `gateway_endpoint`, `gateway_model_definition`, `gateway_secret`, `logged_model`, `mcp_server`, `mcp_server_version`, `prompt`, `prompt_version`, `registered_model`, `registered_model_version`, `review_queue`, `run`, `scorer`, `scorer_version`, `skill`, `trace`, `workspace`; a newer server may have more. Of these, `mcp_server` needs MLflow 3.15.0 or newer; `assessment`, `logged_model`, `mcp_server_version`, `prompt_version`, `registered_model_version`, `review_queue`, `run`, `scorer_version`, `trace` need MLflow 3.17.0 or newer; `skill` needs MLflow 3.18.0 or newer. `workspace` is the workspace of the role itself. **A change replaces the permission.**
- `role_id` (Number) Id of the role the permission belongs to: the `id` of an `mlflow_role`. It changes in place: the permission is added to the new role before it is removed from the role that had it.

### Read-Only

- `id` (Number) Number the server gave the permission. It is not what `terraform import` takes: that is the role, the type and the pattern. In another role the permission has another one.
- `role_workspace` (String) Workspace of the role, as the server names it: the workspace the permission is in. The provider uses it to recognise the role. Nothing moves a role to another workspace, so a role that has the id of `role_id` in another one is a role that got the id after the role of this permission was deleted, and its permissions are neither taken over, changed nor removed. The same holds for a role of the server's own under that id, named `__user_<id>__`, in whatever workspace it is: nobody can rename a role into one, and its permissions are what one user holds directly.

## Import

A permission is imported by the `id` of its role, its type and its pattern,
with a `/` between them. The pattern comes last and is taken whole, a `/` in it
included. Nothing goes in front: a permission is in the workspace of its role.

```shell
# By the id of the role, the type and the pattern, which comes last and is
# taken whole. A permission is in the workspace of its role, so nothing goes
# in front. Put a pattern of * in quotes, so that the shell leaves it alone.
terraform import mlflow_role_permission.edit_forecast 5/registered_model/demand-forecast
```

The data source [`mlflow_role`](../data-sources/role.md) has the `id` and the
`permissions` of one role, by its name. The server lists the roles of a
workspace with their ids and their permissions:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/roles/list?workspace=team-a"
```

A permission of a role `__user_<id>__`, in which the server keeps what a single
user holds directly, is not imported.
