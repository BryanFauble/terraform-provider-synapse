# Terraform translation of synapseformation's templates/example_template.yaml.
# Each YAML resource becomes a Terraform resource with the same logical name,
# and each `!Ref <name>` becomes a reference such as synapse_folder.<name>.id.

terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

provider "synapse" {
  # staging = true   # synapseformation --staging
}

# data_scientists: { type: team }
resource "synapse_team" "data_scientists" {
  name        = "Treat AD Data Scientists"
  description = "Group of scientists analyzing Treat-AD data"
}

# treat_ad_project: { type: project }
resource "synapse_project" "treat_ad_project" {
  name        = "Treat AD Longitudinal Study"
  description = "Synapse project for Treat-AD longitudinal cohort"

  # protect: true  ->  refuse to delete this resource
  # lifecycle {
  #   prevent_destroy = true
  # }
}

# import: syn12345  ->  adopt an existing project instead of creating one
# import {
#   to = synapse_project.treat_ad_project
#   id = "syn12345"
# }

# raw_data: { type: folder, parent: !Ref treat_ad_project }
resource "synapse_folder" "raw_data" {
  name      = "Raw Data"
  parent_id = synapse_project.treat_ad_project.id
}

# imaging: { type: folder, parent: !Ref raw_data }
resource "synapse_folder" "imaging" {
  name      = "Imaging"
  parent_id = synapse_folder.raw_data.id
}

# mri: { type: folder, parent: !Ref imaging }
resource "synapse_folder" "mri" {
  name      = "MRI"
  parent_id = synapse_folder.imaging.id
}

# pet: { type: folder, parent: !Ref imaging }
resource "synapse_folder" "pet" {
  name      = "PET"
  parent_id = synapse_folder.imaging.id
}

# project_acl: { type: acl, resource: !Ref treat_ad_project }
# synapse_acl_grants has synapseformation's acl semantics: only the listed
# principals are managed, so your own administrator access is kept.
resource "synapse_acl_grants" "project_acl" {
  entity_id = synapse_project.treat_ad_project.id

  grant {
    principal_id = synapse_team.data_scientists.id
    access_type  = ["READ", "DOWNLOAD", "CREATE"]
  }
}

# mri_folder_acl: { type: acl, resource: !Ref mri }
# The MRI folder inherits from the project, so the inherited ACL is copied
# down first; destroying this resource restores inheritance, unless the
# folder's other entries no longer match the project's ACL.
resource "synapse_acl_grants" "mri_folder_acl" {
  entity_id = synapse_folder.mri.id

  grant {
    principal_id = synapse_team.data_scientists.id
    access_type  = ["READ", "DOWNLOAD"]
  }
}

# synapseformation output  ->  terraform output
output "ids" {
  value = {
    data_scientists  = synapse_team.data_scientists.id
    treat_ad_project = synapse_project.treat_ad_project.id
    raw_data         = synapse_folder.raw_data.id
    imaging          = synapse_folder.imaging.id
    mri              = synapse_folder.mri.id
    pet              = synapse_folder.pet.id
  }
}
