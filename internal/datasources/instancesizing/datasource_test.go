package instancesizing

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

var ctx = context.Background()

type fakeAPI struct {
	items map[string]client.InstanceSizing
	err   error
}

func (f *fakeAPI) GetInstanceSizing(_ context.Context, instanceID string) (*client.InstanceSizing, error) {
	if f.err != nil {
		return nil, f.err
	}
	if item, ok := f.items[instanceID]; ok {
		return &item, nil
	}
	return nil, fmt.Errorf("getting the sizing: %w", &client.APIError{Status: 404, Code: "RESOURCE_NOT_FOUND", RequestID: "req_1"})
}

func ptr(f float64) *float64 { return &f }

func read(t *testing.T, ds datasource.DataSource, instanceID string) datasource.ReadResponse {
	t.Helper()
	var sresp datasource.SchemaResponse
	ds.Schema(ctx, datasource.SchemaRequest{}, &sresp)
	if d := sresp.Schema.ValidateImplementation(ctx); d.HasError() {
		t.Fatalf("schema invalid: %v", d)
	}
	typ, ok := sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema is not an object")
	}
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	vals["instance_id"] = tftypes.NewValue(tftypes.String, instanceID)
	cfg := tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, vals)}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
	ds.Read(ctx, datasource.ReadRequest{Config: cfg}, &resp)
	return resp
}

func readModel(t *testing.T, api instanceSizingAPI, instanceID string) model {
	t.Helper()
	resp := read(t, &DataSource{api: api}, instanceID)
	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
	var m model
	if d := resp.State.Get(ctx, &m); d.HasError() {
		t.Fatalf("state.Get = %v", d)
	}
	return m
}

func TestMetadataAndConfigure(t *testing.T) {
	var meta datasource.MetadataResponse
	New().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_instance_sizing" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}

	var bad datasource.ConfigureResponse
	(&DataSource{}).Configure(ctx, datasource.ConfigureRequest{ProviderData: 123}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Fatal("wrong provider data must error")
	}

	c, err := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	if err != nil {
		t.Fatal(err)
	}
	ds := &DataSource{}
	var ok datasource.ConfigureResponse
	ds.Configure(ctx, datasource.ConfigureRequest{ProviderData: c}, &ok)
	if ok.Diagnostics.HasError() || ds.api == nil {
		t.Fatalf("real client must satisfy instanceSizingAPI: %v", ok.Diagnostics)
	}
}

func TestRead(t *testing.T) {
	t.Run("maps the cost, the usage and the suggestion", func(t *testing.T) {
		asOf := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)
		api := &fakeAPI{items: map[string]client.InstanceSizing{
			"vm_1": {
				InstanceID:   "vm_1",
				Plan:         client.SizingPlan{ID: "plan_4", Name: "Business"},
				MonthlyPrice: &client.Money{AmountMinor: 3400000, Currency: "NGN"},
				MonthToDate:  &client.Money{AmountMinor: 412345, Currency: "NGN"},
				Usage:        client.SizingUsage{WindowDays: 7, CPUAvgPercent: ptr(4.2), CPUP95Percent: ptr(11.8), MemoryAvgPercent: ptr(18.5), MemoryP95Percent: ptr(22.4)},
				Verdict:      client.SizeTooBig,
				Reason:       "It uses at most 12% of its CPU.",
				Suggestion: &client.SizeSuggestion{
					Plan:              client.SizingPlan{ID: "plan_2", Name: "Starter"},
					MonthlyPrice:      client.Money{AmountMinor: 1700000, Currency: "NGN"},
					MonthlyDifference: client.Money{AmountMinor: -1700000, Currency: "NGN"},
					How:               client.SizeByNewInstance,
				},
				Source: "measured_in_vm",
				AsOf:   &asOf,
			},
		}}

		m := readModel(t, api, "vm_1")
		if m.ID.ValueString() != "vm_1" || m.InstanceID.ValueString() != "vm_1" || m.Plan.Name.ValueString() != "Business" || m.MonthlyPrice == nil || m.MonthlyPrice.AmountMinor.ValueInt64() != 3400000 ||
			m.MonthToDate == nil || m.MonthToDate.AmountMinor.ValueInt64() != 412345 || m.Verdict.ValueString() != "too_big" || m.AsOf.ValueString() != "2026-12-04T10:00:00Z" {
			t.Fatalf("model = %+v", m)
		}
		if u := m.Usage; u.WindowDays.ValueInt64() != 7 || u.CPUP95Percent.ValueFloat64() != 11.8 || !u.DiskUsedPercent.IsNull() {
			t.Fatalf("usage = %+v", m.Usage)
		}
		if g := m.Suggestion; g == nil || g.Plan.ID.ValueString() != "plan_2" || g.MonthlyDifference.AmountMinor.ValueInt64() != -1700000 || g.How.ValueString() != "new_instance" {
			t.Fatalf("suggestion = %+v", m.Suggestion)
		}
	})

	t.Run("no suggestion and no figures are null, not errors", func(t *testing.T) {
		api := &fakeAPI{items: map[string]client.InstanceSizing{
			"vm_2": {InstanceID: "vm_2", Verdict: client.SizeNotEnoughData, Reason: "It has run for less than a day.", Source: "measured_by_platform"},
		}}
		m := readModel(t, api, "vm_2")
		if m.Verdict.ValueString() != "not_enough_data" || m.Suggestion != nil || m.MonthlyPrice != nil || m.MonthToDate != nil || !m.Usage.CPUAvgPercent.IsNull() || !m.AsOf.IsNull() {
			t.Fatalf("model = %+v", m)
		}
	})

	t.Run("idle with a partner recommendation", func(t *testing.T) {
		api := &fakeAPI{items: map[string]client.InstanceSizing{
			"vm_3": {InstanceID: "vm_3", Verdict: client.SizeIdle, Reason: "Almost nothing for a week.", PartnerRecommendation: true, Source: "measured_in_vm"},
		}}
		m := readModel(t, api, "vm_3")
		if m.Verdict.ValueString() != "idle" || !m.Partner.ValueBool() || m.Suggestion != nil {
			t.Fatalf("model = %+v", m)
		}
		if m := readModel(t, &fakeAPI{items: map[string]client.InstanceSizing{"vm_4": {InstanceID: "vm_4", Verdict: client.SizeRight}}}, "vm_4"); m.Partner.ValueBool() || m.Partner.IsNull() {
			t.Fatalf("partner_recommendation must be false, not null: %+v", m.Partner)
		}
	})

	t.Run("not found gives hint", func(t *testing.T) {
		resp := read(t, &DataSource{api: &fakeAPI{items: map[string]client.InstanceSizing{}}}, "vm_9")
		if !resp.Diagnostics.HasError() {
			t.Fatal("expected error")
		}
		detail := resp.Diagnostics.Errors()[0].Detail()
		if !strings.Contains(detail, "No instance with this id") || !strings.Contains(detail, "req_1") {
			t.Fatalf("detail = %q", detail)
		}
	})

	t.Run("forbidden gives hint", func(t *testing.T) {
		api := &fakeAPI{err: fmt.Errorf("getting the sizing: %w", &client.APIError{Status: 403, Code: "FORBIDDEN", RequestID: "req_2"})}
		resp := read(t, &DataSource{api: api}, "vm_1")
		if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "instances:Read") {
			t.Fatalf("diagnostics = %v", resp.Diagnostics)
		}
	})
}
