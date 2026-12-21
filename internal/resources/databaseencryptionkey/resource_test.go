package databaseencryptionkey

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
	key    *client.DatabaseEncryptionKey
	inUse  bool
	states []string
}

func (f *fakeAPI) GetDatabaseEncryptionKey(context.Context, string) (*client.DatabaseEncryptionKey, error) {
	if f.key == nil {
		return nil, client.ErrNotFound
	}
	k := *f.key
	f.key.Status = map[string]string{"creating": "active", "enabling": "active", "disabling": "disabled"}[k.Status]
	if f.key.Status == "" {
		f.key.Status = k.Status
	}
	return &k, nil
}

func (f *fakeAPI) CreateDatabaseEncryptionKey(_ context.Context, name string) (*client.DatabaseEncryptionKey, error) {
	f.key = &client.DatabaseEncryptionKey{ID: "ek_1", Name: name, Status: "creating"}
	k := *f.key
	return &k, nil
}

func (f *fakeAPI) SetDatabaseEncryptionKeyEnabled(_ context.Context, _ string, on bool) error {
	f.key.Status = map[bool]string{true: "enabling", false: "disabling"}[on]
	f.states = append(f.states, f.key.Status)
	return nil
}

func (f *fakeAPI) DeleteDatabaseEncryptionKey(context.Context, string) error {
	if f.inUse {
		return &client.APIError{Status: 409, Code: "ENCRYPTION_KEY_IN_USE"}
	}
	f.key = nil
	return nil
}

func (f *fakeAPI) WaitUntil(ctx context.Context, _ string, done client.DoneCheck) error {
	return wait(ctx, done)
}

// The key is ready after Create, changes in place, and a delete that is
// refused leaves it enabled.
func TestKeyLifecycle(t *testing.T) {
	s, f := SchemaOf(t, New()), &fakeAPI{}
	r := &Resource{api: f}
	values := func(enabled bool, id tftypes.Value) map[string]tftypes.Value {
		return map[string]tftypes.Value{"id": id, "name": Str("payroll"), "enabled": tftypes.NewValue(tftypes.Bool, enabled), "created_at": UnknownStr()}
	}
	cr := &resource.CreateResponse{State: EmptyState(s)}
	r.Create(Ctx, resource.CreateRequest{Plan: Plan(s, values(true, UnknownStr()))}, cr)
	var m model
	if d := cr.State.Get(Ctx, &m); d.HasError() || cr.Diagnostics.HasError() || m.ID.ValueString() != "ek_1" || f.key.Status != "active" {
		t.Fatalf("state %+v, key %+v, %v", m, f.key, cr.Diagnostics)
	}
	ur := &resource.UpdateResponse{State: cr.State}
	r.Update(Ctx, resource.UpdateRequest{Plan: Plan(s, values(false, Str("ek_1"))), State: cr.State}, ur)
	if ur.State.Get(Ctx, &m); ur.Diagnostics.HasError() || m.Enabled.ValueBool() || f.key.Status != "disabled" {
		t.Fatalf("state %+v, key %+v, %v", m, f.key, ur.Diagnostics)
	}
	f.inUse = true
	dr := &resource.DeleteResponse{State: cr.State}
	r.Delete(Ctx, resource.DeleteRequest{State: cr.State}, dr)
	if !dr.Diagnostics.HasError() || f.states[len(f.states)-1] != "enabling" {
		t.Fatalf("a refused delete left the key %v, %v", f.states, dr.Diagnostics)
	}
	f.inUse = false
	dr = &resource.DeleteResponse{State: cr.State}
	r.Delete(Ctx, resource.DeleteRequest{State: cr.State}, dr)
	rr := &resource.ReadResponse{State: cr.State}
	r.Read(Ctx, resource.ReadRequest{State: cr.State}, rr)
	if dr.Diagnostics.HasError() || !IsRemoved(rr.State) {
		t.Fatalf("a deleted key must leave state: %v", dr.Diagnostics)
	}
}
