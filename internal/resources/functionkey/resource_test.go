package functionkey

import (
	"context"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

type fakeAPI struct{ keys []client.FunctionKey }

func (f *fakeAPI) CreateFunctionKey(_ context.Context, fn, name string) (*client.FunctionKeyWithSecret, error) {
	now := time.Now()
	k := client.FunctionKey{ID: "fnk_1", FunctionID: fn, Name: name, Hint: "abcd", CreatedAt: &now}
	f.keys = append(f.keys, k)
	secret := "pfk_secret"
	return &client.FunctionKeyWithSecret{FunctionKey: k, Key: &secret}, nil
}
func (f *fakeAPI) ListFunctionKeys(context.Context, string) ([]client.FunctionKey, error) {
	return f.keys, nil
}
func (f *fakeAPI) RevokeFunctionKey(context.Context, string, string) error {
	now := time.Now()
	f.keys[0].RevokedAt = &now
	return nil
}

// Create saves the one-time key; once revoked, Read removes the resource.
func TestKeyLifecycle(t *testing.T) {
	s := SchemaOf(t, New())
	api := &fakeAPI{}
	plan := Plan(s, map[string]tftypes.Value{"function_id": Str("fn_1"), "name": Str("ci"), "id": UnknownStr(), "hint": UnknownStr(), "created_at": UnknownStr(), "key": UnknownStr()})
	cr := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{Plan: plan}, cr)
	var m model
	if d := cr.State.Get(Ctx, &m); d.HasError() || m.Key.ValueString() != "pfk_secret" || m.Hint.ValueString() != "abcd" {
		t.Fatalf("state %+v %v", m, cr.Diagnostics)
	}
	dr := &resource.DeleteResponse{State: cr.State}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: cr.State}, dr)
	rr := &resource.ReadResponse{State: cr.State}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: cr.State}, rr)
	if !IsRemoved(rr.State) {
		t.Fatal("a revoked key must leave state")
	}
}
