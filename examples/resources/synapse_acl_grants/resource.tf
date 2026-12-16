resource "synapse_project" "study" {
  name = "Example Study"
}

resource "synapse_folder" "raw_data" {
  name      = "Raw Data"
  parent_id = synapse_project.study.id
}

resource "synapse_team" "data_scientists" {
  name = "Example Data Scientists"
}

# Grants access to the listed principals only. Everyone else's access, such as
# the creator's administrator access, is left alone. The folder inherits its
# permissions from the project, so the inherited ACL is copied down first;
# destroying this resource restores inheritance.
resource "synapse_acl_grants" "raw_data" {
  entity_id = synapse_folder.raw_data.id

  grant {
    principal_id = synapse_team.data_scientists.id
    access_type  = ["READ", "DOWNLOAD"]
  }

  grant {
    principal_id = "AUTHENTICATED_USERS"
    access_type  = ["READ"]
  }
}
