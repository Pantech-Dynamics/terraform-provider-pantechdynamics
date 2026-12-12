package databasecacert

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

func TestDataSourceMetadataAndSchema(t *testing.T) {
	ds := New()
	var metaResp datasource.MetadataResponse
	ds.Metadata(context.Background(), datasource.MetadataRequest{ProviderTypeName: "pantechdynamics"}, &metaResp)
	if metaResp.TypeName != "pantechdynamics_database_ca_certificate" {
		t.Fatalf("TypeName = %q, want pantechdynamics_database_ca_certificate", metaResp.TypeName)
	}
	var schemaResp datasource.SchemaResponse
	ds.Schema(context.Background(), datasource.SchemaRequest{}, &schemaResp)
	if schemaResp.Diagnostics.HasError() {
		t.Fatalf("Schema diagnostics: %v", schemaResp.Diagnostics)
	}
	for _, attr := range []string{"id", "pem", "fingerprint"} {
		if _, ok := schemaResp.Schema.Attributes[attr]; !ok {
			t.Errorf("missing expected attribute %q", attr)
		}
	}
}
