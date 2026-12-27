// Package ippreset implements the pantechdynamics_ip_preset data source.
package ippreset

import (
	"context"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

type presetAPI interface {
	GetIPPreset(ctx context.Context, name string) (*client.IPPreset, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource reads one managed list of address ranges.
type DataSource struct {
	api presetAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID        types.String   `tfsdk:"id"`
	Name      types.String   `tfsdk:"name"`
	CIDRs     []types.String `tfsdk:"cidrs"`
	UpdatedAt types.String   `tfsdk:"updated_at"`
	Source    types.String   `tfsdk:"source"`
}

// Metadata sets the type name: pantechdynamics_ip_preset.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ip_preset"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "The address ranges of a managed preset, such as \"cloudflare\": the ranges cidr_presets and trusted_proxies on pantechdynamics_load_balancer, and source_preset on pantechdynamics_security_group, stand for. " +
			"The platform keeps them current, so prefer the presets there; read this to allow the same ranges somewhere else, such as a firewall rule or a database's access_rules.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Computed: true, Description: "The preset's name."},
			"name": schema.StringAttribute{Required: true, Description: "The preset: \"cloudflare\".", Validators: []validator.String{resourcekit.OneOf("cloudflare")}},
			"cidrs": schema.ListAttribute{
				Computed: true, ElementType: types.StringType,
				Description: "The IPv4 and IPv6 ranges, as published. The order is the API's.",
			},
			"updated_at": schema.StringAttribute{Computed: true, Description: "When the ranges last changed, or null."},
			"source":     schema.StringAttribute{Computed: true, Description: "Where the ranges are published."},
		},
	}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(presetAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the preset.
func (d *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg model
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, err := d.api.GetIPPreset(ctx, cfg.Name.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "IP preset not found", "There is no preset named "+cfg.Name.ValueString()+". The presets are: cloudflare.")
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading the IP preset", err, nil)
		return
	}
	m := model{ID: types.StringValue(p.Name), Name: types.StringValue(p.Name), CIDRs: make([]types.String, 0, len(p.CIDRs)),
		UpdatedAt: resourcekit.Timestamp(p.UpdatedAt), Source: types.StringValue(p.Source)}
	for _, c := range p.CIDRs {
		m.CIDRs = append(m.CIDRs, types.StringValue(c))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}
