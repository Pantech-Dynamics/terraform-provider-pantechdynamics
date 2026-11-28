// Package objectstoragesettings implements the
// pantechdynamics_object_storage_settings resource: organization-wide object
// storage settings such as Block All Public Access.
package objectstoragesettings

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// settingsID is the fixed identifier of the organization's object storage
// settings singleton.
const settingsID = "object_storage_settings"

// settingsAPI is the part of the API client this resource needs.
type settingsAPI interface {
	GetObjectStorageStatus(ctx context.Context) (*client.ObjectStorageStatus, error)
	UpdateObjectStorageSettings(ctx context.Context, blockPublicAccess bool) (*client.ObjectStorageSettings, error)
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages organization-wide object storage settings.
type Resource struct {
	api settingsAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID                types.String `tfsdk:"id"`
	BlockPublicAccess types.Bool   `tfsdk:"block_public_access"`
}

// Metadata sets the type name: pantechdynamics_object_storage_settings.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_object_storage_settings"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Organization-wide object storage settings. Declare this resource at most once per organization. " +
			"Turning block_public_access on stops serving public prefixes and public objects anonymously across every bucket and refuses new public settings with PUBLIC_ACCESS_BLOCKED. " +
			"Destroying this resource removes it from Terraform state and leaves the setting as configured (with a warning).",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Always \"object_storage_settings\".",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"block_public_access": schema.BoolAttribute{
				Description: "When true, blocks all anonymous public access across every bucket in the organization and refuses making buckets or objects public. When false, previously configured public prefixes and objects are served again. Changes in place.",
				Required:    true,
			},
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(settingsAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create applies the requested setting to the organization.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

// Read refreshes the current setting from object storage status.
func (r *Resource) Read(ctx context.Context, _ resource.ReadRequest, resp *resource.ReadResponse) {
	st, err := r.api.GetObjectStorageStatus(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading object storage settings", err, hints)
		return
	}
	if !st.Enabled {
		resp.Diagnostics.AddError("Object storage not enabled", hints[client.CodeObjectStorageNotEnabled])
		return
	}
	if st.BlockPublicAccess == nil {
		resp.Diagnostics.AddError("Error reading object storage settings",
			"The API did not report block_public_access in the object storage status response. Try again shortly.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model{
		ID:                types.StringValue(settingsID),
		BlockPublicAccess: types.BoolValue(*st.BlockPublicAccess),
	})...)
}

// Update changes the setting in place.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

// Delete removes the resource from Terraform state and leaves the organization
// setting unchanged so destroying state never silently opens public access.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.AddWarning("Object storage settings left unchanged",
		"Destroying pantechdynamics_object_storage_settings only removes it from Terraform state. block_public_access stays "+
			strconv.FormatBool(state.BlockPublicAccess.ValueBool())+". Change block_public_access and apply first if you want a different value.")
}

// ImportState adopts the organization's object storage settings. Any id works;
// "object_storage_settings" is the natural one.
func (r *Resource) ImportState(ctx context.Context, _ resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), settingsID)...)
}

func (r *Resource) apply(ctx context.Context, plan tfsdk.Plan, st *tfsdk.State, diags *diag.Diagnostics) {
	var m model
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return
	}
	out, err := r.api.UpdateObjectStorageSettings(ctx, m.BlockPublicAccess.ValueBool())
	if err != nil {
		resourcekit.AddHintedAPIError(diags, "Error updating object storage settings", err, attributeFor, hints)
		return
	}
	diags.Append(st.Set(ctx, model{
		ID:                types.StringValue(settingsID),
		BlockPublicAccess: types.BoolValue(out.BlockPublicAccess),
	})...)
}

func attributeFor(field string) (path.Path, bool) {
	if field == "block_public_access" {
		return path.Root(field), true
	}
	return path.Path{}, false
}

var hints = map[string]string{
	client.CodeObjectStorageNotEnabled: "Object storage is in closed beta and is not switched on for your organization. Ask support to join the beta.",
	"OBJECT_STORAGE_UNAVAILABLE":       "Object storage is not answering right now. Try again shortly.",
	"FORBIDDEN":                        "The API key's role may not change object storage settings. Use a key created by an owner or admin.",
	"INSUFFICIENT_SCOPE":               "Changing object storage settings needs an API key with the write scope.",
}
