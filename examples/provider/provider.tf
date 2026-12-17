terraform {
  required_providers {
    mlflow = {
      source = "jamalshahverdiev/mlflow"
    }
  }
}

# A server with MLflow's basic-auth app. Keep the password out of the
# configuration: a variable here, or the MLFLOW_TRACKING_PASSWORD
# environment variable and no password attribute at all. An ephemeral variable
# is in no state and no saved plan.
provider "mlflow" {
  tracking_uri = "https://mlflow.example.com"
  username     = "terraform"
  password     = var.mlflow_password
}

variable "mlflow_password" {
  type      = string
  ephemeral = true
  sensitive = true
}
