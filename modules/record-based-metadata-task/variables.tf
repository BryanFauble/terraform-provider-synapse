variable "folder_id" {
  description = "Synapse ID of the folder the record set is created in."
  type        = string

  validation {
    condition     = can(regex("^syn[0-9]+$", var.folder_id))
    error_message = "folder_id must be a Synapse ID such as syn12345678."
  }
}

variable "record_set_name" {
  description = "Name of the record set."
  type        = string
}

variable "record_set_description" {
  description = "Description of the record set."
  type        = string
  default     = null
}

variable "curation_task_name" {
  description = "Name of the curation task (its data type). Synapse allows one curation task per name in a project; renaming it replaces the task."
  type        = string

  validation {
    condition     = length(var.curation_task_name) > 0
    error_message = "curation_task_name must not be empty."
  }
}

variable "upsert_keys" {
  description = "Columns that identify each record. They must be properties of the schema and come first in the record set's CSV."
  type        = list(string)

  validation {
    condition     = length(var.upsert_keys) > 0
    error_message = "upsert_keys must name at least one column."
  }
}

variable "instructions" {
  description = "Instructions shown to the people curating the records."
  type        = string

  validation {
    condition     = length(var.instructions) > 0
    error_message = "instructions must not be empty."
  }
}

variable "schema_uri" {
  description = "URI of the JSON schema whose properties become the record set's columns, such as synapse_json_schema.x.uri."
  type        = string
}

variable "bind_schema_to_record_set" {
  description = "Bind schema_uri to the record set so records are validated against it."
  type        = bool
  default     = true
}

variable "enable_derived_annotations" {
  description = "Let Synapse derive annotations from the bound schema."
  type        = bool
  default     = false
}

variable "column_order" {
  description = "Columns to place right after the upsert keys in the record set's CSV. Other schema properties keep their order."
  type        = list(string)
  default     = null

  validation {
    condition     = length(distinct(var.column_order == null ? [] : var.column_order)) == length(var.column_order == null ? [] : var.column_order)
    error_message = "column_order must not list a column twice."
  }
}

variable "assignee_principal_id" {
  description = "Team or user the curation task is assigned to, such as synapse_team.curators.id."
  type        = string
  default     = null

  validation {
    condition     = var.assignee_principal_id == null || can(regex("^[0-9]+$", var.assignee_principal_id))
    error_message = "assignee_principal_id must be a numeric team or user ID, or null."
  }
}

variable "authorization_mode" {
  description = "Who may access the task's grid sessions: SESSION_OWNER (only the session owner) or SOURCE_BENEFACTOR (anyone who can edit the data). Null leaves it to the client."
  type        = string
  default     = null

  validation {
    condition     = contains(["SESSION_OWNER", "SOURCE_BENEFACTOR"], coalesce(var.authorization_mode, "SESSION_OWNER"))
    error_message = "authorization_mode must be SESSION_OWNER, SOURCE_BENEFACTOR or null."
  }
}
