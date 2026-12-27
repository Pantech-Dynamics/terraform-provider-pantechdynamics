package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Problem codes the tunnel endpoints return.
const (
	// CodeTunnelNotFound is the 404 for a tunnel not in the organization.
	CodeTunnelNotFound = "TUNNEL_NOT_FOUND"
	// CodeTunnelDomainNotFound is the 404 for a custom domain not on the tunnel.
	CodeTunnelDomainNotFound = "TUNNEL_DOMAIN_NOT_FOUND"
	// CodeTunnelCredentialNotFound is the 404 for a credential not in the
	// organization.
	CodeTunnelCredentialNotFound = "TUNNEL_CREDENTIAL_NOT_FOUND"
	// CodeTunnelsNotEnabled means tunnels are not enabled for the
	// organization yet (closed beta).
	CodeTunnelsNotEnabled = "TUNNELS_NOT_ENABLED"
	// CodeTunnelNameTaken refuses a name another tunnel has, or one still
	// held for 7 days after its tunnel was deleted.
	CodeTunnelNameTaken = "TUNNEL_NAME_TAKEN"
	// CodeTunnelCredentialReplayed answers a retried credential create: the
	// secret is shown once and never replayed.
	CodeTunnelCredentialReplayed = "TUNNEL_CREDENTIAL_REPLAYED"
)

// TunnelConnection is one connected tunnel client.
type TunnelConnection struct {
	Edge          string     `json:"edge"`
	ClientVersion *string    `json:"client_version"`
	OS            *string    `json:"os"`
	Arch          *string    `json:"arch"`
	ClientAddress *string    `json:"client_address"`
	ConnectedAt   *time.Time `json:"connected_at"`
}

// TunnelTraffic is a tunnel's traffic this month.
type TunnelTraffic struct {
	BytesIn  int64 `json:"bytes_in"`
	BytesOut int64 `json:"bytes_out"`
	Requests int64 `json:"requests"`
}

// TunnelDomainSummary is a custom domain as a tunnel lists it.
type TunnelDomainSummary struct {
	ID       string `json:"id"`
	Hostname string `json:"hostname"`
	Status   string `json:"status"`
	Serving  bool   `json:"serving"`
}

// Tunnel publishes a service on your machine at <name>.<tunnel domain>.
type Tunnel struct {
	ID               string                `json:"id"`
	Name             string                `json:"name"`
	Hostname         string                `json:"hostname"`
	URL              string                `json:"url"`
	Description      string                `json:"description"`
	Status           string                `json:"status"`
	TakedownReason   *string               `json:"takedown_reason"`
	Connections      []TunnelConnection    `json:"connections"`
	LastSeenAt       *time.Time            `json:"last_seen_at"`
	TrafficThisMonth TunnelTraffic         `json:"traffic_this_month"`
	CustomDomains    []TunnelDomainSummary `json:"custom_domains"`
	RunCommand       string                `json:"run_command"`
	CreatedAt        *time.Time            `json:"created_at"`
}

// CreateTunnelRequest reserves a tunnel name. An empty Name is random.
type CreateTunnelRequest struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
}

// updateTunnelRequest changes a tunnel's description, its only mutable field.
type updateTunnelRequest struct {
	Description string `json:"description"`
}

// TunnelDNSRecord is a record a custom domain needs.
type TunnelDNSRecord struct {
	Type  string `json:"type"`
	Name  string `json:"name"`
	Value string `json:"value"`
	Found bool   `json:"found"`
}

// TunnelDomain is a custom host name served by a tunnel.
type TunnelDomain struct {
	ID                     string            `json:"id"`
	TunnelID               string            `json:"tunnel_id"`
	Hostname               string            `json:"hostname"`
	Status                 string            `json:"status"`
	Serving                bool              `json:"serving"`
	Records                []TunnelDNSRecord `json:"records"`
	CertificateID          *string           `json:"certificate_id"`
	VerifiedAt             *time.Time        `json:"verified_at"`
	VerificationDeadlineAt *time.Time        `json:"verification_deadline_at"`
	CreatedAt              *time.Time        `json:"created_at"`
}

// AddTunnelDomainRequest adds a custom domain to a tunnel.
type AddTunnelDomainRequest struct {
	Hostname      string `json:"hostname"`
	CertificateID string `json:"certificate_id,omitempty"`
}

// updateTunnelDomainRequest attaches (or, with nil, detaches) a certificate.
// The field is always sent: null is meaningful.
type updateTunnelDomainRequest struct {
	CertificateID *string `json:"certificate_id"`
}

// TunnelCredential is a login for the tunnel client, without its secret.
type TunnelCredential struct {
	ID                  string     `json:"id"`
	Name                string     `json:"name"`
	Status              string     `json:"status"`
	EnrollmentExpiresAt *time.Time `json:"enrollment_expires_at"`
	LastUsedAt          *time.Time `json:"last_used_at"`
	CreatedAt           *time.Time `json:"created_at"`
	RevokedAt           *time.Time `json:"revoked_at"`
}

// CreatedTunnelCredential is the create response: the only place the
// secret or enrollment code appears.
type CreatedTunnelCredential struct {
	TunnelCredential
	Secret         *string `json:"secret"`
	EnrollmentCode *string `json:"enrollment_code"`
	LoginCommand   string  `json:"login_command"`
}

// CreateTunnelCredentialRequest makes a credential. Enrollment asks for a
// one-time login code instead of a long-lived secret.
type CreateTunnelCredentialRequest struct {
	Name       string `json:"name"`
	Enrollment bool   `json:"enrollment,omitempty"`
}

// TunnelEdge is one edge server tunnel clients connect to.
type TunnelEdge struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}

// TunnelPrices are the current tunnel prices in the organization's currency.
type TunnelPrices struct {
	Currency                string `json:"currency"`
	ExtraTunnelMonthlyMinor int64  `json:"extra_tunnel_monthly_minor"`
	DataPerGBMicros         int64  `json:"data_per_gb_micros"`
}

// TunnelSummary is the organization's tunnel usage this billing period.
type TunnelSummary struct {
	Domain            string        `json:"domain"`
	Edges             []TunnelEdge  `json:"edges"`
	ClientDownloadURL *string       `json:"client_download_url"`
	PeriodStart       *time.Time    `json:"period_start"`
	PeriodEnd         *time.Time    `json:"period_end"`
	Tunnels           int64         `json:"tunnels"`
	FreeTunnels       int64         `json:"free_tunnels"`
	BillableTunnels   int64         `json:"billable_tunnels"`
	MaxTunnels        int64         `json:"max_tunnels"`
	DataBytes         int64         `json:"data_bytes"`
	FreeDataBytes     int64         `json:"free_data_bytes"`
	BillableDataBytes int64         `json:"billable_data_bytes"`
	DataCapped        bool          `json:"data_capped"`
	Interstitial      bool          `json:"interstitial"`
	Prices            *TunnelPrices `json:"prices"`
}

// CreateTunnel reserves a tunnel. A retry with the same Idempotency-Key and
// body returns the tunnel the first attempt reserved, so it is replay-safe.
func (c *Client) CreateTunnel(ctx context.Context, req CreateTunnelRequest) (*Tunnel, error) {
	var t Tunnel
	if err := c.do(ctx, http.MethodPost, "/tunnels", req, &t, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating tunnel: %w", err)
	}
	return &t, nil
}

// ListTunnels returns every tunnel of the organization.
func (c *Client) ListTunnels(ctx context.Context) ([]Tunnel, error) {
	ts, err := listAll[Tunnel](ctx, c, "/tunnels")
	if err != nil {
		return nil, fmt.Errorf("listing tunnels: %w", err)
	}
	return ts, nil
}

// GetTunnel returns one tunnel, or ErrNotFound.
func (c *Client) GetTunnel(ctx context.Context, id string) (*Tunnel, error) {
	var t Tunnel
	if err := c.do(ctx, http.MethodGet, tunnelPath(id), nil, &t); err != nil {
		return nil, fmt.Errorf("getting tunnel %s: %w", id, err)
	}
	return &t, nil
}

// UpdateTunnelDescription changes a tunnel's description.
func (c *Client) UpdateTunnelDescription(ctx context.Context, id, description string) (*Tunnel, error) {
	var t Tunnel
	if err := c.do(ctx, http.MethodPatch, tunnelPath(id), updateTunnelRequest{Description: description}, &t, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating tunnel %s: %w", id, err)
	}
	return &t, nil
}

// DeleteTunnel deletes a tunnel. Its name stays reserved to the
// organization for 7 days.
func (c *Client) DeleteTunnel(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, tunnelPath(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting tunnel %s: %w", id, err)
	}
	return nil
}

// ListTunnelDomains returns a tunnel's custom domains.
func (c *Client) ListTunnelDomains(ctx context.Context, tunnelID string) ([]TunnelDomain, error) {
	ds, err := listAll[TunnelDomain](ctx, c, tunnelPath(tunnelID)+"/domains")
	if err != nil {
		return nil, fmt.Errorf("listing domains of tunnel %s: %w", tunnelID, err)
	}
	return ds, nil
}

// AddTunnelDomain adds a custom domain to a tunnel.
func (c *Client) AddTunnelDomain(ctx context.Context, tunnelID string, req AddTunnelDomainRequest) (*TunnelDomain, error) {
	var d TunnelDomain
	if err := c.do(ctx, http.MethodPost, tunnelPath(tunnelID)+"/domains", req, &d, replaySafe()); err != nil {
		return nil, fmt.Errorf("adding domain to tunnel %s: %w", tunnelID, err)
	}
	return &d, nil
}

// SetTunnelDomainCertificate attaches a certificate to a custom domain, or
// detaches it with a nil id.
func (c *Client) SetTunnelDomainCertificate(ctx context.Context, tunnelID, domainID string, certificateID *string) (*TunnelDomain, error) {
	var d TunnelDomain
	if err := c.do(ctx, http.MethodPatch, tunnelDomainPath(tunnelID, domainID), updateTunnelDomainRequest{CertificateID: certificateID}, &d, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating domain %s of tunnel %s: %w", domainID, tunnelID, err)
	}
	return &d, nil
}

// RemoveTunnelDomain removes a custom domain from a tunnel.
func (c *Client) RemoveTunnelDomain(ctx context.Context, tunnelID, domainID string) error {
	if err := c.do(ctx, http.MethodDelete, tunnelDomainPath(tunnelID, domainID), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("removing domain %s of tunnel %s: %w", domainID, tunnelID, err)
	}
	return nil
}

// CreateTunnelCredential makes a credential and returns its one-time secret
// or enrollment code. It is NOT replay-safe: the backend never replays a
// secret (TUNNEL_CREDENTIAL_REPLAYED), so a lost response is not retried.
func (c *Client) CreateTunnelCredential(ctx context.Context, req CreateTunnelCredentialRequest) (*CreatedTunnelCredential, error) {
	var cred CreatedTunnelCredential
	if err := c.do(ctx, http.MethodPost, "/tunnel-credentials", req, &cred); err != nil {
		return nil, fmt.Errorf("creating tunnel credential: %w", err)
	}
	return &cred, nil
}

// ListTunnelCredentials returns every credential, without secrets.
func (c *Client) ListTunnelCredentials(ctx context.Context) ([]TunnelCredential, error) {
	cs, err := listAll[TunnelCredential](ctx, c, "/tunnel-credentials")
	if err != nil {
		return nil, fmt.Errorf("listing tunnel credentials: %w", err)
	}
	return cs, nil
}

// RevokeTunnelCredential revokes a credential. Clients logged in with it
// are disconnected.
func (c *Client) RevokeTunnelCredential(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, "/tunnel-credentials/"+url.PathEscape(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("revoking tunnel credential %s: %w", id, err)
	}
	return nil
}

// GetTunnelSummary returns the organization's tunnel usage and limits.
func (c *Client) GetTunnelSummary(ctx context.Context) (*TunnelSummary, error) {
	var s TunnelSummary
	if err := c.do(ctx, http.MethodGet, "/tunnel-summary", nil, &s); err != nil {
		return nil, fmt.Errorf("getting tunnel summary: %w", err)
	}
	return &s, nil
}

func tunnelPath(id string) string { return "/tunnels/" + url.PathEscape(id) }

func tunnelDomainPath(tunnelID, domainID string) string {
	return tunnelPath(tunnelID) + "/domains/" + url.PathEscape(domainID)
}
