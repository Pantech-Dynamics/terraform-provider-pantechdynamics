package goal

import (
	"context"
	"reflect"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// model is the resource's state. Nested objects are pointers so a template
// part the kind does not take is null.
type model struct {
	ID           types.String   `tfsdk:"id"`
	Name         types.String   `tfsdk:"name"`
	Kind         types.String   `tfsdk:"kind"`
	Template     *templateModel `tfsdk:"template"`
	ApprovalMode types.String   `tfsdk:"approval_mode"`
	Status       types.String   `tfsdk:"status"`
	PausedReason types.String   `tfsdk:"paused_reason"`
	PausedAction types.String   `tfsdk:"paused_action"`
	CreatedBy    types.String   `tfsdk:"created_by"`
	CreatedAt    types.String   `tfsdk:"created_at"`
	Version      types.Int64    `tfsdk:"version"`
}

type templateModel struct {
	Instances *instancesModel `tfsdk:"instances"`
	Schedule  *scheduleModel  `tfsdk:"schedule"`
	Volumes   types.Bool      `tfsdk:"volumes"`
	Snapshots types.Bool      `tfsdk:"snapshots"`
}

type instancesModel struct {
	All         types.Bool   `tfsdk:"all"`
	InstanceIDs types.List   `tfsdk:"instance_ids"`
	TagKey      types.String `tfsdk:"tag_key"`
	TagValue    types.String `tfsdk:"tag_value"`
}

type scheduleModel struct {
	StopAt   types.String `tfsdk:"stop_at"`
	StartAt  types.String `tfsdk:"start_at"`
	TimeZone types.String `tfsdk:"time_zone"`
	Days     types.List   `tfsdk:"days"`
}

// toTemplate turns the configured template into the API's. Unknown or null
// values are left out, so the API applies its defaults (the organization's
// time zone, every day).
func toTemplate(ctx context.Context, t *templateModel) (client.GoalTemplate, diag.Diagnostics) {
	var out client.GoalTemplate
	var diags diag.Diagnostics
	if t == nil {
		return out, diags
	}
	out.Volumes = t.Volumes.ValueBool()
	out.Snapshots = t.Snapshots.ValueBool()
	if i := t.Instances; i != nil {
		ci := &client.GoalInstances{All: i.All.ValueBool()}
		diags.Append(listInto(ctx, i.InstanceIDs, &ci.InstanceIDs)...)
		if v := i.TagKey.ValueString(); v != "" {
			ci.TagKey = &v
			if tv := i.TagValue.ValueString(); tv != "" {
				ci.TagValue = &tv
			}
		}
		out.Instances = ci
	}
	if s := t.Schedule; s != nil {
		cs := &client.GoalSchedule{StopAt: s.StopAt.ValueString(), StartAt: s.StartAt.ValueString(), TimeZone: s.TimeZone.ValueString()}
		diags.Append(listInto(ctx, s.Days, &cs.Days)...)
		out.Schedule = cs
	}
	return normalize(out), diags
}

func listInto(ctx context.Context, l types.List, out *[]string) diag.Diagnostics {
	if l.IsNull() || l.IsUnknown() {
		return nil
	}
	return l.ElementsAs(ctx, out, false)
}

// normalize puts a template in one form whatever way it was written: what a
// kind does not take, an empty list and a false flag are all "not set".
func normalize(t client.GoalTemplate) client.GoalTemplate {
	if i := t.Instances; i != nil {
		ci := client.GoalInstances{All: i.All}
		if len(i.InstanceIDs) > 0 {
			ci.InstanceIDs = append([]string(nil), i.InstanceIDs...)
		}
		if i.TagKey != nil && *i.TagKey != "" {
			k := *i.TagKey
			ci.TagKey = &k
			if i.TagValue != nil && *i.TagValue != "" {
				v := *i.TagValue
				ci.TagValue = &v
			}
		}
		if ci.All || ci.InstanceIDs != nil || ci.TagKey != nil {
			t.Instances = &ci
		} else {
			t.Instances = nil
		}
	}
	if s := t.Schedule; s != nil {
		cs := *s
		if len(cs.Days) == 0 {
			cs.Days = nil
		}
		t.Schedule = &cs
	}
	return t
}

// sameTemplate reports whether the template in state still describes the
// goal the API has. A time zone left to the API's default is whatever it chose.
func sameTemplate(ctx context.Context, state *templateModel, got client.GoalTemplate) bool {
	want, diags := toTemplate(ctx, state)
	if diags.HasError() {
		return false
	}
	got = normalize(got)
	if want.Schedule != nil && got.Schedule != nil && want.Schedule.TimeZone == "" {
		want.Schedule.TimeZone = got.Schedule.TimeZone
	}
	return reflect.DeepEqual(want, got)
}

// fromTemplate is the API's template in the resource's shape: what is not
// set is null, so a config that leaves it out has no diff.
func fromTemplate(t client.GoalTemplate) *templateModel {
	t = normalize(t)
	m := &templateModel{Volumes: optionalBool(t.Volumes), Snapshots: optionalBool(t.Snapshots)}
	if i := t.Instances; i != nil {
		m.Instances = &instancesModel{
			All:         optionalBool(i.All),
			InstanceIDs: optionalList(i.InstanceIDs),
			TagKey:      resourcekit.OptionalString(i.TagKey),
			TagValue:    resourcekit.OptionalString(i.TagValue),
		}
	}
	if s := t.Schedule; s != nil {
		m.Schedule = &scheduleModel{
			StopAt: types.StringValue(s.StopAt), StartAt: types.StringValue(s.StartAt),
			TimeZone: types.StringValue(s.TimeZone), Days: optionalList(s.Days),
		}
	}
	return m
}

func optionalBool(b bool) types.Bool {
	if !b {
		return types.BoolNull()
	}
	return types.BoolValue(true)
}

func optionalList(items []string) types.List {
	if len(items) == 0 {
		return types.ListNull(types.StringType)
	}
	vals := make([]attr.Value, len(items))
	for i, s := range items {
		vals[i] = types.StringValue(s)
	}
	l, _ := types.ListValue(types.StringType, vals)
	return l
}

// withTimeZone fills a schedule's time zone, left to the API's default in the
// plan, from the goal the API returned.
func withTimeZone(t *templateModel, got client.GoalTemplate) *templateModel {
	if t == nil || t.Schedule == nil || got.Schedule == nil {
		return t
	}
	if t.Schedule.TimeZone.IsNull() || t.Schedule.TimeZone.IsUnknown() || t.Schedule.TimeZone.ValueString() == "" {
		out := *t
		s := *t.Schedule
		s.TimeZone = types.StringValue(got.Schedule.TimeZone)
		out.Schedule = &s
		return &out
	}
	return t
}

// fromAPI builds state from the goal; template is the one to keep (the
// plan's, the state's, or the API's).
func fromAPI(g *client.Goal, template *templateModel) model {
	return model{
		ID:           types.StringValue(g.ID),
		Name:         types.StringValue(g.Name),
		Kind:         types.StringValue(g.Kind),
		Template:     template,
		ApprovalMode: types.StringValue(g.ApprovalMode),
		Status:       types.StringValue(g.Status),
		PausedReason: resourcekit.OptionalString(g.PausedReason),
		PausedAction: resourcekit.OptionalString(g.PausedAction),
		CreatedBy:    types.StringValue(g.CreatedBy),
		CreatedAt:    resourcekit.Timestamp(g.CreatedAt),
		Version:      types.Int64Value(g.Version),
	}
}
