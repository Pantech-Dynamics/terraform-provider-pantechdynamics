package client

import (
	"context"
	"fmt"
	"net/http"
)

// CodeIPPresetNotFound is the 404 for an IP preset name that does not exist.
const CodeIPPresetNotFound = "IP_PRESET_NOT_FOUND"

// RateCardMeterPrice is one meter's price in one currency. Amounts are nil
// when the meter is not priced in that currency.
type RateCardMeterPrice struct {
	Currency             string `json:"currency"`
	Priced               bool   `json:"priced"`
	UnitPriceMicros      *int64 `json:"unit_price_micros"`
	ReferenceAmountMicro *int64 `json:"reference_amount_micros"`
	ReferenceAmountMinor *int64 `json:"reference_amount_minor"`
}

// RateCardMeter is one billed meter.
type RateCardMeter struct {
	Meter             string               `json:"meter"`
	Product           string               `json:"product"`
	Name              string               `json:"name"`
	Kind              string               `json:"kind"`
	ReferenceQuantity int64                `json:"reference_quantity"`
	ReferenceUnit     string               `json:"reference_unit"`
	Prices            []RateCardMeterPrice `json:"prices"`
}

// PricingAmount is a price, or why it could not be priced.
type PricingAmount struct {
	Priced         bool    `json:"priced"`
	AmountMinor    *int64  `json:"amount_minor"`
	UnpricedReason *string `json:"unpriced_reason"`
}

// PricingCurrencyAmount is a PricingAmount in a named currency.
type PricingCurrencyAmount struct {
	Currency string `json:"currency"`
	PricingAmount
}

// RateCardPlanPrice is a plan's monthly prices in one currency.
type RateCardPlanPrice struct {
	Currency                   string        `json:"currency"`
	Server                     PricingAmount `json:"server"`
	ServerWithoutPublicAddress PricingAmount `json:"server_without_public_address"`
	KubernetesNode             PricingAmount `json:"kubernetes_node"`
}

// RateCardPlan is a plan on the rate card.
type RateCardPlan struct {
	Slug     string              `json:"slug"`
	Name     string              `json:"name"`
	VCPU     int64               `json:"vcpu"`
	MemoryMB int64               `json:"memory_mb"`
	DiskGB   int64               `json:"disk_gb"`
	Prices   []RateCardPlanPrice `json:"prices"`
}

// RateCard is every published price. Prices never include VAT.
type RateCard struct {
	NominalMonthHours           int64                   `json:"nominal_month_hours"`
	VATRateBasisPoints          int64                   `json:"vat_rate_basis_points"`
	PricesIncludeVAT            bool                    `json:"prices_include_vat"`
	Meters                      []RateCardMeter         `json:"meters"`
	Plans                       []RateCardPlan          `json:"plans"`
	ApplianceLoadBalancer       []PricingCurrencyAmount `json:"appliance_load_balancer"`
	DNSFreeZones                int64                   `json:"dns_free_zones"`
	KubernetesControlPlaneMinor int64                   `json:"kubernetes_control_plane_minor"`
	ObjectStorageMonthlyMinimum []PricingCurrencyAmount `json:"object_storage_monthly_minimum"`
}

// GetRateCard returns the published rate card.
func (c *Client) GetRateCard(ctx context.Context) (*RateCard, error) {
	var rc RateCard
	if err := c.do(ctx, http.MethodGet, "/pricing/rate-card", nil, &rc); err != nil {
		return nil, fmt.Errorf("getting rate card: %w", err)
	}
	return &rc, nil
}
