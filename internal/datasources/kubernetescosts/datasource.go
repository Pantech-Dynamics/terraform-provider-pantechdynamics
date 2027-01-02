// Package kubernetescosts implements the
// pantechdynamics_kubernetes_cluster_costs data source: what a managed
// Kubernetes cluster's nodes cost over a window of days, and how that cost
// splits between its namespaces or workloads.
package kubernetescosts

import (
	"context"
	"fmt"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// costsAPI is the part of the API client this data source needs.
type costsAPI interface {
	GetKubernetesClusterCosts(ctx context.Context, clusterID string, q client.KubernetesCostQuery) (*client.KubernetesCosts, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource reads one cluster's cost breakdown.
type DataSource struct {
	api costsAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID                types.String   `tfsdk:"id"`
	ClusterID         types.String   `tfsdk:"cluster_id"`
	From              types.String   `tfsdk:"from"`
	To                types.String   `tfsdk:"to"`
	GroupBy           types.String   `tfsdk:"group_by"`
	Currency          types.String   `tfsdk:"currency"`
	Priced            types.Bool     `tfsdk:"priced"`
	State             types.String   `tfsdk:"state"`
	UsageAvailable    types.Bool     `tfsdk:"usage_available"`
	TotalMinor        types.Int64    `tfsdk:"total_minor"`
	AllocatedMinor    types.Int64    `tfsdk:"allocated_minor"`
	IdleMinor         types.Int64    `tfsdk:"idle_minor"`
	SharedMinor       types.Int64    `tfsdk:"shared_minor"`
	ObservedNodeHours types.Float64  `tfsdk:"observed_node_hours"`
	Items             []itemModel    `tfsdk:"items"`
	Daily             []dayModel     `tfsdk:"daily"`
	Forecast          *forecastModel `tfsdk:"forecast"`
}

type itemModel struct {
	Namespace             types.String  `tfsdk:"namespace"`
	Workload              types.String  `tfsdk:"workload"`
	Kind                  types.String  `tfsdk:"kind"`
	CostMinor             types.Int64   `tfsdk:"cost_minor"`
	CPUCostMinor          types.Int64   `tfsdk:"cpu_cost_minor"`
	MemoryCostMinor       types.Int64   `tfsdk:"memory_cost_minor"`
	CPURequestCoreHours   types.Float64 `tfsdk:"cpu_request_core_hours"`
	CPUUsedCoreHours      types.Float64 `tfsdk:"cpu_used_core_hours"`
	MemoryRequestGiBHours types.Float64 `tfsdk:"memory_request_gib_hours"`
	MemoryUsedGiBHours    types.Float64 `tfsdk:"memory_used_gib_hours"`
	Restarts              types.Int64   `tfsdk:"restarts"`
	OOMKills              types.Int64   `tfsdk:"oom_kills"`
}

type dayModel struct {
	Date           types.String `tfsdk:"date"`
	TotalMinor     types.Int64  `tfsdk:"total_minor"`
	AllocatedMinor types.Int64  `tfsdk:"allocated_minor"`
	IdleMinor      types.Int64  `tfsdk:"idle_minor"`
	SharedMinor    types.Int64  `tfsdk:"shared_minor"`
}

type forecastModel struct {
	Month               types.String `tfsdk:"month"`
	MonthToDateMinor    types.Int64  `tfsdk:"month_to_date_minor"`
	ProjectedMonthMinor types.Int64  `tfsdk:"projected_month_minor"`
	BasisDays           types.Int64  `tfsdk:"basis_days"`
}

// Metadata sets the type name: pantechdynamics_kubernetes_cluster_costs.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_cluster_costs"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: desc} }
	num := func(desc string) schema.Attribute { return schema.Int64Attribute{Computed: true, Description: desc} }
	dec := func(desc string) schema.Attribute { return schema.Float64Attribute{Computed: true, Description: desc} }
	day := []validator.String{dayValidator{}}
	resp.Schema = schema.Schema{
		Description: "What a pantechdynamics_kubernetes_cluster's nodes cost over a window of days, and how that cost splits between your namespaces or workloads, capacity nobody used (idle_minor) and what runs the cluster itself (shared_minor: system namespaces, capacity the nodes keep back for Kubernetes, and the control node). " +
			"Each node's price for your organization, times the hours it ran, is split into a CPU part and a memory part, and each workload takes, of each, the larger of what it requested and what it used. allocated_minor + idle_minor + shared_minor = total_minor, and the items add up to allocated_minor. " +
			"Amounts are in minor units of currency (kobo, cents), excluding VAT, and are null (priced = false) when the nodes cannot be priced right now; usage figures are still given. " +
			"Figures come from the cluster's cost collection every five minutes (see pantechdynamics_kubernetes_cost_insights and state). The result changes as the cluster runs, so read it for reports and outputs, not to drive other resources. Needs kubernetes:ReadCosts.",
		Attributes: map[string]schema.Attribute{
			"id": str("\"<cluster_id>/<from>/<to>/<group_by>\"."),
			"cluster_id": schema.StringAttribute{
				Required: true, Description: "Id of the cluster, starting with k8s_.",
				Validators: []validator.String{resourcekit.IDPrefix("Kubernetes cluster", "k8s_")},
			},
			"from": schema.StringAttribute{
				Optional: true, Computed: true, Validators: day,
				Description: "The first day of the window, as YYYY-MM-DD (UTC). Defaults to 30 days before to. The window is at most 92 days; usage is kept 90 days.",
			},
			"to": schema.StringAttribute{
				Optional: true, Computed: true, Validators: day,
				Description: "The day after the window, as YYYY-MM-DD (UTC): to is not included. Defaults to tomorrow, so today counts.",
			},
			"group_by": schema.StringAttribute{
				Optional: true, Computed: true,
				Description: "\"namespace\" (the default) or \"workload\" (each Deployment, StatefulSet, DaemonSet, CronJob and so on, with its namespace and kind).",
				Validators:  []validator.String{resourcekit.OneOf("namespace", "workload")},
			},
			"currency":            str("The currency of the amounts, such as NGN or USD, or null when they are not priced."),
			"priced":              schema.BoolAttribute{Computed: true, Description: "Whether the amounts are priced. When false, every amount is null."},
			"state":               str("How collection is going: \"collecting\", \"waiting\", \"off\", \"paused\", \"excluded\", \"not_running\", \"unreachable\" or \"usage_unavailable\"."),
			"usage_available":     schema.BoolAttribute{Computed: true, Description: "Whether what workloads actually use is measured, not only what they request (it needs the metrics-server add-on)."},
			"total_minor":         num("What the cluster's nodes cost over the window."),
			"allocated_minor":     num("The part your workloads took."),
			"idle_minor":          num("Capacity nobody used."),
			"shared_minor":        num("What runs the cluster itself."),
			"observed_node_hours": dec("How many node-hours were measured in the window."),
			"items": schema.ListNestedAttribute{
				Computed:    true,
				Description: "Each namespace's or workload's share, as group_by says.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"namespace":                str("The namespace."),
					"workload":                 str("The workload, when grouped by workload. (pods) counts pods nothing owns, (jobs) Jobs no CronJob made, and (other) the rest of a namespace past 2,000 workloads."),
					"kind":                     str("The workload's kind, such as Deployment, when grouped by workload."),
					"cost_minor":               num("Its cost."),
					"cpu_cost_minor":           num("The CPU part of its cost."),
					"memory_cost_minor":        num("The memory part of its cost."),
					"cpu_request_core_hours":   dec("CPU it requested, in core-hours."),
					"cpu_used_core_hours":      dec("CPU it used, in core-hours."),
					"memory_request_gib_hours": dec("Memory it requested, in GiB-hours."),
					"memory_used_gib_hours":    dec("Memory it used, in GiB-hours."),
					"restarts":                 num("The most container restarts seen at once."),
					"oom_kills":                num("The most containers seen ended by running out of memory at once."),
				}},
			},
			"daily": schema.ListNestedAttribute{
				Computed:    true,
				Description: "Each day of the window.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"date":            str("The day, YYYY-MM-DD."),
					"total_minor":     num("What the nodes cost that day."),
					"allocated_minor": num("The part your workloads took."),
					"idle_minor":      num("Capacity nobody used."),
					"shared_minor":    num("What runs the cluster itself."),
				}},
			},
			"forecast": schema.SingleNestedAttribute{
				Computed:    true,
				Description: "This month so far plus the mean of the last complete days (up to seven) for each day left, or null before a first complete day or when the amounts are not priced.",
				Attributes: map[string]schema.Attribute{
					"month":                 str("The month, YYYY-MM."),
					"month_to_date_minor":   num("What the month has cost so far."),
					"projected_month_minor": num("What the whole month is likely to cost."),
					"basis_days":            num("How many complete days the projection is based on."),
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
	api, ok := req.ProviderData.(costsAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the breakdown.
func (d *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg model
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := d.api.GetKubernetesClusterCosts(ctx, cfg.ClusterID.ValueString(), client.KubernetesCostQuery{
		From: cfg.From.ValueString(), To: cfg.To.ValueString(), GroupBy: cfg.GroupBy.ValueString(),
	})
	if err != nil {
		addError(&resp.Diagnostics, err)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(out))...)
}

func addError(diags *diag.Diagnostics, err error) {
	const summary = "Error reading Kubernetes cluster costs"
	switch {
	case client.HasCode(err, client.CodeInvalidCostWindow):
		diags.AddAttributeError(path.Root("from"), summary, err.Error()+"\n\nfrom and to must be days as YYYY-MM-DD, from before to, at most 92 days apart.")
	case client.HasCode(err, client.CodeInvalidCostGroupBy):
		diags.AddAttributeError(path.Root("group_by"), summary, err.Error())
	default:
		resourcekit.AddHintedError(diags, summary, err, hints)
	}
}

var hints = map[string]string{
	client.CodeKubernetesClusterNotFound:    "No Kubernetes cluster with this id exists in your organization, or it was deleted. Check cluster_id.",
	client.CodeKubernetesCostsUnavailable:   "The cluster's cost breakdown cannot be read right now. Try again in a minute.",
	client.CodeKubernetesCostWindowTooLarge: "The cluster's usage over that window is too large to answer at once. Ask for a shorter window with from and to.",
	"ACCESS_DENIED":                         "The member who created this API key lacks kubernetes:ReadCosts. Use a key created by someone who has it.",
}

func fromAPIResponse(c *client.KubernetesCosts) model {
	m := model{
		ID:                types.StringValue(fmt.Sprintf("%s/%s/%s/%s", c.ClusterID, c.From, c.To, c.GroupBy)),
		ClusterID:         types.StringValue(c.ClusterID),
		From:              types.StringValue(c.From),
		To:                types.StringValue(c.To),
		GroupBy:           types.StringValue(c.GroupBy),
		Currency:          resourcekit.OptionalString(c.Currency),
		Priced:            types.BoolValue(c.Priced),
		State:             types.StringValue(c.Status.State),
		UsageAvailable:    types.BoolValue(c.Status.UsageAvailable),
		TotalMinor:        resourcekit.OptionalInt64(c.TotalMinor),
		AllocatedMinor:    resourcekit.OptionalInt64(c.AllocatedMinor),
		IdleMinor:         resourcekit.OptionalInt64(c.IdleMinor),
		SharedMinor:       resourcekit.OptionalInt64(c.SharedMinor),
		ObservedNodeHours: types.Float64Value(c.Coverage.ObservedNodeHours),
		Items:             make([]itemModel, 0, len(c.Items)),
		Daily:             make([]dayModel, 0, len(c.Daily)),
	}
	for _, it := range c.Items {
		m.Items = append(m.Items, itemModel{
			Namespace: resourcekit.OptionalString(it.Namespace), Workload: resourcekit.OptionalString(it.Workload), Kind: resourcekit.OptionalString(it.Kind),
			CostMinor: resourcekit.OptionalInt64(it.CostMinor), CPUCostMinor: resourcekit.OptionalInt64(it.CPUCostMinor), MemoryCostMinor: resourcekit.OptionalInt64(it.MemoryCostMinor),
			CPURequestCoreHours: types.Float64Value(it.CPURequestCoreHours), CPUUsedCoreHours: types.Float64Value(it.CPUUsedCoreHours),
			MemoryRequestGiBHours: types.Float64Value(it.MemoryRequestGiBHours), MemoryUsedGiBHours: types.Float64Value(it.MemoryUsedGiBHours),
			Restarts: types.Int64Value(it.Restarts), OOMKills: types.Int64Value(it.OOMKills),
		})
	}
	for _, day := range c.Daily {
		m.Daily = append(m.Daily, dayModel{
			Date: types.StringValue(day.Date), TotalMinor: resourcekit.OptionalInt64(day.TotalMinor), AllocatedMinor: resourcekit.OptionalInt64(day.AllocatedMinor),
			IdleMinor: resourcekit.OptionalInt64(day.IdleMinor), SharedMinor: resourcekit.OptionalInt64(day.SharedMinor),
		})
	}
	if c.Forecast != nil {
		m.Forecast = &forecastModel{
			Month: types.StringValue(c.Forecast.Month), MonthToDateMinor: types.Int64Value(c.Forecast.MonthToDateMinor),
			ProjectedMonthMinor: types.Int64Value(c.Forecast.ProjectedMonthMinor), BasisDays: types.Int64Value(c.Forecast.BasisDays),
		}
	}
	return m
}

// dayValidator checks a day's shape at plan time.
type dayValidator struct{}

func (dayValidator) Description(context.Context) string { return "must be a day as YYYY-MM-DD" }

func (v dayValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (dayValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := time.Parse(time.DateOnly, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid day", fmt.Sprintf("%q is not a day: use YYYY-MM-DD, such as 2027-01-01.", req.ConfigValue.ValueString()))
	}
}
