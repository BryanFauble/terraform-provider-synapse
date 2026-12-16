# Terraform translation of synapseformation's templates/curator_template.yaml.
# The curation types (file_based_metadata_task, record_based_metadata_task)
# are Terraform modules in this repository's modules/ directory.

terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

provider "synapse" {}

resource "synapse_team" "curators" {
  name = "Example Study Curators"
}

resource "synapse_project" "study_project" {
  name = "Example Curation Study"
}

resource "synapse_folder" "raw_data" {
  name      = "Raw Data"
  parent_id = synapse_project.study_project.id
}

resource "synapse_folder" "biospecimen_records" {
  name      = "Biospecimen Metadata"
  parent_id = synapse_project.study_project.id
}

# The organization schemas are registered in. Names are global in Synapse.
# To use one that already exists, import it (and add prevent_destroy if it
# should outlive this configuration), or give its name directly as the
# synapse_json_schema organization:
#
# import {
#   to = synapse_schema_organization.example_org
#   id = "example.org"
# }
resource "synapse_schema_organization" "example_org" {
  name = "example.org"

  grant {
    principal_id = synapse_team.curators.id
    access_type  = ["CREATE", "READ"]
  }
}

# Register a JSON schema version (curator: register_jsonschema).
resource "synapse_json_schema" "biospecimen_schema" {
  organization = synapse_schema_organization.example_org.name
  name         = "Biospecimen"
  version      = "1.0.0" # bump to publish a changed body
  body         = file("${path.module}/schemas/biospecimen.json")

  # Bumping the version registers the new one, moves the bindings, views and
  # tasks below to it, and only then deletes the old version.
  lifecycle {
    create_before_destroy = true
  }
}

# Annotate files in a folder (curator: create_file_based_metadata_task).
# Binds the schema to the folder, then creates a file view and a task.
module "raw_data_annotation" {
  source = "../../../modules/file-based-metadata-task"

  folder_id             = synapse_folder.raw_data.id
  curation_task_name    = "RawDataFiles"
  instructions          = "Annotate each uploaded file with its biospecimen details."
  schema_uri            = synapse_json_schema.biospecimen_schema.uri
  entity_view_name      = "Raw Data metadata"
  column_order          = ["specimenID", "individualID"]
  assignee_principal_id = synapse_team.curators.id
  authorization_mode    = "SOURCE_BENEFACTOR"
}

# Collect one record per specimen (curator: create_record_based_metadata_task).
module "biospecimen_metadata" {
  source = "../../../modules/record-based-metadata-task"

  folder_id              = synapse_folder.biospecimen_records.id
  record_set_name        = "Biospecimen records"
  record_set_description = "One row per biospecimen"
  curation_task_name     = "BiospecimenRecords"
  upsert_keys            = ["specimenID"]
  instructions           = "Fill in one row for every specimen collected."
  schema_uri             = synapse_json_schema.biospecimen_schema.uri
  assignee_principal_id  = synapse_team.curators.id
}

output "raw_data_view_id" {
  value = module.raw_data_annotation.entity_view_id
}

output "biospecimen_record_set_id" {
  value = module.biospecimen_metadata.record_set_id
}
