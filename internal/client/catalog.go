package client

import (
	"context"
	"fmt"
	"net/url"
	"time"
)

// Placement kinds accepted by the plans filter and reported by regions.
const (
	PlacementStandard = "standard"
	PlacementVPC      = "vpc"
)

// PlanPrice is a plan's price in the account's currency, in minor units. It is
// an estimate from a display-only cache, not a quote.
type PlanPrice struct {
	Currency             string `json:"currency"`
	MonthlyEstimateMinor int64  `json:"monthly_estimate_minor"`
	StorageFloorMinor    int64  `json:"storage_floor_minor"`
	InitialPaymentMinor  int64  `json:"initial_payment_minor"`
}

// Plan is a compute size a customer can choose for an instance.
type Plan struct {
	ID       string `json:"id"`
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	VCPU     int64  `json:"vcpu"`
	MemoryMB int64  `json:"memory_mb"`
	DiskGB   int64  `json:"disk_gb"`

	// Price is nil when the backend cannot price the plan; UnpricedReason says why.
	Price          *PlanPrice `json:"price"`
	UnpricedReason *string    `json:"unpriced_reason"`
}

// Image is an operating system a customer can choose for an instance.
type Image struct {
	ID      string   `json:"id"`
	Slug    string   `json:"slug"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Zones   []string `json:"zones"`
	// Encrypted is an image whose disk is encrypted at rest, each instance
	// with its own key; EncryptedVariantOf is then the slug of the plain image
	// it pairs with. An older API sends neither, which reads as plain.
	Encrypted          bool    `json:"encrypted"`
	EncryptedVariantOf *string `json:"encrypted_variant_of"`
	// AgentZones are the zones where an instance from this image can have
	// the agent. An older API sends only AgentSupported, which means every
	// zone in Zones.
	AgentSupported bool     `json:"agent_supported"`
	AgentZones     []string `json:"agent_zones"`
	// DynamicIPZones are the zones where it can have a dynamic IP: none for an
	// image the agent runs on that does not offer one. An older API does not
	// send them; the agent's zones were the dynamic IP's then.
	DynamicIPZones []string `json:"dynamic_ip_zones"`

	// The fields below describe a custom image (Visibility "private",
	// Owner "org"); they are null or empty for a catalogue image. An older
	// API sends none of them, which reads as a catalogue image.
	Visibility       string     `json:"visibility"`
	Owner            *string    `json:"owner"`
	Description      *string    `json:"description"`
	Status           *string    `json:"status"`
	SizeBytes        *int64     `json:"size_bytes"`
	MinDiskGB        *int64     `json:"min_disk_gb"`
	SourceInstanceID *string    `json:"source_instance_id"`
	SourceSnapshotID *string    `json:"source_snapshot_id"`
	SourceImageID    *string    `json:"source_image_id"`
	CreatedAt        *time.Time `json:"created_at"`
}

// DynamicIPZoneList is where dynamic_ip can be set at creation.
func (i Image) DynamicIPZoneList() []string {
	if i.DynamicIPZones != nil {
		return i.DynamicIPZones
	}
	return i.AgentZoneList()
}

// AgentZoneList is where agent_enabled can be set at creation.
func (i Image) AgentZoneList() []string {
	if i.AgentZones != nil {
		return i.AgentZones
	}
	if i.AgentSupported {
		return i.Zones
	}
	return []string{}
}

// Placement is one kind of instance a region can host, and the zone it lands in.
type Placement struct {
	Kind              string  `json:"kind"`
	Zone              string  `json:"zone"`
	Available         bool    `json:"available"`
	UnavailableReason *string `json:"unavailable_reason"`
	// PrivateNetworkCIDR is the zone's private database network range when a
	// standard instance there can add a private network interface; nil
	// otherwise, and always for "vpc".
	PrivateNetworkCIDR *string `json:"private_network_cidr"`
}

// Region is a location, with where each kind of instance would land.
type Region struct {
	Code       string      `json:"code"`
	Name       string      `json:"name"`
	Placements []Placement `json:"placements"`
}

// DiskOffering is a kind of volume a customer can order. A fixed offering has its
// own SizeGB. A customized one (CustomSize) takes the size from the order.
type DiskOffering struct {
	Slug             string `json:"slug"`
	Name             string `json:"name"`
	SizeGB           *int64 `json:"size_gb"`
	CustomSize       bool   `json:"custom_size"`
	StorageType      string `json:"storage_type"`
	Currency         string `json:"currency"`
	HourlyPriceMinor int64  `json:"hourly_price_minor"`
	// MonthlyPriceMinor is a 730-hour month: for the whole volume, or per GB
	// for a customized offering.
	MonthlyPriceMinor int64 `json:"monthly_price_minor"`
}

// ListPlans returns every plan. placement is "standard" or "vpc"; empty uses
// the backend default (standard). Prices differ by placement.
func (c *Client) ListPlans(ctx context.Context, placement string) ([]Plan, error) {
	path := "/plans"
	if placement != "" {
		path += "?placement=" + url.QueryEscape(placement)
	}
	plans, err := listAll[Plan](ctx, c, path)
	if err != nil {
		return nil, fmt.Errorf("listing plans: %w", err)
	}
	return plans, nil
}

// ListImages returns every image.
func (c *Client) ListImages(ctx context.Context) ([]Image, error) {
	images, err := listAll[Image](ctx, c, "/images")
	if err != nil {
		return nil, fmt.Errorf("listing images: %w", err)
	}
	return images, nil
}

// ListRegions returns every region with its placements.
func (c *Client) ListRegions(ctx context.Context) ([]Region, error) {
	regions, err := listAll[Region](ctx, c, "/regions")
	if err != nil {
		return nil, fmt.Errorf("listing regions: %w", err)
	}
	return regions, nil
}

// ListDiskOfferings returns every disk offering, priced in the
// organization's currency.
func (c *Client) ListDiskOfferings(ctx context.Context) ([]DiskOffering, error) {
	return c.ListDiskOfferingsInCurrency(ctx, "")
}

// ListDiskOfferingsInCurrency returns every disk offering priced in currency
// ("NGN" or "USD"); empty uses the organization's currency.
func (c *Client) ListDiskOfferingsInCurrency(ctx context.Context, currency string) ([]DiskOffering, error) {
	path := "/disk-offerings"
	if currency != "" {
		path += "?currency=" + url.QueryEscape(currency)
	}
	offerings, err := listAll[DiskOffering](ctx, c, path)
	if err != nil {
		return nil, fmt.Errorf("listing disk offerings: %w", err)
	}
	return offerings, nil
}
