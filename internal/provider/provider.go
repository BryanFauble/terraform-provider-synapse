package provider

import (
	"context"
	"os"
	"strings"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/path"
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
	AuthToken    types.String `tfsdk:"auth_token"`
	Staging      types.Bool   `tfsdk:"staging"`
	RepoEndpoint types.String `tfsdk:"repo_endpoint"`
	FileEndpoint types.String `tfsdk:"file_endpoint"`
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
				MarkdownDescription: "Synapse personal access token. Defaults to the `SYNAPSE_AUTH_TOKEN` environment " +
					"variable, then to `authtoken` in the `[authentication]` section of `~/.synapseConfig`.",
				Optional:  true,
				Sensitive: true,
			},
			"staging": schema.BoolAttribute{
				MarkdownDescription: "Send every request to Synapse staging (`https://staging.synapse.org`) instead of " +
					"production. Defaults to the `SYNAPSE_STAGING` environment variable (`1`, `true` or `yes`). " +
					"Staging is a copy of production, so the same Synapse IDs exist in both: keep the state of " +
					"staging and production configurations apart.",
				Optional: true,
			},
			"repo_endpoint": schema.StringAttribute{
				MarkdownDescription: "Override the repository service URL, e.g. `https://repo-prod.prod.sagebase.org/repo/v1`. " +
					"Defaults to the `SYNAPSE_REPO_ENDPOINT` environment variable, then to production or staging.",
				Optional: true,
			},
			"file_endpoint": schema.StringAttribute{
				MarkdownDescription: "Override the file service URL, e.g. `https://file-prod.prod.sagebase.org/file/v1`. " +
					"Defaults to the `SYNAPSE_FILE_ENDPOINT` environment variable, then to production or staging.",
				Optional: true,
			},
		},
	}
}

func envBool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "1", "true", "yes":
		return true
	}
	return false
}

func firstSet(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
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
		token, err := synapse.TokenFromConfigFile(synapse.DefaultConfigFile())
		if err != nil {
			resp.Diagnostics.AddWarning("Could not read ~/.synapseConfig", err.Error())
		}
		authToken = token
	}
	if authToken == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root("auth_token"),
			"Missing Synapse auth token",
			"Set auth_token in the provider block, the SYNAPSE_AUTH_TOKEN environment variable, "+
				"or authtoken in the [authentication] section of ~/.synapseConfig.",
		)
		return
	}

	staging := envBool("SYNAPSE_STAGING")
	if !data.Staging.IsNull() && !data.Staging.IsUnknown() {
		staging = data.Staging.ValueBool()
	}
	repo, file := synapse.ProductionRepoEndpoint, synapse.ProductionFileEndpoint
	if staging {
		repo, file = synapse.StagingRepoEndpoint, synapse.StagingFileEndpoint
	}
	repo = firstSet(data.RepoEndpoint.ValueString(), os.Getenv("SYNAPSE_REPO_ENDPOINT"), repo)
	file = firstSet(data.FileEndpoint.ValueString(), os.Getenv("SYNAPSE_FILE_ENDPOINT"), file)

	client := synapse.NewClientWithOptions(synapse.Options{
		AuthToken:    authToken,
		RepoEndpoint: repo,
		FileEndpoint: file,
		UserAgent:    "terraform-provider-synapse/" + p.version,
	})
	resp.DataSourceData = client
	resp.ResourceData = client
}

func (p *SynapseProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewProjectResource,
		NewFolderResource,
		NewTeamResource,
		NewACLResource,
		NewACLGrantsResource,
		NewSchemaOrganizationResource,
		NewJSONSchemaResource,
		NewSchemaBindingResource,
		NewRecordSetResource,
		NewSchemaEntityViewResource,
		NewCurationTaskResource,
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
