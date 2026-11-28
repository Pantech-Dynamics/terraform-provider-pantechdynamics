package bucketnotification

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

type fakeAPI struct {
	rules      []client.BucketNotification
	lastUpdate *client.UpdateBucketNotificationRequest
	deletes    int
}

func (f *fakeAPI) CreateBucketNotification(_ context.Context, bucketID string, req client.CreateBucketNotificationRequest) (*client.BucketNotification, error) {
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	n := client.BucketNotification{
		ID:         "bnt_1",
		BucketID:   bucketID,
		Name:       req.Name,
		Events:     append([]string{}, req.Events...),
		Prefix:     req.Prefix,
		Suffix:     req.Suffix,
		TargetType: req.TargetType,
		TargetID:   req.TargetID,
		Enabled:    enabled,
		CreatedAt:  &now,
		UpdatedAt:  &now,
	}
	f.rules = append(f.rules, n)
	cp := n
	return &cp, nil
}

func (f *fakeAPI) ListBucketNotifications(_ context.Context, _ string) ([]client.BucketNotification, error) {
	return append([]client.BucketNotification{}, f.rules...), nil
}

func (f *fakeAPI) UpdateBucketNotification(_ context.Context, _, notifID string, req client.UpdateBucketNotificationRequest) (*client.BucketNotification, error) {
	f.lastUpdate = &req
	for i := range f.rules {
		if f.rules[i].ID == notifID {
			if req.Events != nil {
				f.rules[i].Events = *req.Events
			}
			if req.Prefix != nil {
				f.rules[i].Prefix = *req.Prefix
			}
			if req.Suffix != nil {
				f.rules[i].Suffix = *req.Suffix
			}
			if req.Enabled != nil {
				f.rules[i].Enabled = *req.Enabled
			}
			now := time.Date(2026, 11, 28, 10, 5, 0, 0, time.UTC)
			f.rules[i].UpdatedAt = &now
			cp := f.rules[i]
			return &cp, nil
		}
	}
	return nil, &client.APIError{Status: 404, Code: client.CodeBucketNotificationNotFound}
}

func (f *fakeAPI) DeleteBucketNotification(_ context.Context, _, notifID string) error {
	f.deletes++
	for i, n := range f.rules {
		if n.ID == notifID {
			f.rules = append(f.rules[:i], f.rules[i+1:]...)
			return nil
		}
	}
	return &client.APIError{Status: 404, Code: client.CodeBucketNotificationNotFound}
}

func testSchema(t *testing.T) schema.Schema { return SchemaOf(t, New()) }

func strSet(vals ...string) tftypes.Value {
	typ := tftypes.Set{ElementType: tftypes.String}
	elems := make([]tftypes.Value, 0, len(vals))
	for _, v := range vals {
		elems = append(elems, Str(v))
	}
	return tftypes.NewValue(typ, elems)
}

func TestMetadataAndConfigure(t *testing.T) {
	var meta resource.MetadataResponse
	New().Metadata(Ctx, resource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &meta)
	if meta.TypeName != "pantechdynamics_bucket_notification" {
		t.Fatalf("TypeName = %q", meta.TypeName)
	}
	c, err := client.New("https://api.example.com/public/v1", "PAN_x", "test")
	if err != nil {
		t.Fatal(err)
	}
	r := &Resource{}
	var resp resource.ConfigureResponse
	r.Configure(Ctx, resource.ConfigureRequest{ProviderData: c}, &resp)
	if resp.Diagnostics.HasError() || r.api == nil {
		t.Fatalf("real client must satisfy notificationAPI: %v", resp.Diagnostics)
	}
}

func TestCreateReadUpdateDeleteAndImport(t *testing.T) {
	s := testSchema(t)
	api := &fakeAPI{}

	cresp := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{
		Plan: Plan(s, map[string]tftypes.Value{
			"id": UnknownStr(), "bucket_id": Str("bkt_1"), "name": Str("uploads"),
			"events": strSet(client.BucketNotificationEventCreated), "prefix": Str("uploads/"), "suffix": Str(".jpg"),
			"target_type": Str(client.BucketNotificationTargetWebhook), "target_id": Str("whk_1"),
			"enabled": tftypes.NewValue(tftypes.Bool, true), "created_at": UnknownStr(), "updated_at": UnknownStr(),
		}),
	}, cresp)
	if cresp.Diagnostics.HasError() {
		t.Fatal(cresp.Diagnostics)
	}

	// Update events, suffix, and enabled in place.
	uresp := &resource.UpdateResponse{State: cresp.State}
	(&Resource{api: api}).Update(Ctx, resource.UpdateRequest{
		Plan: Plan(s, map[string]tftypes.Value{
			"id": Str("bnt_1"), "bucket_id": Str("bkt_1"), "name": Str("uploads"),
			"events": strSet(client.BucketNotificationEventCreated, client.BucketNotificationEventRemoved),
			"prefix": Str("uploads/"), "suffix": Str(".png"),
			"target_type": Str(client.BucketNotificationTargetWebhook), "target_id": Str("whk_1"),
			"enabled": tftypes.NewValue(tftypes.Bool, false), "created_at": Str("2026-11-28T10:00:00Z"), "updated_at": UnknownStr(),
		}),
		State: cresp.State,
	}, uresp)
	if uresp.Diagnostics.HasError() {
		t.Fatal(uresp.Diagnostics)
	}
	if api.lastUpdate == nil || api.lastUpdate.Prefix != nil || api.lastUpdate.Suffix == nil || *api.lastUpdate.Suffix != ".png" ||
		api.lastUpdate.Enabled == nil || *api.lastUpdate.Enabled || api.lastUpdate.Events == nil || len(*api.lastUpdate.Events) != 2 {
		t.Fatalf("unexpected patch: %+v", api.lastUpdate)
	}

	// Read drops rule once removed out of band.
	api.rules = nil
	rresp := &resource.ReadResponse{State: uresp.State}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: uresp.State}, rresp)
	if rresp.Diagnostics.HasError() || !IsRemoved(rresp.State) {
		t.Fatalf("expected removal on missing rule: diags=%v", rresp.Diagnostics)
	}

	// Delete tolerates 404.
	dresp := &resource.DeleteResponse{State: uresp.State}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: uresp.State}, dresp)
	if dresp.Diagnostics.HasError() || api.deletes != 1 {
		t.Fatalf("delete diags=%v deletes=%d", dresp.Diagnostics, api.deletes)
	}

	// ImportState parses <bucket_id>/<notification_id>.
	iresp := &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: "bkt_1/bnt_1"}, iresp)
	var bID, nID types.String
	iresp.State.GetAttribute(Ctx, path.Root("bucket_id"), &bID)
	iresp.State.GetAttribute(Ctx, path.Root("id"), &nID)
	if iresp.Diagnostics.HasError() || bID.ValueString() != "bkt_1" || nID.ValueString() != "bnt_1" {
		t.Fatalf("import = %v / %v, diags = %v", bID, nID, iresp.Diagnostics)
	}
}

func TestEventsValidatorAndPlanModifiers(t *testing.T) {
	s := testSchema(t)
	for _, attr := range []string{"bucket_id", "name", "target_type", "target_id"} {
		if a, ok := s.Attributes[attr].(schema.StringAttribute); !ok || len(a.PlanModifiers) == 0 {
			t.Errorf("%s has no RequiresReplace", attr)
		}
	}

	emptySet, _ := types.SetValueFrom(Ctx, types.StringType, []string{})
	var r1 validator.SetResponse
	eventsValidator{}.ValidateSet(Ctx, validator.SetRequest{Path: path.Root("events"), ConfigValue: emptySet}, &r1)
	if !r1.Diagnostics.HasError() {
		t.Fatal("empty events set must fail")
	}

	badSet, _ := types.SetValueFrom(Ctx, types.StringType, []string{"object.unknown"})
	var r2 validator.SetResponse
	eventsValidator{}.ValidateSet(Ctx, validator.SetRequest{Path: path.Root("events"), ConfigValue: badSet}, &r2)
	if !strings.Contains(ErrorText(r2.Diagnostics), "Invalid notification event") {
		t.Fatalf("unexpected diagnostics: %v", r2.Diagnostics)
	}
}
