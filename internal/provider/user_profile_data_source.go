
package provider

import (
	"context"
	"fmt"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ datasource.DataSource = &UserProfileDataSource{}

func NewUserProfileDataSource() datasource.DataSource {
	return &UserProfileDataSource{}
}

// UserProfileDataSource reads the profile of the currently authenticated Synapse user.
// Its primary use is retrieving your own principal ID to include in ACL resources.
type UserProfileDataSource struct {
	client *synapse.Client
}

type UserProfileDataSourceModel struct {
	// ID is the principal ID — also the value to use in synapse_acl resource_access blocks.
	ID       types.String `tfsdk:"id"`
	Username types.String `tfsdk:"username"`
}

func (d *UserProfileDataSource) Metadata(ctx context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_user_profile"
}

func (d *UserProfileDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the profile of the currently authenticated Synapse user. Use `id` as the `principal_id` in `synapse_acl` resource blocks to ensure the auth token owner always retains access.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				MarkdownDescription: "Synapse principal ID of the authenticated user. Use this in `synapse_acl` `resource_access` blocks.",
				Computed:            true,
			},
			"username": schema.StringAttribute{
				MarkdownDescription: "Synapse username of the authenticated user.",
				Computed:            true,
			},
		},
	}
}

func (d *UserProfileDataSource) Configure(ctx context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	client, ok := req.ProviderData.(*synapse.Client)
	if !ok {
		resp.Diagnostics.AddError(
			"Unexpected data source provider data type",
			fmt.Sprintf("Expected *synapse.Client, got %T", req.ProviderData),
		)
		return
	}
	d.client = client
}

func (d *UserProfileDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	profile, err := d.client.GetMyProfile(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading Synapse user profile", err.Error())
		return
	}

	state := UserProfileDataSourceModel{
		ID:       types.StringValue(profile.OwnerID),
		Username: types.StringValue(profile.UserName),
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}
