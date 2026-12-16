# file-based-metadata-task

Sets up file-based metadata curation for a Synapse folder: what
synapseformation's `file_based_metadata_task` type and the Synapse Python
client's `create_file_based_metadata_task` do, as Terraform resources that can
be planned, updated and destroyed.

It creates:

1. a `synapse_schema_binding` that binds `schema_uri` to the folder (unless
   `bind_schema_to_folder = false`, in which case the folder must already have
   a schema bound);
2. a `synapse_schema_entity_view` of the folder with one column per schema
   property, plus the default view columns, with `name` and `id` first and then
   `column_order`;
3. a file-based `synapse_curation_task` pointing at the folder and the view.

A new schema, `view_types` or `column_order` recreates the view. The view holds
no data of its own, since the annotations live on the files.

## Usage

```hcl
module "raw_data_annotation" {
  # Pin a release tag or commit: without ?ref, every `terraform init`
  # takes whatever is on the default branch.
  source = "github.com/Sage-Bionetworks/terraform-provider-synapse//modules/file-based-metadata-task?ref=v0.1.0"

  folder_id             = synapse_folder.raw_data.id
  curation_task_name    = "RawDataFiles"
  instructions          = "Annotate each uploaded file with its biospecimen details."
  schema_uri            = synapse_json_schema.biospecimen.uri
  entity_view_name      = "Raw Data metadata"
  column_order          = ["specimenID", "individualID"]
  assignee_principal_id = synapse_team.curators.id
  authorization_mode    = "SOURCE_BENEFACTOR"
}
```

## Inputs

| Name | Description | Default |
| --- | --- | --- |
| `folder_id` | Folder files are uploaded to and annotated in. | required |
| `curation_task_name` | Curation task name (its data type); one per name per project. | required |
| `instructions` | Instructions for curators. | required |
| `schema_uri` | Schema to bind to the folder and build the view's columns from. | `null` |
| `bind_schema_to_folder` | Bind `schema_uri` to the folder. Set `false` to use the folder's existing binding. | `true` |
| `enable_derived_annotations` | Let Synapse derive annotations from the schema. | `false` |
| `entity_view_name` | Name of the file view. | `"JSON Schema view"` |
| `view_types` | Entity types the view shows. | `["FILE"]` |
| `column_order` | Columns to place right after `name` and `id`. | `null` |
| `assignee_principal_id` | Team or user the task is assigned to. | `null` |
| `authorization_mode` | `SESSION_OWNER` or `SOURCE_BENEFACTOR`. | `null` |

`bind_schema_to_folder` is a separate flag rather than "bind if `schema_uri` is
set" because `count` cannot depend on a value that is only known after apply,
such as the URI of a `synapse_json_schema` created in the same configuration.

## Outputs

| Name | Description |
| --- | --- |
| `entity_view_id` | Synapse ID of the file view. |
| `curation_task_id` | ID of the curation task. |
| `schema_binding_id` | ID of the folder's schema binding, or `null`. |
| `columns` | Column names of the view, in order. |
