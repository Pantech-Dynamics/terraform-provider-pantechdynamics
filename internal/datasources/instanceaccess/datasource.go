// Package instanceaccess implements the pantechdynamics_instance_access data
// source.
package instanceaccess

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// instanceAccessAPI is the part of the API client this data source needs.
type instanceAccessAPI interface {
	GetInstanceAccess(ctx context.Context, instanceID string) (*client.InstanceAccess, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource reads who connected to an instance's SSH and RDP ports over the
// last seven days.
type DataSource struct {
	api instanceAccessAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID         types.String  `tfsdk:"id"`
	InstanceID types.String  `tfsdk:"instance_id"`
	WindowDays types.Int64   `tfsdk:"window_days"`
	Available  types.Bool    `tfsdk:"available"`
	Since      types.String  `tfsdk:"since"`
	Until      types.String  `tfsdk:"until"`
	Sources    []sourceModel `tfsdk:"sources"`
}

type sourceModel struct {
	IP        types.String `tfsdk:"ip"`
	Port      types.Int64  `tfsdk:"port"`
	Service   types.String `tfsdk:"service"`
	Count     types.Int64  `tfsdk:"count"`
	FirstSeen types.String `tfsdk:"first_seen"`
	LastSeen  types.String `tfsdk:"last_seen"`
	Country   types.String `tfsdk:"country"`
	Network   types.String `tfsdk:"network"`
}

// Metadata sets the type name: pantechdynamics_instance_access.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance_access"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads who connected to an instance's SSH (port 22) and RDP (port 3389) ports over the last seven days, one entry per source address and port, the most frequent first (at most 200). " +
			"Recorded from connection metadata on the host (addresses, ports and counts), never what a connection carried. The list changes every hour, so read it for reports and checks rather than as an input that should stay stable between plans.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Equal to instance_id.",
				Computed:    true,
			},
			"instance_id": schema.StringAttribute{
				Description: "Id of the instance, starting with vm_.",
				Required:    true,
				Validators:  []validator.String{resourcekit.IDPrefix("instance", "vm_")},
			},
			"window_days": schema.Int64Attribute{
				Description: "How many days the sources cover: 7.",
				Computed:    true,
			},
			"available": schema.BoolAttribute{
				Description: "False where access records are not collected for the instance's host. sources is then empty.",
				Computed:    true,
			},
			"since": schema.StringAttribute{
				Description: "Start of the window, in RFC 3339 UTC; null when available is false.",
				Computed:    true,
			},
			"until": schema.StringAttribute{
				Description: "End of the window, in RFC 3339 UTC; null when available is false.",
				Computed:    true,
			},
			"sources": schema.ListNestedAttribute{
				Description: "One entry per source address and port, the most frequent first, at most 200. Empty until the first hour is reported.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"ip": schema.StringAttribute{
							Description: "The source address.",
							Computed:    true,
						},
						"port": schema.Int64Attribute{
							Description: "22 or 3389.",
							Computed:    true,
						},
						"service": schema.StringAttribute{
							Description: "\"ssh\" for port 22, \"rdp\" for port 3389.",
							Computed:    true,
						},
						"count": schema.Int64Attribute{
							Description: "Connections the source opened in the window.",
							Computed:    true,
						},
						"first_seen": schema.StringAttribute{
							Description: "Start of the first hour the source was seen in, in RFC 3339 UTC.",
							Computed:    true,
						},
						"last_seen": schema.StringAttribute{
							Description: "Start of the latest hour the source was seen in, in RFC 3339 UTC.",
							Computed:    true,
						},
						"country": schema.StringAttribute{
							Description: "ISO 3166-1 alpha-2 country of the address, or null until location data is available.",
							Computed:    true,
						},
						"network": schema.StringAttribute{
							Description: "The network that announces the address, or null until location data is available.",
							Computed:    true,
						},
					},
				},
			},
		},
	}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(instanceAccessAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the instance's access sources.
func (d *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg model
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}

	instanceID := cfg.InstanceID.ValueString()
	got, err := d.api.GetInstanceAccess(ctx, instanceID)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading instance access", err, readHints)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, toModel(instanceID, got))...)
}

// toModel maps the API answer to state. The answer does not repeat the
// instance id, so it comes from the configuration.
func toModel(instanceID string, a *client.InstanceAccess) model {
	sources := make([]sourceModel, 0, len(a.Sources))
	for _, s := range a.Sources {
		sources = append(sources, sourceModel{
			IP:        types.StringValue(s.IP),
			Port:      types.Int64Value(s.Port),
			Service:   types.StringValue(s.Service),
			Count:     types.Int64Value(s.Count),
			FirstSeen: resourcekit.Timestamp(s.FirstSeen),
			LastSeen:  resourcekit.Timestamp(s.LastSeen),
			Country:   resourcekit.OptionalString(s.Country),
			Network:   resourcekit.OptionalString(s.Network),
		})
	}
	return model{
		ID:         types.StringValue(instanceID),
		InstanceID: types.StringValue(instanceID),
		WindowDays: types.Int64Value(a.WindowDays),
		Available:  types.BoolValue(a.Available),
		Since:      resourcekit.Timestamp(a.Since),
		Until:      resourcekit.Timestamp(a.Until),
		Sources:    sources,
	}
}

var readHints = map[string]string{
	"RESOURCE_NOT_FOUND": "No instance with this id exists in your organization. Check instance_id.",
	"FORBIDDEN":          "Your role, or an access policy, does not allow instances:Read on this instance.",
}
