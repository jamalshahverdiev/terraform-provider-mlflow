resource "mlflow_experiment" "returns" {
  name = "returns-forecast"
}

resource "mlflow_user" "auditor" {
  username = "returns-auditor"

  password_wo         = var.auditor_password
  password_wo_version = 1
}

# One experiment, named by its id, for one user. The permission is in the
# workspace of the experiment: with the references the two stay together, and
# Terraform revokes the permission before it destroys the experiment or the
# user.
resource "mlflow_user_permission" "read_returns" {
  username         = mlflow_user.auditor.username
  workspace        = mlflow_experiment.returns.workspace
  resource_type    = "experiment"
  resource_pattern = mlflow_experiment.returns.id
  permission       = "READ"
}

variable "auditor_password" {
  description = "Password of the user, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}
