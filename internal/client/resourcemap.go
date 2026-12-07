package client

import (
	"context"
	"fmt"
	"net/http"
)

// ResourceMap is everything the organization runs, what each resource has
// cost this month, and how the resources connect.
type ResourceMap struct {
	Nodes []ResourceMapNode `json:"nodes"`
	Edges []ResourceMapEdge `json:"edges"`
	// Partial names the kinds that could not be read in time (and traffic
	// when the measured edges are missing); empty when the map is complete.
	Partial []string `json:"partial"`
}

// ResourceMapNode is one resource. Zone is nil for a bucket; MonthlyCost is
// nil when billing could not answer in time or the key's member may not read
// billing.
type ResourceMapNode struct {
	ID          string  `json:"id"`
	Kind        string  `json:"kind"`
	Name        string  `json:"name"`
	Status      string  `json:"status"`
	Zone        *string `json:"zone"`
	MonthlyCost *Money  `json:"monthly_cost"`
}

// ResourceMapEdge links two nodes. HowKnown is configured or measured; the
// byte counts are set only on a measured (traffic) edge.
type ResourceMapEdge struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Kind        string `json:"kind"`
	HowKnown    string `json:"how_known"`
	BytesFromTo *int64 `json:"bytes_from_to"`
	BytesToFrom *int64 `json:"bytes_to_from"`
}

// GetResourceMap returns the organization's resource map. It answers within
// 3 seconds; kinds it could not read in time are named in Partial.
func (c *Client) GetResourceMap(ctx context.Context) (*ResourceMap, error) {
	var out ResourceMap
	if err := c.do(ctx, http.MethodGet, "/resource-map", nil, &out); err != nil {
		return nil, fmt.Errorf("getting the resource map: %w", err)
	}
	return &out, nil
}
