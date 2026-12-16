package provider

import (
	"context"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &SchemaOrganizationResource{}
	_ resource.ResourceWithImportState    = &SchemaOrganizationResource{}
	_ resource.ResourceWithValidateConfig = &SchemaOrganizationResource{}
)

func NewSchemaOrganizationResource() resource.Resource {
	return &SchemaOrganizationResource{}
}

// SchemaOrganizationResource manages a JSON schema organization and grants
// for specific principals on its ACL.
type SchemaOrganizationResource struct {
	client *synapse.Client
}

type SchemaOrganizationResourceModel struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	OrganizationID types.String `tfsdk:"organization_id"`
	CreatedOn      types.String `tfsdk:"created_on"`
	CreatedBy      types.String `tfsdk:"created_by"`
	Grants         []GrantModel `tfsdk:"grant"`
}

// funcStringValidator adapts a Go check into a string validator.
type funcStringValidator struct {
	description string
	check       func(string) error
}

func (v funcStringValidator) Description(context.Context) string { return v.description }

func (v funcStringValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (v funcStringValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if err := v.check(req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value", err.Error())
	}
}

func organizationNameValidator() validator.String {
	return funcStringValidator{
		description: "must be a valid JSON schema organization name",
		check:       synapse.ValidateOrganizationName,
	}
}

func (r *SchemaOrganizationResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_schema_organization"
}

func (r *SchemaOrganizationResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a JSON schema organization, the namespace that `synapse_json_schema` versions " +
			"are registered in.\n\n" +
			"Organization names are global across Synapse: 6 to 250 characters in dot-separated sections that " +
			"start with a letter and contain only letters and digits (for example `my.org`), and they must not " +
			"contain `sagebionetworks`. Synapse cannot rename an organization, so a new `name` replaces it.\n\n" +
			"`grant` blocks manage only the principals they list. Other entries on the organization's ACL, such as " +
			"the creator's own access, are left alone. Synapse will not delete an organization that still has " +
			"schemas.\n\n" +
			"To adopt an organization that already exists (synapseformation's `import:`), use an `import` block " +
			"with the organization name as `id`. To keep it when the configuration is destroyed (synapseformation's " +
			"`protect: true`), add `lifecycle { prevent_destroy = true }`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Same as `name`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the organization, e.g. `my.org`. Global across Synapse.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{organizationNameValidator()},
			},
			"organization_id": schema.StringAttribute{
				MarkdownDescription: "Numeric ID Synapse gave the organization.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_on": schema.StringAttribute{
				MarkdownDescription: "Timestamp when the organization was created.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"created_by": schema.StringAttribute{
				MarkdownDescription: "Principal ID of the organization's creator.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
		Blocks: map[string]schema.Block{
			"grant": grantBlock("Permissions on the organization for one principal, such as `CREATE` to register " +
				"schemas in it. Repeat for each user or team."),
		},
	}
}

func (r *SchemaOrganizationResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *SchemaOrganizationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateGrantConfig(ctx, req.Config, &resp.Diagnostics)
}

func organizationToModel(org *synapse.Organization, m *SchemaOrganizationResourceModel) {
	m.ID = types.StringValue(org.Name)
	m.Name = types.StringValue(org.Name)
	m.OrganizationID = types.StringValue(org.ID.String())
	m.CreatedOn = types.StringValue(org.CreatedOn)
	m.CreatedBy = types.StringValue(org.CreatedBy)
}

func (r *SchemaOrganizationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data SchemaOrganizationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	grants := grantsFromModel(ctx, data.Grants, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	name := data.Name.ValueString()
	org, err := r.client.CreateOrganization(ctx, name)
	if err != nil {
		resp.Diagnostics.AddError("Error creating schema organization "+name, err.Error())
		return
	}
	organizationToModel(org, &data)
	// Save the organization before granting, so a failed grant does not
	// leave an organization Terraform does not know about.
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	if resp.Diagnostics.HasError() || len(grants) == 0 {
		return
	}

	if err := r.client.SetOrganizationGrants(ctx, org.ID.String(), grants, nil); err != nil {
		resp.Diagnostics.AddError("Error granting access on schema organization "+name, err.Error())
		data.Grants = nil
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
		return
	}
}

func (r *SchemaOrganizationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data SchemaOrganizationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	name := data.Name.ValueString()
	org, err := r.client.GetOrganization(ctx, name)
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading schema organization "+name, err.Error())
		return
	}
	organizationToModel(org, &data)

	// Only the principals this resource manages are reported. With none (for
	// example just after import) nothing is, so the creator's own access is
	// never taken over by accident.
	managed := principalSet(data.Grants)
	var grants []synapse.Grant
	if len(managed) > 0 {
		acl, err := r.client.GetOrganizationACL(ctx, org.ID.String())
		if err != nil {
			resp.Diagnostics.AddError("Error reading the ACL of schema organization "+name, err.Error())
			return
		}
		grants = synapse.GrantsFor(acl.ResourceAccess, managed)
	}
	data.Grants = grantsToModel(grants, data.Grants)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *SchemaOrganizationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state SchemaOrganizationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	grants := grantsFromModel(ctx, plan.Grants, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	removed := principalSet(state.Grants)
	for id := range principalSet(plan.Grants) {
		delete(removed, id)
	}

	name := state.Name.ValueString()
	orgID := state.OrganizationID.ValueString()
	if orgID == "" {
		org, err := r.client.GetOrganization(ctx, name)
		if err != nil {
			resp.Diagnostics.AddError("Error reading schema organization "+name, err.Error())
			return
		}
		orgID = org.ID.String()
	}
	if len(grants) > 0 || len(removed) > 0 {
		if err := r.client.SetOrganizationGrants(ctx, orgID, grants, removed); err != nil {
			resp.Diagnostics.AddError("Error updating grants on schema organization "+name, err.Error())
			return
		}
	}

	plan.ID = state.ID
	plan.OrganizationID = types.StringValue(orgID)
	plan.CreatedOn = state.CreatedOn
	plan.CreatedBy = state.CreatedBy
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SchemaOrganizationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data SchemaOrganizationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	name := data.Name.ValueString()
	orgID := data.OrganizationID.ValueString()
	if orgID == "" {
		org, err := r.client.GetOrganization(ctx, name)
		if synapse.IsNotFound(err) {
			return
		}
		if err != nil {
			resp.Diagnostics.AddError("Error reading schema organization "+name, err.Error())
			return
		}
		orgID = org.ID.String()
	}
	if err := r.client.DeleteOrganization(ctx, orgID); err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting schema organization "+name,
			err.Error()+"\n\nSynapse will not delete an organization that still has schemas registered in it. "+
				"Delete its schemas first, or keep the organization with lifecycle { prevent_destroy = true } "+
				"or by removing it from state with terraform state rm.")
	}
}

func (r *SchemaOrganizationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
}
