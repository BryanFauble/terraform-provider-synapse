# The Terraform equivalent of synapseformation's file_based_metadata_task and
# the Synapse Python client's create_file_based_metadata_task: bind a schema to
# a folder, create a file view with one column per schema property, and create
# a file-based curation task.

resource "synapse_schema_binding" "folder" {
  count = var.bind_schema_to_folder ? 1 : 0

  entity_id                  = var.folder_id
  schema_uri                 = var.schema_uri
  enable_derived_annotations = var.enable_derived_annotations

  lifecycle {
    precondition {
      condition     = var.schema_uri != null
      error_message = "schema_uri must be set when bind_schema_to_folder is true. To use the schema already bound to the folder, set bind_schema_to_folder = false."
    }
  }
}

# Columns come from schema_uri, or from the folder's bound schema if it is
# null. A new schema, view_types or column_order recreates the view; the view
# holds no data of its own, since annotations live on the files.
resource "synapse_schema_entity_view" "this" {
  name         = var.entity_view_name
  parent_id    = var.folder_id
  view_types   = var.view_types
  column_order = var.column_order
  schema_uri   = var.schema_uri

  depends_on = [synapse_schema_binding.folder]
}

resource "synapse_curation_task" "this" {
  data_type             = var.curation_task_name
  instructions          = var.instructions
  assignee_principal_id = var.assignee_principal_id

  file_based = {
    upload_folder_id             = var.folder_id
    file_view_id                 = synapse_schema_entity_view.this.id
    suggested_authorization_mode = var.authorization_mode
  }
}
