// Package goal implements the pantechdynamics_goal resource.
package goal

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// goalAPI is the part of the API client this resource needs.
type goalAPI interface {
	CreateGoal(ctx context.Context, req client.CreateGoalRequest) (*client.Goal, error)
	GetGoal(ctx context.Context, id string) (*client.Goal, error)
	UpdateGoal(ctx context.Context, id string, req client.UpdateGoalRequest) (*client.Goal, error)
	DeleteGoal(ctx context.Context, id string) error
}

var (
	_ resource.Resource                   = &Resource{}
	_ resource.ResourceWithConfigure      = &Resource{}
	_ resource.ResourceWithImportState    = &Resource{}
	_ resource.ResourceWithValidateConfig = &Resource{}
	_ resource.ResourceWithModifyPlan     = &Resource{}
)

// Resource manages one goal: a kind of change Pantech proposes, for a person
// to approve unless the approval mode lets it run without asking.
type Resource struct{ api goalAPI }

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

// Metadata sets the resource type name: pantechdynamics_goal.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_goal"
}

var (
	kinds         = []string{client.GoalStopOnSchedule, client.GoalRightsize, client.GoalStopIdle, client.GoalCleanupStorage}
	approvalModes = []string{client.GoalAskEveryChange, client.GoalAllowLowRisk, client.GoalAllowAll}
	statuses      = []string{client.GoalActive, client.GoalPaused}
	days          = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}
	clock         = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// maxInstanceIDs is how many instances a goal may name.
const maxInstanceIDs = 100

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		Description: "A goal: what you want (stop instances on a schedule, right-size, stop idle instances, remove old storage), for which Pantech proposes changes every 15 minutes, " +
			"each with its monthly effect and risk. Nothing changes until a person approves a proposal (in the console, the CLI or the API), unless approval_mode lets the goal run some changes without asking, " +
			"as its creator; a delete always needs a person. The API has no way to change a goal's name, kind or template, so changing any of them replaces the goal (its open proposals are withdrawn). " +
			"Needs goals:Create, goals:Update and goals:Delete, and every permission the kind's changes use. At most 20 goals per organization.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "The goal's id, starting with goal_.", Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Description: "1 to 100 characters, for you; it never reaches an action. Changing it replaces the goal.",
				Required:    true, PlanModifiers: replace,
				Validators: []validator.String{resourcekit.NameLength("goal", 100)},
			},
			"kind": schema.StringAttribute{
				Description: "\"stop_on_schedule\" (stop instances at a time of day and start them again; risk low), \"rightsize\" (resize instances that really struggle; a smaller plan is only ever advice), " +
					"\"stop_idle\" (stop instances that did almost nothing for a week) or \"cleanup_storage\" (delete volumes unattached for 14 days and/or snapshots older than 30 days; risk high). Changing it replaces the goal.",
				Required: true, PlanModifiers: replace,
				Validators: []validator.String{resourcekit.OneOf(kinds...)},
			},
			"template": templateAttribute(),
			"approval_mode": schema.StringAttribute{
				Description: "\"ask_every_change\" (default: a person approves every change), \"allow_low_risk\" (a schedule's stops and starts run by themselves) or \"allow_all\" " +
					"(every change but a delete runs by themselves). Changes that run by themselves run as the goal's creator, so only the creator can choose the last two.",
				Optional: true, Computed: true,
				Default:    stringdefault.StaticString(client.GoalAskEveryChange),
				Validators: []validator.String{resourcekit.OneOf(approvalModes...)},
			},
			"status": schema.StringAttribute{
				Description: "\"active\" or \"paused\". Left out, it follows the API: Pantech pauses a goal whose creator left the organization or lost a permission it needs (see paused_reason). " +
					"A goal Pantech paused (paused_reason \"paused_by_pantech\") is resumed only by Pantech support: Terraform never asks to resume it, and a plan that sets \"active\" is refused until then.",
				Optional: true, Computed: true, PlanModifiers: keep,
				Validators: []validator.String{resourcekit.OneOf(statuses...)},
			},
			"paused_reason": schema.StringAttribute{
				Description: "Why the goal is paused: \"paused_by_member\", \"creator_not_member\", \"creator_lacks_permission\" or \"paused_by_pantech\" (only Pantech support resumes it); null while it is active.",
				Computed:    true,
			},
			"paused_action": schema.StringAttribute{
				Description: "The permission the creator lost, for creator_lacks_permission; null otherwise.",
				Computed:    true,
			},
			"created_by": schema.StringAttribute{Description: "The member who created the goal; changes made without asking run as them.", Computed: true, PlanModifiers: keep},
			"created_at": schema.StringAttribute{Description: "When the goal was created, in RFC 3339 UTC.", Computed: true, PlanModifiers: keep},
			"version":    schema.Int64Attribute{Description: "The goal's version; it grows with every change.", Computed: true},
		},
	}
}

func templateAttribute() schema.SingleNestedAttribute {
	return schema.SingleNestedAttribute{
		Description: "What the goal covers. stop_on_schedule takes instances (instance_ids or tag_key) and schedule; rightsize and stop_idle take instances; cleanup_storage takes volumes and/or snapshots. " +
			"Changing it replaces the goal.",
		Required:      true,
		PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplace()},
		Attributes: map[string]schema.Attribute{
			"instances": schema.SingleNestedAttribute{
				Description: "Which instances: exactly one of all, instance_ids or tag_key.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"all": schema.BoolAttribute{Description: "Every instance of the organization. Not for stop_on_schedule.", Optional: true},
					"instance_ids": schema.ListAttribute{
						Description: "At most 100 instance ids, starting with vm_.", Optional: true, ElementType: types.StringType,
					},
					"tag_key":   schema.StringAttribute{Description: "The instances carrying this tag, at most 128 characters.", Optional: true, Validators: []validator.String{resourcekit.MaxLength(128)}},
					"tag_value": schema.StringAttribute{Description: "With tag_key: only this value, at most 256 characters; any value when left out.", Optional: true, Validators: []validator.String{resourcekit.MaxLength(256)}},
				},
			},
			"schedule": schema.SingleNestedAttribute{
				Description: "stop_on_schedule only: a daily stop and start.",
				Optional:    true,
				Attributes: map[string]schema.Attribute{
					"stop_at":  schema.StringAttribute{Description: "When to stop, HH:MM (24-hour) in time_zone, such as \"19:00\".", Required: true},
					"start_at": schema.StringAttribute{Description: "When to start again, HH:MM (24-hour) in time_zone, such as \"07:00\".", Required: true},
					"time_zone": schema.StringAttribute{
						Description: "An IANA time zone such as \"Africa/Lagos\". Left out, the organization's (Africa/Lagos in Nigeria, UTC elsewhere).",
						Optional:    true, Computed: true,
						PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
					},
					"days": schema.ListAttribute{
						Description: "The days it runs, from \"mon\", \"tue\", \"wed\", \"thu\", \"fri\", \"sat\" and \"sun\". Left out, every day.",
						Optional:    true, ElementType: types.StringType,
					},
				},
			},
			"volumes":   schema.BoolAttribute{Description: "cleanup_storage only: propose deleting volumes unattached for 14 days.", Optional: true},
			"snapshots": schema.BoolAttribute{Description: "cleanup_storage only: propose deleting snapshots older than 30 days (never a schedule's or a database's).", Optional: true},
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(goalAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// ValidateConfig checks, at plan time, that the template fits the kind, as
// the API would at apply time.
func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var kind types.String
	var tplObj types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("kind"), &kind)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("template"), &tplObj)...)
	if resp.Diagnostics.HasError() || kind.IsUnknown() || kind.IsNull() || tplObj.IsUnknown() || tplObj.IsNull() {
		return
	}
	// A part still unknown at plan time (from another resource) is left
	// for the API to judge.
	var t templateModel
	resp.Diagnostics.Append(tplObj.As(ctx, &t, basetypes.ObjectAsOptions{UnhandledUnknownAsEmpty: true})...)
	if resp.Diagnostics.HasError() {
		return
	}
	for _, p := range templateProblems(ctx, kind.ValueString(), &t) {
		resp.Diagnostics.AddAttributeError(p.at, "Invalid goal template", p.text)
	}
}

type problem struct {
	at   path.Path
	text string
}

// templateProblems lists what in a template does not fit its kind. Unknown
// values are not judged.
func templateProblems(ctx context.Context, kind string, t *templateModel) []problem {
	tpl := path.Root("template")
	var out []problem
	add := func(at path.Path, text string) { out = append(out, problem{at, text}) }

	out = append(out, instancesProblems(ctx, kind, t.Instances)...)
	out = append(out, scheduleProblems(ctx, t.Schedule)...)

	storage := t.Volumes.ValueBool() || t.Snapshots.ValueBool()
	switch kind {
	case client.GoalStopOnSchedule:
		if t.Schedule == nil {
			add(tpl.AtName("schedule"), "A stop_on_schedule goal needs a schedule with stop_at and start_at.")
		}
	case client.GoalRightsize, client.GoalStopIdle:
		if t.Schedule != nil {
			add(tpl.AtName("schedule"), "Only a stop_on_schedule goal takes a schedule.")
		}
	case client.GoalCleanupStorage:
		if t.Instances != nil {
			add(tpl.AtName("instances"), "A cleanup_storage goal covers volumes and snapshots, not instances.")
		}
		if t.Schedule != nil {
			add(tpl.AtName("schedule"), "Only a stop_on_schedule goal takes a schedule.")
		}
		if !storage && known(t.Volumes) && known(t.Snapshots) {
			add(tpl, "A cleanup_storage goal needs volumes = true, snapshots = true, or both.")
		}
	}
	if kind != client.GoalCleanupStorage && storage {
		add(tpl, "Only a cleanup_storage goal takes volumes and snapshots.")
	}
	return out
}

func known(b types.Bool) bool { return !b.IsUnknown() }

func instancesProblems(ctx context.Context, kind string, i *instancesModel) []problem {
	at := path.Root("template").AtName("instances")
	if i == nil {
		if kind == client.GoalCleanupStorage {
			return nil
		}
		return []problem{{at, fmt.Sprintf("A %s goal needs instances: all, instance_ids or tag_key.", kind)}}
	}
	if i.All.IsUnknown() || i.InstanceIDs.IsUnknown() || i.TagKey.IsUnknown() {
		return nil
	}
	var out []problem
	var ids []string
	_ = i.InstanceIDs.ElementsAs(ctx, &ids, true)
	chosen := 0
	for _, set := range []bool{i.All.ValueBool(), len(ids) > 0, i.TagKey.ValueString() != ""} {
		if set {
			chosen++
		}
	}
	if chosen != 1 {
		out = append(out, problem{at, "Set exactly one of all = true, instance_ids or tag_key."})
	}
	if i.All.ValueBool() && kind == client.GoalStopOnSchedule {
		out = append(out, problem{at.AtName("all"), "A schedule names its instances by instance_ids or tag_key, never all."})
	}
	if len(ids) > maxInstanceIDs {
		out = append(out, problem{at.AtName("instance_ids"), fmt.Sprintf("At most %d instance ids, got %d.", maxInstanceIDs, len(ids))})
	}
	for _, id := range ids {
		if id != "" && !strings.HasPrefix(id, "vm_") {
			out = append(out, problem{at.AtName("instance_ids"), fmt.Sprintf("%q is not an instance id: they start with vm_.", id)})
		}
	}
	if i.TagValue.ValueString() != "" && i.TagKey.ValueString() == "" && !i.TagKey.IsUnknown() {
		out = append(out, problem{at.AtName("tag_value"), "tag_value goes with tag_key."})
	}
	return out
}

func scheduleProblems(ctx context.Context, s *scheduleModel) []problem {
	if s == nil {
		return nil
	}
	at := path.Root("template").AtName("schedule")
	var out []problem
	for name, v := range map[string]types.String{"stop_at": s.StopAt, "start_at": s.StartAt} {
		if !v.IsUnknown() && !v.IsNull() && !clock.MatchString(v.ValueString()) {
			out = append(out, problem{at.AtName(name), fmt.Sprintf("%q is not a time of day as HH:MM (24-hour), such as \"19:00\".", v.ValueString())})
		}
	}
	var ds []string
	if !s.Days.IsUnknown() {
		_ = s.Days.ElementsAs(ctx, &ds, true)
	}
	for _, d := range ds {
		if !contains(days, d) {
			out = append(out, problem{at.AtName("days"), fmt.Sprintf("%q is not a day: use %s.", d, strings.Join(days, ", "))})
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ModifyPlan refuses, at plan time and before anything is sent, to resume a
// goal Pantech paused: only Pantech support resumes it, so asking the API
// would fail on every apply. Leaving status out, or "paused", plans nothing.
func (r *Resource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var reason, status types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("paused_reason"), &reason)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("status"), &status)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if reason.ValueString() == client.GoalPausedByPantech && status.ValueString() == client.GoalActive {
		resp.Diagnostics.AddAttributeError(path.Root("status"), "Goal paused by Pantech",
			"Pantech paused this goal, and only Pantech support resumes it, so Terraform does not ask to resume it. "+
				"Set status to \"paused\", or leave it out, until Pantech support has resumed it. Its proposals can still be rejected, and the goal deleted.")
	}
}

// Create sets the goal, then pauses it if the plan says so.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	tpl, diags := toTemplate(ctx, plan.Template)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := r.api.CreateGoal(ctx, client.CreateGoalRequest{
		Name: plan.Name.ValueString(), Kind: plan.Kind.ValueString(), Template: tpl, ApprovalMode: plan.ApprovalMode.ValueString(),
	})
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating goal", err, attributeFor, hints)
		return
	}
	template := withTimeZone(plan.Template, g.Template)
	// Save the goal before the follow-up, so a failed pause still leaves it
	// in state rather than orphaned.
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(g, template))...)
	if want := plan.Status.ValueString(); want != "" && !plan.Status.IsUnknown() && want != g.Status {
		updated, err := r.api.UpdateGoal(ctx, g.ID, client.UpdateGoalRequest{Status: &want})
		if err != nil {
			resourcekit.AddHintedError(&resp.Diagnostics, "Error setting the new goal's status", err, hints)
			return
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(updated, template))...)
	}
}

// Read refreshes the goal. A goal deleted elsewhere leaves state; a template
// that no longer matches the API's shows as a change, which replaces it.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	g, err := r.api.GetGoal(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading goal", err, hints)
		return
	}
	template := state.Template
	if template == nil || !sameTemplate(ctx, template, g.Template) {
		template = fromTemplate(g.Template)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(g, template))...)
}

// Update pauses, resumes or changes the approval mode; everything else
// replaces the goal.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	change := updateRequest(plan, state)
	if state.PausedReason.ValueString() == client.GoalPausedByPantech && change.Status != nil && *change.Status == client.GoalActive {
		// ModifyPlan refuses this plan; never send it if one gets here.
		resp.Diagnostics.AddAttributeError(path.Root("status"), "Goal paused by Pantech", "Only Pantech support resumes a goal Pantech paused.")
		return
	}
	g, err := r.api.UpdateGoal(ctx, state.ID.ValueString(), change)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error updating goal", err, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(g, state.Template))...)
}

// updateRequest sends only what the plan changes: re-sending an unchanged
// allow_all would be refused for anyone but the goal's creator. The API
// refuses an empty change, so with nothing else to send it sends the
// approval mode.
func updateRequest(plan, state model) client.UpdateGoalRequest {
	var out client.UpdateGoalRequest
	mode := plan.ApprovalMode.ValueString()
	if mode != state.ApprovalMode.ValueString() {
		out.ApprovalMode = &mode
	}
	if !plan.Status.IsUnknown() && !plan.Status.IsNull() && plan.Status.ValueString() != state.Status.ValueString() {
		status := plan.Status.ValueString()
		out.Status = &status
	}
	if out.ApprovalMode == nil && out.Status == nil {
		out.ApprovalMode = &mode
	}
	return out
}

// Delete removes the goal; its open proposals are withdrawn. One already gone
// counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.api.DeleteGoal(ctx, state.ID.ValueString()); err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error deleting goal", err, hints)
	}
}

// ImportState adopts a goal by its id; Read fills in the rest.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, "goal", "goal_", req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// attributeFor points a 422 field at its attribute: template.schedule.stop_at,
// template.instances.instance_ids[0] and the top-level fields.
func attributeFor(field string) (path.Path, bool) {
	if i := strings.IndexByte(field, '['); i >= 0 {
		field = field[:i]
	}
	switch field {
	case "name", "kind", "approval_mode":
		return path.Root(field), true
	case "template":
		return path.Root("template"), true
	}
	parts := strings.Split(field, ".")
	if len(parts) < 2 || parts[0] != "template" {
		return path.Path{}, false
	}
	p := path.Root("template")
	for _, name := range parts[1:] {
		p = p.AtName(name)
	}
	return p, true
}

var hints = map[string]string{
	"GOAL_LIMIT_REACHED":     "Your organization already has 20 goals. Delete one first.",
	"GOAL_MODE_CREATOR_ONLY": "Only the goal's creator can let it run changes without asking (allow_low_risk, allow_all). Anyone who may update it can set ask_every_change.",
	"ACCESS_DENIED":          "Your access policies do not allow this goals action, or a permission the goal's kind uses (instances:Stop, instances:Start, instances:Resize, volumes:Delete or snapshots:Delete). The detail names it.",
	"GOALS_UNAVAILABLE":      "Goals are not available right now. Try again later.",
	"GOAL_PAUSED_BY_PANTECH": "Pantech paused this goal, and only Pantech support resumes it. Leave status out, or set it to \"paused\", until then.",
	"CONFLICT":               "The goal changed while this was asked for. Run terraform plan again.",
	"INSUFFICIENT_SCOPE":     "Goals need an API key with the write scope; an AI app's key also needs its delete scope to delete a goal.",
}
