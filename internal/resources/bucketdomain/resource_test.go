package bucketdomain

import (
	"context"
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
	domains    []client.BucketDomain
	lastUpdate *client.UpdateBucketDomainRequest
	deletes    int
}

func (f *fakeAPI) CreateBucketDomain(_ context.Context, bucketID string, req client.CreateBucketDomainRequest) (*client.BucketDomain, error) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	idx := defaultIndexDoc
	if req.IndexDocument != nil {
		idx = *req.IndexDocument
	}
	ttl := int64(defaultCacheTTLSec)
	if req.CacheTTLSeconds != nil {
		ttl = *req.CacheTTLSeconds
	}
	d := client.BucketDomain{
		ID:              "bdom_1",
		BucketID:        bucketID,
		Hostname:        req.Hostname,
		CertificateID:   req.CertificateID,
		IndexDocument:   idx,
		ErrorDocument:   req.ErrorDocument,
		SPAMode:         req.SPAMode,
		CacheTTLSeconds: ttl,
		Status:          "active",
		CreatedAt:       &now,
		UpdatedAt:       &now,
	}
	f.domains = append(f.domains, d)
	cp := d
	return &cp, nil
}

func (f *fakeAPI) ListBucketDomains(_ context.Context, _ string) ([]client.BucketDomain, error) {
	return append([]client.BucketDomain{}, f.domains...), nil
}

func (f *fakeAPI) UpdateBucketDomain(_ context.Context, _, domainID string, req client.UpdateBucketDomainRequest) (*client.BucketDomain, error) {
	f.lastUpdate = &req
	for i := range f.domains {
		if f.domains[i].ID == domainID {
			if req.CertificateID != nil {
				f.domains[i].CertificateID = *req.CertificateID
			}
			if req.IndexDocument != nil {
				f.domains[i].IndexDocument = *req.IndexDocument
			}
			if req.ErrorDocument != nil {
				f.domains[i].ErrorDocument = *req.ErrorDocument
			}
			if req.SPAMode != nil {
				f.domains[i].SPAMode = *req.SPAMode
			}
			if req.CacheTTLSeconds != nil {
				f.domains[i].CacheTTLSeconds = *req.CacheTTLSeconds
			}
			now := time.Date(2026, 11, 28, 10, 5, 0, 0, time.UTC)
			f.domains[i].UpdatedAt = &now
			cp := f.domains[i]
			return &cp, nil
		}
	}
	return nil, &client.APIError{Status: 404, Code: client.CodeBucketDomainNotFound}
}

func (f *fakeAPI) DeleteBucketDomain(_ context.Context, _, domainID string) error {
	f.deletes++
	for i, d := range f.domains {
		if d.ID == domainID {
			f.domains = append(f.domains[:i], f.domains[i+1:]...)
			return nil
		}
	}
	return &client.APIError{Status: 404, Code: client.CodeBucketDomainNotFound}
}

func testSchema(t *testing.T) schema.Schema { return SchemaOf(t, New()) }

func TestMetadataAndConfigure(t *testing.T) {
	var meta resource.MetadataResponse
	New().Metadata(Ctx, resource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_bucket_domain" {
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
		t.Fatalf("real client must satisfy domainAPI: %v", resp.Diagnostics)
	}
}

func TestCreateReadUpdateDeleteAndImport(t *testing.T) {
	s := testSchema(t)
	api := &fakeAPI{}

	cresp := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{
		Plan: Plan(s, map[string]tftypes.Value{
			"id": UnknownStr(), "bucket_id": Str("bkt_1"), "hostname": Str("cdn.example.com"),
			"certificate_id": Str("cert_1"), "index_document": Str("index.html"), "error_document": Str("404.html"),
			"spa_mode": tftypes.NewValue(tftypes.Bool, true), "cache_ttl_seconds": Num(3600),
			"status": UnknownStr(), "created_at": UnknownStr(), "updated_at": UnknownStr(),
		}),
	}, cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatal(cresp.Diagnostics)
	}
	var m model
	if d := cresp.State.Get(Ctx, &m); d.HasError() || m.ID.ValueString() != "bdom_1" || m.Status.ValueString() != "active" || m.CacheTTLSeconds.ValueInt64() != 3600 {
		t.Fatalf("model = %+v, diags = %v", m, d)
	}

	// Update certificate and cache TTL in place.
	uresp := &resource.UpdateResponse{State: cresp.State}
	(&Resource{api: api}).Update(Ctx, resource.UpdateRequest{
		Plan: Plan(s, map[string]tftypes.Value{
			"id": Str("bdom_1"), "bucket_id": Str("bkt_1"), "hostname": Str("cdn.example.com"),
			"certificate_id": Str("cert_2"), "index_document": Str("index.html"), "error_document": Str(""),
			"spa_mode": tftypes.NewValue(tftypes.Bool, false), "cache_ttl_seconds": Num(600),
			"status": Str("active"), "created_at": Str("2026-11-28T10:00:00Z"), "updated_at": UnknownStr(),
		}),
		State: cresp.State,
	}, uresp)
	if uresp.Diagnostics.HasError() {
		t.Fatal(uresp.Diagnostics)
	}
	if api.lastUpdate == nil || api.lastUpdate.CertificateID == nil || *api.lastUpdate.CertificateID != "cert_2" ||
		api.lastUpdate.IndexDocument != nil || api.lastUpdate.ErrorDocument == nil || *api.lastUpdate.ErrorDocument != "" ||
		api.lastUpdate.SPAMode == nil || *api.lastUpdate.SPAMode || api.lastUpdate.CacheTTLSeconds == nil || *api.lastUpdate.CacheTTLSeconds != 600 {
		t.Fatalf("unexpected patch: %+v", api.lastUpdate)
	}

	// Read drops domain once detached out of band.
	api.domains = nil
	rresp := &resource.ReadResponse{State: uresp.State}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: uresp.State}, rresp)
	if rresp.Diagnostics.HasError() || !IsRemoved(rresp.State) {
		t.Fatalf("expected removal when missing: diags=%v", rresp.Diagnostics)
	}

	// Delete tolerates 404.
	dresp := &resource.DeleteResponse{State: uresp.State}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: uresp.State}, dresp)
	if dresp.Diagnostics.HasError() || api.deletes != 1 {
		t.Fatalf("delete diags=%v deletes=%d", dresp.Diagnostics, api.deletes)
	}

	// ImportState parses <bucket_id>/<domain_id>.
	iresp := &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: "bkt_1/bdom_1"}, iresp)
	var bID, dID types.String
	iresp.State.GetAttribute(Ctx, path.Root("bucket_id"), &bID)
	iresp.State.GetAttribute(Ctx, path.Root("id"), &dID)
	if iresp.Diagnostics.HasError() || bID.ValueString() != "bkt_1" || dID.ValueString() != "bdom_1" {
		t.Fatalf("import = %v / %v, diags = %v", bID, dID, iresp.Diagnostics)
	}
}

func TestReplaceAndInPlaceAttributes(t *testing.T) {
	s := testSchema(t)
	for _, attr := range []string{"bucket_id", "hostname"} {
		if a, ok := s.Attributes[attr].(schema.StringAttribute); !ok || len(a.PlanModifiers) == 0 {
			t.Errorf("%s has no RequiresReplace", attr)
		}
	}
	for _, attr := range []string{"certificate_id", "index_document", "error_document"} {
		if a, ok := s.Attributes[attr].(schema.StringAttribute); !ok || len(a.PlanModifiers) != 0 {
			t.Errorf("%s must change in place", attr)
		}
	}
}
