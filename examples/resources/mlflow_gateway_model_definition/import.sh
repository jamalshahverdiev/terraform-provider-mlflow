# By the id of the model definition. The server reads one by nothing else.
terraform import mlflow_gateway_model_definition.gpt_4o_mini d-3f2b8c1e5d474a9b8e069c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_gateway_model_definition.gpt_4o_mini team-a/d-3f2b8c1e5d474a9b8e069c1d2f7a4b35
