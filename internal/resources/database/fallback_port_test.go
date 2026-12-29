package database

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"

	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

// A MySQL or MariaDB database reached by its hostname keeps 3306 and shows
// its own port as fallback_port; without one the attribute is null.
func TestFallbackPortIsReadFromTheAPI(t *testing.T) {
	s := testSchema(t)
	read := func(api *fakeAPI) model {
		t.Helper()
		resp := &resource.ReadResponse{State: stateFor(s, "running", Num(1))}
		(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: stateFor(s, "running", Num(1))}, resp)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		return getModel(t, resp.State)
	}
	if m := read(seeded("running")); !m.FallbackPort.IsNull() {
		t.Fatalf("fallback_port = %v, want null", m.FallbackPort)
	}
	api := seeded("running")
	api.dbs[0].Engine, api.dbs[0].Port, api.dbs[0].FallbackPort = "mysql", 3306, ptr(int64(3310))
	if m := read(api); m.Port.ValueInt64() != 3306 || m.FallbackPort.ValueInt64() != 3310 {
		t.Fatalf("port = %v, fallback_port = %v", m.Port, m.FallbackPort)
	}
}
