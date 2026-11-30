package functionsecret

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

// fakeAPI keeps secrets by name, with the value's digest as the API reports it.
type fakeAPI struct {
	values map[string]string
	sets   int
}

func (f *fakeAPI) SetFunctionSecret(_ context.Context, name, value string) (*client.FunctionSecret, error) {
	f.values[name] = value
	f.sets++
	return f.secret(name), nil
}
func (f *fakeAPI) GetFunctionSecret(_ context.Context, name string) (*client.FunctionSecret, error) {
	if _, ok := f.values[name]; !ok {
		return nil, client.ErrNotFound
	}
	return f.secret(name), nil
}
func (f *fakeAPI) DeleteFunctionSecret(_ context.Context, name string) error {
	if _, ok := f.values[name]; !ok {
		return client.ErrNotFound
	}
	delete(f.values, name)
	return nil
}
func (f *fakeAPI) secret(name string) *client.FunctionSecret {
	now := time.Now()
	return &client.FunctionSecret{Name: name, Digest: Digest(f.values[name]), UpdatedAt: &now}
}

// Create stores the value; Read keeps it while the digest matches, empties it
// when the value was changed elsewhere, and drops a secret deleted elsewhere;
// Delete of a missing secret succeeds.
func TestSecretLifecycle(t *testing.T) {
	s := SchemaOf(t, New())
	api := &fakeAPI{values: map[string]string{}}
	r := &Resource{api: api}
	plan := Plan(s, map[string]tftypes.Value{"name": Str("STRIPE_KEY"), "value": Str("sk_live"), "id": UnknownStr(), "digest": UnknownStr(), "updated_at": UnknownStr()})
	cr := &resource.CreateResponse{State: EmptyState(s)}
	r.Create(Ctx, resource.CreateRequest{Plan: plan}, cr)
	var m model
	if d := cr.State.Get(Ctx, &m); d.HasError() || m.Value.ValueString() != "sk_live" || m.Digest.ValueString() != Digest("sk_live") || m.ID.ValueString() != "STRIPE_KEY" {
		t.Fatalf("state %+v %v", m, cr.Diagnostics)
	}

	rr := &resource.ReadResponse{State: cr.State}
	r.Read(Ctx, resource.ReadRequest{State: cr.State}, rr)
	if d := rr.State.Get(Ctx, &m); d.HasError() || m.Value.ValueString() != "sk_live" {
		t.Fatalf("read kept %+v %v", m, rr.Diagnostics)
	}

	api.values["STRIPE_KEY"] = "changed elsewhere"
	rr = &resource.ReadResponse{State: cr.State}
	r.Read(Ctx, resource.ReadRequest{State: cr.State}, rr)
	if d := rr.State.Get(Ctx, &m); d.HasError() || !m.Value.IsNull() {
		t.Fatalf("a value changed elsewhere must show as drift: %+v", m)
	}

	delete(api.values, "STRIPE_KEY")
	rr = &resource.ReadResponse{State: cr.State}
	r.Read(Ctx, resource.ReadRequest{State: cr.State}, rr)
	if !IsRemoved(rr.State) {
		t.Fatal("a secret deleted elsewhere must leave state")
	}
	dr := &resource.DeleteResponse{State: cr.State}
	r.Delete(Ctx, resource.DeleteRequest{State: cr.State}, dr)
	if dr.Diagnostics.HasError() {
		t.Fatalf("deleting a missing secret: %v", dr.Diagnostics)
	}
}

func TestSecretNameAndValueChecks(t *testing.T) {
	check := func(v validator.String, value string) bool {
		resp := &validator.StringResponse{}
		v.ValidateString(Ctx, validator.StringRequest{Path: path.Root("x"), ConfigValue: types.StringValue(value)}, resp)
		return !resp.Diagnostics.HasError()
	}
	for _, tc := range []struct {
		v  string
		ok bool
	}{{"STRIPE_KEY", true}, {"_x1", true}, {"1ABC", false}, {"PANTECH_URL", false}, {"pantech_url", false}, {"A-B", false}} {
		if got := check(nameValidator{}, tc.v); got != tc.ok {
			t.Errorf("name %q: valid = %v, want %v", tc.v, got, tc.ok)
		}
	}
	if !check(valueValidator{}, strings.Repeat("x", 4<<10)) || check(valueValidator{}, strings.Repeat("x", 4<<10+1)) {
		t.Error("values are at most 4 KiB")
	}
}

// failingSet answers a set with err after storing the value (or not).
type failingSet struct {
	fakeAPI
	err   error
	store bool
}

func (f *failingSet) SetFunctionSecret(ctx context.Context, name, value string) (*client.FunctionSecret, error) {
	if f.store {
		_, _ = f.fakeAPI.SetFunctionSecret(ctx, name, value)
	}
	return nil, f.err
}

// A create whose answer was lost adopts the secret when it holds the planned
// value; a refusal, or a secret holding something else, stays an error.
func TestSecretCreateAfterAnAmbiguousFailure(t *testing.T) {
	s := SchemaOf(t, New())
	plan := Plan(s, map[string]tftypes.Value{"name": Str("STRIPE_KEY"), "value": Str("sk_live"), "id": UnknownStr(), "digest": UnknownStr(), "updated_at": UnknownStr()})
	for name, tc := range map[string]struct {
		err   error
		store bool
		ok    bool
	}{
		"5xx, stored":       {&client.APIError{Status: 502}, true, true},
		"transport, stored": {errors.New("connection reset"), true, true},
		"5xx, not stored":   {&client.APIError{Status: 503}, false, false},
		"refused":           {&client.APIError{Status: 403, Code: "FUNCTION_SECRETS_LIMIT_REACHED"}, true, false},
	} {
		api := &failingSet{fakeAPI: fakeAPI{values: map[string]string{}}, err: tc.err, store: tc.store}
		cr := &resource.CreateResponse{State: EmptyState(s)}
		(&Resource{api: api}).Create(Ctx, resource.CreateRequest{Plan: plan}, cr)
		if cr.Diagnostics.HasError() == tc.ok {
			t.Errorf("%s: diagnostics %v", name, cr.Diagnostics)
		}
		if tc.ok {
			var m model
			if d := cr.State.Get(Ctx, &m); d.HasError() || m.Digest.ValueString() != Digest("sk_live") {
				t.Errorf("%s: state %+v", name, m)
			}
		}
	}
}
