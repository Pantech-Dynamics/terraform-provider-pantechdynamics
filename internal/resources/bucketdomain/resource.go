// Package bucketdomain implements the pantechdynamics_bucket_domain resource:
// custom hostnames and static website settings on an object storage bucket.
package bucketdomain

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	bucketPrefix       = "bkt_"
	domainPrefix       = "bdom_"
	certPrefix         = "cert_"
	defaultIndexDoc    = "index.html"
	defaultCacheTTLSec = 60
	maxCacheTTLSec     = 31536000
)

// domainAPI is the part of the API client this resource needs.
type domainAPI interface {
	CreateBucketDomain(ctx context.Context, bucketID string, req client.CreateBucketDomainRequest) (*client.BucketDomain, error)
	ListBucketDomains(ctx context.Context, bucketID string) ([]client.BucketDomain, error)
	UpdateBucketDomain(ctx context.Context, bucketID, domainID string, req client.UpdateBucketDomainRequest) (*client.BucketDomain, error)
	DeleteBucketDomain(ctx context.Context, bucketID, domainID string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one custom domain binding on a bucket.
type Resource struct {
	api domainAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID              types.String `tfsdk:"id"`
	BucketID        types.String `tfsdk:"bucket_id"`
	Hostname        types.String `tfsdk:"hostname"`
	CertificateID   types.String `tfsdk:"certificate_id"`
	IndexDocument   types.String `tfsdk:"index_document"`
	ErrorDocument   types.String `tfsdk:"error_document"`
	SPAMode         types.Bool   `tfsdk:"spa_mode"`
	CacheTTLSeconds types.Int64  `tfsdk:"cache_ttl_seconds"`
	Status          types.String `tfsdk:"status"`
	CreatedAt       types.String `tfsdk:"created_at"`
	UpdatedAt       types.String `tfsdk:"updated_at"`
}

// Metadata sets the type name: pantechdynamics_bucket_domain.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket_domain"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Attaches a custom hostname with a Certificate Manager TLS certificate and static website settings to an object storage bucket. " +
			"Changing bucket_id or hostname replaces the domain binding; certificate_id, index_document, error_document, spa_mode, and cache_ttl_seconds change in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Identifier of the custom domain binding, starting with bdom_.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"bucket_id": schema.StringAttribute{
				Description:   "Identifier of the bucket, starting with bkt_. Changing it replaces the domain binding.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.IDPrefix("bucket", bucketPrefix)},
			},
			"hostname": schema.StringAttribute{
				Description:   "Lower-case public DNS hostname to serve from this bucket, such as \"assets.example.com\" (no trailing dot). Changing it replaces the domain binding.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.DomainName("custom domain")},
			},
			"certificate_id": schema.StringAttribute{
				Description: "Identifier of the Certificate Manager TLS certificate covering hostname, starting with cert_. Changes in place.",
				Required:    true,
				Validators:  []validator.String{resourcekit.IDPrefix("certificate", certPrefix)},
			},
			"index_document": schema.StringAttribute{
				Description: "Relative object key served for directory requests, such as \"index.html\". Defaults to \"index.html\"; set to \"\" to disable directory index resolution. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(defaultIndexDoc),
			},
			"error_document": schema.StringAttribute{
				Description: "Relative object key served for 404 responses, such as \"404.html\". Defaults to \"\" (disabled). Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"spa_mode": schema.BoolAttribute{
				Description: "When true, unknown paths fall back to index_document for single-page applications. Defaults to false. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
			},
			"cache_ttl_seconds": schema.Int64Attribute{
				Description: "Default Cache-Control max-age in seconds for served objects (0 to 31536000). Defaults to 60. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(defaultCacheTTLSec),
				Validators:  []validator.Int64{resourcekit.IntBetween(0, maxCacheTTLSec)},
			},
			"status": schema.StringAttribute{
				Description: "Current status of the custom domain binding.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description:   "When the custom domain binding was created, in RFC 3339 UTC, to the second.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"updated_at": schema.StringAttribute{
				Description: "When the custom domain binding was last updated, in RFC 3339 UTC, to the second.",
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
	api, ok := req.ProviderData.(domainAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create attaches the custom domain to the bucket.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	idx := plan.IndexDocument.ValueString()
	ttl := plan.CacheTTLSeconds.ValueInt64()
	created, err := r.api.CreateBucketDomain(ctx, plan.BucketID.ValueString(), client.CreateBucketDomainRequest{
		Hostname:        plan.Hostname.ValueString(),
		CertificateID:   plan.CertificateID.ValueString(),
		IndexDocument:   &idx,
		ErrorDocument:   plan.ErrorDocument.ValueString(),
		SPAMode:         plan.SPAMode.ValueBool(),
		CacheTTLSeconds: &ttl,
	})
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating bucket custom domain", err, attributeFor, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(created))...)
}

// Read refreshes state from the bucket's custom domain list. A deleted bucket
// or detached domain is removed from state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, err := r.find(ctx, state.BucketID.ValueString(), state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading bucket custom domain", err, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(d))...)
}

// Update changes certificate_id, index_document, error_document, spa_mode, and
// cache_ttl_seconds in place.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var patch client.UpdateBucketDomainRequest
	changed := false

	if !plan.CertificateID.Equal(state.CertificateID) {
		v := plan.CertificateID.ValueString()
		patch.CertificateID, changed = &v, true
	}
	if !plan.IndexDocument.Equal(state.IndexDocument) {
		v := plan.IndexDocument.ValueString()
		patch.IndexDocument, changed = &v, true
	}
	if !plan.ErrorDocument.Equal(state.ErrorDocument) {
		v := plan.ErrorDocument.ValueString()
		patch.ErrorDocument, changed = &v, true
	}
	if !plan.SPAMode.Equal(state.SPAMode) {
		v := plan.SPAMode.ValueBool()
		patch.SPAMode, changed = &v, true
	}
	if !plan.CacheTTLSeconds.Equal(state.CacheTTLSeconds) {
		v := plan.CacheTTLSeconds.ValueInt64()
		patch.CacheTTLSeconds, changed = &v, true
	}

	if !changed {
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		return
	}

	updated, err := r.api.UpdateBucketDomain(ctx, state.BucketID.ValueString(), state.ID.ValueString(), patch)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating bucket custom domain", err, attributeFor, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(updated))...)
}

// Delete detaches the custom domain from the bucket. One already gone counts
// as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteBucketDomain(ctx, state.BucketID.ValueString(), state.ID.ValueString())
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error detaching bucket custom domain", err, hints)
	}
}

// ImportState adopts a custom domain as "<bucket_id>/<domain_id>".
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	bucketID, domainID, ok := strings.Cut(req.ID, "/")
	if !ok || bucketID == "" || domainID == "" || strings.Contains(domainID, "/") {
		resp.Diagnostics.AddError("Invalid import id",
			fmt.Sprintf("Expected \"<bucket_id>/<domain_id>\" (for example \"bkt_.../bdom_...\"), got %q.", req.ID))
		return
	}
	if !resourcekit.CheckID(&resp.Diagnostics, "bucket", bucketPrefix, bucketID) ||
		!resourcekit.CheckID(&resp.Diagnostics, "bucket custom domain", domainPrefix, domainID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("bucket_id"), bucketID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), domainID)...)
}

func (r *Resource) find(ctx context.Context, bucketID, domainID string) (*client.BucketDomain, error) {
	domains, err := r.api.ListBucketDomains(ctx, bucketID)
	if err != nil {
		return nil, err
	}
	for i := range domains {
		if domains[i].ID == domainID {
			return &domains[i], nil
		}
	}
	return nil, fmt.Errorf("bucket custom domain %s: %w", domainID, client.ErrNotFound)
}

func fromAPIResponse(d *client.BucketDomain) model {
	return model{
		ID:              types.StringValue(d.ID),
		BucketID:        types.StringValue(d.BucketID),
		Hostname:        types.StringValue(d.Hostname),
		CertificateID:   types.StringValue(d.CertificateID),
		IndexDocument:   types.StringValue(d.IndexDocument),
		ErrorDocument:   types.StringValue(d.ErrorDocument),
		SPAMode:         types.BoolValue(d.SPAMode),
		CacheTTLSeconds: types.Int64Value(d.CacheTTLSeconds),
		Status:          types.StringValue(d.Status),
		CreatedAt:       resourcekit.Timestamp(d.CreatedAt),
		UpdatedAt:       resourcekit.Timestamp(d.UpdatedAt),
	}
}

func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "bucket_id", "hostname", "certificate_id", "index_document", "error_document", "spa_mode", "cache_ttl_seconds":
		return path.Root(field), true
	}
	return path.Path{}, false
}

var hints = map[string]string{
	client.CodeObjectStorageNotEnabled: "Object storage is in closed beta and is not switched on for your organization. Ask support to join the beta.",
	client.CodeBucketNotFound:          "No bucket with this id exists in your organization.",
	"CERTIFICATE_NOT_FOUND":            "No TLS certificate with certificate_id exists in your organization. Issue or import one with pantechdynamics_certificate or pantechdynamics_certificate_import.",
	"BUCKET_DOMAIN_CONFLICT":           "That hostname is already attached to a bucket. Detach it first or choose another hostname.",
	"BUCKET_DOMAIN_LIMIT_REACHED":      "This bucket already has the maximum number of custom domains allowed. Detach one you no longer use.",
	"OBJECT_STORAGE_UNAVAILABLE":       "Object storage is not answering right now. Try again shortly.",
	"FORBIDDEN":                        "The API key's role may not manage bucket custom domains. Use a key created by an owner or admin.",
	"INSUFFICIENT_SCOPE":               "Managing bucket custom domains needs an API key with the write scope.",
	"INSUFFICIENT_DELETE_SCOPE":        "Detaching a bucket custom domain needs an API key with the delete scope.",
}
