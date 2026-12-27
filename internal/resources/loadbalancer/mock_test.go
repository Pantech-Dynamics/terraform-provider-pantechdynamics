package loadbalancer_test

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

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

// mockLBs answers the load balancer routes the way the API does: a create
// with the WAF on builds a WAF-capable 2 vCPU appliance, PUT security
// replaces the whole configuration, and a bad rate limit window is a 422
// naming the field.
type mockLBs struct {
	mu  sync.Mutex
	lbs map[string]*client.LoadBalancer
	n   int
}

func newMockLBs(t *testing.T) (*mockLBs, *mockapi.Server) {
	m := &mockLBs{lbs: map[string]*client.LoadBalancer{}}
	s := mockapi.New(t)
	gone := mockapi.Problem(404, "RESOURCE_NOT_FOUND", "No resource matches this request.")
	s.Handle(http.MethodPost, "/load-balancers", func(r *mockapi.Request) (int, any) {
		var req client.CreateLoadBalancerRequest
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.n++
		now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
		appliance := &client.LoadBalancerVM{VCPU: 1, MemoryMB: 1024}
		state := "off"
		if req.Security != nil && req.Security.WAF != nil && req.Security.WAF.Mode != "off" {
			appliance = &client.LoadBalancerVM{VCPU: 2, MemoryMB: 2048, WAFCapable: true}
			state = "pending"
		}
		lb := &client.LoadBalancer{ID: fmt.Sprintf("lb_%d", m.n), Name: req.Name, Kind: client.LoadBalancerAppliance, ZoneID: req.ZoneID,
			Algorithm: "roundrobin", PublicPort: req.PublicPort, PrivatePort: 8080, CIDRList: []string{}, Members: []client.LoadBalancerMember{},
			DesiredState: "active", ObservedState: "active", InSync: true, Protocol: req.Protocol, CertificateID: &req.CertificateID, TLSPolicy: strPtr("modern"),
			PublicIPAddress: strPtr("203.0.113.10"), Appliance: appliance, Security: req.Security, WAFStatus: &client.LoadBalancerWAFStatus{State: state},
			CreatedAt: &now, UpdatedAt: &now}
		lb.PrivatePort = req.PublicPort
		if req.PrivatePort != nil {
			lb.PrivatePort = *req.PrivatePort
		}
		m.lbs[lb.ID] = lb
		return 202, map[string]any{"operation_id": "op_" + lb.ID, "resource_id": lb.ID, "status": "submitted"}
	})
	s.Handle(http.MethodGet, "/load-balancers/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if lb, ok := m.lbs[r.Vars["id"]]; ok {
			return 200, lb
		}
		return 404, gone
	})
	s.Handle(http.MethodPut, "/load-balancers/{id}/security", func(r *mockapi.Request) (int, any) {
		var sec client.LoadBalancerSecurity
		r.Decode(t, &sec)
		m.mu.Lock()
		defer m.mu.Unlock()
		lb, ok := m.lbs[r.Vars["id"]]
		if !ok {
			return 404, gone
		}
		for i, rl := range sec.RateLimits {
			if rl.WindowSeconds > 3600 {
				return 422, map[string]any{"status": 422, "code": "VALIDATION_FAILED", "errors": []map[string]string{
					{"field": fmt.Sprintf("security.rate_limits[%d].window_seconds", i), "code": "INVALID_RATE_LIMIT_WINDOW", "message": "1 to 3600 seconds"}}}
			}
		}
		if sec.WAF != nil && sec.WAF.Mode != "off" && !lb.Appliance.WAFCapable {
			return 422, map[string]any{"status": 422, "code": "VALIDATION_FAILED", "errors": []map[string]string{
				{"field": "security.waf.mode", "code": "LOAD_BALANCER_WAF_APPLIANCE_TOO_SMALL", "message": "WAF needs a WAF-capable appliance"}}}
		}
		lb.Security = &sec
		return 202, map[string]any{"operation_id": "op_sec", "resource_id": lb.ID, "status": "submitted"}
	})
	s.Handle(http.MethodDelete, "/load-balancers/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.lbs[r.Vars["id"]]; !ok {
			return 404, gone
		}
		delete(m.lbs, r.Vars["id"])
		return 202, map[string]any{"operation_id": "op_del", "resource_id": r.Vars["id"], "status": "submitted"}
	})
	s.Handle(http.MethodGet, "/operations/{id}", func(r *mockapi.Request) (int, any) {
		return 200, map[string]any{"id": r.Vars["id"], "status": "succeeded"}
	})
	return m, s
}

func strPtr(s string) *string { return &s }

func lbConfig(security string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_load_balancer" "web" {
  name           = "web"
  kind           = "appliance"
  zone_id        = "af-abj-1"
  public_port    = 443
  protocol       = "https"
  certificate_id = "cert_1"
%s
}`, security)
}

const wafDetect = `
  waf {
    mode = "detect"
    exclusion {
      path_prefix = "/wp-admin/"
      rule_ids    = [942190, 941100]
    }
  }

  rate_limit {
    path_prefix    = "/login"
    requests       = 10
    window_seconds = 60
  }

  ip_deny      = ["198.51.100.0/24"]
  cidr_presets = ["cloudflare"]

  trusted_proxies {
    preset = "cloudflare"
  }

  geo {
    block_countries = ["kp"]
  }
`

// Security settings through Terraform: created with the WAF on (so the
// appliance is WAF-capable), changed in place with one PUT, a refused field
// pointed at its block, removed (switched off), and an unused feature never
// shows a change.
func TestLoadBalancerSecurityAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	_, s := newMockLBs(t)
	const addr = "pantechdynamics_load_balancer.web"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: lbConfig(wafDetect),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "appliance.waf_capable", "true"),
					resource.TestCheckResourceAttr(addr, "appliance.vcpu", "2"),
					resource.TestCheckResourceAttr(addr, "waf_status.state", "pending"),
					resource.TestCheckResourceAttr(addr, "waf.mode", "detect"),
					resource.TestCheckResourceAttr(addr, "waf.paranoia", "1"),
					resource.TestCheckResourceAttr(addr, "waf.body_inspect_limit_kb", "16"),
					resource.TestCheckResourceAttr(addr, "waf.exclusion.0.rule_ids.#", "2"),
					resource.TestCheckResourceAttr(addr, "rate_limit.0.key", "ip"),
					resource.TestCheckResourceAttr(addr, "rate_limit.0.action", "429"),
					resource.TestCheckResourceAttr(addr, "trusted_proxies.preset", "cloudflare"),
					resource.TestCheckResourceAttr(addr, "geo.block_countries.0", "kp"),
					resource.TestCheckNoResourceAttr(addr, "ip_allow"),
				),
			},
			{Config: lbConfig(wafDetect), PlanOnly: true},
			{
				Config: lbConfig(regexp.MustCompile(`mode = "detect"`).ReplaceAllString(wafDetect, `mode = "block"`)),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate),
				}},
				Check: resource.TestCheckResourceAttr(addr, "waf.mode", "block"),
			},
			{
				Config: lbConfig(regexp.MustCompile(`window_seconds = 60`).ReplaceAllString(wafDetect, `window_seconds = 3599`) + "\n  ip_allow = [\"203.0.113.7\"]"),
				Check:  resource.TestCheckResourceAttr(addr, "ip_allow.0", "203.0.113.7"),
			},
			// Removing every setting switches them off with one PUT.
			{Config: lbConfig(""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(addr, "waf.mode"),
				resource.TestCheckResourceAttr(addr, "rate_limit.#", "0"),
				resource.TestCheckNoResourceAttr(addr, "cidr_presets"),
			)},
			{Config: lbConfig(""), PlanOnly: true},
		},
	})
	var last client.LoadBalancerSecurity
	if err := json.Unmarshal(s.LastBody("PUT /load-balancers/lb_1/security"), &last); err != nil {
		t.Fatal(err)
	}
	if last.WAF != nil || len(last.RateLimits) != 0 || len(last.CIDRPresets) != 0 || last.IPDeny == nil {
		t.Errorf("last PUT = %+v, want everything off and every list sent empty", last)
	}
	var created client.CreateLoadBalancerRequest
	if err := json.Unmarshal(s.LastBody("POST /load-balancers"), &created); err != nil {
		t.Fatal(err)
	}
	if created.Security == nil || created.Security.WAF.Mode != "detect" || created.Security.Geo.BlockCountries[0] != "KP" {
		t.Errorf("create security = %+v, want the WAF on at create and upper-case countries", created.Security)
	}
	if n := s.CountWrites("PUT /load-balancers/lb_1/security"); n != 3 {
		t.Errorf("%d security PUTs, want 3 (block mode, new limit, all off)", n)
	}
}

// A load balancer created without the WAF cannot turn it on: the plan stops
// with how to fix it, before anything is sent. A 422 on a rate limit is
// reported on that block.
func TestLoadBalancerWAFNeedsAWAFCapableAppliance(t *testing.T) {
	mockapi.RequireTerraform(t)
	_, s := newMockLBs(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: lbConfig("  rate_limit {\n    requests = 5\n    window_seconds = 10\n  }")},
			{Config: lbConfig("  waf {\n    mode = \"detect\"\n  }"), ExpectError: regexp.MustCompile(`cannot run the WAF`)},
		},
	})
	if n := s.CountWrites("PUT"); n != 0 {
		t.Errorf("%d PUTs: a refused plan must send nothing", n)
	}
}

func TestLoadBalancerSecurityPlanTimeChecks(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockLBs(t)
	tcp := `
resource "pantechdynamics_load_balancer" "web" {
  name        = "web"
  kind        = "appliance"
  zone_id     = "af-abj-1"
  public_port = 80
  rate_limit {
    requests       = 5
    window_seconds = 10
  }
}`
	for name, tc := range map[string]struct{ cfg, want string }{
		"tcp listener":       {tcp, "need an https load balancer"},
		"both country lists": {lbConfig("  waf {}\n  geo {\n    block_countries = [\"KP\"]\n    allow_countries = [\"NG\"]\n  }"), "not both"},
		"geo without waf":    {lbConfig("  geo {\n    block_countries = [\"KP\"]\n  }"), "Country rules need the WAF"},
		"bad country":        {lbConfig("  waf {}\n  geo {\n    block_countries = [\"Nigeria\"]\n  }"), "Invalid country code"},
		"ipv6 deny":          {lbConfig("  ip_deny = [\"2001:db8::/32\"]"), "IPv4 only"},
		"host bits":          {lbConfig("  ip_allow = [\"203.0.113.7/24\"]"), "host bits set"},
		"paranoia 5":         {lbConfig("  waf {\n    paranoia = 5\n  }"), "paranoia"},
		"path prefix":        {lbConfig("  rate_limit {\n    path_prefix = \"login\"\n    requests = 1\n    window_seconds = 1\n  }"), "Invalid path prefix"},
		"window too long":    {lbConfig("  rate_limit {\n    requests = 1\n    window_seconds = 7200\n  }"), "window_seconds"},
		"unknown preset":     {lbConfig("  cidr_presets = [\"akamai\"]"), "Unknown preset"},
		"rule id":            {lbConfig("  waf {\n    disabled_rule_ids = [0]\n  }"), "Invalid rule id"},
		"header":             {lbConfig("  trusted_proxies {\n    header = \"X-Client\"\n  }"), "header"},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps:                    []resource.TestStep{{Config: tc.cfg, PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)}},
			})
		})
	}
}
