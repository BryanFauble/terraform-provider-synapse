resource "synapse_team" "data_scientists" {
  name            = "Example Data Scientists"
  description     = "Analysts on the study"
  can_public_join = false
}

output "team_id" {
  # The team ID is also its principal ID, for use in ACL grants.
  value = synapse_team.data_scientists.id
}
