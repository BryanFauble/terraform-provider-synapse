resource "synapse_project" "study" {
  name = "Example Study"
}

resource "synapse_folder" "records" {
  name      = "Biospecimen Metadata"
  parent_id = synapse_project.study.id
}

# A record set whose CSV starts with a header row: the upsert keys, then
# column_order, then the other properties of the schema. The schema only shapes
# that empty CSV; after creation the records belong to the curators, so
# changing schema_uri or column_order does not rewrite or replace it.
resource "synapse_record_set" "biospecimens" {
  name         = "Biospecimen records"
  description  = "One row per biospecimen"
  parent_id    = synapse_folder.records.id
  upsert_keys  = ["specimenID"]
  schema_uri   = "example.org-Biospecimen-1.0.0" # or synapse_json_schema.x.uri
  column_order = ["individualID"]
}

output "record_set_columns" {
  value = synapse_record_set.biospecimens.columns
}
