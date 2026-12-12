# By the name of the registered model.
terraform import mlflow_registered_model.this fraud-detection

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_registered_model.this team-a/fraud-detection
