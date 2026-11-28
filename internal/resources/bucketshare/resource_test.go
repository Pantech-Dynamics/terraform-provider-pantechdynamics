package bucketshare

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

type fakeAPI struct {
	shares     []client.BucketShare
	lastCreate client.CreateBucketShareRequest
	revokes    int
	listErr    error
}

func (f *fakeAPI) CreateBucketShare(_ context.Context, bucketID string, req client.CreateBucketShareRequest) (*client.BucketShare, error) {
	f.lastCreate = req
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	prefixes := req.Prefixes
	if prefixes == nil {
		prefixes = []string{}
	}
	sh := client.BucketShare{
		ID:                    "bsh_1",
		BucketID:              bucketID,
		OwnerOrganizationID:   "org_owner",
		GranteeOrganizationID: req.GranteeOrganizationID,
		Permissions:           req.Permissions,
		Prefixes:              prefixes,
		ExpiresAt:             req.ExpiresAt,
		CreatedAt:             &now,
		UpdatedAt:             &now,
	}
	f.shares = append(f.shares, sh)
	cp := sh
	return &cp, nil
}

func (f *fakeAPI) ListBucketShares(_ context.Context, _ string) ([]client.BucketShare, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return append([]client.BucketShare{}, f.shares...), nil
}

func (f *fakeAPI) RevokeBucketShare(_ context.Context, _, shareID string) error {
	f.revokes++
	for i, sh := range f.shares {
		if sh.ID == shareID {
			f.shares = append(f.shares[:i], f.shares[i+1:]...)
			return nil
		}
	}
	return &client.APIError{Status: 404, Code: client.CodeBucketShareNotFound}
}

func testSchema(t *testing.T) schema.Schema { return SchemaOf(t, New()) }

func strSet(vals ...string) tftypes.Value {
	typ := tftypes.Set{ElementType: tftypes.String}
	if vals == nil {
		return tftypes.NewValue(typ, nil)
	}
	elems := make([]tftypes.Value, 0, len(vals))
	for _, v := range vals {
		elems = append(elems, Str(v))
	}
	return tftypes.NewValue(typ, elems)
}

func TestMetadataAndConfigure(t *testing.T) {
	var meta resource.MetadataResponse
	New().Metadata(Ctx, resource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_bucket_share" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}
	c, err := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	if err != nil {
		t.Fatal(err)
	}
	r := &Resource{}
	var resp resource.ConfigureResponse
	r.Configure(Ctx, resource.ConfigureRequest{ProviderData: c}, &resp)
	if resp.Diagnostics.HasError() || r.api == nil {
		t.Fatalf("real client must satisfy shareAPI: %v", resp.Diagnostics)
	}
}

func TestCreateReadDeleteAndImport(t *testing.T) {
	s := testSchema(t)
	api := &fakeAPI{}

	cresp := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{
		Plan: Plan(s, map[string]tftypes.Value{
			"id":                      UnknownStr(),
			"bucket_id":               Str("bkt_1"),
			"grantee_organization_id": Str("org_partner"),
			"permissions":             Str(client.ObjectStoragePermReadOnly),
			"prefixes":                strSet("reports/", "exports/"),
			"expires_at":              Str("2027-06-01T00:00:00Z"),
			"owner_organization_id":   UnknownStr(),
			"created_at":              UnknownStr(),
			"updated_at":              UnknownStr(),
		}),
	}, cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatal(cresp.Diagnostics)
	}
	var m model
	if d := cresp.State.Get(Ctx, &m); d.HasError() || m.ID.ValueString() != "bsh_1" || m.OwnerOrganizationID.ValueString() != "org_owner" ||
		len(m.Prefixes.Elements()) != 2 || m.ExpiresAt.ValueString() != "2027-06-01T00:00:00Z" {
		t.Fatalf("model = %+v, diags = %v", m, d)
	}
	if strings.Join(api.lastCreate.Prefixes, ",") != "exports/,reports/" {
		t.Fatalf("sent prefixes = %v", api.lastCreate.Prefixes)
	}

	// Read succeeds while active.
	rresp := &resource.ReadResponse{State: cresp.State}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: cresp.State}, rresp)
	if rresp.Diagnostics.HasError() || IsRemoved(rresp.State) {
		t.Fatalf("read diags = %v", rresp.Diagnostics)
	}

	// Read removes from state when missing or bucket 404.
	api.shares = nil
	rresp2 := &resource.ReadResponse{State: cresp.State}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: cresp.State}, rresp2)
	if rresp2.Diagnostics.HasError() || !IsRemoved(rresp2.State) {
		t.Fatalf("expected removal when missing: diags=%v", rresp2.Diagnostics)
	}

	api.listErr = &client.APIError{Status: 404, Code: client.CodeBucketNotFound}
	rresp3 := &resource.ReadResponse{State: cresp.State}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: cresp.State}, rresp3)
	if rresp3.Diagnostics.HasError() || !IsRemoved(rresp3.State) {
		t.Fatalf("expected removal on bucket 404: diags=%v", rresp3.Diagnostics)
	}

	// Delete tolerates already-gone shares.
	dresp := &resource.DeleteResponse{State: cresp.State}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: cresp.State}, dresp)
	if dresp.Diagnostics.HasError() || api.revokes != 1 {
		t.Fatalf("delete diags = %v, revokes = %d", dresp.Diagnostics, api.revokes)
	}

	// ImportState parses <bucket_id>/<share_id>.
	iresp := &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: "bkt_1/bsh_1"}, iresp)
	var bID, sID types.String
	iresp.State.GetAttribute(Ctx, path.Root("bucket_id"), &bID)
	iresp.State.GetAttribute(Ctx, path.Root("id"), &sID)
	if iresp.Diagnostics.HasError() || bID.ValueString() != "bkt_1" || sID.ValueString() != "bsh_1" {
		t.Fatalf("import got %v / %v, diags = %v", bID, sID, iresp.Diagnostics)
	}

	badImport := &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: "bsh_1"}, badImport)
	if !badImport.Diagnostics.HasError() {
		t.Fatal("missing bucket_id separator must fail")
	}
}
