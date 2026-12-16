package provider

import (
	"context"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &RecordSetResource{}
	_ resource.ResourceWithImportState    = &RecordSetResource{}
	_ resource.ResourceWithValidateConfig = &RecordSetResource{}
)

func NewRecordSetResource() resource.Resource {
	return &RecordSetResource{}
}

// RecordSetResource manages a Synapse record set whose CSV starts out with
// one column per property of a JSON schema.
type RecordSetResource struct {
	client *synapse.Client
}

type RecordSetResourceModel struct {
	ID               types.String `tfsdk:"id"`
	Name             types.String `tfsdk:"name"`
	Description      types.String `tfsdk:"description"`
	ParentID         types.String `tfsdk:"parent_id"`
	UpsertKeys       types.List   `tfsdk:"upsert_keys"`
	SchemaURI        types.String `tfsdk:"schema_uri"`
	ColumnOrder      types.List   `tfsdk:"column_order"`
	Columns          types.List   `tfsdk:"columns"`
	Etag             types.String `tfsdk:"etag"`
	DataFileHandleID types.String `tfsdk:"data_file_handle_id"`
	VersionNumber    types.Int64  `tfsdk:"version_number"`
	CreatedOn        types.String `tfsdk:"created_on"`
	CreatedBy        types.String `tfsdk:"created_by"`
}

func (r *RecordSetResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_record_set"
}

func (r *RecordSetResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepState := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Synapse record set seeded from a JSON schema, as the curator extension's " +
			"`create_record_based_metadata_task` creates it.\n\n" +
			"The record set's CSV starts with only a header row: the `upsert_keys`, then the `column_order` " +
			"columns, then the remaining schema properties in schema order. `schema_uri` and `column_order` only " +
			"shape that empty CSV. Once the record set exists its rows belong to the curators, so changing either " +
			"one later neither rewrites nor replaces it.\n\n" +
			"To validate the records against the schema, bind it with `synapse_schema_binding`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the record set.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the record set.",
				Required:            true,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description of the record set.",
				Optional:            true,
				Validators:          []validator.String{stringvalidator.LengthAtLeast(1)},
			},
			"parent_id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the folder or project that holds the record set. Changing it moves the record set.",
				Required:            true,
				Validators:          []validator.String{entityIDValidator()},
			},
			"upsert_keys": schema.ListAttribute{
				MarkdownDescription: "Columns that identify each record. They must be properties of the schema, and lead the CSV.",
				Required:            true,
				ElementType:         types.StringType,
				Validators: []validator.List{
					listvalidator.SizeAtLeast(1),
					listvalidator.UniqueValues(),
					listvalidator.ValueStringsAre(stringvalidator.LengthAtLeast(1)),
				},
			},
			"schema_uri": schema.StringAttribute{
				MarkdownDescription: "URI of the JSON schema whose properties become the CSV's columns, e.g. " +
					"`synapse_json_schema.x.uri`. Only used when the record set is created.",
				Required:   true,
				Validators: []validator.String{schemaURIValidator()},
			},
			"column_order": schema.ListAttribute{
				MarkdownDescription: "Columns to place right after the upsert keys, in this order. Every other " +
					"property follows in schema order. Only used when the record set is created.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"columns": schema.ListAttribute{
				MarkdownDescription: "The CSV header written when the record set was created.",
				Computed:            true,
				ElementType:         types.StringType,
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"etag": schema.StringAttribute{
				MarkdownDescription: "Entity tag used for optimistic concurrency control.",
				Computed:            true,
			},
			"data_file_handle_id": schema.StringAttribute{
				MarkdownDescription: "File handle of the record set's current CSV.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
			"version_number": schema.Int64Attribute{
				MarkdownDescription: "Current version of the record set.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"created_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the record set was created.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
			"created_by": schema.StringAttribute{
				MarkdownDescription: "Principal ID of the record set's creator.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
		},
	}
}

func (r *RecordSetResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *RecordSetResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var order types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("column_order"), &order)...)
	validateColumnOrderConfig(ctx, order, &resp.Diagnostics)
}

func (r *RecordSetResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data RecordSetResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	upsertKeys := stringList(ctx, data.UpsertKeys, &resp.Diagnostics)
	columnOrder := stringList(ctx, data.ColumnOrder, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	schemaURI := data.SchemaURI.ValueString()
	body, err := r.client.GetJSONSchemaBody(ctx, schemaURI)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("schema_uri"), "Error reading JSON schema "+schemaURI, err.Error())
		return
	}
	columns, err := synapse.RecordSetColumns(body, upsertKeys, columnOrder)
	if err != nil {
		resp.Diagnostics.AddError("Invalid record set columns", err.Error())
		return
	}

	entity, err := r.client.CreateRecordSet(ctx, data.Name.ValueString(), data.Description.ValueString(),
		data.ParentID.ValueString(), upsertKeys, columns)
	if err != nil {
		resp.Diagnostics.AddError("Error creating Synapse record set", err.Error())
		return
	}

	recordSetToState(entity, &data)
	data.Columns = listOfStrings(columns)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *RecordSetResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data RecordSetResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	entity, err := r.client.GetEntity(ctx, data.ID.ValueString())
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading Synapse record set", err.Error())
		return
	}
	if entity.ConcreteType != synapse.RecordSetConcreteType {
		resp.Diagnostics.AddError("Not a record set", data.ID.ValueString()+" is a "+entity.ConcreteType+".")
		return
	}

	recordSetToState(entity, &data)
	if data.Columns.IsNull() || data.Columns.IsUnknown() {
		data.Columns = types.ListNull(types.StringType)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *RecordSetResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state RecordSetResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	upsertKeys := stringList(ctx, plan.UpsertKeys, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	plan.ID = state.ID
	plan.Columns = state.Columns
	metadataChanged := !plan.Name.Equal(state.Name) || !plan.Description.Equal(state.Description) ||
		!plan.ParentID.Equal(state.ParentID) || !plan.UpsertKeys.Equal(state.UpsertKeys)
	if !metadataChanged {
		// Only schema_uri or column_order changed: they only shaped the CSV at
		// creation, so there is nothing to send.
		plan.Etag = state.Etag
		plan.DataFileHandleID = state.DataFileHandleID
		plan.VersionNumber = state.VersionNumber
		plan.CreatedOn = state.CreatedOn
		plan.CreatedBy = state.CreatedBy
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}

	keys := make([]interface{}, len(upsertKeys))
	for i, k := range upsertKeys {
		keys[i] = k
	}
	entity, err := r.client.UpdateEntity(ctx, state.ID.ValueString(), func(fields map[string]interface{}) {
		fields["name"] = plan.Name.ValueString()
		synapse.SetEntityField(fields, "description", plan.Description.ValueString())
		fields["parentId"] = plan.ParentID.ValueString()
		fields["upsertKey"] = keys
	})
	if err != nil {
		resp.Diagnostics.AddError("Error updating Synapse record set", err.Error())
		return
	}

	recordSetToState(entity, &plan)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *RecordSetResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data RecordSetResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteEntity(ctx, data.ID.ValueString()); err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting Synapse record set", err.Error())
	}
}

// ImportState imports a record set by Synapse ID. schema_uri is taken from
// the schema bound to the record set, if any; column_order and columns are
// not known, since they only shaped the CSV when it was created.
func (r *RecordSetResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !checkImportID(req.ID, importBySynapseID, synapse.ValidateEntityID, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	binding, err := r.client.GetJSONSchemaBinding(ctx, req.ID)
	switch {
	case err == nil:
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("schema_uri"), binding.JSONSchemaVersionInfo.ID)...)
	case !synapse.IsNotFound(err):
		resp.Diagnostics.AddError("Error reading the schema bound to "+req.ID, err.Error())
	}
}

func recordSetToState(e *synapse.Entity, m *RecordSetResourceModel) {
	m.ID = types.StringValue(e.ID)
	m.Name = types.StringValue(e.Name)
	m.Description = stringOrNull(e.Description)
	m.ParentID = types.StringValue(e.ParentID)
	m.UpsertKeys = listOfStrings(e.UpsertKey)
	m.Etag = types.StringValue(e.Etag)
	m.DataFileHandleID = types.StringValue(e.DataFileHandleID)
	m.VersionNumber = types.Int64Value(e.VersionNumber)
	m.CreatedOn = types.StringValue(e.CreatedOn)
	m.CreatedBy = types.StringValue(e.CreatedBy)
}

// validateColumnOrderConfig checks a configured column_order for empty and
// duplicate names, when it is known.
func validateColumnOrderConfig(ctx context.Context, order types.List, diags *diag.Diagnostics) {
	if order.IsNull() || order.IsUnknown() {
		return
	}
	var names []types.String
	if d := order.ElementsAs(ctx, &names, false); d.HasError() {
		return
	}
	values := make([]string, 0, len(names))
	for _, n := range names {
		if n.IsUnknown() {
			return
		}
		values = append(values, n.ValueString())
	}
	if err := synapse.ValidateColumnOrder(values); err != nil {
		diags.AddAttributeError(path.Root("column_order"), "Invalid column_order", err.Error())
	}
}
