# By the id of the role and the name of the user, which comes last and is
# taken whole, a slash in it included. An assignment is in the workspace of
# its role, so nothing goes in front. The import needs an administrator.
terraform import mlflow_role_assignment.ines_analyst 5/ines
