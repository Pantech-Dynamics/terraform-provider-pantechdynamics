package tunnels_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

const online = `{"id":"tun_1","name":"myapp","hostname":"myapp.pfargotunnel.com","url":"https://myapp.pfargotunnel.com","description":"demo","status":"online",
 "takedown_reason":null,"connections":[{"edge":"edge-1","client_version":"1.0.0","os":"linux","arch":"amd64","client_address":"203.0.113.9","connected_at":"2026-12-27T10:00:00Z"},
 {"edge":"edge-2","client_version":"1.0.0","os":"linux","arch":"amd64","client_address":"203.0.113.9","connected_at":"2026-12-27T10:00:01Z"}],
 "last_seen_at":"2026-12-27T10:15:00Z","traffic_this_month":{"bytes_in":10,"bytes_out":20,"requests":3},
 "custom_domains":[{"id":"tud_1","hostname":"app.example.com","status":"verified","serving":true}],
 "run_command":"pantech-tunnel http 3000 --name myapp","created_at":"2026-12-01T09:00:00Z"}`

const takenDown = `{"id":"tun_2","name":"other","hostname":"other.pfargotunnel.com","url":"https://other.pfargotunnel.com","description":"","status":"taken_down",
 "takedown_reason":"phishing","connections":[],"last_seen_at":null,"traffic_this_month":{"bytes_in":0,"bytes_out":0,"requests":0},
 "custom_domains":[],"run_command":"pantech-tunnel http 3000 --name other","created_at":"2026-12-02T09:00:00Z"}`

// Every page is read, and every attribute comes from the API's answer.
func TestTunnelsListsEveryPage(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/tunnels", func(r *mockapi.Request) (int, any) {
		if c := r.Query["cursor"]; len(c) == 1 && c[0] == "p2" {
			return 200, `{"data":[` + takenDown + `],"next_cursor":null}`
		}
		return 200, `{"data":[` + online + `],"next_cursor":"p2"}`
	})
	const ds = "data.pantechdynamics_tunnels.all"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: `data "pantechdynamics_tunnels" "all" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "id", "tunnels"),
				resource.TestCheckResourceAttr(ds, "tunnels.#", "2"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.id", "tun_1"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.name", "myapp"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.hostname", "myapp.pfargotunnel.com"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.url", "https://myapp.pfargotunnel.com"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.description", "demo"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.status", "online"),
				resource.TestCheckNoResourceAttr(ds, "tunnels.0.takedown_reason"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.connections", "2"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.last_seen_at", "2026-12-27T10:15:00Z"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.bytes_in_this_month", "10"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.bytes_out_this_month", "20"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.requests_this_month", "3"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.custom_domains.#", "1"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.custom_domains.0.id", "tud_1"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.custom_domains.0.hostname", "app.example.com"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.custom_domains.0.status", "verified"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.custom_domains.0.serving", "true"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.run_command", "pantech-tunnel http 3000 --name myapp"),
				resource.TestCheckResourceAttr(ds, "tunnels.0.created_at", "2026-12-01T09:00:00Z"),
				resource.TestCheckResourceAttr(ds, "tunnels.1.id", "tun_2"),
				resource.TestCheckResourceAttr(ds, "tunnels.1.status", "taken_down"),
				resource.TestCheckResourceAttr(ds, "tunnels.1.takedown_reason", "phishing"),
				resource.TestCheckResourceAttr(ds, "tunnels.1.connections", "0"),
				resource.TestCheckNoResourceAttr(ds, "tunnels.1.last_seen_at"),
				resource.TestCheckResourceAttr(ds, "tunnels.1.custom_domains.#", "0"),
			),
		}},
	})
}

func TestTunnelsEmpty(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/tunnels", func(*mockapi.Request) (int, any) { return 200, `{"data":[],"next_cursor":null}` })
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: `data "pantechdynamics_tunnels" "all" {}`,
			Check:  resource.TestCheckResourceAttr("data.pantechdynamics_tunnels.all", "tunnels.#", "0"),
		}},
	})
}

// The month so far and, when the organization is billed, the prices.
func TestTunnelSummaryWithPrices(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/tunnel-summary", func(*mockapi.Request) (int, any) {
		return 200, `{"domain":"pfargotunnel.com","edges":[{"id":"edge-1","address":"edge-1.pfargotunnel.com:7000"}],
"client_download_url":"https://downloads.example/pantech-tunnel/latest/","period_start":"2026-12-01T00:00:00Z","period_end":"2027-01-01T00:00:00Z",
"tunnels":2,"free_tunnels":1,"billable_tunnels":1,"max_tunnels":25,"data_bytes":1073741824,"free_data_bytes":536870912,"billable_data_bytes":536870912,
"data_capped":true,"interstitial":true,"prices":{"currency":"NGN","extra_tunnel_monthly_minor":200000,"data_per_gb_micros":10000000000}}`
	})
	const ds = "data.pantechdynamics_tunnel_summary.this"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: `data "pantechdynamics_tunnel_summary" "this" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "id", "tunnel_summary"),
				resource.TestCheckResourceAttr(ds, "domain", "pfargotunnel.com"),
				resource.TestCheckResourceAttr(ds, "client_download_url", "https://downloads.example/pantech-tunnel/latest/"),
				resource.TestCheckResourceAttr(ds, "period_start", "2026-12-01T00:00:00Z"),
				resource.TestCheckResourceAttr(ds, "period_end", "2027-01-01T00:00:00Z"),
				resource.TestCheckResourceAttr(ds, "tunnels", "2"),
				resource.TestCheckResourceAttr(ds, "free_tunnels", "1"),
				resource.TestCheckResourceAttr(ds, "billable_tunnels", "1"),
				resource.TestCheckResourceAttr(ds, "max_tunnels", "25"),
				resource.TestCheckResourceAttr(ds, "data_bytes", "1073741824"),
				resource.TestCheckResourceAttr(ds, "free_data_bytes", "536870912"),
				resource.TestCheckResourceAttr(ds, "billable_data_bytes", "536870912"),
				resource.TestCheckResourceAttr(ds, "data_capped", "true"),
				resource.TestCheckResourceAttr(ds, "interstitial", "true"),
				resource.TestCheckResourceAttr(ds, "currency", "NGN"),
				resource.TestCheckResourceAttr(ds, "extra_tunnel_monthly_minor", "200000"),
				resource.TestCheckResourceAttr(ds, "data_per_gb_micros", "10000000000"),
			),
		}},
	})
}

// Without prices (not billed yet) and without a download address, those
// attributes are null rather than zero.
func TestTunnelSummaryWithoutPrices(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/tunnel-summary", func(*mockapi.Request) (int, any) {
		return 200, `{"domain":"pfargotunnel.com","edges":[],"client_download_url":null,"period_start":"2026-12-01T00:00:00Z","period_end":"2027-01-01T00:00:00Z",
"tunnels":0,"free_tunnels":1,"billable_tunnels":0,"max_tunnels":25,"data_bytes":0,"free_data_bytes":536870912,"billable_data_bytes":0,
"data_capped":false,"interstitial":false,"prices":null}`
	})
	const ds = "data.pantechdynamics_tunnel_summary.this"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: `data "pantechdynamics_tunnel_summary" "this" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "tunnels", "0"),
				resource.TestCheckResourceAttr(ds, "data_capped", "false"),
				resource.TestCheckNoResourceAttr(ds, "client_download_url"),
				resource.TestCheckNoResourceAttr(ds, "currency"),
				resource.TestCheckNoResourceAttr(ds, "extra_tunnel_monthly_minor"),
				resource.TestCheckNoResourceAttr(ds, "data_per_gb_micros"),
			),
		}},
	})
}

// An organization without tunnels is told how to get access, by both data
// sources; other refusals carry the API's sentence.
func TestTunnelDataSourcesExplainRefusals(t *testing.T) {
	mockapi.RequireTerraform(t)
	for _, c := range []struct {
		config, path string
	}{
		{`data "pantechdynamics_tunnels" "all" {}`, "/tunnels"},
		{`data "pantechdynamics_tunnel_summary" "this" {}`, "/tunnel-summary"},
	} {
		s := mockapi.New(t)
		s.Handle(http.MethodGet, c.path, func(*mockapi.Request) (int, any) {
			return 403, mockapi.Problem(403, "TUNNELS_NOT_ENABLED", "Pantech Tunnel is not available to this organization yet.")
		})
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps:                    []resource.TestStep{{Config: c.config, ExpectError: regexp.MustCompile(`closed beta(.|\n)*Contact Pantech support`)}},
		})
		s = mockapi.New(t)
		s.Handle(http.MethodGet, c.path, func(*mockapi.Request) (int, any) {
			return 403, mockapi.Problem(403, "FORBIDDEN", "Your access policies do not allow tunnels:Read.")
		})
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps:                    []resource.TestStep{{Config: c.config, ExpectError: regexp.MustCompile(`do not\s+allow\s+tunnels:Read`)}},
		})
	}
}
