package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strconv"
	"testing"
)

const alertRuleJSON = `{"id":"alr_1","type":"vm_burst","title":"Many servers created","enabled":true,
"parameters":{"count":7,"window_minutes":10},"channels":{"email":true,"email_recipients":["usr_a"],"inbox":true,"webhook":false},
"cooldown_minutes":30,"firing":false,"last_fired_at":null,"last_evaluated_at":"2027-01-02T10:00:00Z","created_by_user_id":"usr_1",
"version":1,"created_at":"2027-01-02T10:00:00Z","updated_at":"2027-01-02T10:00:00Z"}`

func TestAlertRules(t *testing.T) {
	ctx := context.Background()

	t.Run("create sends only what is set, with an idempotency key", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/alert-rules" || r.Header.Get("Idempotency-Key") == "" {
				t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			}
			body, _ := io.ReadAll(r.Body)
			want := `{"type":"vm_burst","parameters":{"count":7},"cooldown_minutes":30}`
			if string(body) != want {
				t.Fatalf("body = %s\nwant   %s", body, want)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(alertRuleJSON))
		})
		cooldown := int64(30)
		got, err := c.CreateAlertRule(ctx, CreateAlertRuleRequest{Type: "vm_burst", Parameters: map[string]int64{"count": 7}, CooldownMinutes: &cooldown})
		if err != nil {
			t.Fatalf("CreateAlertRule: %v", err)
		}
		if got.ID != "alr_1" || got.Parameters["window_minutes"] != 10 || got.Channels.EmailRecipients[0] != "usr_a" || got.CooldownMinutes != 30 || got.CreatedAt == nil || got.LastFiredAt != nil {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("create is retried after a 503 with the same key, because it replays", func(t *testing.T) {
		var keys []string
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			if len(keys) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(alertRuleJSON))
		})
		if _, err := c.CreateAlertRule(ctx, CreateAlertRuleRequest{Type: "vm_burst"}); err != nil {
			t.Fatalf("CreateAlertRule: %v", err)
		}
		if len(keys) != 2 || keys[0] == "" || keys[0] != keys[1] {
			t.Fatalf("keys = %v", keys)
		}
	})

	t.Run("a renewal in grace carries grace_until", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusPaymentRequired)
			_, _ = w.Write([]byte(`{"status":402,"code":"PRO_RENEWAL_REQUIRED","detail":"renew","request_id":"req_1","grace_until":"2027-01-09T00:00:00Z","amount_needed_minor":null}`))
		})
		_, err := c.GetAlertRule(ctx, "alr_1")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != CodeProRenewalRequired || apiErr.GraceUntil != "2027-01-09T00:00:00Z" {
			t.Fatalf("err = %#v", err)
		}
	})

	t.Run("a second rule of a type and a missing Pro are typed", func(t *testing.T) {
		for _, tc := range []struct {
			status int
			code   string
		}{{409, CodeAlertRuleExists}, {402, CodeProRequired}} {
			c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"status":` + strconv.Itoa(tc.status) + `,"code":"` + tc.code + `","detail":"x","request_id":"req_1"}`))
			})
			_, err := c.CreateAlertRule(ctx, CreateAlertRuleRequest{Type: "vm_burst"})
			if !HasCode(err, tc.code) || errors.Is(err, ErrNotFound) {
				t.Fatalf("%s: err = %v", tc.code, err)
			}
		}
	})

	t.Run("get reads one rule; ALERT_RULE_NOT_FOUND is ErrNotFound", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				t.Fatalf("method %s", r.Method)
			}
			switch r.URL.Path {
			case "/v1/alert-rules/alr_1":
				_, _ = w.Write([]byte(alertRuleJSON))
			default:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"status":404,"code":"ALERT_RULE_NOT_FOUND","detail":"gone","request_id":"req_2"}`))
			}
		})
		got, err := c.GetAlertRule(ctx, "alr_1")
		if err != nil || got.Type != "vm_burst" {
			t.Fatalf("GetAlertRule = %+v, %v", got, err)
		}
		if _, err := c.GetAlertRule(ctx, "alr_2"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing rule: err = %v", err)
		}
	})

	t.Run("the list carries the rules and the type catalogue", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/alert-rules" {
				t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"data":[` + alertRuleJSON + `],"next_cursor":null,
"alert_types":[{"type":"vm_burst","title":"Many servers created","description":"d","cadence":"minute","severity":"warning",
"parameters":[{"name":"count","description":"c","default":5,"min":2,"max":1000}]}],"database_alert_rules":{"managed_on":"database"}}`))
		})
		rules, err := c.ListAlertRules(ctx)
		if err != nil || len(rules) != 1 || rules[0].ID != "alr_1" {
			t.Fatalf("ListAlertRules = %+v, %v", rules, err)
		}
		types, err := c.ListAlertTypes(ctx)
		if err != nil || len(types) != 1 || types[0].Parameters[0].Max != 1000 || types[0].Cadence != "minute" {
			t.Fatalf("ListAlertTypes = %+v, %v", types, err)
		}
	})

	t.Run("update sends only the change; delete treats ALERT_RULE_NOT_FOUND as not found", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/alert-rules/alr_1" {
				t.Fatalf("path %s", r.URL.Path)
			}
			switch r.Method {
			case http.MethodPatch:
				body, _ := io.ReadAll(r.Body)
				if string(body) != `{"enabled":false}` {
					t.Fatalf("patch body = %s", body)
				}
				_, _ = w.Write([]byte(alertRuleJSON))
			case http.MethodDelete:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"status":404,"code":"ALERT_RULE_NOT_FOUND","detail":"gone","request_id":"req_2"}`))
			default:
				t.Fatalf("method %s", r.Method)
			}
		})
		off := false
		if _, err := c.UpdateAlertRule(ctx, "alr_1", UpdateAlertRuleRequest{Enabled: &off}); err != nil {
			t.Fatalf("UpdateAlertRule: %v", err)
		}
		if err := c.DeleteAlertRule(ctx, "alr_1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("DeleteAlertRule: err = %v", err)
		}
	})

	t.Run("an empty update is recognised", func(t *testing.T) {
		if !(UpdateAlertRuleRequest{Parameters: map[string]int64{}}).Empty() {
			t.Fatal("an empty parameter map is no change")
		}
		on := true
		if (UpdateAlertRuleRequest{Enabled: &on}).Empty() {
			t.Fatal("enabled is a change")
		}
	})
}
