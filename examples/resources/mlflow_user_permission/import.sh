# By the name of the user, the type and the pattern. Put a pattern of * in
# quotes, so that the shell leaves it alone.
terraform import mlflow_user_permission.read_returns returns-auditor/experiment/12

# On a server that runs with workspaces, with the workspace in front. An ID of
# more than three parts always starts with a workspace, so a pattern with a
# slash in it is written this way on every server.
terraform import mlflow_user_permission.read_returns team-a/returns-auditor/experiment/12
