package goal

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

// fakeAPI keeps goals by id.
type fakeAPI struct {
	goals     map[string]*client.Goal
	updates   []client.UpdateGoalRequest
	deleteErr error
}

func (f *fakeAPI) CreateGoal(_ context.Context, req client.CreateGoalRequest) (*client.Goal, error) {
	g := &client.Goal{ID: "goal_1", Name: req.Name, Kind: req.Kind, Template: req.Template, ApprovalMode: req.ApprovalMode, Status: client.GoalActive, Version: 1}
	f.goals[g.ID] = g
	return g, nil
}
func (f *fakeAPI) GetGoal(_ context.Context, id string) (*client.Goal, error) {
	if g, ok := f.goals[id]; ok {
		return g, nil
	}
	return nil, fmt.Errorf("getting goal %s: %w", id, client.ErrNotFound)
}
func (f *fakeAPI) UpdateGoal(_ context.Context, id string, req client.UpdateGoalRequest) (*client.Goal, error) {
	f.updates = append(f.updates, req)
	return f.goals[id], nil
}
func (f *fakeAPI) DeleteGoal(_ context.Context, id string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	if _, ok := f.goals[id]; !ok {
		return client.ErrNotFound
	}
	delete(f.goals, id)
	return nil
}

func strList(items ...string) types.List {
	return optionalList(items)
}

func TestMetadataAndConfigure(t *testing.T) {
	var meta resource.MetadataResponse
	New().Metadata(Ctx, resource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_goal" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}
	c, _ := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	r := &Resource{}
	var resp resource.ConfigureResponse
	r.Configure(Ctx, resource.ConfigureRequest{ProviderData: c}, &resp)
	if resp.Diagnostics.HasError() || r.api == nil {
		t.Fatalf("real client must satisfy goalAPI: %v", resp.Diagnostics)
	}
	var bad resource.ConfigureResponse
	(&Resource{}).Configure(Ctx, resource.ConfigureRequest{ProviderData: 1}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Fatal("wrong provider data must error")
	}
}

func TestTemplateProblems(t *testing.T) {
	sched := &scheduleModel{StopAt: types.StringValue("19:00"), StartAt: types.StringValue("07:00"), TimeZone: types.StringNull(), Days: types.ListNull(types.StringType)}
	tag := &instancesModel{All: types.BoolNull(), InstanceIDs: types.ListNull(types.StringType), TagKey: types.StringValue("env"), TagValue: types.StringNull()}
	all := &instancesModel{All: types.BoolValue(true), InstanceIDs: types.ListNull(types.StringType), TagKey: types.StringNull(), TagValue: types.StringNull()}
	ids := func(items ...string) *instancesModel {
		return &instancesModel{All: types.BoolNull(), InstanceIDs: strList(items...), TagKey: types.StringNull(), TagValue: types.StringNull()}
	}
	none, yes := types.BoolNull(), types.BoolValue(true)
	tpl := func(i *instancesModel, s *scheduleModel, vol, snap types.Bool) *templateModel {
		return &templateModel{Instances: i, Schedule: s, Volumes: vol, Snapshots: snap}
	}
	for _, tc := range []struct {
		name, kind string
		t          *templateModel
		want       string
	}{
		{"schedule by tag", client.GoalStopOnSchedule, tpl(tag, sched, none, none), ""},
		{"schedule needs a schedule", client.GoalStopOnSchedule, tpl(tag, nil, none, none), "needs a schedule"},
		{"schedule never all", client.GoalStopOnSchedule, tpl(all, sched, none, none), "never all"},
		{"bad time", client.GoalStopOnSchedule, tpl(tag, &scheduleModel{StopAt: types.StringValue("7pm"), StartAt: types.StringValue("07:00"), Days: types.ListNull(types.StringType)}, none, none), "HH:MM"},
		{"bad day", client.GoalStopOnSchedule, tpl(tag, &scheduleModel{StopAt: types.StringValue("19:00"), StartAt: types.StringValue("07:00"), Days: strList("monday")}, none, none), "not a day"},
		{"rightsize all", client.GoalRightsize, tpl(all, nil, none, none), ""},
		{"rightsize by ids", client.GoalRightsize, tpl(ids("vm_1", "vm_2"), nil, none, none), ""},
		{"not an instance id", client.GoalRightsize, tpl(ids("vol_1"), nil, none, none), "start with vm_"},
		{"idle needs instances", client.GoalStopIdle, tpl(nil, nil, none, none), "needs instances"},
		{"two ways to choose", client.GoalStopIdle, tpl(&instancesModel{All: yes, InstanceIDs: types.ListNull(types.StringType), TagKey: types.StringValue("env"), TagValue: types.StringNull()}, nil, none, none), "exactly one"},
		{"idle takes no schedule", client.GoalStopIdle, tpl(all, sched, none, none), "Only a stop_on_schedule"},
		{"cleanup volumes", client.GoalCleanupStorage, tpl(nil, nil, yes, none), ""},
		{"cleanup needs something", client.GoalCleanupStorage, tpl(nil, nil, none, none), "volumes = true"},
		{"cleanup takes no instances", client.GoalCleanupStorage, tpl(all, nil, yes, none), "not instances"},
		{"storage only for cleanup", client.GoalStopIdle, tpl(all, nil, yes, none), "Only a cleanup_storage"},
		{"tag value needs a key", client.GoalStopIdle, tpl(&instancesModel{All: yes, InstanceIDs: types.ListNull(types.StringType), TagKey: types.StringNull(), TagValue: types.StringValue("dev")}, nil, none, none), "goes with tag_key"},
		{"unknown ids are not judged", client.GoalRightsize, tpl(&instancesModel{All: types.BoolNull(), InstanceIDs: types.ListUnknown(types.StringType), TagKey: types.StringNull(), TagValue: types.StringNull()}, nil, none, none), ""},
	} {
		var got []string
		for _, p := range templateProblems(Ctx, tc.kind, tc.t) {
			got = append(got, p.text)
		}
		text := strings.Join(got, " | ")
		if (tc.want == "") != (text == "") || (tc.want != "" && !strings.Contains(text, tc.want)) {
			t.Errorf("%s: problems %q, want %q", tc.name, text, tc.want)
		}
	}
	ids101 := make([]string, 101)
	for i := range ids101 {
		ids101[i] = fmt.Sprintf("vm_%d", i)
	}
	if p := templateProblems(Ctx, client.GoalRightsize, tpl(ids(ids101...), nil, none, none)); len(p) != 1 || !strings.Contains(p[0].text, "At most 100") {
		t.Errorf("101 ids: %v", p)
	}
}

func TestTemplateRoundTrip(t *testing.T) {
	env, dev := "env", "dev"
	api := client.GoalTemplate{
		Instances: &client.GoalInstances{InstanceIDs: []string{}, TagKey: &env, TagValue: &dev},
		Schedule:  &client.GoalSchedule{StopAt: "19:00", StartAt: "07:00", TimeZone: "Africa/Lagos", Days: []string{}},
	}
	m := fromTemplate(api)
	if !m.Instances.All.IsNull() || !m.Instances.InstanceIDs.IsNull() || m.Instances.TagKey.ValueString() != "env" || !m.Schedule.Days.IsNull() || !m.Volumes.IsNull() {
		t.Fatalf("fromTemplate = %+v %+v %+v", m, m.Instances, m.Schedule)
	}
	if !sameTemplate(Ctx, m, api) {
		t.Fatal("a template must match the API's after a round trip")
	}
	// A time zone left to the API's default matches what it chose.
	m.Schedule.TimeZone = types.StringNull()
	if !sameTemplate(Ctx, m, api) {
		t.Fatal("a default time zone must match")
	}
	changed := api
	changed.Schedule = &client.GoalSchedule{StopAt: "20:00", StartAt: "07:00", TimeZone: "Africa/Lagos"}
	if sameTemplate(Ctx, m, changed) {
		t.Fatal("a changed stop_at must not match")
	}
	req, diags := toTemplate(Ctx, fromTemplate(api))
	if diags.HasError() || req.Instances.InstanceIDs != nil || req.Schedule.Days != nil || *req.Instances.TagValue != "dev" {
		t.Fatalf("toTemplate = %+v %v", req, diags)
	}
}

func TestUpdateRequestSendsOnlyWhatChanged(t *testing.T) {
	state := model{ApprovalMode: types.StringValue(client.GoalAllowAll), Status: types.StringValue(client.GoalActive)}
	// Pausing a goal another member let run without asking must not resend
	// allow_all, which only its creator may set.
	got := updateRequest(model{ApprovalMode: types.StringValue(client.GoalAllowAll), Status: types.StringValue(client.GoalPaused)}, state)
	if got.ApprovalMode != nil || got.Status == nil || *got.Status != client.GoalPaused {
		t.Fatalf("pause = %+v", got)
	}
	got = updateRequest(model{ApprovalMode: types.StringValue(client.GoalAskEveryChange), Status: types.StringUnknown()}, state)
	if got.ApprovalMode == nil || *got.ApprovalMode != client.GoalAskEveryChange || got.Status != nil {
		t.Fatalf("mode = %+v", got)
	}
	got = updateRequest(state, state)
	if got.ApprovalMode == nil {
		t.Fatalf("an update is never empty: %+v", got)
	}
}

func TestAttributeFor(t *testing.T) {
	for field, want := range map[string]string{
		"name":                               "name",
		"approval_mode":                      "approval_mode",
		"template.schedule.stop_at":          "template.schedule.stop_at",
		"template.instances.instance_ids[0]": "template.instances.instance_ids",
	} {
		p, ok := attributeFor(field)
		if !ok || p.String() != want {
			t.Errorf("%s: %v %v, want %s", field, p, ok, want)
		}
	}
	if _, ok := attributeFor("bogus"); ok {
		t.Error("an unknown field must not map")
	}
}

func TestReadDeleteAndImport(t *testing.T) {
	s := SchemaOf(t, New())
	created := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
	api := &fakeAPI{goals: map[string]*client.Goal{"goal_1": {
		ID: "goal_1", Name: "Old storage", Kind: client.GoalCleanupStorage, Template: client.GoalTemplate{Snapshots: true},
		ApprovalMode: client.GoalAskEveryChange, Status: client.GoalActive, CreatedBy: "usr_1", CreatedAt: &created, Version: 3,
	}}}
	r := &Resource{api: api}

	// After an import only the id is in state: Read fills in the rest.
	st := State(s, map[string]tftypes.Value{"id": Str("goal_1")})
	rr := &resource.ReadResponse{State: st}
	r.Read(Ctx, resource.ReadRequest{State: st}, rr)
	var m model
	if d := rr.State.Get(Ctx, &m); d.HasError() || m.Kind.ValueString() != client.GoalCleanupStorage || m.Template == nil || !m.Template.Snapshots.ValueBool() ||
		!m.Template.Volumes.IsNull() || m.Template.Instances != nil || m.Version.ValueInt64() != 3 || m.CreatedAt.ValueString() != "2026-12-06T10:00:00Z" {
		t.Fatalf("read = %+v %v", m, rr.Diagnostics)
	}

	dr := &resource.DeleteResponse{State: rr.State}
	r.Delete(Ctx, resource.DeleteRequest{State: rr.State}, dr)
	if dr.Diagnostics.HasError() || len(api.goals) != 0 {
		t.Fatalf("delete: %v", dr.Diagnostics)
	}
	// Gone: Read drops it, and a second delete succeeds.
	rr = &resource.ReadResponse{State: st}
	r.Read(Ctx, resource.ReadRequest{State: st}, rr)
	if !IsRemoved(rr.State) {
		t.Fatal("a goal deleted elsewhere must leave state")
	}
	dr = &resource.DeleteResponse{State: st}
	r.Delete(Ctx, resource.DeleteRequest{State: st}, dr)
	if dr.Diagnostics.HasError() {
		t.Fatalf("deleting a missing goal: %v", dr.Diagnostics)
	}
	api.deleteErr = &client.APIError{Status: 403, Code: "ACCESS_DENIED", Detail: "goals:Delete"}
	dr = &resource.DeleteResponse{State: st}
	r.Delete(Ctx, resource.DeleteRequest{State: st}, dr)
	if !strings.Contains(ErrorText(dr.Diagnostics), "access policies") {
		t.Fatalf("refused delete: %v", dr.Diagnostics)
	}

	ir := &resource.ImportStateResponse{State: EmptyState(s)}
	r.ImportState(Ctx, resource.ImportStateRequest{ID: "vm_1"}, ir)
	if !strings.Contains(ErrorText(ir.Diagnostics), "Invalid goal id") {
		t.Fatalf("import of a wrong id: %v", ir.Diagnostics)
	}
	ir = &resource.ImportStateResponse{State: EmptyState(s)}
	r.ImportState(Ctx, resource.ImportStateRequest{ID: "goal_7"}, ir)
	var id types.String
	if d := ir.State.GetAttribute(Ctx, path.Root("id"), &id); d.HasError() || id.ValueString() != "goal_7" {
		t.Fatalf("import: %v %v", id, ir.Diagnostics)
	}
}
