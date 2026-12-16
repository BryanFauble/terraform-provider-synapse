package provider

import (
	"context"
	"fmt"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework-validators/resourcevalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                     = &CurationTaskResource{}
	_ resource.ResourceWithImportState      = &CurationTaskResource{}
	_ resource.ResourceWithConfigValidators = &CurationTaskResource{}
)

// Authorization modes a curation task can suggest for its grid sessions.
var authorizationModes = []string{"SESSION_OWNER", "SOURCE_BENEFACTOR"}

func NewCurationTaskResource() resource.Resource {
	return &CurationTaskResource{}
}

// CurationTaskResource manages a file-based or record-based metadata
// curation task.
type CurationTaskResource struct {
	client *synapse.Client
}

type CurationTaskResourceModel struct {
	ID                  types.String          `tfsdk:"id"`
	DataType            types.String          `tfsdk:"data_type"`
	Instructions        types.String          `tfsdk:"instructions"`
	AssigneePrincipalID types.String          `tfsdk:"assignee_principal_id"`
	ProjectID           types.String          `tfsdk:"project_id"`
	FileBased           *FileBasedTaskModel   `tfsdk:"file_based"`
	RecordBased         *RecordBasedTaskModel `tfsdk:"record_based"`
	CreatedOn           types.String          `tfsdk:"created_on"`
	CreatedBy           types.String          `tfsdk:"created_by"`
}

// FileBasedTaskModel holds the properties of a file-based metadata task.
type FileBasedTaskModel struct {
	UploadFolderID             types.String `tfsdk:"upload_folder_id"`
	FileViewID                 types.String `tfsdk:"file_view_id"`
	SuggestedAuthorizationMode types.String `tfsdk:"suggested_authorization_mode"`
}

// RecordBasedTaskModel holds the properties of a record-based metadata task.
type RecordBasedTaskModel struct {
	RecordSetID                types.String `tfsdk:"record_set_id"`
	SuggestedAuthorizationMode types.String `tfsdk:"suggested_authorization_mode"`
}

func (r *CurationTaskResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_curation_task"
}

// replaceIfKindChanges replaces the task when its properties object goes from
// set to unset or back, that is, when the task switches between file-based
// and record-based.
func replaceIfKindChanges() planmodifier.Object {
	return objectplanmodifier.RequiresReplaceIf(
		func(ctx context.Context, req planmodifier.ObjectRequest, resp *objectplanmodifier.RequiresReplaceIfFuncResponse) {
			resp.RequiresReplace = req.StateValue.IsNull() != req.PlanValue.IsNull()
		},
		"Switching between file_based and record_based replaces the task.",
		"Switching between `file_based` and `record_based` replaces the task.",
	)
}

func authorizationModeAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		MarkdownDescription: "Who may open the curation grid sessions for this task: `SESSION_OWNER` (only the " +
			"session's owner) or `SOURCE_BENEFACTOR` (anyone who can edit the data being curated). Unset leaves the " +
			"choice to the client. Changing it resets the task's active session.",
		Optional:   true,
		Validators: []validator.String{stringvalidator.OneOf(authorizationModes...)},
	}
}

func (r *CurationTaskResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepState := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Synapse metadata curation task, which tells data contributors how data of one " +
			"type should be added to a project and curated.\n\n" +
			"Set exactly one of `file_based` (annotate files uploaded to a folder, shown in a " +
			"`synapse_schema_entity_view`) or `record_based` (fill in the rows of a `synapse_record_set`). " +
			"Synapse allows one task per `data_type` in a project, so a new `data_type` deletes the old task " +
			"before creating the new one. Deleting a task leaves its view or record set alone.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Numeric ID of the task.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
			"data_type": schema.StringAttribute{
				MarkdownDescription: "Name of the kind of data the task curates (the curator extension's " +
					"`curation_task_name`). Unique within the project.",
				Required:      true,
				Validators:    []validator.String{stringvalidator.LengthAtLeast(1)},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"instructions": schema.StringAttribute{
				MarkdownDescription: "Instructions for the data contributors.",
				Required:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"assignee_principal_id": schema.StringAttribute{
				MarkdownDescription: "Team or user the task is assigned to. Team members can all join grid sessions " +
					"their team owns. Unset leaves the task unassigned.",
				Optional:   true,
				Validators: []validator.String{numericIDValidator("principal")},
			},
			"project_id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the project the task belongs to. Defaults to the project that " +
					"contains `file_based.upload_folder_id` or `record_based.record_set_id`.",
				Optional:   true,
				Computed:   true,
				Validators: []validator.String{entityIDValidator()},
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
			},
			"file_based": schema.SingleNestedAttribute{
				MarkdownDescription: "Makes this a file-based metadata task: contributors upload files to a folder " +
					"and annotate them in a view.",
				Optional:      true,
				PlanModifiers: []planmodifier.Object{replaceIfKindChanges()},
				Attributes: map[string]schema.Attribute{
					"upload_folder_id": schema.StringAttribute{
						MarkdownDescription: "Synapse ID of the folder files are uploaded to. Changing it replaces the task.",
						Required:            true,
						PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
						Validators:          []validator.String{entityIDValidator()},
					},
					"file_view_id": schema.StringAttribute{
						MarkdownDescription: "Synapse ID of the view the files are annotated in, e.g. `synapse_schema_entity_view.x.id`.",
						Required:            true,
						Validators:          []validator.String{entityIDValidator()},
					},
					"suggested_authorization_mode": authorizationModeAttribute(),
				},
			},
			"record_based": schema.SingleNestedAttribute{
				MarkdownDescription: "Makes this a record-based metadata task: contributors fill in the rows of a record set.",
				Optional:            true,
				PlanModifiers:       []planmodifier.Object{replaceIfKindChanges()},
				Attributes: map[string]schema.Attribute{
					"record_set_id": schema.StringAttribute{
						MarkdownDescription: "Synapse ID of the record set, e.g. `synapse_record_set.x.id`.",
						Required:            true,
						Validators:          []validator.String{entityIDValidator()},
					},
					"suggested_authorization_mode": authorizationModeAttribute(),
				},
			},
			"created_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the task was created.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
			"created_by": schema.StringAttribute{
				MarkdownDescription: "Principal ID of the task's creator.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
		},
	}
}

func (r *CurationTaskResource) ConfigValidators(ctx context.Context) []resource.ConfigValidator {
	return []resource.ConfigValidator{
		resourcevalidator.ExactlyOneOf(path.MatchRoot("file_based"), path.MatchRoot("record_based")),
	}
}

func (r *CurationTaskResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

// taskProperties builds the API properties of the configured kind of task.
func taskProperties(m *CurationTaskResourceModel) *synapse.CurationTaskProperties {
	if m.FileBased != nil {
		return &synapse.CurationTaskProperties{
			ConcreteType:               synapse.FileBasedMetadataTaskType,
			UploadFolderID:             m.FileBased.UploadFolderID.ValueString(),
			FileViewID:                 m.FileBased.FileViewID.ValueString(),
			SuggestedAuthorizationMode: m.FileBased.SuggestedAuthorizationMode.ValueString(),
		}
	}
	if m.RecordBased != nil {
		return &synapse.CurationTaskProperties{
			ConcreteType:               synapse.RecordBasedMetadataTaskType,
			RecordSetID:                m.RecordBased.RecordSetID.ValueString(),
			SuggestedAuthorizationMode: m.RecordBased.SuggestedAuthorizationMode.ValueString(),
		}
	}
	return nil
}

func (r *CurationTaskResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data CurationTaskResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	props := taskProperties(&data)
	if props == nil {
		resp.Diagnostics.AddError("Missing task properties", "Set file_based or record_based.")
		return
	}

	projectID := data.ProjectID.ValueString()
	if data.ProjectID.IsUnknown() || projectID == "" {
		source := props.UploadFolderID + props.RecordSetID
		id, err := r.client.ProjectIDOf(ctx, source)
		if err != nil {
			resp.Diagnostics.AddError("Error finding the project of "+source, err.Error())
			return
		}
		projectID = id
	}

	dataType := data.DataType.ValueString()
	existing, err := r.client.ListCurationTasks(ctx, projectID)
	if err != nil {
		resp.Diagnostics.AddError("Error listing the curation tasks of "+projectID, err.Error())
		return
	}
	for _, t := range existing {
		if t.DataType == dataType {
			resp.Diagnostics.AddAttributeError(path.Root("data_type"), "Curation task already exists",
				fmt.Sprintf("Project %s already has curation task %s for data type %q, and Synapse allows one task per "+
					"data type in a project. To manage it with Terraform, import it: terraform import <address> %s",
					projectID, t.TaskID, dataType, t.TaskID))
			return
		}
	}

	task, err := r.client.CreateCurationTask(ctx, &synapse.CurationTask{
		DataType:            dataType,
		ProjectID:           projectID,
		Instructions:        data.Instructions.ValueString(),
		AssigneePrincipalID: synapse.FlexString(data.AssigneePrincipalID.ValueString()),
		TaskProperties:      props,
	})
	if err != nil {
		resp.Diagnostics.AddError("Error creating Synapse curation task", err.Error())
		return
	}

	resp.Diagnostics.Append(curationTaskToState(task, &data)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *CurationTaskResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data CurationTaskResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	task, err := r.client.GetCurationTask(ctx, data.ID.ValueString())
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading Synapse curation task", err.Error())
		return
	}

	resp.Diagnostics.Append(curationTaskToState(task, &data)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *CurationTaskResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state CurationTaskResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	props := taskProperties(&plan)
	if props == nil {
		resp.Diagnostics.AddError("Missing task properties", "Set file_based or record_based.")
		return
	}

	task, err := r.client.UpdateCurationTask(ctx, state.ID.ValueString(), func(fields map[string]interface{}) {
		fields["instructions"] = plan.Instructions.ValueString()
		synapse.SetEntityField(fields, "assigneePrincipalId", plan.AssigneePrincipalID.ValueString())

		// Merge into the existing properties to keep fields this provider
		// does not manage.
		existing, _ := fields["taskProperties"].(map[string]interface{})
		if existing == nil || existing["concreteType"] != props.ConcreteType {
			existing = map[string]interface{}{}
		}
		existing["concreteType"] = props.ConcreteType
		synapse.SetEntityField(existing, "uploadFolderId", props.UploadFolderID)
		synapse.SetEntityField(existing, "fileViewId", props.FileViewID)
		synapse.SetEntityField(existing, "recordSetId", props.RecordSetID)
		synapse.SetEntityField(existing, "suggestedAuthorizationMode", props.SuggestedAuthorizationMode)
		fields["taskProperties"] = existing
	})
	if err != nil {
		resp.Diagnostics.AddError("Error updating Synapse curation task", err.Error())
		return
	}

	resp.Diagnostics.Append(curationTaskToState(task, &plan)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *CurationTaskResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data CurationTaskResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteCurationTask(ctx, data.ID.ValueString()); err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting Synapse curation task", err.Error())
	}
}

func (r *CurationTaskResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !checkImportID(req.ID, "its numeric task ID, such as 1234", numericID("curation task"), &resp.Diagnostics) {
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func curationTaskToState(t *synapse.CurationTask, m *CurationTaskResourceModel) (diags diag.Diagnostics) {
	m.ID = types.StringValue(t.TaskID.String())
	m.DataType = types.StringValue(t.DataType)
	m.Instructions = types.StringValue(t.Instructions)
	m.AssigneePrincipalID = stringOrNull(t.AssigneePrincipalID.String())
	m.ProjectID = types.StringValue(t.ProjectID)
	m.CreatedOn = types.StringValue(t.CreatedOn)
	m.CreatedBy = types.StringValue(t.CreatedBy.String())

	m.FileBased, m.RecordBased = nil, nil
	p := t.TaskProperties
	switch {
	case p == nil:
		diags.AddWarning("Curation task has no properties",
			fmt.Sprintf("Task %s has no taskProperties; it was probably created before Synapse added them. "+
				"Consider deleting and recreating it.", t.TaskID))
	case p.ConcreteType == synapse.FileBasedMetadataTaskType:
		m.FileBased = &FileBasedTaskModel{
			UploadFolderID:             types.StringValue(p.UploadFolderID),
			FileViewID:                 types.StringValue(p.FileViewID),
			SuggestedAuthorizationMode: stringOrNull(p.SuggestedAuthorizationMode),
		}
	case p.ConcreteType == synapse.RecordBasedMetadataTaskType:
		m.RecordBased = &RecordBasedTaskModel{
			RecordSetID:                types.StringValue(p.RecordSetID),
			SuggestedAuthorizationMode: stringOrNull(p.SuggestedAuthorizationMode),
		}
	default:
		diags.AddWarning("Unsupported curation task kind",
			fmt.Sprintf("Task %s has properties of type %s, which this provider does not manage.", t.TaskID, p.ConcreteType))
	}
	return diags
}
