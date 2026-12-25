resource "mlflow_workspace" "forecasting" {
  name = "forecasting"
}

# A role of that workspace, and what it lets: come into the workspace, and
# create experiments and registered models there.
resource "mlflow_role" "analysts" {
  name      = "analysts"
  workspace = mlflow_workspace.forecasting.name
}

resource "mlflow_role_permission" "use_workspace" {
  role_id          = mlflow_role.analysts.id
  resource_type    = "workspace"
  resource_pattern = "*"
  permission       = "USE"
}

resource "mlflow_user" "ines" {
  username = "ines"

  password_wo         = var.ines_password
  password_wo_version = 1
}

# The user holds the role. With the two references Terraform creates the user
# and the role first, and takes the role from the user before it destroys
# either.
resource "mlflow_role_assignment" "ines_analyst" {
  username = mlflow_user.ines.username
  role_id  = mlflow_role.analysts.id
}

variable "ines_password" {
  description = "Password of the user, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}
