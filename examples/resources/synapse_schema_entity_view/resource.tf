resource "synapse_project" "study" {
  name = "Example Study"
}

resource "synapse_folder" "raw_data" {
  name      = "Raw Data"
  parent_id = synapse_project.study.id
}

resource "synapse_schema_binding" "raw_data" {
  entity_id  = synapse_folder.raw_data.id
  schema_uri = "example.org-Biospecimen-1.0.0"
}

# A view of the folder with one column per schema property plus the default
# view columns: name and id first, then column_order, then the rest. Without
# schema_uri the columns come from the schema bound to the folder. A new
# schema_uri, view_types or column_order recreates the view.
resource "synapse_schema_entity_view" "raw_data" {
  name         = "Raw Data metadata"
  parent_id    = synapse_folder.raw_data.id
  view_types   = ["FILE"]
  column_order = ["specimenID", "individualID"]
  schema_uri   = synapse_schema_binding.raw_data.schema_uri
}
