package provider

import (
	"context"
	"net/http"
	"os"
	"time"

	"github.com/criblio/terraform-provider-criblio/internal/auth"
	"github.com/criblio/terraform-provider-criblio/internal/restclient"
	"github.com/hashicorp/terraform-plugin-framework/action"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/function"
	"github.com/hashicorp/terraform-plugin-framework/list"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ provider.Provider = (*CriblioProvider)(nil)
var _ provider.ProviderWithActions = (*CriblioProvider)(nil)
var _ provider.ProviderWithEphemeralResources = (*CriblioProvider)(nil)
var _ provider.ProviderWithFunctions = (*CriblioProvider)(nil)

type CriblioProvider struct {
	// version is set to the provider version on release, "dev" when the
	// provider is built and ran locally, and "test" when running acceptance
	// testing.
	version string
}

// CriblioProviderModel describes the provider data model.
type CriblioProviderModel struct {
	BearerAuth         types.String `tfsdk:"bearer_auth"`
	ClientID           types.String `tfsdk:"client_id"`
	ClientSecret       types.String `tfsdk:"client_secret"`
	CloudDomain        types.String `tfsdk:"cloud_domain"`
	CACertFile         types.String `tfsdk:"ca_cert_file"`
	InsecureSkipVerify types.Bool   `tfsdk:"insecure_skip_verify"`
	OrganizationID     types.String `tfsdk:"organization_id"`
	ServerURL          types.String `tfsdk:"server_url"`
	TokenURL           types.String `tfsdk:"token_url"`
	WorkspaceID        types.String `tfsdk:"workspace_id"`
}

type providerOAuthConfig struct {
	ClientID     string
	ClientSecret string
	TokenURL     string
}

func (p *CriblioProvider) Metadata(ctx context.Context, req provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "criblio"
	resp.Version = p.version
}

func (p *CriblioProvider) Schema(ctx context.Context, req provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Attributes: map[string]schema.Attribute{
			"ca_cert_file": schema.StringAttribute{
				MarkdownDescription: "Path to a PEM-encoded CA certificate bundle to trust in addition to system CAs for on-prem API and login requests. Ignored for Cribl Cloud. Configurable via `CRIBL_CA_CERT_FILE`.",
				Optional:            true,
			},
			"insecure_skip_verify": schema.BoolAttribute{
				MarkdownDescription: "Skip TLS certificate and hostname verification for on-prem API and login requests. Ignored for Cribl Cloud. Defaults to false. Configurable via `CRIBL_INSECURE_SKIP_VERIFY`. Use only in trusted development or testing environments; prefer `ca_cert_file` for internal CAs.",
				Optional:            true,
			},
			"bearer_auth": schema.StringAttribute{
				MarkdownDescription: `HTTP Bearer.`,
				Optional:            true,
				Sensitive:           true,
			},
			"client_id": schema.StringAttribute{
				MarkdownDescription: `OAuth2 Client Credentials Flow client identifier. Configurable via environment variable ` + "`" + `CRIBL_CLIENT_ID` + "`" + `.`,
				Optional:            true,
				Sensitive:           true,
			},
			"client_secret": schema.StringAttribute{
				MarkdownDescription: `OAuth2 Client Credentials Flow client secret. Configurable via environment variable ` + "`" + `CRIBL_CLIENT_SECRET` + "`" + `.`,
				Optional:            true,
				Sensitive:           true,
			},
			"cloud_domain": schema.StringAttribute{
				MarkdownDescription: `Cribl Cloud domain name (defaults to cribl.cloud)`,
				Optional:            true,
			},
			"organization_id": schema.StringAttribute{
				MarkdownDescription: `The Organization ID (defaults to ian)`,
				Optional:            true,
			},
			"server_url": schema.StringAttribute{
				Description: `Server URL (defaults to https://{workspaceId}-{organizationId}.{cloudDomain})`,
				Optional:    true,
			},
			"token_url": schema.StringAttribute{
				MarkdownDescription: `OAuth2 Client Credentials Flow token URL.`,
				Optional:            true,
				Sensitive:           true,
			},
			"workspace_id": schema.StringAttribute{
				MarkdownDescription: `The Workspace name (defaults to main)`,
				Optional:            true,
			},
		},
		MarkdownDescription: `The Cribl Terraform provider offers a streamlined, repeatable approach for configuring end-to-end infrastructure as code (IaC) and managing resources consistently across Cribl Organizations and Workspaces.` + "\n" +
			`` + "\n" +
			`Complementary API reference documentation is available at https://docs.cribl.io/cribl-as-code/api-reference/. Product documentation is available at https://docs.cribl.io.`,
	}
}

func (p *CriblioProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var data CriblioProviderModel

	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	serverUrl := data.ServerURL.ValueString()

	if serverUrl == "" {
		serverUrl = "https://{workspaceId}-{organizationId}.{cloudDomain}"
	}

	serverUrlParams := make(map[string]string)
	explicitServerUrlParams := make(map[string]bool)

	if data.WorkspaceID.ValueString() != "" {
		serverUrlParams["workspaceId"] = data.WorkspaceID.ValueString()
		explicitServerUrlParams["workspaceId"] = true
	}

	if _, ok := serverUrlParams["workspaceId"]; !ok && os.Getenv("CRIBL_WORKSPACE_ID") != "" {
		serverUrlParams["workspaceId"] = os.Getenv("CRIBL_WORKSPACE_ID")
		explicitServerUrlParams["workspaceId"] = true
	}

	if _, ok := serverUrlParams["workspaceId"]; !ok {
		serverUrlParams["workspaceId"] = "main"
	}

	if data.OrganizationID.ValueString() != "" {
		serverUrlParams["organizationId"] = data.OrganizationID.ValueString()
		explicitServerUrlParams["organizationId"] = true
	}

	if _, ok := serverUrlParams["organizationId"]; !ok && os.Getenv("CRIBL_ORGANIZATION_ID") != "" {
		serverUrlParams["organizationId"] = os.Getenv("CRIBL_ORGANIZATION_ID")
		explicitServerUrlParams["organizationId"] = true
	}

	if _, ok := serverUrlParams["organizationId"]; !ok {
		serverUrlParams["organizationId"] = "ian"
	}

	if data.CloudDomain.ValueString() != "" {
		serverUrlParams["cloudDomain"] = data.CloudDomain.ValueString()
		explicitServerUrlParams["cloudDomain"] = true
	}

	if _, ok := serverUrlParams["cloudDomain"]; !ok && os.Getenv("CRIBL_CLOUD_DOMAIN") != "" {
		serverUrlParams["cloudDomain"] = os.Getenv("CRIBL_CLOUD_DOMAIN")
		explicitServerUrlParams["cloudDomain"] = true
	}

	if _, ok := serverUrlParams["cloudDomain"]; !ok {
		serverUrlParams["cloudDomain"] = "cribl.cloud"
	}

	clientOauth := &providerOAuthConfig{}

	if !data.ClientID.IsUnknown() {
		clientOauth.ClientID = data.ClientID.ValueString()
	}

	if clientIDEnvVar := os.Getenv("CRIBL_CLIENT_ID"); clientOauth.ClientID == "" && clientIDEnvVar != "" {
		clientOauth.ClientID = clientIDEnvVar
	}

	if !data.ClientSecret.IsUnknown() {
		clientOauth.ClientSecret = data.ClientSecret.ValueString()
	}

	if clientSecretEnvVar := os.Getenv("CRIBL_CLIENT_SECRET"); clientOauth.ClientSecret == "" && clientSecretEnvVar != "" {
		clientOauth.ClientSecret = clientSecretEnvVar
	}

	if !data.TokenURL.IsUnknown() {
		clientOauth.TokenURL = data.TokenURL.ValueString()
	}

	restCredentials := providerRestCredentials(clientOauth, serverUrlParams, explicitServerUrlParams)
	transport := http.DefaultTransport
	if auth.IsOnPrem(restCredentials) {
		onPremTransport, authCacheScope, err := data.httpTransport()
		if err != nil {
			resp.Diagnostics.AddError("Invalid TLS Configuration", err.Error())
			return
		}
		transport = onPremTransport
		if authCacheScope != "" {
			// Use the on-prem TLS settings for login without logging token bodies.
			restCredentials.HTTPClient = &http.Client{Transport: transport}
			restCredentials.HTTPClientCacheScope = authCacheScope
		}
	}

	providerHTTPTransportOpts := ProviderHTTPTransportOpts{
		SetHeaders: make(map[string]string),
		Transport:  transport,
	}

	httpClient := &http.Client{
		Transport: NewProviderHTTPTransport(providerHTTPTransportOpts),
	}

	clients := &ProviderClients{
		RC: restclient.New(restclient.Config{
			BaseURL:             providerRestBaseURL(serverUrl, restCredentials),
			ProviderOrgID:       restCredentials.OrganizationID,
			ProviderWorkspaceID: restCredentials.Workspace,
			ProviderCloudDomain: restCredentials.CloudDomain,
			Credentials:         restCredentials,
			BearerToken:         data.BearerAuth.ValueString(),
			HTTPClient:          httpClient,
			GroupCreateTimeout:  5 * time.Minute,
		}),
	}
	resp.ActionData = clients
	resp.DataSourceData = clients
	resp.EphemeralResourceData = clients
	resp.ListResourceData = clients
	resp.ResourceData = clients
}

func providerRestBaseURL(serverURL string, credentials *auth.CriblConfig) string {
	return auth.ConstructBaseURL(auth.ConstructBaseURLInput{BaseURL: serverURL}, credentials)
}

func providerRestCredentials(clientOauth *providerOAuthConfig, params map[string]string, explicitParams map[string]bool) *auth.CriblConfig {
	credentials := &auth.CriblConfig{}
	if loaded, err := auth.GetCredentials(); err == nil && loaded != nil {
		credentials = loaded
	}

	if clientOauth.ClientID != "" {
		credentials.ClientID = clientOauth.ClientID
	}
	if clientOauth.ClientSecret != "" {
		credentials.ClientSecret = clientOauth.ClientSecret
	}

	credentials.OrganizationID = providerRestParam(params["organizationId"], explicitParams["organizationId"], credentials.OrganizationID, "ian")
	credentials.Workspace = providerRestParam(params["workspaceId"], explicitParams["workspaceId"], credentials.Workspace, "main")
	credentials.CloudDomain = providerRestParam(params["cloudDomain"], explicitParams["cloudDomain"], credentials.CloudDomain, "cribl.cloud")

	if value := os.Getenv("CRIBL_ONPREM_SERVER_URL"); value != "" {
		credentials.OnpremServerURL = value
	}
	if value := os.Getenv("CRIBL_ONPREM_USERNAME"); value != "" {
		credentials.OnpremUsername = value
	}
	if value := os.Getenv("CRIBL_ONPREM_PASSWORD"); value != "" {
		credentials.OnpremPassword = value
	}

	return credentials
}

func providerRestParam(providerValue string, providerSet bool, credentialValue, defaultValue string) string {
	switch {
	case providerSet:
		return providerValue
	case credentialValue != "":
		return credentialValue
	case providerValue != "":
		return providerValue
	default:
		return defaultValue
	}
}

func (p *CriblioProvider) Functions(_ context.Context) []func() function.Function {
	return []func() function.Function{}
}

func (p *CriblioProvider) Actions(_ context.Context) []func() action.Action {
	return []func() action.Action{}
}

func (p *CriblioProvider) Resources(ctx context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewAppResource,
		NewAppscopeConfigResource,
		NewCertificateResource,
		NewCollectorResource,
		NewCommitResource,
		NewCriblLakeDatasetResource,
		NewCriblLakeHouseResource,
		NewCustomBannerResource,
		NewDatabaseConnectionResource,
		NewDeployResource,
		NewWorkerGroupUpgradeResource,
		NewDestinationResource,
		NewEventBreakerRulesetResource,
		NewGlobalVarResource,
		NewGrokResource,
		NewGroupResource,
		NewGroupSystemSettingsResource,
		NewGuardRuleResource,
		NewSystemLimitsResource,
		NewHmacFunctionResource,
		NewKeyResource,
		NewLakehouseDatasetConnectionResource,
		NewLookupFileResource,
		NewMappingRulesetResource,
		NewMonitorResource,
		NewMonitorProfileResource,
		NewMonitorSharedConfigResource,
		NewMonitorSilenceResource,
		NewNotificationPolicyResource,
		NewNotificationResource,
		NewNotificationTargetResource,
		NewNotificationTemplateResource,
		NewPackResource,
		NewPackBreakersResource,
		NewPackCollectorResource,
		NewPackDestinationResource,
		NewPackLookupsResource,
		NewPackPipelineResource,
		NewPackRoutesResource,
		NewPackSourceResource,
		NewPackVarsResource,
		NewParquetSchemaResource,
		NewParserLibEntryResource,
		NewPipelineResource,
		NewProjectResource,
		NewProjectPipelineResource,
		NewRegexResource,
		NewRoutesResource,
		NewSampleResource,
		NewSchemaResource,
		NewSearchDashboardResource,
		NewSearchDashboardCategoryResource,
		NewSearchDatasetResource,
		NewSearchDatasetACLResource,
		NewSearchDatasetIntelligenceResource,
		NewSearchDatasetProviderResource,
		NewSearchDatasetRulesetResource,
		NewSearchDatatypeResource,
		NewSearchDatatypeRulesetResource,
		NewSearchEngineResource,
		NewSearchMacroResource,
		NewSearchMonitorResource,
		NewSearchSavedQueryResource,
		NewSearchSourceResource,
		NewSearchUsageGroupResource,
		NewSecretResource,
		NewSourceResource,
		NewSubscriptionResource,
		NewWorkspaceResource,
		NewWorkspaceSystemSettingsResource,
	}
}

func (p *CriblioProvider) DataSources(ctx context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		NewAppsDataSource,
		NewAppscopeConfigsDataSource,
		NewCriblLakeDatasetsDataSource,
		NewCriblLakeHousesDataSource,
		NewCustomBannersDataSource,
		NewDatabaseConnectionsDataSource,
		NewEventBreakerRulesetsDataSource,
		NewGlobalVarsDataSource,
		NewGroksDataSource,
		NewGroupsDataSource,
		NewHmacFunctionsDataSource,
		NewLookupFilesDataSource,
		NewNotificationsDataSource,
		NewPackBreakerRulesetsDataSource,
		NewPackCollectorsDataSource,
		NewPackDestinationsDataSource,
		NewPackGlobalVarsDataSource,
		NewPackLookupFilesDataSource,
		NewPackPipelinesDataSource,
		NewPackRoutingTablesDataSource,
		NewPackSourcesDataSource,
		NewPacksDataSource,
		NewParquetSchemasDataSource,
		NewParserLibEntriesDataSource,
		NewProjectsDataSource,
		NewRegexesDataSource,
		NewRoutingTablesDataSource,
		NewSamplesDataSource,
		NewSchemasDataSource,
		NewSearchDashboardCategoriesDataSource,
		NewSearchDatasetRulesetsDataSource,
		NewSearchDatasetsDataSource,
		NewSearchDatatypesDataSource,
		NewSearchMacrosDataSource,
		NewSearchSavedQueriesDataSource,
		NewSecretsDataSource,
		NewSubscriptionsDataSource,

		NewAppDataSource,
		NewAppscopeConfigDataSource,
		NewCertificateDataSource,
		NewCertificatesDataSource,
		NewCollectorDataSource,
		NewCollectorsDataSource,
		NewConfigVersionDataSource,
		NewCriblLakeDatasetDataSource,
		NewCriblLakeHouseDataSource,
		NewCustomBannerDataSource,
		NewDatabaseConnectionDataSource,
		NewDestinationDataSource,
		NewDestinationsDataSource,
		NewEventBreakerRulesetDataSource,
		NewGlobalVarDataSource,
		NewGrokDataSource,
		NewGroupDataSource,
		NewGroupSystemSettingsDataSource,
		NewGuardRuleDataSource,
		NewGuardRulesDataSource,
		NewSystemLimitsDataSource,
		NewHmacFunctionDataSource,
		NewInstanceSettingsDataSource,
		NewKeyDataSource,
		NewKeysDataSource,
		NewLookupFileDataSource,
		NewMappingRulesetDataSource,
		NewMappingsDataSource,
		NewMonitorDataSource,
		NewMonitorsDataSource,
		NewMonitorActiveAlertsDataSource,
		NewMonitorProfileDataSource,
		NewMonitorProfilesDataSource,
		NewMonitorSharedConfigDataSource,
		NewMonitorSharedConfigsDataSource,
		NewMonitorSilenceDataSource,
		NewMonitorSilencesDataSource,
		NewNotificationPolicyDataSource,
		NewNotificationPoliciesDataSource,
		NewNotificationDataSource,
		NewNotificationTargetDataSource,
		NewNotificationTargetsDataSource,
		NewNotificationTemplateDataSource,
		NewNotificationTemplatesDataSource,
		NewPackDataSource,
		NewPackBreakersDataSource,
		NewPackCollectorDataSource,
		NewPackDestinationDataSource,
		NewPackLookupsDataSource,
		NewPackPipelineDataSource,
		NewPackRoutesDataSource,
		NewPackSourceDataSource,
		NewPackVarsDataSource,
		NewParquetSchemaDataSource,
		NewParserLibEntryDataSource,
		NewPipelineDataSource,
		NewPipelinesDataSource,
		NewProjectDataSource,
		NewProjectPipelineDataSource,
		NewProjectPipelinesDataSource,
		NewRegexDataSource,
		NewRoutesDataSource,
		NewSchemaDataSource,
		NewSearchDashboardDataSource,
		NewSearchDashboardsDataSource,
		NewSearchDashboardCategoryDataSource,
		NewSearchDatasetDataSource,
		NewSearchDatasetACLDataSource,
		NewSearchDatasetIntelligenceDataSource,
		NewSearchDatasetProviderDataSource,
		NewSearchDatasetProvidersDataSource,
		NewSearchDatasetRulesetDataSource,
		NewSearchDatatypeDataSource,
		NewSearchDatatypeRulesetDataSource,
		NewSearchDatatypeRulesetsDataSource,
		NewSearchEngineDataSource,
		NewSearchEnginesDataSource,
		NewSearchMacroDataSource,
		NewSearchMonitorDataSource,
		NewSearchMonitorsDataSource,
		NewSearchSavedQueryDataSource,
		NewSearchSourceDataSource,
		NewSearchSourcesDataSource,
		NewSearchUsageGroupDataSource,
		NewSearchUsageGroupsDataSource,
		NewSecretDataSource,
		NewSourceDataSource,
		NewSourcesDataSource,
		NewSubscriptionDataSource,
		NewSystemInfoDataSource,
		NewWorkspaceDataSource,
		NewWorkspaceSystemSettingsDataSource,
		NewWorkspacesDataSource,
	}
}

func (p *CriblioProvider) EphemeralResources(ctx context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{}
}

func (p *CriblioProvider) ListResources(ctx context.Context) []func() list.ListResource {
	return []func() list.ListResource{}
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &CriblioProvider{
			version: version,
		}
	}
}
