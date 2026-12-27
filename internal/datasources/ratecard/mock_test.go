package ratecard_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

// rateCard has a meter priced in NGN only, a plan priced in both currencies
// (its Kubernetes node price in neither), and amounts in both.
const rateCard = `{"nominal_month_hours":730,"vat_rate_basis_points":750,"prices_include_vat":false,"dns_free_zones":1,"kubernetes_control_plane_minor":0,
"meters":[
 {"meter":"lb_waf","product":"networking","name":"Web application firewall","kind":"charge","reference_quantity":730,"reference_unit":"hour",
  "prices":[{"currency":"NGN","priced":true,"unit_price_micros":5000000,"reference_amount_micros":3650000000,"reference_amount_minor":3650},
            {"currency":"USD","priced":false,"unit_price_micros":null,"reference_amount_micros":null,"reference_amount_minor":null}]},
 {"meter":"tunnel_data","product":"tunnels","name":"Tunnel data","kind":"charge","reference_quantity":1024,"reference_unit":"MiB",
  "prices":[{"currency":"NGN","priced":true,"unit_price_micros":9765625,"reference_amount_micros":10000000000,"reference_amount_minor":10000},
            {"currency":"USD","priced":true,"unit_price_micros":6104,"reference_amount_micros":6250000,"reference_amount_minor":6}]}],
"plans":[{"slug":"starter","name":"Starter","vcpu":1,"memory_mb":1024,"disk_gb":25,"prices":[
  {"currency":"NGN","server":{"priced":true,"amount_minor":900000,"unpriced_reason":null},"server_without_public_address":{"priced":true,"amount_minor":700000,"unpriced_reason":null},"kubernetes_node":{"priced":false,"amount_minor":null,"unpriced_reason":"not_priced"}},
  {"currency":"USD","server":{"priced":true,"amount_minor":600,"unpriced_reason":null},"server_without_public_address":{"priced":true,"amount_minor":450,"unpriced_reason":null},"kubernetes_node":{"priced":false,"amount_minor":null,"unpriced_reason":"not_priced"}}]}],
"appliance_load_balancer":[{"currency":"NGN","priced":true,"amount_minor":500000,"unpriced_reason":null},{"currency":"USD","priced":false,"amount_minor":null,"unpriced_reason":"not_priced"}],
"object_storage_monthly_minimum":[]}`

func serve(t *testing.T) {
	t.Helper()
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/pricing/rate-card", func(*mockapi.Request) (int, any) { return 200, rateCard })
}

// Without currency, both currencies; the card-wide figures as sent.
func TestRateCardBothCurrencies(t *testing.T) {
	mockapi.RequireTerraform(t)
	serve(t)
	const ds = "data.pantechdynamics_rate_card.all"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: `data "pantechdynamics_rate_card" "all" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "id", "rate_card"),
				resource.TestCheckNoResourceAttr(ds, "currency"),
				resource.TestCheckResourceAttr(ds, "nominal_month_hours", "730"),
				resource.TestCheckResourceAttr(ds, "vat_rate_basis_points", "750"),
				resource.TestCheckResourceAttr(ds, "prices_include_vat", "false"),
				resource.TestCheckResourceAttr(ds, "dns_free_zones", "1"),
				resource.TestCheckResourceAttr(ds, "kubernetes_control_plane_minor", "0"),
				resource.TestCheckResourceAttr(ds, "meters.#", "2"),
				resource.TestCheckResourceAttr(ds, "meters.0.meter", "lb_waf"),
				resource.TestCheckResourceAttr(ds, "meters.0.product", "networking"),
				resource.TestCheckResourceAttr(ds, "meters.0.name", "Web application firewall"),
				resource.TestCheckResourceAttr(ds, "meters.0.kind", "charge"),
				resource.TestCheckResourceAttr(ds, "meters.0.reference_quantity", "730"),
				resource.TestCheckResourceAttr(ds, "meters.0.reference_unit", "hour"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.#", "2"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.0.currency", "NGN"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.0.priced", "true"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.0.unit_price_micros", "5000000"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.0.reference_amount_minor", "3650"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.1.currency", "USD"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.1.priced", "false"),
				resource.TestCheckNoResourceAttr(ds, "meters.0.prices.1.unit_price_micros"),
				resource.TestCheckNoResourceAttr(ds, "meters.0.prices.1.reference_amount_minor"),
				resource.TestCheckResourceAttr(ds, "meters.1.prices.1.unit_price_micros", "6104"),
				resource.TestCheckResourceAttr(ds, "plans.#", "1"),
				resource.TestCheckResourceAttr(ds, "plans.0.slug", "starter"),
				resource.TestCheckResourceAttr(ds, "plans.0.vcpu", "1"),
				resource.TestCheckResourceAttr(ds, "plans.0.memory_mb", "1024"),
				resource.TestCheckResourceAttr(ds, "plans.0.disk_gb", "25"),
				resource.TestCheckResourceAttr(ds, "plans.0.prices.#", "2"),
				resource.TestCheckResourceAttr(ds, "plans.0.prices.1.currency", "USD"),
				resource.TestCheckResourceAttr(ds, "plans.0.prices.1.server_monthly_minor", "600"),
				resource.TestCheckResourceAttr(ds, "plans.0.prices.1.server_without_public_address_monthly_minor", "450"),
				resource.TestCheckNoResourceAttr(ds, "plans.0.prices.1.kubernetes_node_monthly_minor"),
				resource.TestCheckResourceAttr(ds, "appliance_load_balancer.#", "2"),
				resource.TestCheckResourceAttr(ds, "appliance_load_balancer.0.amount_minor", "500000"),
				resource.TestCheckNoResourceAttr(ds, "appliance_load_balancer.1.amount_minor"),
				resource.TestCheckResourceAttr(ds, "object_storage_monthly_minimum.#", "0"),
			),
		}},
	})
}

// With currency, only that currency's prices; meters and plans stay listed
// even where they are not priced in it.
func TestRateCardOneCurrency(t *testing.T) {
	mockapi.RequireTerraform(t)
	serve(t)
	const ds = "data.pantechdynamics_rate_card.usd"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: "data \"pantechdynamics_rate_card\" \"usd\" {\n  currency = \"USD\"\n}",
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "currency", "USD"),
				resource.TestCheckResourceAttr(ds, "meters.#", "2"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.#", "1"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.0.currency", "USD"),
				resource.TestCheckResourceAttr(ds, "meters.0.prices.0.priced", "false"),
				resource.TestCheckResourceAttr(ds, "meters.1.prices.0.reference_amount_minor", "6"),
				resource.TestCheckResourceAttr(ds, "plans.0.prices.#", "1"),
				resource.TestCheckResourceAttr(ds, "plans.0.prices.0.server_monthly_minor", "600"),
				resource.TestCheckResourceAttr(ds, "appliance_load_balancer.#", "1"),
				resource.TestCheckResourceAttr(ds, "appliance_load_balancer.0.currency", "USD"),
				resource.TestCheckNoResourceAttr(ds, "appliance_load_balancer.0.amount_minor"),
			),
		}},
	})
}

// A refusal from the API is an error with its sentence; a currency the
// platform does not bill in is refused before any request.
func TestRateCardErrors(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/pricing/rate-card", func(*mockapi.Request) (int, any) {
		return 403, mockapi.Problem(403, "FORBIDDEN", "This key cannot read prices.")
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config:      `data "pantechdynamics_rate_card" "x" {}`,
			ExpectError: regexp.MustCompile(`Error reading the rate card(.|\n)*This key cannot\s+read prices`),
		}},
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config:      "data \"pantechdynamics_rate_card\" \"x\" {\n  currency = \"ngn\"\n}",
			PlanOnly:    true,
			ExpectError: regexp.MustCompile(`NGN`),
		}},
	})
}
