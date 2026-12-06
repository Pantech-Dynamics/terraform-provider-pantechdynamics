// Package instancesizing implements the pantechdynamics_instance_sizing data
// source.
package instancesizing

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// instanceSizingAPI is the part of the API client this data source needs.
type instanceSizingAPI interface {
	GetInstanceSizing(ctx context.Context, instanceID string) (*client.InstanceSizing, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource reads what an instance costs and whether its plan fits.
type DataSource struct {
	api instanceSizingAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID           types.String     `tfsdk:"id"`
	InstanceID   types.String     `tfsdk:"instance_id"`
	Plan         planModel        `tfsdk:"plan"`
	MonthlyPrice *moneyModel      `tfsdk:"monthly_price"`
	MonthToDate  *moneyModel      `tfsdk:"month_to_date"`
	Usage        usageModel       `tfsdk:"usage"`
	Verdict      types.String     `tfsdk:"verdict"`
	Reason       types.String     `tfsdk:"reason"`
	Partner      types.Bool       `tfsdk:"partner_recommendation"`
	Suggestion   *suggestionModel `tfsdk:"suggestion"`
	Source       types.String     `tfsdk:"source"`
	AsOf         types.String     `tfsdk:"as_of"`
}

type planModel struct {
	ID   types.String `tfsdk:"id"`
	Name types.String `tfsdk:"name"`
}

type moneyModel struct {
	AmountMinor types.Int64  `tfsdk:"amount_minor"`
	Currency    types.String `tfsdk:"currency"`
}

type usageModel struct {
	WindowDays       types.Int64   `tfsdk:"window_days"`
	CPUAvgPercent    types.Float64 `tfsdk:"cpu_avg_percent"`
	CPUP95Percent    types.Float64 `tfsdk:"cpu_p95_percent"`
	MemoryAvgPercent types.Float64 `tfsdk:"memory_avg_percent"`
	MemoryP95Percent types.Float64 `tfsdk:"memory_p95_percent"`
	DiskUsedPercent  types.Float64 `tfsdk:"disk_used_percent"`
}

type suggestionModel struct {
	Plan              planModel    `tfsdk:"plan"`
	MonthlyPrice      moneyModel   `tfsdk:"monthly_price"`
	MonthlyDifference moneyModel   `tfsdk:"monthly_difference"`
	How               types.String `tfsdk:"how"`
}

// Metadata sets the type name: pantechdynamics_instance_sizing.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance_sizing"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Reads what an instance costs, how much of its plan it uses, and whether the plan is the right size, with a better-fitting plan when there is one. " +
			"Nothing about the instance changes. The figures change all the time, so read them for reports and check blocks rather than as an input that should stay stable between plans.",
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
			"plan":          planAttribute("The instance's current plan."),
			"monthly_price": moneyAttribute("What the instance costs for a full month (730 hours), before VAT; null when it cannot be priced."),
			"month_to_date": moneyAttribute("What the instance has cost so far this billing period, before VAT; null when billing has no figure."),
			"usage": schema.SingleNestedAttribute{
				Description: "How much of its plan the instance used, in percent.",
				Computed:    true,
				Attributes: map[string]schema.Attribute{
					"window_days":        schema.Int64Attribute{Description: "How many days of measurements the figures cover, at most 7; 0 when there are none.", Computed: true},
					"cpu_avg_percent":    percentAttribute("Average CPU use, or null where it was not measured."),
					"cpu_p95_percent":    percentAttribute("95th percentile of CPU use, or null where it was not measured."),
					"memory_avg_percent": percentAttribute("Average memory use, or null where it was not measured."),
					"memory_p95_percent": percentAttribute("95th percentile of memory use, or null where it was not measured."),
					"disk_used_percent":  percentAttribute("How full the instance's system disk is, or null where it was not measured."),
				},
			},
			"verdict": schema.StringAttribute{
				Description: "\"right_size\", \"too_small\", \"too_big\", \"not_enough_data\" when it cannot be judged (less than 24 hours of measurements, memory not measured inside the instance, or no prices to compare right now; reason says which), " +
					"or \"idle\" when it has done almost nothing for a week: no plan is suggested, and nothing is ever stopped for you.",
				Computed: true,
			},
			"reason": schema.StringAttribute{
				Description: "The verdict in a plain sentence.",
				Computed:    true,
			},
			"partner_recommendation": schema.BoolAttribute{
				Description: "True when our sizing partner's recommendation produced or agreed with this advice. The advice only ever names Pantech plans, and reason is always Pantech's.",
				Computed:    true,
			},
			"suggestion": schema.SingleNestedAttribute{
				Description: "The plan to move to; null when there is none to suggest, as for a right_size instance or one too small for the largest plan.",
				Computed:    true,
				Attributes: map[string]schema.Attribute{
					"plan":               planAttribute("The suggested plan."),
					"monthly_price":      moneyAttribute("What a full month (730 hours) on the suggested plan costs, before VAT."),
					"monthly_difference": moneyAttribute("The suggested plan's monthly price minus the current one's: negative when it costs less."),
					"how": schema.StringAttribute{
						Description: "\"resize\" to resize the instance in place, or \"new_instance\" to create a new instance and move to it, because an instance's disk cannot shrink.",
						Computed:    true,
					},
				},
			},
			"source": schema.StringAttribute{
				Description: "\"measured_in_vm\" or \"measured_by_platform\".",
				Computed:    true,
			},
			"as_of": schema.StringAttribute{
				Description: "When the figures were read, in RFC 3339 UTC.",
				Computed:    true,
			},
		},
	}
}

func planAttribute(description string) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Description: description,
		Computed:    true,
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Description: "The plan's id.", Computed: true},
			"name": schema.StringAttribute{Description: "The plan's name.", Computed: true},
		},
	}
}

func moneyAttribute(description string) schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Description: description,
		Computed:    true,
		Attributes: map[string]schema.Attribute{
			"amount_minor": schema.Int64Attribute{Description: "The amount in minor units (kobo or cents).", Computed: true},
			"currency":     schema.StringAttribute{Description: "NGN or USD: your organization's billing currency.", Computed: true},
		},
	}
}

func percentAttribute(description string) schema.Float64Attribute {
	return schema.Float64Attribute{Description: description, Computed: true}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(instanceSizingAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the instance's cost and size.
func (d *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	// Only the id is read from the configuration: the nested objects are
	// null in it, which the model's required ones cannot hold.
	var id types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("instance_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}

	got, err := d.api.GetInstanceSizing(ctx, id.ValueString())
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading instance sizing", err, readHints)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, toModel(id.ValueString(), got))...)
}

func toModel(instanceID string, s *client.InstanceSizing) model {
	m := model{
		ID:           types.StringValue(instanceID),
		InstanceID:   types.StringValue(instanceID),
		Plan:         toPlan(s.Plan),
		MonthlyPrice: toOptionalMoney(s.MonthlyPrice),
		MonthToDate:  toOptionalMoney(s.MonthToDate),
		Verdict:      types.StringValue(s.Verdict),
		Reason:       types.StringValue(s.Reason),
		Partner:      types.BoolValue(s.PartnerRecommendation),
		Source:       types.StringValue(s.Source),
		AsOf:         resourcekit.Timestamp(s.AsOf),
		Usage: usageModel{
			WindowDays:       types.Int64Value(s.Usage.WindowDays),
			CPUAvgPercent:    types.Float64PointerValue(s.Usage.CPUAvgPercent),
			CPUP95Percent:    types.Float64PointerValue(s.Usage.CPUP95Percent),
			MemoryAvgPercent: types.Float64PointerValue(s.Usage.MemoryAvgPercent),
			MemoryP95Percent: types.Float64PointerValue(s.Usage.MemoryP95Percent),
			DiskUsedPercent:  types.Float64PointerValue(s.Usage.DiskUsedPercent),
		},
	}
	if g := s.Suggestion; g != nil {
		m.Suggestion = &suggestionModel{
			Plan:              toPlan(g.Plan),
			MonthlyPrice:      toMoney(g.MonthlyPrice),
			MonthlyDifference: toMoney(g.MonthlyDifference),
			How:               types.StringValue(g.How),
		}
	}
	return m
}

func toPlan(p client.SizingPlan) planModel {
	return planModel{ID: types.StringValue(p.ID), Name: types.StringValue(p.Name)}
}

// toOptionalMoney keeps an amount the API does not know null.
func toOptionalMoney(m *client.Money) *moneyModel {
	if m == nil {
		return nil
	}
	out := toMoney(*m)
	return &out
}

func toMoney(m client.Money) moneyModel {
	return moneyModel{AmountMinor: types.Int64Value(m.AmountMinor), Currency: types.StringValue(m.Currency)}
}

var readHints = map[string]string{
	"RESOURCE_NOT_FOUND": "No instance with this id exists in your organization. Check instance_id.",
	"FORBIDDEN":          "Your role, or an access policy, does not allow instances:Read on this instance.",
}
