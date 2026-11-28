// Package sharedbuckets implements the pantechdynamics_shared_buckets data
// source: object storage buckets shared with the caller's organization.
package sharedbuckets

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// sharedBucketsAPI is the part of the API client this data source needs.
type sharedBucketsAPI interface {
	ListSharedBuckets(ctx context.Context) ([]client.SharedBucket, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource lists buckets shared with the caller's organization.
type DataSource struct {
	api sharedBucketsAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID      types.String        `tfsdk:"id"`
	Buckets []sharedBucketModel `tfsdk:"buckets"`
}

type sharedBucketModel struct {
	ShareID             types.String `tfsdk:"share_id"`
	BucketID            types.String `tfsdk:"bucket_id"`
	BucketName          types.String `tfsdk:"bucket_name"`
	OwnerOrganizationID types.String `tfsdk:"owner_organization_id"`
	Region              types.String `tfsdk:"region"`
	Endpoint            types.String `tfsdk:"endpoint"`
	Permissions         types.String `tfsdk:"permissions"`
	Prefixes            types.List   `tfsdk:"prefixes"`
	ExpiresAt           types.String `tfsdk:"expires_at"`
	CreatedAt           types.String `tfsdk:"created_at"`
	S3BucketRef         types.String `tfsdk:"s3_bucket_ref"`
}

// Metadata sets the type name: pantechdynamics_shared_buckets.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_shared_buckets"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists object storage buckets shared with your organization by other Pantech Dynamics organizations.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Always \"shared_buckets\".",
				Computed:    true,
			},
			"buckets": schema.ListNestedAttribute{
				Description: "Buckets shared with your organization.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"share_id": schema.StringAttribute{
							Description: "Identifier of the share grant, starting with bsh_.",
							Computed:    true,
						},
						"bucket_id": schema.StringAttribute{
							Description: "Identifier of the shared bucket, starting with bkt_.",
							Computed:    true,
						},
						"bucket_name": schema.StringAttribute{
							Description: "Name of the shared bucket.",
							Computed:    true,
						},
						"owner_organization_id": schema.StringAttribute{
							Description: "Identifier of the organization that owns the bucket.",
							Computed:    true,
						},
						"region": schema.StringAttribute{
							Description: "Region code where the bucket resides, such as \"af-abj\".",
							Computed:    true,
						},
						"endpoint": schema.StringAttribute{
							Description: "The S3 endpoint URL for this bucket's region.",
							Computed:    true,
						},
						"permissions": schema.StringAttribute{
							Description: "Access level granted to your organization: \"read_only\", \"write_only\", or \"read_write\".",
							Computed:    true,
						},
						"prefixes": schema.ListAttribute{
							Description: "Object key prefixes your organization may access. Empty means the entire bucket.",
							Computed:    true,
							ElementType: types.StringType,
						},
						"expires_at": schema.StringAttribute{
							Description: "When the share expires, in RFC 3339 format. Null when the share does not expire.",
							Computed:    true,
						},
						"created_at": schema.StringAttribute{
							Description: "When the share was created, in RFC 3339 UTC, to the second.",
							Computed:    true,
						},
						"s3_bucket_ref": schema.StringAttribute{
							Description: "Bucket reference to pass to S3-compatible tools when accessing this shared bucket.",
							Computed:    true,
						},
					},
				},
			},
		},
	}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(sharedBucketsAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read fetches the buckets shared with the caller's organization.
func (d *DataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	list, err := d.api.ListSharedBuckets(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading shared buckets", err, readHints)
		return
	}
	m := fromAPIResponse(ctx, list, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

func fromAPIResponse(ctx context.Context, list []client.SharedBucket, diags *diag.Diagnostics) model {
	m := model{
		ID:      types.StringValue("shared_buckets"),
		Buckets: make([]sharedBucketModel, 0, len(list)),
	}
	for _, b := range list {
		prefixes := b.Prefixes
		if prefixes == nil {
			prefixes = []string{}
		}
		prefixList, d := types.ListValueFrom(ctx, types.StringType, prefixes)
		diags.Append(d...)
		m.Buckets = append(m.Buckets, sharedBucketModel{
			ShareID:             types.StringValue(b.ShareID),
			BucketID:            types.StringValue(b.BucketID),
			BucketName:          types.StringValue(b.BucketName),
			OwnerOrganizationID: types.StringValue(b.OwnerOrganizationID),
			Region:              types.StringValue(b.Region),
			Endpoint:            types.StringValue(b.Endpoint),
			Permissions:         types.StringValue(b.Permissions),
			Prefixes:            prefixList,
			ExpiresAt:           resourcekit.OptionalString(b.ExpiresAt),
			CreatedAt:           resourcekit.Timestamp(b.CreatedAt),
			S3BucketRef:         types.StringValue(b.S3BucketRef),
		})
	}
	return m
}

var readHints = map[string]string{
	client.CodeObjectStorageNotEnabled: "Object storage is in closed beta and is not switched on for your organization.",
	"OBJECT_STORAGE_UNAVAILABLE":       "Object storage is not answering right now. Try again shortly.",
}
