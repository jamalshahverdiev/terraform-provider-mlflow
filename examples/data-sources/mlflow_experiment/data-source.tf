# An experiment that something else created, for example a training
# pipeline, looked up by its name.
data "mlflow_experiment" "training" {
  name = "churn-model"
}

output "training_experiment_id" {
  value = data.mlflow_experiment.training.id
}

output "training_artifacts" {
  value = data.mlflow_experiment.training.artifact_location
}
