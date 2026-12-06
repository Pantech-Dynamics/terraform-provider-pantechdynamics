// Package goals implements the pantechdynamics_goals data source.
package goals

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// goalsAPI is the part of the API client this data source needs.
type goalsAPI interface {
	ListGoals(ctx context.Context) ([]client.Goal, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource lists the organization's goals.
type DataSource struct{ api goalsAPI }

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID    types.String `tfsdk:"id"`
	Goals []goalModel  `tfsdk:"goals"`
}

type goalModel struct {
	ID           types.String   `tfsdk:"id"`
	Name         types.String   `tfsdk:"name"`
	Kind         types.String   `tfsdk:"kind"`
	ApprovalMode types.String   `tfsdk:"approval_mode"`
	Status       types.String   `tfsdk:"status"`
	PausedReason types.String   `tfsdk:"paused_reason"`
	PausedAction types.String   `tfsdk:"paused_action"`
	CreatedBy    types.String   `tfsdk:"created_by"`
	CreatedAt    types.String   `tfsdk:"created_at"`
	Version      types.Int64    `tfsdk:"version"`
	Template     *templateModel `tfsdk:"template"`
}

type templateModel struct {
	All         types.Bool   `tfsdk:"all_instances"`
	InstanceIDs types.List   `tfsdk:"instance_ids"`
	TagKey      types.String `tfsdk:"tag_key"`
	TagValue    types.String `tfsdk:"tag_value"`
	StopAt      types.String `tfsdk:"stop_at"`
	StartAt     types.String `tfsdk:"start_at"`
	TimeZone    types.String `tfsdk:"time_zone"`
	Days        types.List   `tfsdk:"days"`
	Volumes     types.Bool   `tfsdk:"volumes"`
	Snapshots   types.Bool   `tfsdk:"snapshots"`
}

// Metadata sets the type name: pantechdynamics_goals.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_goals"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Description: description, Computed: true}
	}
	resp.Schema = schema.Schema{
		Description: "Lists your organization's goals, newest first: each a kind of change Pantech proposes, with what it covers and how its changes are approved. " +
			"Only goals the key's member may read (goals:Read) are listed, at most 20. Manage one with the pantechdynamics_goal resource.",
		Attributes: map[string]schema.Attribute{
			"id": str("Always \"goals\"."),
			"goals": schema.ListNestedAttribute{
				Description: "The goals.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":            str("The goal's id, starting with goal_."),
					"name":          str("The goal's name."),
					"kind":          str("\"stop_on_schedule\", \"rightsize\", \"stop_idle\" or \"cleanup_storage\"."),
					"approval_mode": str("\"ask_every_change\", \"allow_low_risk\" or \"allow_all\"."),
					"status":        str("\"active\" or \"paused\"."),
					"paused_reason": str("Why it is paused: \"paused_by_member\", \"creator_not_member\", \"creator_lacks_permission\" or \"paused_by_pantech\"; null while active."),
					"paused_action": str("The permission the creator lost, for creator_lacks_permission."),
					"created_by":    str("The member who created it; changes made without asking run as them."),
					"created_at":    str("When it was created, in RFC 3339 UTC."),
					"version":       schema.Int64Attribute{Description: "The goal's version.", Computed: true},
					"template": schema.SingleNestedAttribute{
						Description: "What the goal covers. A field its kind does not take is null.",
						Computed:    true,
						Attributes: map[string]schema.Attribute{
							"all_instances": schema.BoolAttribute{Description: "Every instance of the organization.", Computed: true},
							"instance_ids":  schema.ListAttribute{Description: "The instances it names.", Computed: true, ElementType: types.StringType},
							"tag_key":       str("The instances carrying this tag."),
							"tag_value":     str("With tag_key: only this value."),
							"stop_at":       str("stop_on_schedule: when to stop, HH:MM."),
							"start_at":      str("stop_on_schedule: when to start again, HH:MM."),
							"time_zone":     str("stop_on_schedule: the schedule's IANA time zone."),
							"days":          schema.ListAttribute{Description: "stop_on_schedule: the days it runs; null for every day.", Computed: true, ElementType: types.StringType},
							"volumes":       schema.BoolAttribute{Description: "cleanup_storage: volumes unattached for 14 days.", Computed: true},
							"snapshots":     schema.BoolAttribute{Description: "cleanup_storage: snapshots older than 30 days.", Computed: true},
						},
					},
				}},
			},
		},
	}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(goalsAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read lists the goals.
func (d *DataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	goals, err := d.api.ListGoals(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error listing goals", err, readHints)
		return
	}
	out := model{ID: types.StringValue("goals"), Goals: make([]goalModel, 0, len(goals))}
	for i := range goals {
		out.Goals = append(out.Goals, toGoal(&goals[i]))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
}

func toGoal(g *client.Goal) goalModel {
	return goalModel{
		ID: types.StringValue(g.ID), Name: types.StringValue(g.Name), Kind: types.StringValue(g.Kind),
		ApprovalMode: types.StringValue(g.ApprovalMode), Status: types.StringValue(g.Status),
		PausedReason: resourcekit.OptionalString(g.PausedReason), PausedAction: resourcekit.OptionalString(g.PausedAction),
		CreatedBy: types.StringValue(g.CreatedBy), CreatedAt: resourcekit.Timestamp(g.CreatedAt), Version: types.Int64Value(g.Version),
		Template: toTemplate(g.Template),
	}
}

func toTemplate(t client.GoalTemplate) *templateModel {
	m := &templateModel{
		All: types.BoolNull(), InstanceIDs: types.ListNull(types.StringType), TagKey: types.StringNull(), TagValue: types.StringNull(),
		StopAt: types.StringNull(), StartAt: types.StringNull(), TimeZone: types.StringNull(), Days: types.ListNull(types.StringType),
		Volumes: types.BoolValue(t.Volumes), Snapshots: types.BoolValue(t.Snapshots),
	}
	if i := t.Instances; i != nil {
		m.All = types.BoolValue(i.All)
		m.InstanceIDs = stringList(i.InstanceIDs)
		m.TagKey = resourcekit.OptionalString(i.TagKey)
		m.TagValue = resourcekit.OptionalString(i.TagValue)
	}
	if s := t.Schedule; s != nil {
		m.StopAt, m.StartAt, m.TimeZone = types.StringValue(s.StopAt), types.StringValue(s.StartAt), types.StringValue(s.TimeZone)
		if len(s.Days) > 0 {
			m.Days = stringList(s.Days)
		}
	}
	return m
}

func stringList(items []string) types.List {
	vals := make([]attr.Value, len(items))
	for i, s := range items {
		vals[i] = types.StringValue(s)
	}
	l, _ := types.ListValue(types.StringType, vals)
	return l
}

var readHints = map[string]string{
	"ACCESS_DENIED":     "Your access policies do not allow goals:Read.",
	"GOALS_UNAVAILABLE": "Goals are not available right now. Try again later.",
}
