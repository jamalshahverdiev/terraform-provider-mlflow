# What the calls of one endpoint may cost in a day. Once they have cost that
# much, the server refuses the calls that follow until the day is over. It
# counts what the calls of an endpoint cost only with usage tracking, which
# the endpoint therefore has.
resource "mlflow_gateway_budget_policy" "chat_daily" {
  budget_amount  = 50
  duration_unit  = "DAYS"
  duration_value = 1
  target_scope   = "ENDPOINT"
  target_value   = mlflow_gateway_endpoint.chat.id
  budget_action  = "REJECT"
}

# And what the calls of all endpoints with usage tracking together may cost
# in a month before the server calls the webhooks that listen for it.
resource "mlflow_gateway_budget_policy" "monthly_alert" {
  budget_amount  = 1000
  duration_unit  = "MONTHS"
  duration_value = 1
  target_scope   = "GLOBAL"
  budget_action  = "ALERT"
}

resource "mlflow_gateway_endpoint" "chat" {
  name = "chat"

  models = [{
    model_definition_id = mlflow_gateway_model_definition.gpt_4o_mini.id
    linkage_type        = "PRIMARY"
  }]

  usage_tracking = true
  experiment_id  = mlflow_experiment.chat_usage.id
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
