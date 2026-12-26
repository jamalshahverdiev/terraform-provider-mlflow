---
page_title: "mlflow_role Resource - mlflow"
subcategory: ""
description: |-
  A role of MLflow's basic-auth app: a name in a workspace that permissions are given to and that users hold. An administrator manages every role, and a user who may manage a workspace the roles of that workspace. The permissions of a role are mlflow_role_permission resources, and the users who hold it mlflow_role_assignment resources.
---

# mlflow_role (Resource)

A role of MLflow's basic-auth app: a name in a workspace that permissions are given to and that users hold. An administrator manages every role, and a user who may manage a workspace the roles of that workspace. The permissions of a role are `mlflow_role_permission` resources, and the users who hold it `mlflow_role_assignment` resources.

A server has roles when it was started with `--app-name basic-auth`. On any
other server the plan fails with one sentence that says so. What a role lets
its holders do is in its permissions, each an
[`mlflow_role_permission`](role_permission.md), and a user holds it through an
[`mlflow_role_assignment`](role_assignment.md).

## Example Usage

```terraform
resource "mlflow_workspace" "ml_platform" {
  name = "ml-platform"
}

# A role of that workspace. It takes the name of the workspace from the
# resource, so that the workspace is created first and destroyed last.
resource "mlflow_role" "engineers" {
  name        = "engineers"
  workspace   = mlflow_workspace.ml_platform.name
  description = "Trains and registers the models of the platform team."
}

# What the role lets the users who hold it do. First, come into the workspace
# and create experiments and registered models there.
resource "mlflow_role_permission" "use_workspace" {
  role_id          = mlflow_role.engineers.id
  resource_type    = "workspace"
  resource_pattern = "*"
  permission       = "USE"
}

resource "mlflow_experiment" "baseline" {
  name      = "baseline"
  workspace = mlflow_workspace.ml_platform.name
}

# Change one experiment that somebody else created, named by its id.
resource "mlflow_role_permission" "edit_baseline" {
  role_id          = mlflow_role.engineers.id
  resource_type    = "experiment"
  resource_pattern = mlflow_experiment.baseline.id
  permission       = "EDIT"
}

# And read every registered model of the workspace.
resource "mlflow_role_permission" "read_models" {
  role_id          = mlflow_role.engineers.id
  resource_type    = "registered_model"
  resource_pattern = "*"
  permission       = "READ"
}
```

## The workspace of a role

On a server that runs with workspaces, a role is in one workspace: its
permissions are for the objects of that workspace, and a user can hold roles in
several. `workspace` says which one, and where it is unset the role is in the
workspace of the provider configuration. The
[guide to workspaces](../guides/workspaces.md) has the rules that hold for every
resource.

Nothing moves a role to another workspace, so a change of the workspace replaces
the role, and that is a destroy: see below what goes with it.

The provider asks the server for the workspace before it creates a role in it,
and fails when the server does not have it. A workspace of the same
configuration is there by then, when `workspace` takes its name from the
resource, as in the example.

A server without workspaces keeps every role in `default`, and that is what
`workspace` shows there.

## Another name

A change of `name` renames the role in place. It keeps its `id`, its permissions
and the users who hold it.

A name is unique in its workspace. When a role of the workspace has the name
already, the create or the rename fails, and the error gives the command that
imports that role: the provider does not take over a role it did not create.

## What a destroy does

The role is deleted, and with it, by the server:

- its permissions;
- its assignments: every user who holds the role loses it.

The server refuses nothing here and says nothing. In a configuration that
manages the permissions and the assignments of the role, as
[`mlflow_role_permission`](role_permission.md) and
[`mlflow_role_assignment`](role_assignment.md) resources that take their
`role_id` from this one, Terraform destroys them first, each as a resource of
its own. For what is left, the plan of a destroy says in a warning which
permissions the role has at that moment and how many users hold it, and the
destroy says in another what went with the role. The plan cannot know what
else the configuration destroys, so it names every permission the role has and
counts every user who holds it.

A replacement by another `workspace` is a destroy too. The plan says the same,
and the role that is created in the other workspace has none of it. No other
resource is destroyed for it: every `mlflow_role_permission` and every
`mlflow_role_assignment` that takes its `role_id` from this resource is updated
in place once the new role is there, which adds the permission to the new role
and gives that role to the user. The old role is destroyed before that, and
what it had went with it. With `create_before_destroy` in the `lifecycle` block
of the role it is destroyed after the updates, which have removed the
permission from it and taken it from the user by then.

Permissions and assignments hold no data and can be given again, so there is no
switch that a destroy waits for.

## The roles the server makes itself

**`admin` and `user`.** For every workspace that the server is asked to create
it makes two roles: `admin`, whose one permission is `MANAGE` on the workspace,
and `user`, whose one permission is `USE` on it. The workspace `default` has
none. To the server they are roles like any other, and so they are to this
resource: either can be imported, renamed, described and destroyed, and its
permissions can be managed. A configuration that only gives one of them to a
user needs its `id` and nothing else, which the data source
[`mlflow_role`](../data-sources/role.md) finds by the name of the role.

What counts is the permission, not the name. A user is let into a workspace by
a role with `USE` on it and manages it with `MANAGE`, whatever the role is
called. So a destroy of `user` takes the workspace away from every user who had
nothing but that role, and a destroy of `admin` takes its management away from
those who held it. The server does not make either again, and a workspace
without them works: an administrator of the server needs no role.

**`__user_<id>__`.** In roles of this name the server keeps the permissions
that a single user holds directly, one role for each workspace. It makes such a
role itself, the first time the user creates something in a workspace or is
granted a permission of its own there, and deletes it with the user. This
resource does not manage them: a name that starts with `__user_` is an error,
and so is the import of such a role.

## A role that was deleted and created again on the server

A role is known by its `id`, and has no time of creation. PostgreSQL gives no
`id` twice. SQLite gives the `id` of its newest role to the next one when that
role is deleted, so the `id` in a state can come to belong to another role.

- Where that role is in another workspace, the provider sees it, because
  nothing moves a role: the resource leaves the state with a warning, and the
  plan shows a create. An update and a destroy that find such a role change and
  delete nothing.
- Where it is a role `__user_<id>__` of the server's own, the provider sees it
  too, in whatever workspace it is: nobody can rename a role into one, so it is
  not the role of the state under another name. The server makes such a role
  the first time a user creates something in a workspace or is granted a
  permission of its own there, which makes it the role that most often gets an
  `id` again. The resource leaves the state in the same way, and that role is
  neither renamed nor deleted.
- Where it is any other role in the same workspace, it cannot be told from the
  role of the state under another name. The read warns that the name differs
  and says both readings, and the plan shows the name of the configuration,
  which an apply would give to that role. If the role was replaced and not
  renamed, take the resource out of the state with
  `terraform state rm <address>` first.

## Who can manage roles

Under MLflow's basic-auth app a role and its permissions are managed by an
administrator, and by a user who holds `MANAGE` on the workspace of the role
through a role of its own, such as `admin`. Every other user with a role in a
workspace reads the roles there, so a configuration that leaves its roles as
they are can be planned by such a user. On a server without workspaces the
workspace is `default`.

The server refuses everything else with `Permission denied`, also for a role
that does not exist. So to a user who is not an administrator, a role that
somebody deleted does not show as gone: every plan fails until the resource is
taken out of the state.
[Compatibility](../guides/compatibility.md#without-administrator-rights) has the
details and the way on.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `name` (String) Name of the role, unique in its workspace: 1 to 255 characters, not only white space, without a NUL character, and not starting with `__user_`, which the server keeps for roles of its own. The server compares a name exactly, the case of the letters and white space included. A change renames the role in place: it keeps its id, its permissions and the users who hold it.

### Optional

- `description` (String) Description of the role, 1 to 1024 characters. Leave the attribute out for a role without one: an empty string is an error. Removing it from the configuration empties the description on the server.
- `workspace` (String) Workspace the role is in, on a server that runs with workspaces: its permissions are for the objects of that workspace. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the role**, which deletes it with its permissions and takes it from the users who hold it. A server without workspaces shows `default` and takes no other value.

### Read-Only

- `id` (Number) Number the server gave the role. It is what identifies the role, what `role_id` of an `mlflow_role_permission` and of an `mlflow_role_assignment` takes, and what `terraform import` takes.

## Import

A role is imported by its `id`, on a server with workspaces also with the
workspace in front. With one in front the import fails when the role is in
another workspace, and names both. Without one, `workspace` is read from the
server. A server without workspaces takes `default` in front, the one workspace
it reports, and no other name.

```shell
# By the id of the role, a number. A role cannot be imported by its name.
terraform import mlflow_role.engineers 5

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_role.engineers team-a/5
```

A role cannot be imported by its name: a name may be any text, digits alone
included. The data source [`mlflow_role`](../data-sources/role.md) finds the
`id` of a role by its name, and
[Importing existing objects](../guides/importing.md#roles-and-their-permissions)
has an import block that takes it from there. The server lists the roles of a
workspace with their ids:

```shell
curl --user admin "$MLFLOW_TRACKING_URI/api/3.0/mlflow/roles/list?workspace=team-a"
```

On a server without workspaces the workspace is `default`. The answer has each
role with its permissions, and also the roles `__user_<id>__`, which are not
imported.

A server without workspaces stores whatever workspace a request names for a
role, and uses the roles of `default` alone. A role that somebody stored there
for another workspace gives nothing to anybody, and is not imported.

Where the configuration names no `workspace`, the role belongs to the workspace
of the provider configuration: a role that was imported from another one is
planned to be replaced. Write its `workspace` into the configuration.
