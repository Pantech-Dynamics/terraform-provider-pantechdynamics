package resourcemap

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

var ctx = context.Background()

type fakeAPI struct {
	m   *client.ResourceMap
	err error
}

func (f *fakeAPI) GetResourceMap(context.Context) (*client.ResourceMap, error) { return f.m, f.err }

func read(t *testing.T, api resourceMapAPI) (model, datasource.ReadResponse) {
	t.Helper()
	ds := &DataSource{api: api}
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
	ds.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}, &resp)
	var m model
	if !resp.Diagnostics.HasError() {
		if d := resp.State.Get(ctx, &m); d.HasError() {
			t.Fatalf("state.Get = %v", d)
		}
	}
	return m, resp
}

func TestMetadata(t *testing.T) {
	var meta datasource.MetadataResponse
	New().Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_resource_map" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}
	c, _ := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	ds := &DataSource{}
	var resp datasource.ConfigureResponse
	ds.Configure(ctx, datasource.ConfigureRequest{ProviderData: c}, &resp)
	if resp.Diagnostics.HasError() || ds.api == nil {
		t.Fatalf("real client must satisfy resourceMapAPI: %v", resp.Diagnostics)
	}
}

func TestRead(t *testing.T) {
	zone := "lagos-1"
	sent, back := int64(1048576), int64(2048)
	m, resp := read(t, &fakeAPI{m: &client.ResourceMap{
		Nodes: []client.ResourceMapNode{
			{ID: "vm_1", Kind: "instance", Name: "web-1", Status: "running", Zone: &zone, MonthlyCost: &client.Money{AmountMinor: 412345, Currency: "NGN"}},
			{ID: "bkt_1", Kind: "bucket", Name: "assets", Status: "active"},
		},
		Edges: []client.ResourceMapEdge{
			{From: "vol_1", To: "vm_1", Kind: "attached_to", HowKnown: "configured"},
			{From: "vm_1", To: "vm_2", Kind: "traffic", HowKnown: "measured", BytesFromTo: &sent, BytesToFrom: &back},
		},
		Partial: []string{"function"},
	}})
	if resp.Diagnostics.HasError() {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
	if m.ID.ValueString() != "resource_map" || len(m.Nodes) != 2 || m.Nodes[0].MonthlyCost == nil || m.Nodes[0].MonthlyCost.AmountMinor.ValueInt64() != 412345 {
		t.Fatalf("model = %+v", m)
	}
	if !m.Nodes[1].Zone.IsNull() || m.Nodes[1].MonthlyCost != nil {
		t.Fatalf("bucket = %+v", m.Nodes[1])
	}
	if e := m.Edges[0]; !e.BytesFromTo.IsNull() || e.HowKnown.ValueString() != "configured" {
		t.Fatalf("configured edge = %+v", e)
	}
	if e := m.Edges[1]; e.BytesFromTo.ValueInt64() != sent || e.BytesToFrom.ValueInt64() != back {
		t.Fatalf("measured edge = %+v", e)
	}
	if len(m.Partial) != 1 || m.Partial[0] != "function" {
		t.Fatalf("partial = %v", m.Partial)
	}
}

func TestReadEmptyAndErrors(t *testing.T) {
	m, resp := read(t, &fakeAPI{m: &client.ResourceMap{}})
	if resp.Diagnostics.HasError() || m.Nodes == nil || m.Edges == nil || m.Partial == nil {
		t.Fatalf("an empty map must be empty lists: %+v %v", m, resp.Diagnostics)
	}
	_, resp = read(t, &fakeAPI{err: fmt.Errorf("getting the resource map: %w", &client.APIError{Status: 403, Code: "ACCESS_DENIED", RequestID: "req_1"})})
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "instances:Read") {
		t.Fatalf("diagnostics = %v", resp.Diagnostics)
	}
}
