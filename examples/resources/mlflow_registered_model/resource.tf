resource "mlflow_registered_model" "this" {
  name        = "fraud-detection"
  description = "Scores card payments for fraud."

  tags = {
    team = "risk"
  }
}

# The versions of a registered model are registered by training code, not by
# Terraform. Once a model has versions, destroying it removes them all, and
# the provider refuses that unless force_destroy is true.
resource "mlflow_registered_model" "shadow" {
  name          = "fraud-detection-shadow"
  force_destroy = true
}
