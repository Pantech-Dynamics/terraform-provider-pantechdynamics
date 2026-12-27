package loadbalancer

import (
	"context"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// memberRemoved is the desired state of a target that is being taken out.
const memberRemoved = "deleted"

// model maps the resource's attributes to Go.
type model struct {
	ID              types.String   `tfsdk:"id"`
	Name            types.String   `tfsdk:"name"`
	Kind            types.String   `tfsdk:"kind"`
	ZoneID          types.String   `tfsdk:"zone_id"`
	PublicIPID      types.String   `tfsdk:"public_ip_id"`
	SubnetID        types.String   `tfsdk:"subnet_id"`
	Algorithm       types.String   `tfsdk:"algorithm"`
	PublicPort      types.Int64    `tfsdk:"public_port"`
	PrivatePort     types.Int64    `tfsdk:"private_port"`
	CIDRList        types.Set      `tfsdk:"cidr_list"`
	InstanceIDs     types.Set      `tfsdk:"instance_ids"`
	PublicIPAddress types.String   `tfsdk:"public_ip_address"`
	NetworkID       types.String   `tfsdk:"network_id"`
	Protocol        types.String   `tfsdk:"protocol"`
	CertificateID   types.String   `tfsdk:"certificate_id"`
	TLSPolicy       types.String   `tfsdk:"tls_policy"`
	RedirectHTTP    types.Bool     `tfsdk:"redirect_http"`
	ServedCertFP    types.String   `tfsdk:"certificate_fingerprint_sha256"`
	WAF             types.Object   `tfsdk:"waf"`
	RateLimits      types.List     `tfsdk:"rate_limit"`
	IPAllow         types.Set      `tfsdk:"ip_allow"`
	IPDeny          types.Set      `tfsdk:"ip_deny"`
	Geo             types.Object   `tfsdk:"geo"`
	TrustedProxies  types.Object   `tfsdk:"trusted_proxies"`
	CIDRPresets     types.Set      `tfsdk:"cidr_presets"`
	Appliance       types.Object   `tfsdk:"appliance"`
	WAFStatus       types.Object   `tfsdk:"waf_status"`
	ObservedState   types.String   `tfsdk:"observed_state"`
	CreatedAt       types.String   `tfsdk:"created_at"`
	UpdatedAt       types.String   `tfsdk:"updated_at"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

// toCreateRequest builds the create body. Empty lists are omitted, which the
// backend reads as "any source" and "no targets yet". Unset kind, zone, public
// IP and subnet are omitted too: an appliance has no public IP or subnet to
// send, and a vpc_native load balancer takes its zone from the subnet.
func toCreateRequest(ctx context.Context, plan model) (client.CreateLoadBalancerRequest, diag.Diagnostics) {
	cidrs, diags := stringsOf(ctx, plan.CIDRList)
	ids, d := stringsOf(ctx, plan.InstanceIDs)
	diags.Append(d...)
	var security *client.LoadBalancerSecurity
	if securityConfigured(plan) {
		sec, d := toSecurity(ctx, plan)
		diags.Append(d...)
		security = &sec
	}
	return client.CreateLoadBalancerRequest{
		Security:      security,
		Name:          plan.Name.ValueString(),
		Kind:          knownString(plan.Kind),
		ZoneID:        knownString(plan.ZoneID),
		PublicIPID:    knownString(plan.PublicIPID),
		SubnetID:      knownString(plan.SubnetID),
		Algorithm:     plan.Algorithm.ValueString(),
		PublicPort:    plan.PublicPort.ValueInt64(),
		PrivatePort:   resourcekit.IntPtr(plan.PrivatePort),
		CIDRList:      cidrs,
		InstanceIDs:   ids,
		Protocol:      httpsOnly(plan, plan.Protocol.ValueString()),
		CertificateID: httpsOnly(plan, plan.CertificateID.ValueString()),
		TLSPolicy:     httpsOnly(plan, plan.TLSPolicy.ValueString()),
		RedirectHTTP:  redirectFor(plan),
	}, diags
}

// isHTTPS reports whether the planned listener is https.
func isHTTPS(m model) bool { return m.Protocol.ValueString() == client.LoadBalancerHTTPS }

// httpsOnly sends an https listener's setting, and nothing for tcp, where
// the backend refuses them (LOAD_BALANCER_TLS_FIELDS_NOT_ALLOWED).
func httpsOnly(m model, v string) string {
	if !isHTTPS(m) {
		return ""
	}
	return v
}

func redirectFor(m model) *bool {
	if !isHTTPS(m) || m.RedirectHTTP.IsNull() || m.RedirectHTTP.IsUnknown() {
		return nil
	}
	v := m.RedirectHTTP.ValueBool()
	return &v
}

// toUpdateRequest sends only what changed between state and plan. changed is
// false when nothing the API stores differs, for example when only the timeouts
// block changed.
func toUpdateRequest(ctx context.Context, state, plan model) (req client.UpdateLoadBalancerRequest, changed bool, diags diag.Diagnostics) {
	if !plan.Name.Equal(state.Name) {
		name := plan.Name.ValueString()
		req.Name, changed = &name, true
	}
	if !plan.Algorithm.Equal(state.Algorithm) {
		algorithm := plan.Algorithm.ValueString()
		req.Algorithm, changed = &algorithm, true
	}
	if !plan.InstanceIDs.Equal(state.InstanceIDs) {
		ids, d := stringsOf(ctx, plan.InstanceIDs)
		diags.Append(d...)
		if ids == nil {
			ids = []string{} // the whole new set is empty: remove every target
		}
		req.InstanceIDs, changed = &ids, true
	}
	if isHTTPS(plan) {
		if !plan.CertificateID.Equal(state.CertificateID) {
			req.CertificateID, changed = plan.CertificateID.ValueStringPointer(), true
		}
		if !plan.TLSPolicy.Equal(state.TLSPolicy) && !plan.TLSPolicy.IsUnknown() {
			req.TLSPolicy, changed = plan.TLSPolicy.ValueStringPointer(), true
		}
		if !plan.RedirectHTTP.Equal(state.RedirectHTTP) {
			req.RedirectHTTP, changed = redirectFor(plan), true
		}
	}
	return req, changed, diags
}

// fromAPIResponse builds the state from the API object. prev supplies the
// timeouts block, which only exists in Terraform. Targets being removed are left
// out of instance_ids, because they are on their way out.
func fromAPIResponse(ctx context.Context, prev model, lb *client.LoadBalancer) (model, diag.Diagnostics) {
	cidrs, diags := types.SetValueFrom(ctx, types.StringType, nonNil(lb.CIDRList))
	ids, d := types.SetValueFrom(ctx, types.StringType, targetIDs(lb))
	diags.Append(d...)
	m := model{
		ID:              types.StringValue(lb.ID),
		Name:            types.StringValue(lb.Name),
		Kind:            types.StringValue(kindOf(lb)),
		ZoneID:          types.StringValue(lb.ZoneID),
		PublicIPID:      types.StringValue(lb.PublicIPID),
		SubnetID:        types.StringValue(lb.SubnetID),
		Algorithm:       types.StringValue(lb.Algorithm),
		PublicPort:      types.Int64Value(lb.PublicPort),
		PrivatePort:     types.Int64Value(lb.PrivatePort),
		CIDRList:        cidrs,
		InstanceIDs:     ids,
		PublicIPAddress: resourcekit.OptionalString(lb.PublicIPAddress),
		NetworkID:       resourcekit.OptionalString(lb.NetworkID),
		Protocol:        types.StringValue(protocolOf(lb)),
		CertificateID:   types.StringPointerValue(lb.CertificateID),
		TLSPolicy:       types.StringPointerValue(lb.TLSPolicy),
		RedirectHTTP:    types.BoolValue(lb.RedirectHTTP),
		ServedCertFP:    types.StringPointerValue(lb.CertificateFingerprintSHA256),
		ObservedState:   types.StringValue(lb.ObservedState),
		CreatedAt:       resourcekit.Timestamp(lb.CreatedAt),
		UpdatedAt:       resourcekit.Timestamp(lb.UpdatedAt),
		Timeouts:        prev.Timeouts,
	}
	diags.Append(fromSecurity(ctx, prev, lb, &m)...)
	return m, diags
}

// pendingModel is the state saved the moment the backend accepts a create. It
// holds the id and no unknown values, which state may not contain.
func pendingModel(plan model, id string) model {
	m := plan
	m.ID = types.StringValue(id)
	m.PublicIPAddress = types.StringNull()
	m.NetworkID = types.StringNull()
	m.ServedCertFP = types.StringNull()
	m.Appliance = types.ObjectNull(applianceAttrTypes)
	m.WAFStatus = types.ObjectNull(wafStatusAttrTypes)
	if m.TLSPolicy.IsUnknown() {
		m.TLSPolicy = types.StringNull()
	}
	m.ObservedState = types.StringNull()
	m.CreatedAt = types.StringNull()
	m.UpdatedAt = types.StringNull()
	if m.PrivatePort.IsUnknown() {
		m.PrivatePort = types.Int64Null()
	}
	for _, v := range []*types.String{&m.Kind, &m.ZoneID, &m.PublicIPID, &m.SubnetID} {
		if v.IsUnknown() {
			*v = types.StringNull()
		}
	}
	return m
}

// protocolOf is the listener protocol; a load balancer made before https
// existed may report none, and is tcp.
func protocolOf(lb *client.LoadBalancer) string {
	if lb.Protocol == "" {
		return client.LoadBalancerTCP
	}
	return lb.Protocol
}

// kindOf is the load balancer's kind. One made before kinds existed reports
// none and is vpc_native.
func kindOf(lb *client.LoadBalancer) string {
	if lb.Kind == "" {
		return client.LoadBalancerVPCNative
	}
	return lb.Kind
}

// knownString is the value of a set string, and "" for a null or unknown one,
// which the create body then omits.
func knownString(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return v.ValueString()
}

// targetIDs lists the instances that are, or are becoming, targets, sorted.
func targetIDs(lb *client.LoadBalancer) []string {
	ids := []string{}
	for _, m := range lb.Members {
		if m.DesiredState != memberRemoved {
			ids = append(ids, m.InstanceID)
		}
	}
	slices.Sort(ids)
	return ids
}

// stringsOf reads a set of strings. A null or unknown set gives nil.
func stringsOf(ctx context.Context, set types.Set) ([]string, diag.Diagnostics) {
	if set.IsNull() || set.IsUnknown() {
		return nil, nil
	}
	var out []string
	diags := set.ElementsAs(ctx, &out, false)
	if len(out) == 0 {
		return nil, diags
	}
	return out, diags
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
