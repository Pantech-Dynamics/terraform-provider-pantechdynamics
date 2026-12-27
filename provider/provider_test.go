package provider_test

import (
	"context"
	"testing"

	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/provider"
)

func TestNewExportsTheProvider(t *testing.T) {
	for name, factory := range map[string]func() fwprovider.Provider{
		"New":              provider.New("1.2.3"),
		"NewWithUserAgent": provider.NewWithUserAgent("1.2.3", "pulumi-pantech/1.0.0"),
		"invalid product":  provider.NewWithUserAgent("1.2.3", "bad\r\nX-Evil: 1"),
	} {
		var resp fwprovider.MetadataResponse
		factory().Metadata(context.Background(), fwprovider.MetadataRequest{}, &resp)
		if resp.TypeName != "pantechdynamics" || resp.Version != "1.2.3" {
			t.Fatalf("%s: metadata %+v", name, resp)
		}
	}
}
