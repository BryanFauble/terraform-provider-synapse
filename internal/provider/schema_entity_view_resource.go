package provider

import (
	"context"
	"fmt"
	"sort"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &SchemaEntityViewResource{}
	_ resource.ResourceWithImportState    = &SchemaEntityViewResource{}
	_ resource.ResourceWithValidateConfig = &SchemaEntityViewResource{}
)

func NewSchemaEntityViewResource() resource.Resource {
	return &SchemaEntityViewResource{}
}

// SchemaEntityViewResource manages an entity view of a folder or project with
// one column per property of a JSON schema.
type SchemaEntityViewResource struct {
	client *synapse.Client
}

type SchemaEntityViewResourceModel struct {
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	ParentID     types.String `tfsdk:"parent_id"`
	ViewTypes    types.Set    `tfsdk:"view_types"`
	ColumnOrder  types.List   `tfsdk:"column_order"`
	SchemaURI    types.String `tfsdk:"schema_uri"`
	ViewTypeMask types.Int64  `tfsdk:"view_type_mask"`
	Columns      types.List   `tfsdk:"columns"`
	Etag         types.String `tfsdk:"etag"`
	CreatedOn    types.String `tfsdk:"created_on"`
	CreatedBy    types.String `tfsdk:"created_by"`
}

func (r *SchemaEntityViewResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schema_entity_view"
}

func (r *SchemaEntityViewResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	keepState := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an entity view of a folder or project with one column per property of a JSON " +
			"schema, the file view the curator extension's `create_file_based_metadata_task` builds.\n\n" +
			"The view's scope is `parent_id`. Its columns are `name` and `id`, then the `column_order` columns, then " +
			"the schema's properties in schema order, then Synapse's default view columns. The columns are fixed " +
			"when the view is created, so a new `schema_uri`, `view_types` or `column_order` replaces the view. The " +
			"view holds no data of its own: the annotations live on the files.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the view.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the view.",
				Required:            true,
			},
			"parent_id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the folder or project the view is in and shows.",
				Required:            true,
				PlanModifiers:       replace,
				Validators:          []validator.String{entityIDValidator()},
			},
			"view_types": schema.SetAttribute{
				MarkdownDescription: "Entity types the view shows. Defaults to `[\"FILE\"]`.",
				Optional:            true,
				Computed:            true,
				ElementType:         types.StringType,
				Default:             setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{types.StringValue("FILE")})),
				PlanModifiers:       []planmodifier.Set{setplanmodifier.RequiresReplace()},
				Validators: []validator.Set{
					setvalidator.SizeAtLeast(1),
					setvalidator.ValueStringsAre(stringvalidator.OneOf(synapse.ViewTypeNames()...)),
				},
			},
			"column_order": schema.ListAttribute{
				MarkdownDescription: "Columns to place right after `name` and `id`, in this order. They can be schema " +
					"properties or default view columns such as `createdOn`.",
				Optional:      true,
				ElementType:   types.StringType,
				PlanModifiers: []planmodifier.List{listplanmodifier.RequiresReplace()},
			},
			"schema_uri": schema.StringAttribute{
				MarkdownDescription: "URI of the JSON schema to make columns from. If unset, the schema bound to " +
					"`parent_id` is used; it must then be bound before the view is created (use `depends_on` on the " +
					"`synapse_schema_binding`).",
				Optional:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{schemaURIValidator()},
			},
			"view_type_mask": schema.Int64Attribute{
				MarkdownDescription: "The view's `viewTypeMask`, combining `view_types`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"columns": schema.ListAttribute{
				MarkdownDescription: "Names of the view's columns, in order.",
				Computed:            true,
				ElementType:         types.StringType,
				PlanModifiers:       []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"etag": schema.StringAttribute{
				MarkdownDescription: "Entity tag used for optimistic concurrency control.",
				Computed:            true,
			},
			"created_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the view was created.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
			"created_by": schema.StringAttribute{
				MarkdownDescription: "Principal ID of the view's creator.",
				Computed:            true,
				PlanModifiers:       keepState,
			},
		},
	}
}

func (r *SchemaEntityViewResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *SchemaEntityViewResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var order types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("column_order"), &order)...)
	validateColumnOrderConfig(ctx, order, &resp.Diagnostics)
}

// schemaBodyForView returns the schema the view's columns come from: schemaURI
// if set, otherwise the schema bound to the parent.
func (r *SchemaEntityViewResource) schemaBodyForView(ctx context.Context, parentID, schemaURI string) ([]byte, error) {
	if schemaURI == "" {
		binding, err := r.client.GetJSONSchemaBinding(ctx, parentID)
		if synapse.IsNotFound(err) {
			return nil, fmt.Errorf("no JSON schema is bound to %s: set schema_uri, or bind a schema with synapse_schema_binding "+
				"and make this view depend on it", parentID)
		}
		if err != nil {
			return nil, fmt.Errorf("reading the schema bound to %s: %w", parentID, err)
		}
		schemaURI = binding.JSONSchemaVersionInfo.ID
	}
	body, err := r.client.GetJSONSchemaBody(ctx, schemaURI)
	if err != nil {
		return nil, fmt.Errorf("reading JSON schema %s: %w", schemaURI, err)
	}
	return body, nil
}

func (r *SchemaEntityViewResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data SchemaEntityViewResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	viewTypes := stringSet(ctx, data.ViewTypes, &resp.Diagnostics)
	columnOrder := stringList(ctx, data.ColumnOrder, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	mask, err := synapse.ViewTypeMask(viewTypes)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("view_types"), "Invalid view_types", err.Error())
		return
	}

	parentID := data.ParentID.ValueString()
	parent, err := r.client.GetEntity(ctx, parentID)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("parent_id"), "Error reading "+parentID, err.Error())
		return
	}
	if parent.ConcreteType != synapse.ProjectConcreteType && parent.ConcreteType != synapse.FolderConcreteType {
		resp.Diagnostics.AddAttributeError(path.Root("parent_id"), "Invalid parent",
			fmt.Sprintf("A schema entity view can only show a folder or a project, but %s is a %s.", parentID, parent.ConcreteType))
		return
	}

	body, err := r.schemaBodyForView(ctx, parentID, data.SchemaURI.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Error finding the view's JSON schema", err.Error())
		return
	}

	view, columns, err := r.client.CreateSchemaView(ctx, data.Name.ValueString(), parentID, mask, body, columnOrder)
	if err != nil {
		resp.Diagnostics.AddError("Error creating Synapse entity view", err.Error())
		return
	}

	schemaViewToState(view, &data)
	data.Columns = listOfStrings(columns)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SchemaEntityViewResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data SchemaEntityViewResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	id := data.ID.ValueString()
	view, err := r.client.GetEntity(ctx, id)
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading Synapse entity view", err.Error())
		return
	}
	if view.ConcreteType != synapse.EntityViewConcreteType {
		resp.Diagnostics.AddError("Not an entity view", id+" is a "+view.ConcreteType+".")
		return
	}
	columns, err := r.client.GetEntityColumnNames(ctx, id)
	if err != nil {
		resp.Diagnostics.AddError("Error reading the columns of "+id, err.Error())
		return
	}

	schemaViewToState(view, &data)
	data.ViewTypes = setOfStrings(viewTypeNamesFromMask(view.ViewTypeMask))
	data.Columns = listOfStrings(columns)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SchemaEntityViewResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state SchemaEntityViewResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Everything but the name requires replacement.
	view, err := r.client.UpdateEntity(ctx, state.ID.ValueString(), func(fields map[string]interface{}) {
		fields["name"] = plan.Name.ValueString()
	})
	if err != nil {
		resp.Diagnostics.AddError("Error updating Synapse entity view", err.Error())
		return
	}

	schemaViewToState(view, &plan)
	plan.Columns = state.Columns
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SchemaEntityViewResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data SchemaEntityViewResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteEntity(ctx, data.ID.ValueString()); err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting Synapse entity view", err.Error())
	}
}

// ImportState imports a view by Synapse ID. schema_uri and column_order are
// not known after import, since they only shaped the columns at creation.
func (r *SchemaEntityViewResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !checkImportID(req.ID, importBySynapseID, synapse.ValidateEntityID, &resp.Diagnostics) {
		return
	}
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func schemaViewToState(e *synapse.Entity, m *SchemaEntityViewResourceModel) {
	m.ID = types.StringValue(e.ID)
	m.Name = types.StringValue(e.Name)
	m.ParentID = types.StringValue(e.ParentID)
	m.ViewTypeMask = types.Int64Value(e.ViewTypeMask)
	m.Etag = types.StringValue(e.Etag)
	m.CreatedOn = types.StringValue(e.CreatedOn)
	m.CreatedBy = types.StringValue(e.CreatedBy)
}

// viewTypeNamesFromMask returns the names of the bits set in a viewTypeMask.
func viewTypeNamesFromMask(mask int64) []string {
	var names []string
	for name, bit := range synapse.ViewTypeMasks {
		if mask&bit != 0 {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}
