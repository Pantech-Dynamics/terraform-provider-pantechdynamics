// Package bucketshare implements the pantechdynamics_bucket_share resource:
// cross-organization access grants on an object storage bucket.
package bucketshare

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	bucketPrefix = "bkt_"
	sharePrefix  = "bsh_"
)

// shareAPI is the part of the API client this resource needs.
type shareAPI interface {
	CreateBucketShare(ctx context.Context, bucketID string, req client.CreateBucketShareRequest) (*client.BucketShare, error)
	ListBucketShares(ctx context.Context, bucketID string) ([]client.BucketShare, error)
	RevokeBucketShare(ctx context.Context, bucketID, shareID string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one cross-organization bucket share. Shares are immutable
// grants, so every configurable argument replaces the share.
type Resource struct {
	api shareAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID                    types.String `tfsdk:"id"`
	BucketID              types.String `tfsdk:"bucket_id"`
	GranteeOrganizationID types.String `tfsdk:"grantee_organization_id"`
	Permissions           types.String `tfsdk:"permissions"`
	Prefixes              types.Set    `tfsdk:"prefixes"`
	ExpiresAt             types.String `tfsdk:"expires_at"`
	OwnerOrganizationID   types.String `tfsdk:"owner_organization_id"`
	CreatedAt             types.String `tfsdk:"created_at"`
	UpdatedAt             types.String `tfsdk:"updated_at"`
}

// Metadata sets the type name: pantechdynamics_bucket_share.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket_share"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Grants another Pantech Dynamics organization access to an object storage bucket or specific key prefixes. " +
			"Shares are immutable grants: changing any argument revokes and recreates the share. Destroying the resource revokes the share.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Identifier of the bucket share, starting with bsh_.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"bucket_id": schema.StringAttribute{
				Description:   "Identifier of the bucket to share, starting with bkt_. Changing it replaces the share.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.IDPrefix("bucket", bucketPrefix)},
			},
			"grantee_organization_id": schema.StringAttribute{
				Description:   "Identifier of the organization receiving access to the bucket. Changing it replaces the share.",
				Required:      true,
				PlanModifiers: replace,
			},
			"permissions": schema.StringAttribute{
				Description:   "Access level granted to the other organization: \"read_only\", \"write_only\", or \"read_write\". Changing it replaces the share.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.OneOf(client.ObjectStoragePermReadOnly, client.ObjectStoragePermWriteOnly, client.ObjectStoragePermReadWrite)},
			},
			"prefixes": schema.SetAttribute{
				Description:   "Object key prefixes the grantee organization may access, such as \"exports/\". Leave it out to grant access to the entire bucket. Changing it replaces the share.",
				Optional:      true,
				ElementType:   types.StringType,
				PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplace()},
			},
			"expires_at": schema.StringAttribute{
				Description:   "When the share expires, in RFC 3339 format such as \"2027-06-01T00:00:00Z\". Leave it out for a share that does not expire. Changing it replaces the share.",
				Optional:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{rfc3339{}},
			},
			"owner_organization_id": schema.StringAttribute{
				Description:   "Identifier of the organization that owns the bucket.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"created_at": schema.StringAttribute{
				Description:   "When the share was created, in RFC 3339 UTC, to the second.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"updated_at": schema.StringAttribute{
				Description: "When the share was last updated, in RFC 3339 UTC, to the second.",
				Computed:    true,
			},
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(shareAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create grants the cross-organization share.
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
	created, err := r.api.CreateBucketShare(ctx, plan.BucketID.ValueString(), body)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating bucket share", err, attributeFor, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(ctx, plan, created, &resp.Diagnostics))...)
}

// Read refreshes state from the bucket's share list. A deleted bucket or
// revoked share is removed from state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	sh, err := r.find(ctx, state.BucketID.ValueString(), state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) || (err == nil && sh.RevokedAt != nil) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading bucket share", err, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(ctx, state, sh, &resp.Diagnostics))...)
}

// Update is a no-op because every configurable argument requires replacement.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

// Delete revokes the share. One already revoked counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.RevokeBucketShare(ctx, state.BucketID.ValueString(), state.ID.ValueString())
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error revoking bucket share", err, hints)
	}
}

// ImportState adopts a share as "<bucket_id>/<share_id>".
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	bucketID, shareID, ok := strings.Cut(req.ID, "/")
	if !ok || bucketID == "" || shareID == "" || strings.Contains(shareID, "/") {
		resp.Diagnostics.AddError("Invalid import id",
			fmt.Sprintf("Expected \"<bucket_id>/<share_id>\" (for example \"bkt_.../bsh_...\"), got %q.", req.ID))
		return
	}
	if !resourcekit.CheckID(&resp.Diagnostics, "bucket", bucketPrefix, bucketID) ||
		!resourcekit.CheckID(&resp.Diagnostics, "bucket share", sharePrefix, shareID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("bucket_id"), bucketID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), shareID)...)
}

func (r *Resource) find(ctx context.Context, bucketID, shareID string) (*client.BucketShare, error) {
	shares, err := r.api.ListBucketShares(ctx, bucketID)
	if err != nil {
		return nil, err
	}
	for i := range shares {
		if shares[i].ID == shareID {
			return &shares[i], nil
		}
	}
	return nil, fmt.Errorf("bucket share %s: %w", shareID, client.ErrNotFound)
}

func toCreateRequest(ctx context.Context, plan model) (client.CreateBucketShareRequest, diag.Diagnostics) {
	var diags diag.Diagnostics
	req := client.CreateBucketShareRequest{
		GranteeOrganizationID: plan.GranteeOrganizationID.ValueString(),
		Permissions:           plan.Permissions.ValueString(),
	}
	if !plan.Prefixes.IsNull() && !plan.Prefixes.IsUnknown() {
		diags.Append(plan.Prefixes.ElementsAs(ctx, &req.Prefixes, false)...)
		slices.Sort(req.Prefixes)
	}
	if !plan.ExpiresAt.IsNull() && !plan.ExpiresAt.IsUnknown() {
		t, err := time.Parse(time.RFC3339, plan.ExpiresAt.ValueString())
		if err != nil {
			diags.AddAttributeError(path.Root("expires_at"), "Invalid expiry", err.Error())
		} else {
			s := t.UTC().Format(time.RFC3339)
			req.ExpiresAt = &s
		}
	}
	return req, diags
}

func fromAPIResponse(ctx context.Context, prev model, sh *client.BucketShare, diags *diag.Diagnostics) model {
	return model{
		ID:                    types.StringValue(sh.ID),
		BucketID:              types.StringValue(sh.BucketID),
		GranteeOrganizationID: types.StringValue(sh.GranteeOrganizationID),
		Permissions:           types.StringValue(sh.Permissions),
		Prefixes:              statePrefixes(ctx, prev.Prefixes, sh.Prefixes, diags),
		ExpiresAt:             stateExpiry(prev.ExpiresAt, sh.ExpiresAt),
		OwnerOrganizationID:   types.StringValue(sh.OwnerOrganizationID),
		CreatedAt:             resourcekit.Timestamp(sh.CreatedAt),
		UpdatedAt:             resourcekit.Timestamp(sh.UpdatedAt),
	}
}

func statePrefixes(ctx context.Context, prev types.Set, reported []string, diags *diag.Diagnostics) types.Set {
	if !prev.IsUnknown() {
		var configured []string
		if !prev.IsNull() {
			diags.Append(prev.ElementsAs(ctx, &configured, false)...)
		}
		if sameSet(configured, reported) {
			return prev
		}
	}
	if len(reported) == 0 {
		return types.SetNull(types.StringType)
	}
	set, d := types.SetValueFrom(ctx, types.StringType, reported)
	diags.Append(d...)
	return set
}

func stateExpiry(prev types.String, reported *string) types.String {
	if reported == nil || *reported == "" {
		return types.StringNull()
	}
	repTime, repErr := time.Parse(time.RFC3339, *reported)
	if !prev.IsNull() && !prev.IsUnknown() {
		if prevTime, err := time.Parse(time.RFC3339, prev.ValueString()); err == nil && repErr == nil && prevTime.Equal(repTime) {
			return prev
		}
	}
	if repErr == nil {
		return types.StringValue(repTime.UTC().Format(time.RFC3339))
	}
	return types.StringValue(*reported)
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(a, b)
}

func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "bucket_id", "grantee_organization_id", "permissions", "prefixes", "expires_at":
		return path.Root(field), true
	}
	return path.Path{}, false
}

var hints = map[string]string{
	client.CodeObjectStorageNotEnabled: "Object storage is in closed beta and is not switched on for your organization. Ask support to join the beta.",
	client.CodeBucketNotFound:          "No bucket with this id exists in your organization.",
	"ORGANIZATION_NOT_FOUND":           "No organization with that id was found. Check grantee_organization_id.",
	"OBJECT_STORAGE_UNAVAILABLE":       "Object storage is not answering right now. Try again shortly.",
	"FORBIDDEN":                        "The API key's role may not manage bucket shares. Use a key created by an owner or admin.",
	"INSUFFICIENT_SCOPE":               "Managing bucket shares needs an API key with the write scope.",
	"INSUFFICIENT_DELETE_SCOPE":        "Revoking a bucket share needs an API key with the delete scope.",
}

type rfc3339 struct{}

func (rfc3339) Description(context.Context) string {
	return "must be an RFC 3339 timestamp such as 2027-06-01T00:00:00Z"
}

func (v rfc3339) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (rfc3339) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if _, err := time.Parse(time.RFC3339, req.ConfigValue.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid expiry",
			fmt.Sprintf("Expected an RFC 3339 timestamp such as \"2027-06-01T00:00:00Z\", got %q.", req.ConfigValue.ValueString()))
	}
}
