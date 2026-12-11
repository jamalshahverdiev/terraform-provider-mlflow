# By the id of the experiment, which the MLflow UI shows in the address of
# the experiment's page and `mlflow experiments search` lists.
terraform import mlflow_experiment.this 12

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_experiment.this team-a/12
