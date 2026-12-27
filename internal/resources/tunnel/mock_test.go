package tunnel_test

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

// mockTunnels answers the tunnel, domain and credential routes the way the
// API does: a 404 TUNNEL_NOT_FOUND for another organization's id, no single
// read of a domain or credential, and a credential's secret only in the
// create response.
type mockTunnels struct {
	mu          sync.Mutex
	tunnels     map[string]*client.Tunnel
	domains     map[string]*client.TunnelDomain
	creds       map[string]*client.TunnelCredential
	next        int
	credCreates int
}

func newMockTunnels(t *testing.T) (*mockTunnels, *mockapi.Server) {
	m := &mockTunnels{tunnels: map[string]*client.Tunnel{}, domains: map[string]*client.TunnelDomain{}, creds: map[string]*client.TunnelCredential{}}
	s := mockapi.New(t)
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	tunnelGone := mockapi.Problem(404, client.CodeTunnelNotFound, "No tunnel with this id exists in the organization.")
	s.Handle(http.MethodPost, "/tunnels", func(r *mockapi.Request) (int, any) {
		var req client.CreateTunnelRequest
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.next++
		name := req.Name
		if name == "" {
			name = fmt.Sprintf("quiet-river-%d", m.next)
		}
		for _, x := range m.tunnels {
			if x.Name == name {
				return 409, mockapi.Problem(409, client.CodeTunnelNameTaken, "another tunnel has this name")
			}
		}
		tn := &client.Tunnel{ID: fmt.Sprintf("tun_%d", m.next), Name: name, Hostname: name + ".tunnels.example", URL: "https://" + name + ".tunnels.example",
			Description: req.Description, Status: "offline", Connections: []client.TunnelConnection{}, CustomDomains: []client.TunnelDomainSummary{},
			RunCommand: "pantech-tunnel http 3000 --name " + name, CreatedAt: &now}
		m.tunnels[tn.ID] = tn
		return 201, tn
	})
	s.Handle(http.MethodGet, "/tunnels", func(*mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		var list []client.Tunnel
		for _, x := range m.tunnels {
			list = append(list, *x)
		}
		return 200, mockapi.List(list)
	})
	s.Handle(http.MethodGet, "/tunnels/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if x, ok := m.tunnels[r.Vars["id"]]; ok {
			return 200, x
		}
		return 404, tunnelGone
	})
	s.Handle(http.MethodPatch, "/tunnels/{id}", func(r *mockapi.Request) (int, any) {
		var req struct {
			Description *string `json:"description"`
		}
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		x, ok := m.tunnels[r.Vars["id"]]
		if !ok {
			return 404, tunnelGone
		}
		if req.Description == nil {
			return 422, mockapi.Problem(422, "VALIDATION_FAILED", "description is required")
		}
		x.Description = *req.Description
		return 200, x
	})
	s.Handle(http.MethodDelete, "/tunnels/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.tunnels[r.Vars["id"]]; !ok {
			return 404, tunnelGone
		}
		delete(m.tunnels, r.Vars["id"])
		return 204, nil
	})
	s.Handle(http.MethodPost, "/tunnels/{id}/domains", func(r *mockapi.Request) (int, any) {
		var req client.AddTunnelDomainRequest
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.tunnels[r.Vars["id"]]; !ok {
			return 404, tunnelGone
		}
		m.next++
		deadline := now.Add(72 * time.Hour)
		d := &client.TunnelDomain{ID: fmt.Sprintf("tud_%d", m.next), TunnelID: r.Vars["id"], Hostname: req.Hostname, Status: "pending_verification",
			Records: []client.TunnelDNSRecord{
				{Type: "CNAME", Name: req.Hostname, Value: "edge.tunnels.example"},
				{Type: "TXT", Name: "_pantech-tunnel." + req.Hostname, Value: "pantech-tunnel-verify=abc"},
			}, VerificationDeadlineAt: &deadline, CreatedAt: &now}
		if req.CertificateID != "" {
			d.CertificateID = &req.CertificateID
		}
		m.domains[d.ID] = d
		return 201, d
	})
	s.Handle(http.MethodGet, "/tunnels/{id}/domains", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.tunnels[r.Vars["id"]]; !ok {
			return 404, tunnelGone
		}
		var list []client.TunnelDomain
		for _, d := range m.domains {
			if d.TunnelID == r.Vars["id"] {
				list = append(list, *d)
			}
		}
		return 200, mockapi.List(list)
	})
	s.Handle(http.MethodPatch, "/tunnels/{id}/domains/{did}", func(r *mockapi.Request) (int, any) {
		var req struct {
			CertificateID *string `json:"certificate_id"`
		}
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		d, ok := m.domains[r.Vars["did"]]
		if !ok || d.TunnelID != r.Vars["id"] {
			return 404, mockapi.Problem(404, client.CodeTunnelDomainNotFound, "no such custom domain on this tunnel")
		}
		d.CertificateID = req.CertificateID
		return 200, d
	})
	s.Handle(http.MethodDelete, "/tunnels/{id}/domains/{did}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.domains[r.Vars["did"]]; !ok {
			return 404, mockapi.Problem(404, client.CodeTunnelDomainNotFound, "no such custom domain on this tunnel")
		}
		delete(m.domains, r.Vars["did"])
		return 204, nil
	})
	s.Handle(http.MethodPost, "/tunnel-credentials", func(r *mockapi.Request) (int, any) {
		var req client.CreateTunnelCredentialRequest
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.next++
		m.credCreates++
		c := &client.TunnelCredential{ID: fmt.Sprintf("tuc_%d", m.next), Name: req.Name, Status: "active", CreatedAt: &now}
		out := map[string]any{"id": c.ID, "name": c.Name, "created_at": now, "secret": nil, "enrollment_code": nil}
		if req.Enrollment {
			exp := now.Add(15 * time.Minute)
			c.Status, c.EnrollmentExpiresAt = "pending_enrollment", &exp
			out["enrollment_code"], out["enrollment_expires_at"], out["login_command"] = "ABCDE-FGHIJ", exp, "pantech-tunnel login --code ABCDE-FGHIJ"
		} else {
			out["secret"], out["login_command"] = "ptc_s3cr3t_"+c.ID, "pantech-tunnel login --secret-stdin"
		}
		out["status"] = c.Status
		m.creds[c.ID] = c
		return 201, out
	})
	s.Handle(http.MethodGet, "/tunnel-credentials", func(*mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		var list []client.TunnelCredential
		for _, c := range m.creds {
			list = append(list, *c)
		}
		return 200, mockapi.List(list)
	})
	s.Handle(http.MethodDelete, "/tunnel-credentials/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		c, ok := m.creds[r.Vars["id"]]
		if !ok {
			return 404, mockapi.Problem(404, client.CodeTunnelCredentialNotFound, "no such credential in this organization")
		}
		c.Status = "revoked"
		return 204, nil
	})
	s.Handle(http.MethodGet, "/tunnel-summary", func(*mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return 200, map[string]any{"domain": "tunnels.example", "edges": []any{}, "client_download_url": nil, "tunnels": len(m.tunnels), "free_tunnels": 1,
			"billable_tunnels": max(len(m.tunnels)-1, 0), "max_tunnels": 10, "data_bytes": 0, "free_data_bytes": 10737418240, "billable_data_bytes": 0,
			"data_capped": true, "interstitial": true, "prices": nil}
	})
	return m, s
}

func (m *mockTunnels) revokeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.creds {
		c.Status = "revoked"
	}
}

func (m *mockTunnels) deleteTunnels() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tunnels = map[string]*client.Tunnel{}
}

func tunnelConfig(description, cert string) string {
	certLine := ""
	if cert != "" {
		certLine = fmt.Sprintf("  certificate_id = %q", cert)
	}
	return fmt.Sprintf(`
resource "pantechdynamics_tunnel" "app" {
  name        = "my-app"
  description = %q
}

resource "pantechdynamics_tunnel_domain" "app" {
  tunnel_id = pantechdynamics_tunnel.app.id
  hostname  = "app.example.com"
%s
}

resource "pantechdynamics_tunnel_credential" "laptop" {
  name       = "laptop"
  enrollment = true
}

data "pantechdynamics_tunnels" "all" {
  depends_on = [pantechdynamics_tunnel_domain.app]
}

data "pantechdynamics_tunnel_summary" "this" {
  depends_on = [pantechdynamics_tunnel.app]
}
`, description, certLine)
}

// Tunnels through Terraform: create a tunnel, a custom domain and an
// enrollment credential; change the description and attach a certificate in
// place; import; a credential revoked outside Terraform is made again, and a
// deleted tunnel's domain leaves state; destroy.
func TestTunnelsAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockTunnels(t)
	const tun, dom, cred = "pantechdynamics_tunnel.app", "pantechdynamics_tunnel_domain.app", "pantechdynamics_tunnel_credential.laptop"
	var tunnelID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: tunnelConfig("staging API", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(tun, "id", regexp.MustCompile(`^tun_`)),
					resource.TestCheckResourceAttr(tun, "hostname", "my-app.tunnels.example"),
					resource.TestCheckResourceAttr(tun, "url", "https://my-app.tunnels.example"),
					resource.TestCheckResourceAttr(tun, "status", "offline"),
					resource.TestCheckResourceAttr(tun, "run_command", "pantech-tunnel http 3000 --name my-app"),
					resource.TestCheckResourceAttr(dom, "status", "pending_verification"),
					resource.TestCheckResourceAttr(dom, "records.#", "2"),
					resource.TestCheckResourceAttr(dom, "records.0.type", "CNAME"),
					resource.TestCheckResourceAttr(dom, "serving", "false"),
					resource.TestCheckNoResourceAttr(dom, "certificate_id"),
					resource.TestCheckResourceAttr(cred, "enrollment_code", "ABCDE-FGHIJ"),
					resource.TestCheckNoResourceAttr(cred, "secret"),
					resource.TestCheckResourceAttr(cred, "status", "pending_enrollment"),
					resource.TestCheckResourceAttr("data.pantechdynamics_tunnels.all", "tunnels.#", "1"),
					resource.TestCheckResourceAttr("data.pantechdynamics_tunnel_summary.this", "interstitial", "true"),
					resource.TestCheckResourceAttr("data.pantechdynamics_tunnel_summary.this", "max_tunnels", "10"),
					resource.TestCheckNoResourceAttr("data.pantechdynamics_tunnel_summary.this", "currency"),
					func(st *terraform.State) error { tunnelID = st.RootModule().Resources[tun].Primary.ID; return nil },
				),
			},
			{Config: tunnelConfig("staging API", ""), PlanOnly: true},
			{
				Config: tunnelConfig("staging API v2", "cert_1"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(tun, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(dom, plancheck.ResourceActionUpdate),
					plancheck.ExpectResourceAction(cred, plancheck.ResourceActionNoop),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(tun, "description", "staging API v2"),
					resource.TestCheckResourceAttrPtr(tun, "id", &tunnelID),
					resource.TestCheckResourceAttr(dom, "certificate_id", "cert_1"),
					resource.TestCheckResourceAttr(cred, "enrollment_code", "ABCDE-FGHIJ"),
				),
			},
			{ResourceName: tun, ImportState: true, ImportStateVerify: true},
			{
				ResourceName: dom, ImportState: true, ImportStateVerify: true,
				ImportStateIdFunc: func(st *terraform.State) (string, error) {
					r := st.RootModule().Resources[dom].Primary
					return r.Attributes["tunnel_id"] + "/" + r.ID, nil
				},
			},
			{ResourceName: cred, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"enrollment_code", "login_command", "secret"}},
			// Revoked outside Terraform: the next plan makes a new credential.
			{PreConfig: m.revokeAll, Config: tunnelConfig("staging API v2", "cert_1"), PlanOnly: true, ExpectNonEmptyPlan: true},
			{
				Config: tunnelConfig("staging API v2", "cert_1"),
				Check:  resource.TestCheckResourceAttr(cred, "status", "pending_enrollment"),
			},
			// The tunnel deleted outside Terraform: tunnel and domain are planned again.
			{PreConfig: m.deleteTunnels, Config: tunnelConfig("staging API v2", "cert_1"), PlanOnly: true, ExpectNonEmptyPlan: true},
		},
	})
	if n := m.credCreates; n != 2 {
		t.Errorf("%d credential creates, want 2", n)
	}
	// The mock numbers tunnels and credentials from one counter, and Terraform
	// creates them in parallel, so the tunnel's id is the one recorded above.
	var patch map[string]any
	if err := json.Unmarshal(s.LastBody("PATCH /tunnels/"+tunnelID), &patch); err != nil || patch["description"] != "staging API v2" {
		t.Errorf("tunnel patch = %v (%v)", patch, err)
	}
}

// A secret credential keeps its one-time secret in state, marked sensitive,
// and never reads it again.
func TestTunnelCredentialSecretAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockTunnels(t)
	const cred = "pantechdynamics_tunnel_credential.ci"
	cfg := `
resource "pantechdynamics_tunnel_credential" "ci" {
  name = "ci-runner"
}

output "login" {
  value     = pantechdynamics_tunnel_credential.ci.login_command
  sensitive = true
}`
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(cred, "secret", regexp.MustCompile(`^ptc_`)),
					resource.TestCheckNoResourceAttr(cred, "enrollment_code"),
					resource.TestCheckResourceAttr(cred, "enrollment", "false"),
					resource.TestCheckResourceAttr(cred, "status", "active"),
				),
			},
			{Config: cfg, PlanOnly: true},
		},
	})
}

func TestTunnelPlanTimeChecks(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockTunnels(t)
	for name, tc := range map[string]struct{ cfg, want string }{
		"upper-case name":  {`resource "pantechdynamics_tunnel" "x" { name = "MyApp" }`, "Invalid tunnel name"},
		"short name":       {`resource "pantechdynamics_tunnel" "x" { name = "ab" }`, "Invalid tunnel name"},
		"trailing dash":    {`resource "pantechdynamics_tunnel" "x" { name = "my-app-" }`, "Invalid tunnel name"},
		"apex host name":   {`resource "pantechdynamics_tunnel_domain" "x" { tunnel_id = "tun_1"` + "\n" + `hostname = "example.com" }`, "Host name too short"},
		"not a tunnel id":  {`resource "pantechdynamics_tunnel_domain" "x" { tunnel_id = "vm_1"` + "\n" + `hostname = "a.example.com" }`, "tun_"},
		"long description": {`resource "pantechdynamics_tunnel" "x" { description = "` + strings.Repeat("x", 256) + `" }`, "255"},
		"empty credential": {`resource "pantechdynamics_tunnel_credential" "x" { name = "" }`, "name"},
		"certificate kind": {`resource "pantechdynamics_tunnel_domain" "x" { tunnel_id = "tun_1"` + "\n" + `hostname = "a.example.com"` + "\n" + `certificate_id = "tun_1" }`, "cert_"},
	} {
		t.Run(name, func(t *testing.T) {
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps:                    []resource.TestStep{{Config: strings.Replace(strings.Replace(tc.cfg, "{ ", "{\n", 1), " }", "\n}", 1), PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)}},
			})
		})
	}
}

// A refused name is reported with the hint, and nothing is kept in state.
func TestTunnelNameTakenIsExplained(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, _ := newMockTunnels(t)
	m.tunnels["tun_x"] = &client.Tunnel{ID: "tun_x", Name: "taken"}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config:      `resource "pantechdynamics_tunnel" "x" { name = "taken" }`,
			ExpectError: regexp.MustCompile(`TUNNEL_NAME_TAKEN`),
		}},
	})
}
