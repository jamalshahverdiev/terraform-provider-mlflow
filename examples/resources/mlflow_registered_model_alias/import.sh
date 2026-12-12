# By the name of the registered model and the alias.
terraform import mlflow_registered_model_alias.champion credit-scoring/champion

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_registered_model_alias.champion team-a/credit-scoring/champion
