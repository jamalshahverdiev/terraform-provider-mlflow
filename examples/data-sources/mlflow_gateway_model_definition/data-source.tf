# A model definition that another configuration manages, looked up by its
# name, for an endpoint of this one.
data "mlflow_gateway_model_definition" "gpt_4o_mini" {
  name = "gpt-4o-mini"
}

resource "mlflow_gateway_endpoint" "summaries" {
  name = "summaries"

  models = [{
    model_definition_id = data.mlflow_gateway_model_definition.gpt_4o_mini.id
    linkage_type        = "PRIMARY"
  }]
}
