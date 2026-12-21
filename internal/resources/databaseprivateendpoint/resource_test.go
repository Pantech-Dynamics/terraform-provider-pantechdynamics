package databaseprivateendpoint

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

func wait(ctx context.Context, done client.DoneCheck) error {
	for {
		if ok, err := done(ctx); ok || err != nil {
			return err
		}
	}
}

type fakeAPI struct {
	e     *client.DatabasePrivateEndpoint
	reads int
}

func (f *fakeAPI) GetDatabasePrivateEndpoint(context.Context, string, string) (*client.DatabasePrivateEndpoint, error) {
	if f.e == nil {
		return nil, client.ErrNotFound
	}
	if f.reads++; f.reads == 2 {
		host, ip := "db-x-private-1.example.com", "10.78.1.5"
		f.e.Status, f.e.Hostname, f.e.PrivateIP = "active", &host, &ip
	}
	e := *f.e
	if e.Status == "deleting" {
		f.e = nil
	}
	return &e, nil
}

func (f *fakeAPI) CreateDatabasePrivateEndpoint(_ context.Context, db, subnet string) (*client.DatabasePrivateEndpoint, error) {
	f.e = &client.DatabasePrivateEndpoint{ID: "dbpe_1", DatabaseID: db, SubnetID: subnet, Status: "creating"}
	e := *f.e
	return &e, nil
}

func (f *fakeAPI) DeleteDatabasePrivateEndpoint(context.Context, string, string) error {
	f.e.Status = "deleting"
	return nil
}

func (f *fakeAPI) WaitUntil(ctx context.Context, _ string, done client.DoneCheck) error {
	return wait(ctx, done)
}

// Create waits for the hostname; Delete waits until the endpoint is gone.
func TestEndpointLifecycle(t *testing.T) {
	s, f := SchemaOf(t, New()), &fakeAPI{}
	r := &Resource{api: f}
	plan := Plan(s, map[string]tftypes.Value{"database_id": Str("db_1"), "subnet_id": Str("snet_b"), "id": UnknownStr(), "hostname": UnknownStr(), "private_ip": UnknownStr(), "created_at": UnknownStr()})
	cr := &resource.CreateResponse{State: EmptyState(s)}
	r.Create(Ctx, resource.CreateRequest{Plan: plan}, cr)
	var m model
	if d := cr.State.Get(Ctx, &m); d.HasError() || cr.Diagnostics.HasError() || m.Hostname.ValueString() != "db-x-private-1.example.com" || m.PrivateIP.ValueString() != "10.78.1.5" {
		t.Fatalf("state %+v %v", m, cr.Diagnostics)
	}
	dr := &resource.DeleteResponse{State: cr.State}
	r.Delete(Ctx, resource.DeleteRequest{State: cr.State}, dr)
	if dr.Diagnostics.HasError() || f.e != nil {
		t.Fatalf("not deleted: %+v %v", f.e, dr.Diagnostics)
	}
	rr := &resource.ReadResponse{State: cr.State}
	r.Read(Ctx, resource.ReadRequest{State: cr.State}, rr)
	if !IsRemoved(rr.State) {
		t.Fatal("a deleted endpoint must leave state")
	}
}
