package diskofferings

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

var ctx = context.Background()

type fakeAPI struct {
	offerings []client.DiskOffering
	err       error
	currency  string
	calls     int
}

func (f *fakeAPI) ListDiskOfferingsInCurrency(_ context.Context, currency string) ([]client.DiskOffering, error) {
	f.calls++
	f.currency = currency
	return f.offerings, f.err
}

func read(t *testing.T, api offeringAPI) datasource.ReadResponse {
	t.Helper()
	return readWithCurrency(t, api, nil)
}

// readWithCurrency reads with currency set in the configuration (nil: unset).
func readWithCurrency(t *testing.T, api offeringAPI, currency *string) datasource.ReadResponse {
	t.Helper()
	var sresp datasource.SchemaResponse
	New().Schema(ctx, datasource.SchemaRequest{}, &sresp)
	typ := sresp.Schema.Type().TerraformType(ctx)
	obj, ok := typ.(tftypes.Object)
	if !ok {
		t.Fatalf("schema type %T", typ)
	}
	vals := map[string]tftypes.Value{}
	for name, at := range obj.AttributeTypes {
		vals[name] = tftypes.NewValue(at, nil)
	}
	if currency != nil {
		vals["currency"] = tftypes.NewValue(tftypes.String, *currency)
	}
	config := tfsdk.Config{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, vals)}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: sresp.Schema, Raw: tftypes.NewValue(typ, nil)}}
	(&DataSource{api: api}).Read(ctx, datasource.ReadRequest{Config: config}, &resp)
	return resp
}

func TestSchemaIsValid(t *testing.T) {
	var resp datasource.SchemaResponse
	New().Schema(ctx, datasource.SchemaRequest{}, &resp)
	if d := resp.Schema.ValidateImplementation(ctx); d.HasError() {
		t.Fatalf("schema invalid: %v", d)
	}
}

func TestRead(t *testing.T) {
	five := int64(5)
	api := &fakeAPI{offerings: []client.DiskOffering{
		{Slug: "custom", Name: "Custom", CustomSize: true, StorageType: "shared", Currency: "NGN", HourlyPriceMinor: 32},
		{Slug: "small-5gb", Name: "Small", SizeGB: &five, StorageType: "shared", Currency: "NGN", HourlyPriceMinor: 160, MonthlyPriceMinor: 116800},
	}}

	resp := read(t, api)

	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got model
	resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
	if got.ID.ValueString() != "disk_offerings" || len(got.DiskOfferings) != 2 {
		t.Fatalf("state = %+v", got)
	}
	custom, fixed := got.DiskOfferings[0], got.DiskOfferings[1]
	if !custom.CustomSize.ValueBool() || !custom.SizeGB.IsNull() {
		t.Fatalf("custom = %+v: a customized offering has no size, so size_gb must be null, not zero", custom)
	}
	if fixed.Slug.ValueString() != "small-5gb" || fixed.SizeGB.ValueInt64() != 5 || fixed.StorageType.ValueString() != "shared" || fixed.HourlyPriceMinor.ValueInt64() != 160 || fixed.MonthlyPriceMinor.ValueInt64() != 116800 {
		t.Fatalf("fixed = %+v", fixed)
	}
	if !got.Currency.IsNull() || api.currency != "" {
		t.Fatalf("currency = %v, asked for %q: unset must use the organization's currency", got.Currency, api.currency)
	}
}

func TestReadInCurrency(t *testing.T) {
	api := &fakeAPI{offerings: []client.DiskOffering{{Slug: "small-5gb", Currency: "USD", HourlyPriceMinor: 1, MonthlyPriceMinor: 73}}}
	usd := "USD"
	resp := readWithCurrency(t, api, &usd)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got model
	resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
	if api.currency != "USD" || got.Currency.ValueString() != "USD" || got.DiskOfferings[0].Currency.ValueString() != "USD" || got.DiskOfferings[0].MonthlyPriceMinor.ValueInt64() != 73 {
		t.Fatalf("asked %q, state %+v", api.currency, got)
	}
}

func TestReadRefusesAnUnsupportedCurrency(t *testing.T) {
	api := &fakeAPI{}
	eur := "EUR"
	resp := readWithCurrency(t, api, &eur)
	if !resp.Diagnostics.HasError() || api.calls != 0 {
		t.Fatalf("diags = %v, calls = %d", resp.Diagnostics, api.calls)
	}
}

func TestReadEmptyAndError(t *testing.T) {
	resp := read(t, &fakeAPI{})
	var got model
	resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
	if resp.Diagnostics.HasError() || got.DiskOfferings == nil || len(got.DiskOfferings) != 0 {
		t.Fatalf("diags = %v, offerings = %#v", resp.Diagnostics, got.DiskOfferings)
	}
	if !read(t, &fakeAPI{err: &client.APIError{Status: 500}}).Diagnostics.HasError() {
		t.Fatal("want an error")
	}
}

func TestConfigure(t *testing.T) {
	var bad datasource.ConfigureResponse
	(&DataSource{}).Configure(ctx, datasource.ConfigureRequest{ProviderData: 42}, &bad)
	if !bad.Diagnostics.HasError() {
		t.Fatal("wrong type must error")
	}
	var none datasource.ConfigureResponse
	(&DataSource{}).Configure(ctx, datasource.ConfigureRequest{}, &none)
	if none.Diagnostics.HasError() {
		t.Fatal("nil provider data must be ignored")
	}
}
