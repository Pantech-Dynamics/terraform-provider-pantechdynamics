// Package tunnelcredential implements the pantechdynamics_tunnel_credential
// resource: a login for the pantech-tunnel client.
package tunnelcredential

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	idPrefix = "tuc_"
	kind     = "tunnel credential"
	// statusRevoked is a credential that no longer logs in.
	statusRevoked = "revoked"
)

// credentialAPI is the part of the API client this resource needs.
type credentialAPI interface {
	CreateTunnelCredential(ctx context.Context, req client.CreateTunnelCredentialRequest) (*client.CreatedTunnelCredential, error)
	ListTunnelCredentials(ctx context.Context) ([]client.TunnelCredential, error)
	RevokeTunnelCredential(ctx context.Context, id string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one tunnel credential. Credentials cannot change, so
// every argument replaces it.
type Resource struct {
	api credentialAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID                  types.String `tfsdk:"id"`
	Name                types.String `tfsdk:"name"`
	Enrollment          types.Bool   `tfsdk:"enrollment"`
	Secret              types.String `tfsdk:"secret"`
	EnrollmentCode      types.String `tfsdk:"enrollment_code"`
	LoginCommand        types.String `tfsdk:"login_command"`
	Status              types.String `tfsdk:"status"`
	EnrollmentExpiresAt types.String `tfsdk:"enrollment_expires_at"`
	LastUsedAt          types.String `tfsdk:"last_used_at"`
	CreatedAt           types.String `tfsdk:"created_at"`
}

// Metadata sets the type name: pantechdynamics_tunnel_credential.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tunnel_credential"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	once := func(desc string) schema.Attribute {
		return schema.StringAttribute{Description: desc, Computed: true, Sensitive: true, PlanModifiers: keep}
	}
	resp.Schema = schema.Schema{
		Description: "A login for the pantech-tunnel client, for a machine that serves your organization's tunnels (pantechdynamics_tunnel). It can run every tunnel of the organization and do nothing else: it cannot call the Pantech API. " +
			"**Recommended:** set enrollment = true for a one-time login code, valid 15 minutes, that you type on the machine (`pantech-tunnel login --code ...`); the long-lived secret is then made on the machine and never passes through Terraform. " +
			"Without enrollment, the API returns a long-lived secret (ptc_...) once, at creation: Terraform keeps it in state, so treat the state as a secret, and pass it to the machine through your secret store. " +
			"The secret and code are never read again: after an import they are null. Destroying the resource revokes the credential and disconnects clients logged in with it. Changing any argument replaces it, which issues a new secret.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "Identifier of the credential, starting with tuc_.", Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Description: "Which machine uses it, such as \"build-server\", 1 to 64 characters. Changing it replaces the credential.",
				Required:    true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{resourcekit.NameLength("tunnel credential", 64)},
			},
			"enrollment": schema.BoolAttribute{
				Description: "True for a one-time login code (enrollment_code) instead of a secret. Defaults to false. Changing it replaces the credential.",
				Optional:    true, Computed: true, Default: booldefault.StaticBool(false),
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
			},
			"secret":          once("The long-lived secret (ptc_...), only without enrollment. Shown once by the API, so it exists only in Terraform state; null with enrollment or after an import."),
			"enrollment_code": once("The one-time login code (XXXXX-XXXXX), only with enrollment, valid until enrollment_expires_at. Null otherwise or after an import."),
			"login_command":   once("The command that logs the client in on the machine. With enrollment it carries the one-time code. Without, it never carries the secret: it reads it from the PANTECH_TUNNEL_CREDENTIAL environment variable on standard input, so set that variable from your secret store first. Kept sensitive either way."),
			"status":          schema.StringAttribute{Description: "\"pending_enrollment\" (the code was not used yet), \"active\" or \"revoked\". A credential revoked outside Terraform is removed from state, so the next plan makes a new one.", Computed: true},
			"enrollment_expires_at": schema.StringAttribute{
				Description: "Until when enrollment_code can be used, or null.", Computed: true, PlanModifiers: keep,
			},
			"last_used_at": schema.StringAttribute{Description: "When a client last logged in with it, or null.", Computed: true},
			"created_at":   schema.StringAttribute{Description: "When it was created, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep},
		},
	}
}

// Configure receives the API client from the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(credentialAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create makes the credential and saves its one-time secret or code. The
// call is never retried: the API never shows a secret twice.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	created, err := r.api.CreateTunnelCredential(ctx, client.CreateTunnelCredentialRequest{Name: plan.Name.ValueString(), Enrollment: plan.Enrollment.ValueBool()})
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating tunnel credential", err, attributeFor, createHints)
		return
	}
	m := fromAPIResponse(created.TunnelCredential, plan.Enrollment)
	m.Secret = types.StringPointerValue(created.Secret)
	m.EnrollmentCode = types.StringPointerValue(created.EnrollmentCode)
	m.LoginCommand = types.StringValue(created.LoginCommand)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Read refreshes state from the list (there is no single read). The secret,
// code and login command are kept from state: the API never returns them
// again. A credential revoked or deleted outside Terraform is removed.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cred, err := r.find(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) || (err == nil && cred.Status == statusRevoked) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading tunnel credential", err, createHints)
		return
	}
	m := fromAPIResponse(*cred, state.Enrollment)
	m.Secret, m.EnrollmentCode, m.LoginCommand = nullIfUnknown(state.Secret), nullIfUnknown(state.EnrollmentCode), nullIfUnknown(state.LoginCommand)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update is never asked to change anything: every argument replaces.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Delete revokes the credential. One already gone counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.api.RevokeTunnelCredential(ctx, state.ID.ValueString()); err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error revoking tunnel credential", err, deleteHints)
	}
}

// ImportState adopts a credential by id. Its secret cannot be read back.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, kind, idPrefix, req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.AddWarning("Tunnel credential secret not imported",
		"The API shows a credential's secret or login code only when it is created, so they are null in state. Clients already logged in with it keep working; replace the credential to have Terraform hold a new one.")
}

func (r *Resource) find(ctx context.Context, id string) (*client.TunnelCredential, error) {
	cs, err := r.api.ListTunnelCredentials(ctx)
	if err != nil {
		return nil, err
	}
	for i := range cs {
		if cs[i].ID == id {
			return &cs[i], nil
		}
	}
	return nil, fmt.Errorf("tunnel credential %s: %w", id, client.ErrNotFound)
}

// fromAPIResponse builds everything but the one-time values. enrollment is
// not reported by the API; a pending_enrollment status implies it, and
// otherwise the configured value is kept.
func fromAPIResponse(c client.TunnelCredential, enrollment types.Bool) model {
	if enrollment.IsNull() || enrollment.IsUnknown() {
		enrollment = types.BoolValue(c.Status == "pending_enrollment" || c.EnrollmentExpiresAt != nil)
	}
	return model{
		ID:                  types.StringValue(c.ID),
		Name:                types.StringValue(c.Name),
		Enrollment:          enrollment,
		Status:              types.StringValue(c.Status),
		EnrollmentExpiresAt: resourcekit.Timestamp(c.EnrollmentExpiresAt),
		LastUsedAt:          resourcekit.Timestamp(c.LastUsedAt),
		CreatedAt:           resourcekit.Timestamp(c.CreatedAt),
	}
}

func nullIfUnknown(v types.String) types.String {
	if v.IsUnknown() {
		return types.StringNull()
	}
	return v
}

func attributeFor(field string) (path.Path, bool) {
	if field == "name" || field == "enrollment" {
		return path.Root(field), true
	}
	return path.Path{}, false
}

var (
	createHints = map[string]string{
		client.CodeTunnelsNotEnabled:        "Pantech Tunnel is in closed beta and not enabled for your organization yet. Contact Pantech support to request access.",
		client.CodeTunnelCredentialReplayed: "A previous attempt created the credential, but its secret was lost and is never shown again. Revoke the credential with this name that has never been used (console or CLI), then apply again.",
		"ACCOUNT_SUSPENDED":                 "The organization is suspended or past due, so nothing new can be created until it is paid.",
	}
	deleteHints = map[string]string{
		"INSUFFICIENT_DELETE_SCOPE": "Revoking a tunnel credential needs an API key with the delete scope.",
		"INSUFFICIENT_SCOPE":        "Revoking a tunnel credential needs an API key with the delete scope.",
	}
)
