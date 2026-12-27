// Package tunnel implements the pantechdynamics_tunnel resource: a reserved
// public name that serves a service running on your own machine, through
// the pantech-tunnel client, without opening a port on it.
package tunnel

import (
	"context"
	"errors"
	"fmt"
	"regexp"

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

const (
	idPrefix = "tun_"
	kind     = "tunnel"
)

// tunnelAPI is the part of the API client this resource needs.
type tunnelAPI interface {
	CreateTunnel(ctx context.Context, req client.CreateTunnelRequest) (*client.Tunnel, error)
	GetTunnel(ctx context.Context, id string) (*client.Tunnel, error)
	UpdateTunnelDescription(ctx context.Context, id, description string) (*client.Tunnel, error)
	DeleteTunnel(ctx context.Context, id string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one tunnel.
type Resource struct {
	api tunnelAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	Description    types.String `tfsdk:"description"`
	Hostname       types.String `tfsdk:"hostname"`
	URL            types.String `tfsdk:"url"`
	Status         types.String `tfsdk:"status"`
	TakedownReason types.String `tfsdk:"takedown_reason"`
	RunCommand     types.String `tfsdk:"run_command"`
	CreatedAt      types.String `tfsdk:"created_at"`
}

// Metadata sets the type name: pantechdynamics_tunnel.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_tunnel"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A Pantech Tunnel: a public HTTPS address (hostname, url) for a web service running on your own machine, a server behind a router, or a private instance, without opening any inbound port or needing a public IP. " +
			"The pantech-tunnel client on the machine makes an outbound connection to Pantech's edge, and requests to the address travel down it. " +
			"Terraform reserves the name; run the client with run_command, logged in with a pantechdynamics_tunnel_credential. Add your own host name with pantechdynamics_tunnel_domain. " +
			"Anyone who has the URL can reach the service, so put your own login in front of anything private. Browsers see a short warning page before a tunnel's site until billing is set up (see pantechdynamics_tunnel_summary). " +
			"The first tunnel is free; each further one needs billing set up and is billed by the hour while it exists. Pantech takes down tunnels used for phishing or abuse (status \"taken_down\"). " +
			"Available where tunnels are enabled for your organization.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "Identifier of the tunnel, starting with tun_.", Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Description: "The tunnel's name, the first label of its hostname: 3 to 40 lower-case letters, digits and dashes, starting with a letter and not ending with a dash. Unique across Pantech; reserved names and names with words used for impersonation are refused. " +
					"Left out, a random name is chosen. A deleted tunnel's name stays reserved to your organization for 7 days. Changing it replaces the tunnel, which changes its address.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
				Validators: []validator.String{nameValidator{}},
			},
			"description": schema.StringAttribute{
				Description: "A note for your team about what the tunnel serves, at most 255 characters. Updated in place.",
				Optional:    true,
				Validators:  []validator.String{resourcekit.MaxLength(255)},
			},
			"hostname":        schema.StringAttribute{Description: "The tunnel's public host name, <name>.<tunnel domain>.", Computed: true, PlanModifiers: keep},
			"url":             schema.StringAttribute{Description: "The tunnel's public address, https://<hostname>.", Computed: true, PlanModifiers: keep},
			"status":          schema.StringAttribute{Description: "\"online\" while a client is connected, \"offline\", or \"taken_down\" when Pantech has stopped it (see takedown_reason).", Computed: true},
			"takedown_reason": schema.StringAttribute{Description: "Why Pantech took the tunnel down, or null.", Computed: true},
			"run_command": schema.StringAttribute{
				Description: "The command that serves the tunnel from your machine, such as `pantech-tunnel http 3000 --name <name>`. Change the port to your service's.", Computed: true, PlanModifiers: keep,
			},
			"created_at": schema.StringAttribute{Description: "When the tunnel was created, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep},
		},
	}
}

// Configure receives the API client from the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(tunnelAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create reserves the tunnel. A retry with the same Idempotency-Key returns
// the tunnel the first attempt reserved, so a lost response cannot reserve
// two.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	t, err := r.api.CreateTunnel(ctx, client.CreateTunnelRequest{Name: knownString(plan.Name), Description: knownString(plan.Description)})
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating tunnel", err, attributeFor, createHints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(plan, t))...)
}

// Read refreshes state; a tunnel deleted outside Terraform is removed.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	t, err := r.api.GetTunnel(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading tunnel", err, readHints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(state, t))...)
}

// Update changes the description, the only argument changed in place.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	t, err := r.api.UpdateTunnelDescription(ctx, state.ID.ValueString(), plan.Description.ValueString())
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating tunnel", err, attributeFor, createHints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(plan, t))...)
}

// Delete deletes the tunnel; connected clients are disconnected. One
// already gone counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.api.DeleteTunnel(ctx, state.ID.ValueString()); err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error deleting tunnel", err, deleteHints)
	}
}

// ImportState adopts a tunnel by id.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, kind, idPrefix, req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// fromAPIResponse builds the state. The API reports a missing description
// as "", which stays null when the configuration leaves it out.
func fromAPIResponse(prev model, t *client.Tunnel) model {
	desc := types.StringValue(t.Description)
	if t.Description == "" && (prev.Description.IsNull() || prev.Description.IsUnknown()) {
		desc = types.StringNull()
	}
	return model{
		ID:             types.StringValue(t.ID),
		Name:           types.StringValue(t.Name),
		Description:    desc,
		Hostname:       types.StringValue(t.Hostname),
		URL:            types.StringValue(t.URL),
		Status:         types.StringValue(t.Status),
		TakedownReason: types.StringPointerValue(t.TakedownReason),
		RunCommand:     types.StringValue(t.RunCommand),
		CreatedAt:      resourcekit.Timestamp(t.CreatedAt),
	}
}

func knownString(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return v.ValueString()
}

func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "name", "description":
		return path.Root(field), true
	}
	return path.Path{}, false
}

// notEnabledHint is shared by every tunnel resource.
const notEnabledHint = "Pantech Tunnel is in closed beta and not enabled for your organization yet. Contact Pantech support to request access."

var (
	createHints = map[string]string{
		client.CodeTunnelsNotEnabled: notEnabledHint,
		client.CodeTunnelNameTaken:   "Another tunnel has this name, or it belonged to a tunnel deleted in the last 7 days. Choose another name, or leave name out for a random one.",
		"TUNNEL_NAME_INVALID":        "Names are 3 to 40 lower-case letters, digits and dashes, start with a letter and do not end with a dash.",
		"TUNNEL_NAME_BLOCKED":        "The name is reserved or contains a word used for impersonation or phishing. Choose another.",
		"ACCOUNT_NOT_ACTIVE":         "Only the first tunnel is free. Set up billing for your organization to create more.",
		"ACCOUNT_SUSPENDED":          "The organization is suspended or past due, so nothing new can be created until it is paid.",
		"TUNNEL_LIMIT_REACHED":       "Your organization has the most tunnels it may have (max_tunnels in pantechdynamics_tunnel_summary). Delete one you no longer use.",
	}
	readHints   = map[string]string{client.CodeTunnelsNotEnabled: notEnabledHint}
	deleteHints = map[string]string{
		"INSUFFICIENT_DELETE_SCOPE": "Deleting a tunnel needs an API key with the delete scope.",
		"INSUFFICIENT_SCOPE":        "Deleting a tunnel needs an API key with the delete scope.",
	}
)

// namePattern is the API's tunnel name rule.
var namePattern = regexp.MustCompile(`^[a-z][a-z0-9-]{1,38}[a-z0-9]$`)

type nameValidator struct{}

func (nameValidator) Description(context.Context) string {
	return "must be 3 to 40 lower-case letters, digits and dashes, starting with a letter and not ending with a dash"
}

func (v nameValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (nameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !namePattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid tunnel name",
			fmt.Sprintf("%q is not a tunnel name: use 3 to 40 lower-case letters, digits and dashes, starting with a letter and not ending with a dash, such as \"my-app\".", req.ConfigValue.ValueString()))
	}
}
