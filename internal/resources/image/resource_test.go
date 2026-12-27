package image

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

// fakeAPI is an in-memory imageAPI.
type fakeAPI struct {
	img          *client.Image
	failOp       bool
	stillCreates int // deletes refused with IMAGE_STILL_CREATING before one is accepted
	deletes      int
}

func (f *fakeAPI) CreateImage(context.Context, client.CreateImageRequest) (*client.OperationReference, error) {
	return &client.OperationReference{OperationID: "op_1", ResourceID: "cimg_1"}, nil
}

func (f *fakeAPI) GetImage(context.Context, string) (*client.Image, error) {
	if f.img == nil {
		return nil, &client.APIError{Status: 404, Code: client.CodeImageNotFound}
	}
	c := *f.img
	return &c, nil
}

func (f *fakeAPI) UpdateImage(context.Context, string, client.UpdateImageRequest) (*client.Image, error) {
	return f.img, nil
}

func (f *fakeAPI) DeleteImage(context.Context, string) (*client.OperationReference, error) {
	f.deletes++
	if f.stillCreates > 0 {
		f.stillCreates--
		avail := client.ImageFailed
		f.img.Status = &avail // it settles while the provider waits
		return nil, &client.APIError{Status: 409, Code: client.CodeImageStillCreating}
	}
	f.img = nil
	return &client.OperationReference{OperationID: "op_del"}, nil
}

func (f *fakeAPI) GetOperation(context.Context, string) (*client.Operation, error) {
	if f.failOp {
		return &client.Operation{ID: "op_1", Status: client.OperationFailed, Failure: &client.OperationFailure{Code: "IMAGE_SOURCE_NOT_STOPPED", Reason: "the source instance was started"}}, nil
	}
	return &client.Operation{ID: "op_1", Status: "submitted"}, nil
}

func (f *fakeAPI) WaitUntil(ctx context.Context, _ string, done client.DoneCheck) error {
	return Wait(ctx, done, false)
}

func imgWith(status string) *client.Image {
	return &client.Image{ID: "cimg_1", Name: "golden", Status: &status, Zones: []string{"af-abj-1"}}
}

func TestCreateFailedImageKeepsTheIDAndReportsTheOperation(t *testing.T) {
	s := SchemaOf(t, New())
	api := &fakeAPI{img: imgWith(client.ImageFailed), failOp: true}
	plan := Plan(s, map[string]tftypes.Value{"name": Str("golden"), "source_snapshot_id": Str("snap_1"),
		"id": UnknownStr(), "status": UnknownStr(), "source_image_id": UnknownStr(), "created_at": UnknownStr(),
		"size_bytes": Unknown(tftypes.Number), "min_disk_gb": Unknown(tftypes.Number), "zones": Unknown(tftypes.List{ElementType: tftypes.String})})
	resp := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{Plan: plan}, resp)
	if !strings.Contains(ErrorText(resp.Diagnostics), "IMAGE_SOURCE_NOT_STOPPED") {
		t.Fatalf("diagnostics = %s", ErrorText(resp.Diagnostics))
	}
	var id string
	resp.State.GetAttribute(Ctx, path.Root("id"), &id)
	if id != "cimg_1" {
		t.Fatalf("id in state = %q: a failed image must stay in state so destroy removes it", id)
	}
}

func TestDeleteWaitsForAnImageStillBeingCreated(t *testing.T) {
	s := SchemaOf(t, New())
	api := &fakeAPI{img: imgWith(client.ImageCreating), stillCreates: 1}
	st := State(s, map[string]tftypes.Value{"id": Str("cimg_1"), "name": Str("golden")})
	resp := &resource.DeleteResponse{State: st}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: st}, resp)
	if resp.Diagnostics.HasError() || api.deletes != 2 || api.img != nil {
		t.Fatalf("deletes = %d, diags = %s", api.deletes, ErrorText(resp.Diagnostics))
	}
}

func TestDeleteOfAnImageAlreadyGoneSucceeds(t *testing.T) {
	s := SchemaOf(t, New())
	st := State(s, map[string]tftypes.Value{"id": Str("cimg_1"), "name": Str("golden")})
	resp := &resource.DeleteResponse{State: st}
	(&Resource{api: &fakeAPI{}}).Delete(Ctx, resource.DeleteRequest{State: st}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(ErrorText(resp.Diagnostics))
	}
}

func TestImportRefusesAnotherKindOfID(t *testing.T) {
	s := SchemaOf(t, New())
	resp := &resource.ImportStateResponse{State: EmptyState(s)}
	(&Resource{}).ImportState(Ctx, resource.ImportStateRequest{ID: "img_ubuntu"}, resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("a catalogue image id must not be importable as a custom image")
	}
}
