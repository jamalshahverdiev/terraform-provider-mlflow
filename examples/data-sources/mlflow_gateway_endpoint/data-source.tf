# An endpoint that another configuration manages, looked up by its name.
data "mlflow_gateway_endpoint" "chat" {
  name = "chat"
}

# The model definitions its calls are shared between.
output "chat_models" {
  value = [
    for model in data.mlflow_gateway_endpoint.chat.models : model.model_definition_id
    if model.linkage_type == "PRIMARY"
  ]
}
