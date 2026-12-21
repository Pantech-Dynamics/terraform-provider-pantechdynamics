package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// States of an encryption key and of a private endpoint.
const (
	EncryptionKeyActive    = "active"
	EncryptionKeyDisabled  = "disabled"
	PrivateEndpointActive  = "active"
	encryptionKeysPath     = "/database-encryption-keys"
	privateEndpointsSuffix = "/private-endpoints"
)

// DatabaseEncryptionKey is one of the organization's own keys. Its key
// material is never returned.
type DatabaseEncryptionKey struct {
	ID        string     `json:"id"`
	Name      string     `json:"name"`
	Status    string     `json:"status"`
	CreatedAt *time.Time `json:"created_at"`
}

// DatabasePrivateEndpoint makes a database reachable in another VPC. Hostname
// and PrivateIP are set while it is active.
type DatabasePrivateEndpoint struct {
	ID         string     `json:"id"`
	DatabaseID string     `json:"database_id"`
	SubnetID   string     `json:"subnet_id"`
	Status     string     `json:"status"`
	Hostname   *string    `json:"hostname"`
	PrivateIP  *string    `json:"private_ip"`
	CreatedAt  *time.Time `json:"created_at"`
}

// GetDatabaseEncryptionKey finds one key in the organization's list (at most
// 20; the API has no read of a single one). ErrNotFound when it is gone.
func (c *Client) GetDatabaseEncryptionKey(ctx context.Context, id string) (*DatabaseEncryptionKey, error) {
	var out struct {
		Keys []DatabaseEncryptionKey `json:"encryption_keys"`
	}
	if err := c.do(ctx, http.MethodGet, encryptionKeysPath, nil, &out); err != nil {
		return nil, fmt.Errorf("listing encryption keys: %w", err)
	}
	for i := range out.Keys {
		if out.Keys[i].ID == id {
			return &out.Keys[i], nil
		}
	}
	return nil, fmt.Errorf("encryption key %s: %w", id, ErrNotFound)
}

// CreateDatabaseEncryptionKey asks for a new key; it is usable once active.
func (c *Client) CreateDatabaseEncryptionKey(ctx context.Context, name string) (*DatabaseEncryptionKey, error) {
	var k DatabaseEncryptionKey
	body := struct {
		Name string `json:"name"`
	}{name}
	if err := c.do(ctx, http.MethodPost, encryptionKeysPath, body, &k, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating encryption key %q: %w", name, err)
	}
	return &k, nil
}

// SetDatabaseEncryptionKeyEnabled enables or disables a key.
func (c *Client) SetDatabaseEncryptionKeyEnabled(ctx context.Context, id string, enabled bool) error {
	verb := "/disable"
	if enabled {
		verb = "/enable"
	}
	if err := c.do(ctx, http.MethodPost, encryptionKeysPath+"/"+url.PathEscape(id)+verb, nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("changing encryption key %s: %w", id, err)
	}
	return nil
}

// DeleteDatabaseEncryptionKey destroys a disabled key for good.
func (c *Client) DeleteDatabaseEncryptionKey(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, encryptionKeysPath+"/"+url.PathEscape(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting encryption key %s: %w", id, err)
	}
	return nil
}

func privateEndpointsPath(databaseID string) string {
	return "/databases/" + url.PathEscape(databaseID) + privateEndpointsSuffix
}

// GetDatabasePrivateEndpoint finds one endpoint in its database's list (at
// most 5). ErrNotFound when it or the database is gone.
func (c *Client) GetDatabasePrivateEndpoint(ctx context.Context, databaseID, id string) (*DatabasePrivateEndpoint, error) {
	var out struct {
		Endpoints []DatabasePrivateEndpoint `json:"private_endpoints"`
	}
	if err := c.do(ctx, http.MethodGet, privateEndpointsPath(databaseID), nil, &out); err != nil {
		return nil, fmt.Errorf("listing private endpoints of database %s: %w", databaseID, err)
	}
	for i := range out.Endpoints {
		if out.Endpoints[i].ID == id {
			return &out.Endpoints[i], nil
		}
	}
	return nil, fmt.Errorf("private endpoint %s: %w", id, ErrNotFound)
}

// CreateDatabasePrivateEndpoint adds an endpoint in a subnet of another VPC.
func (c *Client) CreateDatabasePrivateEndpoint(ctx context.Context, databaseID, subnetID string) (*DatabasePrivateEndpoint, error) {
	var e DatabasePrivateEndpoint
	body := struct {
		SubnetID string `json:"subnet_id"`
	}{subnetID}
	if err := c.do(ctx, http.MethodPost, privateEndpointsPath(databaseID), body, &e, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating a private endpoint for database %s: %w", databaseID, err)
	}
	return &e, nil
}

// DeleteDatabasePrivateEndpoint closes an endpoint.
func (c *Client) DeleteDatabasePrivateEndpoint(ctx context.Context, databaseID, id string) error {
	if err := c.do(ctx, http.MethodDelete, privateEndpointsPath(databaseID)+"/"+url.PathEscape(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting private endpoint %s: %w", id, err)
	}
	return nil
}
