terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

# The auth token can also come from the SYNAPSE_AUTH_TOKEN environment
# variable, or from authtoken in the [authentication] section of
# ~/.synapseConfig.
provider "synapse" {
  auth_token = var.synapse_auth_token

  # Work against Synapse staging (https://staging.synapse.org) instead of
  # production; SYNAPSE_STAGING=1 does the same. Staging is a copy of
  # production, so keep the state of staging and production apart.
  staging = var.use_staging
}

variable "synapse_auth_token" {
  description = "Synapse personal access token"
  type        = string
  sensitive   = true
  default     = null
}

variable "use_staging" {
  description = "Use Synapse staging instead of production"
  type        = bool
  default     = false
}
