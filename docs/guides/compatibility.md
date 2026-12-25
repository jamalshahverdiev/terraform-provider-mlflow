---
page_title: "Compatibility"
subcategory: ""
description: |-
  The MLflow, Terraform and OpenTofu releases the provider supports, what each group of objects needs, and
  what a user who is not an administrator can manage.
---

# Compatibility

<!-- Generated from the table in internal/capability. Change the table and run "make docs". -->

## MLflow

The provider needs MLflow 3.14.0 or newer. It asks the server for its version on
first use and refuses an older one.

Every change to the provider is tested against real servers of these releases:
without authentication, with the basic-auth app, and with the basic-auth app and
workspaces, each on SQLite, and the last one on PostgreSQL too.

- MLflow 3.14.0
- MLflow 3.15.2
- MLflow 3.18.1

Releases in between are expected to work and are not tested.

**A server newer than 3.18.1** is used as if it were 3.18.1: the provider neither
refuses it nor warns. It is not tested until this list names it, so try a
release of MLflow that is newer than the list on a server of your own first.
What a newer release may have more of is left to such a server: the
[events](../resources/webhook.md#events) of a webhook, the routing strategy and
the fallback strategy of an [endpoint](../resources/gateway_endpoint.md), the
budget unit, the duration unit, the target scope and the budget action of a
[budget policy](../resources/gateway_budget_policy.md), and the resource type
and the permission of a [role permission](../resources/role_permission.md) and
of a [user permission](../resources/user_permission.md).

A server does not always tell its version: the basic-auth app of some releases
refuses the question to a user who is not an administrator. The provider then
goes on without it, and `version` of the
[`mlflow_server`](../data-sources/server.md) data source is null.

## Terraform and OpenTofu

| CLI | Oldest supported release |
|---|---|
| Terraform | 1.17.1 |
| OpenTofu | 1.13.9 |

The acceptance tests run with the oldest supported and with a current release
of both.

## What each group of objects needs

A resource or data source whose requirement is not met fails with one
sentence that names the requirement and what the server reported. The
[`mlflow_server`](../data-sources/server.md) data source shows what the
provider found.

| Objects | MLflow | The server also needs |
|---|---|---|
| Experiments | every supported release | nothing more |
| Registered models and aliases | every supported release | a database as the backend store |
| Webhooks | every supported release | a database as the backend store; an administrator as the provider's user where the basic-auth app runs |
| Removing the description or the secret of a webhook in place | 3.16.0 or newer | a database as the backend store; an administrator as the provider's user where the basic-auth app runs |
| AI Gateway secrets, model definitions and endpoints | every supported release | a database as the backend store; the AI Gateway switched on |
| Removing the auth_config of a gateway secret in place | 3.17.0 or newer | a database as the backend store; the AI Gateway switched on |
| AI Gateway budget policies | every supported release | a database as the backend store; the AI Gateway switched on; an administrator as the provider's user where the basic-auth app runs |
| AI Gateway budget policies for one endpoint | 3.15.0 or newer | a database as the backend store; the AI Gateway switched on; an administrator as the provider's user where the basic-auth app runs |
| AI Gateway budget policies for one user | 3.16.0 or newer | a database as the backend store; the AI Gateway switched on; the basic-auth app, with an administrator as the provider's user |
| Workspaces | every supported release | workspaces switched on |
| Creating, changing and deleting workspaces | every supported release | workspaces switched on; an administrator as the provider's user where the basic-auth app runs |
| Workspace names with two hyphens in a row | 3.16.0 or newer | workspaces switched on; an administrator as the provider's user where the basic-auth app runs |
| Users | every supported release | the basic-auth app, with an administrator as the provider's user |
| Reading a user | every supported release | the basic-auth app |
| Roles, their permissions and assignments, and the permissions of single users | every supported release | the basic-auth app |
| Permissions for runs, traces and the other parts of an object | 3.17.0 or newer | the basic-auth app |
| The permission DENY | 3.17.0 or newer | the basic-auth app |

Two rows are no requirement. Where the server cannot remove the description or
the secret of a webhook, the plan replaces the
[`mlflow_webhook`](../resources/webhook.md) resource instead; and where it
cannot remove the `auth_config` of a gateway secret, the
[`mlflow_gateway_secret`](../resources/gateway_secret.md) resource.

The row about reading a user is for the
[`mlflow_user`](../data-sources/user.md) data source, which asks for no
administrator: the server shows every user itself.

The row about `DENY` is for one value of the `permission` of a
[`mlflow_role_permission`](../resources/role_permission.md) and of a
[`mlflow_user_permission`](../resources/user_permission.md): an older
server does not know the word, and the plan says so.

The rows about workspaces are for the
[`mlflow_workspace`](../resources/workspace.md) resource, and the first of
them for the data sources [`mlflow_workspace`](../data-sources/workspace.md)
and [`mlflow_workspaces`](../data-sources/workspaces.md) too. Every other resource
takes a `workspace` on a server that runs with workspaces, and needs nothing
more for it: the [guide to workspaces](workspaces.md) has the rules. Three
resources take none. A [`mlflow_user`](../resources/user.md) is in no
workspace, and a [`mlflow_role_permission`](../resources/role_permission.md)
and a [`mlflow_role_assignment`](../resources/role_assignment.md) are in
the workspace of their role.

The AI Gateway is switched on unless the server was started with
`MLFLOW_ENABLE_AI_GATEWAY=false`. A release that does not have that
switch always serves the gateway.

## Without administrator rights

Where the server runs MLflow's basic-auth app, the provider does not have to be
an administrator. This is what a user who is not one can do, with no further
permission on a server without workspaces, and with the role `user` in the
workspace on a server with them:

| An object | Without workspaces | With workspaces |
|---|---|---|
| created by this user | everything | everything |
| of other users | read and import | nothing |

That is so for experiments, registered models and their aliases, and for the
secrets, model definitions and endpoints of the AI Gateway.

Webhooks and budget policies need an administrator on both: the server lets
another user read a budget policy and neither create, change nor delete one.

A workspace itself is created, changed and deleted by an administrator alone.
The provider holds every release to that. From MLflow 3.16.0 on the server does
too; before, it lets every user read, change and delete every workspace. Who
reads one has changed twice: from MLflow 3.16.0 on the server refuses the read
of a workspace to every user but an administrator, and from MLflow 3.18.0 on it
lets a user read a workspace that it has a role in. The list of the workspaces
has not changed: on every supported release it shows a user who is not an
administrator the workspaces in which it was given a role, and the two data
sources of workspaces read that list.

A user is managed by an administrator alone as well. The server lets every
other user read itself and no other user, and lets whoever may manage a
workspace create a user that it can then neither read nor delete, so the
provider asks for an administrator before it sends anything. The data source
[`mlflow_user`](../data-sources/user.md) asks for none: with it a user who
is not an administrator reads itself.

The roles of a workspace are another matter. Besides an administrator, the
server lets a user manage them who holds `MANAGE` on the workspace through a
role, such as the role `admin` that the server makes for each workspace it
creates: that user creates, changes and deletes the roles of its workspace and
their permissions, gives them to users and takes them away, and does none of
it in another workspace. Every other user with a role in a workspace reads the
roles there, which is what the data source
[`mlflow_role`](../data-sources/role.md) needs. A server without workspaces
keeps its roles in `default`, with the same rule. So the provider asks for no
administrator, and the server says what it refuses. One thing of an assignment
needs an administrator: its import, as the page of
[`mlflow_role_assignment`](../resources/role_assignment.md#import) says.

A permission for a single user is granted by an administrator, and by a user
who holds `MANAGE` on the workspace for the objects there that exist. The
page of [`mlflow_user_permission`](../resources/user_permission.md#who-can-manage-permissions)
has what each release lets such a user grant, and who cannot manage the
resource at all.

What the server refuses is an error that says `Permission denied` and names
the object. Four things follow from the table:

- The server gives the same refusal for an object that does not exist. One that
  was removed on the server is therefore not planned to be created again: its
  plans fail, the plan of a destroy included, until it is taken out of the state with
  `terraform state rm <address>`. After that it can be created again, or imported
  when it exists. Use the command: OpenTofu reads a resource before it forgets it
  for a `removed` block, and that read is refused as well.
- A user without a role in a workspace can do nothing there. The server makes
  the roles `user` and `admin` for each workspace it creates, and none for
  the workspace `default`. MLflow 3.18.1 holds gateway secrets to this as well;
  the older tested releases let such a user create one.
- A model definition can name only a gateway secret that its user may use, and
  an endpoint only model definitions that its user may use. Those of another
  user are refused, also on a server without workspaces, where they can be read.
- The lists of the gateway are not held to this. On a server with workspaces a
  data source that looks an object up by its `name` finds one of another user
  there, and fails with the refusal of the read that follows, which names the
  object and its id.

A user gets a role of a workspace through an
[`mlflow_role_assignment`](../resources/role_assignment.md), which takes the
`id` of the role. For a role of the configuration that is the `id` of its
[`mlflow_role`](../resources/role.md). For a role that the server made
itself, such as `user`, the data source
[`mlflow_role`](../data-sources/role.md) finds the `id` by the name of
the role. [Access management](access-management.md) has a configuration that
brings a team into a workspace, and says who can apply what of it.

An alias belongs to its registered model: whoever may change the model may set
its aliases.
