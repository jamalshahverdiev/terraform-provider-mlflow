---
page_title: "mlflow_user Resource - mlflow"
subcategory: ""
description: |-
  A user of MLflow's basic-auth app: an account that logs in to the server with a name and a password, and that is an administrator or not. Only an administrator can manage users. The roles a user holds are mlflow_role_assignment resources, and the permissions it holds directly mlflow_user_permission resources.
---

# mlflow_user (Resource)

A user of MLflow's basic-auth app: an account that logs in to the server with a name and a password, and that is an administrator or not. Only an administrator can manage users. The roles a user holds are `mlflow_role_assignment` resources, and the permissions it holds directly `mlflow_user_permission` resources.

A server has users when it was started with `--app-name basic-auth`. On any
other server the plan fails with one sentence that says so. The guide
[Access management](../guides/access-management.md) has users together with
their roles and what they may do, in one configuration. A user that somebody
else manages is looked up with the data source
[`mlflow_user`](../data-sources/user.md).

## Example Usage

```terraform
# An account for the pipeline that trains the models.
resource "mlflow_user" "training" {
  username = "training-pipeline"

  # The password is sent to the server and is kept in no plan and no state. To
  # send another one, change the number together with the password.
  password_wo         = var.training_password
  password_wo_version = 1
}

# A second administrator of the server.
resource "mlflow_user" "operations" {
  username = "operations"
  is_admin = true

  password_wo         = var.operations_password
  password_wo_version = 1
}

variable "training_password" {
  description = "Password of the account of the training pipeline, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}

variable "operations_password" {
  description = "Password of the second administrator, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}
```

A user is in no workspace: this resource has no `workspace` attribute, and the
workspace of the provider configuration means nothing to it.

## The password

`password_wo` is a write-only attribute. Terraform passes its value to the
provider and keeps it in no plan and no state, so it can come from an ephemeral
variable or an ephemeral resource. The price is that Terraform cannot compare
it with anything. `password_wo_version` stands for it: a number that you choose,
and that is in the plan and in the state.

- To set another password, change `password_wo` and `password_wo_version`
  together. The change of the number is what sends the password.
- A change of `password_wo` alone does nothing, and no plan shows it.
- A password has at least 12 characters. The provider holds every release of
  MLflow to that, for a new user and for a change: the two older tested
  releases would store any password for a user that exists, an empty one
  included.

**Nothing takes a password away from a user.** When both attributes leave the
configuration of a user that had them, the plan shows `password_wo_version`
going and warns, the apply sends nothing, and the user keeps the password it
has. From then on the resource manages the user without its password, as it
does after an import.

**The server never returns a password.** When somebody changes it on the server,
or a user changes its own, no plan can show that. To be sure of the password,
send it again by changing `password_wo_version`. The guide
[Secrets](../guides/secrets.md) has more on write-only attributes.

## Administrators

`is_admin` is `false` unless the configuration says otherwise. The server makes
every new user one who is no administrator, so the create of an administrator
is two requests. When the second one fails, the user is in the state as what it
is, and the apply ends with an error that says so.

## What a destroy does

The user is deleted, and with it, by the server:

- the roles it was given;
- the permissions it held directly, which the server keeps in roles of its own
  named `__user_<id>__`. A user gets one, without anybody's doing, for what it
  creates, such as an experiment, a registered model or a gateway secret.

The server does that for every user, and nothing brings them back. In a
configuration that manages them, as
[`mlflow_role_assignment`](role_assignment.md) and
[`mlflow_user_permission`](user_permission.md) resources that take their
`username` from this one, Terraform destroys them first, each as a resource of
its own. For what is left, the plan of a destroy says in a warning which roles
and which permissions the user holds at that moment, while it still has them,
and the destroy says in another what the user held when it was deleted. The
plan cannot know what else the configuration destroys, so it names everything
the user holds. A user that holds nothing is destroyed without a warning.

Terraform does not tell a provider that it replaces a resource because the
resource is tainted or was named with `-replace`. The plan of such a
replacement has no warning, and its destroy says what went.

**What the user created stays on the server**: its experiments with their runs,
its registered models, its objects of the AI Gateway. The right of the user to
change them was in the permissions that are gone. An administrator can still
change them, and so can whoever a role lets.

A user that is created again under the same name gets nothing of this back. It
is a new account, with another `id` on a server that keeps its users in
PostgreSQL. One thing does carry over: a
[budget policy](gateway_budget_policy.md) of the AI Gateway for one user names
that user and is not deleted with it, so it is still there when a user of the
name is created again.

## Another name

The server has no way to rename a user, so a change of `username` replaces it:
Terraform deletes the user and then creates one of the new name. All of the
above holds for it. The plan says in a warning what the user holds, and the user
of the new name gets none of it.

Because the delete comes first, the plan asks the server whether the new name
is free, and fails when a user has it: the user would be gone, and the create
after it would be refused. A name that somebody takes between the plan and the
apply still ends that way. The user is then created by the next apply under a
name that is free, without its roles and permissions.

## The user the provider logs in as

The provider does three things to no user that is its own, whatever the
configuration says. Each is an error of the plan, before anything is sent:

- **A new password.** The server asks a user for its current password before it
  changes it, and the provider would go on, in the middle of the apply, with a
  password that is no longer right.
- **The end of its administrator rights.** The server takes them from every
  user that an administrator names, the last administrator included, and nobody
  could undo it with the rights that are left.
- **Its destroy**, and so another `username` for it. The server lets no user
  delete its own account.

That user can still be imported and kept in a configuration, as the
administrator it is and without a password:

```terraform
import {
  to = mlflow_user.terraform
  id = "terraform"
}

resource "mlflow_user" "terraform" {
  username = "terraform"
  is_admin = true
}
```

To stop managing it, take the resource out of the state with
`terraform state rm <address>`, or with a `removed` block whose lifecycle says
`destroy = false`.

## A user that was deleted and created again on the server

A user has a name and a number, its `id`, and no time of creation. When
somebody deletes a user that Terraform manages and creates one of the same name,
that is another account: its password was never sent by this resource, and it
has none of the roles of the one before.

Where the new account has another `id`, the provider sees it: the resource
leaves the state with a warning, the plan shows a create, and the apply fails
because the name is taken. Import the account, or delete it on the server.

An update and a destroy read the user first as well, because their requests
name it by its name: with a plan that was saved, or made without a refresh, or
when the account changed after the plan, an update of another account is an
error that says to plan again, and sends neither the administrator rights nor
the password; a destroy deletes nothing, says so in a warning, and the resource
leaves the state.

The plan of a destroy, and of another `username`, reads the user first too,
before it asks what the user holds: what another account holds is not what the
plan deletes, and the plan says nothing of it.

PostgreSQL gives no `id` twice. SQLite gives the `id` of its newest user to the
next one when that user is deleted, and such an account cannot be told from the
one before: the plan stays empty, and the state goes on naming a
`password_wo_version` for a password that this account was never sent. To be
sure of the password of a user on such a server, send it again by changing
`password_wo_version`.

## What is not managed

- **The name.** The server has no way to rename a user: see "Another name".

The roles a user holds and the permissions it holds directly are resources of
their own: an [`mlflow_role_assignment`](role_assignment.md) for each role,
and an [`mlflow_user_permission`](user_permission.md) for each permission. This
resource neither reads nor changes them.

## Administrator rights

Under MLflow's basic-auth app only an administrator changes or deletes a user,
or reads another user than itself. The provider says so in the plan, before
anything is sent, also to a user with a role in a workspace: the server lets
whoever may manage a workspace create users, and neither read nor delete
them.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `username` (String) Name the user logs in with, 1 to 255 characters. It is what identifies the user and what `terraform import` takes. The server takes every character but the NUL character, and compares the name exactly, the case of the letters and white space included; a user whose name has a `:` cannot log in, because HTTP Basic authentication ends the name there. The server has no way to rename a user: **a change of this attribute replaces the user**, which deletes it first, and the new one has none of the roles and permissions of the old one.

### Optional

> **NOTE**: [Write-only arguments](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments) are supported in Terraform 1.11 and later.

- `is_admin` (Boolean) Whether the user is an administrator of the server, who may do everything there. Defaults to `false`: for an administrator that was imported, set it to `true`, or the next apply takes the rights away.
- `password_wo` (String, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral#write-only-arguments)) Password of the user, at least 12 characters. It is write-only: it is sent to the server and is in no plan and no state. Needs `password_wo_version`, and is sent only when the user is created or that attribute changes. A new user needs a password; a user that was imported can be managed without one, and keeps the password it has.
- `password_wo_version` (Number) A number of your own that stands for the value of `password_wo`. Terraform cannot see that a write-only value changed, so change this number together with the password: any other number sends the password again. Needs `password_wo`. Removing both from the configuration sends nothing: nothing takes a password away from a user, and the user keeps the one it has.

### Read-Only

- `id` (Number) Number the server gave the user. It is not what identifies the user: that is `username`. The server names other objects after it, such as the roles `__user_<id>__` in which it keeps the permissions that the user holds directly.

## Import

A user is imported by its name, and all of the id is the name: a name may hold
any character, a slash included, and a user is in no workspace, so nothing goes
in front of it.

```shell
# By the name of the user. A user is in no workspace, so the name stands
# alone, and all of it is the name, a slash included.
terraform import mlflow_user.alice alice
```

**What an import does to the password depends on the configuration.**

- Without `password_wo` and `password_wo_version`, the user keeps the password
  it has, and no request of the provider ever names it. This is how to bring
  the people who are already on the server under Terraform, and manage whether
  they are administrators.
- With both, the first apply after the import **sets the password of the
  configuration**, which replaces the one the account had: the state of an
  import has no number for the password, so the one of the configuration is
  planned as a change. The plan shows `password_wo_version` being added.

`is_admin` is read from the server. For an administrator, write
`is_admin = true` into the configuration before the first apply: without the
attribute, the plan takes the rights away.
