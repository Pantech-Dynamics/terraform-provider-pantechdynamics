package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// Problem codes the Kubernetes cost endpoints return.
const (
	// CodeKubernetesCostsUnavailable means the cost breakdown cannot be read
	// right now; it is worth retrying in a minute.
	CodeKubernetesCostsUnavailable = "KUBERNETES_COSTS_UNAVAILABLE"
	// CodeInvalidCostWindow refuses from and to that are not days as
	// YYYY-MM-DD, from before to, at most 92 days apart.
	CodeInvalidCostWindow = "INVALID_COST_WINDOW"
	// CodeInvalidCostGroupBy refuses a group_by other than namespace or
	// workload.
	CodeInvalidCostGroupBy = "INVALID_COST_GROUP_BY"
	// CodeKubernetesCostWindowTooLarge means the cluster's usage over the
	// window is too large to answer at once.
	CodeKubernetesCostWindowTooLarge = "KUBERNETES_COST_WINDOW_TOO_LARGE"
)

// KubernetesCostStatus is how collection of a cluster's costs is going.
// State is collecting, waiting, off, paused, excluded, not_running,
// unreachable or usage_unavailable.
type KubernetesCostStatus struct {
	State          string  `json:"state"`
	Enabled        bool    `json:"enabled"`
	UsageAvailable bool    `json:"usage_available"`
	LastSampleAt   *string `json:"last_sample_at"`
}

// KubernetesCostInsights is a cluster's cost collection setting.
type KubernetesCostInsights struct {
	ClusterID string               `json:"cluster_id"`
	Enabled   bool                 `json:"enabled"`
	Status    KubernetesCostStatus `json:"status"`
}

// setKubernetesCostInsightsRequest turns collection on or off. Enabled is
// required by the API, so it is never omitted.
type setKubernetesCostInsightsRequest struct {
	Enabled bool `json:"enabled"`
}

// KubernetesCostItem is one namespace's or workload's share of the cost.
// Amounts are nil when the nodes could not be priced.
type KubernetesCostItem struct {
	Namespace             *string `json:"namespace"`
	Workload              *string `json:"workload"`
	Kind                  *string `json:"kind"`
	CostMinor             *int64  `json:"cost_minor"`
	CPUCostMinor          *int64  `json:"cpu_cost_minor"`
	MemoryCostMinor       *int64  `json:"memory_cost_minor"`
	CPURequestCoreHours   float64 `json:"cpu_request_core_hours"`
	CPUUsedCoreHours      float64 `json:"cpu_used_core_hours"`
	MemoryRequestGiBHours float64 `json:"memory_request_gib_hours"`
	MemoryUsedGiBHours    float64 `json:"memory_used_gib_hours"`
	Restarts              int64   `json:"restarts"`
	OOMKills              int64   `json:"oom_kills"`
}

// KubernetesCostDay is one day of the window.
type KubernetesCostDay struct {
	Date           string `json:"date"`
	TotalMinor     *int64 `json:"total_minor"`
	AllocatedMinor *int64 `json:"allocated_minor"`
	IdleMinor      *int64 `json:"idle_minor"`
	SharedMinor    *int64 `json:"shared_minor"`
}

// KubernetesCostForecast is this month so far and where it is heading.
type KubernetesCostForecast struct {
	Month               string `json:"month"`
	MonthToDateMinor    int64  `json:"month_to_date_minor"`
	ProjectedMonthMinor int64  `json:"projected_month_minor"`
	BasisDays           int64  `json:"basis_days"`
}

// KubernetesCostCoverage says how much of the window was measured.
type KubernetesCostCoverage struct {
	ObservedNodeHours float64 `json:"observed_node_hours"`
}

// KubernetesCosts is a cluster's cost breakdown over a window of days.
type KubernetesCosts struct {
	ClusterID      string                  `json:"cluster_id"`
	Currency       *string                 `json:"currency"`
	From           string                  `json:"from"`
	To             string                  `json:"to"`
	GroupBy        string                  `json:"group_by"`
	Status         KubernetesCostStatus    `json:"status"`
	Priced         bool                    `json:"priced"`
	TotalMinor     *int64                  `json:"total_minor"`
	AllocatedMinor *int64                  `json:"allocated_minor"`
	IdleMinor      *int64                  `json:"idle_minor"`
	SharedMinor    *int64                  `json:"shared_minor"`
	Items          []KubernetesCostItem    `json:"items"`
	Daily          []KubernetesCostDay     `json:"daily"`
	Forecast       *KubernetesCostForecast `json:"forecast"`
	Coverage       KubernetesCostCoverage  `json:"coverage"`
}

// KubernetesCostQuery picks a breakdown's window and grouping. Empty fields
// take the API's defaults: the last 30 days up to and including today,
// grouped by namespace. To is exclusive.
type KubernetesCostQuery struct {
	From    string
	To      string
	GroupBy string
}

// GetKubernetesCostInsights returns whether a cluster's costs are collected.
func (c *Client) GetKubernetesCostInsights(ctx context.Context, clusterID string) (*KubernetesCostInsights, error) {
	var out KubernetesCostInsights
	if err := c.do(ctx, http.MethodGet, kubernetesClusterPath(clusterID)+"/cost-insights", nil, &out); err != nil {
		return nil, fmt.Errorf("getting cost insights of kubernetes cluster %s: %w", clusterID, err)
	}
	return &out, nil
}

// SetKubernetesCostInsights turns collection of a cluster's costs on or
// off. Setting it to what it already is changes nothing, so a retry is safe.
func (c *Client) SetKubernetesCostInsights(ctx context.Context, clusterID string, enabled bool) (*KubernetesCostInsights, error) {
	var out KubernetesCostInsights
	if err := c.do(ctx, http.MethodPut, kubernetesClusterPath(clusterID)+"/cost-insights", setKubernetesCostInsightsRequest{Enabled: enabled}, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("setting cost insights of kubernetes cluster %s: %w", clusterID, err)
	}
	return &out, nil
}

// GetKubernetesClusterCosts returns a cluster's cost breakdown.
func (c *Client) GetKubernetesClusterCosts(ctx context.Context, clusterID string, q KubernetesCostQuery) (*KubernetesCosts, error) {
	v := url.Values{}
	if q.From != "" {
		v.Set("from", q.From)
	}
	if q.To != "" {
		v.Set("to", q.To)
	}
	if q.GroupBy != "" {
		v.Set("group_by", q.GroupBy)
	}
	p := kubernetesClusterPath(clusterID) + "/costs"
	if len(v) > 0 {
		p += "?" + v.Encode()
	}
	var out KubernetesCosts
	if err := c.do(ctx, http.MethodGet, p, nil, &out); err != nil {
		return nil, fmt.Errorf("getting costs of kubernetes cluster %s: %w", clusterID, err)
	}
	return &out, nil
}
