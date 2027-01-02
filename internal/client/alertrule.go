package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Problem codes the alert rule endpoints return (Monitoring and alerts,
// part of Pantech Pro).
const (
	// CodeAlertRuleNotFound is the 404 for a rule not in the organization.
	CodeAlertRuleNotFound = "ALERT_RULE_NOT_FOUND"
	// CodeAlertRuleExists refuses a second rule of a type: each type is one
	// rule per organization. A retried create that succeeded answers it too.
	CodeAlertRuleExists = "ALERT_RULE_EXISTS"
	// CodeProRequired means the organization does not have Pantech Pro. It
	// is only answered after the permission check passes.
	CodeProRequired = "PRO_REQUIRED"
	// CodeAlertsUnavailable means alerts are not available on this
	// deployment yet.
	CodeAlertsUnavailable = "ALERTS_UNAVAILABLE"
)

// AlertChannels is where a rule's alerts go. An empty EmailRecipients sends
// email to the organization's active owners and admins.
type AlertChannels struct {
	Email           bool     `json:"email"`
	EmailRecipients []string `json:"email_recipients"`
	Inbox           bool     `json:"inbox"`
	Webhook         bool     `json:"webhook"`
}

// AlertRule is one of the organization's alert rules. Parameters always
// carries every parameter of the rule's type, with the defaults filled in.
type AlertRule struct {
	ID              string           `json:"id"`
	Type            string           `json:"type"`
	Title           string           `json:"title"`
	Enabled         bool             `json:"enabled"`
	Parameters      map[string]int64 `json:"parameters"`
	Channels        AlertChannels    `json:"channels"`
	CooldownMinutes int64            `json:"cooldown_minutes"`
	Firing          bool             `json:"firing"`
	LastFiredAt     *time.Time       `json:"last_fired_at"`
	LastEvaluatedAt *time.Time       `json:"last_evaluated_at"`
	CreatedByUserID string           `json:"created_by_user_id"`
	Version         int64            `json:"version"`
	CreatedAt       *time.Time       `json:"created_at"`
	UpdatedAt       *time.Time       `json:"updated_at"`
}

// CreateAlertRuleRequest adds a rule. Left out: enabled, email and inbox to
// the owners and admins, the type's default parameters and a 60-minute
// cooldown.
type CreateAlertRuleRequest struct {
	Type            string           `json:"type"`
	Enabled         *bool            `json:"enabled,omitempty"`
	Parameters      map[string]int64 `json:"parameters,omitempty"`
	Channels        *AlertChannels   `json:"channels,omitempty"`
	CooldownMinutes *int64           `json:"cooldown_minutes,omitempty"`
}

// UpdateAlertRuleRequest changes a rule. Nil fields keep their value, and
// Parameters is merged onto the rule's, so a parameter left out keeps its
// current value. Channels replaces the rule's channels as a whole.
type UpdateAlertRuleRequest struct {
	Enabled         *bool            `json:"enabled,omitempty"`
	Parameters      map[string]int64 `json:"parameters,omitempty"`
	Channels        *AlertChannels   `json:"channels,omitempty"`
	CooldownMinutes *int64           `json:"cooldown_minutes,omitempty"`
}

// Empty reports whether the change has nothing to send. Any PATCH starts the
// rule over (it stops firing and only later events count), so the provider
// never sends an empty one.
func (r UpdateAlertRuleRequest) Empty() bool {
	return r.Enabled == nil && len(r.Parameters) == 0 && r.Channels == nil && r.CooldownMinutes == nil
}

// ListAlertRules returns the organization's alert rules.
func (c *Client) ListAlertRules(ctx context.Context) ([]AlertRule, error) {
	rules, err := listAll[AlertRule](ctx, c, "/alert-rules")
	if err != nil {
		return nil, fmt.Errorf("listing alert rules: %w", err)
	}
	return rules, nil
}

// GetAlertRule returns one rule, or ErrNotFound. The API has no single read,
// so it lists the rules (there are at most one per type) and picks the one
// with this id.
func (c *Client) GetAlertRule(ctx context.Context, id string) (*AlertRule, error) {
	rules, err := c.ListAlertRules(ctx)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].ID == id {
			return &rules[i], nil
		}
	}
	return nil, fmt.Errorf("getting alert rule %s: %w", id, ErrNotFound)
}

// CreateAlertRule adds a rule. It is not retried on a lost response: the
// retry would be answered 409 ALERT_RULE_EXISTS, which the resource explains.
func (c *Client) CreateAlertRule(ctx context.Context, req CreateAlertRuleRequest) (*AlertRule, error) {
	var r AlertRule
	if err := c.do(ctx, http.MethodPost, "/alert-rules", req, &r); err != nil {
		return nil, fmt.Errorf("creating alert rule: %w", err)
	}
	return &r, nil
}

// UpdateAlertRule changes a rule. Setting the same values again has the same
// effect, so a retry is safe.
func (c *Client) UpdateAlertRule(ctx context.Context, id string, req UpdateAlertRuleRequest) (*AlertRule, error) {
	var r AlertRule
	if err := c.do(ctx, http.MethodPatch, alertRulePath(id), req, &r, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating alert rule %s: %w", id, err)
	}
	return &r, nil
}

// DeleteAlertRule deletes a rule. Its past alerts are kept.
func (c *Client) DeleteAlertRule(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, alertRulePath(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting alert rule %s: %w", id, err)
	}
	return nil
}

func alertRulePath(id string) string { return "/alert-rules/" + url.PathEscape(id) }
