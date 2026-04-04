resource "synapse_project" "example" {
  name        = "My Research Project"
  description = "Managed by Terraform"
}

output "project_id" {
  value = synapse_project.example.id
}
