package provider

import (
	"context"
	"errors"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework-jsontypes/jsontypes"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                = &JSONSchemaResource{}
	_ resource.ResourceWithImportState = &JSONSchemaResource{}
	_ resource.ResourceWithModifyPlan  = &JSONSchemaResource{}
)

func NewJSONSchemaResource() resource.Resource {
	return &JSONSchemaResource{}
}

// JSONSchemaResource registers one version of a JSON schema in an
// organization.
type JSONSchemaResource struct {
	client *synapse.Client
}

type JSONSchemaResourceModel struct {
	ID           types.String         `tfsdk:"id"`
	Organization types.String         `tfsdk:"organization"`
	Name         types.String         `tfsdk:"name"`
	Version      types.String         `tfsdk:"version"`
	Body         jsontypes.Normalized `tfsdk:"body"`
	URI          types.String         `tfsdk:"uri"`
	VersionID    types.String         `tfsdk:"version_id"`
	CreatedOn    types.String         `tfsdk:"created_on"`
	CreatedBy    types.String         `tfsdk:"created_by"`
}

func (r *JSONSchemaResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_json_schema"
}

func (r *JSONSchemaResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Registers one version of a JSON schema in a schema organization, as the curator " +
			"extension's `register_jsonschema` does. The `id` and `uri` are the schema URI Synapse gives the " +
			"version, `<organization>-<name>-<version>`, which `synapse_schema_binding`, " +
			"`synapse_schema_entity_view` and `synapse_record_set` take as `schema_uri`.\n\n" +
			"A registered version cannot change. Editing `body` without bumping `version` is an error; reformatting " +
			"it (whitespace, key order) only updates Terraform state. Bumping `version` registers a new version and deletes the old one. Add " +
			"`lifecycle { create_before_destroy = true }` so the new version is registered and everything that " +
			"refers to `uri` is moved to it before the old version is deleted:\n\n" +
			"```terraform\n" +
			"resource \"synapse_json_schema\" \"biospecimen\" {\n" +
			"  organization = synapse_schema_organization.example.name\n" +
			"  name         = \"Biospecimen\"\n" +
			"  version      = \"1.0.0\"\n" +
			"  body         = file(\"${path.module}/schemas/biospecimen.json\")\n\n" +
			"  lifecycle {\n" +
			"    create_before_destroy = true\n" +
			"  }\n" +
			"}\n" +
			"```\n\n" +
			"Synapse sets the body's top-level `$id`, so leave it out. The order of the schema's `properties` " +
			"decides the order of the columns in views and record sets made from it. `jsonencode()` sorts object " +
			"keys alphabetically, so to control the order keep the schema in a file and use `file()`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "The schema URI, the same as `uri`.",
				Computed:            true,
			},
			"organization": schema.StringAttribute{
				MarkdownDescription: "Name of the schema organization, such as `synapse_schema_organization.x.name`.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{organizationNameValidator()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the schema: dot-separated sections that start with a letter and " +
					"contain only letters and digits.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{funcStringValidator{
					description: "must be a valid JSON schema name",
					check:       synapse.ValidateSchemaName,
				}},
			},
			"version": schema.StringAttribute{
				MarkdownDescription: "Semantic version to register, such as `1.0.0`. Bump it to publish a changed body.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{funcStringValidator{
					description: "must be a semantic version such as 1.0.0",
					check:       synapse.ValidateSemanticVersion,
				}},
			},
			"body": schema.StringAttribute{
				MarkdownDescription: "The JSON schema, as a JSON object string, for example " +
					"`file(\"${path.module}/schemas/biospecimen.json\")`.",
				Required:      true,
				CustomType:    jsontypes.NormalizedType{},
				PlanModifiers: []planmodifier.String{requiresReplaceIfJSONChanged()},
				Validators: []validator.String{funcStringValidator{
					description: "must be a JSON object",
					check: func(s string) error {
						_, err := synapse.OrderedObject([]byte(s))
						return err
					},
				}},
			},
			"uri": schema.StringAttribute{
				MarkdownDescription: "The schema URI, `<organization>-<name>-<version>`.",
				Computed:            true,
			},
			"version_id": schema.StringAttribute{
				MarkdownDescription: "ID Synapse gave this schema version.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the version was registered.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_by": schema.StringAttribute{
				MarkdownDescription: "Principal ID of the user who registered the version.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

// requiresReplaceIfJSONChanged replaces the resource when the body changes,
// but not when it is only reformatted.
func requiresReplaceIfJSONChanged() planmodifier.String {
	return stringplanmodifier.RequiresReplaceIf(
		func(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
			equal, diags := jsontypes.NewNormalizedValue(req.StateValue.ValueString()).
				StringSemanticEquals(ctx, jsontypes.NewNormalizedValue(req.PlanValue.ValueString()))
			resp.Diagnostics.Append(diags...)
			resp.RequiresReplace = !equal
		},
		"Replaces the resource when the JSON changes, ignoring formatting.",
		"Replaces the resource when the JSON changes, ignoring formatting.",
	)
}

func (r *JSONSchemaResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *JSONSchemaResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return // destroy
	}
	var plan JSONSchemaResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	known := !plan.Organization.IsUnknown() && !plan.Name.IsUnknown() && !plan.Version.IsUnknown()

	// The URI follows from the organization, name and version, so show it in
	// the plan for anything that refers to it.
	if known {
		uri := types.StringValue(synapse.SchemaURI(plan.Organization.ValueString(), plan.Name.ValueString(), plan.Version.ValueString()))
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("uri"), uri)...)
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("id"), uri)...)
	}

	if req.State.Raw.IsNull() || !known || plan.Body.IsUnknown() {
		return
	}
	var state JSONSchemaResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sameVersion := plan.Organization.Equal(state.Organization) && plan.Name.Equal(state.Name) && plan.Version.Equal(state.Version)
	if !sameVersion || state.Body.IsNull() {
		return
	}
	equal, diags := state.Body.StringSemanticEquals(ctx, plan.Body)
	resp.Diagnostics.Append(diags...)
	if !equal {
		resp.Diagnostics.AddAttributeError(path.Root("version"), "Schema version cannot change",
			"The schema body changed, but a registered schema version cannot change; bump the version to "+
				"publish the new body.")
	}
}

func (r *JSONSchemaResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data JSONSchemaResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	org, name, version := data.Organization.ValueString(), data.Name.ValueString(), data.Version.ValueString()
	uri := synapse.SchemaURI(org, name, version)
	info, err := r.client.RegisterJSONSchema(ctx, org, name, version, []byte(data.Body.ValueString()))
	if err != nil {
		resp.Diagnostics.AddError("Error registering JSON schema "+uri, err.Error())
		return
	}

	data.ID = types.StringValue(uri)
	data.URI = types.StringValue(uri)
	data.VersionID = stringOrNull(info.VersionID.String())
	data.CreatedOn = stringOrNull(info.CreatedOn)
	data.CreatedBy = stringOrNull(info.CreatedBy)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *JSONSchemaResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data JSONSchemaResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	uri := data.URI.ValueString()
	if uri == "" {
		uri = data.ID.ValueString()
	}
	body, err := r.client.GetJSONSchemaBody(ctx, uri)
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading JSON schema "+uri, err.Error())
		return
	}

	// Synapse rewrites "$id" in the stored body, so keep the configured body
	// rather than reporting that as drift. Only after an import is there no
	// body to keep.
	if data.Body.IsNull() || data.Body.ValueString() == "" {
		stripped, err := synapse.WithoutSchemaID(body)
		if err != nil {
			resp.Diagnostics.AddError("Error reading JSON schema "+uri, "the registered body is not a JSON object: "+err.Error())
			return
		}
		data.Body = jsontypes.NewNormalizedValue(string(stripped))
	}
	data.ID = types.StringValue(uri)
	data.URI = types.StringValue(uri)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *JSONSchemaResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	// Every other argument requires replacement and a changed body without a
	// new version is rejected at plan time, so an update is only ever a
	// reformatted body: record it without calling Synapse.
	var plan, state JSONSchemaResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.ID, plan.URI = state.ID, state.URI
	plan.VersionID, plan.CreatedOn, plan.CreatedBy = state.VersionID, state.CreatedOn, state.CreatedBy
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *JSONSchemaResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data JSONSchemaResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	uri := data.URI.ValueString()
	if err := r.client.DeleteJSONSchema(ctx, uri); err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting JSON schema "+uri, err.Error())
	}
}

func (r *JSONSchemaResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	org, name, version, err := synapse.ParseSchemaURI(req.ID)
	if err == nil && version == "" {
		err = errors.New("the URI has no version")
	}
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID",
			"Import a JSON schema by its versioned URI, <organization>-<name>-<version>, such as "+
				"my.org-Biospecimen-1.0.0: "+err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("uri"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), org)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("version"), version)...)
}
