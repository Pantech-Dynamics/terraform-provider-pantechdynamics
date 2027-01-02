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
// per type (409 ALERT_RULE_EXISTS, while a retry with the same
// Idempotency-Key returns the rule it made), a single read by id,
// parameters rendered in full with their defaults and merged by PATCH,
// channels replaced as a whole, and 402 PRO_REQUIRED for an organization
// without Pantech Pro.
type mockAlerts struct {
	mu        sync.Mutex
	rules     map[string]*client.AlertRule
	next      int
	noPro     bool
	renewal   bool // Pro's renewal is unpaid and in grace
	hideTypes bool // the list carries no catalogue
	creates   map[string]*client.AlertRule
}

func newMockAlerts(t *testing.T) (*mockAlerts, *mockapi.Server) {
	m := &mockAlerts{rules: map[string]*client.AlertRule{}, creates: map[string]*client.AlertRule{}}
	s := mockapi.New(t)
	now := time.Date(2027, 1, 2, 10, 0, 0, 0, time.UTC)
	gone := mockapi.Problem(404, client.CodeAlertRuleNotFound, "No alert rule with this id exists in your organization.")
	proRequired := mockapi.Problem(402, client.CodeProRequired, "Monitoring and alerts are part of Pantech Pro.")
	renewal := mockapi.Problem(402, client.CodeProRenewalRequired, "Pantech Pro's renewal could not be paid.")
	renewal["grace_until"] = "2027-01-09T00:00:00Z"
	gate := func() (int, any, bool) {
		switch {
		case m.noPro:
			return 402, proRequired, true
		case m.renewal:
			return 402, renewal, true
		}
		return 0, nil, false
	}

	s.Handle(http.MethodGet, "/alert-rules", func(*mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if status, body, stop := gate(); stop {
			return status, body
		}
		list := []client.AlertRule{}
		for _, r := range m.rules {
			list = append(list, *r)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		types := []client.AlertType{}
		if !m.hideTypes {
			for _, name := range []string{"team_change", "vm_burst"} {
				spec := mockTypes[name]
				t := client.AlertType{Type: name, Title: spec.title, Description: "d", Cadence: "minute", Severity: "warning", Parameters: []client.AlertParamSpec{}}
				for _, pn := range []string{"count", "window_minutes"} {
					if p, ok := spec.params[pn]; ok {
						t.Parameters = append(t.Parameters, client.AlertParamSpec{Name: pn, Description: pn, Default: p.def, Min: p.min, Max: p.max})
					}
				}
				types = append(types, t)
			}
		}
		return 200, map[string]any{"data": list, "next_cursor": nil, "alert_types": types, "database_alert_rules": map[string]string{"managed_on": "database"}}
	})
	s.Handle(http.MethodGet, "/alert-rules/{id}", func(r *mockapi.Request) (int, any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if status, body, stop := gate(); stop {
			return status, body
		}
		if rule, ok := m.rules[r.Vars["id"]]; ok {
			return 200, rule
		}
		return 404, gone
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
		if status, body, stop := gate(); stop {
			return status, body
		}
		// A create replays on its Idempotency-Key.
		if prev, ok := m.creates[r.Header.Get("Idempotency-Key")]; ok {
			return 201, prev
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
		m.creates[r.Header.Get("Idempotency-Key")] = rule
		return 201, rule
	})
	s.Handle(http.MethodPatch, "/alert-rules/{id}", func(r *mockapi.Request) (int, any) {
		var req client.UpdateAlertRuleRequest
		r.Decode(t, &req)
		m.mu.Lock()
		defer m.mu.Unlock()
		if status, body, stop := gate(); stop {
			return status, body
		}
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

func (m *mockAlerts) setRenewal(on bool) func() {
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.renewal = on
	}
}

func (m *mockAlerts) setHideTypes(on bool) func() {
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.hideTypes = on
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
			// Dropping window_minutes from the map puts it back to its default.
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
					resource.TestCheckResourceAttr(rule, "effective_parameters.window_minutes", "10"),
				),
			},
			// Pro's renewal in grace: refresh keeps the state with a warning,
			// so the plan updates the rule rather than creating it again.
			{
				PreConfig: m.setRenewal(true), Config: updated, PlanOnly: true, ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(rule, plancheck.ResourceActionUpdate),
				}},
			},
			{PreConfig: m.setRenewal(false), Config: updated, PlanOnly: true, ExpectNonEmptyPlan: true},
			// Deleted outside Terraform: planned again.
			{PreConfig: m.deleteAll, Config: updated, PlanOnly: true, ExpectNonEmptyPlan: true},
		},
	})

	if n := s.CountWrites("PATCH /alert-rules/"); n != 3 {
		t.Errorf("%d PATCHes, want 3 (the change, putting count back, resetting window_minutes)", n)
	}
	var last map[string]json.RawMessage
	_ = json.Unmarshal(s.LastBody("PATCH /alert-rules/alr_1"), &last)
	if len(last) != 1 || string(last["parameters"]) != `{"window_minutes":10}` {
		t.Errorf("the last PATCH = %s, want only parameters.window_minutes back to 10", s.LastBody("PATCH /alert-rules/alr_1"))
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
	m, _ := newMockAlerts(t)
	m.hideTypes = true // without the catalogue, the API's own answer is shown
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

// With the catalogue, a wrong type or parameter is caught at plan time,
// before anything is sent.
func TestAlertRuleCatalogueChecks(t *testing.T) {
	mockapi.RequireTerraform(t)
	for _, tc := range []struct{ cfg, want string }{
		{`  parameters = { count = 5000 }`, `Alert parameter out of range`},
		{`  parameters = { surprise = 1 }`, `Unknown alert parameter`},
	} {
		t.Run(tc.want, func(t *testing.T) {
			_, s := newMockAlerts(t)
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: mockapi.Factories(),
				Steps:                    []resource.TestStep{{Config: ruleConfig(tc.cfg), PlanOnly: true, ExpectError: regexp.MustCompile(tc.want)}},
			})
			if n := s.CountWrites("POST /alert-rules"); n != 0 {
				t.Errorf("%d creates sent", n)
			}
		})
	}
	t.Run("unknown type", func(t *testing.T) {
		newMockAlerts(t)
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps: []resource.TestStep{{Config: strings.Replace(ruleConfig(""), `"vm_burst"`, `"vm_bursts"`, 1), PlanOnly: true,
				ExpectError: regexp.MustCompile(`Unknown alert type`)}},
		})
	})
	t.Run("a type without parameters", func(t *testing.T) {
		newMockAlerts(t)
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps: []resource.TestStep{{Config: strings.Replace(ruleConfig(`  parameters = { count = 3 }`), `"vm_burst"`, `"team_change"`, 1), PlanOnly: true,
				ExpectError: regexp.MustCompile(`takes no parameters`)}},
		})
	})
}

// A renewal in grace refuses changes with when to renew.
func TestAlertRuleProRenewalRequired(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, _ := newMockAlerts(t)
	m.renewal = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: ruleConfig(""), ExpectError: regexp.MustCompile(`Pantech Pro renewal failed`)},
			{Config: ruleConfig(""), ExpectError: regexp.MustCompile(`2027-01-09`)},
		},
	})
}

// The alert_types data source lists the catalogue the API publishes.
func TestAlertTypesDataSource(t *testing.T) {
	mockapi.RequireTerraform(t)
	newMockAlerts(t)
	const ds = "data.pantechdynamics_alert_types.all"
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{{
			Config: `data "pantechdynamics_alert_types" "all" {}`,
			Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(ds, "id", "alert_types"),
				resource.TestCheckResourceAttr(ds, "alert_types.#", "2"),
				resource.TestCheckResourceAttr(ds, "alert_types.0.type", "team_change"),
				resource.TestCheckResourceAttr(ds, "alert_types.0.parameters.#", "0"),
				resource.TestCheckResourceAttr(ds, "alert_types.1.type", "vm_burst"),
				resource.TestCheckResourceAttr(ds, "alert_types.1.parameters.0.name", "count"),
				resource.TestCheckResourceAttr(ds, "alert_types.1.parameters.0.default", "5"),
				resource.TestCheckResourceAttr(ds, "alert_types.1.parameters.0.max", "1000"),
			),
		}},
	})
}

// Without a paid renewal the data source says until when to renew.
func TestAlertTypesDataSourceRenewal(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, _ := newMockAlerts(t)
	m.renewal = true
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps:                    []resource.TestStep{{Config: `data "pantechdynamics_alert_types" "all" {}`, ExpectError: regexp.MustCompile(`renew by 2027-01-09`)}},
	})
}

// A parameter whose value comes from another resource is not known at plan
// time. Its name is still checked then; its range is checked at apply, once
// the value is known, before anything is sent.
func TestAlertRuleParameterKnownOnlyAtApply(t *testing.T) {
	mockapi.RequireTerraform(t)
	later := func(input, params string) string {
		return fmt.Sprintf(`
resource "terraform_data" "x" {
  input = %s
}
`, input) + ruleConfig("  parameters = "+params)
	}
	t.Run("applies", func(t *testing.T) {
		_, s := newMockAlerts(t)
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps: []resource.TestStep{
				{
					Config: later("7", `{ count = terraform_data.x.output }`),
					Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr(rule, "parameters.count", "7"),
						resource.TestCheckResourceAttr(rule, "effective_parameters.count", "7"),
					),
				},
				{Config: later("7", `{ count = terraform_data.x.output }`), PlanOnly: true},
			},
		})
		if body := string(s.LastBody("POST /alert-rules")); !strings.Contains(body, `"parameters":{"count":7}`) {
			t.Errorf("create body = %s", body)
		}
	})
	t.Run("the range is checked once the value is known", func(t *testing.T) {
		_, s := newMockAlerts(t)
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps: []resource.TestStep{{Config: later("5000", `{ count = terraform_data.x.output }`),
				ExpectError: regexp.MustCompile(`Alert parameter out of range`)}},
		})
		if n := s.CountWrites("POST /alert-rules"); n != 0 {
			t.Errorf("%d creates sent", n)
		}
	})
	t.Run("the name is checked at plan time", func(t *testing.T) {
		newMockAlerts(t)
		resource.UnitTest(t, resource.TestCase{
			ProtoV6ProviderFactories: mockapi.Factories(),
			Steps: []resource.TestStep{{Config: later("7", `{ surprise = terraform_data.x.output }`), PlanOnly: true,
				ExpectError: regexp.MustCompile(`Unknown alert parameter`)}},
		})
	})
}

// An import cannot read the rule while Pro's renewal is unpaid, so it fails
// with when to renew instead of keeping a state with only the id.
func TestAlertRuleImportDuringRenewalFails(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, _ := newMockAlerts(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: ruleConfig(`  parameters = { count = 7 }`)},
			{
				PreConfig: m.setRenewal(true), Config: ruleConfig(`  parameters = { count = 7 }`),
				ResourceName: rule, ImportState: true, ImportStateId: "alr_1",
				ExpectError: regexp.MustCompile(`(?s)Can't import while the Pantech Pro renewal is unpaid.*Renew it by\s+2027-01-09T00:00:00Z.*retry\s+the\s+import`),
			},
			// Once renewed, the same import works.
			{
				PreConfig: m.setRenewal(false), Config: ruleConfig(`  parameters = { count = 7 }`),
				ResourceName: rule, ImportState: true, ImportStateId: "alr_1", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"parameters"},
			},
		},
	})
}

// A dropped parameter whose default cannot be read fails the update and
// changes nothing, so the next apply resets it instead of the rule silently
// keeping the old value.
func TestAlertRuleResetRetriedWhenCatalogueUnreadable(t *testing.T) {
	mockapi.RequireTerraform(t)
	m, s := newMockAlerts(t)
	both := ruleConfig(`
  parameters = {
    count          = 7
    window_minutes = 20
  }`)
	dropped := ruleConfig(`  parameters = { count = 7 }`)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: mockapi.Factories(),
		Steps: []resource.TestStep{
			{Config: both},
			{PreConfig: m.setHideTypes(true), Config: dropped, ExpectError: regexp.MustCompile(`Alert rule parameters not reset`)},
			// The failed update kept window_minutes in state: still planned.
			{PreConfig: m.setHideTypes(false), Config: dropped, PlanOnly: true, ExpectNonEmptyPlan: true},
			{
				Config: dropped,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rule, "parameters.%", "1"),
					resource.TestCheckResourceAttr(rule, "effective_parameters.window_minutes", "10"),
				),
			},
			{Config: dropped, PlanOnly: true},
		},
	})
	if n := s.CountWrites("PATCH /alert-rules/"); n != 1 {
		t.Errorf("%d PATCHes, want 1 (the reset, once the catalogue is back)", n)
	}
	if body := string(s.LastBody("PATCH /alert-rules/alr_1")); body != `{"parameters":{"window_minutes":10}}` {
		t.Errorf("PATCH body = %s", body)
	}
}
