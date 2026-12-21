package database_test

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/provider"
)

// planned runs the plan Terraform itself asks for, with every plan modifier,
// and returns the attributes that would replace the database.
func planned(t *testing.T, state, config map[string]tftypes.Value) []string {
	t.Helper()
	ctx := context.Background()
	srv, err := providerserver.NewProtocol6WithError(provider.New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	schemas, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	const name = "pantechdynamics_database"
	typ, ok := schemas.ResourceSchemas[name].ValueType().(tftypes.Object)
	if !ok {
		t.Fatal("the database schema is not an object")
	}
	computed := map[string]bool{}
	for _, a := range schemas.ResourceSchemas[name].Block.Attributes {
		computed[a.Name] = a.Computed
	}
	object := func(values ...map[string]tftypes.Value) *tfprotov6.DynamicValue {
		all := map[string]tftypes.Value{}
		for k, at := range typ.AttributeTypes {
			all[k] = tftypes.NewValue(at, nil)
		}
		for _, vs := range values {
			for k, v := range vs {
				all[k] = v
			}
		}
		dv, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, all))
		if err != nil {
			t.Fatal(err)
		}
		return &dv
	}
	// What Terraform proposes: the configuration, and the prior value of a
	// computed attribute that is left out of it.
	proposed := map[string]tftypes.Value{}
	for k, v := range state {
		if _, set := config[k]; !set && computed[k] {
			proposed[k] = v
		}
	}
	resp, err := srv.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: name, PriorState: object(state), Config: object(config), ProposedNewState: object(proposed, config),
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range resp.Diagnostics {
		t.Fatalf("%s: %s", d.Summary, d.Detail)
	}
	var out []string
	for _, p := range resp.RequiresReplace {
		out = append(out, p.String())
	}
	return out
}

func with(base map[string]tftypes.Value, name string, v tftypes.Value) map[string]tftypes.Value {
	out := map[string]tftypes.Value{name: v}
	for k, b := range base {
		if k != name {
			out[k] = b
		}
	}
	return out
}

func TestOnlyAChangedSettingReplacesTheDatabase(t *testing.T) {
	str := func(s string) tftypes.Value { return tftypes.NewValue(tftypes.String, s) }
	num := func(n int64) tftypes.Value { return tftypes.NewValue(tftypes.Number, n) }
	config := map[string]tftypes.Value{
		"name": str("orders"), "engine": str("mysql"), "version": str("8.4"), "plan_slug": str("starter"), "zone_id": str("af-abj-1"),
	}
	state := map[string]tftypes.Value{
		"id": str("db_1"), "admin_username": str("dbadmin"), "desired_state": str("running"), "observed_state": str("running"),
		"storage_gb": num(50), "data_volume_size_gb": num(50), "storage_tier": str("gp_ssd"), "encrypted": tftypes.NewValue(tftypes.Bool, false),
	}
	for k, v := range config {
		state[k] = v
	}

	if got := planned(t, state, with(config, "name", str("orders-2"))); len(got) != 0 {
		t.Errorf("a rename replaces the database because of %v", got)
	}
	if got := planned(t, state, with(config, "auto_pause_minutes", num(60))); len(got) != 0 {
		t.Errorf("auto-pause replaces the database because of %v", got)
	}
	// A setting taken out of the configuration stays as it is.
	if got := planned(t, with(state, "collation", str("utf8mb4_bin")), with(config, "name", str("orders-2"))); len(got) != 0 {
		t.Errorf("a collation left out replaces the database because of %v", got)
	}
	for name, v := range map[string]tftypes.Value{
		"custom_port": num(5544), "charset": str("latin1"), "collation": str("latin1_bin"), "timezone": str("Africa/Lagos"),
		"initial_database_name": str("app"), "storage_tier": str("provisioned_iops"), "provisioned_iops": num(6000),
	} {
		if got := planned(t, state, with(config, name, v)); len(got) != 1 {
			t.Errorf("%s: replaced by %v, want only itself", name, got)
		}
	}
}
