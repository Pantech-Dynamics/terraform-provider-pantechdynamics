package instanceaccess

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

var ctx = context.Background()

type fakeAPI struct {
	items map[string]client.InstanceAccess
	err   error
}

func (f *fakeAPI) GetInstanceAccess(_ context.Context, instanceID string) (*client.InstanceAccess, error) {
	if f.err != nil {
		return nil, f.err
	}
	if item, ok := f.items[instanceID]; ok {
		return &item, nil
	}
	return nil, fmt.Errorf("getting access sources: %w", &client.APIError{Status: 404, Code: "RESOURCE_NOT_FOUND", RequestID: "req_1"})
}

func ptr(s string) *string { return &s }

func stamp(day, h int) *time.Time {
	t := time.Date(2026, 11, day, h, 0, 0, 0, time.UTC)
	return &t
}

func read(t *testing.T, ds datasource.DataSource, instanceID string) datasource.ReadResponse {
	t.Helper()
	var sresp datasource.SchemaResponse
	ds.Schema(ctx, datasource.SchemaRequest{}, &sresp)
	if d := sresp.Schema.ValidateImplementation(ctx); d.HasError() {
		t.Fatalf("schema invalid: %v", d)
	}
	typ, ok := sresp.Schema.Type().TerraformType(ctx).(tftypes.Object)
	if !ok {
		t.Fatal("schema is not an object")
	}
	vals := map[string]tftypes.Value{}
	for name, at := range typ.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	vals["instance_id"] = tftypes.NewValue(tftypes.String, instanceID)
	cfg := tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, vals)}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
	ds.Read(ctx, datasource.ReadRequest{Config: cfg}, &resp)
	return resp
}

func TestMetadataAndConfigure(t *testing.T) {
	var meta datasource.MetadataResponse
	New().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_instance_access" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}

	var bad datasource.ConfigureResponse
	(&DataSource{}).Configure(ctx, datasource.ConfigureRequest{ProviderData: 123}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Fatal("wrong provider data must error")
	}

	c, err := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	if err != nil {
		t.Fatal(err)
	}
	ds := &DataSource{}
	var ok datasource.ConfigureResponse
	ds.Configure(ctx, datasource.ConfigureRequest{ProviderData: c}, &ok)
	if ok.Diagnostics.HasError() || ds.api == nil {
		t.Fatalf("real client must satisfy instanceAccessAPI: %v", ok.Diagnostics)
	}
}

func TestRead(t *testing.T) {
	t.Run("maps the window and every source", func(t *testing.T) {
		api := &fakeAPI{items: map[string]client.InstanceAccess{
			"vm_1": {
				WindowDays: 7,
				Available:  true,
				Since:      stamp(24, 13),
				Until:      stamp(30, 13),
				Sources: []client.AccessSource{
					{IP: "203.0.113.24", Port: 22, Service: client.AccessServiceSSH, Count: 412, FirstSeen: stamp(24, 14), LastSeen: stamp(30, 12), Country: ptr("NG"), Network: ptr("Example Networks")},
					{IP: "198.51.100.7", Port: 3389, Service: client.AccessServiceRDP, Count: 3, FirstSeen: stamp(29, 9), LastSeen: stamp(29, 9)},
				},
			},
		}}

		resp := read(t, &DataSource{api: api}, "vm_1")
		if resp.Diagnostics.HasError() {
			t.Fatalf("diagnostics = %v", resp.Diagnostics)
		}
		var m model
		if d := resp.State.Get(ctx, &m); d.HasError() {
			t.Fatalf("state.Get = %v", d)
		}
		if m.ID.ValueString() != "vm_1" || m.InstanceID.ValueString() != "vm_1" || m.WindowDays.ValueInt64() != 7 || !m.Available.ValueBool() ||
			m.Since.ValueString() != "2026-11-24T13:00:00Z" || m.Until.ValueString() != "2026-11-30T13:00:00Z" {
			t.Fatalf("model = %+v", m)
		}
		if len(m.Sources) != 2 {
			t.Fatalf("sources = %+v", m.Sources)
		}
		ssh, rdp := m.Sources[0], m.Sources[1]
		if ssh.IP.ValueString() != "203.0.113.24" || ssh.Port.ValueInt64() != 22 || ssh.Service.ValueString() != "ssh" || ssh.Count.ValueInt64() != 412 ||
			ssh.FirstSeen.ValueString() != "2026-11-24T14:00:00Z" || ssh.LastSeen.ValueString() != "2026-11-30T12:00:00Z" ||
			ssh.Country.ValueString() != "NG" || ssh.Network.ValueString() != "Example Networks" {
			t.Fatalf("ssh = %+v", ssh)
		}
		if rdp.Service.ValueString() != "rdp" || rdp.Port.ValueInt64() != 3389 || !rdp.Country.IsNull() || !rdp.Network.IsNull() {
			t.Fatalf("rdp = %+v", rdp)
		}
	})

	t.Run("not collected is an empty list, not an error", func(t *testing.T) {
		api := &fakeAPI{items: map[string]client.InstanceAccess{"vm_2": {WindowDays: 7}}}
		resp := read(t, &DataSource{api: api}, "vm_2")
		if resp.Diagnostics.HasError() {
			t.Fatalf("diagnostics = %v", resp.Diagnostics)
		}
		var m model
		if d := resp.State.Get(ctx, &m); d.HasError() {
			t.Fatalf("state.Get = %v", d)
		}
		if m.Available.ValueBool() || !m.Since.IsNull() || !m.Until.IsNull() || m.Sources == nil || len(m.Sources) != 0 {
			t.Fatalf("model = %+v", m)
		}
	})

	t.Run("not found gives hint", func(t *testing.T) {
		resp := read(t, &DataSource{api: &fakeAPI{items: map[string]client.InstanceAccess{}}}, "vm_9")
		if !resp.Diagnostics.HasError() {
			t.Fatal("expected error")
		}
		detail := resp.Diagnostics.Errors()[0].Detail()
		if !strings.Contains(detail, "No instance with this id") || !strings.Contains(detail, "req_1") {
			t.Fatalf("detail = %q", detail)
		}
	})

	t.Run("forbidden gives hint", func(t *testing.T) {
		api := &fakeAPI{err: fmt.Errorf("getting access sources: %w", &client.APIError{Status: 403, Code: "FORBIDDEN", RequestID: "req_2"})}
		resp := read(t, &DataSource{api: api}, "vm_1")
		if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "instances:Read") {
			t.Fatalf("diagnostics = %v", resp.Diagnostics)
		}
	})
}
