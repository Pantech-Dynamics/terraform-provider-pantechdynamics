package lookups

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/lookup"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

type databaseAPI interface {
	ListDatabases(ctx context.Context) ([]client.Database, error)
}

var (
	_ datasource.DataSourceWithConfigure      = &DatabaseDataSource{}
	_ datasource.DataSourceWithValidateConfig = &DatabaseDataSource{}
)

// DatabaseDataSource looks up one existing managed database by id or name.
// Databases are addressed strictly via their managed host URL (endpoint).
type DatabaseDataSource struct {
	api databaseAPI
}

// NewDatabase is the factory the provider registers.
func NewDatabase() datasource.DataSource { return &DatabaseDataSource{} }

type databaseLookupModel struct {
	ID                 types.String `tfsdk:"id"`
	Name               types.String `tfsdk:"name"`
	Engine             types.String `tfsdk:"engine"`
	Version            types.String `tfsdk:"version"`
	PlanID             types.String `tfsdk:"plan_id"`
	ZoneID             types.String `tfsdk:"zone_id"`
	Endpoint           types.String `tfsdk:"endpoint"`
	Port               types.Int64  `tfsdk:"port"`
	StorageGB          types.Int64  `tfsdk:"storage_gb"`
	ObservedState      types.String `tfsdk:"observed_state"`
	TLSRequired        types.Bool   `tfsdk:"tls_required"`
	DeletionProtection types.Bool   `tfsdk:"deletion_protection"`
	CreatedAt          types.String `tfsdk:"created_at"`
}

func (d *DatabaseDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database"
}

func (d *DatabaseDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := selectorAttributes("database", "db_", false)
	attrs["engine"] = schema.StringAttribute{Computed: true, Description: "Database engine, such as postgresql, mysql, or mariadb."}
	attrs["version"] = schema.StringAttribute{Computed: true, Description: "Engine version running on the database."}
	attrs["plan_id"] = schema.StringAttribute{Computed: true, Description: "Compute plan ID of the database."}
	attrs["zone_id"] = schema.StringAttribute{Computed: true, Description: "Zone where the database runs."}
	attrs["endpoint"] = schema.StringAttribute{Computed: true, Description: "Managed host URL (DNS hostname) for client connections."}
	attrs["port"] = schema.Int64Attribute{Computed: true, Description: "TCP port the database listens on."}
	attrs["storage_gb"] = schema.Int64Attribute{Computed: true, Description: "Allocated data volume size in GiB."}
	attrs["observed_state"] = schema.StringAttribute{Computed: true, Description: "Current observed state of the database."}
	attrs["tls_required"] = schema.BoolAttribute{Computed: true, Description: "Whether verified TLS is required for connections."}
	attrs["deletion_protection"] = schema.BoolAttribute{Computed: true, Description: "Whether deletion protection is enabled."}
	attrs["created_at"] = schema.StringAttribute{Computed: true, Description: "Creation timestamp in RFC 3339 UTC."}
	resp.Schema = schema.Schema{
		Description: "Looks up one existing managed database by id or name.",
		Attributes:  attrs,
	}
}

func (d *DatabaseDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if api, ok := configureAPI[databaseAPI](req, resp); ok {
		d.api = api
	}
}

func (d *DatabaseDataSource) ValidateConfig(ctx context.Context, req datasource.ValidateConfigRequest, resp *datasource.ValidateConfigResponse) {
	validateSelector(ctx, req, "database", &resp.Diagnostics)
}

func (d *DatabaseDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg databaseLookupModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	dbs, err := d.api.ListDatabases(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading databases", err.Error())
		return
	}
	id, name := selector(cfg.ID, cfg.Name)
	db, err := lookup.Pick(dbs, "database", id, name,
		func(d client.Database) string { return d.ID }, func(d client.Database) string { return d.Name })
	if err != nil {
		resp.Diagnostics.AddError("Database not found", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, databaseLookupModel{
		ID:                 types.StringValue(db.ID),
		Name:               types.StringValue(db.Name),
		Engine:             types.StringValue(db.Engine),
		Version:            types.StringValue(db.Version),
		PlanID:             types.StringValue(db.PlanID),
		ZoneID:             types.StringValue(db.ZoneID),
		Endpoint:           types.StringPointerValue(db.Hostname),
		Port:               types.Int64Value(int64(db.Port)),
		StorageGB:          types.Int64Value(int64(db.DataVolumeSizeGB)),
		ObservedState:      types.StringValue(db.ObservedState),
		TLSRequired:        types.BoolValue(db.TLSRequired),
		DeletionProtection: types.BoolValue(db.DeletionProtection),
		CreatedAt:          resourcekit.Timestamp(db.CreatedAt),
	})...)
}
