package objectstoragekey

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

type fakeAPI struct {
	keys       []client.ObjectStorageKey
	createErr  error
	lastCreate client.CreateObjectStorageKeyRequest
	deletes    int
}

func (f *fakeAPI) CreateObjectStorageKey(_ context.Context, req client.CreateObjectStorageKeyRequest) (*client.ObjectStorageKeyWithSecret, error) {
	f.lastCreate = req
	if f.createErr != nil {
		return nil, f.createErr
	}
	buckets := req.Buckets
	if buckets == nil {
		buckets = []string{} // the API answers [] for "every bucket"
	}
	prefixes := req.Prefixes
	if prefixes == nil {
		prefixes = []string{} // the API answers [] for "every object"
	}
	perms := req.Permissions
	if perms == "" {
		perms = client.ObjectStoragePermReadWrite
		if req.ReadOnly {
			perms = client.ObjectStoragePermReadOnly
		}
	}
	created := time.Date(2026, 11, 20, 9, 0, 0, 123000000, time.UTC)
	k := client.ObjectStorageKey{
		ID:          "osk_1",
		Name:        req.Name,
		Region:      "af-abj",
		AccessKeyID: "AK1",
		ReadOnly:    perms == client.ObjectStoragePermReadOnly,
		Permissions: perms,
		Buckets:     buckets,
		Prefixes:    prefixes,
		ExpiresAt:   req.ExpiresAt,
		CreatedAt:   &created,
	}
	f.keys = append(f.keys, k)
	return &client.ObjectStorageKeyWithSecret{ObjectStorageKey: k, SecretAccessKey: "s3cr3t", Endpoint: "https://s3.af-abj.pantechdynamics.com"}, nil
}

func (f *fakeAPI) ListObjectStorageKeys(context.Context) ([]client.ObjectStorageKey, error) {
	return f.keys, nil
}

func (f *fakeAPI) DeleteObjectStorageKey(_ context.Context, id string) error {
	f.deletes++
	for i, k := range f.keys {
		if k.ID == id {
			f.keys = append(f.keys[:i], f.keys[i+1:]...)
			return nil
		}
	}
	return &client.APIError{Status: 404, Code: client.CodeObjectStorageKeyNotFound}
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

func create(t *testing.T, api *fakeAPI, overrides map[string]tftypes.Value) *resource.CreateResponse {
	t.Helper()
	s := testSchema(t)
	vals := map[string]tftypes.Value{
		"id": UnknownStr(), "name": Str("app"), "region": UnknownStr(),
		"read_only": tftypes.NewValue(tftypes.Bool, true), "permissions": Str(client.ObjectStoragePermReadOnly),
		"buckets": strSet(), "prefixes": strSet(), "expires_at": tftypes.NewValue(tftypes.String, nil),
		"access_key_id": UnknownStr(), "secret_access_key": UnknownStr(), "endpoint": UnknownStr(), "created_at": UnknownStr(),
	}
	for k, v := range overrides {
		vals[k] = v
	}
	plan := Plan(s, vals)
	resp := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{Plan: plan}, resp)
	return resp
}

func getModel(t *testing.T, st tfsdk.State) model {
	t.Helper()
	var m model
	if d := st.Get(Ctx, &m); d.HasError() {
		t.Fatalf("reading state: %v", d)
	}
	return m
}

func TestCreateKeepsTheSecret(t *testing.T) {
	api := &fakeAPI{}
	resp := create(t, api, nil)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	m := getModel(t, resp.State)
	if m.SecretAccessKey.ValueString() != "s3cr3t" || m.AccessKeyID.ValueString() != "AK1" || m.Endpoint.ValueString() == "" ||
		m.Region.ValueString() != "af-abj" || !m.Buckets.IsNull() || !m.Prefixes.IsNull() || !m.ExpiresAt.IsNull() ||
		m.Permissions.ValueString() != client.ObjectStoragePermReadOnly || !m.ReadOnly.ValueBool() ||
		m.CreatedAt.ValueString() != "2026-11-20T09:00:00Z" {
		t.Fatalf("model = %+v", m)
	}
	if api.lastCreate.Buckets != nil || !api.lastCreate.ReadOnly || api.lastCreate.Permissions != client.ObjectStoragePermReadOnly || api.lastCreate.Region != "" {
		t.Fatalf("sent %+v", api.lastCreate)
	}
}

func TestCreateScopedKeyWithPermissionsPrefixesAndExpiry(t *testing.T) {
	api := &fakeAPI{}
	resp := create(t, api, map[string]tftypes.Value{
		"read_only":   tftypes.NewValue(tftypes.Bool, false),
		"permissions": Str(client.ObjectStoragePermWriteOnly),
		"buckets":     strSet("logs", "uploads"),
		"prefixes":    strSet("incoming/", "tmp/"),
		"expires_at":  Str("2027-01-01T00:00:00Z"),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	m := getModel(t, resp.State)
	if m.Permissions.ValueString() != client.ObjectStoragePermWriteOnly || m.ReadOnly.ValueBool() ||
		len(m.Buckets.Elements()) != 2 || len(m.Prefixes.Elements()) != 2 ||
		m.ExpiresAt.ValueString() != "2027-01-01T00:00:00Z" {
		t.Fatalf("model = %+v", m)
	}
	if api.lastCreate.ReadOnly || api.lastCreate.Permissions != client.ObjectStoragePermWriteOnly ||
		strings.Join(api.lastCreate.Buckets, ",") != "logs,uploads" ||
		strings.Join(api.lastCreate.Prefixes, ",") != "incoming/,tmp/" ||
		api.lastCreate.ExpiresAt == nil || *api.lastCreate.ExpiresAt != "2027-01-01T00:00:00Z" {
		t.Fatalf("sent %+v", api.lastCreate)
	}
}

func TestValidateConfigRejectsConflictingReadOnlyAndPermissions(t *testing.T) {
	s := testSchema(t)
	tests := []struct {
		name    string
		set     map[string]tftypes.Value
		wantErr bool
	}{
		{"read_only true alone", map[string]tftypes.Value{"name": Str("a"), "read_only": tftypes.NewValue(tftypes.Bool, true)}, false},
		{"permissions write_only alone", map[string]tftypes.Value{"name": Str("a"), "permissions": Str("write_only")}, false},
		{"both read_only", map[string]tftypes.Value{"name": Str("a"), "read_only": tftypes.NewValue(tftypes.Bool, true), "permissions": Str("read_only")}, false},
		{"read_only true with write_only", map[string]tftypes.Value{"name": Str("a"), "read_only": tftypes.NewValue(tftypes.Bool, true), "permissions": Str("write_only")}, true},
		{"read_only false with read_only", map[string]tftypes.Value{"name": Str("a"), "read_only": tftypes.NewValue(tftypes.Bool, false), "permissions": Str("read_only")}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var resp resource.ValidateConfigResponse
			(&Resource{}).ValidateConfig(Ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: Object(s, tt.set)}}, &resp)
			if resp.Diagnostics.HasError() != tt.wantErr {
				t.Fatalf("diags = %s, wantErr = %v", ErrorText(resp.Diagnostics), tt.wantErr)
			}
		})
	}
}

func TestModifyPlanResolvesPermissionsAndReplacesOnChange(t *testing.T) {
	s := testSchema(t)

	// Legacy config with read_only = true resolves permissions = "read_only".
	cfgVals := map[string]tftypes.Value{"name": Str("reader"), "read_only": tftypes.NewValue(tftypes.Bool, true)}
	resp := &resource.ModifyPlanResponse{Plan: Plan(s, cfgVals)}
	(&Resource{}).ModifyPlan(Ctx, resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: s, Raw: Object(s, cfgVals)},
		Plan:   Plan(s, cfgVals),
		State:  EmptyState(s),
	}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var pm model
	if d := resp.Plan.Get(Ctx, &pm); d.HasError() {
		t.Fatal(d)
	}
	if !pm.ReadOnly.ValueBool() || pm.Permissions.ValueString() != client.ObjectStoragePermReadOnly {
		t.Fatalf("plan = %+v", pm)
	}

	// Migrating from read_only = true to permissions = "read_only" does not replace.
	api := &fakeAPI{}
	st := create(t, api, nil).State
	migCfg := map[string]tftypes.Value{"name": Str("app"), "permissions": Str(client.ObjectStoragePermReadOnly)}
	migResp := &resource.ModifyPlanResponse{Plan: Plan(s, migCfg)}
	(&Resource{}).ModifyPlan(Ctx, resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: s, Raw: Object(s, migCfg)},
		Plan:   Plan(s, migCfg),
		State:  st,
	}, migResp)
	if migResp.Diagnostics.HasError() || len(migResp.RequiresReplace) != 0 {
		t.Fatalf("diags=%v replace=%v", migResp.Diagnostics, migResp.RequiresReplace)
	}

	// Switching to write_only triggers replace.
	chgCfg := map[string]tftypes.Value{"name": Str("app"), "permissions": Str(client.ObjectStoragePermWriteOnly)}
	chgResp := &resource.ModifyPlanResponse{Plan: Plan(s, chgCfg)}
	(&Resource{}).ModifyPlan(Ctx, resource.ModifyPlanRequest{
		Config: tfsdk.Config{Schema: s, Raw: Object(s, chgCfg)},
		Plan:   Plan(s, chgCfg),
		State:  st,
	}, chgResp)
	if chgResp.Diagnostics.HasError() || len(chgResp.RequiresReplace) == 0 {
		t.Fatalf("expected replace: diags=%v replace=%v", chgResp.Diagnostics, chgResp.RequiresReplace)
	}
}

func TestCreateRefusalIsExplained(t *testing.T) {
	api := &fakeAPI{createErr: &client.APIError{Status: 403, Code: client.CodeObjectStorageNotEnabled}}
	resp := create(t, api, nil)
	if !strings.Contains(ErrorText(resp.Diagnostics), "closed beta") || !IsRemoved(resp.State) {
		t.Fatalf("diagnostics = %q", ErrorText(resp.Diagnostics))
	}
}

func TestReadKeepsTheSecretAndDropsARevokedKey(t *testing.T) {
	api := &fakeAPI{}
	st := create(t, api, nil).State
	resp := &resource.ReadResponse{State: st}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: st}, resp)
	if m := getModel(t, resp.State); m.SecretAccessKey.ValueString() != "s3cr3t" || m.Endpoint.IsNull() {
		t.Fatalf("model = %+v", m)
	}
	api.keys = nil
	resp = &resource.ReadResponse{State: st}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: st}, resp)
	if resp.Diagnostics.HasError() || !IsRemoved(resp.State) {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
}

func TestDeleteRevokesAndToleratesAGoneKey(t *testing.T) {
	api := &fakeAPI{}
	st := create(t, api, nil).State
	for range 2 {
		resp := &resource.DeleteResponse{State: st}
		(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: st}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
	}
	if api.deletes != 2 || len(api.keys) != 0 {
		t.Fatalf("deletes = %d, keys = %v", api.deletes, api.keys)
	}
}

func TestImportWarnsTheSecretIsNotImported(t *testing.T) {
	s := testSchema(t)
	resp := &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: "osk_1"}, resp)
	if resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 1 {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
	resp = &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: "bkt_1"}, resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("a wrong prefix must be refused")
	}
}

func TestEveryArgumentReplacesTheKey(t *testing.T) {
	s := testSchema(t)
	for _, attr := range []string{"name", "permissions", "expires_at"} {
		if a, ok := s.Attributes[attr].(schema.StringAttribute); !ok || len(a.PlanModifiers) == 0 {
			t.Errorf("%s has no RequiresReplace", attr)
		}
	}
	if a, ok := s.Attributes["read_only"].(schema.BoolAttribute); !ok || len(a.PlanModifiers) == 0 {
		t.Error("read_only has no RequiresReplace")
	}
	for _, attr := range []string{"buckets", "prefixes"} {
		if a, ok := s.Attributes[attr].(schema.SetAttribute); !ok || len(a.PlanModifiers) == 0 {
			t.Errorf("%s has no RequiresReplace", attr)
		}
	}
	if a, ok := s.Attributes["secret_access_key"].(schema.StringAttribute); !ok || !a.Sensitive {
		t.Error("secret_access_key must be sensitive")
	}
}
