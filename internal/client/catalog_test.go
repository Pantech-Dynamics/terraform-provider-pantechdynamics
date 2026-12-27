package client

import (
	"context"
	"net/http"
	"testing"
)

const plansJSON = `{"data":[
 {"id":"plan_1","slug":"individual","name":"Individual","vcpu":1,"memory_mb":1024,"disk_gb":20,
  "price":{"currency":"NGN","monthly_estimate_minor":3760000,"storage_floor_minor":460000,"initial_payment_minor":1504000},"unpriced_reason":null},
 {"id":"plan_2","slug":"starter","name":"Starter","vcpu":1,"memory_mb":2048,"disk_gb":40,"price":null,"unpriced_reason":"NO_PRICE_FOR_CURRENCY"}
],"next_cursor":null}`

func TestListPlans(t *testing.T) {
	tests := []struct {
		name      string
		placement string
		wantQuery string
	}{
		{"default placement sends no filter", "", ""},
		{"vpc placement", "vpc", "placement=vpc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/plans" || r.URL.RawQuery != tt.wantQuery {
					t.Errorf("got %s?%s, want query %q", r.URL.Path, r.URL.RawQuery, tt.wantQuery)
				}
				if r.Header.Get("Idempotency-Key") != "" {
					t.Error("GET must not send an Idempotency-Key")
				}
				_, _ = w.Write([]byte(plansJSON))
			})

			plans, err := c.ListPlans(context.Background(), tt.placement)
			if err != nil {
				t.Fatal(err)
			}
			if len(plans) != 2 {
				t.Fatalf("plans = %+v", plans)
			}
			p := plans[0]
			if p.Slug != "individual" || p.VCPU != 1 || p.MemoryMB != 1024 || p.DiskGB != 20 ||
				p.Price == nil || p.Price.MonthlyEstimateMinor != 3760000 || p.Price.Currency != "NGN" {
				t.Fatalf("plan = %+v price = %+v", p, p.Price)
			}
			if plans[1].Price != nil || plans[1].UnpricedReason == nil || *plans[1].UnpricedReason != "NO_PRICE_FOR_CURRENCY" {
				t.Fatalf("unpriced plan = %+v", plans[1])
			}
		})
	}
}

func TestListImages(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/images" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"img_1","slug":"ubuntu-24-04","name":"Ubuntu","version":"24.04 LTS","zones":["af-abj-1","af-abj-2"]}],"next_cursor":null}`))
	})

	images, err := c.ListImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(images) != 1 || images[0].Slug != "ubuntu-24-04" || len(images[0].Zones) != 2 || images[0].Version != "24.04 LTS" {
		t.Fatalf("images = %+v", images)
	}
}

func TestListImagesDecodesEncryption(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[
			{"id":"img_1","slug":"ubuntu-24-04","name":"Ubuntu","version":"24.04 LTS","zones":[]},
			{"id":"img_2","slug":"ubuntu-24-04-encrypted","name":"Ubuntu (encrypted)","version":"24.04 LTS","zones":["af-abj-1"],"encrypted":true,"encrypted_variant_of":"ubuntu-24-04"}],"next_cursor":null}`))
	})

	images, err := c.ListImages(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if images[0].Encrypted || images[0].EncryptedVariantOf != nil {
		t.Errorf("an image without the fields must read as plain: %+v", images[0])
	}
	if !images[1].Encrypted || images[1].EncryptedVariantOf == nil || *images[1].EncryptedVariantOf != "ubuntu-24-04" {
		t.Errorf("encrypted image = %+v", images[1])
	}
}

func TestListRegions(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/regions" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[{"code":"af-abj","name":"Abuja","placements":[
			{"kind":"standard","zone":"af-abj-1","available":true,"unavailable_reason":null,"private_network_cidr":"10.250.0.0/20"},
			{"kind":"vpc","zone":"af-abj-2","available":false,"unavailable_reason":"ACCOUNT_NOT_READY"}]}],"next_cursor":null}`))
	})

	regions, err := c.ListRegions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(regions) != 1 || len(regions[0].Placements) != 2 {
		t.Fatalf("regions = %+v", regions)
	}
	std, vpc := regions[0].Placements[0], regions[0].Placements[1]
	if std.Kind != PlacementStandard || !std.Available || std.UnavailableReason != nil || std.PrivateNetworkCIDR == nil || *std.PrivateNetworkCIDR != "10.250.0.0/20" {
		t.Fatalf("standard = %+v", std)
	}
	if vpc.Kind != PlacementVPC || vpc.Available || vpc.UnavailableReason == nil || *vpc.UnavailableReason != "ACCOUNT_NOT_READY" || vpc.PrivateNetworkCIDR != nil {
		t.Fatalf("vpc = %+v", vpc)
	}
}

func TestCatalogListsCommonBehaviour(t *testing.T) {
	calls := map[string]func(*Client) error{
		"plans":   func(c *Client) error { _, err := c.ListPlans(context.Background(), ""); return err },
		"images":  func(c *Client) error { _, err := c.ListImages(context.Background()); return err },
		"regions": func(c *Client) error { _, err := c.ListRegions(context.Background()); return err },
	}
	responses := []struct {
		name   string
		status int
		body   string
		check  func(error) bool
	}{
		{"empty list is not an error", 200, `{"data":[],"next_cursor":null}`, func(e error) bool { return e == nil }},
		{"missing data is an empty list", 200, `{"next_cursor":null}`, func(e error) bool { return e == nil }},
		{"unauthenticated", 401, `{"status":401,"code":"UNAUTHENTICATED"}`, func(e error) bool { return HasCode(e, "UNAUTHENTICATED") }},
		{"invalid filter", 400, `{"status":400,"code":"INVALID_FILTER","detail":"placement must be one of standard, vpc."}`, func(e error) bool { return HasCode(e, "INVALID_FILTER") }},
		{"malformed json", 200, `{not json`, func(e error) bool { return e != nil }},
	}
	for name, call := range calls {
		for _, r := range responses {
			t.Run(name+"/"+r.name, func(t *testing.T) {
				c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(r.status)
					_, _ = w.Write([]byte(r.body))
				})
				if err := call(c); !r.check(err) {
					t.Fatalf("err = %v", err)
				}
			})
		}
	}
}

func TestCatalogGetIsRetriedOn5xx(t *testing.T) {
	calls := 0
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"data":[],"next_cursor":null}`))
	})
	if _, err := c.ListImages(context.Background()); err != nil || calls != 2 {
		t.Fatalf("err = %v, calls = %d", err, calls)
	}
}

func TestListDiskOfferings(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/disk-offerings" {
			t.Errorf("path = %q", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"data":[
			{"slug":"custom","name":"Custom","size_gb":null,"custom_size":true,"storage_type":"shared","currency":"NGN","hourly_price_minor":32},
			{"slug":"small-5gb","name":"Small","size_gb":5,"custom_size":false,"storage_type":"shared","currency":"NGN","hourly_price_minor":160},
			{"slug":"small-local-20gb","name":"Small (Local)","size_gb":20,"custom_size":false,"storage_type":"local","currency":"NGN","hourly_price_minor":640}
		],"next_cursor":null}`))
	})

	offerings, err := c.ListDiskOfferings(context.Background())
	if err != nil || len(offerings) != 3 {
		t.Fatalf("offerings = %+v, err = %v", offerings, err)
	}
	custom, fixed, local := offerings[0], offerings[1], offerings[2]
	if !custom.CustomSize || custom.SizeGB != nil {
		t.Fatalf("custom = %+v: a customized offering has no size of its own", custom)
	}
	if fixed.CustomSize || fixed.SizeGB == nil || *fixed.SizeGB != 5 || fixed.StorageType != "shared" || fixed.HourlyPriceMinor != 160 {
		t.Fatalf("fixed = %+v", fixed)
	}
	if local.StorageType != "local" {
		t.Fatalf("local = %+v", local)
	}
}

func TestListDiskOfferingsInCurrency(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/disk-offerings" || r.URL.Query().Get("currency") != "USD" {
			t.Errorf("request = %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"data":[{"slug":"small-5gb","name":"Small","size_gb":5,"custom_size":false,"storage_type":"shared","currency":"USD","hourly_price_minor":1,"monthly_price_minor":73}],"next_cursor":null}`))
	})
	offerings, err := c.ListDiskOfferingsInCurrency(context.Background(), "USD")
	if err != nil || len(offerings) != 1 || offerings[0].Currency != "USD" || offerings[0].MonthlyPriceMinor != 73 {
		t.Fatalf("offerings = %+v, err = %v", offerings, err)
	}
}
