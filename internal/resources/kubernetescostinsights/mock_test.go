package kubernetescostinsights_test

import (
	"fmt"
	"net/http"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

// mockCosts answers the cost routes of one cluster, k8s_1, the way the API
// does: collection on until turned off, a 404 KUBERNETES_CLUSTER_NOT_FOUND
// for any other or deleted cluster, and a breakdown whose window and
// grouping default when left out.
type mockCosts struct {
	mu      sync.Mutex
	enabled bool
	deleted bool
	queries []string
}

func newMockCosts(t *testing.T) (*mockCosts, *mockapi.Server) {
	m := &mockCosts{enabled: true}
	s := mockapi.New(t)
	gone := mockapi.Problem(404, client.CodeKubernetesClusterNotFound, "No Kubernetes cluster with this id exists in your organization.")
	insights := func() client.KubernetesCostInsights {
		state := "collecting"
		if !m.enabled {
			state = "off"
		}
		sample := "2027-01-02T09:55:00Z"
		return client.KubernetesCostInsights{ClusterID: "k8s_1", Enabled: m.enabled,
			Status: client.KubernetesCostStatus{State: state, Enabled: m.enabled, UsageAvailable: m.enabled, LastSampleAt: &sample}}
	}
	s.Handle(http.MethodGet, "/kubernetes-clusters/{id}/cost-insights", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Vars["id"] != "k8s_1" || m.deleted {
			return 404, gone
		}
		return 200, insights()
	})
	s.Handle(http.MethodPut, "/kubernetes-clusters/{id}/cost-insights", func(r *mockapi.Request) (int, any) {
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Vars["id"] != "k8s_1" || m.deleted {
			return 404, gone
		}
		if req.Enabled == nil {
			return 422, mockapi.Problem(422, "VALIDATION_FAILED", "enabled is required")
		}
		m.enabled = *req.Enabled
		return 200, insights()
	})
	s.Handle(http.MethodGet, "/kubernetes-clusters/{id}/costs", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Vars["id"] != "k8s_1" || m.deleted {
			return 404, gone
		}
		from, to, groupBy := first(r.Query["from"], "2026-12-03"), first(r.Query["to"], "2027-01-02"), first(r.Query["group_by"], "namespace")
		m.queries = append(m.queries, from+"|"+to+"|"+groupBy)
		if groupBy != "namespace" && groupBy != "workload" {
			return 400, mockapi.Problem(400, client.CodeInvalidCostGroupBy, "group_by must be namespace or workload.")
		}
		item := map[string]any{"namespace": "shop", "workload": nil, "kind": nil, "cost_minor": 600, "cpu_cost_minor": 400, "memory_cost_minor": 200,
			"cpu_request_core_hours": 12.5, "cpu_used_core_hours": 3.25, "memory_request_gib_hours": 40, "memory_used_gib_hours": 22.75, "restarts": 2, "oom_kills": 0}
		if groupBy == "workload" {
			item["workload"], item["kind"] = "api", "Deployment"
		}
		return 200, map[string]any{
			"cluster_id": "k8s_1", "currency": "NGN", "from": from, "to": to, "group_by": groupBy,
			"status": map[string]any{"state": "collecting", "enabled": true, "usage_available": true, "last_sample_at": nil}, "priced": true,
			"total_minor": 1000, "allocated_minor": 600, "idle_minor": 300, "shared_minor": 100,
			"items":    []any{item},
			"daily":    []any{map[string]any{"date": from, "total_minor": 1000, "allocated_minor": 600, "idle_minor": 300, "shared_minor": 100}},
			"forecast": map[string]any{"month": "2027-01", "month_to_date_minor": 50, "projected_month_minor": 1550, "basis_days": 1},
			"coverage": map[string]any{"observed_node_hours": 48.5},
		}
	})
	return m, s
}

func first(v []string, def string) string {
	if len(v) == 0 || v[0] == "" {
		return def
	}
	return v[0]
}

func (m *mockCosts) turnOn() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.enabled = true
}

func (m *mockCosts) deleteCluster() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleted = true
}

const insights = "pantechdynamics_kubernetes_cost_insights.this"

func insightsConfig(enabled bool) string {
	return fmt.Sprintf(`
resource "pantechdynamics_kubernetes_cost_insights" "this" {
  cluster_id = "k8s_1"
  enabled    = %t
}
`, enabled)
}

// Cost insights through Terraform: turn collection off and on in place,
// import by the cluster's id, drift, and a deleted cluster leaves state.
// Destroying leaves the setting as it is.
func TestKubernetesCostInsightsAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockCosts(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: insightsConfig(false),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(insights, "id", "k8s_1"),
					resource.TestCheckResourceAttr(insights, "enabled", "false"),
					resource.TestCheckResourceAttr(insights, "state", "off"),
					resource.TestCheckResourceAttr(insights, "usage_available", "false"),
					resource.TestCheckResourceAttr(insights, "last_sample_at", "2027-01-02T09:55:00Z"),
				),
			},
			{Config: insightsConfig(false), PlanOnly: true},
			{
				Config: insightsConfig(true),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(insights, plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr(insights, "state", "collecting"),
			},
			{ResourceName: insights, ImportState: true, ImportStateId: "k8s_1", ImportStateVerify: true},
			{Config: insightsConfig(false)},
			// Turned back on outside Terraform: planned off again.
			{PreConfig: m.turnOn, Config: insightsConfig(false), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: insightsConfig(false), Check: resource.TestCheckResourceAttr(insights, "enabled", "false")},
			// The cluster deleted: the setting leaves state and is planned again.
			{PreConfig: m.deleteCluster, Config: insightsConfig(false), PlanOnly: true, ExpectNonEmptyPlan: true},
		},
	})
	if n := s.CountWrites("PUT /kubernetes-clusters/k8s_1/cost-insights"); n != 4 {
		t.Errorf("%d PUTs, want 4 (off, on, off, off again; destroy sends none)", n)
	}
}

// A wrong cluster id is refused at plan time, and a missing cluster is
// explained.
func TestKubernetesCostInsightsErrors(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockCosts(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: `
resource "pantechdynamics_kubernetes_cost_insights" "this" {
  cluster_id = "cluster-1"
  enabled    = false
}
`, PlanOnly: true, ExpectError: regexp.MustCompile(`k8s_`)},
			{Config: `
resource "pantechdynamics_kubernetes_cost_insights" "this" {
  cluster_id = "k8s_2"
  enabled    = false
}
`, ExpectError: regexp.MustCompile(`KUBERNETES_CLUSTER_NOT_FOUND`)},
		},
	})
}

// The costs data source: defaults, a window and grouping by workload, and a
// grouping the API refuses is caught at plan time.
func TestKubernetesClusterCostsDataSource(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, _ := newMockCosts(t)
	const ns, wl = "data.pantechdynamics_kubernetes_cluster_costs.by_namespace", "data.pantechdynamics_kubernetes_cluster_costs.by_workload"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: `
data "pantechdynamics_kubernetes_cluster_costs" "by_namespace" {
  cluster_id = "k8s_1"
}

data "pantechdynamics_kubernetes_cluster_costs" "by_workload" {
  cluster_id = "k8s_1"
  from       = "2026-12-01"
  to         = "2027-01-01"
  group_by   = "workload"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(ns, "id", "k8s_1/2026-12-03/2027-01-02/namespace"),
					resource.TestCheckResourceAttr(ns, "group_by", "namespace"),
					resource.TestCheckResourceAttr(ns, "currency", "NGN"),
					resource.TestCheckResourceAttr(ns, "priced", "true"),
					resource.TestCheckResourceAttr(ns, "total_minor", "1000"),
					resource.TestCheckResourceAttr(ns, "idle_minor", "300"),
					resource.TestCheckResourceAttr(ns, "observed_node_hours", "48.5"),
					resource.TestCheckResourceAttr(ns, "items.#", "1"),
					resource.TestCheckResourceAttr(ns, "items.0.namespace", "shop"),
					resource.TestCheckNoResourceAttr(ns, "items.0.workload"),
					resource.TestCheckResourceAttr(ns, "items.0.cpu_used_core_hours", "3.25"),
					resource.TestCheckResourceAttr(ns, "daily.#", "1"),
					resource.TestCheckResourceAttr(ns, "forecast.projected_month_minor", "1550"),
					resource.TestCheckResourceAttr(wl, "from", "2026-12-01"),
					resource.TestCheckResourceAttr(wl, "items.0.workload", "api"),
					resource.TestCheckResourceAttr(wl, "items.0.kind", "Deployment"),
				),
			},
		},
	})
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := map[string]bool{}
	for _, q := range m.queries {
		seen[q] = true
	}
	if !seen["2026-12-03|2027-01-02|namespace"] || !seen["2026-12-01|2027-01-01|workload"] {
		t.Errorf("queries = %v", m.queries)
	}
}

// Arguments the API would refuse are caught at plan time.
func TestKubernetesClusterCostsPlanTimeChecks(t *testing.T) {
	mockapi.RequireTerraform(t)
	for _, tc := range []struct{ arg, want string }{
		{`group_by = "pod"`, `group_by`},
		{`from = "2026-13-01"`, `Invalid day`},
		{`cluster_id_ref = 1`, `Unsupported argument`},
	} {
		t.Run(tc.want, func(t *testing.T) {
			newMockCosts(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps: []resource.TestStep{{Config: fmt.Sprintf(`
data "pantechdynamics_kubernetes_cluster_costs" "bad" {
  cluster_id = "k8s_1"
  %s
}
`, tc.arg), PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)}},
			})
		})
	}
}
