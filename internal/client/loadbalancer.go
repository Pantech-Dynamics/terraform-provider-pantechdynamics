package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Problem codes the load balancer endpoints return.
const (
	// CodePublicIPNotForLoadBalancer refuses a create on an address that is not
	// an active public IP with purpose load_balancer.
	CodePublicIPNotForLoadBalancer = "PUBLIC_IP_NOT_FOR_LOAD_BALANCER"

	// CodePortInUse refuses a create whose public port another load balancer on
	// the same address already uses.
	CodePortInUse = "PORT_IN_USE"

	// CodeLoadBalancerNotChangeable refuses a change to a load balancer that is
	// being deleted or has failed.
	CodeLoadBalancerNotChangeable = "LOAD_BALANCER_NOT_CHANGEABLE"

	// CodePublicIPHasLoadBalancers refuses releasing a public IP that still
	// carries load balancers.
	CodePublicIPHasLoadBalancers = "PUBLIC_IP_HAS_LOAD_BALANCERS"
)

// LoadBalancerMember is one target instance of a load balancer.
type LoadBalancerMember struct {
	InstanceID    string  `json:"instance_id"`
	InstanceName  *string `json:"instance_name"`
	DesiredState  string  `json:"desired_state"`
	ObservedState string  `json:"observed_state"`
}

// Load balancer kinds.
const (
	// LoadBalancerVPCNative is a rule on a VPC network's router: one TCP port
	// of a load_balancer public IP spread across instances in one subnet.
	LoadBalancerVPCNative = "vpc_native"

	// LoadBalancerAppliance is a platform-managed load balancer VM with its own
	// public address, in a standard zone, billed as that VM.
	LoadBalancerAppliance = "appliance"

	// LoadBalancerTCP passes traffic through; LoadBalancerHTTPS ends TLS on
	// an appliance load balancer with a Certificate Manager certificate.
	LoadBalancerTCP   = "tcp"
	LoadBalancerHTTPS = "https"
)

// LoadBalancer spreads one TCP port across instances: either a load_balancer
// public IP of a VPC network (vpc_native) or a load balancer VM in a standard
// zone (appliance). Kind is empty on a load balancer made before kinds
// existed, which is vpc_native.
type LoadBalancer struct {
	ID              string               `json:"id"`
	Name            string               `json:"name"`
	ZoneID          string               `json:"zone_id"`
	Kind            string               `json:"kind"`
	PublicIPID      string               `json:"public_ip_id"`
	PublicIPAddress *string              `json:"public_ip_address"`
	NetworkID       *string              `json:"network_id"`
	SubnetID        string               `json:"subnet_id"`
	Protocol        string               `json:"protocol"`
	Algorithm       string               `json:"algorithm"`
	PublicPort      int64                `json:"public_port"`
	PrivatePort     int64                `json:"private_port"`
	CIDRList        []string             `json:"cidr_list"`
	Members         []LoadBalancerMember `json:"members"`
	DesiredState    string               `json:"desired_state"`
	ObservedState   string               `json:"observed_state"`
	InSync          bool                 `json:"in_sync"`

	// CertificateID, TLSPolicy and RedirectHTTP are the https listener's
	// settings; null (and false) for tcp. CertificateFingerprintSHA256 is the
	// certificate the load balancer serves now, null until it serves one; it
	// changes by itself when the certificate renews.
	CertificateID                *string `json:"certificate_id"`
	TLSPolicy                    *string `json:"tls_policy"`
	RedirectHTTP                 bool    `json:"redirect_http"`
	CertificateFingerprintSHA256 *string `json:"certificate_fingerprint_sha256"`

	// Appliance is the appliance VM's size; nil for a vpc_native load
	// balancer. Security is its WAF, rate limits and IP rules (empty when
	// none are set), and WAFStatus whether the WAF engine answers. An older
	// API sends none of them.
	Appliance *LoadBalancerVM        `json:"appliance"`
	Security  *LoadBalancerSecurity  `json:"security"`
	WAFStatus *LoadBalancerWAFStatus `json:"waf_status"`
	CreatedAt *time.Time             `json:"created_at"`
	UpdatedAt *time.Time             `json:"updated_at"`
}

// LoadBalancerVM is an appliance load balancer's VM. WAFCapable is
// true only for one built for the WAF, with at least 2 vCPUs.
type LoadBalancerVM struct {
	VCPU       int64 `json:"vcpu"`
	MemoryMB   int64 `json:"memory_mb"`
	WAFCapable bool  `json:"waf_capable"`
}

// LoadBalancerWAFStatus says whether the WAF engine answers: off, pending,
// active or degraded.
type LoadBalancerWAFStatus struct {
	State           string     `json:"state"`
	ReportedAt      *time.Time `json:"reported_at"`
	EngineDownSince *time.Time `json:"engine_down_since"`
}

// LoadBalancerSecurity is an https appliance load balancer's whole security
// configuration. PUT replaces it: anything left out is switched off, so every
// list is sent, empty or not.
type LoadBalancerSecurity struct {
	WAF            *LoadBalancerWAF            `json:"waf,omitempty"`
	RateLimits     []LoadBalancerRateLimit     `json:"rate_limits"`
	IPAllow        []string                    `json:"ip_allow"`
	IPDeny         []string                    `json:"ip_deny"`
	Geo            *LoadBalancerGeo            `json:"geo,omitempty"`
	TrustedProxies *LoadBalancerTrustedProxies `json:"trusted_proxies,omitempty"`
	CIDRPresets    []string                    `json:"cidr_presets"`
}

// LoadBalancerWAF is the web application firewall: Mode off, detect or block.
type LoadBalancerWAF struct {
	Mode               string                     `json:"mode"`
	Paranoia           int64                      `json:"paranoia,omitempty"`
	FailClosed         bool                       `json:"fail_closed"`
	BodyInspectLimitKB int64                      `json:"body_inspect_limit_kb,omitempty"`
	DisabledRuleIDs    []int64                    `json:"disabled_rule_ids"`
	Exclusions         []LoadBalancerWAFExclusion `json:"exclusions"`
}

// LoadBalancerWAFExclusion switches rules off for paths under a prefix.
type LoadBalancerWAFExclusion struct {
	PathPrefix string  `json:"path_prefix"`
	RuleIDs    []int64 `json:"rule_ids"`
}

// LoadBalancerRateLimit limits requests from one visitor address (Key "ip")
// or address and path ("ip_path") over a sliding window.
type LoadBalancerRateLimit struct {
	PathPrefix    *string `json:"path_prefix,omitempty"`
	Requests      int64   `json:"requests"`
	WindowSeconds int64   `json:"window_seconds"`
	Key           string  `json:"key,omitempty"`
	Action        string  `json:"action,omitempty"`
}

// LoadBalancerGeo refuses visitors by country. Only one list may be set.
type LoadBalancerGeo struct {
	BlockCountries []string `json:"block_countries,omitempty"`
	AllowCountries []string `json:"allow_countries,omitempty"`
}

// LoadBalancerTrustedProxies names the proxies whose header carries the
// visitor's address.
type LoadBalancerTrustedProxies struct {
	Preset string   `json:"preset,omitempty"`
	CIDRs  []string `json:"cidrs"`
	Header *string  `json:"header,omitempty"`
}

// IPPreset is a managed list of address ranges, such as "cloudflare".
type IPPreset struct {
	Name      string     `json:"name"`
	CIDRs     []string   `json:"cidrs"`
	UpdatedAt *time.Time `json:"updated_at"`
	Source    string     `json:"source"`
}

// CreateLoadBalancerRequest creates a load balancer. Unset optional fields are
// omitted, so the backend applies its defaults (roundrobin, private_port equal
// to public_port, any source, no targets). A vpc_native load balancer needs
// PublicIPID and SubnetID; an appliance needs ZoneID. An empty Kind lets the
// backend infer it: vpc_native with a subnet, appliance with only a zone.
type CreateLoadBalancerRequest struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind,omitempty"`
	ZoneID      string   `json:"zone_id,omitempty"`
	PublicIPID  string   `json:"public_ip_id,omitempty"`
	SubnetID    string   `json:"subnet_id,omitempty"`
	Algorithm   string   `json:"algorithm,omitempty"`
	PublicPort  int64    `json:"public_port"`
	PrivatePort *int64   `json:"private_port,omitempty"`
	CIDRList    []string `json:"cidr_list,omitempty"`
	InstanceIDs []string `json:"instance_ids,omitempty"`

	// Protocol is "tcp" (the default, left out) or "https" (appliance only),
	// which needs CertificateID. TLSPolicy and RedirectHTTP are https only.
	Protocol      string `json:"protocol,omitempty"`
	CertificateID string `json:"certificate_id,omitempty"`
	TLSPolicy     string `json:"tls_policy,omitempty"`
	RedirectHTTP  *bool  `json:"redirect_http,omitempty"`

	// Security sets the security configuration at create (https appliance
	// only). With the WAF on, the load balancer is built for the WAF.
	Security *LoadBalancerSecurity `json:"security,omitempty"`
}

// UpdateLoadBalancerRequest changes a load balancer. A nil field is left as it
// is. A non-nil InstanceIDs is the whole new target set, so an empty, non-nil
// slice removes every target and is sent as [].
type UpdateLoadBalancerRequest struct {
	Name        *string   `json:"name,omitempty"`
	Algorithm   *string   `json:"algorithm,omitempty"`
	InstanceIDs *[]string `json:"instance_ids,omitempty"`

	// https listeners only: serve another certificate, change the TLS
	// policy, or turn the port 80 redirect on or off.
	CertificateID *string `json:"certificate_id,omitempty"`
	TLSPolicy     *string `json:"tls_policy,omitempty"`
	RedirectHTTP  *bool   `json:"redirect_http,omitempty"`
}

// CreateLoadBalancer starts creating a load balancer. Its id is the returned
// ResourceID.
func (c *Client) CreateLoadBalancer(ctx context.Context, req CreateLoadBalancerRequest) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPost, "/load-balancers", req, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating load balancer: %w", err)
	}
	return &ref, nil
}

// ListLoadBalancers returns every load balancer of the account, following the
// cursor. Deleted and failed ones are left out by the backend.
func (c *Client) ListLoadBalancers(ctx context.Context) ([]LoadBalancer, error) {
	lbs, err := listAll[LoadBalancer](ctx, c, "/load-balancers")
	if err != nil {
		return nil, fmt.Errorf("listing load balancers: %w", err)
	}
	return lbs, nil
}

// GetLoadBalancer returns one load balancer, or ErrNotFound.
func (c *Client) GetLoadBalancer(ctx context.Context, id string) (*LoadBalancer, error) {
	var lb LoadBalancer
	if err := c.do(ctx, http.MethodGet, loadBalancerPath(id), nil, &lb); err != nil {
		return nil, fmt.Errorf("getting load balancer %s: %w", id, err)
	}
	return &lb, nil
}

// UpdateLoadBalancer starts changing a load balancer. An empty OperationID in
// the result means the request changed nothing and there is nothing to wait for.
func (c *Client) UpdateLoadBalancer(ctx context.Context, id string, req UpdateLoadBalancerRequest) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPatch, loadBalancerPath(id), req, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating load balancer %s: %w", id, err)
	}
	return &ref, nil
}

// DeleteLoadBalancer starts deleting a load balancer. The instances and the
// public IP are kept.
func (c *Client) DeleteLoadBalancer(ctx context.Context, id string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodDelete, loadBalancerPath(id), nil, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("deleting load balancer %s: %w", id, err)
	}
	return &ref, nil
}

// SetLoadBalancerSecurity replaces a load balancer's security configuration.
// An empty OperationID in the result means nothing changed.
func (c *Client) SetLoadBalancerSecurity(ctx context.Context, id string, sec LoadBalancerSecurity) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPut, loadBalancerPath(id)+"/security", sec, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("setting load balancer %s security: %w", id, err)
	}
	return &ref, nil
}

// GetIPPreset returns a managed list of address ranges, such as "cloudflare".
func (c *Client) GetIPPreset(ctx context.Context, name string) (*IPPreset, error) {
	var p IPPreset
	if err := c.do(ctx, http.MethodGet, "/ip-presets/"+url.PathEscape(name), nil, &p); err != nil {
		return nil, fmt.Errorf("getting ip preset %s: %w", name, err)
	}
	return &p, nil
}

func loadBalancerPath(id string) string {
	return "/load-balancers/" + url.PathEscape(id)
}
