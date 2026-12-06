package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Goal kinds.
const (
	GoalStopOnSchedule = "stop_on_schedule"
	GoalRightsize      = "rightsize"
	GoalStopIdle       = "stop_idle"
	GoalCleanupStorage = "cleanup_storage"
)

// Goal approval modes. A delete always needs a person, whatever the mode.
const (
	GoalAskEveryChange = "ask_every_change"
	GoalAllowLowRisk   = "allow_low_risk"
	GoalAllowAll       = "allow_all"
)

// Goal statuses.
const (
	GoalActive = "active"
	GoalPaused = "paused"
)

// GoalPausedByPantech is the paused_reason of a goal Pantech paused: only
// Pantech support resumes it, and the API refuses to (409
// GOAL_PAUSED_BY_PANTECH).
const GoalPausedByPantech = "paused_by_pantech"

// codeGoalNotFound is what the goal routes answer for a goal that does not
// exist (404). Elsewhere NOT_FOUND means "not offered on this platform", so it
// is mapped to ErrNotFound only for a goal's own path (goalNotFound).
const codeGoalNotFound = "NOT_FOUND"

// Goal is a kind of change the organization wants Pantech to propose, with
// its template and approval mode.
type Goal struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Kind         string       `json:"kind"`
	Template     GoalTemplate `json:"template"`
	ApprovalMode string       `json:"approval_mode"`
	Status       string       `json:"status"`
	PausedReason *string      `json:"paused_reason"`
	PausedAction *string      `json:"paused_action"`
	CreatedBy    string       `json:"created_by"`
	CreatedAt    *time.Time   `json:"created_at"`
	UpdatedAt    *time.Time   `json:"updated_at"`
	Version      int64        `json:"version"`
}

// GoalTemplate is a goal's filled template. A field its kind does not take is
// nil or false in an answer, and left out of a request.
type GoalTemplate struct {
	Instances *GoalInstances `json:"instances,omitempty"`
	Schedule  *GoalSchedule  `json:"schedule,omitempty"`
	Volumes   bool           `json:"volumes,omitempty"`
	Snapshots bool           `json:"snapshots,omitempty"`
}

// GoalInstances says which instances: exactly one of All, InstanceIDs or
// TagKey.
type GoalInstances struct {
	All         bool     `json:"all,omitempty"`
	InstanceIDs []string `json:"instance_ids,omitempty"`
	TagKey      *string  `json:"tag_key,omitempty"`
	TagValue    *string  `json:"tag_value,omitempty"`
}

// GoalSchedule is a daily stop and start, HH:MM in TimeZone. Days empty
// means every day; TimeZone empty means the organization's.
type GoalSchedule struct {
	StopAt   string   `json:"stop_at"`
	StartAt  string   `json:"start_at"`
	TimeZone string   `json:"time_zone,omitempty"`
	Days     []string `json:"days,omitempty"`
}

// CreateGoalRequest is the body of POST /goals.
type CreateGoalRequest struct {
	Name         string       `json:"name"`
	Kind         string       `json:"kind"`
	Template     GoalTemplate `json:"template"`
	ApprovalMode string       `json:"approval_mode,omitempty"`
}

// UpdateGoalRequest pauses or resumes a goal, or changes its approval mode.
// Nil fields are left out.
type UpdateGoalRequest struct {
	Status       *string `json:"status,omitempty"`
	ApprovalMode *string `json:"approval_mode,omitempty"`
}

func goalPath(id string) string { return "/goals/" + url.PathEscape(id) }

// goalNotFound maps a goal route's 404 NOT_FOUND to ErrNotFound.
func goalNotFound(err error) error {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound && apiErr.Code == codeGoalNotFound {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}

// ListGoals returns every goal of the organization the key's member may
// read (at most 20).
func (c *Client) ListGoals(ctx context.Context) ([]Goal, error) {
	goals, err := listAll[Goal](ctx, c, "/goals")
	if err != nil {
		return nil, fmt.Errorf("listing goals: %w", err)
	}
	return goals, nil
}

// CreateGoal sets a goal. The goal replays on the same Idempotency-Key, so the
// call is retried after a lost answer.
func (c *Client) CreateGoal(ctx context.Context, req CreateGoalRequest) (*Goal, error) {
	var out Goal
	if err := c.do(ctx, http.MethodPost, "/goals", req, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating goal %q: %w", req.Name, err)
	}
	return &out, nil
}

// GetGoal returns one goal, or ErrNotFound.
func (c *Client) GetGoal(ctx context.Context, id string) (*Goal, error) {
	var out Goal
	if err := c.do(ctx, http.MethodGet, goalPath(id), nil, &out); err != nil {
		return nil, fmt.Errorf("getting goal %s: %w", id, goalNotFound(err))
	}
	return &out, nil
}

// UpdateGoal pauses, resumes or changes a goal's approval mode. Only the
// goal's creator can let it run changes without asking (403
// GOAL_MODE_CREATOR_ONLY).
func (c *Client) UpdateGoal(ctx context.Context, id string, req UpdateGoalRequest) (*Goal, error) {
	var out Goal
	if err := c.do(ctx, http.MethodPatch, goalPath(id), req, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating goal %s: %w", id, goalNotFound(err))
	}
	return &out, nil
}

// DeleteGoal deletes a goal; its open proposals are withdrawn. It returns
// ErrNotFound when the goal is already gone.
func (c *Client) DeleteGoal(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, goalPath(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting goal %s: %w", id, goalNotFound(err))
	}
	return nil
}
