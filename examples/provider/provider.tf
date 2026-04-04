terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

# Auth token can also be set via SYNAPSE_AUTH_TOKEN environment variable
provider "synapse" {
  auth_token = var.synapse_auth_token
}

variable "synapse_auth_token" {
  description = "Synapse personal access token"
  type        = string
  sensitive   = true
}
