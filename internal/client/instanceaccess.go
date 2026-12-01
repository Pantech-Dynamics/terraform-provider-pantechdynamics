package client

import (
	"context"
	"fmt"
	"net/http"
	"time"
)

// Access source services, by port.
const (
	AccessServiceSSH = "ssh" // port 22
	AccessServiceRDP = "rdp" // port 3389
)

// InstanceAccess is who connected to an instance's SSH (22) and RDP (3389)
// ports over the last seven days, recorded from connection metadata on the
// host: addresses, ports and counts, never what a connection carried.
type InstanceAccess struct {
	WindowDays int64          `json:"window_days"`
	Available  bool           `json:"available"`
	Since      *time.Time     `json:"since"`
	Until      *time.Time     `json:"until"`
	Sources    []AccessSource `json:"sources"`
}

// AccessSource is one source address and port in the window.
type AccessSource struct {
	IP        string     `json:"ip"`
	Port      int64      `json:"port"`
	Service   string     `json:"service"`
	Count     int64      `json:"count"`
	FirstSeen *time.Time `json:"first_seen"`
	LastSeen  *time.Time `json:"last_seen"`
	Country   *string    `json:"country"`
	Network   *string    `json:"network"`
}

// GetInstanceAccess returns an instance's SSH and RDP access sources for the
// last seven days, the most frequent first (at most 200). It returns
// ErrNotFound when the instance does not exist.
func (c *Client) GetInstanceAccess(ctx context.Context, instanceID string) (*InstanceAccess, error) {
	var out InstanceAccess
	if err := c.do(ctx, http.MethodGet, instancePath(instanceID)+"/access", nil, &out); err != nil {
		return nil, fmt.Errorf("getting access sources for instance %s: %w", instanceID, err)
	}
	return &out, nil
}
