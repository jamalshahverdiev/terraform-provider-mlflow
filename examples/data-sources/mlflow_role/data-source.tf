# The role "user" that the server made for the workspace "pricing" when it
# created the workspace, looked up by its name: nothing else tells its id.
data "mlflow_role" "member" {
  name      = "user"
  workspace = "pricing"
}

# The role is given to a user by that id.
resource "mlflow_role_assignment" "noor_member" {
  username = "noor"
  role_id  = data.mlflow_role.member.id
}

# What the role lets its holders do, such as "USE on workspace *".
output "member_permissions" {
  value = [
    for permission in data.mlflow_role.member.permissions :
    "${permission.permission} on ${permission.resource_type} ${permission.resource_pattern}"
  ]
}
