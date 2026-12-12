package databasecacert

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

type api interface {
	GetDatabaseCACertificate(ctx context.Context) (string, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource exposes the platform managed database TLS CA certificate bundle.
type DataSource struct {
	api api
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID          types.String `tfsdk:"id"`
	PEM         types.String `tfsdk:"pem"`
	Fingerprint types.String `tfsdk:"fingerprint"`
}

func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_ca_certificate"
}

func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Returns the Pantech Dynamics Managed Database root CA certificate in PEM format for verified TLS connections against the database host URL.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "SHA-256 fingerprint of the CA certificate bundle.",
			},
			"pem": schema.StringAttribute{
				Computed:    true,
				Description: "PEM-encoded CA certificate bundle.",
			},
			"fingerprint": schema.StringAttribute{
				Computed:    true,
				Description: "Hex-encoded SHA-256 fingerprint of the PEM bundle.",
			},
		},
	}
}

func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type",
			fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	d.api = c
}

func (d *DataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	pem, err := d.api.GetDatabaseCACertificate(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading database CA certificate", err.Error())
		return
	}
	sum := sha256.Sum256([]byte(pem))
	fp := hex.EncodeToString(sum[:])
	resp.Diagnostics.Append(resp.State.Set(ctx, model{
		ID:          types.StringValue(fp),
		PEM:         types.StringValue(pem),
		Fingerprint: types.StringValue(fp),
	})...)
}
