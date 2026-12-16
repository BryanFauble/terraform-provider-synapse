resource "synapse_project" "study" {
  name = "Example Study"
}

resource "synapse_folder" "raw_data" {
  name        = "Raw Data"
  description = "Files as delivered by the sequencing core"
  parent_id   = synapse_project.study.id
}

# Folders nest. Changing parent_id moves the folder, with everything in it.
resource "synapse_folder" "imaging" {
  name      = "Imaging"
  parent_id = synapse_folder.raw_data.id
}
