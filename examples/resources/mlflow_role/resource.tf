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
