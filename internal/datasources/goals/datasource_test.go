package goals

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
	goals []client.Goal
	err   error
}

func (f *fakeAPI) ListGoals(context.Context) ([]client.Goal, error) { return f.goals, f.err }

func read(t *testing.T, api goalsAPI) (model, datasource.ReadResponse) {
	t.Helper()
	ds := &DataSource{api: api}
	var sresp datasource.SchemaResponse
	ds.Schema(ctx, datasource.SchemaRequest{}, &sresp)
	if d := sresp.Schema.ValidateImplementation(ctx); d.HasError() {
		t.Fatalf("schema invalid: %v", d)
	}
	typ, ok := sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema is not an object")
	}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
	ds.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}, &resp)
	var m model
	if !resp.Diagnostics.HasError() {
		if d := resp.State.Get(ctx, &m); d.HasError() {
			t.Fatalf("state.Get = %v", d)
		}
	}
	return m, resp
}

func TestMetadata(t *testing.T) {
	var meta datasource.MetadataResponse
	New().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_goals" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}
	c, _ := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	ds := &DataSource{}
	var resp datasource.ConfigureResponse
	ds.Configure(ctx, datasource.ConfigureRequest{ProviderData: c}, &resp)
	if resp.Diagnostics.HasError() || ds.api == nil {
		t.Fatalf("real client must satisfy goalsAPI: %v", resp.Diagnostics)
	}
}

func TestRead(t *testing.T) {
	created := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	env, dev, reason := "env", "dev", "paused_by_member"
	m, resp := read(t, &fakeAPI{goals: []client.Goal{
		{ID: "goal_1", Name: "Dev at night", Kind: client.GoalStopOnSchedule, ApprovalMode: client.GoalAskEveryChange, Status: client.GoalPaused, PausedReason: &reason,
			CreatedBy: "usr_1", CreatedAt: &created, Version: 2,
			Template: client.GoalTemplate{Instances: &client.GoalInstances{TagKey: &env, TagValue: &dev}, Schedule: &client.GoalSchedule{StopAt: "19:00", StartAt: "07:00", TimeZone: "Africa/Lagos"}}},
		{ID: "goal_2", Name: "Old storage", Kind: client.GoalCleanupStorage, ApprovalMode: client.GoalAskEveryChange, Status: client.GoalActive,
			Template: client.GoalTemplate{Volumes: true}},
	}})
	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
	if m.ID.ValueString() != "goals" || len(m.Goals) != 2 {
		t.Fatalf("model = %+v", m)
	}
	g := m.Goals[0]
	if g.PausedReason.ValueString() != "paused_by_member" || g.CreatedAt.ValueString() != "2026-12-06T10:00:00Z" || g.Version.ValueInt64() != 2 {
		t.Fatalf("goal = %+v", g)
	}
	if tp := g.Template; tp.TagKey.ValueString() != "env" || tp.StopAt.ValueString() != "19:00" || !tp.Days.IsNull() || tp.Volumes.ValueBool() {
		t.Fatalf("template = %+v", tp)
	}
	if tp := m.Goals[1].Template; !tp.Volumes.ValueBool() || !tp.StopAt.IsNull() || !tp.All.IsNull() {
		t.Fatalf("cleanup template = %+v", tp)
	}
}

func TestReadErrors(t *testing.T) {
	m, resp := read(t, &fakeAPI{})
	if resp.Diagnostics.HasError() || m.Goals == nil {
		t.Fatalf("no goals must be an empty list: %+v %v", m, resp.Diagnostics)
	}
	_, resp = read(t, &fakeAPI{err: fmt.Errorf("listing goals: %w", &client.APIError{Status: 503, Code: "GOALS_UNAVAILABLE"})})
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "not available right now") {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
}
