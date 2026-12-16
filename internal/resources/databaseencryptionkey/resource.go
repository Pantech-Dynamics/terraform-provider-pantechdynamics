// Package databaseencryptionkey implements the
// pantechdynamics_database_encryption_key resource.
package databaseencryptionkey

import (
	"context"
	"errors"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// timeout bounds the wait for both key servers: about a minute in practice.
const timeout = 15 * time.Minute

// api is the part of the API client this resource needs.
type api interface {
	GetDatabaseEncryptionKey(ctx context.Context, id string) (*client.DatabaseEncryptionKey, error)
	CreateDatabaseEncryptionKey(ctx context.Context, name string) (*client.DatabaseEncryptionKey, error)
	SetDatabaseEncryptionKeyEnabled(ctx context.Context, id string, enabled bool) error
	DeleteDatabaseEncryptionKey(ctx context.Context, id string) error
	WaitUntil(ctx context.Context, what string, done client.DoneCheck) error
}

// Resource manages one of the organization's own encryption keys.
type Resource struct{ api api }

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	a, ok := req.ProviderData.(api)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = a
}

type model struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Enabled   types.Bool   `tfsdk:"enabled"`
	CreatedAt types.String `tfsdk:"created_at"`
}

// Metadata sets the resource type name.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_encryption_key"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Your own encryption key for databases, used as `kms_key_id` on an encrypted `pantechdynamics_database`. Pantech's key servers hold it; its key material is never returned. " +
			"Destroying it disables the key and then deletes it for good: nothing encrypted with it can be read again. The API refuses that while a database or a kept snapshot uses the key. Set `prevent_destroy` on it.",
		Attributes: map[string]schema.Attribute{
			"id":   schema.StringAttribute{Description: "Identifier of the key (ek_...).", Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{Description: "1 to 128 characters. Changing it replaces the key.", Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"enabled": schema.BoolAttribute{
				Description: "While false, no database that uses the key can start, restart or be resized. One that is running keeps running until it stops. Default true. Updated in place.",
				Optional:    true, Computed: true, Default: booldefault.StaticBool(true),
			},
			"created_at": schema.StringAttribute{Description: "When it was created, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep},
		},
	}
}

// settle waits until the key has the state asked for.
func (r *Resource) settle(ctx context.Context, id string, enabled bool) (*client.DatabaseEncryptionKey, error) {
	want := client.EncryptionKeyDisabled
	if enabled {
		want = client.EncryptionKeyActive
	}
	var key *client.DatabaseEncryptionKey
	err := r.api.WaitUntil(ctx, "encryption key "+id+" to be "+want, func(ctx context.Context) (bool, error) {
		k, err := r.api.GetDatabaseEncryptionKey(ctx, id)
		if err != nil {
			return false, err
		}
		key = k
		return k.Status == want, nil
	})
	return key, err
}

// Create makes the key and waits until databases can use it.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	k, err := r.api.CreateDatabaseEncryptionKey(ctx, plan.Name.ValueString())
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error creating encryption key", err, attributeFor)
		return
	}
	// Saved before the wait, so a key that is slow to settle is not lost.
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(k, true))...)
	if k, err = r.settle(ctx, k.ID, true); err == nil && !plan.Enabled.ValueBool() {
		if err = r.api.SetDatabaseEncryptionKeyEnabled(ctx, k.ID, false); err == nil {
			k, err = r.settle(ctx, k.ID, false)
		}
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error waiting for encryption key", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(k, plan.Enabled.ValueBool()))...)
}

// Read refreshes the key; a deleted one leaves state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.api.GetDatabaseEncryptionKey(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) || err == nil && (k.Status == "deleting" || k.Status == "deleted") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading encryption key", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(k, k.Status != "disabled" && k.Status != "disabling"))...)
}

// Update enables or disables the key.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	enabled := plan.Enabled.ValueBool()
	err := r.api.SetDatabaseEncryptionKeyEnabled(ctx, plan.ID.ValueString(), enabled)
	var k *client.DatabaseEncryptionKey
	if err == nil {
		k, err = r.settle(ctx, plan.ID.ValueString(), enabled)
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error updating encryption key", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(k, enabled))...)
}

// Delete disables the key, as the API requires, then deletes it. A refused
// delete leaves the key as it was.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	id := state.ID.ValueString()
	err := r.api.SetDatabaseEncryptionKeyEnabled(ctx, id, false)
	if err == nil {
		_, err = r.settle(ctx, id, false)
	}
	if err == nil {
		if err = r.api.DeleteDatabaseEncryptionKey(ctx, id); err != nil && !errors.Is(err, client.ErrNotFound) && state.Enabled.ValueBool() {
			// Still in use: databases must be able to start again.
			if undo := r.api.SetDatabaseEncryptionKeyEnabled(ctx, id, true); undo != nil {
				resp.Diagnostics.AddWarning("The encryption key is still disabled", "The key "+id+" could not be deleted or enabled again. Databases that use it cannot start until you enable it.")
			}
		}
	}
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error deleting encryption key", err, nil)
	}
}

// ImportState adopts a key by id.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func fromAPI(k *client.DatabaseEncryptionKey, enabled bool) model {
	return model{ID: types.StringValue(k.ID), Name: types.StringValue(k.Name), Enabled: types.BoolValue(enabled), CreatedAt: resourcekit.Timestamp(k.CreatedAt)}
}

func attributeFor(field string) (path.Path, bool) {
	if field == "name" {
		return path.Root("name"), true
	}
	return path.Path{}, false
}
