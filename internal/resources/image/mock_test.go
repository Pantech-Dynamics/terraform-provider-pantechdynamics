package image_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

// mockImages answers the custom image routes: a create is accepted with an
// operation, the image is "creating" on its first read and "available"
// after, and a deleted image is not found, as the API answers.
type mockImages struct {
	mu     sync.Mutex
	images map[string]*client.Image
	reads  map[string]int
	next   int
}

func newMockImages(t *testing.T) (*mockImages, *mockapi.Server) {
	m := &mockImages{images: map[string]*client.Image{}, reads: map[string]int{}}
	s := mockapi.New(t)
	notFound := mockapi.Problem(404, client.CodeImageNotFound, "No custom image with this id in your organization.")
	s.Handle(http.MethodPost, "/images", func(r *mockapi.Request) (int, any) {
		var req client.CreateImageRequest
		r.Decode(t, &req)
		if (req.Source.InstanceID == "") == (req.Source.SnapshotID == "") {
			return 422, mockapi.Problem(422, "IMAGE_SOURCE_REQUIRED", "source must name exactly one of instance_id or snapshot_id")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.next++
		id := fmt.Sprintf("cimg_%d", m.next)
		creating, org := client.ImageCreating, "org"
		now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
		img := &client.Image{ID: id, Slug: id, Name: req.Name, Zones: []string{"af-abj-1"}, Visibility: "private", Owner: &org,
			Status: &creating, SourceImageID: ptr("img_ubuntu"), CreatedAt: &now}
		if req.Description != "" {
			img.Description = ptr(req.Description)
		}
		if req.Source.InstanceID != "" {
			img.SourceInstanceID = ptr(req.Source.InstanceID)
		} else {
			img.SourceSnapshotID = ptr(req.Source.SnapshotID)
		}
		m.images[id] = img
		return 202, map[string]any{"operation_id": "op_" + id, "resource_id": id, "status": "submitted"}
	})
	s.Handle(http.MethodGet, "/images/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		img, ok := m.images[r.Vars["id"]]
		if !ok {
			return 404, notFound
		}
		m.reads[img.ID]++
		if m.reads[img.ID] > 1 && *img.Status == client.ImageCreating {
			avail, size, disk := client.ImageAvailable, int64(2147483648), int64(25)
			img.Status, img.SizeBytes, img.MinDiskGB = &avail, &size, &disk
		}
		return 200, img
	})
	s.Handle(http.MethodPatch, "/images/{id}", func(r *mockapi.Request) (int, any) {
		var req client.UpdateImageRequest
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		img, ok := m.images[r.Vars["id"]]
		if !ok {
			return 404, notFound
		}
		if req.Name != nil {
			img.Name = *req.Name
		}
		if req.Description != nil {
			img.Description = req.Description
			if *req.Description == "" {
				img.Description = nil
			}
		}
		return 200, img
	})
	s.Handle(http.MethodDelete, "/images/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.images[r.Vars["id"]]; !ok {
			return 404, notFound
		}
		delete(m.images, r.Vars["id"])
		return 202, map[string]any{"operation_id": "op_del", "resource_id": r.Vars["id"], "status": "submitted"}
	})
	return m, s
}

func (m *mockImages) deleteAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.images = map[string]*client.Image{}
}

func ptr(s string) *string { return &s }

func imageConfig(name, extra string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_image" "golden" {
  name               = %q
  source_snapshot_id = "snap_1"
%s
}`, name, extra)
}

// The image's whole life against the mock API through Terraform: create and
// wait until available, rename and describe in place, import, replace on a
// new source, drift, destroy.
func TestImageLifecycleAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockImages(t)
	const addr = "pantechdynamics_image.golden"
	var firstID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: imageConfig("golden", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(addr, "id", regexp.MustCompile(`^cimg_`)),
					resource.TestCheckResourceAttr(addr, "status", "available"),
					resource.TestCheckResourceAttr(addr, "size_bytes", "2147483648"),
					resource.TestCheckResourceAttr(addr, "min_disk_gb", "25"),
					resource.TestCheckResourceAttr(addr, "source_image_id", "img_ubuntu"),
					resource.TestCheckResourceAttr(addr, "zones.#", "1"),
					resource.TestCheckNoResourceAttr(addr, "description"),
					func(st *terraform.State) error { firstID = st.RootModule().Resources[addr].Primary.ID; return nil },
				),
			},
			{Config: imageConfig("golden", ""), PlanOnly: true},
			{
				Config: imageConfig("golden-v2", `  description = "nginx baked in"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "golden-v2"),
					resource.TestCheckResourceAttr(addr, "description", "nginx baked in"),
					resource.TestCheckResourceAttrPtr(addr, "id", &firstID),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"timeouts"}},
			{
				Config: `
resource "pantechdynamics_image" "golden" {
  name               = "golden-v2"
  description        = "nginx baked in"
  source_instance_id = "vm_1"
}`,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.TestCheckResourceAttr(addr, "source_instance_id", "vm_1"),
			},
			{
				PreConfig:          m.deleteAll,
				Config:             imageConfig("golden-v2", `  description = "nginx baked in"`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
	var body map[string]any
	if err := json.Unmarshal(s.LastBody("POST /images"), &body); err != nil {
		t.Fatal(err)
	}
	if src, _ := body["source"].(map[string]any); src["instance_id"] != "vm_1" || src["snapshot_id"] != nil {
		t.Errorf("last create body = %v", body)
	}
}

func TestImagePlanTimeChecks(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockImages(t)
	for name, tc := range map[string]struct{ cfg, want string }{
		"two sources": {`name = "a"
  source_snapshot_id = "snap_1"
  source_instance_id = "vm_1"`, "Set exactly one image source"},
		"no source": {`name = "a"`, "Set exactly one image source"},
		"padded name": {`name = " a"
  source_snapshot_id = "snap_1"`, "Invalid image name"},
		"wrong source kind": {`name = "a"
  source_snapshot_id = "vol_1"`, "snap_"},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps: []resource.TestStep{{
					Config:      fmt.Sprintf("resource \"pantechdynamics_image\" \"x\" {\n  %s\n}", tc.cfg),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.want),
				}},
			})
		})
	}
}
