package loadbalancer

import (
	"context"
	"fmt"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// Limits of PUT /load-balancers/{id}/security.
const (
	maxRateLimits      = 10
	maxIPList          = 500
	maxCountries       = 60
	maxTrustedCIDRs    = 20
	maxDisabledRules   = 100
	maxExclusions      = 50
	maxExclusionRules  = 50
	maxPathPrefixLen   = 128
	defaultParanoia    = 1
	defaultBodyLimitKB = 16
	presetCloudflare   = "cloudflare"
	presetNone         = "none"
	headerCloudflare   = "CF-Connecting-IP"
	wafOff             = "off"
)

// Nested models. Lists of blocks and sets stay framework values, so an
// unknown value (from a for_each, say) never fails a conversion.
type wafModel struct {
	Mode               types.String `tfsdk:"mode"`
	Paranoia           types.Int64  `tfsdk:"paranoia"`
	FailClosed         types.Bool   `tfsdk:"fail_closed"`
	BodyInspectLimitKB types.Int64  `tfsdk:"body_inspect_limit_kb"`
	DisabledRuleIDs    types.Set    `tfsdk:"disabled_rule_ids"`
	Exclusions         types.List   `tfsdk:"exclusion"`
}

type exclusionModel struct {
	PathPrefix types.String `tfsdk:"path_prefix"`
	RuleIDs    types.Set    `tfsdk:"rule_ids"`
}

type rateLimitModel struct {
	PathPrefix    types.String `tfsdk:"path_prefix"`
	Requests      types.Int64  `tfsdk:"requests"`
	WindowSeconds types.Int64  `tfsdk:"window_seconds"`
	Key           types.String `tfsdk:"key"`
	Action        types.String `tfsdk:"action"`
}

type geoModel struct {
	BlockCountries types.Set `tfsdk:"block_countries"`
	AllowCountries types.Set `tfsdk:"allow_countries"`
}

type trustedModel struct {
	Preset types.String `tfsdk:"preset"`
	CIDRs  types.Set    `tfsdk:"cidrs"`
	Header types.String `tfsdk:"header"`
}

var (
	int64Set      = types.SetType{ElemType: types.Int64Type}
	stringSet     = types.SetType{ElemType: types.StringType}
	exclusionType = types.ObjectType{AttrTypes: map[string]attr.Type{"path_prefix": types.StringType, "rule_ids": int64Set}}
	wafAttrTypes  = map[string]attr.Type{
		"mode": types.StringType, "paranoia": types.Int64Type, "fail_closed": types.BoolType, "body_inspect_limit_kb": types.Int64Type,
		"disabled_rule_ids": int64Set, "exclusion": types.ListType{ElemType: exclusionType},
	}
	rateLimitType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"path_prefix": types.StringType, "requests": types.Int64Type, "window_seconds": types.Int64Type, "key": types.StringType, "action": types.StringType,
	}}
	geoAttrTypes       = map[string]attr.Type{"block_countries": stringSet, "allow_countries": stringSet}
	trustedAttrTypes   = map[string]attr.Type{"preset": types.StringType, "cidrs": stringSet, "header": types.StringType}
	applianceAttrTypes = map[string]attr.Type{"vcpu": types.Int64Type, "memory_mb": types.Int64Type, "waf_capable": types.BoolType}
	wafStatusAttrTypes = map[string]attr.Type{"state": types.StringType, "reported_at": types.StringType, "engine_down_since": types.StringType}
)

// securityAttributes are the plain attributes of the security settings and
// the read-only appliance and waf_status.
func securityAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"ip_allow": schema.SetAttribute{
			Description: "https appliance only: visitor IPv4 addresses or ranges (at most 500), such as your office, that country rules and rate limits never refuse. They still go through the WAF. Changed in place.",
			Optional:    true, ElementType: types.StringType,
			Validators: []validator.Set{ipListValidator{max: maxIPList, what: "ip_allow"}},
		},
		"ip_deny": schema.SetAttribute{
			Description: "https appliance only: visitor IPv4 addresses or ranges (at most 500) that are always refused with 403 (reason ip_denied). Changed in place.",
			Optional:    true, ElementType: types.StringType,
			Validators: []validator.Set{ipListValidator{max: maxIPList, what: "ip_deny"}},
		},
		"cidr_presets": schema.SetAttribute{
			Description: "https appliance only: managed address lists added to cidr_list (which addresses may connect at all) and to the appliance's firewall, kept current by the platform. \"cloudflare\" lets only Cloudflare connect: use it with trusted_proxies { preset = \"cloudflare\" } when your site is behind Cloudflare, so nobody can bypass Cloudflare by calling the load balancer's address directly. Free. Changed in place.",
			Optional:    true, ElementType: types.StringType,
			Validators: []validator.Set{stringSetOneOf{allowed: []string{presetCloudflare}}},
		},
		"appliance": schema.SingleNestedAttribute{
			Description:   "The appliance VM's size, and whether it can run the WAF; null for a vpc_native load balancer. waf_capable is set when the load balancer is created with the WAF on and cannot change afterwards.",
			Computed:      true,
			PlanModifiers: []planmodifier.Object{objectplanmodifier.UseStateForUnknown()},
			Attributes: map[string]schema.Attribute{
				"vcpu":        schema.Int64Attribute{Computed: true, Description: "vCPUs of the appliance."},
				"memory_mb":   schema.Int64Attribute{Computed: true, Description: "Memory of the appliance, in MB."},
				"waf_capable": schema.BoolAttribute{Computed: true, Description: "Whether it is built for the WAF (with at least 2 vCPUs)."},
			},
		},
		"waf_status": schema.SingleNestedAttribute{
			Description: "Whether the WAF engine answers.",
			Computed:    true,
			Attributes: map[string]schema.Attribute{
				"state":             schema.StringAttribute{Computed: true, Description: "\"off\"; \"pending\" until the engine is first seen; \"active\"; or \"degraded\" while it does not answer (requests then pass uninspected unless fail_closed is set)."},
				"reported_at":       schema.StringAttribute{Computed: true, Description: "When the engine last reported, or null."},
				"engine_down_since": schema.StringAttribute{Computed: true, Description: "Since when the engine has not answered, or null."},
			},
		},
	}
}

// securityBlocks are the waf, rate_limit, geo and trusted_proxies blocks.
func securityBlocks() map[string]schema.Block {
	return map[string]schema.Block{
		"waf": schema.SingleNestedBlock{
			Description: "https appliance only: a web application firewall that inspects each request with an industry-standard core rule set (SQL injection, cross-site scripting, remote code execution and other common attacks). " +
				"**The WAF needs a load balancer built for it, with at least 2 vCPUs: create the load balancer with this block (mode \"detect\" or \"block\") from the start.** Turning it on later for a load balancer created without it is refused at plan time; replace the load balancer instead. " +
				"Start with mode = \"detect\", read the WAF events in the console, add exclusion blocks for false positives, then switch to \"block\". It is a paid add-on, billed per load balancer per hour while mode is not \"off\" (see pantechdynamics_rate_card). Changed in place.",
			Attributes: map[string]schema.Attribute{
				"mode": schema.StringAttribute{
					Description: "\"off\", \"detect\" (match and record, never refuse; the safe first step) or \"block\" (refuse a flagged request with 403, reason waf_blocked).",
					Optional:    true, Computed: true, Default: stringdefault.StaticString("detect"),
					Validators: []validator.String{resourcekit.OneOf(wafOff, "detect", "block")},
				},
				"paranoia": schema.Int64Attribute{
					Description: "The rule set's paranoia level, 1 (the default) to 4. Higher levels catch more and also flag more ordinary traffic: try a new level in detect mode first.",
					Optional:    true, Computed: true, Default: int64default.StaticInt64(defaultParanoia),
					Validators: []validator.Int64{resourcekit.IntBetween(1, 4)},
				},
				"fail_closed": schema.BoolAttribute{
					Description: "In block mode, answer 503 when the WAF engine does not answer. The default, false, lets requests through uninspected (and Pantech is alerted), which keeps your site up.",
					Optional:    true, Computed: true, Default: booldefault.StaticBool(false),
				},
				"body_inspect_limit_kb": schema.Int64Attribute{
					Description: "How much of a request body is inspected, 1 to 64 KiB (default 16). A larger body has its headers and URL inspected. Binary and media bodies are never parsed.",
					Optional:    true, Computed: true, Default: int64default.StaticInt64(defaultBodyLimitKB),
					Validators: []validator.Int64{resourcekit.IntBetween(1, 64)},
				},
				"disabled_rule_ids": schema.SetAttribute{
					Description: "Rules switched off everywhere (at most 100), such as 942190. Prefer an exclusion for one path.",
					Optional:    true, ElementType: types.Int64Type,
					Validators: []validator.Set{ruleIDsValidator{max: maxDisabledRules}},
				},
			},
			Blocks: map[string]schema.Block{
				"exclusion": schema.ListNestedBlock{
					Description: "Rules switched off for paths starting with a prefix (at most 50): the fix for a false positive on one part of your site, such as a CMS editor.",
					Validators:  []validator.List{listMax{max: maxExclusions, what: "exclusion blocks"}},
					NestedObject: schema.NestedBlockObject{Attributes: map[string]schema.Attribute{
						"path_prefix": schema.StringAttribute{
							Description: "Starts with /, at most 128 characters of letters, digits and -._~/%:@!$&()*+,;=, such as \"/wp-admin/\".",
							Required:    true, Validators: []validator.String{pathPrefixValidator{}},
						},
						"rule_ids": schema.SetAttribute{
							Description: "The rules switched off under the prefix (1 to 50).",
							Required:    true, ElementType: types.Int64Type,
							Validators: []validator.Set{ruleIDsValidator{max: maxExclusionRules, min: 1}},
						},
					}},
				},
			},
		},
		"rate_limit": schema.ListNestedBlock{
			Description: "https appliance only: limits requests from one visitor address (or address and path) over a sliding window, at most 10 blocks, such as 10 logins a minute on /login. Free. Changed in place.",
			Validators:  []validator.List{listMax{max: maxRateLimits, what: "rate_limit blocks"}},
			NestedObject: schema.NestedBlockObject{Attributes: map[string]schema.Attribute{
				"path_prefix": schema.StringAttribute{
					Description: "Only requests whose path starts with this, such as \"/login\". Left out, every path.",
					Optional:    true, Validators: []validator.String{pathPrefixValidator{}},
				},
				"requests":       schema.Int64Attribute{Description: "Requests allowed per window, 1 to 100000.", Required: true, Validators: []validator.Int64{resourcekit.IntBetween(1, 100000)}},
				"window_seconds": schema.Int64Attribute{Description: "The window, 1 to 3600 seconds.", Required: true, Validators: []validator.Int64{resourcekit.IntBetween(1, 3600)}},
				"key": schema.StringAttribute{
					Description: "\"ip\" (the default) counts per visitor address; \"ip_path\" per address and path.",
					Optional:    true, Computed: true, Default: stringdefault.StaticString("ip"),
					Validators: []validator.String{resourcekit.OneOf("ip", "ip_path")},
				},
				"action": schema.StringAttribute{
					Description: "\"429\" (the default) answers 429 with Retry-After, which well-behaved clients wait out; \"deny\" answers 403.",
					Optional:    true, Computed: true, Default: stringdefault.StaticString("429"),
					Validators: []validator.String{resourcekit.OneOf("429", "deny")},
				},
			}},
		},
		"geo": schema.SingleNestedBlock{
			Description: "https appliance only, with the WAF on: refuse visitors by country (403, reason country_blocked). Set block_countries or allow_countries, not both. Part of the WAF add-on. Changed in place.",
			Attributes: map[string]schema.Attribute{
				"block_countries": schema.SetAttribute{
					Description: "ISO 3166-1 alpha-2 country codes (at most 60), such as \"KP\", whose visitors are refused.",
					Optional:    true, ElementType: types.StringType, Validators: []validator.Set{countriesValidator{}},
				},
				"allow_countries": schema.SetAttribute{
					Description: "ISO 3166-1 alpha-2 country codes (at most 60), such as \"NG\"; visitors from every other country are refused. Addresses in ip_allow are always let in.",
					Optional:    true, ElementType: types.StringType, Validators: []validator.Set{countriesValidator{}},
				},
			},
		},
		"trusted_proxies": schema.SingleNestedBlock{
			Description: "https appliance only: proxies in front of the load balancer, such as a CDN, whose header carries the real visitor address. Without it, rate limits, IP lists and country rules see the proxy's address. " +
				"For a site behind Cloudflare, set preset = \"cloudflare\" (and cidr_presets = [\"cloudflare\"] so only Cloudflare can connect). Free. Changed in place.",
			Attributes: map[string]schema.Attribute{
				"preset": schema.StringAttribute{
					Description: "\"cloudflare\" trusts Cloudflare's address ranges, kept current, with the CF-Connecting-IP header by default; \"none\" (the default) trusts only cidrs.",
					Optional:    true, Computed: true, Default: stringdefault.StaticString(presetNone),
					Validators: []validator.String{resourcekit.OneOf(presetNone, presetCloudflare)},
				},
				"cidrs": schema.SetAttribute{
					Description: "Your own proxies' IPv4 addresses or ranges (at most 20).",
					Optional:    true, ElementType: types.StringType, Validators: []validator.Set{ipListValidator{max: maxTrustedCIDRs, what: "trusted_proxies.cidrs"}},
				},
				"header": schema.StringAttribute{
					Description: "The header the visitor's address is in: \"CF-Connecting-IP\", \"X-Forwarded-For\" (its last value, the one your proxy appended), \"X-Real-IP\" or \"True-Client-IP\". Left out, the preset's header.",
					Optional:    true,
					Validators:  []validator.String{resourcekit.OneOf(headerCloudflare, "X-Forwarded-For", "X-Real-IP", "True-Client-IP")},
				},
			},
		},
	}
}

// securityConfigured reports whether the model sets any security setting.
func securityConfigured(m model) bool {
	return !m.WAF.IsNull() || len(m.RateLimits.Elements()) > 0 || !m.IPAllow.IsNull() || !m.IPDeny.IsNull() ||
		!m.Geo.IsNull() || !m.TrustedProxies.IsNull() || !m.CIDRPresets.IsNull()
}

// toSecurity builds the whole security configuration the model describes.
// PUT replaces it, so every list is sent, empty or not, sorted so two
// equal configurations compare equal.
func toSecurity(ctx context.Context, m model) (client.LoadBalancerSecurity, diag.Diagnostics) {
	var diags diag.Diagnostics
	sec := client.LoadBalancerSecurity{
		RateLimits:  []client.LoadBalancerRateLimit{},
		IPAllow:     sortedStrings(ctx, m.IPAllow, &diags),
		IPDeny:      sortedStrings(ctx, m.IPDeny, &diags),
		CIDRPresets: sortedStrings(ctx, m.CIDRPresets, &diags),
	}
	if !m.WAF.IsNull() && !m.WAF.IsUnknown() {
		var w wafModel
		diags.Append(m.WAF.As(ctx, &w, basetypes.ObjectAsOptions{})...)
		waf := &client.LoadBalancerWAF{
			Mode: w.Mode.ValueString(), Paranoia: w.Paranoia.ValueInt64(), FailClosed: w.FailClosed.ValueBool(),
			BodyInspectLimitKB: w.BodyInspectLimitKB.ValueInt64(), DisabledRuleIDs: sortedInts(ctx, w.DisabledRuleIDs, &diags),
			Exclusions: []client.LoadBalancerWAFExclusion{},
		}
		var exclusions []exclusionModel
		if !w.Exclusions.IsNull() && !w.Exclusions.IsUnknown() {
			diags.Append(w.Exclusions.ElementsAs(ctx, &exclusions, false)...)
		}
		for _, e := range exclusions {
			waf.Exclusions = append(waf.Exclusions, client.LoadBalancerWAFExclusion{PathPrefix: e.PathPrefix.ValueString(), RuleIDs: sortedInts(ctx, e.RuleIDs, &diags)})
		}
		sec.WAF = waf
	}
	var limits []rateLimitModel
	if !m.RateLimits.IsNull() && !m.RateLimits.IsUnknown() {
		diags.Append(m.RateLimits.ElementsAs(ctx, &limits, false)...)
	}
	for _, l := range limits {
		sec.RateLimits = append(sec.RateLimits, client.LoadBalancerRateLimit{
			PathPrefix: l.PathPrefix.ValueStringPointer(), Requests: l.Requests.ValueInt64(), WindowSeconds: l.WindowSeconds.ValueInt64(),
			Key: l.Key.ValueString(), Action: l.Action.ValueString(),
		})
	}
	if !m.Geo.IsNull() && !m.Geo.IsUnknown() {
		var g geoModel
		diags.Append(m.Geo.As(ctx, &g, basetypes.ObjectAsOptions{})...)
		sec.Geo = &client.LoadBalancerGeo{BlockCountries: upper(sortedStrings(ctx, g.BlockCountries, &diags)), AllowCountries: upper(sortedStrings(ctx, g.AllowCountries, &diags))}
	}
	if !m.TrustedProxies.IsNull() && !m.TrustedProxies.IsUnknown() {
		var tp trustedModel
		diags.Append(m.TrustedProxies.As(ctx, &tp, basetypes.ObjectAsOptions{})...)
		sec.TrustedProxies = &client.LoadBalancerTrustedProxies{Preset: tp.Preset.ValueString(), CIDRs: sortedStrings(ctx, tp.CIDRs, &diags), Header: tp.Header.ValueStringPointer()}
	}
	return sec, diags
}

// securityDiffers reports whether the plan asks for other security settings
// than the state holds.
func securityDiffers(ctx context.Context, state, plan model) (bool, diag.Diagnostics) {
	if !securityConfigured(state) && !securityConfigured(plan) {
		return false, nil
	}
	a, diags := toSecurity(ctx, state)
	b, d := toSecurity(ctx, plan)
	diags.Append(d...)
	return !reflect.DeepEqual(a, b), diags
}

// fromSecurity writes the API's security settings, appliance and WAF status
// into m. Settings the configuration leaves out stay null while the API
// reports them off or empty, so an unused feature never shows a change; a
// setting made outside Terraform shows as drift.
func fromSecurity(ctx context.Context, prev model, lb *client.LoadBalancer, m *model) diag.Diagnostics {
	var diags diag.Diagnostics
	sec := lb.Security
	if sec == nil {
		sec = &client.LoadBalancerSecurity{}
	}
	m.IPAllow = setOrNull(ctx, prev.IPAllow, sec.IPAllow, &diags)
	m.IPDeny = setOrNull(ctx, prev.IPDeny, sec.IPDeny, &diags)
	m.CIDRPresets = setOrNull(ctx, prev.CIDRPresets, sec.CIDRPresets, &diags)
	m.WAF = wafValue(ctx, prev.WAF, sec.WAF, &diags)
	m.RateLimits = rateLimitsValue(sec.RateLimits, &diags)
	m.Geo = geoValue(ctx, prev.Geo, sec.Geo, &diags)
	m.TrustedProxies = trustedValue(ctx, prev.TrustedProxies, sec.TrustedProxies, &diags)
	m.Appliance = types.ObjectNull(applianceAttrTypes)
	if lb.Appliance != nil {
		v, d := types.ObjectValue(applianceAttrTypes, map[string]attr.Value{
			"vcpu": types.Int64Value(lb.Appliance.VCPU), "memory_mb": types.Int64Value(lb.Appliance.MemoryMB), "waf_capable": types.BoolValue(lb.Appliance.WAFCapable),
		})
		diags.Append(d...)
		m.Appliance = v
	}
	state := wafOff
	var reported, down types.String = types.StringNull(), types.StringNull()
	if lb.WAFStatus != nil {
		state = lb.WAFStatus.State
		reported, down = resourcekit.Timestamp(lb.WAFStatus.ReportedAt), resourcekit.Timestamp(lb.WAFStatus.EngineDownSince)
	}
	v, d := types.ObjectValue(wafStatusAttrTypes, map[string]attr.Value{"state": types.StringValue(state), "reported_at": reported, "engine_down_since": down})
	diags.Append(d...)
	m.WAFStatus = v
	return diags
}

func wafValue(ctx context.Context, prev types.Object, w *client.LoadBalancerWAF, diags *diag.Diagnostics) types.Object {
	if w == nil || w.Mode == "" {
		w = &client.LoadBalancerWAF{Mode: wafOff}
	}
	if (prev.IsNull() || prev.IsUnknown()) && w.Mode == wafOff && len(w.DisabledRuleIDs) == 0 && len(w.Exclusions) == 0 {
		return types.ObjectNull(wafAttrTypes)
	}
	var p wafModel
	if !prev.IsNull() && !prev.IsUnknown() {
		diags.Append(prev.As(ctx, &p, basetypes.ObjectAsOptions{})...)
	}
	exclusions := make([]attr.Value, 0, len(w.Exclusions))
	for _, e := range w.Exclusions {
		ids, d := types.SetValueFrom(ctx, types.Int64Type, nonNilInts(e.RuleIDs))
		diags.Append(d...)
		v, d := types.ObjectValue(exclusionType.AttrTypes, map[string]attr.Value{"path_prefix": types.StringValue(e.PathPrefix), "rule_ids": ids})
		diags.Append(d...)
		exclusions = append(exclusions, v)
	}
	exList, d := types.ListValue(exclusionType, exclusions)
	diags.Append(d...)
	paranoia, body := w.Paranoia, w.BodyInspectLimitKB
	if paranoia == 0 {
		paranoia = defaultParanoia
	}
	if body == 0 {
		body = defaultBodyLimitKB
	}
	obj, d := types.ObjectValue(wafAttrTypes, map[string]attr.Value{
		"mode": types.StringValue(w.Mode), "paranoia": types.Int64Value(paranoia), "fail_closed": types.BoolValue(w.FailClosed),
		"body_inspect_limit_kb": types.Int64Value(body), "disabled_rule_ids": intSetOrNull(ctx, p.DisabledRuleIDs, w.DisabledRuleIDs, diags), "exclusion": exList,
	})
	diags.Append(d...)
	return obj
}

func rateLimitsValue(limits []client.LoadBalancerRateLimit, diags *diag.Diagnostics) types.List {
	vals := make([]attr.Value, 0, len(limits))
	for _, l := range limits {
		key, action := l.Key, l.Action
		if key == "" {
			key = "ip"
		}
		if action == "" {
			action = "429"
		}
		v, d := types.ObjectValue(rateLimitType.AttrTypes, map[string]attr.Value{
			"path_prefix": types.StringPointerValue(l.PathPrefix), "requests": types.Int64Value(l.Requests), "window_seconds": types.Int64Value(l.WindowSeconds),
			"key": types.StringValue(key), "action": types.StringValue(action),
		})
		diags.Append(d...)
		vals = append(vals, v)
	}
	list, d := types.ListValue(rateLimitType, vals)
	diags.Append(d...)
	return list
}

func geoValue(ctx context.Context, prev types.Object, g *client.LoadBalancerGeo, diags *diag.Diagnostics) types.Object {
	if g == nil {
		g = &client.LoadBalancerGeo{}
	}
	if (prev.IsNull() || prev.IsUnknown()) && len(g.BlockCountries) == 0 && len(g.AllowCountries) == 0 {
		return types.ObjectNull(geoAttrTypes)
	}
	var p geoModel
	if !prev.IsNull() && !prev.IsUnknown() {
		diags.Append(prev.As(ctx, &p, basetypes.ObjectAsOptions{})...)
	}
	obj, d := types.ObjectValue(geoAttrTypes, map[string]attr.Value{
		"block_countries": countrySetOrNull(ctx, p.BlockCountries, g.BlockCountries, diags),
		"allow_countries": countrySetOrNull(ctx, p.AllowCountries, g.AllowCountries, diags),
	})
	diags.Append(d...)
	return obj
}

func trustedValue(ctx context.Context, prev types.Object, tp *client.LoadBalancerTrustedProxies, diags *diag.Diagnostics) types.Object {
	if tp == nil {
		tp = &client.LoadBalancerTrustedProxies{}
	}
	preset := tp.Preset
	if preset == "" {
		preset = presetNone
	}
	if (prev.IsNull() || prev.IsUnknown()) && preset == presetNone && len(tp.CIDRs) == 0 && tp.Header == nil {
		return types.ObjectNull(trustedAttrTypes)
	}
	var p trustedModel
	if !prev.IsNull() && !prev.IsUnknown() {
		diags.Append(prev.As(ctx, &p, basetypes.ObjectAsOptions{})...)
	}
	header := types.StringPointerValue(tp.Header)
	// The preset's own header, filled in by the API, reads as "left out".
	if p.Header.IsNull() && tp.Header != nil && preset == presetCloudflare && *tp.Header == headerCloudflare {
		header = types.StringNull()
	}
	obj, d := types.ObjectValue(trustedAttrTypes, map[string]attr.Value{
		"preset": types.StringValue(preset), "cidrs": setOrNull(ctx, p.CIDRs, tp.CIDRs, diags), "header": header,
	})
	diags.Append(d...)
	return obj
}

// setOrNull is the reported set, or null when the configuration left it out
// and the API reports it empty.
func setOrNull(ctx context.Context, prev types.Set, reported []string, diags *diag.Diagnostics) types.Set {
	if len(reported) == 0 && (prev.IsNull() || prev.IsUnknown()) {
		return types.SetNull(types.StringType)
	}
	v, d := types.SetValueFrom(ctx, types.StringType, nonNil(reported))
	diags.Append(d...)
	return v
}

// countrySetOrNull keeps the configured spelling (lower or upper case) of
// country codes that mean what the API reports.
func countrySetOrNull(ctx context.Context, prev types.Set, reported []string, diags *diag.Diagnostics) types.Set {
	if !prev.IsNull() && !prev.IsUnknown() && slices.Equal(upper(sortedStrings(ctx, prev, diags)), upper(slices.Sorted(slices.Values(reported)))) {
		return prev
	}
	return setOrNull(ctx, prev, reported, diags)
}

func intSetOrNull(ctx context.Context, prev types.Set, reported []int64, diags *diag.Diagnostics) types.Set {
	if len(reported) == 0 && (prev.IsNull() || prev.IsUnknown()) {
		return types.SetNull(types.Int64Type)
	}
	v, d := types.SetValueFrom(ctx, types.Int64Type, nonNilInts(reported))
	diags.Append(d...)
	return v
}

func sortedStrings(ctx context.Context, set types.Set, diags *diag.Diagnostics) []string {
	out := []string{}
	if set.IsNull() || set.IsUnknown() {
		return out
	}
	diags.Append(set.ElementsAs(ctx, &out, false)...)
	slices.Sort(out)
	return out
}

func sortedInts(ctx context.Context, set types.Set, diags *diag.Diagnostics) []int64 {
	out := []int64{}
	if set.IsNull() || set.IsUnknown() {
		return out
	}
	diags.Append(set.ElementsAs(ctx, &out, false)...)
	slices.Sort(out)
	return out
}

func upper(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.ToUpper(s)
	}
	slices.Sort(out)
	return out
}

func nonNilInts(s []int64) []int64 {
	if s == nil {
		return []int64{}
	}
	return s
}

// checkSecurity runs the plan-time checks the backend would otherwise make
// after an order: security needs an https appliance, country rules need the
// WAF, and only one country list may be set.
func checkSecurity(ctx context.Context, m model, diags *diag.Diagnostics) {
	if !securityConfigured(m) {
		return
	}
	if !m.Protocol.IsUnknown() && m.Protocol.ValueString() != client.LoadBalancerHTTPS {
		diags.AddAttributeError(path.Root("protocol"), "Security settings need an https load balancer",
			"waf, rate_limit, ip_allow, ip_deny, geo, trusted_proxies and cidr_presets inspect HTTP requests, so they work only on an appliance load balancer with protocol = \"https\". Set protocol = \"https\" with a certificate_id, or remove the security settings.")
	}
	if !m.Kind.IsNull() && !m.Kind.IsUnknown() && m.Kind.ValueString() == client.LoadBalancerVPCNative {
		diags.AddAttributeError(path.Root("kind"), "Security settings need an appliance load balancer",
			"A vpc_native load balancer passes traffic through on the network's router and cannot inspect requests. Use kind = \"appliance\" in a standard zone.")
	}
	if m.Geo.IsNull() || m.Geo.IsUnknown() {
		return
	}
	var g geoModel
	diags.Append(m.Geo.As(ctx, &g, basetypes.ObjectAsOptions{})...)
	if !g.BlockCountries.IsNull() && !g.AllowCountries.IsNull() {
		diags.AddAttributeError(path.Root("geo"), "Set block_countries or allow_countries, not both",
			"block_countries refuses the listed countries; allow_countries refuses every other one. Choose one list.")
	}
	if g.BlockCountries.IsNull() && g.AllowCountries.IsNull() {
		diags.AddAttributeError(path.Root("geo"), "geo needs a country list", "Set block_countries or allow_countries, or remove the geo block.")
	}
	mode := ""
	if !m.WAF.IsNull() && !m.WAF.IsUnknown() {
		var w wafModel
		diags.Append(m.WAF.As(ctx, &w, basetypes.ObjectAsOptions{})...)
		if w.Mode.IsUnknown() {
			return
		}
		mode = w.Mode.ValueString()
	}
	if mode != "detect" && mode != "block" {
		diags.AddAttributeError(path.Root("geo"), "Country rules need the WAF",
			"Country rules are part of the WAF add-on. Add a waf block with mode = \"detect\" or \"block\", or remove the geo block.")
	}
}

var _ resource.ResourceWithModifyPlan = &Resource{}

// ModifyPlan refuses turning the WAF on for a load balancer whose appliance
// was not built for it: the API would refuse the change with
// LOAD_BALANCER_WAF_APPLIANCE_TOO_SMALL after the plan was approved.
func (r *Resource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var appliance, planWAF types.Object
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("appliance"), &appliance)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("waf"), &planWAF)...)
	if resp.Diagnostics.HasError() || appliance.IsNull() || appliance.IsUnknown() || planWAF.IsNull() || planWAF.IsUnknown() {
		return
	}
	capable, ok := appliance.Attributes()["waf_capable"].(types.Bool)
	if !ok || capable.ValueBool() {
		return
	}
	mode, ok := planWAF.Attributes()["mode"].(types.String)
	if !ok || mode.IsUnknown() || mode.ValueString() == wafOff {
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root("waf").AtName("mode"), "This load balancer cannot run the WAF",
		"The WAF needs a load balancer built for it, with at least 2 vCPUs, and this one was created without it (appliance.waf_capable is false). "+
			"Create a new load balancer with the waf block from the start: for example run `terraform apply -replace=<this load balancer's address>`, which recreates it (its public address changes), or create a second one and move traffic over. "+
			"Rate limits, IP lists, trusted proxies and cidr_presets work without the WAF.")
}

// securityPath maps a 422 field under security (such as
// security.rate_limits[0].window_seconds) to the attribute that holds it.
func securityPath(field string) (path.Path, bool) {
	rest, ok := strings.CutPrefix(field, "security")
	if !ok {
		return path.Path{}, false
	}
	rest = strings.TrimPrefix(rest, ".")
	if rest == "" {
		return path.Root("protocol"), true
	}
	segs := strings.Split(rest, ".")
	name, idx := splitIndex(segs[0])
	rename := map[string]string{"rate_limits": "rate_limit"}
	if n, ok := rename[name]; ok {
		name = n
	}
	switch name {
	case "ip_allow", "ip_deny", "cidr_presets":
		return path.Root(name), true
	case "rate_limit":
		p := path.Root(name)
		if idx < 0 {
			return p, true
		}
		p = p.AtListIndex(idx)
		if len(segs) > 1 {
			child, _ := splitIndex(segs[1])
			if _, ok := rateLimitType.AttrTypes[child]; ok {
				p = p.AtName(child)
			}
		}
		return p, true
	case "waf":
		return wafPath(segs[1:]), true
	case "geo", "trusted_proxies":
		p := path.Root(name)
		if len(segs) > 1 {
			child, _ := splitIndex(segs[1])
			if _, ok := geoAttrTypes[child]; ok && name == "geo" {
				p = p.AtName(child)
			}
			if _, ok := trustedAttrTypes[child]; ok && name == "trusted_proxies" {
				p = p.AtName(child)
			}
		}
		return p, true
	}
	return path.Root("protocol"), true
}

func wafPath(segs []string) path.Path {
	p := path.Root("waf")
	if len(segs) == 0 {
		return p
	}
	child, idx := splitIndex(segs[0])
	if child == "exclusions" {
		p = p.AtName("exclusion")
		if idx >= 0 {
			p = p.AtListIndex(idx)
			if len(segs) > 1 {
				if c, _ := splitIndex(segs[1]); c == "path_prefix" || c == "rule_ids" {
					p = p.AtName(c)
				}
			}
		}
		return p
	}
	if _, ok := wafAttrTypes[child]; ok {
		return p.AtName(child)
	}
	return p
}

// splitIndex splits "rate_limits[2]" into "rate_limits" and 2; -1 without
// an index.
func splitIndex(seg string) (string, int) {
	name, rest, ok := strings.Cut(seg, "[")
	if !ok {
		return seg, -1
	}
	i, err := strconv.Atoi(strings.TrimSuffix(rest, "]"))
	if err != nil || i < 0 {
		return name, -1
	}
	return name, i
}

// securityHints explain the security refusals a user can act on.
var securityHints = map[string]string{
	"LOAD_BALANCER_SECURITY_NOT_ENABLED":   "Load balancer security is not enabled for your organization yet. Contact Pantech support to request access.",
	"LOAD_BALANCER_SECURITY_NOT_SUPPORTED": "Security settings need an appliance load balancer with protocol = \"https\".",
	"LOAD_BALANCER_WAF_APPLIANCE_TOO_SMALL": "The WAF needs a load balancer built for it, with at least 2 vCPUs. Create a new load balancer with the waf block from the start " +
		"(terraform apply -replace=<address>), or turn the WAF off.",
	"LOAD_BALANCER_NOT_READY":            "The load balancer is still being created. Apply again once it is active.",
	"SECURITY_DATA_UNAVAILABLE":          "The managed address lists or country data are briefly unavailable. Apply again in a minute.",
	"ACCOUNT_SUSPENDED":                  "The organization is suspended or past due; turning the WAF on starts a charge, so it is refused until the account is paid.",
	client.CodeLoadBalancerNotChangeable: "The load balancer is being deleted or has failed, so it cannot be changed. Replace it with `terraform apply -replace`.",
}

// ipListValidator allows at most max IPv4 addresses or ranges.
type ipListValidator struct {
	max  int
	what string
}

func (v ipListValidator) Description(context.Context) string {
	return fmt.Sprintf("must be at most %d IPv4 addresses or ranges", v.max)
}

func (v ipListValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v ipListValidator) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	elems := req.ConfigValue.Elements()
	if len(elems) > v.max {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many addresses", fmt.Sprintf("%s takes at most %d addresses or ranges, got %d.", v.what, v.max, len(elems)))
	}
	for _, e := range elems {
		s, ok := e.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		if problem := ipv4Problem(s.ValueString()); problem != "" {
			resp.Diagnostics.AddAttributeError(req.Path.AtSetValue(s), "Invalid address", problem)
		}
	}
}

// ipv4Problem explains why s is not an IPv4 address or a range with its
// host bits clear, or returns "".
func ipv4Problem(s string) string {
	if a, err := netip.ParseAddr(s); err == nil {
		if a.Is4() {
			return ""
		}
		return fmt.Sprintf("%q is an IPv6 address; these lists take IPv4 only.", s)
	}
	p, err := netip.ParsePrefix(s)
	switch {
	case err != nil:
		return fmt.Sprintf("%q is not an IPv4 address or range, such as \"203.0.113.7\" or \"203.0.113.0/24\".", s)
	case !p.Addr().Is4():
		return fmt.Sprintf("%q is an IPv6 range; these lists take IPv4 only.", s)
	case p.Masked() != p:
		return fmt.Sprintf("%q has host bits set: did you mean %q?", s, p.Masked().String())
	}
	return ""
}

// ruleIDsValidator checks a set of rule ids.
type ruleIDsValidator struct{ max, min int }

func (v ruleIDsValidator) Description(context.Context) string {
	return fmt.Sprintf("must be %d to %d rule ids, each a positive number such as 942190", v.min, v.max)
}

func (v ruleIDsValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v ruleIDsValidator) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	elems := req.ConfigValue.Elements()
	if len(elems) > v.max || len(elems) < v.min {
		resp.Diagnostics.AddAttributeError(req.Path, "Wrong number of rule ids", fmt.Sprintf("Give %d to %d rule ids, got %d.", v.min, v.max, len(elems)))
	}
	for _, e := range elems {
		n, ok := e.(types.Int64)
		if ok && !n.IsUnknown() && !n.IsNull() && (n.ValueInt64() < 1 || n.ValueInt64() > 999999) {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid rule id", fmt.Sprintf("%d is not a rule id: they are positive numbers such as 942190, shown in the WAF events.", n.ValueInt64()))
		}
	}
}

// pathPrefixPattern is the API's path prefix rule.
var pathPrefixPattern = regexp.MustCompile(`^/[A-Za-z0-9\-._~/%:@!$&()*+,;=]*$`)

type pathPrefixValidator struct{}

func (pathPrefixValidator) Description(context.Context) string {
	return "must start with / and be at most 128 characters of letters, digits and -._~/%:@!$&()*+,;="
}

func (v pathPrefixValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (pathPrefixValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	if len(s) > maxPathPrefixLen || !pathPrefixPattern.MatchString(s) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid path prefix",
			fmt.Sprintf("%q is not a path prefix: start it with / and use at most %d characters of letters, digits and -._~/%%:@!$&()*+,;= (no spaces, quotes or query strings), such as \"/wp-admin/\".", s, maxPathPrefixLen))
	}
}

// countriesValidator checks ISO 3166-1 alpha-2 codes.
type countriesValidator struct{}

var countryPattern = regexp.MustCompile(`^[A-Za-z]{2}$`)

func (countriesValidator) Description(context.Context) string {
	return "must be at most 60 two-letter ISO 3166-1 country codes"
}

func (v countriesValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (countriesValidator) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	elems := req.ConfigValue.Elements()
	if len(elems) > maxCountries {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many countries", fmt.Sprintf("Give at most %d countries, got %d.", maxCountries, len(elems)))
	}
	for _, e := range elems {
		s, ok := e.(types.String)
		if ok && !s.IsNull() && !s.IsUnknown() && !countryPattern.MatchString(s.ValueString()) {
			resp.Diagnostics.AddAttributeError(req.Path.AtSetValue(s), "Invalid country code",
				fmt.Sprintf("%q is not a two-letter ISO 3166-1 country code, such as \"NG\" or \"GB\".", s.ValueString()))
		}
	}
}

// stringSetOneOf allows only the listed values.
type stringSetOneOf struct{ allowed []string }

func (v stringSetOneOf) Description(context.Context) string {
	return "each must be one of: " + strings.Join(v.allowed, ", ")
}

func (v stringSetOneOf) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v stringSetOneOf) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	for _, e := range req.ConfigValue.Elements() {
		s, ok := e.(types.String)
		if ok && !s.IsNull() && !s.IsUnknown() && !slices.Contains(v.allowed, s.ValueString()) {
			resp.Diagnostics.AddAttributeError(req.Path.AtSetValue(s), "Unknown preset",
				fmt.Sprintf("%q is not a preset. Use one of: %s.", s.ValueString(), strings.Join(v.allowed, ", ")))
		}
	}
}

// listMax allows at most max elements.
type listMax struct {
	max  int
	what string
}

func (v listMax) Description(context.Context) string {
	return fmt.Sprintf("at most %d %s", v.max, v.what)
}

func (v listMax) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v listMax) ValidateList(_ context.Context, req validator.ListRequest, resp *validator.ListResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if n := len(req.ConfigValue.Elements()); n > v.max {
		resp.Diagnostics.AddAttributeError(req.Path, "Too many blocks", fmt.Sprintf("Give at most %d %s, got %d.", v.max, v.what, n))
	}
}

// withSecurityHints adds the security hints to a hint map, for a create
// that carries security settings.
func withSecurityHints(hints map[string]string) map[string]string {
	out := make(map[string]string, len(hints)+len(securityHints))
	for k, v := range securityHints {
		out[k] = v
	}
	for k, v := range hints {
		out[k] = v
	}
	return out
}
