// Package resourcemap implements the pantechdynamics_resource_map data source.
package resourcemap

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// resourceMapAPI is the part of the API client this data source needs.
type resourceMapAPI interface {
	GetResourceMap(ctx context.Context) (*client.ResourceMap, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource reads the organization's resource map.
type DataSource struct{ api resourceMapAPI }

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID      types.String `tfsdk:"id"`
	Nodes   []nodeModel  `tfsdk:"nodes"`
	Edges   []edgeModel  `tfsdk:"edges"`
	Partial []string     `tfsdk:"partial"`
}

type nodeModel struct {
	ID          types.String `tfsdk:"id"`
	Kind        types.String `tfsdk:"kind"`
	Name        types.String `tfsdk:"name"`
	Status      types.String `tfsdk:"status"`
	Zone        types.String `tfsdk:"zone"`
	MonthlyCost *moneyModel  `tfsdk:"monthly_cost"`
}

type moneyModel struct {
	AmountMinor types.Int64  `tfsdk:"amount_minor"`
	Currency    types.String `tfsdk:"currency"`
}

type edgeModel struct {
	From        types.String `tfsdk:"from"`
	To          types.String `tfsdk:"to"`
	Kind        types.String `tfsdk:"kind"`
	HowKnown    types.String `tfsdk:"how_known"`
	BytesFromTo types.Int64  `tfsdk:"bytes_from_to"`
	BytesToFrom types.Int64  `tfsdk:"bytes_to_from"`
}

// Metadata sets the type name: pantechdynamics_resource_map.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_resource_map"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	computed := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Description: description, Computed: true}
	}
	resp.Schema = schema.Schema{
		Description: "Reads everything your organization runs on one map: instances, volumes, VPC networks, subnets, public IPs, load balancers, managed databases, buckets, Kubernetes clusters and functions, " +
			"what each has cost this calendar month so far (before VAT), and how they connect. Each kind is on the map only where the key's member may read it, and costs need billing:Read. " +
			"A kind that could not be read in time is left out and named in partial. Costs and traffic change all the time, so use it for reports, outputs and check blocks rather than as an input that should stay stable between plans.",
		Attributes: map[string]schema.Attribute{
			"id": computed("Always \"resource_map\"."),
			"nodes": schema.ListNestedAttribute{
				Description: "Every resource on the map, by kind and then name. Deleted ones are left out.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":     computed("The resource's id."),
					"kind":   computed("\"instance\", \"volume\", \"network\", \"subnet\", \"public_ip\", \"load_balancer\", \"database\", \"bucket\", \"kubernetes_cluster\" or \"function\"."),
					"name":   computed("The resource's name; a public IP's is its address."),
					"status": computed("The resource's state as its own endpoint reports it, such as running, stopped or active."),
					"zone":   computed("The zone the resource is in; null for a bucket, which belongs to a region."),
					"monthly_cost": schema.SingleNestedAttribute{
						Description: "What the resource has cost this calendar month so far (UTC), before VAT; null when billing could not answer in time or the key's member may not read billing.",
						Computed:    true,
						Attributes: map[string]schema.Attribute{
							"amount_minor": schema.Int64Attribute{Description: "The amount in minor units (kobo or cents).", Computed: true},
							"currency":     computed("NGN or USD: your organization's billing currency."),
						},
					},
				}},
			},
			"edges": schema.ListNestedAttribute{
				Description: "The links between nodes. Both ends of every edge are in nodes.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"from": computed("A node's id."),
					"to":   computed("A node's id."),
					"kind": computed("\"attached_to\" (a volume attached to an instance), \"in_subnet\", \"in_network\", \"ip_of\" (a public IP on an instance or load balancer), " +
						"\"targets\" (a load balancer sending traffic to an instance), \"database_network\" (a managed database in a subnet) or \"traffic\" (two of your instances exchanged data over the last 24 hours)."),
					"how_known":     computed("\"configured\" from the resources' settings, or \"measured\" from the traffic recorded over the last 24 hours."),
					"bytes_from_to": schema.Int64Attribute{Description: "Bytes from sent to over the last 24 hours; null on a configured edge.", Computed: true},
					"bytes_to_from": schema.Int64Attribute{Description: "Bytes to sent back to from over the last 24 hours; null on a configured edge.", Computed: true},
				}},
			},
			"partial": schema.ListAttribute{
				Description: "The kinds that could not be read in time and are missing from nodes, and \"traffic\" when the measured edges are missing. Empty when the map is complete.",
				Computed:    true, ElementType: types.StringType,
			},
		},
	}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(resourceMapAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the map.
func (d *DataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	m, err := d.api.GetResourceMap(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading the resource map", err, readHints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, toModel(m))...)
}

func toModel(m *client.ResourceMap) model {
	out := model{ID: types.StringValue("resource_map"), Nodes: []nodeModel{}, Edges: []edgeModel{}, Partial: []string{}}
	for _, n := range m.Nodes {
		nm := nodeModel{
			ID: types.StringValue(n.ID), Kind: types.StringValue(n.Kind), Name: types.StringValue(n.Name),
			Status: types.StringValue(n.Status), Zone: resourcekit.OptionalString(n.Zone),
		}
		if c := n.MonthlyCost; c != nil {
			nm.MonthlyCost = &moneyModel{AmountMinor: types.Int64Value(c.AmountMinor), Currency: types.StringValue(c.Currency)}
		}
		out.Nodes = append(out.Nodes, nm)
	}
	for _, e := range m.Edges {
		out.Edges = append(out.Edges, edgeModel{
			From: types.StringValue(e.From), To: types.StringValue(e.To), Kind: types.StringValue(e.Kind), HowKnown: types.StringValue(e.HowKnown),
			BytesFromTo: types.Int64PointerValue(e.BytesFromTo), BytesToFrom: types.Int64PointerValue(e.BytesToFrom),
		})
	}
	out.Partial = append(out.Partial, m.Partial...)
	return out
}

var readHints = map[string]string{
	"ACCESS_DENIED": "The resource map needs instances:Read; each other kind is on it only where you may read it.",
	"FORBIDDEN":     "The member who created this API key may not read this organization's instances.",
}
