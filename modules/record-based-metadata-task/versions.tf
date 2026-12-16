terraform {
  # Works with Terraform and OpenTofu.
  required_version = ">= 1.3"

  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}
