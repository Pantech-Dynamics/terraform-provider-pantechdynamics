package client

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

const instanceSizingSampleJSON = `{
	"instance_id": "vm_1",
	"plan": {"id": "plan_4", "name": "Business"},
	"monthly_price": {"amount_minor": 3400000, "currency": "NGN"},
	"month_to_date": {"amount_minor": 412345, "currency": "NGN"},
	"usage": {"window_days": 7, "cpu_avg_percent": 4.2, "cpu_p95_percent": 11.8, "memory_avg_percent": 18.5, "memory_p95_percent": 22.4, "disk_used_percent": null},
	"verdict": "too_big",
	"reason": "It uses at most 12% of its CPU.",
	"suggestion": {
		"plan": {"id": "plan_2", "name": "Starter"},
		"monthly_price": {"amount_minor": 1700000, "currency": "NGN"},
		"monthly_difference": {"amount_minor": -1700000, "currency": "NGN"},
		"how": "new_instance"
	},
	"source": "measured_in_vm",
	"as_of": "2026-12-04T10:00:00Z"
}`

func TestGetInstanceSizing(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/instances/vm_1/sizing" {
				t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			}
			_, _ = w.Write([]byte(instanceSizingSampleJSON))
		})

		got, err := c.GetInstanceSizing(ctx, "vm_1")
		if err != nil {
			t.Fatalf("GetInstanceSizing: %v", err)
		}
		if got.InstanceID != "vm_1" || got.Plan.Name != "Business" || got.MonthlyPrice == nil || got.MonthlyPrice.AmountMinor != 3400000 || got.MonthToDate == nil || got.MonthToDate.AmountMinor != 412345 ||
			got.Verdict != SizeTooBig || got.AsOf == nil {
			t.Fatalf("got = %+v", got)
		}
		if u := got.Usage; u.WindowDays != 7 || u.CPUP95Percent == nil || *u.CPUP95Percent != 11.8 || u.DiskUsedPercent != nil {
			t.Fatalf("usage = %+v", got.Usage)
		}
		if g := got.Suggestion; g == nil || g.Plan.ID != "plan_2" || g.MonthlyDifference.AmountMinor != -1700000 || g.How != SizeByNewInstance {
			t.Fatalf("suggestion = %+v", got.Suggestion)
		}
	})

	t.Run("not enough data has no suggestion", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"instance_id":"vm_1","plan":{"id":"plan_2","name":"Starter"},"monthly_price":null,"month_to_date":null,"usage":{"window_days":0,"cpu_avg_percent":null,"cpu_p95_percent":null,"memory_avg_percent":null,"memory_p95_percent":null,"disk_used_percent":null},"verdict":"not_enough_data","reason":"Less than a day.","suggestion":null,"source":"measured_by_platform","as_of":"2026-12-04T10:00:00Z"}`))
		})
		got, err := c.GetInstanceSizing(ctx, "vm_1")
		if err != nil {
			t.Fatalf("GetInstanceSizing: %v", err)
		}
		if got.Verdict != SizeNotEnoughData || got.Suggestion != nil || got.MonthlyPrice != nil || got.MonthToDate != nil || got.Usage.CPUAvgPercent != nil {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("idle with a partner recommendation", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"instance_id":"vm_1","plan":{"id":"plan_2","name":"Starter"},"monthly_price":null,"month_to_date":null,"usage":{"window_days":7,"cpu_avg_percent":0.4,"cpu_p95_percent":1,"memory_avg_percent":9,"memory_p95_percent":10,"disk_used_percent":12},"verdict":"idle","reason":"Almost nothing for a week.","partner_recommendation":true,"suggestion":null,"source":"measured_in_vm","as_of":"2026-12-04T10:00:00Z"}`))
		})
		got, err := c.GetInstanceSizing(ctx, "vm_1")
		if err != nil {
			t.Fatalf("GetInstanceSizing: %v", err)
		}
		if got.Verdict != SizeIdle || !got.PartnerRecommendation || got.Suggestion != nil {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("not found", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(notFoundBody))
		})
		_, err := c.GetInstanceSizing(ctx, "vm_1")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("unauthenticated", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":401,"code":"UNAUTHENTICATED"}`))
		})
		if _, err := c.GetInstanceSizing(ctx, "vm_1"); !HasCode(err, "UNAUTHENTICATED") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("retries 429 and 5xx, then succeeds", func(t *testing.T) {
		calls := 0
		c, waits := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			calls++
			switch calls {
			case 1:
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"status":429,"code":"RATE_LIMITED"}`))
			case 2:
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":503,"code":"SERVICE_UNAVAILABLE"}`))
			default:
				_, _ = w.Write([]byte(instanceSizingSampleJSON))
			}
		})
		if _, err := c.GetInstanceSizing(ctx, "vm_1"); err != nil {
			t.Fatalf("GetInstanceSizing: %v", err)
		}
		if calls != 3 || len(*waits) != 2 {
			t.Fatalf("calls = %d, waits = %v", calls, *waits)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{bad`))
		})
		if _, err := c.GetInstanceSizing(ctx, "vm_1"); err == nil {
			t.Fatal("expected decode error")
		}
	})
}
