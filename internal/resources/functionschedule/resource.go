// Package functionschedule implements the pantechdynamics_function_schedule resource.
package functionschedule

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// scheduleAPI is the part of the API client this resource needs.
type scheduleAPI interface {
	CreateFunctionSchedule(ctx context.Context, functionID string, req client.CreateFunctionScheduleRequest) (*client.FunctionSchedule, error)
	GetFunctionSchedule(ctx context.Context, functionID, scheduleID string) (*client.FunctionSchedule, error)
	UpdateFunctionSchedule(ctx context.Context, functionID, scheduleID string, req client.UpdateFunctionScheduleRequest) (*client.FunctionSchedule, error)
	DeleteFunctionSchedule(ctx context.Context, functionID, scheduleID string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one schedule that calls a function on a timetable.
type Resource struct{ api scheduleAPI }

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID          types.String `tfsdk:"id"`
	FunctionID  types.String `tfsdk:"function_id"`
	Expression  types.String `tfsdk:"expression"`
	TimeZone    types.String `tfsdk:"time_zone"`
	Description types.String `tfsdk:"description"`
	Input       types.String `tfsdk:"input"`
	Enabled     types.Bool   `tfsdk:"enabled"`
	NextRunAt   types.String `tfsdk:"next_run_at"`
}

// Metadata sets the resource type name: pantechdynamics_function_schedule.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_function_schedule"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A schedule that calls a function on a timetable, with an optional JSON input. A function can have up to 10. function_id replaces it; everything else changes in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "Identifier of the schedule (fns_...).", Computed: true, PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()}},
			"function_id": schema.StringAttribute{
				Description: "The function (fn_...).", Required: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{resourcekit.IDPrefix("function", "fn_")},
			},
			"expression": schema.StringAttribute{
				Description: "Five cron fields (minute hour day-of-month month day-of-week), such as \"0 6 * * 1-5\"; @hourly, @daily, @weekly or @monthly; or rate(N minutes|hours|days). At most once a minute.",
				Required:    true,
			},
			"time_zone": schema.StringAttribute{
				Description: "The IANA time zone a cron expression is read in, such as \"Africa/Lagos\". Defaults to \"UTC\".",
				Optional:    true, Computed: true, Default: stringdefault.StaticString("UTC"),
			},
			"description": schema.StringAttribute{
				Description: "A note for yourself. Defaults to \"\".", Optional: true, Computed: true, Default: stringdefault.StaticString(""),
			},
			"input": schema.StringAttribute{
				Description: "JSON passed to the function as the event's input, such as jsonencode({ report = \"daily\" }). Left out, null.",
				Optional:    true, Validators: []validator.String{jsonValidator{}},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether it runs. false pauses it without losing it; runs missed while paused are not caught up. Defaults to true.",
				Optional:    true, Computed: true, Default: booldefault.StaticBool(true),
			},
			"next_run_at": schema.StringAttribute{Description: "When it runs next, in RFC 3339 UTC; null while paused.", Computed: true},
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(scheduleAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create adds the schedule, then pauses it if enabled is false (a schedule is
// created running).
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	fn := plan.FunctionID.ValueString()
	body := client.CreateFunctionScheduleRequest{Expression: plan.Expression.ValueString(), TimeZone: plan.TimeZone.ValueString(), Description: plan.Description.ValueString()}
	if !plan.Input.IsNull() {
		body.Input = json.RawMessage(plan.Input.ValueString())
	}
	s, err := r.api.CreateFunctionSchedule(ctx, fn, body)
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error creating function schedule", err, attributeFor)
		return
	}
	m := fromAPI(plan, fn, s)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
	if resp.Diagnostics.HasError() || plan.Enabled.ValueBool() {
		return
	}
	paused := "paused"
	if s, err = r.api.UpdateFunctionSchedule(ctx, fn, s.ID, client.UpdateFunctionScheduleRequest{State: &paused}); err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error pausing function schedule", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(plan, fn, s))...)
}

// Read refreshes state; a schedule deleted outside Terraform leaves state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.api.GetFunctionSchedule(ctx, state.FunctionID.ValueString(), state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading function schedule", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(state, state.FunctionID.ValueString(), s))...)
}

// Update sends what changed.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := toUpdateRequest(state, plan)
	s, err := r.api.UpdateFunctionSchedule(ctx, state.FunctionID.ValueString(), state.ID.ValueString(), body)
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error updating function schedule", err, attributeFor)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(plan, state.FunctionID.ValueString(), s))...)
}

// Delete removes the schedule; one already gone counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteFunctionSchedule(ctx, state.FunctionID.ValueString(), state.ID.ValueString())
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error deleting function schedule", err, nil)
	}
}

// ImportState adopts a schedule as "<function_id>/<schedule_id>".
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	fn, id, ok := strings.Cut(req.ID, "/")
	if !ok || !strings.HasPrefix(fn, "fn_") || !strings.HasPrefix(id, "fns_") {
		resp.Diagnostics.AddError("Invalid import id", "Import a function schedule as <function_id>/<schedule_id>, such as fn_abc/fns_def.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("function_id"), fn)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func toUpdateRequest(state, plan model) client.UpdateFunctionScheduleRequest {
	var req client.UpdateFunctionScheduleRequest
	str := func(v types.String) *string { s := v.ValueString(); return &s }
	if !plan.Expression.Equal(state.Expression) {
		req.Expression = str(plan.Expression)
	}
	if !plan.TimeZone.Equal(state.TimeZone) {
		req.TimeZone = str(plan.TimeZone)
	}
	if !plan.Description.Equal(state.Description) {
		req.Description = str(plan.Description)
	}
	if !sameJSON(plan.Input, state.Input) {
		raw := json.RawMessage("null")
		if !plan.Input.IsNull() {
			raw = json.RawMessage(plan.Input.ValueString())
		}
		req.Input = &raw
	}
	if !plan.Enabled.Equal(state.Enabled) {
		s := "paused"
		if plan.Enabled.ValueBool() {
			s = "active"
		}
		req.State = &s
	}
	return req
}

// fromAPI is the schedule as the API has it. input keeps the configured text
// while it means the same JSON, so formatting never shows as a diff.
func fromAPI(prior model, functionID string, s *client.FunctionSchedule) model {
	m := model{
		ID: types.StringValue(s.ID), FunctionID: types.StringValue(functionID), Expression: types.StringValue(s.Expression),
		TimeZone: types.StringValue(s.TimeZone), Description: types.StringValue(s.Description),
		Enabled: types.BoolValue(s.State == "active"), NextRunAt: resourcekit.Timestamp(s.NextRunAt),
	}
	api := types.StringNull()
	if len(s.Input) > 0 && !bytes.Equal(bytes.TrimSpace(s.Input), []byte("null")) {
		api = types.StringValue(string(s.Input))
	}
	if sameJSON(prior.Input, api) {
		m.Input = prior.Input
	} else {
		m.Input = api
	}
	return m
}

// sameJSON reports whether two JSON strings (or nulls) mean the same value.
func sameJSON(a, b types.String) bool {
	if a.IsNull() || b.IsNull() {
		return a.IsNull() == b.IsNull()
	}
	var x, y any
	if json.Unmarshal([]byte(a.ValueString()), &x) != nil || json.Unmarshal([]byte(b.ValueString()), &y) != nil {
		return a.ValueString() == b.ValueString()
	}
	xb, _ := json.Marshal(x)
	yb, _ := json.Marshal(y)
	return bytes.Equal(xb, yb)
}

func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "expression", "time_zone", "description", "input":
		return path.Root(field), true
	}
	return path.Path{}, false
}

type jsonValidator struct{}

func (jsonValidator) Description(context.Context) string               { return "valid JSON" }
func (v jsonValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (jsonValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || json.Valid([]byte(req.ConfigValue.ValueString())) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid input", "input must be JSON, such as jsonencode({ report = \"daily\" }).")
}
