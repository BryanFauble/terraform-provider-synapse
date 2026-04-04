
package provider

import (
	"context"
	"fmt"
	"strconv"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ resource.Resource = &ACLResource{}

func NewACLResource() resource.Resource {
	return &ACLResource{}
}

// ACLResource manages the Access Control List for a Synapse entity (project or folder).
//
// This resource manages the FULL ACL declaratively — every principal you want to have
// access must be listed. Omitting a principal removes their access.
//
// Always include your own principal ID with admin permissions to avoid locking yourself
// out. Use the synapse_user_profile data source to retrieve your principal ID from the
// current auth token.
type ACLResource struct {
	client *synapse.Client
}

// ACLResourceModel describes the resource data model.
// ResourceAccess is a slice because SetNestedBlock maps to []T in the framework.
type ACLResourceModel struct {
	ID             types.String          `tfsdk:"id"`
	EntityID       types.String          `tfsdk:"entity_id"`
	ResourceAccess []ResourceAccessModel `tfsdk:"resource_access"`
}

// ResourceAccessModel maps to one resource_access block in the ACL.
type ResourceAccessModel struct {
	// PrincipalID is the Synapse user or team numeric ID as a string, so it can
	// reference resource outputs directly (e.g. synapse_team.my_team.id).
	PrincipalID types.String `tfsdk:"principal_id"`
	AccessType  types.Set    `tfsdk:"access_type"`
}

func (r *ACLResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_acl"
}

func (r *ACLResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the Access Control List (ACL) for a Synapse entity (project or folder). " +
			"This resource fully owns the ACL — every `resource_access` block replaces the entity's entire " +
			"permission set. Always include your own principal ID (via the `synapse_user_profile` data source) " +
			"with full admin permissions to avoid locking yourself out. " +
			"Valid `access_type` values: `READ`, `DOWNLOAD`, `CREATE`, `UPDATE`, `DELETE`, `MODERATE`, " +
			"`CHANGE_PERMISSIONS`, `CHANGE_SETTINGS`.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Same as `entity_id` — ACLs are identified by their entity.",
				Computed:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
				},
			},
			"entity_id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the entity whose ACL is being managed (project or folder).",
				Required:            true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
		},
		Blocks: map[string]schema.Block{
			"resource_access": schema.SetNestedBlock{
				MarkdownDescription: "One principal's permissions entry. Repeat this block for each user or team.",
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"principal_id": schema.StringAttribute{
							MarkdownDescription: "Synapse principal ID of the user or team (numeric, as a string).",
							Required:            true,
						},
						"access_type": schema.SetAttribute{
							MarkdownDescription: "Set of permission strings to grant.",
							Required:            true,
							ElementType:         types.StringType,
						},
					},
				},
			},
		},
	}
}

func (r *ACLResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*synapse.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected resource provider data type",
			fmt.Sprintf("Expected *synapse.Client, got %T", req.ProviderData),
		)
		return
	}
	r.client = client
}

func (r *ACLResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ACLResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	acl, diags := modelToACL(ctx, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.UpsertACL(ctx, data.EntityID.ValueString(), acl)
	if err != nil {
		resp.Diagnostics.AddError("Error creating Synapse ACL", err.Error())
		return
	}

	diags = aclToModel(ctx, result, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ACLResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ACLResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.GetACL(ctx, data.EntityID.ValueString())
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading Synapse ACL", err.Error())
		return
	}

	diags := aclToModel(ctx, result, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ACLResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data ACLResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var state ACLResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.ID = state.ID

	acl, diags := modelToACL(ctx, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	result, err := r.client.UpsertACL(ctx, data.EntityID.ValueString(), acl)
	if err != nil {
		resp.Diagnostics.AddError("Error updating Synapse ACL", err.Error())
		return
	}

	diags = aclToModel(ctx, result, &data)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ACLResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ACLResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// For folders: delete the local ACL, restoring inheritance from the parent.
	// For projects: DELETE returns 403 (projects must always own their ACL).
	//   Instead, reset the ACL to just the current user as admin — this removes
	//   any team references so dependent resources (e.g. synapse_team) can be
	//   destroyed cleanly.
	err := r.client.DeleteACL(ctx, data.EntityID.ValueString())
	if synapse.IsForbidden(err) {
		if err := r.client.ResetACLToCurrentUser(ctx, data.EntityID.ValueString()); err != nil {
			resp.Diagnostics.AddError("Error resetting Synapse project ACL", err.Error())
		}
	} else if err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error deleting Synapse ACL", err.Error())
	}
}

// modelToACL converts the Terraform model into a synapse.ACL for API calls.
func modelToACL(ctx context.Context, m *ACLResourceModel) (*synapse.ACL, diag.Diagnostics) {
	var diags diag.Diagnostics

	acl := &synapse.ACL{}
	for _, entry := range m.ResourceAccess {
		principalID, err := strconv.ParseInt(entry.PrincipalID.ValueString(), 10, 64)
		if err != nil {
			diags.AddError(
				"Invalid principal_id",
				fmt.Sprintf("principal_id %q is not a valid integer: %s", entry.PrincipalID.ValueString(), err),
			)
			return nil, diags
		}

		var accessTypes []string
		diags.Append(entry.AccessType.ElementsAs(ctx, &accessTypes, false)...)
		if diags.HasError() {
			return nil, diags
		}

		acl.ResourceAccess = append(acl.ResourceAccess, synapse.ResourceAccess{
			PrincipalID: principalID,
			AccessType:  accessTypes,
		})
	}
	return acl, diags
}

// aclToModel converts a Synapse ACL API response into the Terraform state model.
func aclToModel(ctx context.Context, acl *synapse.ACL, m *ACLResourceModel) diag.Diagnostics {
	var diags diag.Diagnostics

	m.ID = types.StringValue(acl.ID)
	m.EntityID = types.StringValue(acl.ID)

	m.ResourceAccess = make([]ResourceAccessModel, 0, len(acl.ResourceAccess))
	for _, ra := range acl.ResourceAccess {
		accessTypeSet, d := types.SetValueFrom(ctx, types.StringType, ra.AccessType)
		diags.Append(d...)
		if diags.HasError() {
			return diags
		}
		m.ResourceAccess = append(m.ResourceAccess, ResourceAccessModel{
			PrincipalID: types.StringValue(strconv.FormatInt(ra.PrincipalID, 10)),
			AccessType:  accessTypeSet,
		})
	}
	return diags
}
