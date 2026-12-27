// Package ratecard implements the pantechdynamics_rate_card data source.
package ratecard

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

type rateCardAPI interface {
	GetRateCard(ctx context.Context) (*client.RateCard, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource reads the published rate card.
type DataSource struct {
	api rateCardAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID                          types.String  `tfsdk:"id"`
	Currency                    types.String  `tfsdk:"currency"`
	NominalMonthHours           types.Int64   `tfsdk:"nominal_month_hours"`
	VATRateBasisPoints          types.Int64   `tfsdk:"vat_rate_basis_points"`
	PricesIncludeVAT            types.Bool    `tfsdk:"prices_include_vat"`
	DNSFreeZones                types.Int64   `tfsdk:"dns_free_zones"`
	KubernetesControlPlaneMinor types.Int64   `tfsdk:"kubernetes_control_plane_minor"`
	Meters                      []meterModel  `tfsdk:"meters"`
	Plans                       []planModel   `tfsdk:"plans"`
	ApplianceLoadBalancer       []amountModel `tfsdk:"appliance_load_balancer"`
	ObjectStorageMonthlyMinimum []amountModel `tfsdk:"object_storage_monthly_minimum"`
}

type meterModel struct {
	Meter             types.String  `tfsdk:"meter"`
	Product           types.String  `tfsdk:"product"`
	Name              types.String  `tfsdk:"name"`
	Kind              types.String  `tfsdk:"kind"`
	ReferenceQuantity types.Int64   `tfsdk:"reference_quantity"`
	ReferenceUnit     types.String  `tfsdk:"reference_unit"`
	Prices            []meterPrices `tfsdk:"prices"`
}

type meterPrices struct {
	Currency             types.String `tfsdk:"currency"`
	Priced               types.Bool   `tfsdk:"priced"`
	UnitPriceMicros      types.Int64  `tfsdk:"unit_price_micros"`
	ReferenceAmountMinor types.Int64  `tfsdk:"reference_amount_minor"`
}

type planModel struct {
	Slug     types.String     `tfsdk:"slug"`
	Name     types.String     `tfsdk:"name"`
	VCPU     types.Int64      `tfsdk:"vcpu"`
	MemoryMB types.Int64      `tfsdk:"memory_mb"`
	DiskGB   types.Int64      `tfsdk:"disk_gb"`
	Prices   []planPriceModel `tfsdk:"prices"`
}

type planPriceModel struct {
	Currency                        types.String `tfsdk:"currency"`
	ServerMonthlyMinor              types.Int64  `tfsdk:"server_monthly_minor"`
	ServerWithoutPublicAddressMinor types.Int64  `tfsdk:"server_without_public_address_monthly_minor"`
	KubernetesNodeMonthlyMinor      types.Int64  `tfsdk:"kubernetes_node_monthly_minor"`
}

type amountModel struct {
	Currency    types.String `tfsdk:"currency"`
	AmountMinor types.Int64  `tfsdk:"amount_minor"`
}

// Metadata sets the type name: pantechdynamics_rate_card.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_rate_card"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: desc} }
	num := func(desc string) schema.Attribute { return schema.Int64Attribute{Computed: true, Description: desc} }
	amounts := func(desc string) schema.Attribute {
		return schema.ListNestedAttribute{Computed: true, Description: desc, NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
			"currency":     str("\"NGN\" or \"USD\"."),
			"amount_minor": num("In minor units (kobo or cents); null when not priced in this currency."),
		}}}
	}
	resp.Schema = schema.Schema{
		Description: "Pantech's published prices: every billed meter, each plan's monthly price, and fixed charges, in NGN and USD. Prices never include VAT (vat_rate_basis_points is added to monthly bills). Use it to show or check costs in your own tooling; what you are billed follows the rate card at the time of use.",
		Attributes: map[string]schema.Attribute{
			"id":                             str("Always \"rate_card\"."),
			"currency":                       schema.StringAttribute{Optional: true, Description: "Only prices in this currency, \"NGN\" or \"USD\". Left out, both.", Validators: []validator.String{resourcekit.OneOf("NGN", "USD")}},
			"nominal_month_hours":            num("Hours in the month that monthly prices assume (730)."),
			"vat_rate_basis_points":          num("VAT added to monthly bills, in basis points: 750 is 7.5%."),
			"prices_include_vat":             schema.BoolAttribute{Computed: true, Description: "Always false."},
			"dns_free_zones":                 num("DNS zones that are free."),
			"kubernetes_control_plane_minor": num("A Kubernetes control plane's monthly price in minor units."),
			"meters": schema.ListNestedAttribute{
				Computed:    true,
				Description: "Every billed meter.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"meter":              str("The meter's id."),
					"product":            str("\"compute\", \"block_storage\", \"networking\", \"dns\", \"object_storage\", \"databases\", \"functions\" or \"container_registry\"."),
					"name":               str("What it bills."),
					"kind":               str("\"charge\", or \"credit\" for a discount (negative amounts)."),
					"reference_quantity": num("The quantity of reference_unit the reference price is for."),
					"reference_unit":     str("What reference_quantity counts, such as \"GB-month\"."),
					"prices": schema.ListNestedAttribute{Computed: true, Description: "The meter's price in each currency.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
						"currency":               str("\"NGN\" or \"USD\"."),
						"priced":                 schema.BoolAttribute{Computed: true, Description: "Whether the meter is priced in this currency."},
						"unit_price_micros":      num("One unit, in millionths of a minor unit; null when not priced."),
						"reference_amount_minor": num("reference_quantity of the unit, in minor units; null when not priced."),
					}}},
				}},
			},
			"plans": schema.ListNestedAttribute{
				Computed:    true,
				Description: "Each plan's monthly prices.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"slug":      str("The plan's slug."),
					"name":      str("Its name."),
					"vcpu":      num("vCPUs."),
					"memory_mb": num("Memory, in MB."),
					"disk_gb":   num("Disk, in GB."),
					"prices": schema.ListNestedAttribute{Computed: true, Description: "Monthly prices in each currency, in minor units; null where not priced.", NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
						"currency":             str("\"NGN\" or \"USD\"."),
						"server_monthly_minor": num("A server with its own public address."),
						"server_without_public_address_monthly_minor": num("A server in a VPC, without a public address of its own."),
						"kubernetes_node_monthly_minor":               num("A Kubernetes node of this plan."),
					}}},
				}},
			},
			"appliance_load_balancer":        amounts("An appliance load balancer's monthly price, per currency."),
			"object_storage_monthly_minimum": amounts("Object storage's monthly minimum, per currency."),
		},
	}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(rateCardAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the rate card.
func (d *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg model
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rc, err := d.api.GetRateCard(ctx)
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading the rate card", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(cfg.Currency, rc))...)
}

func fromAPIResponse(currency types.String, rc *client.RateCard) model {
	keep := func(c string) bool { return currency.IsNull() || currency.ValueString() == c }
	m := model{
		ID: types.StringValue("rate_card"), Currency: currency, NominalMonthHours: types.Int64Value(rc.NominalMonthHours),
		VATRateBasisPoints: types.Int64Value(rc.VATRateBasisPoints), PricesIncludeVAT: types.BoolValue(rc.PricesIncludeVAT),
		DNSFreeZones: types.Int64Value(rc.DNSFreeZones), KubernetesControlPlaneMinor: types.Int64Value(rc.KubernetesControlPlaneMinor),
		Meters: []meterModel{}, Plans: []planModel{}, ApplianceLoadBalancer: amountsOf(rc.ApplianceLoadBalancer, keep),
		ObjectStorageMonthlyMinimum: amountsOf(rc.ObjectStorageMonthlyMinimum, keep),
	}
	for _, mt := range rc.Meters {
		prices := []meterPrices{}
		for _, p := range mt.Prices {
			if keep(p.Currency) {
				prices = append(prices, meterPrices{Currency: types.StringValue(p.Currency), Priced: types.BoolValue(p.Priced),
					UnitPriceMicros: types.Int64PointerValue(p.UnitPriceMicros), ReferenceAmountMinor: types.Int64PointerValue(p.ReferenceAmountMinor)})
			}
		}
		m.Meters = append(m.Meters, meterModel{Meter: types.StringValue(mt.Meter), Product: types.StringValue(mt.Product), Name: types.StringValue(mt.Name),
			Kind: types.StringValue(mt.Kind), ReferenceQuantity: types.Int64Value(mt.ReferenceQuantity), ReferenceUnit: types.StringValue(mt.ReferenceUnit), Prices: prices})
	}
	for _, p := range rc.Plans {
		prices := []planPriceModel{}
		for _, pp := range p.Prices {
			if keep(pp.Currency) {
				prices = append(prices, planPriceModel{Currency: types.StringValue(pp.Currency), ServerMonthlyMinor: types.Int64PointerValue(pp.Server.AmountMinor),
					ServerWithoutPublicAddressMinor: types.Int64PointerValue(pp.ServerWithoutPublicAddress.AmountMinor), KubernetesNodeMonthlyMinor: types.Int64PointerValue(pp.KubernetesNode.AmountMinor)})
			}
		}
		m.Plans = append(m.Plans, planModel{Slug: types.StringValue(p.Slug), Name: types.StringValue(p.Name), VCPU: types.Int64Value(p.VCPU),
			MemoryMB: types.Int64Value(p.MemoryMB), DiskGB: types.Int64Value(p.DiskGB), Prices: prices})
	}
	return m
}

func amountsOf(in []client.PricingCurrencyAmount, keep func(string) bool) []amountModel {
	out := []amountModel{}
	for _, a := range in {
		if keep(a.Currency) {
			out = append(out, amountModel{Currency: types.StringValue(a.Currency), AmountMinor: types.Int64PointerValue(a.AmountMinor)})
		}
	}
	return out
}
