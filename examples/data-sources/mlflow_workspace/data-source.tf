# A workspace that somebody else manages, looked up by its name. The lookup
# fails when the server shows the provider's user no such workspace, before
# anything is created in it.
data "mlflow_workspace" "pricing" {
  name = "pricing"
}

resource "mlflow_experiment" "elasticity" {
  name      = "price-elasticity"
  workspace = data.mlflow_workspace.pricing.name
}

# Where the experiments of the workspace keep their artifacts; null when the
# workspace uses the artifact root of the server.
output "pricing_artifact_root" {
  value = data.mlflow_workspace.pricing.default_artifact_root
}
