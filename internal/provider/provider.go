// Package provider wires the Pantech Dynamics Terraform provider together.
package provider

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/alerttypes"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/apps"
	dsbucket "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/bucket"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/certificates"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/cloudproviders"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/containerrepositories"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/databasecacert"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/databaseengines"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/diskofferings"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/dnsrecords"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/domaintlds"
	dsdynamicip "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/dynamicip"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/goals"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/iam"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/images"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/instanceaccess"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/instancesizing"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/ippreset"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/kubernetescosts"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/kubernetesversions"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/lookups"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/plans"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/ratecard"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/regions"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/resourcemap"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/sharedbuckets"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/tunnels"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/webhookeventtypes"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/accesspolicy"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/accesspolicyattachment"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/accesssettings"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/alertrule"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/bucket"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/bucketdomain"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/bucketnotification"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/bucketshare"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/certificate"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/certificateimport"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/cloudconnection"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/cloudconnectionfederation"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/containerrepository"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/database"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/databaseencryptionkey"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/databaseprivateendpoint"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/databasesnapshot"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/dnsrecord"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/dnszone"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/domain"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/dynamicip"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/firewallrule"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/function"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/functionkey"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/functionschedule"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/functionsecret"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/goal"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/image"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/instance"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/kubernetesaddon"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/kubernetescluster"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/kubernetescostinsights"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/kubernetesnodepool"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/loadbalancer"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/network"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/objectstoragekey"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/objectstoragesettings"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/portforward"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/publicip"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/registrynamespace"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/registrytoken"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/securitygroup"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/snapshot"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/snapshotschedule"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/sshkey"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/subnet"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/team"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/tunnel"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/tunnelcredential"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/tunneldomain"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/volume"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/webhook"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/ephemeral"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const (
	envBaseURL        = "PANTECHDYNAMICS_BASE_URL"
	envAPIKey         = "PANTECHDYNAMICS_API_KEY"
	envRequestTimeout = "PANTECHDYNAMICS_REQUEST_TIMEOUT"
)

var (
	_ provider.Provider                       = &PantechDynamicsProvider{}
	_ provider.ProviderWithEphemeralResources = &PantechDynamicsProvider{}
)

// PantechDynamicsProvider implements provider.Provider.
type PantechDynamicsProvider struct {
	// version is "dev" for local builds, "test" in acceptance tests, and the
	// release version otherwise.
	version string
	// userAgentProduct, when set by an embedding program, goes in front of
	// the provider's own User-Agent token.
	userAgentProduct string
}

// providerModel maps the provider block in HCL to Go.
type providerModel struct {
	BaseURL        types.String `tfsdk:"base_url"`
	APIKey         types.String `tfsdk:"api_key"`
	RequestTimeout types.String `tfsdk:"request_timeout"`
}

// New returns a provider factory, as the framework expects.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &PantechDynamicsProvider{version: version}
	}
}

// NewWithUserAgent returns a provider factory whose API calls identify the
// embedding program first: product is a User-Agent product token such as
// "pulumi-pantech/1.0.0". An empty or invalid product is left out, so the
// User-Agent is then exactly New's.
func NewWithUserAgent(version, product string) func() provider.Provider {
	if !client.ValidUserAgentProduct(product) {
		product = ""
	}
	return func() provider.Provider {
		return &PantechDynamicsProvider{version: version, userAgentProduct: product}
	}
}

// Metadata sets the provider type name, which prefixes every resource name.
func (p *PantechDynamicsProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "pantechdynamics"
	resp.Version = p.version
}

// Schema describes the provider block.
func (p *PantechDynamicsProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manage Pantech Dynamics cloud resources.",
		Attributes: map[string]schema.Attribute{
			"base_url": schema.StringAttribute{
				Description: "Base URL of the Pantech Dynamics public API, including the /public/v1 prefix: https://api.pantechdynamics.com/public/v1 in production. It must use https, so the API key is never sent unencrypted (plain http is accepted only for a loopback address on the same machine, for local testing). A wrong prefix makes every call fail with 404 GATEWAY_NO_ROUTE. Can also be set with the " + envBaseURL + " environment variable.",
				Optional:    true,
			},
			"api_key": schema.StringAttribute{
				Description: "API key (starts with PAN_). Can also be set with the " + envAPIKey + " environment variable.",
				Optional:    true,
				Sensitive:   true,
			},
			"request_timeout": schema.StringAttribute{
				Description: "How long a single API request may take before it is abandoned, as a duration such as \"90s\" or \"2m\". Defaults to 60s. Raise it if the API is slow: some calls have taken over a minute. A request that times out is retried where it is safe to, so a call can take up to three times this long. It does not limit how long an apply waits for a resource: that is the timeouts block on each resource. Can also be set with the " + envRequestTimeout + " environment variable.",
				Optional:    true,
			},
		},
	}
}

// Configure builds the API client once and hands it to every resource and data
// source. Terraform calls it on each run, after the provider block is evaluated.
func (p *PantechDynamicsProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var cfg providerModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	c, diags := newClient(cfg, p.version, client.WithUserAgentProduct(p.userAgentProduct))
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	resp.ResourceData = c
	resp.DataSourceData = c
	resp.EphemeralResourceData = c
}

// newClient resolves the settings (HCL first, then environment) and builds the
// API client. It is separate from Configure so it can be tested without a
// Terraform run.
func newClient(cfg providerModel, version string, extra ...client.Option) (*client.Client, diag.Diagnostics) {
	var diags diag.Diagnostics

	baseURL := valueOrEnv(cfg.BaseURL, envBaseURL)
	apiKey := valueOrEnv(cfg.APIKey, envAPIKey)

	if baseURL == "" {
		diags.AddAttributeError(path.Root("base_url"), "Missing base_url",
			"Set base_url in the provider block or the "+envBaseURL+" environment variable, for example https://api.pantechdynamics.com/public/v1.")
	}
	if apiKey == "" {
		diags.AddAttributeError(path.Root("api_key"), "Missing api_key",
			"Set api_key in the provider block or the "+envAPIKey+" environment variable.")
	}
	if diags.HasError() {
		return nil, diags
	}

	opts, optDiags := clientOptions(cfg)
	diags.Append(optDiags...)
	if diags.HasError() {
		return nil, diags
	}

	c, err := client.New(baseURL, apiKey, version, append(opts, extra...)...)
	if err != nil {
		// client.New never echoes the API key in its errors.
		diags.AddAttributeError(path.Root("base_url"), "Invalid provider configuration", err.Error())
		return nil, diags
	}
	return c, diags
}

// clientOptions turns the optional settings into client options. An unset
// request_timeout adds none, so the client keeps its own default.
func clientOptions(cfg providerModel) ([]client.Option, diag.Diagnostics) {
	var diags diag.Diagnostics
	raw := valueOrEnv(cfg.RequestTimeout, envRequestTimeout)
	if raw == "" {
		return nil, diags
	}
	d, err := parseRequestTimeout(raw)
	if err != nil {
		diags.AddAttributeError(path.Root("request_timeout"), "Invalid request_timeout", err.Error())
		return nil, diags
	}
	return []client.Option{client.WithTimeout(d)}, diags
}

// parseRequestTimeout reads a Go duration such as "90s" or "2m" and requires it
// to be positive. A bare number such as "90" is refused, because it has no unit.
func parseRequestTimeout(raw string) (time.Duration, error) {
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%q is not a duration. Use a number with a unit, for example \"90s\" or \"2m\"", raw)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%q must be greater than zero", raw)
	}
	return d, nil
}

// Resources lists the resources this provider offers.
func (p *PantechDynamicsProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		accesspolicy.New,
		accesspolicyattachment.New,
		accesssettings.New,
		alertrule.New,
		certificate.New,
		certificateimport.New,
		bucket.New,
		bucketdomain.New,
		bucketnotification.New,
		bucketshare.New,
		containerrepository.New,
		database.New,
		databaseencryptionkey.New,
		databaseprivateendpoint.New,
		databasesnapshot.New,
		cloudconnection.New,
		cloudconnectionfederation.New,
		dnsrecord.New,
		dnszone.New,
		domain.New,
		dynamicip.New,
		firewallrule.New,
		registrynamespace.New,
		objectstoragekey.New,
		objectstoragesettings.New,
		registrytoken.New,
		image.New,
		instance.New,
		kubernetescluster.New,
		kubernetesnodepool.New,
		kubernetesaddon.New,
		kubernetescostinsights.New,
		loadbalancer.New,
		network.New,
		portforward.New,
		publicip.New,
		securitygroup.New,
		snapshot.New,
		snapshotschedule.New,
		sshkey.New,
		subnet.New,
		tunnel.New,
		tunneldomain.New,
		tunnelcredential.New,
		team.New,
		team.NewMembership,
		volume.New,
		webhook.New,
		function.New,
		functionkey.New,
		functionschedule.New,
		functionsecret.New,
		goal.New,
	}
}

// EphemeralResources lists the ephemeral resources this provider offers:
// values Terraform keeps for one run only, never in the plan or state.
func (p *PantechDynamicsProvider) EphemeralResources(_ context.Context) []func() ephemeral.EphemeralResource {
	return []func() ephemeral.EphemeralResource{
		certificates.NewExportEphemeral,
	}
}

// DataSources lists the data sources this provider offers.
func (p *PantechDynamicsProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		alerttypes.New,
		dsbucket.New,
		goals.New,
		resourcemap.New,
		certificates.New,
		certificates.NewExport,
		containerrepositories.New,
		containerrepositories.NewSingle,
		cloudproviders.New,
		databasecacert.New,
		databaseengines.New,
		diskofferings.New,
		iam.NewActions,
		iam.NewDocument,
		iam.NewPolicy,
		dnsrecords.New,
		domaintlds.New,
		dsdynamicip.New,
		images.New,
		images.NewSingle,
		instanceaccess.New,
		instancesizing.New,
		kubernetescosts.New,
		kubernetesversions.New,
		lookups.NewDatabase,
		lookups.NewDNSZone,
		lookups.NewDomain,
		lookups.NewInstance,
		lookups.NewKubernetesCluster,
		lookups.NewLoadBalancer,
		lookups.NewNetwork,
		lookups.NewSecurityGroup,
		lookups.NewSSHKey,
		plans.New,
		plans.NewSingle,
		regions.New,
		regions.NewSingle,
		sharedbuckets.New,
		apps.New,
		ippreset.New,
		ratecard.New,
		tunnels.New,
		tunnels.NewSummary,
		webhookeventtypes.New,
	}
}

// valueOrEnv prefers an explicit HCL value over the environment variable.
func valueOrEnv(v types.String, env string) string {
	if !v.IsNull() && !v.IsUnknown() {
		return v.ValueString()
	}
	return os.Getenv(env)
}
