# Tells the deployment pipeline about every new version of a registered
# model, and about every alias that is set. The server signs each call with
# the secret.
resource "mlflow_webhook" "deployments" {
  name        = "deployments"
  description = "Starts the deployment pipeline."
  url         = "https://ci.example.com/hooks/mlflow"

  events = [
    { entity = "MODEL_VERSION", action = "CREATED" },
    { entity = "MODEL_VERSION_ALIAS", action = "CREATED" },
  ]

  # The secret is sent to the server and is kept in no plan and no state. To
  # send another one, change the number together with the secret.
  secret_wo         = var.deployments_secret
  secret_wo_version = 1
}

variable "deployments_secret" {
  description = "Secret the calls to the deployment pipeline are signed with."
  type        = string
  ephemeral   = true
  sensitive   = true
}
