# An endpoint that shares its calls between two models, goes on to a third
# when one of them fails, and traces every call to an experiment of this
# configuration.
resource "mlflow_gateway_endpoint" "chat" {
  name = "chat"

  models = [
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o_mini.id
      linkage_type        = "PRIMARY"
      weight              = 0.7
    },
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4o.id
      linkage_type        = "PRIMARY"
      weight              = 0.3
    },
    {
      model_definition_id = mlflow_gateway_model_definition.gpt_4_1_mini.id
      linkage_type        = "FALLBACK"
      fallback_order      = 1
    },
  ]

  routing_strategy = "REQUEST_BASED_TRAFFIC_SPLIT"
  fallback = {
    strategy     = "SEQUENTIAL"
    max_attempts = 1
  }

  usage_tracking = true
  experiment_id  = mlflow_experiment.chat_usage.id

  tags = {
    team = "platform"
  }
}

resource "mlflow_experiment" "chat_usage" {
  name = "chat-usage"
}

resource "mlflow_gateway_model_definition" "gpt_4o_mini" {
  name         = "gpt-4o-mini"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4o-mini"
}

resource "mlflow_gateway_model_definition" "gpt_4o" {
  name         = "gpt-4o"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4o"
}

resource "mlflow_gateway_model_definition" "gpt_4_1_mini" {
  name         = "gpt-4.1-mini"
  secret_id    = mlflow_gateway_secret.openai.id
  llm_provider = "openai"
  model_name   = "gpt-4.1-mini"
}

resource "mlflow_gateway_secret" "openai" {
  name         = "openai"
  llm_provider = "openai"

  secret_value_wo = {
    api_key = var.openai_api_key
  }
  secret_value_wo_version = 1
}

variable "openai_api_key" {
  description = "API key the AI Gateway calls the models of OpenAI with."
  type        = string
  ephemeral   = true
  sensitive   = true
}
