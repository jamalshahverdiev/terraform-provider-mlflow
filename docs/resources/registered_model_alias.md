---
page_title: "mlflow_registered_model_alias Resource - mlflow"
subcategory: ""
description: |-
  An alias of a registered model: a name such as champion that points to one version of the model, so that what loads models:/<model>@champion gets that version. Changing version moves the alias in place, which makes the promotion of a version a reviewed change. The version has to exist; versions are registered by training code and are not managed here.
---

# mlflow_registered_model_alias (Resource)

An alias of a registered model: a name such as `champion` that points to one version of the model, so that what loads `models:/<model>@champion` gets that version. Changing `version` moves the alias in place, which makes the promotion of a version a reviewed change. The version has to exist; versions are registered by training code and are not managed here.

## Example Usage

```terraform
# The registered model and its versions come from the training pipeline.
data "mlflow_registered_model" "scoring" {
  name = "credit-scoring"
}

# What serves `models:/credit-scoring@champion` gets version 2. Promoting
# another version is a change of this number, reviewed like any other.
resource "mlflow_registered_model_alias" "champion" {
  name    = data.mlflow_registered_model.scoring.name
  alias   = "champion"
  version = 2
}

# An alias that follows the newest version at every apply.
resource "mlflow_registered_model_alias" "candidate" {
  name    = data.mlflow_registered_model.scoring.name
  alias   = "candidate"
  version = data.mlflow_registered_model.scoring.latest_version
}
```

## The version an alias points to

An alias points to a version that exists. Versions are registered by training
code, with `mlflow.register_model` or by logging a model under a registered
name, and this provider manages none. An alias for a version the model does
not have is an error that says so, and one for a model that does not exist
says that.

Changing `version` moves the alias in place.

When the version an alias points to is deleted on the server, the alias is
gone: the next plan shows that it will be created, and the apply needs a
`version` that exists. The older supported MLflow releases keep listing such an
alias, pointing at nothing, and the newest removes it. The provider asks the
server whether the version is there and treats the alias as gone on every
release.

## An alias that already exists

MLflow moves an existing alias to another version without a word. The provider
does not: when the model already has the alias, a create fails, whatever
version the alias points to, and gives the `terraform import` command for it.
Import the alias to manage it here.

## A model that was deleted or replaced on the server

When somebody deletes the registered model of an alias, the alias is gone with
it, and the next plan shows that it will be created.

When somebody deletes the model and creates another under its name, an alias
of the same name on that model is not the alias of this resource. The provider
tells the two models apart by `model_creation_timestamp` and neither moves nor
deletes such an alias: the plan warns and shows the alias as to be created,
and when the new model has an alias of that name, the create fails with the
`terraform import` command for it.

## Prompts

MLflow keeps its prompts in the model registry, as registered models that
carry the tag `mlflow.prompt.is_prompt`, and a prompt has aliases as a model
has them. This provider manages registered models and leaves prompts alone:
an alias of a prompt is neither created nor imported, and the error says that
the name belongs to a prompt.

## Renaming the model

The name of its model is part of what an alias is, so a change of `name`
replaces the alias. That is also what Terraform plans when the model itself is
renamed, by a change of the `name` of the `mlflow_registered_model` the alias
refers to, although the server moves the aliases of a model with it.

In the order Terraform takes by default this needs nothing: the alias is
destroyed under the old name, the model is renamed, and the alias is created
under the new name, all in one apply. Between the first and the last step the
model has no such alias, which code that loads `models:/<model>@<alias>` at
that moment sees as an error.

With `create_before_destroy` on the alias the order is another one, and it does
not work in one apply. Terraform renames the model first, and the create of
the alias under the new name finds the alias there, moved by the server. A
create takes over nothing, so the apply fails with the `terraform import`
command for the alias. The alias is not lost: it is on the server, under the
new name of the model, the whole time. To go on:

1. Run `terraform apply -refresh-only`. The alias under the old name leaves the
   state, because its model no longer exists. On a server with workspaces a
   user who is not an administrator is refused that read, because the old name
   no longer exists: there, run `terraform state rm` with the address of the
   alias instead.
2. Run the `terraform import` command of the error.

Do not set `create_before_destroy` on an alias whose model may be renamed.

## Destroying an alias

Destroying an alias removes the alias and leaves the model and its versions as
they are. An alias that is already gone, or whose model is, is destroyed
without an error; the one exception is described under "Without administrator
rights".

When the registered model is destroyed in the same run and that is refused, because
it has versions and `force_destroy` is `false`, the alias is gone already: Terraform
destroys it first. The next `terraform apply` puts it back.

## Workspaces

On a server started with `--enable-workspaces` an alias lives where its model
lives. For a model that names its workspace, set
`workspace = mlflow_registered_model.<name>.workspace` on the alias. A change of the
workspace replaces the alias, which needs a model of that name and the version in
the new one. The guide [Workspaces](../guides/workspaces.md) has the rules, and what
a misspelt workspace does.

## A server that is not there yet

When the server does not answer while the plan is made, the plan of an alias
that is yet to be created goes on with a warning, and shows `workspace` as
known after apply. An alias that is already in the state needs its server for
every plan.

## Without administrator rights

Under MLflow's basic-auth app, an alias is a part of its registered model: a user
who is not an administrator can set and remove the aliases of the models it created.
On a server with workspaces it needs a role in the workspace, and an alias whose
model somebody deleted or renamed does not show as gone to it: every plan fails until
the resource is taken out of the state.
[Compatibility](../guides/compatibility.md#without-administrator-rights) has the
details and the way on.

<!-- schema generated by tfplugindocs -->
## Schema

### Required

- `alias` (String) The alias, unique in its model and case-sensitive. 1 to 255 characters, of letters, digits, `_` and `-`. MLflow keeps `latest`, in any spelling of upper and lower case, for the newest version, and `v` followed by digits, such as `v1`, for the version numbers: neither can be an alias. **Changing it replaces the alias.**
- `name` (String) Name of the registered model the alias belongs to. Refer to the model of this configuration as `mlflow_registered_model.<name>.name`, so that Terraform creates the model first. **Changing it replaces the alias**, also when the model itself is renamed: see "Renaming the model".
- `version` (Number) The version of the model the alias points to, a whole number from 1. The version has to exist. Changing it moves the alias in place.

### Optional

- `workspace` (String) Workspace of the registered model, on a server that runs with workspaces. Unset, it is the workspace of the provider configuration, or the server's `default` workspace. For a model that names its workspace, set this to `mlflow_registered_model.<name>.workspace`. **A change of this attribute, or of the provider's workspace while this attribute is unset, replaces the alias.** A server without workspaces shows `default` and takes no other value.

### Read-Only

- `model_creation_timestamp` (Number) When the registered model of the alias was created, in milliseconds since the Unix epoch. A rename of the model keeps it. The provider uses it to recognise the model: a model of the same name with another creation timestamp is one that somebody created after deleting the model of this alias, and its aliases are not taken over.

## Import

An alias is imported by the name of its model and its own, with a slash
between them. On a server that runs with workspaces the workspace can go in
front; without it, the model is looked for in the workspace of the provider
configuration. No part can hold a slash, so the number of parts says which
form it is. A server without workspaces takes
`default` in front, the one workspace it reports, and no other name.

The guide [Importing existing objects](../guides/importing.md) has import blocks and
generated configuration.

```shell
# By the name of the registered model and the alias.
terraform import mlflow_registered_model_alias.champion credit-scoring/champion

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_registered_model_alias.champion team-a/credit-scoring/champion
```
