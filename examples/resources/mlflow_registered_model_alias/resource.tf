# The registered model and its versions come from the training pipeline.
data "mlflow_registered_model" "scoring" {
  name = "credit-scoring"
}

# What serves `models:/credit-scoring@champion` gets version 2. Promoting
# another version is a change of this number, reviewed like any other.
resource "mlflow_registered_model_alias" "champion" {
  name    = data.mlflow_registered_model.scoring.name
  alias   = "champion"
  version = 2
}

# An alias that follows the newest version at every apply.
resource "mlflow_registered_model_alias" "candidate" {
  name    = data.mlflow_registered_model.scoring.name
  alias   = "candidate"
  version = data.mlflow_registered_model.scoring.latest_version
}
