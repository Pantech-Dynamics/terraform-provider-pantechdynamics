package alertrule_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/mockapi"
)

// paramSpec is one parameter of a type in the mock's catalogue.
type paramSpec struct {
	def, min, max int64
}

// mockTypes is part of the API's catalogue: enough types to test with.
var mockTypes = map[string]struct {
	title  string
	params map[string]paramSpec
}{
	"vm_burst":    {"Many servers created", map[string]paramSpec{"count": {5, 2, 1000}, "window_minutes": {10, 1, 1440}}},
	"team_change": {"Team change", map[string]paramSpec{}},
}

// mockAlerts answers the alert rule routes the way the API does: one rule
// per type (409 ALERT_RULE_EXISTS), no single read, parameters rendered in
// full with their defaults and merged by PATCH, channels replaced as a
// whole, and 402 PRO_REQUIRED for an organization without Pantech Pro.
type mockAlerts struct {
	mu    sync.Mutex
	rules map[string]*client.AlertRule
	next  int
	noPro bool
}

func newMockAlerts(t *testing.T) (*mockAlerts, *mockapi.Server) {
	m := &mockAlerts{rules: map[string]*client.AlertRule{}}
	s := mockapi.New(t)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	gone := mockapi.Problem(404, client.CodeAlertRuleNotFound, "No alert rule with this id exists in your organization.")
	proRequired := mockapi.Problem(402, client.CodeProRequired, "Monitoring and alerts are part of Pantech Pro.")

	s.Handle(http.MethodGet, "/alert-rules", func(*mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.noPro {
			return 402, proRequired
		}
		list := []client.AlertRule{}
		for _, r := range m.rules {
			list = append(list, *r)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		return 200, map[string]any{"data": list, "next_cursor": nil, "database_alert_rules": map[string]string{"managed_on": "database"}}
	})
	s.Handle(http.MethodPost, "/alert-rules", func(r *mockapi.Request) (int, any) {
		var req struct {
			Type            string                `json:"type"`
			Enabled         *bool                 `json:"enabled"`
			Parameters      map[string]int64      `json:"parameters"`
			Channels        *client.AlertChannels `json:"channels"`
			CooldownMinutes *int64                `json:"cooldown_minutes"`
		}
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.noPro {
			return 402, proRequired
		}
		spec, ok := mockTypes[req.Type]
		if !ok {
			return 422, fieldProblem("type", "UNKNOWN_ALERT_TYPE", "is not a known alert type")
		}
		for _, x := range m.rules {
			if x.Type == req.Type {
				return 409, mockapi.Problem(409, client.CodeAlertRuleExists, "Your organization already has a rule of this type. Change that rule instead.")
			}
		}
		params := map[string]int64{}
		for k, p := range spec.params {
			params[k] = p.def
		}
		if problem := mergeParams(spec.params, params, req.Parameters); problem != nil {
			return 422, problem
		}
		m.next++
		rule := &client.AlertRule{ID: fmt.Sprintf("alr_%d", m.next), Type: req.Type, Title: spec.title, Enabled: true, Parameters: params,
			Channels: client.AlertChannels{Email: true, Inbox: true, EmailRecipients: []string{}}, CooldownMinutes: 60, Version: 1, CreatedAt: &now, UpdatedAt: &now}
		if req.Enabled != nil {
			rule.Enabled = *req.Enabled
		}
		if req.Channels != nil {
			rule.Channels = normalized(*req.Channels)
		}
		if req.CooldownMinutes != nil {
			rule.CooldownMinutes = *req.CooldownMinutes
		}
		m.rules[rule.ID] = rule
		return 201, rule
	})
	s.Handle(http.MethodPatch, "/alert-rules/{id}", func(r *mockapi.Request) (int, any) {
		var req client.UpdateAlertRuleRequest
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		rule, ok := m.rules[r.Vars["id"]]
		if !ok {
			return 404, gone
		}
		if req.Parameters != nil {
			if problem := mergeParams(mockTypes[rule.Type].params, rule.Parameters, req.Parameters); problem != nil {
				return 422, problem
			}
		}
		if req.Enabled != nil {
			rule.Enabled = *req.Enabled
		}
		if req.Channels != nil {
			rule.Channels = normalized(*req.Channels)
		}
		if req.CooldownMinutes != nil {
			rule.CooldownMinutes = *req.CooldownMinutes
		}
		rule.Version++
		return 200, rule
	})
	s.Handle(http.MethodDelete, "/alert-rules/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if _, ok := m.rules[r.Vars["id"]]; !ok {
			return 404, gone
		}
		delete(m.rules, r.Vars["id"])
		return 204, nil
	})
	return m, s
}

func fieldProblem(field, code, message string) map[string]any {
	p := mockapi.Problem(422, "VALIDATION_FAILED", "One or more fields are invalid.")
	p["errors"] = []client.FieldError{{Field: field, Code: code, Message: message}}
	return p
}

func mergeParams(specs map[string]paramSpec, into, in map[string]int64) map[string]any {
	for k, v := range in {
		p, ok := specs[k]
		if !ok {
			return fieldProblem("parameters."+k, "UNKNOWN_PARAMETER", "is not a parameter of this type")
		}
		if v < p.min || v > p.max {
			return fieldProblem("parameters."+k, "OUT_OF_RANGE", fmt.Sprintf("must be between %d and %d", p.min, p.max))
		}
	}
	for k, v := range in {
		into[k] = v
	}
	return nil
}

func normalized(c client.AlertChannels) client.AlertChannels {
	if c.EmailRecipients == nil {
		c.EmailRecipients = []string{}
	}
	return c
}

// setCount changes a rule's count outside Terraform.
func (m *mockAlerts) setCount(n int64) func() {
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, r := range m.rules {
			r.Parameters["count"] = n
		}
	}
}

func (m *mockAlerts) deleteAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rules = map[string]*client.AlertRule{}
}

const rule = "pantechdynamics_alert_rule.servers"

func ruleConfig(body string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_alert_rule" "servers" {
  type = "vm_burst"
%s
}
`, body)
}

// Alert rules through Terraform: create with some parameters and the
// default channels; read back with no diff; change in place with only the
// changes sent; import by id and by type; drift; a dropped parameter warns
// and sends nothing; a rule deleted outside Terraform is planned again.
func TestAlertRuleAgainstAMockAPI(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockAlerts(t)

	updated := ruleConfig(`
  enabled          = false
  cooldown_minutes = 30
  parameters = {
    count          = 7
    window_minutes = 20
  }
  channels = {
    email            = true
    email_recipients = ["usr_b", "usr_a"]
    webhook          = true
  }`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{
				Config: ruleConfig(`  parameters = { count = 7 }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr(rule, "id", regexp.MustCompile(`^alr_`)),
					resource.TestCheckResourceAttr(rule, "title", "Many servers created"),
					resource.TestCheckResourceAttr(rule, "enabled", "true"),
					resource.TestCheckResourceAttr(rule, "parameters.%", "1"),
					resource.TestCheckResourceAttr(rule, "parameters.count", "7"),
					resource.TestCheckResourceAttr(rule, "effective_parameters.%", "2"),
					resource.TestCheckResourceAttr(rule, "effective_parameters.window_minutes", "10"),
					resource.TestCheckResourceAttr(rule, "channels.email", "true"),
					resource.TestCheckResourceAttr(rule, "channels.inbox", "true"),
					resource.TestCheckResourceAttr(rule, "channels.webhook", "false"),
					resource.TestCheckResourceAttr(rule, "channels.email_recipients.#", "0"),
					resource.TestCheckResourceAttr(rule, "cooldown_minutes", "60"),
					resource.TestCheckResourceAttr(rule, "created_at", "2027-01-02T10:00:00Z"),
				),
			},
			{Config: ruleConfig(`  parameters = { count = 7 }`), PlanOnly: true},
			{
				Config: updated,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(rule, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rule, "enabled", "false"),
					resource.TestCheckResourceAttr(rule, "cooldown_minutes", "30"),
					resource.TestCheckResourceAttr(rule, "parameters.window_minutes", "20"),
					resource.TestCheckResourceAttr(rule, "channels.inbox", "false"),
					resource.TestCheckResourceAttr(rule, "channels.webhook", "true"),
					resource.TestCheckResourceAttr(rule, "channels.email_recipients.#", "2"),
					resource.TestCheckTypeSetElemAttr(rule, "channels.email_recipients.*", "usr_a"),
				),
			},
			{Config: updated, PlanOnly: true},
			{ResourceName: rule, ImportState: true, ImportStateVerify: true, ImportStateVerifyIgnore: []string{"parameters"}},
			{ResourceName: rule, ImportState: true, ImportStateId: "vm_burst", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"parameters"}},
			// Changed outside Terraform: the configured parameter is put back.
			{PreConfig: m.setCount(9), Config: updated, PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: updated, Check: resource.TestCheckResourceAttr(rule, "effective_parameters.count", "7")},
			// Dropping window_minutes from the map sends nothing; the rule keeps 20.
			{
				Config: ruleConfig(`
  enabled          = false
  cooldown_minutes = 30
  parameters       = { count = 7 }
  channels = {
    email            = true
    email_recipients = ["usr_b", "usr_a"]
    webhook          = true
  }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rule, "parameters.%", "1"),
					resource.TestCheckResourceAttr(rule, "effective_parameters.window_minutes", "20"),
				),
			},
			// Deleted outside Terraform: planned again.
			{PreConfig: m.deleteAll, Config: updated, PlanOnly: true, ExpectNonEmptyPlan: true},
		},
	})

	if n := s.CountWrites("PATCH /alert-rules/"); n != 2 {
		t.Errorf("%d PATCHes, want 2 (the change, then putting count back; dropping a parameter sends none)", n)
	}
	var last map[string]json.RawMessage
	_ = json.Unmarshal(s.LastBody("PATCH /alert-rules/alr_1"), &last)
	if len(last) != 1 || string(last["parameters"]) != `{"count":7}` {
		t.Errorf("the last PATCH = %s, want only parameters.count", s.LastBody("PATCH /alert-rules/alr_1"))
	}
}

// The first update sends only what changed: count stays 7, so it is left out.
func TestAlertRuleUpdateSendsOnlyTheChange(t *testing.T) {
	mockapi.RequireTerraform(t)
	_, s := newMockAlerts(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: ruleConfig(`  parameters = { count = 7 }`)},
			{Config: ruleConfig(`
  parameters = {
    count          = 7
    window_minutes = 20
  }`)},
		},
	})
	body := string(s.LastBody("PATCH /alert-rules/alr_1"))
	if body != `{"parameters":{"window_minutes":20}}` {
		t.Errorf("PATCH body = %s", body)
	}
}

// A second rule of a type is refused, and the error names the existing
// rule and how to import it.
func TestAlertRuleExistsSuggestsImport(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, _ := newMockAlerts(t)
	now := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	m.rules["alr_77"] = &client.AlertRule{ID: "alr_77", Type: "vm_burst", Title: "Many servers created", Enabled: true,
		Parameters: map[string]int64{"count": 5, "window_minutes": 10}, Channels: client.AlertChannels{Email: true, Inbox: true, EmailRecipients: []string{}},
		CooldownMinutes: 60, CreatedAt: &now}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: ruleConfig(""), ExpectError: regexp.MustCompile(`Alert rule already exists`)},
			{Config: ruleConfig(""), ExpectError: regexp.MustCompile(`alr_77`)},
		},
	})
}

// An organization without Pantech Pro gets a clear diagnostic.
func TestAlertRuleProRequired(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, _ := newMockAlerts(t)
	m.noPro = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps:                    []resource.TestStep{{Config: ruleConfig(""), ExpectError: regexp.MustCompile(`Pantech Pro required`)}},
	})
}

// A parameter out of range is reported on its own key.
func TestAlertRuleFieldErrors(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockAlerts(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: ruleConfig(`  parameters = { count = 5000 }`), ExpectError: regexp.MustCompile(`OUT_OF_RANGE`)},
			{Config: ruleConfig(`  parameters = { surprise = 1 }`), ExpectError: regexp.MustCompile(`UNKNOWN_PARAMETER`)},
		},
	})
}

// Plan-time checks stop what the API would refuse before anything is sent.
func TestAlertRulePlanTimeChecks(t *testing.T) {
	mockapi.RequireTerraform(t)
	for _, tc := range []struct {
		name, cfg, want string
	}{
		{"no channel", `  channels = { webhook = false }`, `No alert channel`},
		{"cooldown", `  cooldown_minutes = 1`, `cooldown_minutes`},
		{"recipient", `  channels = { email = true, email_recipients = ["bob@example.com"] }`, `Invalid email recipient`},
		{"negative", `  parameters = { count = -1 }`, `Invalid alert parameter`},
		{"parameter name", `  parameters = { "Count" = 1 }`, `Invalid alert parameter`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			newMockAlerts(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps:                    []resource.TestStep{{Config: ruleConfig(tc.cfg), PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)}},
			})
		})
	}
	t.Run("type", func(t *testing.T) {
		newMockAlerts(t)
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps: []resource.TestStep{{Config: strings.Replace(ruleConfig(""), `"vm_burst"`, `"VM Burst"`, 1), PlanOnly: true,
				ExpectError: regexp.MustCompile(`Invalid alert type`)}},
		})
	})
}
