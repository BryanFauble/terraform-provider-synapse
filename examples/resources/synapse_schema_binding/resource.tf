resource "synapse_project" "study" {
  name = "Example Study"
}

resource "synapse_folder" "raw_data" {
  name      = "Raw Data"
  parent_id = synapse_project.study.id
}

# Binds a schema to a project, folder or record set, so the annotations of
# what is in it are validated against the schema.
resource "synapse_schema_binding" "raw_data" {
  entity_id                  = synapse_folder.raw_data.id
  schema_uri                 = "example.org-Biospecimen-1.0.0" # or synapse_json_schema.x.uri
  enable_derived_annotations = false
}
