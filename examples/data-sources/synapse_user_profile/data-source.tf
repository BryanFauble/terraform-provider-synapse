# The account the provider authenticates as.
data "synapse_user_profile" "me" {}

output "my_principal_id" {
  # Use as a principal_id in synapse_acl to keep your own access.
  value = data.synapse_user_profile.me.id
}
