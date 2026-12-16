output "record_set_id" {
  description = "Synapse ID of the record set."
  value       = synapse_record_set.this.id
}

output "curation_task_id" {
  description = "ID of the curation task."
  value       = synapse_curation_task.this.id
}

output "schema_binding_id" {
  description = "ID of the schema binding on the record set (the record set ID), or null if bind_schema_to_record_set is false."
  value       = one(synapse_schema_binding.record_set[*].id)
}

output "columns" {
  description = "Columns of the record set's CSV, in order: upsert keys, column_order, then the other schema properties."
  value       = synapse_record_set.this.columns
}
