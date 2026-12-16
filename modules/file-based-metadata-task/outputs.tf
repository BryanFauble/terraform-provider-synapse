output "entity_view_id" {
  description = "Synapse ID of the file view."
  value       = synapse_schema_entity_view.this.id
}

output "curation_task_id" {
  description = "ID of the curation task."
  value       = synapse_curation_task.this.id
}

output "schema_binding_id" {
  description = "ID of the schema binding on the folder (the folder ID), or null if bind_schema_to_folder is false."
  value       = one(synapse_schema_binding.folder[*].id)
}

output "columns" {
  description = "Column names of the file view, in order."
  value       = synapse_schema_entity_view.this.columns
}
