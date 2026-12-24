# An account for the pipeline that trains the models.
resource "mlflow_user" "training" {
  username = "training-pipeline"

  # The password is sent to the server and is kept in no plan and no state. To
  # send another one, change the number together with the password.
  password_wo         = var.training_password
  password_wo_version = 1
}

# A second administrator of the server.
resource "mlflow_user" "operations" {
  username = "operations"
  is_admin = true

  password_wo         = var.operations_password
  password_wo_version = 1
}

variable "training_password" {
  description = "Password of the account of the training pipeline, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}

variable "operations_password" {
  description = "Password of the second administrator, at least 12 characters."
  type        = string
  ephemeral   = true
  sensitive   = true
}
