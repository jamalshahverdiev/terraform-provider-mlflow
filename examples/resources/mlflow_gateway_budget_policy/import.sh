# By the id of the budget policy. Nothing else identifies one: it has no name,
# and several policies can have the same settings.
terraform import mlflow_gateway_budget_policy.chat_daily bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35

# On a server that runs with workspaces, with the workspace in front.
terraform import mlflow_gateway_budget_policy.chat_daily team-a/bp-3f2b8c1e5d474a9b8e069c1d2f7a4b35
