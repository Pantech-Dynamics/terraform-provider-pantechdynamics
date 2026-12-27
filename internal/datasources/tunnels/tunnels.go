// Package tunnels implements the pantechdynamics_tunnels and
// pantechdynamics_tunnel_summary data sources.
package tunnels

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// tunnelsAPI is the part of the API client these data sources need.
type tunnelsAPI interface {
	ListTunnels(ctx context.Context) ([]client.Tunnel, error)
	GetTunnelSummary(ctx context.Context) (*client.TunnelSummary, error)
}

const notEnabledHint = "Pantech Tunnel is in closed beta and not enabled for your organization yet. Contact Pantech support to request access."

var _ datasource.DataSourceWithConfigure = &ListDataSource{}

// ListDataSource lists the organization's tunnels.
type ListDataSource struct {
	api tunnelsAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &ListDataSource{} }

type listModel struct {
	ID      types.String  `tfsdk:"id"`
	Tunnels []tunnelModel `tfsdk:"tunnels"`
}

type tunnelModel struct {
	ID             types.String  `tfsdk:"id"`
	Name           types.String  `tfsdk:"name"`
	Hostname       types.String  `tfsdk:"hostname"`
	URL            types.String  `tfsdk:"url"`
	Description    types.String  `tfsdk:"description"`
	Status         types.String  `tfsdk:"status"`
	TakedownReason types.String  `tfsdk:"takedown_reason"`
	Connections    types.Int64   `tfsdk:"connections"`
	LastSeenAt     types.String  `tfsdk:"last_seen_at"`
	BytesIn        types.Int64   `tfsdk:"bytes_in_this_month"`
	BytesOut       types.Int64   `tfsdk:"bytes_out_this_month"`
	Requests       types.Int64   `tfsdk:"requests_this_month"`
	CustomDomains  []domainModel `tfsdk:"custom_domains"`
	RunCommand     types.String  `tfsdk:"run_command"`
	CreatedAt      types.String  `tfsdk:"created_at"`
}

type domainModel struct {
	ID       types.String `tfsdk:"id"`
	Hostname types.String `tfsdk:"hostname"`
	Status   types.String `tfsdk:"status"`
	Serving  types.Bool   `tfsdk:"serving"`
}

// Metadata sets the type name: pantechdynamics_tunnels.
func (d *ListDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tunnels"
}

// Schema describes the attributes.
func (d *ListDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: desc} }
	num := func(desc string) schema.Attribute { return schema.Int64Attribute{Computed: true, Description: desc} }
	resp.Schema = schema.Schema{
		Description: "Lists your organization's tunnels (pantechdynamics_tunnel), with whether a client is connected and their traffic this month. Needs tunnels:Read.",
		Attributes: map[string]schema.Attribute{
			"id": str("Always \"tunnels\"."),
			"tunnels": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The tunnels.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":                   str("The tunnel's id (tun_...)."),
					"name":                 str("Its name."),
					"hostname":             str("Its public host name."),
					"url":                  str("Its public address."),
					"description":          str("Its description."),
					"status":               str("\"online\", \"offline\" or \"taken_down\"."),
					"takedown_reason":      str("Why Pantech took it down, or null."),
					"connections":          num("How many clients are connected now."),
					"last_seen_at":         str("When a client was last connected, or null."),
					"bytes_in_this_month":  num("Bytes received from visitors this month."),
					"bytes_out_this_month": num("Bytes sent to visitors this month."),
					"requests_this_month":  num("Requests served this month."),
					"custom_domains": schema.ListNestedAttribute{
						Computed:    true,
						Description: "Its custom domains (pantechdynamics_tunnel_domain).",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"id":       str("The domain's id (tud_...)."),
							"hostname": str("The host name."),
							"status":   str("\"pending_verification\", \"verified\" or \"failed\"."),
							"serving":  schema.BoolAttribute{Computed: true, Description: "Whether the edges serve it."},
						}},
					},
					"run_command": str("The command that serves it from your machine."),
					"created_at":  str("When it was created."),
				}},
			},
		},
	}
}

// Configure receives the API client from the provider.
func (d *ListDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

// Read lists the tunnels.
func (d *ListDataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ts, err := d.api.ListTunnels(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error listing tunnels", err, map[string]string{client.CodeTunnelsNotEnabled: notEnabledHint})
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromTunnels(ts))...)
}

func fromTunnels(ts []client.Tunnel) listModel {
	m := listModel{ID: types.StringValue("tunnels"), Tunnels: make([]tunnelModel, 0, len(ts))}
	for _, t := range ts {
		domains := make([]domainModel, 0, len(t.CustomDomains))
		for _, cd := range t.CustomDomains {
			domains = append(domains, domainModel{ID: types.StringValue(cd.ID), Hostname: types.StringValue(cd.Hostname), Status: types.StringValue(cd.Status), Serving: types.BoolValue(cd.Serving)})
		}
		m.Tunnels = append(m.Tunnels, tunnelModel{
			ID: types.StringValue(t.ID), Name: types.StringValue(t.Name), Hostname: types.StringValue(t.Hostname), URL: types.StringValue(t.URL),
			Description: types.StringValue(t.Description), Status: types.StringValue(t.Status), TakedownReason: types.StringPointerValue(t.TakedownReason),
			Connections: types.Int64Value(int64(len(t.Connections))), LastSeenAt: resourcekit.Timestamp(t.LastSeenAt),
			BytesIn: types.Int64Value(t.TrafficThisMonth.BytesIn), BytesOut: types.Int64Value(t.TrafficThisMonth.BytesOut), Requests: types.Int64Value(t.TrafficThisMonth.Requests),
			CustomDomains: domains, RunCommand: types.StringValue(t.RunCommand), CreatedAt: resourcekit.Timestamp(t.CreatedAt),
		})
	}
	return m
}
