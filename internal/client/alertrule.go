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
	// CodeAlertRuleExists refuses a second create of a type: each type is one
	// rule per organization. A retry of a create with the same
	// Idempotency-Key is not a second create: it returns the rule it made.
	CodeAlertRuleExists = "ALERT_RULE_EXISTS"
	// CodeProRequired means the organization does not have Pantech Pro. It
	// is only answered after the permission check passes.
	CodeProRequired = "PRO_REQUIRED"
	// CodeProRenewalRequired means Pantech Pro's renewal is unpaid and in
	// its grace days: rules keep running, but they cannot be read or
	// changed until Pro is renewed. The error carries GraceUntil.
	CodeProRenewalRequired = "PRO_RENEWAL_REQUIRED"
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

// AlertParamSpec is one parameter of an alert type: its default and the
// range the API accepts.
type AlertParamSpec struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Default     int64  `json:"default"`
	Min         int64  `json:"min"`
	Max         int64  `json:"max"`
}

// AlertType is one type of the alert catalogue.
type AlertType struct {
	Type        string           `json:"type"`
	Title       string           `json:"title"`
	Description string           `json:"description"`
	Cadence     string           `json:"cadence"`
	Severity    string           `json:"severity"`
	Parameters  []AlertParamSpec `json:"parameters"`
}

// alertRuleList is the list answer: the rules and the type catalogue.
type alertRuleList struct {
	Data       []AlertRule `json:"data"`
	NextCursor *string     `json:"next_cursor"`
	AlertTypes []AlertType `json:"alert_types"`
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

// ListAlertTypes returns the alert type catalogue: every type with its
// parameters, defaults and ranges. The API serves it with the rule list.
func (c *Client) ListAlertTypes(ctx context.Context) ([]AlertType, error) {
	var out alertRuleList
	if err := c.do(ctx, http.MethodGet, "/alert-rules", nil, &out); err != nil {
		return nil, fmt.Errorf("listing alert types: %w", err)
	}
	return out.AlertTypes, nil
}

// GetAlertRule returns one rule, or ErrNotFound.
func (c *Client) GetAlertRule(ctx context.Context, id string) (*AlertRule, error) {
	var r AlertRule
	if err := c.do(ctx, http.MethodGet, alertRulePath(id), nil, &r); err != nil {
		return nil, fmt.Errorf("getting alert rule %s: %w", id, err)
	}
	return &r, nil
}

// CreateAlertRule adds a rule. A retry with the same Idempotency-Key and
// body returns the rule the first attempt made, so it is replay-safe.
func (c *Client) CreateAlertRule(ctx context.Context, req CreateAlertRuleRequest) (*AlertRule, error) {
	var r AlertRule
	if err := c.do(ctx, http.MethodPost, "/alert-rules", req, &r, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating alert rule: %w", err)
	}
	return &r, nil
}

// UpdateAlertRule changes a rule. The endpoint does not replay on the
// Idempotency-Key, but a repeat sets the same values again and changes
// nothing more, so a retry is safe.
func (c *Client) UpdateAlertRule(ctx context.Context, id string, req UpdateAlertRuleRequest) (*AlertRule, error) {
	var r AlertRule
	if err := c.do(ctx, http.MethodPatch, alertRulePath(id), req, &r, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating alert rule %s: %w", id, err)
	}
	return &r, nil
}

// DeleteAlertRule deletes a rule. Its past alerts are kept. The endpoint does
// not replay, but a repeat of a delete that went through answers 404, which
// the resource counts as deleted, so a retry is safe.
func (c *Client) DeleteAlertRule(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, alertRulePath(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting alert rule %s: %w", id, err)
	}
	return nil
}

func alertRulePath(id string) string { return "/alert-rules/" + url.PathEscape(id) }
