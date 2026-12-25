# A user that somebody else manages, looked up by its name. The lookup fails
# when the server has no such user, before anything is granted to it.
data "mlflow_user" "auditor" {
  username = "audit-bot"
}

resource "mlflow_experiment" "claims" {
  name = "claims-triage"
}

# A user is named by its name wherever a resource takes one.
resource "mlflow_user_permission" "read_claims" {
  username         = data.mlflow_user.auditor.username
  workspace        = mlflow_experiment.claims.workspace
  resource_type    = "experiment"
  resource_pattern = mlflow_experiment.claims.id
  permission       = "READ"
}

output "auditor_is_admin" {
  value = data.mlflow_user.auditor.is_admin
}
