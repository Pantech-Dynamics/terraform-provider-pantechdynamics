// Package loadbalancer implements the pantechdynamics_load_balancer resource.
package loadbalancer

import (
	"context"
	"errors"
	"slices"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	idPrefix = "lb_"
	kind     = "load balancer"
)

// stateSyncing is reported to the shared done check while an active load
// balancer has not yet applied every change. It is never stored.
const stateSyncing = "syncing"

// lbAPI is the part of the API client this resource needs. It is defined here,
// by the consumer, so tests can fake it.
type lbAPI interface {
	CreateLoadBalancer(ctx context.Context, req client.CreateLoadBalancerRequest) (*client.OperationReference, error)
	GetLoadBalancer(ctx context.Context, id string) (*client.LoadBalancer, error)
	UpdateLoadBalancer(ctx context.Context, id string, req client.UpdateLoadBalancerRequest) (*client.OperationReference, error)
	DeleteLoadBalancer(ctx context.Context, id string) (*client.OperationReference, error)
	SetLoadBalancerSecurity(ctx context.Context, id string, sec client.LoadBalancerSecurity) (*client.OperationReference, error)
	GetOperation(ctx context.Context, id string) (*client.Operation, error)
	WaitForOperation(ctx context.Context, id string, done client.DoneCheck) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}

	_ resource.ResourceWithValidateConfig = &Resource{}
)

// Resource manages one load balancer.
type Resource struct {
	api lbAPI
}

// New is the factory the provider registers.
func New() resource.Resource {
	return &Resource{}
}

// Metadata sets the resource type name: pantechdynamics_load_balancer.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer"
}

// Schema describes the attributes.
func (r *Resource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	emptySet := types.SetValueMust(types.StringType, nil)
	resp.Schema = schema.Schema{
		Description: "Spreads one port across instances, as plain TCP or, on an appliance, as HTTPS with a Certificate Manager certificate. There are two kinds. A vpc_native load balancer (VPC zone, no extra fee) uses one port of a load_balancer public IP and targets instances in one subnet of its network; one public IP can carry several, one per public port, and the subnet's firewall must also allow private_port, with a pantechdynamics_firewall_rule. An appliance load balancer (standard zone) is a managed load balancer VM with its own public address, billed as that VM; it targets instances in its zone, whose security groups must allow private_port. The name, algorithm, targets and the https settings (certificate_id, tls_policy, redirect_http) change in place; changing the kind, zone, public IP, subnet, protocol, ports or cidr_list replaces the load balancer. " +
			"An https appliance load balancer can also protect your site: a web application firewall (waf), rate limits (rate_limit), IP allow and deny lists, country rules (geo), trusted proxies such as Cloudflare (trusted_proxies) and managed source ranges (cidr_presets), all changed in place. " +
			"The WAF needs a load balancer built for it, so add the waf block when you create the load balancer. Manage these settings either here or in the console, not both: Terraform puts back what its configuration says.",
		Blocks: securityBlocks(),
		Attributes: withAttributes(securityAttributes(), map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Identifier of the load balancer, starting with lb_.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				Description: "Name of the load balancer, 1 to 63 characters. Changes in place.",
				Required:    true,
				Validators:  []validator.String{resourcekit.NameLength("load balancer", maxNameLen)},
			},
			"kind": schema.StringAttribute{
				Description:   "\"vpc_native\" (a VPC zone: needs public_ip_id and subnet_id) or \"appliance\" (a standard zone: needs zone_id, and takes no public_ip_id or subnet_id). Left out, it is vpc_native when subnet_id is set and appliance when only zone_id is. Changing it replaces the load balancer.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), kindDefault{}, stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{resourcekit.OneOf(client.LoadBalancerVPCNative, client.LoadBalancerAppliance)},
			},
			"zone_id": schema.StringAttribute{
				Description:   "Zone of the load balancer, for example \"af-abj-1\". Required for an appliance. A vpc_native load balancer takes it from subnet_id, so leave it out there. Changing it replaces the load balancer.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
			},
			"public_ip_id": schema.StringAttribute{
				Description:   "vpc_native only, and required there: id of the public IP clients connect to. It must be active and have purpose load_balancer. Changing it replaces the load balancer.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{resourcekit.IDPrefix("public IP", "pip_")},
			},
			"subnet_id": schema.StringAttribute{
				Description:   "vpc_native only, and required there: id of a subnet in the public IP's network. Every target must be in it. Changing it replaces the load balancer.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{resourcekit.IDPrefix("subnet", "snet_")},
			},
			"algorithm": schema.StringAttribute{
				Description: "How connections are spread: \"roundrobin\" (the default) takes turns, \"leastconn\" picks the target with the fewest connections, \"source\" keeps a client on one target. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("roundrobin"),
				Validators:  []validator.String{resourcekit.OneOf("roundrobin", "leastconn", "source")},
			},
			"public_port": schema.Int64Attribute{
				Description:   "TCP port clients connect to, 1 to 65535. Only one load balancer per public IP may use a port. Changing it replaces the load balancer.",
				Required:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{resourcekit.IntBetween(1, 65535)},
			},
			"private_port": schema.Int64Attribute{
				Description:   "Port on each target, 1 to 65535. Defaults to public_port, or to 80 for https. Changing it replaces the load balancer.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{privatePortDefault{}, int64planmodifier.RequiresReplace()},
				Validators:    []validator.Int64{resourcekit.IntBetween(1, 65535)},
			},
			"cidr_list": schema.SetAttribute{
				Description:   "Source addresses allowed to connect, as at most 20 IPv4 CIDRs. Empty (the default) allows any source. Changing it replaces the load balancer.",
				ElementType:   types.StringType,
				Optional:      true,
				Computed:      true,
				Default:       setdefault.StaticValue(emptySet),
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
				Validators:    []validator.Set{cidrListValidator{}},
			},
			"instance_ids": schema.SetAttribute{
				Description: "Ids of the instances to spread traffic across, at most 50: for vpc_native each in subnet_id, for an appliance each in zone_id. Empty (the default) means no targets yet. Changes in place: the set is the whole list of targets. An instance cannot be deleted while it is a target.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				Default:     setdefault.StaticValue(emptySet),
				Validators:  []validator.Set{instanceIDsValidator{}},
			},
			"public_ip_address": schema.StringAttribute{
				Description:   "The public IPv4 address clients connect to.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"network_id": schema.StringAttribute{
				Description:   "Id of the VPC network the load balancer is in. Null for an appliance.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"protocol": schema.StringAttribute{
				Description:   "The listener protocol: \"tcp\" (the default) passes traffic through unchanged; \"https\" (appliance only) ends TLS on the load balancer with certificate_id and speaks plain HTTP to the targets, adding X-Forwarded-For, X-Forwarded-Proto and X-Forwarded-Port. Changing it replaces the load balancer.",
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString(client.LoadBalancerTCP),
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{resourcekit.OneOf(client.LoadBalancerTCP, client.LoadBalancerHTTPS)},
			},
			"certificate_id": schema.StringAttribute{
				Description: "https only, and required there: the pantechdynamics_certificate (or pantechdynamics_certificate_import) the listener serves; it must be issued. Renewals reach the load balancer by themselves. While it is used, the certificate cannot be deleted. Changes in place.",
				Optional:    true,
				Validators:  []validator.String{resourcekit.IDPrefix("certificate", "cert_")},
			},
			"tls_policy": schema.StringAttribute{
				Description:   "https only: \"modern\" (the default: TLS 1.2 and 1.3 with forward-secret AEAD ciphers only) or \"tls13\" (TLS 1.3 only). Null for tcp. Changes in place.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{tlsPolicyDefault{}},
				Validators:    []validator.String{resourcekit.OneOf("modern", "tls13")},
			},
			"redirect_http": schema.BoolAttribute{
				Description: "https only: also answer port 80 on the same address, redirecting every request to HTTPS with a 301 (cidr_list applies to it too). Defaults to false; public_port cannot then be 80. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"certificate_fingerprint_sha256": schema.StringAttribute{
				Description: "SHA-256 of the certificate the load balancer serves now (lower-case hex), null until it serves one. It equals the certificate's fingerprint_sha256 once a renewal has reached the load balancer.",
				Computed:    true,
			},
			"observed_state": schema.StringAttribute{
				Description: "State of the load balancer as the platform sees it, for example \"active\".",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description:   "When the load balancer was created, in RFC 3339 UTC, to the second.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"updated_at": schema.StringAttribute{
				Description: "When the load balancer was last changed, in RFC 3339 UTC, to the second.",
				Computed:    true,
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		}),
	}
}

// withAttributes merges attribute maps into the first one.
func withAttributes(into, more map[string]schema.Attribute) map[string]schema.Attribute {
	for k, v := range more {
		into[k] = v
	}
	return into
}

// ValidateConfig checks, at plan time, that the attributes fit the kind.
func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var kind, zone, publicIP, subnet types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("kind"), &kind)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("zone_id"), &zone)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("public_ip_id"), &publicIP)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("subnet_id"), &subnet)...)
	if resp.Diagnostics.HasError() {
		return
	}
	checkPlacement(kind, zone, publicIP, subnet, &resp.Diagnostics)
	var m model
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if !resp.Diagnostics.HasError() {
		checkListener(m, &resp.Diagnostics)
		checkSecurity(ctx, m, &resp.Diagnostics)
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(lbAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create adds the load balancer, saves its id straight away, then waits until
// it is active with every target in place.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := resourcekit.WithTimeout(ctx, plan.Timeouts.Create, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	body, diags := toCreateRequest(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ref, err := r.api.CreateLoadBalancer(ctx, body)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating load balancer", err, attributeFor, withSecurityHints(createHints))
		return
	}
	id := ref.ResourceID
	resp.Diagnostics.Append(resp.State.Set(ctx, pendingModel(plan, id))...)

	if err := r.wait(ctx, ref.OperationID, id, body.InstanceIDs); err != nil {
		resourcekit.AddWaitError(&resp.Diagnostics, "Error creating load balancer", kind, id, err)
		return
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
}

// Read refreshes state. A load balancer deleted outside Terraform is removed
// from state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	lb, err := r.api.GetLoadBalancer(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) || (err == nil && lb.ObservedState == resourcekit.StateDeleted) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading load balancer", err, nil)
		return
	}
	m, diags := fromAPIResponse(ctx, state, lb)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update renames the load balancer, changes its algorithm or replaces its
// targets with one PATCH, then waits until the change is applied. A plan that
// only changes the timeouts block sends nothing.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := resourcekit.WithTimeout(ctx, plan.Timeouts.Update, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	body, changed, diags := toUpdateRequest(ctx, state, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	securityChanged, diags := securityDiffers(ctx, state, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !changed && !securityChanged {
		state.Timeouts = plan.Timeouts
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		return
	}
	if changed && !r.patch(ctx, id, body, state, plan, resp) {
		return
	}
	if securityChanged && !r.putSecurity(ctx, id, state, plan, resp) {
		return
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...) // the next refresh catches up
	}
}

// putSecurity replaces the security settings and waits until they are
// applied. It reports false, with diagnostics and state set, on failure.
func (r *Resource) putSecurity(ctx context.Context, id string, state, plan model, resp *resource.UpdateResponse) bool {
	sec, diags := toSecurity(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return false
	}
	ref, err := r.api.SetLoadBalancerSecurity(ctx, id, sec)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating load balancer security", err, attributeFor, securityHints)
		r.refreshOrKeep(ctx, state, id, &resp.State, &resp.Diagnostics)
		return false
	}
	if ref.OperationID == "" { // the settings were already in place
		return true
	}
	wanted, d := stringsOf(ctx, plan.InstanceIDs)
	resp.Diagnostics.Append(d...)
	if err := r.wait(ctx, ref.OperationID, id, wanted); err != nil {
		resourcekit.AddWaitError(&resp.Diagnostics, "Error updating load balancer security", kind, id, err)
		r.refreshOrKeep(ctx, state, id, &resp.State, &resp.Diagnostics)
		return false
	}
	return true
}

// patch sends the PATCH and waits for it. It reports false, with
// diagnostics and state set, on failure.
func (r *Resource) patch(ctx context.Context, id string, body client.UpdateLoadBalancerRequest, state, plan model, resp *resource.UpdateResponse) bool {
	ref, err := r.api.UpdateLoadBalancer(ctx, id, body)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating load balancer", err, attributeFor, updateHints)
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...) // nothing changed
		return false
	}
	if ref.OperationID != "" { // empty means the backend had nothing to change
		wanted, d := stringsOf(ctx, plan.InstanceIDs)
		resp.Diagnostics.Append(d...)
		if err := r.wait(ctx, ref.OperationID, id, wanted); err != nil {
			resourcekit.AddWaitError(&resp.Diagnostics, "Error updating load balancer", kind, id, err)
			r.refreshOrKeep(ctx, state, id, &resp.State, &resp.Diagnostics)
			return false
		}
	}
	return true
}

// Delete removes the load balancer and waits until it is gone. One that is
// already gone counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := resourcekit.WithTimeout(ctx, state.Timeouts.Delete, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	id := state.ID.ValueString()
	ref, err := r.api.DeleteLoadBalancer(ctx, id)
	if errors.Is(err, client.ErrNotFound) {
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error deleting load balancer", err, nil)
		return
	}
	if err := r.api.WaitForOperation(ctx, ref.OperationID, resourcekit.IsGone(r.rawStatus(id))); err != nil {
		resourcekit.AddWaitError(&resp.Diagnostics, "Error deleting load balancer", kind, id, err)
	}
}

// ImportState adopts an existing load balancer by id.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, kind, idPrefix, req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// wait follows a create or update until the load balancer is active, in sync
// and serving exactly the wanted targets, or the operation ends.
func (r *Resource) wait(ctx context.Context, opID, id string, wanted []string) error {
	done := resourcekit.IsActive(r.settledStatus(id, wanted), r.api.GetOperation, kind, id, opID)
	return r.api.WaitForOperation(ctx, opID, done)
}

// refresh reads the load balancer and stores it, keeping what only Terraform
// knows from prev.
func (r *Resource) refresh(ctx context.Context, prev model, id string, st *tfsdk.State, diags *diag.Diagnostics) {
	lb, err := r.api.GetLoadBalancer(ctx, id)
	if err != nil {
		resourcekit.AddAPIError(diags, "Error reading load balancer after the change", err, nil)
		return
	}
	m, d := fromAPIResponse(ctx, prev, lb)
	diags.Append(d...)
	diags.Append(st.Set(ctx, m)...)
}

// refreshOrKeep stores what the platform reports after a failed change, or the
// previous state when it cannot be read, so state never holds planned values
// that were not applied.
func (r *Resource) refreshOrKeep(ctx context.Context, prev model, id string, st *tfsdk.State, diags *diag.Diagnostics) {
	lb, err := r.api.GetLoadBalancer(ctx, id)
	if err != nil {
		diags.Append(st.Set(ctx, prev)...)
		return
	}
	m, d := fromAPIResponse(ctx, prev, lb)
	diags.Append(d...)
	diags.Append(st.Set(ctx, m)...)
}

// settledStatus reports "active" only once the load balancer is active, in sync
// and its targets are exactly wanted, so the shared done check waits for all
// three. A failed load balancer is reported as failed.
func (r *Resource) settledStatus(id string, wanted []string) resourcekit.StatusGetter {
	want := slices.Clone(wanted)
	slices.Sort(want)
	return func(ctx context.Context) (resourcekit.Status, error) {
		lb, err := r.api.GetLoadBalancer(ctx, id)
		if err != nil {
			return resourcekit.Status{}, err
		}
		st := resourcekit.Status{Observed: lb.ObservedState, Desired: lb.DesiredState}
		if st.Observed == resourcekit.StateActive && (!lb.InSync || !slices.Equal(targetIDs(lb), nonNil(want)) || removing(lb)) {
			st.Observed = stateSyncing
		}
		return st, nil
	}
}

// rawStatus reads the load balancer's state for the delete check.
func (r *Resource) rawStatus(id string) resourcekit.StatusGetter {
	return func(ctx context.Context) (resourcekit.Status, error) {
		lb, err := r.api.GetLoadBalancer(ctx, id)
		if err != nil {
			return resourcekit.Status{}, err
		}
		return resourcekit.Status{Observed: lb.ObservedState, Desired: lb.DesiredState}, nil
	}
}

// removing reports whether a target is still being taken out.
func removing(lb *client.LoadBalancer) bool {
	for _, m := range lb.Members {
		if m.DesiredState == memberRemoved {
			return true
		}
	}
	return false
}

// createHints explain the create refusals a user can act on.
var createHints = map[string]string{
	client.CodePublicIPNotForLoadBalancer: "Use an active pantechdynamics_public_ip with purpose = \"load_balancer\" in the subnet's network.",
	client.CodePortInUse:                  "Another load balancer on this public IP already uses public_port. Choose another port, or delete that load balancer first.",
	client.CodeInsufficientCredit:         "An appliance load balancer runs on a VM billed to your account. Add credit or a card, then apply again.",
	client.CodeCertificatesUnavailable:    "HTTPS listeners need certificates, which are not available on this platform yet.",
}

// updateHints explain the update refusals a user can act on.
var updateHints = map[string]string{
	client.CodeLoadBalancerNotChangeable: "The load balancer is being deleted or has failed, so it cannot be changed. Replace it with `terraform apply -replace`.",
	client.CodeCertificatesUnavailable:   "HTTPS listeners need certificates, which are not available on this platform yet.",
}

// attributeFor maps a 422 field to a schema attribute.
func attributeFor(field string) (path.Path, bool) {
	if p, ok := securityPath(field); ok {
		return p, true
	}
	if name, idx := splitIndex(field); idx >= 0 && (name == "cidr_list" || name == "instance_ids") {
		field = name // a set has no index path: point at the whole attribute
	}
	switch field {
	case "name", "kind", "zone_id", "public_ip_id", "subnet_id", "algorithm", "public_port", "private_port", "cidr_list", "instance_ids",
		"protocol", "certificate_id", "tls_policy", "redirect_http":
		return path.Root(field), true
	}
	return path.Path{}, false
}
