# A gateway secret that somebody else manages, looked up by its name, for a
# model definition of this configuration. Nothing of its value is read.
data "mlflow_gateway_secret" "openai" {
  name = "openai"
}

resource "mlflow_gateway_model_definition" "gpt_4o" {
  name         = "gpt-4o"
  secret_id    = data.mlflow_gateway_secret.openai.id
  llm_provider = data.mlflow_gateway_secret.openai.llm_provider
  model_name   = "gpt-4o"
}
