# A registered model that something else created, for example a training
# pipeline, looked up by its name.
data "mlflow_registered_model" "churn" {
  name = "churn-model"
}

output "churn_latest_version" {
  value = data.mlflow_registered_model.churn.latest_version
}

# The version the alias "champion" points to; an error when the model has
# no such alias.
output "churn_champion_version" {
  value = data.mlflow_registered_model.churn.aliases["champion"]
}
