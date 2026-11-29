package functionschedule

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

func TestInputKeepsConfiguredFormatting(t *testing.T) {
	prior := model{Input: types.StringValue("{ \"report\" : \"daily\" }")}
	m := fromAPI(prior, "fn_1", &client.FunctionSchedule{ID: "fns_1", Expression: "@daily", TimeZone: "UTC", State: "active", Input: json.RawMessage(`{"report":"daily"}`)})
	if m.Input.ValueString() != prior.Input.ValueString() || !m.Enabled.ValueBool() {
		t.Fatalf("input = %v enabled = %v", m.Input, m.Enabled)
	}
	m = fromAPI(prior, "fn_1", &client.FunctionSchedule{ID: "fns_1", State: "paused", Input: json.RawMessage(`{"report":"weekly"}`)})
	if m.Input.ValueString() != `{"report":"weekly"}` || m.Enabled.ValueBool() {
		t.Fatalf("a changed input must show as drift: %v", m.Input)
	}
	m = fromAPI(model{Input: types.StringNull()}, "fn_1", &client.FunctionSchedule{ID: "fns_1", Input: json.RawMessage(`null`)})
	if !m.Input.IsNull() {
		t.Fatalf("null input = %v", m.Input)
	}
}

func TestUpdateSendsOnlyChanges(t *testing.T) {
	state := model{Expression: types.StringValue("@daily"), TimeZone: types.StringValue("UTC"), Description: types.StringValue(""), Input: types.StringValue(`{"a":1}`), Enabled: types.BoolValue(true)}
	plan := state
	plan.Input = types.StringValue(`{ "a": 1 }`)
	plan.Enabled = types.BoolValue(false)
	req := toUpdateRequest(state, plan)
	if req.Expression != nil || req.TimeZone != nil || req.Input != nil || req.State == nil || *req.State != "paused" {
		t.Fatalf("req = %+v", req)
	}
	plan.Input = types.StringNull()
	req = toUpdateRequest(state, plan)
	if req.Input == nil || string(*req.Input) != "null" {
		t.Fatalf("clearing input must send null: %+v", req)
	}
}
