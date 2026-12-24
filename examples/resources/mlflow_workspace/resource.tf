resource "mlflow_workspace" "team_a" {
  name        = "team-a"
  description = "Models and experiments of team A."
}

# What lives in the workspace takes its name from the resource, so that the
# workspace is created first and destroyed last.
resource "mlflow_registered_model" "fraud" {
  name      = "fraud-detection"
  workspace = mlflow_workspace.team_a.name
}

# The experiments of this workspace keep their artifacts in a bucket of their
# own. A destroy moves whatever the workspace still holds to the workspace
# "default" instead of refusing.
resource "mlflow_workspace" "research" {
  name                  = "research"
  default_artifact_root = "s3://example-artifacts/research"
  delete_mode           = "SET_DEFAULT"
}
