# By the id of the role, the type and the pattern, which comes last and is
# taken whole. A permission is in the workspace of its role, so nothing goes
# in front. Put a pattern of * in quotes, so that the shell leaves it alone.
terraform import mlflow_role_permission.edit_forecast 5/registered_model/demand-forecast
