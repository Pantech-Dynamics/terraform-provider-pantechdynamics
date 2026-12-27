package instance_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

// mockInstances answers the instance routes the resource uses, the way the
// API does: an order that is provisioned at once, a custom image reported
// by the catalogue image it was made from, user data never returned, and a
// deleted instance still readable as deleted.
type mockInstances struct {
	mu        sync.Mutex
	instances map[string]*client.Instance
	apps      map[string]*client.InstanceApp
	next      int
	// releasing counts the reads left before a VPC app instance whose
	// address is being released is deleted, the way the platform deletes
	// it about a minute after the release.
	releasing map[string]int
}

func newMockInstances(t *testing.T) (*mockInstances, *mockapi.Server) {
	m := &mockInstances{instances: map[string]*client.Instance{}, apps: map[string]*client.InstanceApp{}, releasing: map[string]int{}}
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/instances", func(*mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		var list []client.Instance
		for _, i := range m.instances {
			if i.ObservedState != client.InstanceDeleted {
				list = append(list, *i)
			}
		}
		return 200, mockapi.List(list)
	})
	s.Handle(http.MethodPost, "/instances", func(r *mockapi.Request) (int, any) {
		var req client.CreateInstanceRequest
		r.Decode(t, &req)
		if req.ImageSlug != "" && req.ImageID != "" {
			return 422, mockapi.Problem(422, "IMAGE_REFERENCE_CONFLICT", "send image_slug or image_id, not both")
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.next++
		now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
		inst := &client.Instance{
			ID: fmt.Sprintf("vm_%d", m.next), Name: req.Name, PlanSlug: req.PlanSlug, PlanID: "plan_1",
			ImageID: "img_ubuntu", ImageSlug: "ubuntu-24-04", Region: "af-abj", Zone: "af-abj-1", SecurityGroupID: "sg_default",
			PrivateIPv4: strPtr("10.0.0.5"), PrivateNetworkState: client.PrivateNetworkNone,
			DesiredState: client.InstanceRunning, ObservedState: client.InstanceRunning, Tags: map[string]string{},
			UserDataPresent: req.UserData != "" || req.AppSlug != "", CreatedAt: &now, UpdatedAt: &now,
		}
		if req.ImageSlug != "" {
			inst.ImageSlug = req.ImageSlug
		}
		if strings.HasPrefix(req.ImageID, "cimg_") {
			inst.CustomImageID = strPtr(req.ImageID)
		}
		if req.AppSlug != "" {
			m.apps[inst.ID] = &client.InstanceApp{InstanceID: inst.ID, AppSlug: req.AppSlug, AppName: "WordPress", AppVersion: "6.7",
				AdminMode: "first_visitor", AdminAccessCIDR: strPtr("203.0.113.7/32"), FirewallManaged: true, PublicIPState: "none",
				Ports: []client.InstanceAppPort{{Port: 443, Purpose: "https", Source: "0.0.0.0/0"}, {Port: 22, Purpose: "ssh", Source: "203.0.113.7/32"}}, InstallMinutes: 5}
			if req.SubnetID != "" {
				inst.SubnetID = strPtr(req.SubnetID)
				a := m.apps[inst.ID]
				a.FirewallManaged, a.PublicIPState = false, "requested"
				a.SubnetID, a.SubnetAccess = strPtr(req.SubnetID), strPtr("not_configured")
				suggested := int64(5000)
				a.RequiredSubnetRules = []client.InstanceAppSubnetRule{
					{Direction: "ingress", Protocol: "tcp", PortStart: 22, PortEnd: 22, Source: "203.0.113.7/32", Action: "allow", Purpose: "SSH", Present: true},
					{Number: &suggested, Direction: "ingress", Protocol: "tcp", PortStart: 443, PortEnd: 443, Source: "0.0.0.0/0", Action: "allow", Purpose: "Web"},
				}
				a.AddedSubnetRuleIDs = []string{}
			}
		}
		m.instances[inst.ID] = inst
		return 202, map[string]any{"order_id": "ord_" + inst.ID, "instance_id": inst.ID, "status": "awaiting_payment", "amount_minor": 1504000, "currency": "NGN"}
	})
	s.Handle(http.MethodGet, "/instance-orders/{id}", func(r *mockapi.Request) (int, any) {
		id := strings.TrimPrefix(r.Vars["id"], "ord_")
		return 200, map[string]any{"id": r.Vars["id"], "instance_id": id, "status": client.OrderProvisioned}
	})
	s.Handle(http.MethodGet, "/instances/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		inst, ok := m.instances[r.Vars["id"]]
		if !ok {
			return 404, mockapi.Problem(404, "RESOURCE_NOT_FOUND", "No resource matches this request.")
		}
		if left, releasing := m.releasing[inst.ID]; releasing {
			if left <= 0 {
				delete(m.releasing, inst.ID)
				inst.DesiredState, inst.ObservedState = client.InstanceDeleted, client.InstanceDeleted
			} else {
				m.releasing[inst.ID] = left - 1
			}
		}
		return 200, inst
	})
	s.Handle(http.MethodGet, "/instances/{id}/app", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		a, ok := m.apps[r.Vars["id"]]
		if !ok {
			return 404, mockapi.Problem(404, client.CodeInstanceAppNotFound, "The instance was not created with a one-click app.")
		}
		return 200, a
	})
	s.Handle(http.MethodDelete, "/instances/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		inst, ok := m.instances[r.Vars["id"]]
		if !ok {
			return 404, mockapi.Problem(404, "RESOURCE_NOT_FOUND", "No resource matches this request.")
		}
		if a := m.apps[inst.ID]; a != nil && a.SubnetID != nil && a.PublicIPState == "requested" {
			// The address is released first; the instance goes later.
			m.releasing[inst.ID] = 3
			return 202, map[string]any{"operation_id": "op_release_" + inst.ID, "resource_id": inst.ID, "status": "submitted"}
		}
		inst.DesiredState, inst.ObservedState = client.InstanceDeleted, client.InstanceDeleted
		return 202, map[string]any{"operation_id": "op_del_" + inst.ID, "resource_id": inst.ID, "status": "submitted"}
	})
	s.Handle(http.MethodGet, "/operations/{id}", func(r *mockapi.Request) (int, any) {
		if strings.HasPrefix(r.Vars["id"], "op_release_") {
			return 200, map[string]any{"id": r.Vars["id"], "status": "succeeded", "kind": "delete_public_ip", "resource_type": "public_ip"}
		}
		return 200, map[string]any{"id": r.Vars["id"], "status": "succeeded", "kind": "delete"}
	})
	return m, s
}

func (m *mockInstances) rebuiltWithoutUserData() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, i := range m.instances {
		i.UserDataPresent = false
	}
}

func strPtr(s string) *string { return &s }

func customImageConfig(userData string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_instance" "web" {
  name       = "web"
  plan_slug  = "starter"
  image_id   = "cimg_06gk3x9tq7m2v8r4y1c5d0zp8w"
  ssh_key_id = "sshk_1"
  user_data  = <<-EOT
    #cloud-config
    packages: [%s]
  EOT
}`, userData)
}

// An instance from a custom image with user data, through Terraform: the
// configured image_id is kept although the API reports the catalogue image,
// user_data is sent but never read back, a change to it replaces the
// instance, and a rebuild outside Terraform (user_data_present false) shows
// as a replacement.
func TestInstanceCustomImageAndUserDataAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockInstances(t)
	const addr = "pantechdynamics_instance.web"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: customImageConfig("nginx"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "image_id", "cimg_06gk3x9tq7m2v8r4y1c5d0zp8w"),
					resource.TestCheckResourceAttr(addr, "custom_image_id", "cimg_06gk3x9tq7m2v8r4y1c5d0zp8w"),
					resource.TestCheckResourceAttr(addr, "image_slug", "ubuntu-24-04"),
					resource.TestCheckResourceAttr(addr, "user_data_present", "true"),
					resource.TestCheckResourceAttr(addr, "user_data", "#cloud-config\npackages: [nginx]\n"),
					resource.TestCheckNoResourceAttr(addr, "app_slug"),
				),
			},
			{Config: customImageConfig("nginx"), PlanOnly: true},
			{
				Config: customImageConfig("caddy"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.TestCheckResourceAttr(addr, "user_data", "#cloud-config\npackages: [caddy]\n"),
			},
			{
				PreConfig:          m.rebuiltWithoutUserData,
				Config:             customImageConfig("caddy"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})

	var body map[string]any
	if err := json.Unmarshal(s.LastBody("POST /instances"), &body); err != nil {
		t.Fatal(err)
	}
	if _, ok := body["image_slug"]; ok || body["image_id"] != "cimg_06gk3x9tq7m2v8r4y1c5d0zp8w" || body["user_data"] != "#cloud-config\npackages: [caddy]\n" {
		t.Errorf("create body = %v", body)
	}
	if n := s.CountWrites("POST /instances"); n != 2 {
		t.Errorf("%d creates, want 2 (the first and the replacement for new user data)", n)
	}
}

func appConfig() string {
	return `
resource "pantechdynamics_instance" "blog" {
  name       = "blog"
  plan_slug  = "starter"
  app_slug   = "wordpress"
  ssh_key_id = "sshk_1"
  app_settings = {
    admin_access_cidr = "203.0.113.7"
  }
}`
}

// A one-click app instance: the app's image is used, the computed app block
// is read (without any password), import adopts app_slug so the same
// configuration plans no change, and destroy deletes the instance.
func TestInstanceOneClickAppAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	_, s := newMockInstances(t)
	const addr = "pantechdynamics_instance.blog"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: appConfig(),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "app_slug", "wordpress"),
					resource.TestCheckResourceAttr(addr, "image_slug", "ubuntu-24-04"),
					resource.TestCheckResourceAttr(addr, "app.name", "WordPress"),
					resource.TestCheckResourceAttr(addr, "app.admin_mode", "first_visitor"),
					resource.TestCheckResourceAttr(addr, "app.ports.#", "2"),
					resource.TestCheckResourceAttr(addr, "app.admin_open", "false"),
					resource.TestCheckNoResourceAttr(addr, "app.password"),
				),
			},
			{Config: appConfig(), PlanOnly: true},
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"ssh_key_id", "app_settings", "timeouts", "user_data", "app_slug", "app"},
			},
		},
	})
	var body map[string]any
	if err := json.Unmarshal(s.LastBody("POST /instances"), &body); err != nil {
		t.Fatal(err)
	}
	settings, _ := body["app_settings"].(map[string]any)
	if body["app_slug"] != "wordpress" || body["image_slug"] != nil || settings["admin_access_cidr"] != "203.0.113.7" {
		t.Errorf("create body = %v", body)
	}
}

// A one-click app in a VPC subnet: the app block reports the subnet rules
// the app needs (none is added by the provider), and destroy waits for the
// instance the platform deletes after releasing its address, so the subnet
// it sits in could be destroyed next.
func TestInstanceVPCAppReportsSubnetRulesAndDestroyWaitsForTheInstance(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockInstances(t)
	const addr = "pantechdynamics_instance.blog"
	config := `
resource "pantechdynamics_instance" "blog" {
  name       = "blog"
  plan_slug  = "starter"
  app_slug   = "wordpress"
  ssh_key_id = "sshk_1"
  subnet_id  = "sub_1"
  app_settings = {
    admin_access_cidr = "203.0.113.7"
    public_ip         = true
  }
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		CheckDestroy: func(*terraform.State) error {
			m.mu.Lock()
			defer m.mu.Unlock()
			for id, i := range m.instances {
				if i.ObservedState != client.InstanceDeleted {
					return fmt.Errorf("destroy returned while instance %s is %s", id, i.ObservedState)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "app.firewall_managed", "false"),
					resource.TestCheckResourceAttr(addr, "app.subnet_id", "sub_1"),
					resource.TestCheckResourceAttr(addr, "app.subnet_access", "not_configured"),
					resource.TestCheckResourceAttr(addr, "app.required_subnet_rules.#", "2"),
					resource.TestCheckResourceAttr(addr, "app.required_subnet_rules.0.present", "true"),
					resource.TestCheckNoResourceAttr(addr, "app.required_subnet_rules.0.number"),
					resource.TestCheckResourceAttr(addr, "app.required_subnet_rules.1.present", "false"),
					resource.TestCheckResourceAttr(addr, "app.required_subnet_rules.1.number", "5000"),
					resource.TestCheckResourceAttr(addr, "app.required_subnet_rules.1.port_start", "443"),
					resource.TestCheckResourceAttr(addr, "app.required_subnet_rules.1.source", "0.0.0.0/0"),
					resource.TestCheckResourceAttr(addr, "app.added_subnet_rule_ids.#", "0"),
				),
			},
			{Config: config, PlanOnly: true},
		},
	})
	// The mock has no subnet-rules route: any call to it fails the test as an
	// unexpected request, so the provider provably never adds subnet rules.
	if n := s.CountWrites("DELETE /instances/"); n != 1 {
		t.Errorf("%d deletes, want 1", n)
	}
}

// Importing an app instance and then applying the configuration that names
// its app and settings keeps the instance.
func TestImportedAppInstanceIsAdoptedNotReplaced(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockInstances(t)
	m.instances["vm_9"] = &client.Instance{ID: "vm_9", Name: "blog", PlanSlug: "starter", ImageID: "img_ubuntu", ImageSlug: "ubuntu-24-04",
		Region: "af-abj", Zone: "af-abj-1", SecurityGroupID: "sg_default", DesiredState: "running", ObservedState: "running", Tags: map[string]string{}, UserDataPresent: true}
	m.apps["vm_9"] = &client.InstanceApp{InstanceID: "vm_9", AppSlug: "wordpress", AppName: "WordPress", AdminMode: "first_visitor", PublicIPState: "none"}
	const addr = "pantechdynamics_instance.blog"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config:             appConfig(),
				ResourceName:       addr,
				ImportState:        true,
				ImportStateId:      "vm_9",
				ImportStatePersist: true,
			},
			{
				Config: appConfig(),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr(addr, "id", "vm_9"),
			},
		},
	})
	if n := s.CountWrites("POST /instances"); n != 0 {
		t.Errorf("%d creates: an imported app instance must be adopted, not replaced", n)
	}
}

// Plan-time refusals that keep a paid order from ever being placed.
func TestInstanceImageChoiceIsCheckedAtPlanTime(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockInstances(t)
	cases := map[string]struct{ body, want string }{
		"both image references": {`image_slug = "ubuntu-24-04"
  image_id = "cimg_1"`, "Set image_slug or image_id"},
		"no image": {``, "An image is required"},
		"user data with an app": {`app_slug = "wordpress"
  user_data = "#!/bin/sh\necho hi"`, "user_data cannot be used with"},
		"image id with an app": {`app_slug = "wordpress"
  image_id = "cimg_1"`, "image_id cannot be used with"},
		"base64 user data": {`image_slug = "ubuntu-24-04"
  user_data = "I2Nsb3VkLWNvbmZpZw=="`, "Invalid user_data"},
		"settings without an app": {`image_slug = "ubuntu-24-04"
  app_settings = { public_ip = true }`, "app_settings needs app_slug"},
		"private admin range": {`app_slug = "wordpress"
  app_settings = { admin_access_cidr = "10.0.0.0/24" }`, "Invalid admin_access_cidr"},
		"a slug as image id": {`image_id = "ubuntu-24-04"`, "Invalid image id"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps: []resource.TestStep{{
					Config: fmt.Sprintf(`
resource "pantechdynamics_instance" "x" {
  name       = "x"
  plan_slug  = "starter"
  ssh_key_id = "sshk_1"
  %s
}`, tc.body),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.want),
				}},
			})
		})
	}
}
