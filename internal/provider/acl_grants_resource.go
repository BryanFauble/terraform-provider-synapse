package provider

import (
	"context"
	"encoding/json"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.Resource                   = &ACLGrantsResource{}
	_ resource.ResourceWithImportState    = &ACLGrantsResource{}
	_ resource.ResourceWithValidateConfig = &ACLGrantsResource{}
)

// privateCreatedLocalACL is the private state key recording that this
// resource created the entity's local ACL, so destroying it should restore
// inheritance.
const privateCreatedLocalACL = "created_local_acl"

func NewACLGrantsResource() resource.Resource {
	return &ACLGrantsResource{}
}

// ACLGrantsResource manages grants for specific principals on an entity's
// ACL, leaving every other entry alone.
type ACLGrantsResource struct {
	client *synapse.Client
}

type ACLGrantsResourceModel struct {
	ID       types.String `tfsdk:"id"`
	EntityID types.String `tfsdk:"entity_id"`
	Grants   []GrantModel `tfsdk:"grant"`
}

func (r *ACLGrantsResource) Metadata(ctx context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_acl_grants"
}

func (r *ACLGrantsResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Grants permissions on a project or folder to specific principals, without taking over " +
			"the rest of its ACL.\n\n" +
			"Unlike `synapse_acl`, which replaces the whole ACL, this resource manages only the principals in its " +
			"`grant` blocks. Other entries, such as the creator's administrator access, are left alone, so you " +
			"cannot lock yourself out.\n\n" +
			"If the entity inherits its permissions, the inherited ACL is first copied down to the entity so nobody " +
			"loses access. Destroying the resource then restores inheritance; otherwise it removes only its own " +
			"principals.\n\n" +
			"Use at most one `synapse_acl_grants` per entity, and do not combine it with `synapse_acl` on the same " +
			"entity.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Same as `entity_id`.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"entity_id": schema.StringAttribute{
				MarkdownDescription: "Synapse ID of the project or folder.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:          []validator.String{entityIDValidator()},
			},
		},
		Blocks: map[string]schema.Block{
			"grant": func() schema.SetNestedBlock {
				b := grantBlock("Permissions for one principal. Repeat for each user or team. At least one is required.")
				b.Validators = []validator.Set{setvalidator.IsRequired(), setvalidator.SizeAtLeast(1)}
				return b
			}(),
		},
	}
}

func (r *ACLGrantsResource) Configure(ctx context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

func (r *ACLGrantsResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateGrantConfig(ctx, req.Config, &resp.Diagnostics)
}

// validateGrantConfig rejects duplicate principals in the grant blocks of a
// configuration. The blocks are read as a set first, because a dynamic block
// whose for_each is unknown until apply is an unknown set.
func validateGrantConfig(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) {
	var set types.Set
	diags.Append(config.GetAttribute(ctx, path.Root("grant"), &set)...)
	if diags.HasError() || set.IsNull() || set.IsUnknown() {
		return
	}
	var grants []GrantModel
	diags.Append(set.ElementsAs(ctx, &grants, false)...)
	validateUniquePrincipals(grants, diags)
}

// validateUniquePrincipals rejects two grant blocks for the same principal.
func validateUniquePrincipals(grants []GrantModel, diags *diag.Diagnostics) {
	seen := map[int64]string{}
	for _, g := range grants {
		if g.PrincipalID.IsUnknown() || g.PrincipalID.IsNull() {
			continue
		}
		id, err := synapse.ParsePrincipalID(g.PrincipalID.ValueString())
		if err != nil {
			continue
		}
		if prev, ok := seen[id]; ok {
			diags.AddAttributeError(path.Root("grant"), "Duplicate principal",
				"Principal "+g.PrincipalID.ValueString()+" (also given as "+prev+") has more than one grant block. "+
					"Put all of its permissions in one block.")
			return
		}
		seen[id] = g.PrincipalID.ValueString()
	}
}

func setCreatedLocalACL(ctx context.Context, private interface {
	SetKey(context.Context, string, []byte) diag.Diagnostics
}, created bool) diag.Diagnostics {
	b, _ := json.Marshal(created)
	return private.SetKey(ctx, privateCreatedLocalACL, b)
}

func getCreatedLocalACL(ctx context.Context, private interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}) (bool, diag.Diagnostics) {
	b, diags := private.GetKey(ctx, privateCreatedLocalACL)
	var created bool
	if len(b) > 0 {
		_ = json.Unmarshal(b, &created)
	}
	return created, diags
}

func (r *ACLGrantsResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data ACLGrantsResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	grants := grantsFromModel(ctx, data.Grants, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	entityID := data.EntityID.ValueString()
	created, err := r.client.SetEntityGrants(ctx, entityID, grants, nil)
	if err != nil {
		resp.Diagnostics.AddError("Error granting access on "+entityID, err.Error())
		return
	}
	resp.Diagnostics.Append(setCreatedLocalACL(ctx, resp.Private, created)...)

	data.ID = types.StringValue(entityID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ACLGrantsResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data ACLGrantsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	entityID := data.EntityID.ValueString()
	acl, err := r.client.GetLocalACL(ctx, entityID)
	if err != nil {
		if synapse.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Error reading the ACL of "+entityID, err.Error())
		return
	}

	// With no local ACL (removed outside Terraform), report no grants so the
	// next apply puts them back.
	var entries []synapse.ResourceAccess
	if acl != nil {
		entries = acl.ResourceAccess
	}
	// Only the managed principals are reported. Just after an import there
	// are none, so the plan adds the configured grants instead of revoking
	// everyone else's access, the creator's included.
	var grants []synapse.Grant
	if managed := principalSet(data.Grants); len(managed) > 0 {
		grants = synapse.GrantsFor(entries, managed)
	}
	data.Grants = grantsToModel(grants, data.Grants)
	data.ID = types.StringValue(entityID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

func (r *ACLGrantsResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state ACLGrantsResourceModel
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

	entityID := plan.EntityID.ValueString()
	created, err := r.client.SetEntityGrants(ctx, entityID, grants, removed)
	if err != nil {
		resp.Diagnostics.AddError("Error updating grants on "+entityID, err.Error())
		return
	}
	wasCreated, diags := getCreatedLocalACL(ctx, req.Private)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(setCreatedLocalACL(ctx, resp.Private, wasCreated || created)...)

	plan.ID = types.StringValue(entityID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *ACLGrantsResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data ACLGrantsResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, diags := getCreatedLocalACL(ctx, req.Private)
	resp.Diagnostics.Append(diags...)

	entityID := data.EntityID.ValueString()
	err := r.client.RemoveEntityGrants(ctx, entityID, principalSet(data.Grants), created)
	if err != nil && !synapse.IsNotFound(err) {
		resp.Diagnostics.AddError("Error removing grants on "+entityID, err.Error())
	}
}

func (r *ACLGrantsResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !checkImportID(req.ID, importBySynapseID, synapse.ValidateEntityID, &resp.Diagnostics) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("entity_id"), req.ID)...)
}
