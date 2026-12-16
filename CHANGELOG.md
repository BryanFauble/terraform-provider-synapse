## 0.1.0 (Unreleased)

FEATURES:

* **New resource:** `synapse_acl_grants` grants permissions to specific principals on a project or folder without taking over the rest of its ACL. An inheriting entity's ACL is copied down first, and destroying the resource restores inheritance (synapseformation's `acl` semantics) if the entity's other entries still match the ACL it would inherit; otherwise the local ACL is kept, without the resource's principals, and a warning says why. Principals can be numeric IDs, `PUBLIC` or `AUTHENTICATED_USERS`.
* **New resource:** `synapse_schema_organization` manages a JSON schema organization and grants on its ACL.
* **New resource:** `synapse_json_schema` registers a version of a JSON schema. Changing the body without bumping the version is rejected at plan time.
* **New resource:** `synapse_schema_binding` binds a JSON schema to a project, folder or record set.
* **New resource:** `synapse_record_set` creates a record set whose CSV header comes from a schema's properties, upsert keys first.
* **New resource:** `synapse_schema_entity_view` creates an entity view of a folder with one column per schema property.
* **New resource:** `synapse_curation_task` manages file-based and record-based metadata curation tasks.
* **New modules:** `modules/file-based-metadata-task` and `modules/record-based-metadata-task`, the Terraform equivalents of the Synapse Python client's `create_file_based_metadata_task` and `create_record_based_metadata_task`.
* `synapse_team`: new `can_public_join` attribute.
* `synapse_folder`: new `description` attribute.
* Provider: new `staging` attribute (or `SYNAPSE_STAGING=1`) to work against Synapse staging, and `repo_endpoint` / `file_endpoint` overrides. The auth token can also come from `~/.synapseConfig`.
* Provider: throttled and unavailable Synapse responses are retried with backoff.
* Examples translating synapseformation's example and curator templates.

BUG FIXES:

* `synapse_team`: updating a team sent `PUT /team/{id}`, which Synapse does not support; it now sends `PUT /team`.
* `synapse_folder`: changing `parent_id` destroyed and recreated the folder, deleting everything in it. The folder is now moved in place.
* `synapse_folder`: an update sent only the fields the provider manages, clearing the rest of the entity (such as its description). Updates now read the folder first and change only the managed fields.
* `synapse_acl`: destroying it took any 403 from deleting the ACL to mean the entity was a project and reset the ACL to only the caller, even on a folder. Projects are now recognised by their type, and a folder whose ACL cannot be deleted fails the destroy with its ACL unchanged.
