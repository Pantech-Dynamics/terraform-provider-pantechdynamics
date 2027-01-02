package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"
)

const kubernetesCostsJSON = `{"cluster_id":"k8s_1","currency":"NGN","from":"2026-12-01","to":"2027-01-01","group_by":"workload",
"status":{"state":"collecting","enabled":true,"usage_available":true,"last_sample_at":"2027-01-02T09:55:00Z"},"priced":true,
"total_minor":1000,"allocated_minor":600,"idle_minor":300,"shared_minor":100,
"items":[{"namespace":"shop","workload":"api","kind":"Deployment","cost_minor":600,"cpu_cost_minor":400,"memory_cost_minor":200,
"cpu_request_core_hours":12.5,"cpu_used_core_hours":3.25,"memory_request_gib_hours":40,"memory_used_gib_hours":22.75,"restarts":2,"oom_kills":1}],
"daily":[{"date":"2026-12-01","total_minor":1000,"allocated_minor":600,"idle_minor":300,"shared_minor":100}],
"forecast":{"month":"2027-01","month_to_date_minor":50,"projected_month_minor":1550,"basis_days":1},
"coverage":{"observed_node_hours":48.5}}`

func TestKubernetesCosts(t *testing.T) {
	ctx := context.Background()

	t.Run("costs pass the window and grouping as a query", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/kubernetes-clusters/k8s_1/costs" {
				t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			}
			if got := r.URL.RawQuery; got != "from=2026-12-01&group_by=workload&to=2027-01-01" {
				t.Fatalf("query = %s", got)
			}
			_, _ = w.Write([]byte(kubernetesCostsJSON))
		})
		got, err := c.GetKubernetesClusterCosts(ctx, "k8s_1", KubernetesCostQuery{From: "2026-12-01", To: "2027-01-01", GroupBy: "workload"})
		if err != nil {
			t.Fatalf("GetKubernetesClusterCosts: %v", err)
		}
		if *got.TotalMinor != 1000 || *got.Items[0].Workload != "api" || got.Items[0].CPUUsedCoreHours != 3.25 || got.Forecast.ProjectedMonthMinor != 1550 || got.Coverage.ObservedNodeHours != 48.5 {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("no query when every field takes the default; unpriced amounts are nil", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.RawQuery != "" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = w.Write([]byte(`{"cluster_id":"k8s_1","currency":null,"from":"2026-12-03","to":"2027-01-02","group_by":"namespace",
"status":{"state":"waiting","enabled":true,"usage_available":false,"last_sample_at":null},"priced":false,
"total_minor":null,"allocated_minor":null,"idle_minor":null,"shared_minor":null,"items":[],"daily":[],"forecast":null,"coverage":{"observed_node_hours":0}}`))
		})
		got, err := c.GetKubernetesClusterCosts(ctx, "k8s_1", KubernetesCostQuery{})
		if err != nil || got.TotalMinor != nil || got.Currency != nil || got.Forecast != nil || got.Status.LastSampleAt != nil {
			t.Fatalf("got = %+v, %v", got, err)
		}
	})

	t.Run("cost insights get and set; a deleted cluster is ErrNotFound", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/v1/kubernetes-clusters/k8s_1/cost-insights" {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"status":404,"code":"KUBERNETES_CLUSTER_NOT_FOUND","detail":"gone","request_id":"req_1"}`))
				return
			}
			switch r.Method {
			case http.MethodGet:
				_, _ = w.Write([]byte(`{"cluster_id":"k8s_1","enabled":true,"status":{"state":"collecting","enabled":true,"usage_available":true,"last_sample_at":null}}`))
			case http.MethodPut:
				body, _ := io.ReadAll(r.Body)
				if string(body) != `{"enabled":false}` || r.Header.Get("Idempotency-Key") == "" {
					t.Fatalf("put body = %s", body)
				}
				_, _ = w.Write([]byte(`{"cluster_id":"k8s_1","enabled":false,"status":{"state":"off","enabled":false,"usage_available":false,"last_sample_at":null}}`))
			}
		})
		got, err := c.GetKubernetesCostInsights(ctx, "k8s_1")
		if err != nil || !got.Enabled || got.Status.State != "collecting" {
			t.Fatalf("get = %+v, %v", got, err)
		}
		got, err = c.SetKubernetesCostInsights(ctx, "k8s_1", false)
		if err != nil || got.Enabled || got.Status.State != "off" {
			t.Fatalf("set = %+v, %v", got, err)
		}
		if _, err := c.GetKubernetesCostInsights(ctx, "k8s_2"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("deleted cluster: err = %v", err)
		}
	})

	t.Run("setting is retried after a 503 with the same key", func(t *testing.T) {
		var keys []string
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			keys = append(keys, r.Header.Get("Idempotency-Key"))
			if len(keys) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"cluster_id":"k8s_1","enabled":true,"status":{"state":"waiting","enabled":true,"usage_available":false,"last_sample_at":null}}`))
		})
		if _, err := c.SetKubernetesCostInsights(ctx, "k8s_1", true); err != nil {
			t.Fatalf("SetKubernetesCostInsights: %v", err)
		}
		if len(keys) != 2 || keys[0] != keys[1] {
			t.Fatalf("keys = %v", keys)
		}
	})
}
