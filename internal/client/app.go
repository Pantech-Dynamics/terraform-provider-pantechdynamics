package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

// Problem codes the one-click app endpoints return.
const (
	// CodeAppsNotEnabled means one-click apps are not enabled for the
	// organization yet.
	CodeAppsNotEnabled = "APPS_NOT_ENABLED"
	// CodeAppNotFound is the 404 for an app slug that is not offered.
	CodeAppNotFound = "APP_NOT_FOUND"
	// CodeInstanceAppNotFound is the 404 for an instance created without an
	// app (or not in the organization).
	CodeInstanceAppNotFound = "INSTANCE_APP_NOT_FOUND"
)

// AppSettings configures a one-click app at create. Every field is
// optional; which ones an app accepts is in its catalogue entry.
type AppSettings struct {
	AdminEmail      string `json:"admin_email,omitempty"`
	Domain          string `json:"domain,omitempty"`
	AdminAccessCIDR string `json:"admin_access_cidr,omitempty"`
	PublicIP        *bool  `json:"public_ip,omitempty"`
}

// AppLicence is an app's licence.
type AppLicence struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// AppMinimums is what a plan must have at least to run an app.
type AppMinimums struct {
	VCPU     int64 `json:"vcpu"`
	MemoryMB int64 `json:"memory_mb"`
	DiskGB   int64 `json:"disk_gb"`
}

// AppPort is a port an app listens on.
type AppPort struct {
	Port      int64  `json:"port"`
	Protocol  string `json:"protocol"`
	Purpose   string `json:"purpose"`
	AdminPage bool   `json:"admin_page"`
}

// App is one entry of the one-click app catalogue.
type App struct {
	Slug               string      `json:"slug"`
	Name               string      `json:"name"`
	Version            string      `json:"version"`
	Summary            string      `json:"summary"`
	Description        string      `json:"description"`
	Category           string      `json:"category"`
	Licence            AppLicence  `json:"licence"`
	MinPlanSlug        string      `json:"min_plan_slug"`
	Minimums           AppMinimums `json:"minimums"`
	ImageSlug          string      `json:"image_slug"`
	Ports              []AppPort   `json:"ports"`
	AdminMode          string      `json:"admin_mode"`
	AdminEmailRequired bool        `json:"admin_email_required"`
	DomainSupported    bool        `json:"domain_supported"`
	InstallMinutes     int64       `json:"install_minutes"`
	DocsURL            string      `json:"docs_url"`
	ProjectURL         string      `json:"project_url"`
}

// InstanceAppPort is a firewall rule the platform made for an app.
type InstanceAppPort struct {
	Port    int64  `json:"port"`
	Purpose string `json:"purpose"`
	Source  string `json:"source"`
}

// InstanceApp is the app installed on an instance. It never carries the
// generated password: that is revealed once by a separate call, which this
// provider does not make.
type InstanceApp struct {
	InstanceID        string            `json:"instance_id"`
	AppSlug           string            `json:"app_slug"`
	AppName           string            `json:"app_name"`
	AppVersion        string            `json:"app_version"`
	AdminMode         string            `json:"admin_mode"`
	AdminUsername     *string           `json:"admin_username"`
	AdminEmail        *string           `json:"admin_email"`
	Domain            *string           `json:"domain"`
	URL               *string           `json:"url"`
	PasswordAvailable bool              `json:"password_available"`
	PasswordShown     bool              `json:"password_shown"`
	AdminAccessCIDR   *string           `json:"admin_access_cidr"`
	AdminOpen         bool              `json:"admin_open"`
	FirewallManaged   bool              `json:"firewall_managed"`
	PublicIPState     string            `json:"public_ip_state"`
	Ports             []InstanceAppPort `json:"ports"`
	InstallMinutes    int64             `json:"install_minutes"`
	DocsURL           *string           `json:"docs_url"`
	InstanceState     *string           `json:"instance_state"`
	// VPC only (nil outside one): the subnet, whether it already admits
	// every rule the app needs, and those rules. A subnet rule admits
	// traffic to every server in the subnet, so the platform never adds
	// them by itself.
	SubnetID            *string                 `json:"subnet_id"`
	SubnetAccess        *string                 `json:"subnet_access"`
	RequiredSubnetRules []InstanceAppSubnetRule `json:"required_subnet_rules"`
	// The subnet rules the platform added at the customer's request (an
	// explicit API call this provider never makes).
	AddedSubnetRuleIDs []string `json:"added_subnet_rule_ids"`
}

// InstanceAppSubnetRule is an ingress rule an app in a VPC subnet needs on
// its subnet.
type InstanceAppSubnetRule struct {
	// A suggested free rule number; nil when the subnet already admits it.
	Number    *int64 `json:"number"`
	Direction string `json:"direction"`
	Protocol  string `json:"protocol"`
	PortStart int64  `json:"port_start"`
	PortEnd   int64  `json:"port_end"`
	Source    string `json:"source"`
	Action    string `json:"action"`
	Purpose   string `json:"purpose"`
	Present   bool   `json:"present"`
}

// ListApps returns the one-click app catalogue.
func (c *Client) ListApps(ctx context.Context) ([]App, error) {
	apps, err := listAll[App](ctx, c, "/apps")
	if err != nil {
		return nil, fmt.Errorf("listing apps: %w", err)
	}
	return apps, nil
}

// GetInstanceApp returns the app installed on an instance, or ErrNotFound
// for an instance created without one.
func (c *Client) GetInstanceApp(ctx context.Context, instanceID string) (*InstanceApp, error) {
	var a InstanceApp
	if err := c.do(ctx, http.MethodGet, "/instances/"+url.PathEscape(instanceID)+"/app", nil, &a); err != nil {
		return nil, fmt.Errorf("getting the app of instance %s: %w", instanceID, err)
	}
	return &a, nil
}
