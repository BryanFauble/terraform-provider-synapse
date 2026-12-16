# The Terraform equivalent of synapseformation's record_based_metadata_task and
# the Synapse Python client's create_record_based_metadata_task: create a
# record set seeded with the schema's columns, bind the schema to it, and
# create a record-based curation task. No Grid is created; curators open grid
# sessions from the task.

# The schema and column order only shape the empty CSV written at creation.
# Once the record set exists its rows belong to the curators, so later schema
# changes rebind it but never rewrite or replace it.
resource "synapse_record_set" "this" {
  name         = var.record_set_name
  description  = var.record_set_description
  parent_id    = var.folder_id
  upsert_keys  = var.upsert_keys
  schema_uri   = var.schema_uri
  column_order = var.column_order
}

resource "synapse_schema_binding" "record_set" {
  count = var.bind_schema_to_record_set ? 1 : 0

  entity_id                  = synapse_record_set.this.id
  schema_uri                 = var.schema_uri
  enable_derived_annotations = var.enable_derived_annotations
}

resource "synapse_curation_task" "this" {
  data_type             = var.curation_task_name
  instructions          = var.instructions
  assignee_principal_id = var.assignee_principal_id

  record_based = {
    record_set_id                = synapse_record_set.this.id
    suggested_authorization_mode = var.authorization_mode
  }

  depends_on = [synapse_schema_binding.record_set]
}
