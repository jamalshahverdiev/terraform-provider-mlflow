data "mlflow_server" "this" {}

# What the provider found, for a bug report or a quick look.
output "mlflow" {
  value = data.mlflow_server.this
}

# Fail the plan early when the provider's user cannot do what the rest of
# the configuration needs.
check "provider_user_is_admin" {
  assert {
    condition     = !data.mlflow_server.this.auth_enabled || data.mlflow_server.this.is_admin
    error_message = "User ${coalesce(data.mlflow_server.this.current_user, "?")} is not an administrator of this MLflow server."
  }
}
