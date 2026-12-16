resource "synapse_team" "curators" {
  name = "Example Study Curators"
}

# A file-based task: contributors upload files to the folder and annotate them
# in the view.
resource "synapse_curation_task" "raw_data_files" {
  data_type             = "RawDataFiles"
  instructions          = "Annotate each uploaded file with its biospecimen details."
  assignee_principal_id = synapse_team.curators.id

  file_based = {
    upload_folder_id             = "syn11111111" # e.g. synapse_folder.raw_data.id
    file_view_id                 = "syn22222222" # e.g. synapse_schema_entity_view.raw_data.id
    suggested_authorization_mode = "SOURCE_BENEFACTOR"
  }
}

# A record-based task: contributors fill in a record set.
resource "synapse_curation_task" "biospecimen_records" {
  data_type    = "BiospecimenRecords"
  instructions = "Fill in one row for every specimen collected."

  record_based = {
    record_set_id = "syn33333333" # e.g. synapse_record_set.biospecimens.id
  }
}
