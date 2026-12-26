---
page_title: "mlflow_role_assignment Resource - mlflow"
subcategory: ""
description: |-
  The assignment of a role of MLflow's basic-auth app to a user: the user may do what the permissions of the role let, from its next request on. It is in the workspace of its role. An administrator gives and takes every role, and a user who may manage a workspace the roles of that workspace.
---

# mlflow_role_assignment (Resource)

The assignment of a role of MLflow's basic-auth app to a user: the user may do what the permissions of the role let, from its next request on. It is in the workspace of its role. An administrator gives and takes every role, and a user who may manage a workspace the roles of that workspace.

The role is an [`mlflow_role`](role.md), and `role_id` takes its `id`. The user
is an [`mlflow_user`](user.md), and `username` takes its `username`. With the
two references Terraform creates the role and the user first, and takes the
role from the user before it destroys either.

## Example Usage

```terraform
resource "mlflow_workspace" "forecasting" {
  name = "forecasting"
}

# A role of that workspace, and what it lets: come into the workspace, and
# create experiments and registered models there.
resource "mlflow_role" "analysts" {
  name      = "analysts"
  workspace = mlflow_workspace.forecasting.name
}

resource "mlflow_role_permission" "use_workspace" {
  role_id          = mlflow_role.analysts.id
  resource_type    = "workspace"
  resource_pattern = "*"
  permission       = "USE"
}

resource "mlflow_user" "ines" {
  username = "ines"

  password_wo         = var.ines_password
  password_wo_version = 1
}

# The user holds the role. With the two references Terraform creates the user
# and the role first, and takes the role from the user before it destroys
# either.
resource "mlflow_role_assignment" "ines_analyst" {
  username = mlflow_user.ines.username
  role_id  = mlflow_role.analysts.id
}

variable "ines_password" {
  description = "Password of the user, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}
```

This resource has no `workspace` attribute to set. An assignment is in the
workspace of its role, and `role_workspace` shows which one that is. A user can
hold roles in several workspaces, each with an assignment of its own.

## What an assignment does

The user may do what the [permissions](role_permission.md) of the role let, in
the workspace of the role, from its next request on. Taking the role away ends
that with the next request too.

On a server with workspaces a user can do nothing in a workspace without a role
there. For every workspace that the server is asked to create it makes two
roles: `user`, whose holders come into the workspace and create experiments
and registered models there, and `admin`, whose holders manage the workspace.
They are roles like any other, and an assignment gives them by their `id`,
which the data source [`mlflow_role`](../data-sources/role.md) finds by the name
of the role:

```hcl
data "mlflow_role" "member" {
  name      = "user"
  workspace = mlflow_workspace.forecasting.name
}

resource "mlflow_role_assignment" "ines_member" {
  username = mlflow_user.ines.username
  role_id  = data.mlflow_role.member.id
}
```

The reference to the workspace orders the lookup after it: the role is looked
up once the workspace of the example above is there.
[Access management](../guides/access-management.md#the-roles-the-server-made-and-when-they-are-looked-up)
has what a later change of that workspace shows in a plan.

A role named `__user_<id>__` is one of the server's own, in which it keeps the
permissions that a single user holds directly. The server would give such a role
to another user, and the provider does not: the create and the import fail with
a sentence that says so.

Another `username` replaces the assignment, and another `role_id`
[changes it in place](#another-role).

## Another role

`role_id` changes in place. The provider gives the user the new role first and
takes the role it held away after that, so the user never holds less in between
than before or after: an apply that stops between the two leaves it with both
roles. Before anything is sent, the new role is asked for as a create asks for
it, and the role of the state as a destroy does.

What is asked of the role of the state also tells the account. Where that role
is there and has no holder with `user_id`, somebody took the role from the user
since the state was read, or deleted the user and created it again under the
same name, and nothing tells which. The update gives nobody a role then: it
fails with nothing changed, and says to plan again. The read before that plan
takes the assignment out of the state, and the plan shows a create for the role
of the configuration. A plan that was made with a refresh comes to this only
when that happened after the plan was made.

Once the user holds the new role, the state has the new assignment. Where the
role from before cannot be taken away after that, the apply fails with an error
that names the role the user still holds and the request that takes it away,
`DELETE /api/3.0/mlflow/roles/unassign`: the next plan is empty, and nothing
else would say it.

A `role_id` that the plan shows as `(known after apply)` is an update in place
too, with `role_workspace` and `user_id` left open. That is the plan for a role
that a data source looks up during the apply, which
[Access management](../guides/access-management.md#the-roles-the-server-made-and-when-they-are-looked-up)
has an example of. When the id turns out to be the one of the state, nothing is
sent for the assignment.

An [`mlflow_role`](role.md) that is replaced, as for another `workspace`, is
destroyed before the new one is created, and the server deletes a role with its
assignments. An assignment that takes its `role_id` from that role is then
updated in place: the user is given the new role, and there is nothing left to
take away. The same holds for a role that the server made with an
[`mlflow_workspace`](workspace.md) that is replaced, as for another `name`, and
that a data source looks up in the new one. Both also hold where the new role
has the `id` of the old one, as on a server whose database is SQLite.

With `create_before_destroy` in the `lifecycle` block of the role, the new role
is created first and the old one destroyed last. The update in between is a
move like any other: the user is given the new role, and the old one is taken
from it.

## The user holds the role already

A user holds a role once. When the user of the configuration holds the role
already, the create fails, and the error gives the command that imports the
assignment: the provider does not take over an assignment it did not create.

An update to a role that the user holds already fails too, with nothing
changed. Its error names the request that takes the role from the user, after
which the next apply gives it.

## When the user or the role is deleted

The server deletes an assignment with its user, with its role, and with the
workspace of its role. An assignment that is gone leaves the state at the next
plan, and is planned to be created again when its user and its role are.

In a configuration that manages the role or the user, Terraform destroys the
assignment first. The pages of [`mlflow_role`](role.md#what-a-destroy-does) and
of [`mlflow_user`](user.md#what-a-destroy-does) have what their plans and
destroys say of the assignments that are left.

## A user or a role that was created again

A user and a role each have a number, their `id`, and neither has a time of
creation. The state keeps two things to tell them from a user and a role that
somebody created after deleting the ones of this assignment.

- **`user_id`** is the `id` of the user. A user that is created again under
  the same name is another account, which holds none of the roles of the one
  before. Where it has another `id` and somebody gave it the role again, the
  provider sees that the holder of the state is gone: the resource leaves the
  state with a warning, the plan shows a create, and the apply fails because
  the user holds the role. Import the assignment, or take the role away on the
  server. A destroy takes the role from the user of the state and from no
  other account: where the role has no holder with `user_id`, nothing is sent,
  and a warning says so when the user of the name holds the role. An update to
  [another role](#another-role) gives the user of the name nothing then
  either, whether that user holds the role of the state or not: it fails, and
  says to plan again. PostgreSQL gives no `id` twice. SQLite gives the `id` of
  its newest user to the next one when that user is deleted, and such an
  account cannot be told from the one before.
- **`role_workspace`** is the workspace the server named for the role. SQLite
  gives the `id` of its newest role to the next one too, and nothing moves a
  role to another workspace: where the role under `role_id` is in another one,
  the assignment leaves the state with a warning, and a destroy takes that
  role from nobody. The same holds where it is a role `__user_<id>__` of the
  server's own, in whatever workspace: nobody can rename a role into one, and
  a destroy would take from a user the role in which the server keeps what it
  holds directly. Where it is any other role in the same workspace, nothing
  tells the two roles apart:
  [`mlflow_role`](role.md#a-role-that-was-deleted-and-created-again-on-the-server)
  has what to do then.

## Who can manage assignments

Whoever can manage the role: an administrator, and a user who holds `MANAGE` on
the workspace of the role through a role of its own.
[`mlflow_role`](role.md#who-can-manage-roles) has the rest.

Three things are different for a user who is not an administrator.

- **The import needs an administrator.** The provider keeps the `id` of the
  user, and the server tells the `id` of a user to an administrator alone.
- **A role that is gone shows as a refusal.** The server shows such a user who
  holds a role of its workspace, and the roles of a user who holds one there.
  It refuses everything else with `Permission denied`, also for a role that
  does not exist. An assignment whose user is gone, or was taken out of the
  role, leaves the state as it does for an administrator. One whose role was
  deleted does not: every plan fails until the resource is taken out of the
  state with `terraform state rm <address>`.
  [Compatibility](../guides/compatibility.md#without-administrator-rights) has
  the way on.
- **A workspace that the provider's user no longer manages shows as nothing.**
  Asked for the roles of another user, the server answers with those of the
  workspaces that the asker manages and leaves out the others without a word,
  which reads as a user from whom the role was taken. The provider does not
  take that for an assignment that is gone: it asks who holds the role, which
  the server refuses to such a user, and the plan fails with an error that
  says so. Give the provider's user `MANAGE` on the workspace of the role
  again, or take the resource out of the state.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `role_id` (Number) Id of the role the user holds: the `id` of an `mlflow_role`. It changes in place: the user is given the new role before the role it held is taken from it.
- `username` (String) Name of the user who holds the role, 1 to 255 characters: the `username` of an `mlflow_user`. The server compares a name exactly. **A change replaces the assignment.**

### Read-Only

- `role_workspace` (String) Workspace of the role, as the server names it: the workspace the assignment is in. The provider uses it to recognise the role. Nothing moves a role to another workspace, so a role that has the id of `role_id` in another one is a role that got the id after the role of this assignment was deleted, and who holds that role is neither read as this assignment nor changed by it. The same holds for a role of the server's own under that id, named `__user_<id>__`, in whatever workspace it is: nobody can rename a role into one, and it is the role in which the server keeps what one user holds directly.
- `user_id` (Number) Number the server gave the user, which is the `id` of the `mlflow_user`. It is how the server names the holders of a role, and how the provider recognises the account: a user that somebody deleted and created again under the same name is another account, which holds none of the roles of the one before.

## Import

An assignment is imported by the `id` of its role and the name of its user,
with a `/` between them. The name comes last and is taken whole, a `/` in it
included. Nothing goes in front: an assignment is in the workspace of its
role.

```shell
# By the id of the role and the name of the user, which comes last and is
# taken whole, a slash in it included. An assignment is in the workspace of
# its role, so nothing goes in front. The import needs an administrator.
terraform import mlflow_role_assignment.ines_analyst 5/ines
```

The import needs an administrator. The server lists the roles that a user
holds, each with its `id` and its workspace:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/users/roles/list?username=ines"
```

A role `__user_<id>__` in that list is not imported: the permissions in it are
[`mlflow_user_permission`](user_permission.md) resources.
