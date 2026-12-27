package database

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

func valkeyArgs(policy tftypes.Value) map[string]tftypes.Value {
	a := args("running", cidrSet("10.0.0.0/16"))
	a["engine"], a["version"] = Str("valkey"), Str("8")
	a["eviction_policy"] = policy
	a["connection_uri"] = UnknownStr()
	return a
}

func TestCreateValkeySendsTheEvictionPolicyAndReadsTheURI(t *testing.T) {
	api := &fakeAPI{}
	resp := create(t, api, valkeyArgs(Str("allkeys-lru")))
	if resp.Diagnostics.HasError() {
		t.Fatal(ErrorText(resp.Diagnostics))
	}
	if api.lastCreate.Engine != "valkey" || api.lastCreate.EvictionPolicy != "allkeys-lru" {
		t.Fatalf("create = %+v", api.lastCreate)
	}
	m := getModel(t, resp.State)
	if m.EvictionPolicy.ValueString() != "allkeys-lru" || !strings.HasPrefix(m.ConnectionURI.ValueString(), "rediss://dbadmin@") {
		t.Fatalf("eviction = %v, uri = %v", m.EvictionPolicy, m.ConnectionURI)
	}
	if strings.Contains(m.ConnectionURI.ValueString(), testPassword) {
		t.Fatal("connection_uri must never carry the password")
	}
}

func TestCreateValkeyWithoutAPolicyGetsTheDefault(t *testing.T) {
	api := &fakeAPI{}
	resp := create(t, api, valkeyArgs(UnknownStr()))
	if resp.Diagnostics.HasError() {
		t.Fatal(ErrorText(resp.Diagnostics))
	}
	if api.lastCreate.EvictionPolicy != "" {
		t.Fatalf("an unset policy must be left to the API, got %q", api.lastCreate.EvictionPolicy)
	}
	if m := getModel(t, resp.State); m.EvictionPolicy.ValueString() != "noeviction" {
		t.Fatalf("eviction = %v", m.EvictionPolicy)
	}
}

func TestEvictionPolicyChangesInPlace(t *testing.T) {
	api := &fakeAPI{}
	created := create(t, api, valkeyArgs(Str("noeviction")))
	if created.Diagnostics.HasError() {
		t.Fatal(ErrorText(created.Diagnostics))
	}
	resp := update(t, api, created.State, valkeyArgs(Str("allkeys-lfu")), tftypes.NewValue(tftypes.Number, nil), testPassword)
	if resp.Diagnostics.HasError() {
		t.Fatal(ErrorText(resp.Diagnostics))
	}
	if api.creates != 1 || getModel(t, resp.State).EvictionPolicy.ValueString() != "allkeys-lfu" {
		t.Fatalf("creates = %d, state = %v", api.creates, getModel(t, resp.State).EvictionPolicy)
	}
}

func TestEvictionPolicyIsRefusedOnASQLEngineAndValidated(t *testing.T) {
	s := testSchema(t)
	a := args("running", cidrSet("10.0.0.0/16"))
	a["eviction_policy"] = Str("allkeys-lru")
	resp := &resource.ValidateConfigResponse{}
	(&Resource{}).ValidateConfig(Ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: Object(s, a)}}, resp)
	if !strings.Contains(ErrorText(resp.Diagnostics), "eviction_policy is for Valkey only") {
		t.Fatalf("diagnostics = %s", ErrorText(resp.Diagnostics))
	}
	a = valkeyArgs(Str("allkeys-lru"))
	resp = &resource.ValidateConfigResponse{}
	(&Resource{}).ValidateConfig(Ctx, resource.ValidateConfigRequest{Config: tfsdk.Config{Schema: s, Raw: Object(s, a)}}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(ErrorText(resp.Diagnostics))
	}
}
