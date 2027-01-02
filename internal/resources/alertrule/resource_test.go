package alertrule

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

func apiRule() *client.AlertRule {
	return &client.AlertRule{ID: "alr_1", Type: "vm_burst", Title: "Many servers created", Enabled: true,
		Parameters: map[string]int64{"count": 7, "window_minutes": 10}, Channels: client.AlertChannels{Email: true, Inbox: true, EmailRecipients: []string{}},
		CooldownMinutes: 60}
}

func TestFromAPIResponseKeepsOnlyConfiguredParameters(t *testing.T) {
	ctx := context.Background()
	prev := model{Parameters: int64MapValue(map[string]int64{"count": 3})}
	got, diags := fromAPIResponse(ctx, prev, apiRule())
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !got.Parameters.Equal(int64MapValue(map[string]int64{"count": 7})) {
		t.Errorf("parameters = %v, want only count, read back as 7", got.Parameters)
	}
	if !got.EffectiveParameters.Equal(int64MapValue(map[string]int64{"count": 7, "window_minutes": 10})) {
		t.Errorf("effective_parameters = %v", got.EffectiveParameters)
	}

	got, _ = fromAPIResponse(ctx, model{Parameters: types.MapNull(types.Int64Type)}, apiRule())
	if !got.Parameters.IsNull() {
		t.Errorf("parameters left out of the configuration must stay null, got %v", got.Parameters)
	}
	if !got.Channels.Equal(defaultChannels()) {
		t.Errorf("channels = %v, want the default", got.Channels)
	}
}

func TestToUpdateRequestSendsOnlyTheChange(t *testing.T) {
	ctx := context.Background()
	state, _ := fromAPIResponse(ctx, model{Parameters: int64MapValue(map[string]int64{"count": 7, "window_minutes": 10})}, apiRule())

	// Nothing differs from what the API holds: nothing to send, although
	// window_minutes left the map.
	plan := state
	plan.Parameters = int64MapValue(map[string]int64{"count": 7})
	req, dropped, diags := toUpdateRequest(ctx, plan, state)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if !req.Empty() || len(dropped) != 1 || dropped[0] != "window_minutes" {
		t.Errorf("req = %+v, dropped = %v", req, dropped)
	}

	// A parameter that matches its effective value is not sent either.
	plan = state
	plan.Parameters = int64MapValue(map[string]int64{"count": 7, "window_minutes": 20})
	plan.Enabled = types.BoolValue(false)
	plan.Channels = channelsFromAPI(client.AlertChannels{Webhook: true, EmailRecipients: []string{}})
	req, _, _ = toUpdateRequest(ctx, plan, state)
	if len(req.Parameters) != 1 || req.Parameters["window_minutes"] != 20 || req.Enabled == nil || *req.Enabled || req.Channels == nil || !req.Channels.Webhook || req.CooldownMinutes != nil {
		t.Errorf("req = %+v", req)
	}
}

func TestToCreateRequest(t *testing.T) {
	ctx := context.Background()
	plan := model{
		Type: types.StringValue("vm_burst"), Enabled: types.BoolValue(true), CooldownMinutes: types.Int64Value(30),
		Parameters: types.MapNull(types.Int64Type), Channels: channelsFromAPI(client.AlertChannels{Email: true, EmailRecipients: []string{"usr_b", "usr_a"}}),
	}
	req, diags := toCreateRequest(ctx, plan)
	if diags.HasError() {
		t.Fatal(diags)
	}
	if req.Type != "vm_burst" || req.Parameters != nil || *req.CooldownMinutes != 30 || !*req.Enabled || req.Channels.EmailRecipients[0] != "usr_a" {
		t.Errorf("req = %+v", req)
	}
}

func TestAttributeFor(t *testing.T) {
	for field, want := range map[string]path.Path{
		"type":                      path.Root("type"),
		"parameters":                path.Root("parameters"),
		"parameters.count":          path.Root("parameters").AtMapKey("count"),
		"channels":                  path.Root("channels"),
		"channels.email_recipients": path.Root("channels").AtName("email_recipients"),
		"cooldown_minutes":          path.Root("cooldown_minutes"),
	} {
		got, ok := attributeFor(field)
		if !ok || !got.Equal(want) {
			t.Errorf("%s = %v, %v", field, got, ok)
		}
	}
	if _, ok := attributeFor("surprise"); ok {
		t.Error("an unknown field must not map")
	}
}

func TestResetDropped(t *testing.T) {
	spec := client.AlertType{Type: "vm_burst", Parameters: []client.AlertParamSpec{{Name: "count", Default: 5}, {Name: "window_minutes", Default: 10}}}
	effective := map[string]int64{"count": 5, "window_minutes": 20}

	var req client.UpdateAlertRuleRequest
	if unreset := resetDropped(&req, []string{"count", "window_minutes"}, effective, spec, true); len(unreset) != 0 {
		t.Errorf("unreset = %v", unreset)
	}
	if len(req.Parameters) != 1 || req.Parameters["window_minutes"] != 10 {
		t.Errorf("only window_minutes differs from its default: %v", req.Parameters)
	}

	req = client.UpdateAlertRuleRequest{}
	if unreset := resetDropped(&req, []string{"window_minutes"}, effective, client.AlertType{}, false); len(unreset) != 1 || !req.Empty() {
		t.Errorf("without the catalogue nothing is reset: %v, %+v", unreset, req)
	}
}

func TestCheckAgainstCatalogue(t *testing.T) {
	types := []client.AlertType{
		{Type: "vm_burst", Parameters: []client.AlertParamSpec{{Name: "count", Min: 2, Max: 1000}}},
		{Type: "team_change", Parameters: []client.AlertParamSpec{}},
	}
	for _, tc := range []struct {
		typ    string
		params map[string]int64
		errs   int
	}{
		{"vm_burst", map[string]int64{"count": 7}, 0},
		{"vm_burst", map[string]int64{"count": 1}, 1},
		{"vm_burst", map[string]int64{"counts": 7, "count": 5000}, 2},
		{"team_change", map[string]int64{"count": 3}, 1},
		{"nope", nil, 1},
	} {
		var diags diag.Diagnostics
		checkAgainstCatalogue(tc.typ, tc.params, types, &diags)
		if diags.ErrorsCount() != tc.errs {
			t.Errorf("%s %v: %d errors, want %d: %v", tc.typ, tc.params, diags.ErrorsCount(), tc.errs, diags)
		}
	}
	var diags diag.Diagnostics
	checkAgainstCatalogue("nope", nil, nil, &diags)
	if diags.HasError() {
		t.Error("an empty catalogue must check nothing")
	}
}
