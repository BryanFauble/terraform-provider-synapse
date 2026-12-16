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

resource "synapse_team" "reviewers" {
  name = "Example Reviewers"
}

# Grants access to the listed principals only. Everyone else's access, such as
# the creator's administrator access, is left alone.
#
# The folder inherits its permissions from the project, so the project's ACL is
# copied down to the folder first. From then on the folder has its own ACL, and
# later changes to the project's ACL no longer reach it. Destroying this
# resource removes the teams and restores inheritance, unless the folder's
# other entries no longer match the project's ACL: then the folder keeps its
# own ACL and Terraform shows a warning.
#
# Grant teams rather than AUTHENTICATED_USERS, which is every registered
# Synapse user, or PUBLIC, which is anyone.
resource "synapse_acl_grants" "raw_data" {
  entity_id = synapse_folder.raw_data.id

  grant {
    principal_id = synapse_team.data_scientists.id
    access_type  = ["READ", "DOWNLOAD"]
  }

  # Reviewers see the files and their annotations but cannot download them.
  grant {
    principal_id = synapse_team.reviewers.id
    access_type  = ["READ"]
  }
}
