package provider

import (
	"context"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &SchemaBindingResource{}
	_ resource.ResourceWithImportState = &SchemaBindingResource{}
)

func NewSchemaBindingResource() resource.Resource {
	return &SchemaBindingResource{}
}

// SchemaBindingResource binds a JSON schema to a project, folder or record
// set.
type SchemaBindingResource struct {
	client *synapse.Client
}

type SchemaBindingResourceModel struct {
	ID                       types.String `tfsdk:"id"`
	EntityID                 types.String `tfsdk:"entity_id"`
	SchemaURI                types.String `tfsdk:"schema_uri"`
	EnableDerivedAnnotations types.Bool   `tfsdk:"enable_derived_annotations"`
	BoundSchemaURI           types.String `tfsdk:"bound_schema_uri"`
	CreatedOn                types.String `tfsdk:"created_on"`
}

// useStateUnlessSchemaChanged keeps the prior value of an attribute that
// depends only on schema_uri, as long as schema_uri does not change.
type useStateUnlessSchemaChanged struct{}

func (useStateUnlessSchemaChanged) Description(context.Context) string {
	return "keeps the prior value unless schema_uri changes"
}

func (m useStateUnlessSchemaChanged) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}

func (useStateUnlessSchemaChanged) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.StateValue.IsNull() || !req.PlanValue.IsUnknown() || req.ConfigValue.IsUnknown() {
		return
	}
	var planned, prior types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("schema_uri"), &planned)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("schema_uri"), &prior)...)
	if planned.Equal(prior) {
		resp.PlanValue = req.StateValue
	}
}

func (r *SchemaBindingResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schema_binding"
}

func (r *SchemaBindingResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Binds a JSON schema to a project, folder or record set, as the curator extension's " +
			"`bind_jsonschema` does. Annotations of the entity and everything under it are then validated against " +
			"the schema. An entity has at most one bound schema, so use one `synapse_schema_binding` per entity. " +
			"Destroying the resource unbinds the schema.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Same as `entity_id`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"entity_id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the project, folder or record set to bind the schema to.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{entityIDValidator()},
			},
			"schema_uri": schema.StringAttribute{
				MarkdownDescription: "URI of the schema to bind, such as `synapse_json_schema.x.uri` or " +
					"`my.org-Biospecimen-1.0.0`. Without a version (`my.org-Biospecimen`) Synapse binds the " +
					"latest version.",
				Required:   true,
				Validators: []validator.String{schemaURIValidator()},
			},
			"enable_derived_annotations": schema.BoolAttribute{
				MarkdownDescription: "Whether Synapse derives annotations from the schema (for example from its " +
					"`default`s and conditionals). Defaults to `false`.",
				Optional: true,
				Computed: true,
				Default:  booldefault.StaticBool(false),
			},
			"bound_schema_uri": schema.StringAttribute{
				MarkdownDescription: "The versioned URI of the schema Synapse bound.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{useStateUnlessSchemaChanged{}},
			},
			"created_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the schema was bound.",
				Computed:            true,
			},
		},
	}
}

func (r *SchemaBindingResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func bindingToModel(b *synapse.JSONSchemaBinding, m *SchemaBindingResourceModel) {
	bound := b.JSONSchemaVersionInfo.ID
	declared := m.SchemaURI.ValueString()
	if m.SchemaURI.IsNull() || m.SchemaURI.IsUnknown() || !synapse.SameSchema(declared, bound) {
		m.SchemaURI = types.StringValue(bound)
	}
	m.ID = m.EntityID
	m.BoundSchemaURI = types.StringValue(bound)
	m.EnableDerivedAnnotations = types.BoolValue(b.EnableDerivedAnnotations)
	m.CreatedOn = types.StringValue(b.CreatedOn)
}

func (r *SchemaBindingResource) bind(ctx context.Context, data *SchemaBindingResourceModel) error {
	b, err := r.client.BindJSONSchema(ctx, data.EntityID.ValueString(), data.SchemaURI.ValueString(), data.EnableDerivedAnnotations.ValueBool())
	if err != nil {
		return err
	}
	bindingToModel(b, data)
	return nil
}

func (r *SchemaBindingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data SchemaBindingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.bind(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Error binding schema "+data.SchemaURI.ValueString()+" to "+data.EntityID.ValueString(), err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SchemaBindingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data SchemaBindingResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	entityID := data.EntityID.ValueString()
	b, err := r.client.GetJSONSchemaBinding(ctx, entityID)
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading the schema bound to "+entityID, err.Error())
		return
	}
	bindingToModel(b, &data)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SchemaBindingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data SchemaBindingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.bind(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Error binding schema "+data.SchemaURI.ValueString()+" to "+data.EntityID.ValueString(), err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SchemaBindingResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data SchemaBindingResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	entityID := data.EntityID.ValueString()
	if err := r.client.UnbindJSONSchema(ctx, entityID); err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error unbinding the schema of "+entityID, err.Error())
	}
}

func (r *SchemaBindingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !checkImportID(req.ID, importBySynapseID, synapse.ValidateEntityID, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("entity_id"), req.ID)...)
}
