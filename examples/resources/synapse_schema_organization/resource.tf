resource "synapse_team" "curators" {
  name = "Example Study Curators"
}

# Organization names are global across Synapse: 6 to 250 characters in
# dot-separated parts that start with a letter and contain only letters and
# digits. Grants manage only the principals listed; you keep your own access.
resource "synapse_schema_organization" "example" {
  name = "example.org"

  grant {
    principal_id = synapse_team.curators.id
    access_type  = ["CREATE", "READ"]
  }

  # Synapse will not delete an organization that still has schemas. If other
  # people register schemas here too, import it and protect it.
  lifecycle {
    prevent_destroy = true
  }
}
