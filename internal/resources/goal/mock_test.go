package goal_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/provider"
)

// mockGoals is an in-memory stand-in for the goal routes of the public API,
// answering the way the API does: the organization's time zone filled in,
// every template field present, 404 NOT_FOUND for a missing goal, and an
// Idempotency-Key required on every write.
type mockGoals struct {
	t      *testing.T
	mu     sync.Mutex
	goals  map[string]*client.Goal
	order  []string
	next   int
	writes []string
}

func newMockGoals(t *testing.T) (*mockGoals, *httptest.Server) {
	m := &mockGoals{t: t, goals: map[string]*client.Goal{}}
	srv := httptest.NewServer(m)
	t.Cleanup(srv.Close)
	return m, srv
}

func (m *mockGoals) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	path := strings.TrimPrefix(r.URL.Path, "/public/v1")
	if r.Method != http.MethodGet {
		if r.Header.Get("Idempotency-Key") == "" {
			m.t.Errorf("%s %s without an Idempotency-Key", r.Method, path)
		}
		m.writes = append(m.writes, r.Method+" "+path)
	}
	w.Header().Set("Content-Type", "application/json")
	id := strings.TrimPrefix(path, "/goals/")
	switch {
	case r.Method == http.MethodGet && path == "/goals":
		list := []*client.Goal{}
		for _, gid := range m.order {
			if g, ok := m.goals[gid]; ok {
				list = append(list, g)
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": list, "next_cursor": nil})
	case r.Method == http.MethodGet && path == "/resource-map":
		_, _ = w.Write([]byte(`{"nodes":[{"id":"vm_1","kind":"instance","name":"web-1","status":"running","zone":"lagos-1","monthly_cost":{"amount_minor":412345,"currency":"NGN"}},
{"id":"vol_1","kind":"volume","name":"data","status":"attached","zone":"lagos-1","monthly_cost":null}],
"edges":[{"from":"vol_1","to":"vm_1","kind":"attached_to","how_known":"configured","bytes_from_to":null,"bytes_to_from":null}],"partial":[]}`))
	case r.Method == http.MethodPost && path == "/goals":
		var req client.CreateGoalRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		m.next++
		now := time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)
		g := &client.Goal{
			ID: fmt.Sprintf("goal_%d", m.next), Name: req.Name, Kind: req.Kind, Template: apiTemplate(req.Template),
			ApprovalMode: req.ApprovalMode, Status: client.GoalActive, CreatedBy: "usr_1", CreatedAt: &now, UpdatedAt: &now, Version: 1,
		}
		if g.ApprovalMode == "" {
			g.ApprovalMode = client.GoalAskEveryChange
		}
		m.goals[g.ID] = g
		m.order = append([]string{g.ID}, m.order...)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(g)
	case strings.HasPrefix(path, "/goals/"):
		g, ok := m.goals[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"code":"NOT_FOUND","title":"Not found","detail":"No goal with this id in your organization.","request_id":"req_404"}`))
			return
		}
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(g)
		case http.MethodPatch:
			var req client.UpdateGoalRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.Status == nil && req.ApprovalMode == nil {
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"status":422,"code":"VALIDATION_FAILED"}`))
				return
			}
			if req.Status != nil && *req.Status == client.GoalActive && g.PausedReason != nil && *g.PausedReason == client.GoalPausedByPantech {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"status":409,"code":"GOAL_PAUSED_BY_PANTECH","detail":"Pantech paused this goal, and only Pantech support resumes it."}`))
				return
			}
			if req.Status != nil {
				g.Status = *req.Status
				g.PausedReason = nil
				if g.Status == client.GoalPaused {
					reason := "paused_by_member"
					g.PausedReason = &reason
				}
			}
			if req.ApprovalMode != nil {
				g.ApprovalMode = *req.ApprovalMode
			}
			g.Version++
			_ = json.NewEncoder(w).Encode(g)
		case http.MethodDelete:
			delete(m.goals, id)
			w.WriteHeader(http.StatusNoContent)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"status":404,"code":"GATEWAY_NO_ROUTE"}`))
	}
}

// apiTemplate is the template as the API stores and returns it.
func apiTemplate(t client.GoalTemplate) client.GoalTemplate {
	if t.Instances != nil && t.Instances.InstanceIDs == nil {
		t.Instances.InstanceIDs = []string{}
	}
	if s := t.Schedule; s != nil {
		if s.TimeZone == "" {
			s.TimeZone = "Africa/Lagos"
		}
		if s.Days == nil {
			s.Days = []string{}
		}
	}
	return t
}

func (m *mockGoals) deleteAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.goals = map[string]*client.Goal{}
}

// pauseByPantech pauses every goal the way Pantech support does.
func (m *mockGoals) pauseByPantech() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, g := range m.goals {
		reason := client.GoalPausedByPantech
		g.Status, g.PausedReason = client.GoalPaused, &reason
		g.Version++
	}
}

func (m *mockGoals) countWrites(prefix string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, w := range m.writes {
		if strings.HasPrefix(w, prefix) {
			n++
		}
	}
	return n
}

// requireTerraform skips a mock-server run when no Terraform CLI is at hand,
// as in a CI job that does not set one up.
func requireTerraform(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC_TERRAFORM_PATH") != "" {
		return
	}
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("no terraform on PATH: set TF_ACC_TERRAFORM_PATH to run the mock-server tests")
	}
}

func factories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"pantechdynamics": providerserver.NewProtocol6WithError(provider.New("test")()),
	}
}

func scheduleConfig(stopAt, extra string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_goal" "night" {
  name = "Dev VMs at night"
  kind = "stop_on_schedule"
  template = {
    instances = { tag_key = "env", tag_value = "dev" }
    schedule  = { stop_at = %q, start_at = "07:00", days = ["mon", "fri"] }
  }
%s
}`, stopAt, extra)
}

// The goal's whole life against the mock API through Terraform itself:
// create, read back, pause and change the approval mode in place, import,
// replace on a template change, drift (deleted outside Terraform), destroy.
func TestGoalLifecycleAgainstAMockAPI(t *testing.T) {
	requireTerraform(t)
	api, srv := newMockGoals(t)
	t.Setenv("PANTECHDYNAMICS_BASE_URL", srv.URL+"/public/v1")
	t.Setenv("PANTECHDYNAMICS_API_KEY", "PAN_test")
	const addr = "pantechdynamics_goal.night"
	var firstID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: scheduleConfig("19:00", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(addr, "id", regexp.MustCompile(`^goal_`)),
					resource.TestCheckResourceAttr(addr, "approval_mode", "ask_every_change"),
					resource.TestCheckResourceAttr(addr, "status", "active"),
					resource.TestCheckResourceAttr(addr, "template.schedule.time_zone", "Africa/Lagos"),
					resource.TestCheckResourceAttr(addr, "template.schedule.days.#", "2"),
					resource.TestCheckNoResourceAttr(addr, "paused_reason"),
					resource.TestCheckResourceAttr(addr, "created_by", "usr_1"),
					func(s *terraform.State) error { firstID = s.RootModule().Resources[addr].Primary.ID; return nil },
				),
			},
			{
				Config: scheduleConfig("19:00", `  status = "paused"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "paused"),
					resource.TestCheckResourceAttr(addr, "paused_reason", "paused_by_member"),
					resource.TestCheckResourceAttrPtr(addr, "id", &firstID),
				),
			},
			{
				Config: scheduleConfig("19:00", "  status = \"paused\"\n  approval_mode = \"allow_low_risk\""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "approval_mode", "allow_low_risk"),
					resource.TestCheckResourceAttrPtr(addr, "id", &firstID),
				),
			},
			// Nothing changed: no plan.
			{
				Config:   scheduleConfig("19:00", "  status = \"paused\"\n  approval_mode = \"allow_low_risk\""),
				PlanOnly: true,
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: scheduleConfig("20:30", "  status = \"paused\"\n  approval_mode = \"allow_low_risk\""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionDestroyBeforeCreate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "template.schedule.stop_at", "20:30"),
					resource.TestCheckResourceAttr(addr, "status", "paused"),
					func(s *terraform.State) error {
						if id := s.RootModule().Resources[addr].Primary.ID; id == firstID {
							return fmt.Errorf("a template change kept goal %s", id)
						}
						return nil
					},
				),
			},
			// Deleted outside Terraform: the next plan creates it again.
			{
				PreConfig:          api.deleteAll,
				Config:             scheduleConfig("20:30", "  status = \"paused\"\n  approval_mode = \"allow_low_risk\""),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
	if n := api.countWrites("POST /goals"); n != 2 {
		t.Errorf("%d creates, want 2 (the first and its replacement)", n)
	}
}

// Plan-time checks: a template that does not fit its kind is refused before
// anything is sent.
func TestGoalTemplateChecksAgainstAMockAPI(t *testing.T) {
	requireTerraform(t)
	api, srv := newMockGoals(t)
	t.Setenv("PANTECHDYNAMICS_BASE_URL", srv.URL+"/public/v1")
	t.Setenv("PANTECHDYNAMICS_API_KEY", "PAN_test")
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{
				Config: `
resource "pantechdynamics_goal" "x" {
  name     = "x"
  kind     = "cleanup_storage"
  template = { instances = { all = true } }
}`,
				ExpectError: regexp.MustCompile(`Invalid goal template`),
			},
			{
				Config: `
resource "pantechdynamics_goal" "x" {
  name     = "x"
  kind     = "stop_on_schedule"
  template = {
    instances = { all = true }
    schedule  = { stop_at = "7pm", start_at = "07:00" }
  }
}`,
				ExpectError: regexp.MustCompile(`Invalid goal template`),
			},
			{
				Config: `
resource "pantechdynamics_goal" "x" {
  name     = "x"
  kind     = "stop_idle"
  template = { instances = { all = true } }
  approval_mode = "always"
}`,
				ExpectError: regexp.MustCompile(`approval_mode`),
			},
			{
				Config: `
resource "pantechdynamics_goal" "storage" {
  name     = "Old storage"
  kind     = "cleanup_storage"
  template = { volumes = true, snapshots = true }
}
data "pantechdynamics_goals" "all" {
  depends_on = [pantechdynamics_goal.storage]
}
data "pantechdynamics_resource_map" "map" {}`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("pantechdynamics_goal.storage", "template.volumes", "true"),
					resource.TestCheckNoResourceAttr("pantechdynamics_goal.storage", "template.instances"),
					resource.TestCheckResourceAttr("data.pantechdynamics_goals.all", "goals.#", "1"),
					resource.TestCheckResourceAttr("data.pantechdynamics_goals.all", "goals.0.kind", "cleanup_storage"),
					resource.TestCheckResourceAttr("data.pantechdynamics_resource_map.map", "nodes.#", "2"),
					resource.TestCheckResourceAttr("data.pantechdynamics_resource_map.map", "nodes.0.monthly_cost.amount_minor", "412345"),
					resource.TestCheckResourceAttr("data.pantechdynamics_resource_map.map", "edges.0.kind", "attached_to"),
					resource.TestCheckResourceAttr("data.pantechdynamics_resource_map.map", "partial.#", "0"),
				),
			},
		},
	})
	if n := api.countWrites("POST /goals"); n != 1 {
		t.Errorf("%d creates, want 1: refused configs must send nothing", n)
	}
}

// A goal Pantech paused: a plan that sets status "active" is refused before
// anything is sent, and one that leaves status out or sets "paused" plans
// nothing, so there is no drift loop.
func TestGoalPausedByPantechAgainstAMockAPI(t *testing.T) {
	requireTerraform(t)
	api, srv := newMockGoals(t)
	t.Setenv("PANTECHDYNAMICS_BASE_URL", srv.URL+"/public/v1")
	t.Setenv("PANTECHDYNAMICS_API_KEY", "PAN_test")
	const addr = "pantechdynamics_goal.night"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		Steps: []resource.TestStep{
			{Config: scheduleConfig("19:00", `  status = "active"`)},
			{
				PreConfig:   api.pauseByPantech,
				Config:      scheduleConfig("19:00", `  status = "active"`),
				ExpectError: regexp.MustCompile(`Goal paused by Pantech`),
			},
			// status left out follows the API: nothing to change.
			{
				Config: scheduleConfig("19:00", ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "status", "paused"),
					resource.TestCheckResourceAttr(addr, "paused_reason", "paused_by_pantech"),
				),
			},
			{Config: scheduleConfig("19:00", ""), PlanOnly: true},
			{Config: scheduleConfig("19:00", `  status = "paused"`), PlanOnly: true},
		},
	})
	if n := api.countWrites("PATCH "); n != 0 {
		t.Errorf("%d updates sent, want none: a goal Pantech paused is never asked to resume", n)
	}
}
