resource "synapse_schema_organization" "example" {
  name = "example.org"
}

# Registers one version of a schema. A registered version cannot change, so
# editing the body without bumping version is an error. Bumping version
# registers the new version; with create_before_destroy, bindings and views
# that use the uri move to the new version before the old one is deleted.
resource "synapse_json_schema" "biospecimen" {
  organization = synapse_schema_organization.example.name
  name         = "Biospecimen"
  version      = "1.0.0"

  # Read the body from a file to keep its property order, which becomes the
  # column order of views and record sets. jsonencode() sorts keys.
  body = file("${path.module}/schemas/biospecimen.json")

  lifecycle {
    create_before_destroy = true
  }
}

output "schema_uri" {
  # example.org-Biospecimen-1.0.0
  value = synapse_json_schema.biospecimen.uri
}
