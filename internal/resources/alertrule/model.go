package alertrule

import (
	"context"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// model is the resource's state. Channels is a types.Object rather than a
// struct because it is computed: before apply it can be unknown, which a
// plain struct cannot hold.
type model struct {
	ID                  types.String `tfsdk:"id"`
	Type                types.String `tfsdk:"type"`
	Title               types.String `tfsdk:"title"`
	Enabled             types.Bool   `tfsdk:"enabled"`
	Parameters          types.Map    `tfsdk:"parameters"`
	EffectiveParameters types.Map    `tfsdk:"effective_parameters"`
	Channels            types.Object `tfsdk:"channels"`
	CooldownMinutes     types.Int64  `tfsdk:"cooldown_minutes"`
	CreatedAt           types.String `tfsdk:"created_at"`
}

// channelsModel is the channels object as a struct, for reading and writing
// it through types.Object.
type channelsModel struct {
	Email           types.Bool `tfsdk:"email"`
	EmailRecipients types.Set  `tfsdk:"email_recipients"`
	Inbox           types.Bool `tfsdk:"inbox"`
	Webhook         types.Bool `tfsdk:"webhook"`
}

// channelsAttrTypes is the channels object's type, needed to build one.
var channelsAttrTypes = map[string]attr.Type{
	"email":            types.BoolType,
	"email_recipients": types.SetType{ElemType: types.StringType},
	"inbox":            types.BoolType,
	"webhook":          types.BoolType,
}

// defaultChannels is what the API uses when a rule is created without
// channels: email and inbox to the organization's owners and admins.
func defaultChannels() types.Object {
	return types.ObjectValueMust(channelsAttrTypes, map[string]attr.Value{
		"email":            types.BoolValue(true),
		"email_recipients": types.SetValueMust(types.StringType, []attr.Value{}),
		"inbox":            types.BoolValue(true),
		"webhook":          types.BoolValue(false),
	})
}

// channelsFromAPI builds the channels object. Recipients are a set, because
// their order carries no meaning.
func channelsFromAPI(c client.AlertChannels) types.Object {
	recipients := make([]attr.Value, 0, len(c.EmailRecipients))
	for _, r := range c.EmailRecipients {
		recipients = append(recipients, types.StringValue(r))
	}
	return types.ObjectValueMust(channelsAttrTypes, map[string]attr.Value{
		"email":            types.BoolValue(c.Email),
		"email_recipients": types.SetValueMust(types.StringType, recipients),
		"inbox":            types.BoolValue(c.Inbox),
		"webhook":          types.BoolValue(c.Webhook),
	})
}

// channelsToAPI reads the channels object for a request. It reports false
// when the object is null or unknown, which leaves channels out of the
// request.
func channelsToAPI(ctx context.Context, obj types.Object) (*client.AlertChannels, bool, diag.Diagnostics) {
	if obj.IsNull() || obj.IsUnknown() {
		return nil, false, nil
	}
	var m channelsModel
	diags := obj.As(ctx, &m, basetypes.ObjectAsOptions{})
	if diags.HasError() {
		return nil, false, diags
	}
	out := &client.AlertChannels{Email: m.Email.ValueBool(), Inbox: m.Inbox.ValueBool(), Webhook: m.Webhook.ValueBool(), EmailRecipients: []string{}}
	if !m.EmailRecipients.IsNull() && !m.EmailRecipients.IsUnknown() {
		var rs []string
		diags.Append(m.EmailRecipients.ElementsAs(ctx, &rs, false)...)
		sort.Strings(rs)
		out.EmailRecipients = append(out.EmailRecipients, rs...)
	}
	return out, true, diags
}

// int64Map turns a Terraform map of numbers into a Go map. A null or unknown
// map is nil.
func int64Map(ctx context.Context, m types.Map) (map[string]int64, diag.Diagnostics) {
	if m.IsNull() || m.IsUnknown() {
		return nil, nil
	}
	out := map[string]int64{}
	diags := m.ElementsAs(ctx, &out, false)
	return out, diags
}

func int64MapValue(m map[string]int64) types.Map {
	values := make(map[string]attr.Value, len(m))
	for k, v := range m {
		values[k] = types.Int64Value(v)
	}
	return types.MapValueMust(types.Int64Type, values)
}

// fromAPIResponse builds the state from a rule. The API returns every
// parameter of the type, defaults included; parameters keeps only the keys
// the configuration (prev) sets, so a default never shows as a change, and
// effective_parameters carries them all.
func fromAPIResponse(ctx context.Context, prev model, r *client.AlertRule) (model, diag.Diagnostics) {
	params := types.MapNull(types.Int64Type)
	prevParams, diags := int64Map(ctx, prev.Parameters)
	if prevParams != nil {
		kept := make(map[string]int64, len(prevParams))
		for k, v := range prevParams {
			if got, ok := r.Parameters[k]; ok {
				v = got
			}
			kept[k] = v
		}
		params = int64MapValue(kept)
	}
	effective := r.Parameters
	if effective == nil {
		effective = map[string]int64{}
	}
	return model{
		ID:                  types.StringValue(r.ID),
		Type:                types.StringValue(r.Type),
		Title:               types.StringValue(r.Title),
		Enabled:             types.BoolValue(r.Enabled),
		Parameters:          params,
		EffectiveParameters: int64MapValue(effective),
		Channels:            channelsFromAPI(r.Channels),
		CooldownMinutes:     types.Int64Value(r.CooldownMinutes),
		CreatedAt:           resourcekit.Timestamp(r.CreatedAt),
	}, diags
}

// toCreateRequest builds the create body from the plan.
func toCreateRequest(ctx context.Context, plan model) (client.CreateAlertRuleRequest, diag.Diagnostics) {
	req := client.CreateAlertRuleRequest{Type: plan.Type.ValueString()}
	if !plan.Enabled.IsNull() && !plan.Enabled.IsUnknown() {
		v := plan.Enabled.ValueBool()
		req.Enabled = &v
	}
	req.CooldownMinutes = resourcekit.IntPtr(plan.CooldownMinutes)
	params, diags := int64Map(ctx, plan.Parameters)
	if len(params) > 0 {
		req.Parameters = params
	}
	channels, ok, d := channelsToAPI(ctx, plan.Channels)
	diags.Append(d...)
	if ok {
		req.Channels = channels
	}
	return req, diags
}

// toUpdateRequest builds a PATCH with only what differs from the rule as it
// is (state). Any PATCH starts the rule over, so nothing that already holds
// is sent. It also names the parameters the configuration no longer sets:
// the API merges parameters, so Update puts those back to their defaults.
func toUpdateRequest(ctx context.Context, plan, state model) (client.UpdateAlertRuleRequest, []string, diag.Diagnostics) {
	var req client.UpdateAlertRuleRequest
	var diags diag.Diagnostics
	if !plan.Enabled.IsUnknown() && !plan.Enabled.IsNull() && !plan.Enabled.Equal(state.Enabled) {
		v := plan.Enabled.ValueBool()
		req.Enabled = &v
	}
	if !plan.CooldownMinutes.IsUnknown() && !plan.CooldownMinutes.IsNull() && !plan.CooldownMinutes.Equal(state.CooldownMinutes) {
		req.CooldownMinutes = resourcekit.IntPtr(plan.CooldownMinutes)
	}
	if !plan.Channels.IsUnknown() && !plan.Channels.IsNull() && !plan.Channels.Equal(state.Channels) {
		channels, ok, d := channelsToAPI(ctx, plan.Channels)
		diags.Append(d...)
		if ok {
			req.Channels = channels
		}
	}
	planned, d := int64Map(ctx, plan.Parameters)
	diags.Append(d...)
	effective, d := int64Map(ctx, state.EffectiveParameters)
	diags.Append(d...)
	for k, v := range planned {
		if cur, ok := effective[k]; !ok || cur != v {
			if req.Parameters == nil {
				req.Parameters = map[string]int64{}
			}
			req.Parameters[k] = v
		}
	}
	previous, d := int64Map(ctx, state.Parameters)
	diags.Append(d...)
	var dropped []string
	for k := range previous {
		if _, ok := planned[k]; !ok {
			dropped = append(dropped, k)
		}
	}
	sort.Strings(dropped)
	return req, dropped, diags
}
