# Terraform Provider for Synapse.org

A [Terraform](https://www.terraform.io) provider for managing [Synapse.org](https://www.synapse.org) resources as infrastructure as code.

Synapse is a collaborative data platform for biomedical research, maintained by [Sage Bionetworks](https://sagebionetworks.org). This provider lets you manage Synapse projects, folders, teams, and permissions declaratively.

## Requirements

- [Terraform](https://developer.hashicorp.com/terraform/downloads) >= 1.0
- [Go](https://golang.org/doc/install) >= 1.24 (for development)
- A [Synapse personal access token](https://www.synapse.org/#!PersonalAccessTokens:)

## Authentication

Set your Synapse personal access token via environment variable (recommended):

```shell
export SYNAPSE_AUTH_TOKEN="your-token-here"
```

Or configure it directly in the provider block (use a variable, never hardcode):

```hcl
provider "synapse" {
  auth_token = var.synapse_auth_token
}
```

## Usage

```hcl
terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

provider "synapse" {}

resource "synapse_project" "my_project" {
  name        = "My Research Project"
  description = "Managed by Terraform"
}

output "project_id" {
  value = synapse_project.my_project.id
}
```

## Resources

| Resource | Description |
|---|---|
| `synapse_project` | A Synapse Project (top-level container) |

## Building the Provider

```shell
git clone https://github.com/Sage-Bionetworks/terraform-provider-synapse
cd terraform-provider-synapse
go install
```

## Running Acceptance Tests

Acceptance tests create real resources in Synapse and require a valid auth token:

```shell
export SYNAPSE_AUTH_TOKEN="your-token-here"
make testacc
```

Or run a specific test:

```shell
TF_ACC=1 go test ./internal/provider/ -run TestAccProjectResource -v
```

## Development

To add a new dependency:

```shell
go get github.com/author/dependency
go mod tidy
```

To regenerate documentation:

```shell
make generate
```

## Importing Existing Resources

Resources created outside Terraform can be imported using their Synapse ID:

```shell
terraform import synapse_project.example syn12345678
```
