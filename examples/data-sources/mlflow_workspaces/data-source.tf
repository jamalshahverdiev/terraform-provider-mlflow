# The workspaces the server shows the provider's user: every workspace for an
# administrator, and for another user those in which it was given a role.
data "mlflow_workspaces" "shown" {}

# One experiment in each of them. The list becomes a map whose keys are the
# names of the workspaces, so each experiment is known to Terraform by the
# name of its workspace, and a workspace that comes or goes adds or removes
# one experiment and leaves the others alone.
resource "mlflow_experiment" "sandbox" {
  for_each = { for workspace in data.mlflow_workspaces.shown.workspaces : workspace.name => workspace }

  name      = "sandbox"
  workspace = each.key
}

output "workspace_names" {
  value = data.mlflow_workspaces.shown.workspaces[*].name
}
