# curator-template

A Terraform translation of synapseformation's
[`templates/curator_template.yaml`](https://github.com/Sage-Bionetworks/synapseformation/blob/main/templates/curator_template.yaml):
a schema organization, a JSON schema, and both kinds of metadata curation task.

| YAML type | Terraform |
| --- | --- |
| `schema_organization` | `resource "synapse_schema_organization"` (`grants` → `grant` blocks) |
| `json_schema` with `path: schemas/biospecimen.json` | `resource "synapse_json_schema"` with `body = file("${path.module}/schemas/biospecimen.json")` |
| `schema_binding` | `resource "synapse_schema_binding"` |
| `file_based_metadata_task` | `module "…" { source = "…/modules/file-based-metadata-task" }` |
| `record_based_metadata_task` | `module "…" { source = "…/modules/record-based-metadata-task" }` |
| `view_type_mask: FILE` | `view_types = ["FILE"]` |
| `authorization_mode: SOURCE_BENEFACTOR` | `authorization_mode = "SOURCE_BENEFACTOR"` |

Outside this repository, point the modules at GitHub:

```hcl
# Pin a release tag or commit: without ?ref, every `terraform init`
# takes whatever is on the default branch.
source = "github.com/Sage-Bionetworks/terraform-provider-synapse//modules/file-based-metadata-task?ref=v0.1.0"
```

The schema body is read with `file()` rather than written with `jsonencode()`
because `jsonencode()` sorts keys, and the order of the schema's properties is
the column order of the view and the record set.

Organization names are global across Synapse, so change `example.org` before
applying.
