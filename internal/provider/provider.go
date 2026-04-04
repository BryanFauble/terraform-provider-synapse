// Copyright IBM Corp. 2021, 2025
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"context"
	"os"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ provider.Provider = &SynapseProvider{}

// SynapseProvider defines the Synapse Terraform provider implementation.
type SynapseProvider struct {
	version string
}

// SynapseProviderModel describes the provider configuration.
type SynapseProviderModel struct {
	AuthToken types.String `tfsdk:"auth_token"`
}

func (p *SynapseProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "synapse"
	resp.Version = p.version
}

func (p *SynapseProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Provider for managing Synapse.org resources as infrastructure as code.",
		Attributes: map[string]schema.Attribute{
			"auth_token": schema.StringAttribute{
				MarkdownDescription: "Synapse personal access token. Can also be set via the `SYNAPSE_AUTH_TOKEN` environment variable.",
				Optional:            true,
				Sensitive:           true,
			},
		},
	}
}

func (p *SynapseProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var data SynapseProviderModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	authToken := os.Getenv("SYNAPSE_AUTH_TOKEN")
	if !data.AuthToken.IsNull() && !data.AuthToken.IsUnknown() {
		authToken = data.AuthToken.ValueString()
	}

	if authToken == "" {
		resp.Diagnostics.AddError(
			"Missing Synapse auth token",
			"Set auth_token in the provider block or via the SYNAPSE_AUTH_TOKEN environment variable.",
		)
		return
	}

	client := synapse.NewClient(authToken)
	resp.DataSourceData = client
	resp.ResourceData = client
}

func (p *SynapseProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewProjectResource,
		NewFolderResource,
		NewACLResource,
	}
}

func (p *SynapseProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewUserProfileDataSource,
	}
}

func (p *SynapseProvider) Functions(ctx context.Context) []func() function.Function {
	return []func() function.Function{}
}

func (p *SynapseProvider) EphemeralResources(ctx context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{}
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &SynapseProvider{
			version: version,
		}
	}
}
