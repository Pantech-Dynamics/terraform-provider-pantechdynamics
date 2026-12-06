package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
)

const goalSampleJSON = `{"id":"goal_1","name":"Dev VMs at night","kind":"stop_on_schedule",
"template":{"instances":{"all":false,"instance_ids":[],"tag_key":"env","tag_value":"dev"},"schedule":{"stop_at":"19:00","start_at":"07:00","time_zone":"Africa/Lagos","days":["mon","fri"]},"volumes":false,"snapshots":false},
"approval_mode":"ask_every_change","status":"active","paused_reason":null,"paused_action":null,"created_by":"usr_1",
"created_at":"2026-12-06T10:00:00Z","updated_at":"2026-12-06T10:00:00Z","version":1}`

const goalNotFoundBody = `{"title":"Not found","status":404,"code":"NOT_FOUND","detail":"No goal with this id in your organization.","request_id":"req_9"}`

func TestGoals(t *testing.T) {
	ctx := context.Background()

	t.Run("create sends the template and an idempotency key", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/v1/goals" || r.Header.Get("Idempotency-Key") == "" {
				t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			}
			body, _ := io.ReadAll(r.Body)
			want := `{"name":"Dev VMs at night","kind":"stop_on_schedule","template":{"instances":{"tag_key":"env","tag_value":"dev"},"schedule":{"stop_at":"19:00","start_at":"07:00","days":["mon","fri"]}}}`
			if string(body) != want {
				t.Fatalf("body = %s\nwant   %s", body, want)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(goalSampleJSON))
		})
		env, dev := "env", "dev"
		got, err := c.CreateGoal(ctx, CreateGoalRequest{Name: "Dev VMs at night", Kind: GoalStopOnSchedule, Template: GoalTemplate{
			Instances: &GoalInstances{TagKey: &env, TagValue: &dev},
			Schedule:  &GoalSchedule{StopAt: "19:00", StartAt: "07:00", Days: []string{"mon", "fri"}},
		}})
		if err != nil {
			t.Fatalf("CreateGoal: %v", err)
		}
		if got.ID != "goal_1" || got.Template.Schedule.TimeZone != "Africa/Lagos" || *got.Template.Instances.TagKey != "env" || got.Version != 1 || got.CreatedAt == nil {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("create is retried after a 503 with the same key", func(t *testing.T) {
		var keys []string
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			if len(keys) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(goalSampleJSON))
		})
		if _, err := c.CreateGoal(ctx, CreateGoalRequest{Name: "x", Kind: GoalStopIdle}); err != nil {
			t.Fatalf("CreateGoal: %v", err)
		}
		if len(keys) != 2 || keys[0] != keys[1] {
			t.Fatalf("keys = %v", keys)
		}
	})

	t.Run("get, update and delete", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/goals/goal_1" {
				t.Fatalf("path %s", r.URL.Path)
			}
			switch r.Method {
			case http.MethodGet:
				_, _ = w.Write([]byte(goalSampleJSON))
			case http.MethodPatch:
				var body map[string]string
				_ = json.NewDecoder(r.Body).Decode(&body)
				if len(body) != 1 || body["status"] != "paused" {
					t.Fatalf("patch body = %v", body)
				}
				_, _ = w.Write([]byte(goalSampleJSON))
			case http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			}
		})
		if _, err := c.GetGoal(ctx, "goal_1"); err != nil {
			t.Fatal(err)
		}
		paused := GoalPaused
		if _, err := c.UpdateGoal(ctx, "goal_1", UpdateGoalRequest{Status: &paused}); err != nil {
			t.Fatal(err)
		}
		if err := c.DeleteGoal(ctx, "goal_1"); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("a missing goal is ErrNotFound", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(goalNotFoundBody))
		})
		if _, err := c.GetGoal(ctx, "goal_9"); !errors.Is(err, ErrNotFound) || !HasCode(err, "NOT_FOUND") {
			t.Fatalf("get err = %v", err)
		}
		if err := c.DeleteGoal(ctx, "goal_9"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("delete err = %v", err)
		}
	})

	t.Run("no route is not a missing goal", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"status":404,"code":"GATEWAY_NO_ROUTE"}`))
		})
		_, err := c.GetGoal(ctx, "goal_1")
		if errors.Is(err, ErrNotFound) || !errors.Is(err, ErrNoRoute) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("list follows the cursor", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("cursor") == "" {
				_, _ = w.Write([]byte(`{"data":[` + goalSampleJSON + `],"next_cursor":"c2"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[` + goalSampleJSON + `],"next_cursor":null}`))
		})
		goals, err := c.ListGoals(ctx)
		if err != nil || len(goals) != 2 {
			t.Fatalf("goals = %v, err = %v", goals, err)
		}
	})

	t.Run("refusals keep their code", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"status":403,"code":"GOAL_MODE_CREATOR_ONLY","detail":"Only the goal's creator can let it run changes without asking.","request_id":"req_3"}`))
		})
		mode := GoalAllowAll
		_, err := c.UpdateGoal(ctx, "goal_1", UpdateGoalRequest{ApprovalMode: &mode})
		if !HasCode(err, "GOAL_MODE_CREATOR_ONLY") || errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("malformed JSON", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`{`)) })
		if _, err := c.GetGoal(ctx, "goal_1"); err == nil {
			t.Fatal("want an error")
		}
	})
}

func TestGetResourceMap(t *testing.T) {
	ctx := context.Background()
	t.Run("success", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/resource-map" {
				t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			}
			_, _ = w.Write([]byte(`{"nodes":[{"id":"vm_1","kind":"instance","name":"web-1","status":"running","zone":"lagos-1","monthly_cost":{"amount_minor":412345,"currency":"NGN"}},
{"id":"bkt_1","kind":"bucket","name":"assets","status":"active","zone":null,"monthly_cost":null}],
"edges":[{"from":"vm_1","to":"vm_2","kind":"traffic","how_known":"measured","bytes_from_to":10,"bytes_to_from":20}],"partial":["function"]}`))
		})
		m, err := c.GetResourceMap(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Nodes) != 2 || m.Nodes[0].MonthlyCost.AmountMinor != 412345 || m.Nodes[1].Zone != nil || m.Nodes[1].MonthlyCost != nil {
			t.Fatalf("nodes = %+v", m.Nodes)
		}
		if e := m.Edges[0]; e.HowKnown != "measured" || *e.BytesFromTo != 10 || *e.BytesToFrom != 20 {
			t.Fatalf("edge = %+v", e)
		}
		if len(m.Partial) != 1 || m.Partial[0] != "function" {
			t.Fatalf("partial = %v", m.Partial)
		}
	})
	t.Run("unauthenticated", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":401,"code":"UNAUTHENTICATED"}`))
		})
		if _, err := c.GetResourceMap(ctx); !HasCode(err, "UNAUTHENTICATED") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("rate limited is retried", func(t *testing.T) {
		calls := 0
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			calls++
			if calls == 1 {
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = w.Write([]byte(`{"nodes":[],"edges":[],"partial":[]}`))
		})
		if _, err := c.GetResourceMap(ctx); err != nil || calls != 2 {
			t.Fatalf("err = %v, calls = %d", err, calls)
		}
	})
}
