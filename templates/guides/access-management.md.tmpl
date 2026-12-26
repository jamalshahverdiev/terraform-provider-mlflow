---
page_title: "Access management"
subcategory: ""
description: |-
  How a team is brought onto an MLflow server that runs the basic-auth app: a workspace, a role, users and what each of them may do in one configuration, who can apply it, and how the people who are on a server already come under Terraform.
---

# Access management

On a server that runs MLflow's basic-auth app, who may do what is said in three
places: a user holds roles, a role has permissions, and a user can hold a
permission of its own. With workspaces, a role and its permissions are for one
workspace. The provider has a resource for each of these:

| Object | Resource | Data source |
|---|---|---|
| A workspace | [`mlflow_workspace`](../resources/workspace.md) | [`mlflow_workspace`](../data-sources/workspace.md), [`mlflow_workspaces`](../data-sources/workspaces.md) |
| A user | [`mlflow_user`](../resources/user.md) | [`mlflow_user`](../data-sources/user.md) |
| A role | [`mlflow_role`](../resources/role.md) | [`mlflow_role`](../data-sources/role.md) |
| A permission of a role | [`mlflow_role_permission`](../resources/role_permission.md) | in the one of the role |
| A role that a user holds | [`mlflow_role_assignment`](../resources/role_assignment.md) | |
| A permission of a single user | [`mlflow_user_permission`](../resources/user_permission.md) | |

Each page has what is about its resource alone. This guide has the steps that go
over all of them: a team that is brought onto a server in one configuration, who
can apply such a configuration, and how the people who are on a server already
come under Terraform.

## A team in one configuration

A team gets a workspace of its own, a role that says what its members may do
there, an account for each member, and a lead who manages the workspace. The
members are a variable, so a new colleague is one more entry of a map.

```terraform
variable "team" {
  description = "The members of the team, by the name each logs in with. A lead manages the workspace."
  type = map(object({
    lead             = optional(bool, false)
    password_version = optional(number, 1)
  }))
}

variable "passwords" {
  description = "The first password of each member, by its name, at least 12 characters."
  type        = map(string)
  ephemeral   = true
  sensitive   = true
}

variable "baseline_editor" {
  description = "The member who logs the runs of the baseline experiment."
  type        = string
}

resource "mlflow_workspace" "planning" {
  name        = "demand-planning"
  description = "Forecasts of the demand planning team."
}

# The role of the team. Its holders come into the workspace, where they
# create experiments and registered models of their own, and read every
# experiment of the workspace.
resource "mlflow_role" "planners" {
  name        = "planners"
  workspace   = mlflow_workspace.planning.name
  description = "Members of the demand planning team."
}

resource "mlflow_role_permission" "use_workspace" {
  role_id          = mlflow_role.planners.id
  resource_type    = "workspace"
  resource_pattern = "*"
  permission       = "USE"
}

resource "mlflow_role_permission" "read_experiments" {
  role_id          = mlflow_role.planners.id
  resource_type    = "experiment"
  resource_pattern = "*"
  permission       = "READ"
}

# The role "admin" that the server made with the workspace, whose holders
# manage it. Only the list of the roles tells its id. The reference to the
# workspace has the lookup wait until the workspace is there.
data "mlflow_role" "manager" {
  name      = "admin"
  workspace = mlflow_workspace.planning.name
}

resource "mlflow_user" "member" {
  for_each = var.team

  username            = each.key
  password_wo         = var.passwords[each.key]
  password_wo_version = each.value.password_version
}

resource "mlflow_role_assignment" "planner" {
  for_each = var.team

  username = mlflow_user.member[each.key].username
  role_id  = mlflow_role.planners.id
}

resource "mlflow_role_assignment" "lead" {
  for_each = { for name, member in var.team : name => member if member.lead }

  username = mlflow_user.member[each.key].username
  role_id  = data.mlflow_role.manager.id
}

# An experiment that the team shares, and the one member who logs runs to it.
resource "mlflow_experiment" "baseline" {
  name      = "demand-baseline"
  workspace = mlflow_workspace.planning.name
}

resource "mlflow_user_permission" "edit_baseline" {
  username         = mlflow_user.member[var.baseline_editor].username
  workspace        = mlflow_experiment.baseline.workspace
  resource_type    = "experiment"
  resource_pattern = mlflow_experiment.baseline.id
  permission       = "EDIT"
}
```

The values of the team, for example in `terraform.tfvars`:

```hcl
team = {
  amara = { lead = true }
  jonas = {}
  mei   = {}
}

baseline_editor = "jonas"
```

The passwords are an ephemeral variable, which Terraform keeps in no plan and no
state, and which has to be given to every plan and apply:
`TF_VAR_passwords='{"amara":"...","jonas":"...","mei":"..."}'`, or the same from
a secret store. [`mlflow_user`](../resources/user.md#the-password) has what
`password_wo_version` is for, and [Secrets](secrets.md) the pattern.

Every member has a version of its own, `password_version` in the map, which is 1
unless the entry says another. To set the password of one member again, raise
the number of that member, as in `mei = { password_version = 2 }`: the next
apply sends the password that the variable has for that member, and for nobody
else. One number for the whole team would send every password again, and reset
those of the members who changed theirs since.

What the configuration gives, step by step:

1. **The workspace.** Everything else takes the name of the workspace from its
   resource, which is what orders the apply. [Workspaces](workspaces.md) has the
   rules of the attribute `workspace`.
2. **The role of the team, and what it lets.** `USE` on the workspace lets a
   member in: it creates experiments and registered models there and manages the
   ones it created. That alone shows it nothing of what its colleagues created,
   so the role also reads every experiment of the workspace.
   [`mlflow_role_permission`](../resources/role_permission.md#what-a-permission-says)
   has the types, the permissions and the patterns.
3. **The lead.** The server makes two roles with every workspace it creates,
   `admin` and `user`. The holders of `admin` manage the workspace: its roles,
   their permissions and who holds them. The configuration does not manage that
   role, so it looks its `id` up, and gives the role to every member that the map
   marks as a lead. The next section has what orders that lookup, and what a
   later change of the workspace does to it.
4. **The accounts.** A user is in no workspace and holds nothing when it is
   created. Each member gets the role of the team through an
   [`mlflow_role_assignment`](../resources/role_assignment.md), which takes the
   name of the user and the `id` of the role.
5. **One permission for one user.** The experiment belongs to whoever created it,
   which is the user of the provider. One member may log runs to it, and that is
   a permission of that user alone, in the workspace of the experiment. The
   pattern and the workspace are references to the experiment, so the three stay
   together.

A user who was given no role of the workspace is kept out of it:
[Compatibility](compatibility.md#without-administrator-rights) has what the
server holds such a user to.

`terraform destroy` removes all of it in one run, the permissions and the
assignments first and the workspace last. The experiment is then deleted and not
gone, which MLflow calls a soft delete. The workspace is destroyed all the same:
[what counts as empty](../resources/workspace.md#what-counts-as-empty) says
where such an experiment goes.

That is the destroy of a workspace that nobody used. Once a member has logged a
run to the experiment, the destroy removes the permissions, the assignments, the
role and the accounts, and then stops at the experiment, which holds data: the
experiment and the workspace stay, on the server and in the state.
[Destroying an experiment](../resources/experiment.md#destroying-an-experiment)
has what `force_destroy` allows, and
[what a destroy does](../resources/workspace.md#what-a-destroy-does) what
`delete_mode` does with a workspace that holds something; both are read from the
state, so they are applied before the destroy.

A lookup that finds nothing fails every plan, the plan of a destroy included.
The server lets the role `admin` of a workspace be renamed and deleted like any
other, and from then on every plan of the configuration above fails, until the
lookup has the name the role has now, or until the lead is given a role that the
configuration manages itself, as the end of the next section says.

## The roles the server made, and when they are looked up

[`mlflow_role`](../data-sources/role.md) as a data source finds a role by its
workspace and its name, among the roles the server lists for the workspace. That
is how a configuration gets to the roles `admin` and `user` of a workspace
without managing them.

In the configuration above the workspace does not exist when the first plan is
made, so the lookup has to wait for it. Terraform and OpenTofu read a data
source while they make the plan, before anything is created, with two
exceptions: an argument whose value is not known yet, and an argument that
refers to a resource that the plan changes. Then they read the data source
during the apply, after that resource. The first plan says so,

```text
  # data.mlflow_role.manager will be read during apply
  # (depends on a resource or a module with changes pending)
```

and shows what it cannot know yet as `(known after apply)`: the `id`, the
`description` and the `permissions` of the role, and the `role_id` of the
assignment of each lead. From the second plan on the role is read while the plan
is made, and its values are known.

Two things follow from that rule of the CLIs.

- **A name that is written out, or that comes through a local value, does not
  order the lookup.** With `workspace = "demand-planning"` the role is looked up
  while the first plan is made, in a workspace that is not there yet, and the
  plan fails with an error that says that the server has no such workspace.
- **Every later change of the workspace has the lookup wait again.** A plan that
  changes the `description` of the workspace reads the role during the apply
  once more, so the `role_id` of the assignment of the lead is not known to
  that plan. A `role_id` changes in place, so the plan lists the assignment as
  an update in place, with its `role_id` as `(known after apply)`. The apply
  changes the workspace and then looks the role up. The role is the one it
  was, so nothing is left to do for the assignment: no request is sent for it,
  the lead holds the role all the while, and the apply counts the workspace as
  the one resource it changed.

For a plan without that line, the lookup takes the name of the workspace
through a resource that changes only when the name does:

```hcl
resource "terraform_data" "planning" {
  input = mlflow_workspace.planning.name
}

data "mlflow_role" "manager" {
  name      = "admin"
  workspace = terraform_data.planning.output
}
```

The second block takes the place of the lookup in the configuration above.
`terraform_data` is built into both CLIs and needs no provider. Another
description of the workspace is no change of that resource, so the role is read
while the plan is made, and the plan has the one update of the workspace. The
apply that adds the resource to a configuration that is applied already looks
the role up during the apply once more, and a configuration that has the
resource already needs no change.

A role of the configuration's own needs no lookup at all. The roles `admin` and
`user` are roles like any other, and what counts is the permission, not the
name: an [`mlflow_role`](../resources/role.md#the-roles-the-server-makes-itself)
with `MANAGE` on the workspace gives its holders what `admin` gives them.

## Who can apply it

The configuration above needs an administrator of the server: it creates a
workspace and users. What a user who is not an administrator can do with the
provider depends on what it holds. A user who holds `MANAGE` on a workspace
through a role, such as a lead of the team above, manages the access to that
workspace.

| | An administrator | A user who holds `MANAGE` on the workspace |
|---|---|---|
| [`mlflow_workspace`](../resources/workspace.md#administrator-rights) | creates, changes and deletes every workspace | changes nothing, and reads its workspace on the releases that let a holder of a role |
| [`mlflow_user`](../resources/user.md#administrator-rights) | manages every user but its own password, its own rights and its own account | nothing: the plan says so |
| [`mlflow_role`](../resources/role.md#who-can-manage-roles), [`mlflow_role_permission`](../resources/role_permission.md#who-can-manage-permissions) | every role | the roles of its workspace |
| [`mlflow_role_assignment`](../resources/role_assignment.md#who-can-manage-assignments) | every assignment | those of the roles of its workspace, but for the import |
| [`mlflow_user_permission`](../resources/user_permission.md#who-can-manage-permissions) | every permission | those for the objects of its workspace that exist, within what the release lets such a user grant |
| [`mlflow_workspace`](../data-sources/workspace.md) and [`mlflow_workspaces`](../data-sources/workspaces.md) as data sources | every workspace | the workspaces in which it was given a role |
| [`mlflow_role`](../data-sources/role.md) as a data source | every role | the roles of its workspace, as every user who holds a role there |
| [`mlflow_user`](../data-sources/user.md) as a data source | every user | itself |

So a team lead can keep a configuration of its own for the roles of its
workspace, their permissions, who of the users that exist holds them, and what
single users may do with single objects. The accounts and the workspace stay
with the administrators.

Three things are easy to miss, and each has its place on a page:

- **The import of an assignment needs an administrator.** The provider keeps the
  `id` of the user of an assignment, which the server tells an administrator
  alone: [`mlflow_role_assignment`](../resources/role_assignment.md#import).
- **A workspace that the provider's user no longer manages reads as an error,
  and not as drift.** The server then leaves the roles and the permissions of
  other users out of its answers without a word, and the provider does not take
  that for something that is gone:
  [assignments](../resources/role_assignment.md#who-can-manage-assignments),
  [permissions of single users](../resources/user_permission.md#who-can-manage-permissions).
- **`create_before_destroy` does not belong on a permission whose pattern is
  the name of a registered model.** With it the model is renamed while the
  permission for its old name is there:
  [permissions of a role](../resources/role_permission.md#a-registered-model-that-a-permission-names),
  [permissions of single users](../resources/user_permission.md#a-registered-model-that-a-permission-names).

[Compatibility](compatibility.md#without-administrator-rights) has what such a
user can do with the other resources, and what a refusal of the server means for
a resource that is in the state.

## People who are on the server already

A server that was in use before Terraform has its users, their roles and what
they were granted. All of it can be imported, and
[Importing existing objects](importing.md) has the ids and the blocks. In the
order that works:

1. **The users, without a password.** An [`mlflow_user`](../resources/user.md#import)
   whose configuration has no `password_wo` keeps the password it has, and no
   request of the provider names it. Write `is_admin = true` for an
   administrator before the first apply. [Users](importing.md#users) has the
   block.
2. **The roles and their permissions.** A role is imported by its `id`, which
   the data source finds by its name, and a permission by the `id` of its role,
   its type and its pattern: [Roles and their permissions](importing.md#roles-and-their-permissions).
   The roles `admin` and `user` of a workspace can be imported like any other,
   or left to the server and looked up.
3. **Who holds which role.** Each role that somebody gave a user is an
   [`mlflow_role_assignment`](../resources/role_assignment.md#import).
4. **What single users hold.** The server gives `MANAGE` to whoever creates an
   experiment, a registered model or an object of the AI Gateway, so every user
   that created something holds a permission for it. To manage one of those,
   import it as an [`mlflow_user_permission`](../resources/user_permission.md#import):
   a create is told that the user holds a permission for the object already.
   [Who holds a role, and what a single user holds](importing.md#who-holds-a-role-and-what-a-single-user-holds)
   has how the server lists both.

Nothing has to be imported to be left alone. What the configuration does not
name stays as it is: the provider changes no role, no assignment and no
permission that is not a resource of its own.
