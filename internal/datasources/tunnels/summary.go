package tunnels

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

var _ datasource.DataSourceWithConfigure = &SummaryDataSource{}

// SummaryDataSource reads the organization's tunnel usage and limits.
type SummaryDataSource struct {
	api tunnelsAPI
}

// NewSummary is the factory the provider registers.
func NewSummary() datasource.DataSource { return &SummaryDataSource{} }

type summaryModel struct {
	ID                types.String `tfsdk:"id"`
	Domain            types.String `tfsdk:"domain"`
	ClientDownloadURL types.String `tfsdk:"client_download_url"`
	PeriodStart       types.String `tfsdk:"period_start"`
	PeriodEnd         types.String `tfsdk:"period_end"`
	Tunnels           types.Int64  `tfsdk:"tunnels"`
	FreeTunnels       types.Int64  `tfsdk:"free_tunnels"`
	BillableTunnels   types.Int64  `tfsdk:"billable_tunnels"`
	MaxTunnels        types.Int64  `tfsdk:"max_tunnels"`
	DataBytes         types.Int64  `tfsdk:"data_bytes"`
	FreeDataBytes     types.Int64  `tfsdk:"free_data_bytes"`
	BillableDataBytes types.Int64  `tfsdk:"billable_data_bytes"`
	DataCapped        types.Bool   `tfsdk:"data_capped"`
	Interstitial      types.Bool   `tfsdk:"interstitial"`
	Currency          types.String `tfsdk:"currency"`
	ExtraTunnelMinor  types.Int64  `tfsdk:"extra_tunnel_monthly_minor"`
	DataPerGBMicros   types.Int64  `tfsdk:"data_per_gb_micros"`
}

// Metadata sets the type name: pantechdynamics_tunnel_summary.
func (d *SummaryDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tunnel_summary"
}

// Schema describes the attributes.
func (d *SummaryDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: desc} }
	num := func(desc string) schema.Attribute { return schema.Int64Attribute{Computed: true, Description: desc} }
	resp.Schema = schema.Schema{
		Description: "Your organization's tunnel usage this billing period, its limits and the current prices: how many tunnels and how much data are free, what is billed, and whether visitors see a warning page. Needs tunnels:Read.",
		Attributes: map[string]schema.Attribute{
			"id":                  str("Always \"tunnel_summary\"."),
			"domain":              str("The domain tunnel host names are under."),
			"client_download_url": str("Where to download the pantech-tunnel client, or null."),
			"period_start":        str("Start of the billing period."),
			"period_end":          str("End of the billing period."),
			"tunnels":             num("Tunnels the organization has."),
			"free_tunnels":        num("Tunnels that are free (the first one)."),
			"billable_tunnels":    num("Tunnels billed this period."),
			"max_tunnels":         num("The most tunnels the organization may have."),
			"data_bytes":          num("Data served this period, in bytes."),
			"free_data_bytes":     num("Data that is free each period, in bytes."),
			"billable_data_bytes": num("Data billed this period, in bytes."),
			"data_capped": schema.BoolAttribute{Computed: true,
				Description: "True while billing is not set up: tunnels stop serving once the free data is used. Set up billing to lift it."},
			"interstitial": schema.BoolAttribute{Computed: true,
				Description: "True while browsers see a short warning page before a tunnel's site, which protects visitors from phishing on free tunnels. It goes away once billing is set up."},
			"currency":                   str("The currency of the prices, \"NGN\" or \"USD\"; null while tunnels are not priced."),
			"extra_tunnel_monthly_minor": num("One tunnel beyond the free one for a month, in minor units (kobo or cents); null while not priced."),
			"data_per_gb_micros":         num("One GB beyond the free data, in millionths of the minor unit; null while not priced."),
		},
	}
}

// Configure receives the API client from the provider.
func (d *SummaryDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(tunnelsAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the summary.
func (d *SummaryDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	s, err := d.api.GetTunnelSummary(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading the tunnel summary", err, map[string]string{client.CodeTunnelsNotEnabled: notEnabledHint})
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromSummary(s))...)
}

func fromSummary(s *client.TunnelSummary) summaryModel {
	m := summaryModel{
		ID: types.StringValue("tunnel_summary"), Domain: types.StringValue(s.Domain), ClientDownloadURL: types.StringPointerValue(s.ClientDownloadURL),
		PeriodStart: resourcekit.Timestamp(s.PeriodStart), PeriodEnd: resourcekit.Timestamp(s.PeriodEnd),
		Tunnels: types.Int64Value(s.Tunnels), FreeTunnels: types.Int64Value(s.FreeTunnels), BillableTunnels: types.Int64Value(s.BillableTunnels), MaxTunnels: types.Int64Value(s.MaxTunnels),
		DataBytes: types.Int64Value(s.DataBytes), FreeDataBytes: types.Int64Value(s.FreeDataBytes), BillableDataBytes: types.Int64Value(s.BillableDataBytes),
		DataCapped: types.BoolValue(s.DataCapped), Interstitial: types.BoolValue(s.Interstitial),
		Currency: types.StringNull(), ExtraTunnelMinor: types.Int64Null(), DataPerGBMicros: types.Int64Null(),
	}
	if s.Prices != nil {
		m.Currency = types.StringValue(s.Prices.Currency)
		m.ExtraTunnelMinor = types.Int64Value(s.Prices.ExtraTunnelMonthlyMinor)
		m.DataPerGBMicros = types.Int64Value(s.Prices.DataPerGBMicros)
	}
	return m
}
