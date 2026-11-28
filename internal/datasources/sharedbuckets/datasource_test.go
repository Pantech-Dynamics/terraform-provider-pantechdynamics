package sharedbuckets

import (
	"context"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

var ctx = context.Background()

type fakeAPI struct {
	buckets []client.SharedBucket
	err     error
}

func (f *fakeAPI) ListSharedBuckets(context.Context) ([]client.SharedBucket, error) {
	if f.err != nil {
		return nil, f.err
	}
	return append([]client.SharedBucket{}, f.buckets...), nil
}

func TestMetadataAndConfigure(t *testing.T) {
	var meta datasource.MetadataResponse
	New().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_shared_buckets" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}
	c, err := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	if err != nil {
		t.Fatal(err)
	}
	ds := &DataSource{}
	var resp datasource.ConfigureResponse
	ds.Configure(ctx, datasource.ConfigureRequest{ProviderData: c}, &resp)
	if resp.Diagnostics.HasError() || ds.api == nil {
		t.Fatalf("real client must satisfy sharedBucketsAPI: %v", resp.Diagnostics)
	}
}

func TestReadSharedBuckets(t *testing.T) {
	created := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	exp := "2027-06-01T00:00:00Z"
	ds := &DataSource{api: &fakeAPI{buckets: []client.SharedBucket{
		{
			ShareID:             "bsh_1",
			BucketID:            "bkt_9",
			BucketName:          "partner-data",
			OwnerOrganizationID: "org_owner",
			Region:              "af-abj",
			Endpoint:            "https://s3.af-abj.pantechdynamics.com",
			Permissions:         client.ObjectStoragePermReadOnly,
			Prefixes:            []string{"reports/"},
			ExpiresAt:           &exp,
			CreatedAt:           &created,
			S3BucketRef:         "org_owner:partner-data",
		},
	}}}

	var sresp datasource.SchemaResponse
	ds.Schema(ctx, datasource.SchemaRequest{}, &sresp)
	if d := sresp.Schema.ValidateImplementation(ctx); d.HasError() {
		t.Fatalf("schema invalid: %v", d)
	}
	typ, ok := sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema is not an object")
	}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
	ds.Read(ctx, datasource.ReadRequest{}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var m model
	if d := resp.State.Get(ctx, &m); d.HasError() {
		t.Fatal(d)
	}
	if m.ID.ValueString() != "shared_buckets" || len(m.Buckets) != 1 ||
		m.Buckets[0].BucketID.ValueString() != "bkt_9" ||
		m.Buckets[0].BucketName.ValueString() != "partner-data" ||
		m.Buckets[0].S3BucketRef.ValueString() != "org_owner:partner-data" ||
		m.Buckets[0].ExpiresAt.ValueString() != exp ||
		len(m.Buckets[0].Prefixes.Elements()) != 1 {
		t.Fatalf("model = %+v", m)
	}
}
