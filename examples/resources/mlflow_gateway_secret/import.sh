# By the id of the secret. The server reads a secret by nothing else.
terraform import mlflow_gateway_secret.openai s-3f2b8c1e5d474a9b8e069c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_gateway_secret.openai team-a/s-3f2b8c1e5d474a9b8e069c1d2f7a4b35
