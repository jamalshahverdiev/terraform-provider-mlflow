resource "mlflow_role" "reviewers" {
  name        = "model-reviewers"
  description = "Reviews the models before they go to production."
}

resource "mlflow_registered_model" "forecast" {
  name = "demand-forecast"
}

# One registered model, named by its name. With the reference Terraform takes
# the permission away before it renames or destroys the model, and gives it
# to the new name afterwards.
resource "mlflow_role_permission" "edit_forecast" {
  role_id          = mlflow_role.reviewers.id
  resource_type    = "registered_model"
  resource_pattern = mlflow_registered_model.forecast.name
  permission       = "EDIT"
}

# Every experiment of the workspace the role is in.
resource "mlflow_role_permission" "read_experiments" {
  role_id          = mlflow_role.reviewers.id
  resource_type    = "experiment"
  resource_pattern = "*"
  permission       = "READ"
}
