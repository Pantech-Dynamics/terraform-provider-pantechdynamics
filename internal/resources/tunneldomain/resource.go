// Package tunneldomain implements the pantechdynamics_tunnel_domain
// resource: your own host name served by a tunnel.
package tunneldomain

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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// domainAPI is the part of the API client this resource needs.
type domainAPI interface {
	AddTunnelDomain(ctx context.Context, tunnelID string, req client.AddTunnelDomainRequest) (*client.TunnelDomain, error)
	ListTunnelDomains(ctx context.Context, tunnelID string) ([]client.TunnelDomain, error)
	SetTunnelDomainCertificate(ctx context.Context, tunnelID, domainID string, certificateID *string) (*client.TunnelDomain, error)
	RemoveTunnelDomain(ctx context.Context, tunnelID, domainID string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one custom domain of a tunnel.
type Resource struct {
	api domainAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID                     types.String `tfsdk:"id"`
	TunnelID               types.String `tfsdk:"tunnel_id"`
	Hostname               types.String `tfsdk:"hostname"`
	CertificateID          types.String `tfsdk:"certificate_id"`
	Records                types.List   `tfsdk:"records"`
	Status                 types.String `tfsdk:"status"`
	Serving                types.Bool   `tfsdk:"serving"`
	VerifiedAt             types.String `tfsdk:"verified_at"`
	VerificationDeadlineAt types.String `tfsdk:"verification_deadline_at"`
	CreatedAt              types.String `tfsdk:"created_at"`
}

var recordAttrTypes = map[string]attr.Type{
	"type": types.StringType, "name": types.StringType, "value": types.StringType, "found": types.BoolType,
}

// Metadata sets the type name: pantechdynamics_tunnel_domain.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tunnel_domain"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Serves a tunnel at your own host name, such as app.example.com, as well as at its own address. " +
			"After creating it, publish the two DNS records in records (a CNAME to the tunnel edge, which must be DNS only, not proxied by a CDN, and a TXT record that proves the name is yours): with pantechdynamics_dns_record if the zone is on Pantech DNS, as in the example, or at your DNS host. " +
			"Pantech checks for them every 5 minutes for up to 72 hours (verification_deadline_at). The name is served once both are found and certificate_id names an issued certificate covering it (from pantechdynamics_certificate). " +
			"At most 5 per tunnel. Import by <tunnel_id>/<domain_id>.",
		Attributes: map[string]schema.Attribute{
			"id":        schema.StringAttribute{Description: "Identifier of the custom domain, starting with tud_.", Computed: true, PlanModifiers: keep},
			"tunnel_id": schema.StringAttribute{Description: "The tunnel (tun_...) to serve at this name. Changing it replaces the domain.", Required: true, PlanModifiers: replace, Validators: []validator.String{resourcekit.IDPrefix("tunnel", "tun_")}},
			"hostname": schema.StringAttribute{
				Description: "Your host name, with at least three labels (app.example.com, not example.com), and not under a Pantech domain. A name can be on one tunnel only. Changing it replaces the domain.",
				Required:    true, PlanModifiers: replace,
				Validators: []validator.String{resourcekit.DomainName("host name"), threeLabels{}},
			},
			"certificate_id": schema.StringAttribute{
				Description: "An issued certificate (cert_...) covering hostname, from pantechdynamics_certificate. Until one is set the name is not served. Changed in place; removing it stops serving the name.",
				Optional:    true,
				Validators:  []validator.String{resourcekit.IDPrefix("certificate", "cert_")},
			},
			"records": schema.ListNestedAttribute{
				Description: "The DNS records to publish, each with found reporting whether Pantech's last check saw it.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"type":  schema.StringAttribute{Computed: true, Description: "\"CNAME\" or \"TXT\"."},
					"name":  schema.StringAttribute{Computed: true, Description: "The record's name."},
					"value": schema.StringAttribute{Computed: true, Description: "The record's value."},
					"found": schema.BoolAttribute{Computed: true, Description: "Whether the last check found it."},
				}},
			},
			"status":                   schema.StringAttribute{Description: "\"pending_verification\", \"verified\" or \"failed\" (the records were not found within 72 hours, or the host name is verified on another tunnel: destroy and create it again).", Computed: true},
			"serving":                  schema.BoolAttribute{Description: "True once the name is verified and has a certificate: the edges serve it.", Computed: true},
			"verified_at":              schema.StringAttribute{Description: "When both records were found, or null.", Computed: true},
			"verification_deadline_at": schema.StringAttribute{Description: "Until when Pantech keeps checking for the records, or null once verified.", Computed: true},
			"created_at":               schema.StringAttribute{Description: "When the domain was added, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep},
		},
	}
}

// Configure receives the API client from the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(domainAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create adds the domain.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := client.AddTunnelDomainRequest{Hostname: strings.ToLower(plan.Hostname.ValueString())}
	if !plan.CertificateID.IsNull() && !plan.CertificateID.IsUnknown() {
		body.CertificateID = plan.CertificateID.ValueString()
	}
	d, err := r.api.AddTunnelDomain(ctx, plan.TunnelID.ValueString(), body)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error adding tunnel domain", err, attributeFor, hints)
		return
	}
	m, diags := fromAPIResponse(plan, d)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Read refreshes state from the tunnel's domain list (there is no single
// read). A domain or tunnel gone outside Terraform is removed from state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, err := r.find(ctx, state.TunnelID.ValueString(), state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading tunnel domain", err, hints)
		return
	}
	m, diags := fromAPIResponse(state, d)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update attaches, replaces or detaches the certificate.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var cert *string
	if !plan.CertificateID.IsNull() {
		v := plan.CertificateID.ValueString()
		cert = &v
	}
	d, err := r.api.SetTunnelDomainCertificate(ctx, state.TunnelID.ValueString(), state.ID.ValueString(), cert)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating tunnel domain", err, attributeFor, hints)
		return
	}
	m, diags := fromAPIResponse(plan, d)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete removes the domain from the tunnel. Remove the DNS records too.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.RemoveTunnelDomain(ctx, state.TunnelID.ValueString(), state.ID.ValueString())
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error removing tunnel domain", err, hints)
	}
}

// ImportState adopts a domain by <tunnel_id>/<domain_id>.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	tunnelID, domainID, ok := strings.Cut(req.ID, "/")
	if !ok || !strings.HasPrefix(tunnelID, "tun_") || !strings.HasPrefix(domainID, "tud_") {
		resp.Diagnostics.AddError("Invalid import id", fmt.Sprintf("Expected \"<tunnel_id>/<domain_id>\", such as \"tun_1/tud_1\", got %q.", req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("tunnel_id"), tunnelID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), domainID)...)
}

func (r *Resource) find(ctx context.Context, tunnelID, id string) (*client.TunnelDomain, error) {
	ds, err := r.api.ListTunnelDomains(ctx, tunnelID)
	if err != nil {
		return nil, err
	}
	for i := range ds {
		if ds[i].ID == id {
			return &ds[i], nil
		}
	}
	return nil, fmt.Errorf("tunnel domain %s: %w", id, client.ErrNotFound)
}

// fromAPIResponse builds the state. The configured spelling of hostname is
// kept when it differs only in case.
func fromAPIResponse(prev model, d *client.TunnelDomain) (model, diag.Diagnostics) {
	var diags diag.Diagnostics
	records := make([]attr.Value, 0, len(d.Records))
	for _, rec := range d.Records {
		v, dd := types.ObjectValue(recordAttrTypes, map[string]attr.Value{
			"type": types.StringValue(rec.Type), "name": types.StringValue(rec.Name), "value": types.StringValue(rec.Value), "found": types.BoolValue(rec.Found),
		})
		diags.Append(dd...)
		records = append(records, v)
	}
	list, dd := types.ListValue(types.ObjectType{AttrTypes: recordAttrTypes}, records)
	diags.Append(dd...)
	host := types.StringValue(d.Hostname)
	if !prev.Hostname.IsNull() && !prev.Hostname.IsUnknown() && strings.EqualFold(prev.Hostname.ValueString(), d.Hostname) {
		host = prev.Hostname
	}
	return model{
		ID:                     types.StringValue(d.ID),
		TunnelID:               types.StringValue(d.TunnelID),
		Hostname:               host,
		CertificateID:          types.StringPointerValue(d.CertificateID),
		Records:                list,
		Status:                 types.StringValue(d.Status),
		Serving:                types.BoolValue(d.Serving),
		VerifiedAt:             resourcekit.Timestamp(d.VerifiedAt),
		VerificationDeadlineAt: resourcekit.Timestamp(d.VerificationDeadlineAt),
		CreatedAt:              resourcekit.Timestamp(d.CreatedAt),
	}, diags
}

func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "hostname", "certificate_id":
		return path.Root(field), true
	}
	return path.Path{}, false
}

var hints = map[string]string{
	client.CodeTunnelsNotEnabled:        "Pantech Tunnel is in closed beta and not enabled for your organization yet. Contact Pantech support to request access.",
	"TUNNEL_DOMAIN_TAKEN":               "The host name is verified on another tunnel. Remove it there first.",
	"TUNNEL_TAKEN_DOWN":                 "Pantech took this tunnel down, so no domain can be added to it.",
	"TUNNEL_DOMAIN_INVALID":             "Use a host name of at least three labels, such as app.example.com, that is not under a Pantech domain.",
	"TUNNEL_DOMAIN_CERTIFICATE_INVALID": "The certificate must be issued, belong to your organization and cover the host name. Check pantechdynamics_certificate's status and domains.",
	"TUNNEL_DOMAIN_LIMIT_REACHED":       "A tunnel has at most 5 custom domains. Remove one first.",
	"INSUFFICIENT_DELETE_SCOPE":         "Removing a tunnel domain needs an API key with the delete scope.",
}

// threeLabels requires a host name below a registered domain, as the API
// does: app.example.com, not example.com.
type threeLabels struct{}

func (threeLabels) Description(context.Context) string {
	return "must have at least three labels, such as app.example.com"
}

func (v threeLabels) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (threeLabels) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if strings.Count(strings.TrimSuffix(req.ConfigValue.ValueString(), "."), ".") < 2 {
		resp.Diagnostics.AddAttributeError(req.Path, "Host name too short",
			fmt.Sprintf("%q has fewer than three labels. Tunnels serve a host name below your domain, such as app.example.com, because the domain's apex cannot be a CNAME.", req.ConfigValue.ValueString()))
	}
}
