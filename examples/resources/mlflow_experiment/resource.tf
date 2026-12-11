resource "mlflow_experiment" "this" {
  name = "fraud-detection"

  tags = {
    team = "risk"
    # The description the MLflow UI shows for the experiment.
    "mlflow.note.content" = "Models that score card payments."
  }
}

# The artifacts of this experiment's runs go to a bucket of their own. The
# location cannot be changed later: another value here replaces the
# experiment, and the provider refuses that while the experiment holds runs,
# traces or logged models, unless force_destroy is true.
resource "mlflow_experiment" "archive" {
  name              = "fraud-detection-archive"
  artifact_location = "s3://example-artifacts/fraud-detection"
}
