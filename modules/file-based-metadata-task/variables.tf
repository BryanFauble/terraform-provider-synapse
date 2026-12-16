variable "folder_id" {
  description = "Synapse ID of the folder that files are uploaded to and annotated in."
  type        = string

  validation {
    condition     = can(regex("^syn[0-9]+$", var.folder_id))
    error_message = "folder_id must be a Synapse ID such as syn12345678."
  }
}

variable "curation_task_name" {
  description = "Name of the curation task (its data type). Synapse allows one curation task per name in a project; renaming it replaces the task."
  type        = string

  validation {
    condition     = length(var.curation_task_name) > 0
    error_message = "curation_task_name must not be empty."
  }
}

variable "instructions" {
  description = "Instructions shown to the people curating the files."
  type        = string

  validation {
    condition     = length(var.instructions) > 0
    error_message = "instructions must not be empty."
  }
}

variable "schema_uri" {
  description = "URI of the JSON schema to bind to the folder, such as synapse_json_schema.x.uri or my.org-Biospecimen-1.0.0. If null, the folder must already have a schema bound (set bind_schema_to_folder = false)."
  type        = string
  default     = null
}

variable "bind_schema_to_folder" {
  description = "Bind schema_uri to the folder. Set to false to use the schema already bound to the folder. (This is a separate flag because count cannot depend on a schema_uri that is only known after apply.)"
  type        = bool
  default     = true
}

variable "enable_derived_annotations" {
  description = "Let Synapse derive annotations from the bound schema."
  type        = bool
  default     = false
}

variable "entity_view_name" {
  description = "Name of the file view created in the folder."
  type        = string
  default     = "JSON Schema view"
}

variable "view_types" {
  description = "Entity types the view shows: FILE, PROJECT, TABLE, FOLDER, VIEW, DOCKER, SUBMISSION_VIEW, DATASET, DATASET_COLLECTION, MATERIALIZED_VIEW. Changing it recreates the view."
  type        = set(string)
  default     = ["FILE"]

  validation {
    condition = length(var.view_types) > 0 && alltrue([
      for t in var.view_types : contains(["FILE", "PROJECT", "TABLE", "FOLDER", "VIEW", "DOCKER", "SUBMISSION_VIEW", "DATASET", "DATASET_COLLECTION", "MATERIALIZED_VIEW"], t)
    ])
    error_message = "view_types must be a non-empty set of FILE, PROJECT, TABLE, FOLDER, VIEW, DOCKER, SUBMISSION_VIEW, DATASET, DATASET_COLLECTION or MATERIALIZED_VIEW."
  }
}

variable "column_order" {
  description = "Columns to place right after the pinned name and id columns of the view, in this order. Other columns keep their order. Changing it recreates the view."
  type        = list(string)
  default     = null

  validation {
    condition     = length(distinct(var.column_order == null ? [] : var.column_order)) == length(var.column_order == null ? [] : var.column_order)
    error_message = "column_order must not list a column twice."
  }
}

variable "assignee_principal_id" {
  description = "Team or user the curation task is assigned to, such as synapse_team.curators.id. Team members can all join grid sessions owned by their team."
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
