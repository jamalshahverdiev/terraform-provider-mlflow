---
page_title: "Experiments and soft delete"
subcategory: ""
description: |-
  What is left of an experiment after a destroy, how to get it back, how to remove it for good, and when a destroy is refused.
---

# Experiments and soft delete

MLflow does not remove an experiment that is deleted: it marks the experiment and
its runs as deleted and keeps the name. This guide has the steps that follow from
that. The [`mlflow_experiment`](../resources/experiment.md) page describes the
rules.

## After a destroy

The destroy of an experiment `fraud-detection` with the id 12 leaves a deleted
experiment `fraud-detection-deleted-12` on the server. The old name is free: the
same configuration can be applied again and creates a new, empty experiment with
another id.

A replacement leaves the old experiment behind in the same way. Its runs stay with
it and do not move to the new one.

Deleted experiments are listed by MLflow's own command:

```shell
mlflow experiments search --view deleted_only
```

## Getting an experiment back

Import the deleted experiment under the name it had. The id is the number at the
end of its new name:

```terraform
import {
  to = mlflow_experiment.fraud
  id = "12"
}

resource "mlflow_experiment" "fraud" {
  name = "fraud-detection"
}
```

The plan shows an import and an update in place: `lifecycle_stage` goes from
`"deleted"` to `"active"` and `name` back to `"fraud-detection"`. Where the
experiment has tags, it also shows that those the configuration leaves out are
removed: add them to the resource first. The apply restores the experiment together
with its runs.

If the configuration was applied again in the meantime, an empty experiment has
the name, and the resource is already in the state. Destroy that one first, then
import.

## When somebody deletes the experiment on the server

Nothing has to be imported in this case. The experiment is still in the state, the
next plan shows `lifecycle_stage` going back to `"active"`, and the apply restores
it. To let it stay deleted, take the resource out of the state with
`terraform state rm mlflow_experiment.fraud` and out of the configuration.

## Destroying an experiment that holds data

A destroy or a replacement of an experiment with runs, traces or logged models is
refused unless `force_destroy` is `true`. The value counts as it is in the state,
so it takes two steps:

1. Set `force_destroy = true` and run `terraform apply`.
2. Run `terraform destroy`, or remove the resource and apply.

To keep the experiment and only stop managing it, take it out of the state
instead, with `terraform state rm mlflow_experiment.fraud`, and remove the
resource from the configuration.

## Removing an experiment for good

No API of MLflow does that, so the provider cannot either. An administrator runs
`mlflow gc` where the database of the server can be reached. The command reads the
address of the server and the login from MLflow's environment variables:

```shell
export MLFLOW_TRACKING_URI=https://mlflow.example.com
mlflow gc --backend-store-uri postgresql://user:password@host/mlflow --experiment-ids 12
```

This removes the experiment 12, its runs and their artifacts. **It also removes
every deleted run of every other experiment.** Without `--experiment-ids` it
removes every deleted experiment, the ones that this provider destroyed among
them. On a server with workspaces, set `MLFLOW_ENABLE_WORKSPACES=true` for the
command and name the workspace with `--workspace`.

After that the experiment cannot be restored. If it is still in the state, the
next plan creates a new one.
