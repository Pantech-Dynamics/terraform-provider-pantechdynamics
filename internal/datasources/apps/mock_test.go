package apps_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

// The read-only catalogue data sources added with apps, load balancer
// security, pricing and the destructive flag, through Terraform.
func TestCatalogueDataSourcesAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/apps", func(*mockapi.Request) (int, any) {
		return 200, `{"data":[
{"slug":"wordpress","name":"WordPress","version":"6.7","summary":"Blog","description":"d","category":"cms","licence":{"name":"GPL-2.0-or-later","url":"https://example.org/l"},
 "min_plan_slug":"starter","minimums":{"vcpu":1,"memory_mb":1024,"disk_gb":25},"image_slug":"ubuntu-24-04",
 "ports":[{"port":443,"protocol":"tcp","purpose":"https","admin_page":false}],"admin_mode":"first_visitor","admin_email_required":false,"domain_supported":true,"install_minutes":5,"docs_url":"https://example.org/d","project_url":"https://example.org/p"},
{"slug":"grafana","name":"Grafana","version":"11","category":"monitoring","licence":{"name":"AGPL-3.0","url":"https://example.org/l"},"minimums":{"vcpu":1,"memory_mb":1024,"disk_gb":25},"ports":[],"admin_mode":"preseeded"}],"next_cursor":null}`
	})
	s.Handle(http.MethodGet, "/ip-presets/{name}", func(r *mockapi.Request) (int, any) {
		return 200, `{"name":"cloudflare","cidrs":["173.245.48.0/20","2400:cb00::/32"],"updated_at":"2026-12-01T00:00:00Z","source":"https://example.org/ips"}`
	})
	s.Handle(http.MethodGet, "/pricing/rate-card", func(*mockapi.Request) (int, any) {
		return 200, `{"nominal_month_hours":730,"vat_rate_basis_points":750,"prices_include_vat":false,"dns_free_zones":1,"kubernetes_control_plane_minor":0,
"meters":[{"meter":"lb_waf","product":"networking","name":"WAF","kind":"charge","reference_quantity":730,"reference_unit":"hour",
 "prices":[{"currency":"NGN","priced":true,"unit_price_micros":5000000,"reference_amount_micros":3650000000,"reference_amount_minor":3650},{"currency":"USD","priced":false,"unit_price_micros":null,"reference_amount_micros":null,"reference_amount_minor":null}]}],
"plans":[{"slug":"starter","name":"Starter","vcpu":1,"memory_mb":1024,"disk_gb":25,"prices":[{"currency":"NGN","server":{"priced":true,"amount_minor":900000,"unpriced_reason":null},"server_without_public_address":{"priced":true,"amount_minor":700000,"unpriced_reason":null},"kubernetes_node":{"priced":false,"amount_minor":null,"unpriced_reason":"not_priced"}}]}],
"appliance_load_balancer":[{"currency":"NGN","priced":true,"amount_minor":500000,"unpriced_reason":null}],"object_storage_monthly_minimum":[]}`
	})
	s.Handle(http.MethodGet, "/iam/actions", func(*mockapi.Request) (int, any) {
		return 200, `{"data":[{"action":"tunnels:Delete","service":"tunnels","description":"Delete a tunnel","resource_types":["tunnel"],"read":false,"destructive":true},
{"action":"tunnels:Read","service":"tunnels","description":"Read tunnels","resource_types":["tunnel"],"read":true}],"next_cursor":null}`
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: `
data "pantechdynamics_apps" "all" {}
data "pantechdynamics_apps" "cms" {
  category = "cms"
}
data "pantechdynamics_ip_preset" "cf" {
  name = "cloudflare"
}
data "pantechdynamics_rate_card" "ngn" {
  currency = "NGN"
}
data "pantechdynamics_iam_actions" "tunnels" {
  service = "tunnels"
}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("data.pantechdynamics_apps.all", "apps.#", "2"),
				resource.TestCheckResourceAttr("data.pantechdynamics_apps.cms", "apps.#", "1"),
				resource.TestCheckResourceAttr("data.pantechdynamics_apps.cms", "apps.0.min_disk_gb", "25"),
				resource.TestCheckResourceAttr("data.pantechdynamics_apps.cms", "apps.0.ports.0.port", "443"),
				resource.TestCheckResourceAttr("data.pantechdynamics_ip_preset.cf", "cidrs.#", "2"),
				resource.TestCheckResourceAttr("data.pantechdynamics_rate_card.ngn", "meters.0.prices.#", "1"),
				resource.TestCheckResourceAttr("data.pantechdynamics_rate_card.ngn", "meters.0.prices.0.unit_price_micros", "5000000"),
				resource.TestCheckResourceAttr("data.pantechdynamics_rate_card.ngn", "plans.0.prices.0.server_monthly_minor", "900000"),
				resource.TestCheckNoResourceAttr("data.pantechdynamics_rate_card.ngn", "plans.0.prices.0.kubernetes_node_monthly_minor"),
				resource.TestCheckResourceAttr("data.pantechdynamics_rate_card.ngn", "vat_rate_basis_points", "750"),
				resource.TestCheckResourceAttr("data.pantechdynamics_iam_actions.tunnels", "actions.0.destructive", "true"),
				resource.TestCheckResourceAttr("data.pantechdynamics_iam_actions.tunnels", "actions.1.destructive", "false"),
			),
		}},
	})
}

func TestCatalogueDataSourcesRefuseBadInput(t *testing.T) {
	mockapi.RequireTerraform(t)
	mockapi.New(t)
	for cfg, want := range map[string]string{
		"data \"pantechdynamics_ip_preset\" \"x\" {\n  name = \"akamai\"\n}":  "cloudflare",
		"data \"pantechdynamics_rate_card\" \"x\" {\n  currency = \"EUR\"\n}": "NGN",
	} {
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps:                    []resource.TestStep{{Config: cfg, PlanOnly: true, ExpectError: regexp.MustCompile(want)}},
		})
	}
}

// Apps not enabled for the organization: the error says what to do.
func TestAppsNotEnabledIsExplained(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/apps", func(*mockapi.Request) (int, any) {
		return 403, mockapi.Problem(403, "APPS_NOT_ENABLED", "One-click apps are not enabled for your organization yet.")
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps:                    []resource.TestStep{{Config: `data "pantechdynamics_apps" "all" {}`, ExpectError: regexp.MustCompile(`APPS_NOT_ENABLED`)}},
	})
}
