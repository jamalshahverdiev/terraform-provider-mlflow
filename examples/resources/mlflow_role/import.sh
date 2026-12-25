# By the id of the role, a number. A role cannot be imported by its name.
terraform import mlflow_role.engineers 5

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_role.engineers team-a/5
