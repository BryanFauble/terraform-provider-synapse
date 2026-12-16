package provider

import (
	"context"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &FolderResource{}
var _ resource.ResourceWithImportState = &FolderResource{}

func NewFolderResource() resource.Resource {
	return &FolderResource{}
}

// FolderResource manages a Synapse Folder entity.
type FolderResource struct {
	client *synapse.Client
}

// FolderResourceModel describes the resource data model.
type FolderResourceModel struct {
	ID          types.String `tfsdk:"id"`
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	ParentID    types.String `tfsdk:"parent_id"`
	Etag        types.String `tfsdk:"etag"`
	CreatedOn   types.String `tfsdk:"created_on"`
	ModifiedOn  types.String `tfsdk:"modified_on"`
	CreatedBy   types.String `tfsdk:"created_by"`
	ModifiedBy  types.String `tfsdk:"modified_by"`
}

func (r *FolderResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_folder"
}

func (r *FolderResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Synapse Folder. Folders must have a parent, which can be a `synapse_project` or another `synapse_folder`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the folder (e.g. `syn12345678`).",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the folder.",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description of the folder.",
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"parent_id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the parent entity — either a `synapse_project` or a `synapse_folder`. " +
					"Changing it moves the folder, with everything in it, to the new parent.",
				Required:   true,
				Validators: []validator.String{entityIDValidator()},
			},
			"etag": schema.StringAttribute{
				MarkdownDescription: "Entity tag used for optimistic concurrency control.",
				Computed:            true,
			},
			"created_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the folder was created.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"modified_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the folder was last modified.",
				Computed:            true,
			},
			"created_by": schema.StringAttribute{
				MarkdownDescription: "Synapse principal ID of the folder creator.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"modified_by": schema.StringAttribute{
				MarkdownDescription: "Synapse principal ID of the last modifier.",
				Computed:            true,
			},
		},
	}
}

func (r *FolderResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *FolderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data FolderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	folder, err := r.client.CreateFolder(ctx, data.Name.ValueString(), data.Description.ValueString(), data.ParentID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error creating Synapse folder", err.Error())
		return
	}

	folderToState(folder, &data)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *FolderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data FolderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	folder, err := r.client.GetFolder(ctx, data.ID.ValueString())
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading Synapse folder", err.Error())
		return
	}

	folderToState(folder, &data)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *FolderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan FolderResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state FolderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	folder, err := r.client.UpdateFolder(
		ctx,
		state.ID.ValueString(),
		state.Etag.ValueString(),
		plan.Name.ValueString(),
		plan.Description.ValueString(),
		plan.ParentID.ValueString(),
	)
	if err != nil {
		resp.Diagnostics.AddError("Error updating Synapse folder", err.Error())
		return
	}

	folderToState(folder, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *FolderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data FolderResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.client.DeleteFolder(ctx, data.ID.ValueString())
	if err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting Synapse folder", err.Error())
	}
}

func (r *FolderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !checkImportID(req.ID, importBySynapseID, synapse.ValidateEntityID, &resp.Diagnostics) {
		return
	}
	var data FolderResourceModel
	data.ID = types.StringValue(req.ID)

	folder, err := r.client.GetFolder(ctx, req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Error importing Synapse folder", err.Error())
		return
	}

	folderToState(folder, &data)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func folderToState(f *synapse.Folder, m *FolderResourceModel) {
	m.ID = types.StringValue(f.ID)
	m.Name = types.StringValue(f.Name)
	m.Description = stringOrNull(f.Description)
	m.ParentID = types.StringValue(f.ParentID)
	m.Etag = types.StringValue(f.Etag)
	m.CreatedOn = types.StringValue(f.CreatedOn)
	m.ModifiedOn = types.StringValue(f.ModifiedOn)
	m.CreatedBy = types.StringValue(f.CreatedBy)
	m.ModifiedBy = types.StringValue(f.ModifiedBy)
}
