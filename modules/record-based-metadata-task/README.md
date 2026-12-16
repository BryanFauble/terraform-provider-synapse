# record-based-metadata-task

Sets up record-based metadata curation in a Synapse folder: what
synapseformation's `record_based_metadata_task` type and the Synapse Python
client's `create_record_based_metadata_task` do, as Terraform resources that
can be planned, updated and destroyed.

It creates:

1. a `synapse_record_set` whose CSV has a header row with one column per schema
   property: the upsert keys first, then `column_order`, then the rest;
2. a `synapse_schema_binding` that binds the schema to the record set (unless
   `bind_schema_to_record_set = false`);
3. a record-based `synapse_curation_task` pointing at the record set.

The schema only shapes the empty CSV. Once the record set exists its rows
belong to the curators, so later schema changes rebind it but never rewrite or
replace it.

No Grid is created: curators open grid sessions from the task (the curator
extension of the Synapse Python client stops creating one in version 5).

## Usage

```hcl
module "biospecimen_metadata" {
  # Pin a release tag or commit: without ?ref, every `terraform init`
  # takes whatever is on the default branch.
  source = "github.com/Sage-Bionetworks/terraform-provider-synapse//modules/record-based-metadata-task?ref=v0.1.0"

  folder_id              = synapse_folder.biospecimen_records.id
  record_set_name        = "Biospecimen records"
  record_set_description = "One row per biospecimen"
  curation_task_name     = "BiospecimenRecords"
  upsert_keys            = ["specimenID"]
  instructions           = "Fill in one row for every specimen collected."
  schema_uri             = synapse_json_schema.biospecimen.uri
  assignee_principal_id  = synapse_team.curators.id
}
```

## Inputs

| Name | Description | Default |
| --- | --- | --- |
| `folder_id` | Folder the record set is created in. | required |
| `record_set_name` | Name of the record set. | required |
| `record_set_description` | Description of the record set. | `null` |
| `curation_task_name` | Curation task name (its data type); one per name per project. | required |
| `upsert_keys` | Columns that identify each record; must be schema properties. | required |
| `instructions` | Instructions for curators. | required |
| `schema_uri` | Schema whose properties become the CSV columns. | required |
| `bind_schema_to_record_set` | Bind the schema to the record set. | `true` |
| `enable_derived_annotations` | Let Synapse derive annotations from the schema. | `false` |
| `column_order` | Columns to place right after the upsert keys. | `null` |
| `assignee_principal_id` | Team or user the task is assigned to. | `null` |
| `authorization_mode` | `SESSION_OWNER` or `SOURCE_BENEFACTOR`. | `null` |

## Outputs

| Name | Description |
| --- | --- |
| `record_set_id` | Synapse ID of the record set. |
| `curation_task_id` | ID of the curation task. |
| `schema_binding_id` | ID of the record set's schema binding, or `null`. |
| `columns` | Columns of the record set's CSV, in order. |
