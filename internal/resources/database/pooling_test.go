package database

import (
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

// Pooling is not part of the create request: it is turned on once the
// database runs, because the pooler serves the certificate it gets then.
func TestCreateTurnsPoolingOnOnceRunning(t *testing.T) {
	api := &fakeAPI{}
	a := args("running", cidrSet())
	a["pooling_enabled"] = boolVal(true)
	a["pool_mode"] = Str("session")
	resp := create(t, api, a)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if !slices.Equal(api.actionOrder, []string{"create", "pooling"}) {
		t.Fatalf("actions = %v", api.actionOrder)
	}
	if got := api.poolings[0]; !got.Enabled || got.PoolMode != "session" || got.PoolSize != 0 {
		t.Fatalf("pooling sent = %+v", got)
	}
	if m := getModel(t, resp.State); !m.PoolingEnabled.ValueBool() || m.PooledPort.ValueInt64() != 6432 || m.PoolMode.ValueString() != "session" {
		t.Fatalf("model = %+v", m)
	}
}

func TestCreateWithoutPoolingSendsNone(t *testing.T) {
	api := &fakeAPI{}
	if resp := create(t, api, args("running", cidrSet())); resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(api.poolings) != 0 {
		t.Fatalf("poolings = %v", api.poolings)
	}
}

func TestUpdateChangesPoolingInPlace(t *testing.T) {
	t.Run("turned on, and nothing else is touched", func(t *testing.T) {
		api := seeded("running")
		a := args("running", cidrSet("10.0.0.0/16"))
		a["pooling_enabled"] = boolVal(true)
		a["pool_size"] = Num(40)
		resp := update(t, api, stateFor(testSchema(t), "running", Num(1)), a, Num(1), testPassword)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if !slices.Equal(api.actionOrder, []string{"pooling"}) || api.poolings[0].PoolSize != 40 || !api.poolings[0].Enabled {
			t.Fatalf("actions = %v, poolings = %+v", api.actionOrder, api.poolings)
		}
	})

	t.Run("a stopped database is started for it and stopped again", func(t *testing.T) {
		api := seeded("stopped")
		a := args("stopped", cidrSet("10.0.0.0/16"))
		a["pooling_enabled"] = boolVal(true)
		resp := update(t, api, stateFor(testSchema(t), "stopped", Num(1)), a, Num(1), testPassword)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if !slices.Equal(api.actionOrder, []string{"start", "pooling", "stop"}) {
			t.Fatalf("actions = %v", api.actionOrder)
		}
	})

	t.Run("turned off", func(t *testing.T) {
		api := seeded("running")
		api.dbs[0].PoolingEnabled, api.dbs[0].PoolMode, api.dbs[0].PoolSize, api.dbs[0].PooledPort = true, "transaction", 25, ptr(int64(6432))
		s := testSchema(t)
		st := stateFor(s, "running", Num(1))
		st.Raw = withValue(st.Raw, "pooling_enabled", boolVal(true))
		a := args("running", cidrSet("10.0.0.0/16"))
		a["pooling_enabled"] = boolVal(false)
		resp := update(t, api, st, a, Num(1), testPassword)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if len(api.poolings) != 1 || api.poolings[0].Enabled {
			t.Fatalf("poolings = %+v", api.poolings)
		}
		if m := getModel(t, resp.State); m.PoolingEnabled.ValueBool() || !m.PooledPort.IsNull() {
			t.Fatalf("model = %+v", m)
		}
	})

	t.Run("left alone when the configuration does not say", func(t *testing.T) {
		api := seeded("running")
		a := args("running", cidrSet("10.0.0.0/16"))
		a["name"] = Str("renamed")
		if resp := update(t, api, stateFor(testSchema(t), "running", Num(1)), a, Num(1), testPassword); resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		if len(api.poolings) != 0 {
			t.Fatalf("poolings = %+v", api.poolings)
		}
	})
}

func boolVal(v bool) tftypes.Value { return tftypes.NewValue(tftypes.Bool, v) }

func TestPoolModeAndSizeAreValidated(t *testing.T) {
	s := testSchema(t)
	mode, okMode := s.Attributes["pool_mode"].(schema.StringAttribute)
	size, okSize := s.Attributes["pool_size"].(schema.Int64Attribute)
	if !okMode || !okSize || len(mode.Validators) == 0 || len(size.Validators) == 0 {
		t.Fatal("pool_mode and pool_size must be validated at plan time")
	}
}
