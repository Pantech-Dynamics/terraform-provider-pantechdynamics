package client

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Verdicts on an instance's plan.
const (
	SizeRight         = "right_size"
	SizeTooSmall      = "too_small"
	SizeTooBig        = "too_big"
	SizeNotEnoughData = "not_enough_data"
	// SizeIdle: the instance did almost nothing for a week. No plan is
	// suggested, and nothing is ever stopped for you.
	SizeIdle = "idle"
)

// How a suggested plan is reached.
const (
	SizeByResize      = "resize"       // resize the instance in place
	SizeByNewInstance = "new_instance" // disks cannot shrink: create a smaller instance and move to it
)

// InstanceSizing is what an instance costs, how much of its plan it uses and
// whether the plan fits. Prices are before VAT, and nil when there is none.
type InstanceSizing struct {
	InstanceID   string      `json:"instance_id"`
	Plan         SizingPlan  `json:"plan"`
	MonthlyPrice *Money      `json:"monthly_price"`
	MonthToDate  *Money      `json:"month_to_date"`
	Usage        SizingUsage `json:"usage"`
	Verdict      string      `json:"verdict"`
	Reason       string      `json:"reason"`
	// PartnerRecommendation is true when our sizing partner's recommendation
	// produced or agreed with the advice. The advice only names Pantech plans.
	PartnerRecommendation bool            `json:"partner_recommendation"`
	Suggestion            *SizeSuggestion `json:"suggestion"`
	Source                string          `json:"source"`
	AsOf                  *time.Time      `json:"as_of"`
}

// SizingPlan names a plan.
type SizingPlan struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// SizingUsage is how much of its plan an instance used over WindowDays (at
// most 7; 0 without measurements), in percent. A figure is nil where it was not measured.
type SizingUsage struct {
	WindowDays       int64    `json:"window_days"`
	CPUAvgPercent    *float64 `json:"cpu_avg_percent"`
	CPUP95Percent    *float64 `json:"cpu_p95_percent"`
	MemoryAvgPercent *float64 `json:"memory_avg_percent"`
	MemoryP95Percent *float64 `json:"memory_p95_percent"`
	DiskUsedPercent  *float64 `json:"disk_used_percent"`
}

// SizeSuggestion is a plan that fits better. MonthlyDifference is negative
// when it costs less.
type SizeSuggestion struct {
	Plan              SizingPlan `json:"plan"`
	MonthlyPrice      Money      `json:"monthly_price"`
	MonthlyDifference Money      `json:"monthly_difference"`
	How               string     `json:"how"`
}

// GetInstanceSizing returns what an instance costs and whether its plan fits.
// It returns ErrNotFound when the instance does not exist.
func (c *Client) GetInstanceSizing(ctx context.Context, instanceID string) (*InstanceSizing, error) {
	var out InstanceSizing
	if err := c.do(ctx, http.MethodGet, instancePath(instanceID)+"/sizing", nil, &out); err != nil {
		return nil, fmt.Errorf("getting the sizing of instance %s: %w", instanceID, err)
	}
	return &out, nil
}
