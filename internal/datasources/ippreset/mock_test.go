package ippreset_test

import (
	"net/http"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

const cfg = `
data "pantechdynamics_ip_preset" "cf" {
  name = "cloudflare"
}`

const ds = "data.pantechdynamics_ip_preset.cf"

// Every attribute comes from the API's answer, the ranges in its order.
func TestIPPresetReadsEveryAttribute(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	var asked string
	s.Handle(http.MethodGet, "/ip-presets/{name}", func(r *mockapi.Request) (int, any) {
		asked = r.Vars["name"]
		return 200, `{"name":"cloudflare","cidrs":["173.245.48.0/20","103.21.244.0/22","2400:cb00::/32"],"updated_at":"2026-12-01T08:30:00Z","source":"https://example.org/ips"}`
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: cfg,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "id", "cloudflare"),
				resource.TestCheckResourceAttr(ds, "name", "cloudflare"),
				resource.TestCheckResourceAttr(ds, "cidrs.#", "3"),
				resource.TestCheckResourceAttr(ds, "cidrs.0", "173.245.48.0/20"),
				resource.TestCheckResourceAttr(ds, "cidrs.1", "103.21.244.0/22"),
				resource.TestCheckResourceAttr(ds, "cidrs.2", "2400:cb00::/32"),
				resource.TestCheckResourceAttr(ds, "updated_at", "2026-12-01T08:30:00Z"),
				resource.TestCheckResourceAttr(ds, "source", "https://example.org/ips"),
			),
		}},
	})
	if asked != "cloudflare" {
		t.Fatalf("asked for preset %q", asked)
	}
}

// A preset that has never changed has no updated_at, and an empty list of
// ranges is an empty list, not null.
func TestIPPresetNullsAndEmpties(t *testing.T) {
	mockapi.RequireTerraform(t)
	s := mockapi.New(t)
	s.Handle(http.MethodGet, "/ip-presets/{name}", func(*mockapi.Request) (int, any) {
		return 200, `{"name":"cloudflare","cidrs":[],"updated_at":null,"source":"https://example.org/ips"}`
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: cfg,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "cidrs.#", "0"),
				resource.TestCheckNoResourceAttr(ds, "updated_at"),
			),
		}},
	})
}

// A missing preset names the attribute and lists the presets; any other
// refusal shows the API's own sentence.
func TestIPPresetErrors(t *testing.T) {
	mockapi.RequireTerraform(t)
	for name, c := range map[string]struct {
		status int
		code   string
		want   string
	}{
		"not found": {404, "IP_PRESET_NOT_FOUND", "IP preset not found(.|\n)*The presets are: cloudflare"},
		"forbidden": {403, "FORBIDDEN", "Error reading the IP preset(.|\n)*403 FORBIDDEN: Your key may not read\\s+presets"},
	} {
		t.Run(name, func(t *testing.T) {
			s := mockapi.New(t)
			s.Handle(http.MethodGet, "/ip-presets/{name}", func(*mockapi.Request) (int, any) {
				return c.status, mockapi.Problem(c.status, c.code, "Your key may not read presets.")
			})
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps:                    []resource.TestStep{{Config: cfg, ExpectError: regexp.MustCompile(c.want)}},
			})
		})
	}
}

// Only known presets are accepted, before any request is made.
func TestIPPresetRefusesAnUnknownName(t *testing.T) {
	mockapi.RequireTerraform(t)
	mockapi.New(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config:      "data \"pantechdynamics_ip_preset\" \"x\" {\n  name = \"../../admin\"\n}",
			PlanOnly:    true,
			ExpectError: regexp.MustCompile("cloudflare"),
		}},
	})
}
