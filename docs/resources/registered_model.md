---
page_title: "mlflow_registered_model Resource - mlflow"
subcategory: ""
description: |-
  A registered model of the MLflow model registry: the name under which the versions of a model are collected, with its description and tags. The versions themselves are registered by training code and are not managed here. Destroying a registered model removes it for good, with every version, and is refused while the model has a version unless force_destroy is set; a change of workspace replaces the model in the same way. A change of name renames the model in place and keeps its versions.
---

# mlflow_registered_model (Resource)

A registered model of the MLflow model registry: the name under which the versions of a model are collected, with its description and tags. The versions themselves are registered by training code and are not managed here. Destroying a registered model removes it for good, with every version, and is refused while the model has a version unless `force_destroy` is set; a change of `workspace` replaces the model in the same way. A change of `name` renames the model in place and keeps its versions.

## Example Usage

```terraform
resource "mlflow_registered_model" "this" {
  name        = "fraud-detection"
  description = "Scores card payments for fraud."

  tags = {
    team = "risk"
  }
}

# The versions of a registered model are registered by training code, not by
# Terraform. Once a model has versions, destroying it removes them all, and
# the provider refuses that unless force_destroy is true.
resource "mlflow_registered_model" "shadow" {
  name          = "fraud-detection-shadow"
  force_destroy = true
}
```

## Renaming a registered model

MLflow knows a registered model by its name and by nothing else, and it can
rename one. A change of `name` is therefore an update in place: the versions of
the model, its tags and its aliases stay with it, and so does its creation
timestamp. It is never a replacement, which would remove every version.

Whatever refers to the model by its name has to follow. An
`mlflow_registered_model_alias` of this configuration does when its `name` is
`mlflow_registered_model.<name>.name`; see that resource for what a rename
means for it. Code that loads `models:/<old name>/...` does not.

A name that another registered model holds, or a prompt, is an error that says
which of the two it is.

## Destroying a registered model

MLflow removes a registered model for good, together with every version, tag
and alias: there is nothing to restore. The name is free at once, and a model
created under it afterwards is another model, which starts at version 1.

Because of that the provider refuses to destroy a registered model that has a
version. Set `force_destroy = true` and apply to allow it. The switch is read
from the state at the time of the destroy, so it has to be applied before.

**A destroy that is refused can still take the aliases.** An
`mlflow_registered_model_alias` of the same configuration that refers to the model
is destroyed before the model is asked for. When the model is then refused, its
versions are all there and those aliases are gone, and code that loads
`models:/<model>@<alias>` fails. The next `terraform apply` puts them back.

**A change of `workspace` replaces the registered model.** MLflow cannot move
one. The old model is destroyed as described here, with the same protection,
and the new one starts without versions.

## A model that was deleted or replaced on the server

When somebody deletes the registered model on the server, the next plan shows
that it will be created again, without its versions.

When somebody deletes it and creates another under its name, the name finds a
model that Terraform did not create. The provider tells the two apart by
`creation_timestamp` and does not take the new one over: the plan warns, shows
the resource as to be created, and the create fails with the
`terraform import` command for the model that is there. Import it to manage it.

A user who is not an administrator, on a server with workspaces, is not told
that a model is gone: see "Without administrator rights".

## Prompts

MLflow keeps its prompts in the model registry. A prompt is a registered model
that carries the tag `mlflow.prompt.is_prompt`, and prompts and registered
models share their names. This resource manages registered models and leaves
prompts alone:

- A name that a prompt holds is an error, on create and on rename.
- A prompt cannot be imported.
- Tag keys that start with `mlflow.prompt.` are refused in `tags`, because
  setting one would turn the model into a prompt.
- When somebody sets that tag on the model of this resource, the plan fails
  and says so. The model stays in the state, and nothing is changed until the
  tag is removed on the server or the resource is taken out of the state.

The server takes every registered model with that tag for a prompt, whatever
the value of the tag.

## Tags

Terraform manages every tag whose key does not start with `mlflow.`. A tag of
that kind that somebody adds on the server shows as drift, and the next apply
removes it. MLflow has no tag without a value: a value that is null, as
`owner = var.owner` is when the variable is, is an error at plan time. Leave
the key out, or use `""`.

Keys that start with `mlflow.` belong to MLflow and its UI. Such a tag is
managed only when it is in the configuration; otherwise the provider neither
shows nor touches it. One consequence: after an import, a `mlflow.` tag of the
configuration is planned as an addition once, also when the server has it
already.

## Limits

MLflow itself accepts longer names, descriptions and tag values than its
database may store: SQLite keeps them, PostgreSQL refuses them. The provider
validates what a server on PostgreSQL stores: a name of 255 characters, a
description and a tag value of 5000.

The name is one character short of its column. MLflow's basic-auth app writes
the name into a second, narrower column after the model was created, and
answers a name of 256 characters with an error for a model that then exists.

## Workspaces

On a server started with `--enable-workspaces` every registered model lives in a
workspace, and its name is unique there. It is the workspace that `workspace` names,
or else that of the provider. A model cannot move, so **a change of either replaces
it**, and the new one has no versions. The guide
[Workspaces](../guides/workspaces.md) has the rules, and what a misspelt workspace
does.

## A server that is not there yet

A configuration may start the MLflow server and create registered models on it
in one apply. When the server does not answer while the plan is made, the plan
of a model that is yet to be created goes on with a warning, and shows
`workspace` as known after apply. A model that is already in the state needs
its server for every plan.

## Without administrator rights

Under MLflow's basic-auth app, a user who is not an administrator can create
registered models and manage the ones it created, also under a new name, and not
those of other users. On a server with workspaces it needs a role in the workspace,
and a model that somebody deleted does not show as gone to it: every plan fails until
the resource is taken out of the state.
[Compatibility](../guides/compatibility.md#without-administrator-rights) has the
details and the way on.

## What a permission can stand in the way of

From MLflow 3.18.0 on the basic-auth app refuses to rename a registered model
while a role holds a permission on exactly the name of the model, and MLflow
3.18.1 refuses to delete one too, for administrators as for everybody else: the
permission would otherwise come to apply to another model. The provider passes
the refusal on, with the name of the role as the server gives it. MLflow 3.14.0
and 3.15.2 rename and delete such a model and leave the permission behind,
where it applies to the next model of that name.

A permission that a single user holds directly is another matter: the server
moves it along with a rename, and removes it with the model. What it refuses,
from MLflow 3.18.0 on, is a rename **to** a name that a user holds such a
permission for already. MLflow 3.14.0 and 3.15.2 rename the model then and
answer with an error of their database.

Where the permission is an
[`mlflow_role_permission`](role_permission.md#a-registered-model-that-a-permission-names)
or an
[`mlflow_user_permission`](user_permission.md#a-registered-model-that-a-permission-names)
of the same configuration, write its `resource_pattern` as a reference to the
`name` of this resource. Terraform and OpenTofu then take the permission away
before they rename or destroy the model, and give it to the new name
afterwards. The pages of the two say what breaks that order. Any other
permission has to be removed first.

The same release refuses `*` as the name of a registered model, because a
permission on `*` means every model; the older ones accept it. The provider
refuses that name for all of them.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `name` (String) Name of the registered model, unique in its workspace among models and prompts, and case-sensitive. It is what `terraform import` takes. 1 to 255 characters, not only white space, without `/` and `:`; not `.`, nothing that starts with `..`, and not `*`. MLflow itself lets longer names pass, and a server on PostgreSQL then fails to store them. **Changing it renames the model in place**: its versions, tags and aliases stay with it.

### Optional

- `description` (String) Description of the registered model, 1 to 5000 characters: what a server on PostgreSQL stores. MLflow keeps an empty description as none, so an empty string is an error; leave the attribute out for a model without a description. A description that is removed from the configuration is removed on the server.
- `force_destroy` (Boolean) Whether the registered model may be destroyed, or replaced, while it has versions. Defaults to `false`: the provider then refuses, because MLflow removes every version with the model, for good. The value is read from the state when the model is destroyed, so set it to `true` and apply before the destroy.
- `tags` (Map of String) Tags of the registered model. **A tag that is on the server and not here is removed**, unless its key starts with `mlflow.`: such a tag is managed only when it is here. Keys have 1 to 250 characters, of letters, digits and `_-. :/`, and do not start with `mlflow.prompt.`; values have at most 5000 characters, what a server on PostgreSQL stores, and are not null.
- `workspace` (String) Workspace the registered model lives in, on a server that runs with workspaces. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the model**, and the new one has no versions. A server without workspaces shows `default` and takes no other value.

### Read-Only

- `creation_timestamp` (Number) When the registered model was created, in milliseconds since the Unix epoch. A rename keeps it. The provider also uses it to recognise its model: a model of the same name with another creation timestamp is one that somebody created after deleting this one, and is not taken over.

## Import

A registered model is imported by its name. On a server that runs with
workspaces the workspace can go in front; without it, the model is looked for
in the workspace of the provider configuration. Neither the name of a model nor
the name of a workspace can hold a slash. A server without workspaces takes
`default` in front, the one workspace it reports, and no other name.

The guide [Importing existing objects](../guides/importing.md) has import blocks and
generated configuration.

```shell
# By the name of the registered model.
terraform import mlflow_registered_model.this fraud-detection

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_registered_model.this team-a/fraud-detection
```

`force_destroy` is `false` after an import.
