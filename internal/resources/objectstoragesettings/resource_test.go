package objectstoragesettings

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

type fakeAPI struct {
	enabled bool
	blocked *bool
	err     error
	updates []bool
}

func (f *fakeAPI) GetObjectStorageStatus(context.Context) (*client.ObjectStorageStatus, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &client.ObjectStorageStatus{Enabled: f.enabled, BlockPublicAccess: f.blocked}, nil
}

func (f *fakeAPI) UpdateObjectStorageSettings(_ context.Context, block bool) (*client.ObjectStorageSettings, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.updates = append(f.updates, block)
	b := block
	f.blocked = &b
	return &client.ObjectStorageSettings{BlockPublicAccess: block}, nil
}

func testSchema(t *testing.T) schema.Schema { return SchemaOf(t, New()) }

func TestMetadataAndConfigure(t *testing.T) {
	var meta resource.MetadataResponse
	New().Metadata(Ctx, resource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_object_storage_settings" {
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
		t.Fatalf("real client must satisfy settingsAPI: %v", resp.Diagnostics)
	}
}

func TestCreateReadUpdateDeleteAndImport(t *testing.T) {
	s := testSchema(t)
	api := &fakeAPI{enabled: true}

	cresp := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{
		Plan: Plan(s, map[string]tftypes.Value{"id": UnknownStr(), "block_public_access": tftypes.NewValue(tftypes.Bool, true)}),
	}, cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatal(cresp.Diagnostics)
	}
	var m model
	if d := cresp.State.Get(Ctx, &m); d.HasError() || m.ID.ValueString() != settingsID || !m.BlockPublicAccess.ValueBool() {
		t.Fatalf("state = %+v, diags = %v", m, d)
	}

	rresp := &resource.ReadResponse{State: cresp.State}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: cresp.State}, rresp)
	if rresp.Diagnostics.HasError() {
		t.Fatal(rresp.Diagnostics)
	}

	uresp := &resource.UpdateResponse{State: rresp.State}
	(&Resource{api: api}).Update(Ctx, resource.UpdateRequest{
		Plan:  Plan(s, map[string]tftypes.Value{"id": Str(settingsID), "block_public_access": tftypes.NewValue(tftypes.Bool, false)}),
		State: rresp.State,
	}, uresp)
	if uresp.Diagnostics.HasError() {
		t.Fatal(uresp.Diagnostics)
	}
	if d := uresp.State.Get(Ctx, &m); d.HasError() || m.BlockPublicAccess.ValueBool() {
		t.Fatalf("updated state = %+v, diags = %v", m, d)
	}

	dresp := &resource.DeleteResponse{State: uresp.State}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: uresp.State}, dresp)
	if dresp.Diagnostics.HasError() || dresp.Diagnostics.WarningsCount() != 1 || len(api.updates) != 2 {
		t.Fatalf("delete diags = %v, updates = %v", dresp.Diagnostics, api.updates)
	}

	iresp := &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: settingsID}, iresp)
	var gotID types.String
	iresp.State.GetAttribute(Ctx, path.Root("id"), &gotID)
	if iresp.Diagnostics.HasError() || gotID.ValueString() != settingsID {
		t.Fatalf("import id = %v, diags = %v", gotID, iresp.Diagnostics)
	}
}

func TestReadErrorsWhenDisabledOrUnknown(t *testing.T) {
	s := testSchema(t)
	st := State(s, map[string]tftypes.Value{"id": Str(settingsID), "block_public_access": tftypes.NewValue(tftypes.Bool, true)})

	rresp := &resource.ReadResponse{State: st}
	(&Resource{api: &fakeAPI{enabled: false}}).Read(Ctx, resource.ReadRequest{State: st}, rresp)
	if !strings.Contains(ErrorText(rresp.Diagnostics), "closed beta") {
		t.Fatalf("expected closed beta error, got %q", ErrorText(rresp.Diagnostics))
	}

	rresp2 := &resource.ReadResponse{State: st}
	(&Resource{api: &fakeAPI{enabled: true, blocked: nil}}).Read(Ctx, resource.ReadRequest{State: st}, rresp2)
	if !strings.Contains(ErrorText(rresp2.Diagnostics), "block_public_access") {
		t.Fatalf("expected missing block_public_access error, got %q", ErrorText(rresp2.Diagnostics))
	}
}
