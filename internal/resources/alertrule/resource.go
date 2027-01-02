// Package alertrule implements the pantechdynamics_alert_rule resource: one
// of the organization's Monitoring and alerts rules (part of Pantech Pro),
// which tells people when something unusual happens, such as many servers
// created in a short time or a sign-in from a new country.
package alertrule

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	idPrefix = "alr_"
	kind     = "alert rule"
)

// knownTypes are the alert types when this provider was built, for
// descriptions and error messages only: the API decides which types exist.
var knownTypes = []string{
	"vm_burst", "delete_burst", "spend_spike", "sign_in_new_country", "failed_sign_ins",
	"api_key_new_location", "team_change", "risky_network", "high_egress",
}

// alertRuleAPI is the part of the API client this resource needs.
type alertRuleAPI interface {
	ListAlertRules(ctx context.Context) ([]client.AlertRule, error)
	ListAlertTypes(ctx context.Context) ([]client.AlertType, error)
	GetAlertRule(ctx context.Context, id string) (*client.AlertRule, error)
	CreateAlertRule(ctx context.Context, req client.CreateAlertRuleRequest) (*client.AlertRule, error)
	UpdateAlertRule(ctx context.Context, id string, req client.UpdateAlertRuleRequest) (*client.AlertRule, error)
	DeleteAlertRule(ctx context.Context, id string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
	_ resource.ResourceWithModifyPlan  = &Resource{}
)

// Resource manages one alert rule.
type Resource struct {
	api alertRuleAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

// Metadata sets the type name: pantechdynamics_alert_rule.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_rule"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "An alert rule of Monitoring and alerts, part of Pantech Pro: it watches what already happens in your organization (the activity log, sign-ins, spend, traffic) and tells people when something unusual happens. " +
			"Alerts only tell: nothing is ever blocked or changed. Each type is one rule per organization, so a second rule of a type is refused with ALERT_RULE_EXISTS; import the existing rule instead. " +
			"A rule fires at most once per cooldown_minutes; a threshold rule fires when it is crossed and recovers silently when it is not. Only events after the rule is created, or last changed, count. " +
			"Needs alerts:Manage to change (alerts:Read to read), and an organization with Pantech Pro (PRO_REQUIRED otherwise). " +
			"Disk, processor and connection alerts of a managed database are set on the database itself and do not need Pantech Pro.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "Identifier of the rule, starting with alr_.", Computed: true, PlanModifiers: keep},
			"type": schema.StringAttribute{
				Description: "What the rule watches, one of: " +
					"'vm_burst' ('count' [5] servers created within 'window_minutes' [10]), " +
					"'delete_burst' ('count' [3] servers, databases or volumes deleted within 'window_minutes' [10]), " +
					"'spend_spike' (today's spend at 'multiplier_percent' [200] of the 14-day daily average, 0 turns the comparison off, or over 'daily_budget_minor' / 'monthly_budget_minor' [0, none] in minor units of your currency; checked hourly), " +
					"'sign_in_new_country', " +
					"'failed_sign_ins' ('count' [5] failed sign-ins of one member within 'window_minutes' [15]), " +
					"'api_key_new_location' (an API key used from an address it has not used in 'lookback_days' [30]), " +
					"'team_change', " +
					"'risky_network' (a security group or subnet firewall rule opens SSH or RDP to the whole internet) or " +
					"'high_egress' (a server's last hour of outbound traffic at 'multiplier_percent' [500] of its 7-day hourly average and at least 'floor_mb' [1024] megabytes; checked hourly). " +
					"Parameters and their defaults are in brackets. Changing the type replaces the rule.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{typeName{}},
			},
			"title": schema.StringAttribute{Description: "The type's title, such as \"Many servers created\".", Computed: true, PlanModifiers: keep},
			"enabled": schema.BoolAttribute{
				Description: "Whether the rule is checked. Defaults to true. Changed in place.",
				Optional:    true, Computed: true, Default: booldefault.StaticBool(true),
			},
			"parameters": schema.MapAttribute{
				Description: "The type's parameters to set, by name, as whole numbers (see type, or the pantechdynamics_alert_types data source, for each type's parameters, defaults and ranges, which are checked at plan time). " +
					"A parameter left out takes its default; removing one from this map later puts it back to its default (if the defaults cannot be read then, the apply fails and changes nothing, so the next apply tries again). " +
					"effective_parameters shows every parameter as the rule uses it. Changed in place.",
				ElementType: types.Int64Type,
				Optional:    true,
				Validators:  []validator.Map{parameterMap{}},
			},
			"effective_parameters": schema.MapAttribute{
				Description: "Every parameter of the type as the rule uses it, defaults included.",
				ElementType: types.Int64Type,
				Computed:    true,
			},
			"channels": schema.SingleNestedAttribute{
				Description: "Where the rule's alerts go. Left out, email and the in-app inbox go to the organization's owners and admins. Set, it replaces the channels as a whole: an attribute left out of it is off. Changed in place.",
				Optional:    true, Computed: true,
				Default:    objectdefault.StaticValue(defaultChannels()),
				Validators: []validator.Object{atLeastOneChannel{}},
				Attributes: map[string]schema.Attribute{
					"email": schema.BoolAttribute{
						Description: "Email the alert: to email_recipients, or to the active owners and admins when it is empty. Only members with a verified address are emailed. Defaults to false inside channels.",
						Optional:    true, Computed: true, Default: booldefault.StaticBool(false),
					},
					"email_recipients": schema.SetAttribute{
						Description: fmt.Sprintf("User ids (usr_...) of the members to email and notify, at most %d, all active members of the organization. Empty means the owners and admins.", maxEmailRecipients),
						ElementType: types.StringType,
						Optional:    true, Computed: true,
						Default:    setdefault.StaticValue(types.SetValueMust(types.StringType, []attr.Value{})),
						Validators: []validator.Set{recipients{}},
					},
					"inbox": schema.BoolAttribute{
						Description: "Write an in-app notice for the same people. Defaults to false inside channels.",
						Optional:    true, Computed: true, Default: booldefault.StaticBool(false),
					},
					"webhook": schema.BoolAttribute{
						Description: "Send the alert.fired event to your webhooks that subscribe to it (pantechdynamics_webhook). Defaults to false inside channels.",
						Optional:    true, Computed: true, Default: booldefault.StaticBool(false),
					},
				},
			},
			"cooldown_minutes": schema.Int64Attribute{
				Description: fmt.Sprintf("The rule fires at most once in this many minutes, %d to %d. Defaults to 60. Changed in place.", minCooldownMinutes, maxCooldownMinutes),
				Optional:    true, Computed: true, Default: int64default.StaticInt64(60),
				Validators: []validator.Int64{resourcekit.IntBetween(minCooldownMinutes, maxCooldownMinutes)},
			},
			"created_at": schema.StringAttribute{Description: "When the rule was created, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep},
		},
	}
}

// Configure receives the API client from the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(alertRuleAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create adds the rule. A second rule of the type is refused; the error
// names the existing rule so it can be imported.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, diags := toCreateRequest(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.api.CreateAlertRule(ctx, body)
	if client.HasCode(err, client.CodeAlertRuleExists) {
		r.addExistsError(ctx, &resp.Diagnostics, body.Type, err)
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Error creating alert rule", err, "alerts:Manage")
		return
	}
	state, diags := fromAPIResponse(ctx, plan, rule)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Read refreshes state; a rule deleted outside Terraform is removed.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	rule, err := r.api.GetAlertRule(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if client.HasCode(err, client.CodeProRenewalRequired) && state.Type.IsNull() {
		// An import stores only the id, so keeping that state would leave a
		// rule with no type, which the next plan would replace.
		resp.Diagnostics.AddError("Cannot import the alert rule during the Pantech Pro renewal", importRenewalDetail(err))
		return
	}
	if client.HasCode(err, client.CodeProRenewalRequired) {
		// The rule keeps running while the renewal is in grace; only reading
		// it waits. Keep the state rather than block every plan.
		resp.Diagnostics.AddWarning("Pantech Pro renewal failed", renewalDetail(err)+
			"\n\nThe rule keeps running meanwhile. Its state was not refreshed, and changing it will fail until Pro is renewed.")
		return
	}
	if err != nil {
		addError(&resp.Diagnostics, "Error reading alert rule", err, "alerts:Read")
		return
	}
	next, diags := fromAPIResponse(ctx, state, rule)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// Update sends only what changed. Any change starts the rule over (it stops
// firing and only later events count), so an update that changes nothing
// the API holds sends nothing. A parameter dropped from the map is put back
// to its default, read from the type catalogue.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, dropped, diags := toUpdateRequest(ctx, plan, state)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if len(dropped) > 0 && !r.resetDroppedParameters(ctx, &body, dropped, state, &resp.Diagnostics) {
		return
	}
	var rule *client.AlertRule
	var err error
	if body.Empty() {
		rule, err = r.api.GetAlertRule(ctx, state.ID.ValueString())
	} else {
		rule, err = r.api.UpdateAlertRule(ctx, state.ID.ValueString(), body)
	}
	if err != nil {
		addError(&resp.Diagnostics, "Error updating alert rule", err, "alerts:Manage")
		return
	}
	next, diags := fromAPIResponse(ctx, plan, rule)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// resetDroppedParameters adds the defaults of the dropped parameters to body.
// It reports false, with an error, when the type catalogue cannot be read:
// the update then sends nothing and the state keeps the dropped parameters,
// so the next apply tries again. Saving the update without the reset would
// leave the rule on its old value with no later plan to fix it.
func (r *Resource) resetDroppedParameters(ctx context.Context, body *client.UpdateAlertRuleRequest, dropped []string, state model, diags *diag.Diagnostics) bool {
	catalogue, err := r.catalogue(ctx)
	if err == nil && len(catalogue) == 0 {
		err = errors.New("the API returned no alert type catalogue")
	}
	if err != nil {
		diags.AddAttributeError(path.Root("parameters"), "Alert rule parameters not reset",
			fmt.Sprintf("%s left parameters, so %s should go back to the type's default, but the type catalogue that holds the defaults could not be read. Nothing was changed: apply again to retry, or set the parameter to the value you want.\n\n%s",
				strings.Join(dropped, ", "), pronoun(len(dropped)), err.Error()))
		return false
	}
	effective, d := int64Map(ctx, state.EffectiveParameters)
	diags.Append(d...)
	spec, ok := findType(catalogue, state.Type.ValueString())
	if unreset := resetDropped(body, dropped, effective, spec, ok); len(unreset) > 0 {
		// The type no longer has these parameters, so there is no default to
		// go back to; retrying would never succeed.
		diags.AddAttributeWarning(path.Root("parameters"), "Alert rule parameters keep their value",
			fmt.Sprintf("%s no longer in parameters, but the %s type has no default for %s, so the rule keeps its current value (see effective_parameters).",
				strings.Join(unreset, ", ")+pluralIs(len(unreset)), state.Type.ValueString(), pronoun(len(unreset))))
	}
	return !diags.HasError()
}

// Delete deletes the rule; its past alerts are kept. One already gone
// counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.api.DeleteAlertRule(ctx, state.ID.ValueString()); err != nil && !errors.Is(err, client.ErrNotFound) {
		addError(&resp.Diagnostics, "Error deleting alert rule", err, "alerts:Manage")
	}
}

// ImportState adopts a rule by id (alr_...) or by its type, since each type
// is one rule per organization.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	id := req.ID
	if !strings.HasPrefix(id, idPrefix) {
		if !namePattern.MatchString(id) {
			resp.Diagnostics.AddError("Invalid alert rule id", fmt.Sprintf("Expected an id starting with %q or an alert type such as vm_burst, got %q.", idPrefix, id))
			return
		}
		rules, err := r.api.ListAlertRules(ctx)
		if err != nil {
			addError(&resp.Diagnostics, "Error importing alert rule", err, "alerts:Read")
			return
		}
		found := ""
		for _, rule := range rules {
			if rule.Type == id {
				found = rule.ID
			}
		}
		if found == "" {
			resp.Diagnostics.AddError("Alert rule not found", fmt.Sprintf("Your organization has no %s rule to import. Create it with this resource instead.", id))
			return
		}
		id = found
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// addExistsError explains a second rule of a type and names the existing
// rule, found by listing, so it can be imported.
func (r *Resource) addExistsError(ctx context.Context, diags *diag.Diagnostics, ruleType string, err error) {
	existing := "<rule id>"
	if rules, listErr := r.api.ListAlertRules(ctx); listErr == nil {
		for _, rule := range rules {
			if rule.Type == ruleType {
				existing = rule.ID
			}
		}
	}
	diags.AddAttributeError(path.Root("type"), "Alert rule already exists",
		fmt.Sprintf("Your organization already has a %s rule (%s): each type is one rule per organization. "+
			"Import it to manage it with Terraform, with an import block:\n\n  import {\n    to = pantechdynamics_alert_rule.<name>\n    id = %q\n  }\n\n"+
			"or `terraform import pantechdynamics_alert_rule.<name> %s`. You can also import it by its type, %q.\n\n%s",
			ruleType, existing, existing, existing, ruleType, err.Error()))
}

// addError reports an API error, with a clear explanation for the refusals
// that are specific to alerts: no Pantech Pro, a missing permission, and
// alerts not available yet. 422 field errors point at their attributes.
func addError(diags *diag.Diagnostics, summary string, err error, action string) {
	switch {
	case client.HasCode(err, client.CodeProRenewalRequired):
		diags.AddError("Pantech Pro renewal failed", renewalDetail(err)+"\n\n"+err.Error())
	case client.HasCode(err, client.CodeProRequired):
		diags.AddError("Pantech Pro required",
			"Monitoring and alerts are part of Pantech Pro, and your organization does not have it. Upgrade the organization to Pantech Pro in the console, then apply again. "+
				"If the organization had Pantech Pro and no longer has it, its rules are kept but cannot be managed; run `terraform state rm` on them to stop managing them.\n\n"+err.Error())
	case client.HasCode(err, "ACCESS_DENIED"):
		diags.AddError(summary, err.Error()+"\n\nThe member who created this API key lacks "+action+". Use a key created by someone who has it, such as an owner or a member with the pol_pantech_alerts_manager policy.")
	case client.HasCode(err, client.CodeAlertsUnavailable):
		diags.AddError(summary, err.Error()+"\n\nMonitoring and alerts are not available yet. Try again later.")
	default:
		resourcekit.AddAPIError(diags, summary, err, attributeFor)
	}
}

// attributeFor maps a 422 field name to its attribute.
func attributeFor(field string) (path.Path, bool) {
	switch {
	case field == "type", field == "parameters", field == "channels", field == "cooldown_minutes":
		return path.Root(field), true
	case strings.HasPrefix(field, "parameters."):
		return path.Root("parameters").AtMapKey(strings.TrimPrefix(field, "parameters.")), true
	case field == "channels.email_recipients":
		return path.Root("channels").AtName("email_recipients"), true
	}
	return path.Path{}, false
}

// renewalDetail says until when to renew, from the error's grace_until.
func renewalDetail(err error) string {
	var apiErr *client.APIError
	until := ""
	if errors.As(err, &apiErr) {
		until = apiErr.GraceUntil
	}
	if until == "" {
		return "Pantech Pro's renewal could not be paid. Renew Pro from the organization's Pro page to manage alert rules again."
	}
	return "Pantech Pro's renewal could not be paid; renew by " + until + " from the organization's Pro page. Alert rules keep running until then, and stop when the grace period ends."
}

// importRenewalDetail explains an import that could not read the rule
// because Pantech Pro's renewal is unpaid.
func importRenewalDetail(err error) string {
	var apiErr *client.APIError
	when := "renew Pantech Pro from the organization's Pro page"
	if errors.As(err, &apiErr) && apiErr.GraceUntil != "" {
		when = "renew it by " + apiErr.GraceUntil + " from the organization's Pro page"
	}
	return "Can't import while the Pantech Pro renewal is unpaid: the rule cannot be read until then, and an import needs to read it. " +
		"The rule keeps running meanwhile. " + strings.ToUpper(when[:1]) + when[1:] + " and retry the import.\n\n" + err.Error()
}

func pronoun(n int) string {
	if n == 1 {
		return "it"
	}
	return "them"
}

func pluralIs(n int) string {
	if n == 1 {
		return " is"
	}
	return " are"
}
