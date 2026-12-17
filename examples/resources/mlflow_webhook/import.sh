# By the id of the webhook. Its name is not enough: several webhooks can have
# the same one.
terraform import mlflow_webhook.deployments 3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_webhook.deployments team-a/3f2b8c1e-5d47-4a9b-8e06-9c1d2f7a4b35
