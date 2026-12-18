# The API key the server calls the models of one provider with.
resource "mlflow_gateway_secret" "openai" {
  name         = "openai"
  llm_provider = "openai"

  # The value is sent to the server and is kept in no plan and no state. To
  # send another one, change the number together with the value.
  secret_value_wo = {
    api_key = var.openai_api_key
  }
  secret_value_wo_version = 1
}

# Credentials of several parts, and what the provider of models needs
# besides them, which is no secret.
resource "mlflow_gateway_secret" "bedrock" {
  name         = "bedrock"
  llm_provider = "bedrock"

  secret_value_wo = {
    aws_access_key_id     = var.aws_access_key_id
    aws_secret_access_key = var.aws_secret_access_key
  }
  secret_value_wo_version = 1

  auth_config = {
    auth_mode       = "access_keys"
    aws_region_name = "eu-central-1"
  }
}

variable "openai_api_key" {
  description = "API key the AI Gateway calls the models of OpenAI with."
  type        = string
  ephemeral   = true
  sensitive   = true
}

variable "aws_access_key_id" {
  description = "Id of the access key the AI Gateway calls Amazon Bedrock with."
  type        = string
  ephemeral   = true
  sensitive   = true
}

variable "aws_secret_access_key" {
  description = "Secret access key that belongs to the id."
  type        = string
  ephemeral   = true
  sensitive   = true
}
