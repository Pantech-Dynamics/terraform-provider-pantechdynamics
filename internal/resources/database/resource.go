// Package database implements the pantechdynamics_database resource.
package database

import (
	"context"
	"errors"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	// idPrefix is the prefix every database id carries.
	idPrefix = "db_"

	// A database is paid for first and then provisioned on its own VM, which
	// takes as long as an instance or longer.
	defaultCreateTimeout = 45 * time.Minute
	defaultUpdateTimeout = 20 * time.Minute
	defaultDeleteTimeout = 30 * time.Minute
)

// databaseAPI is the part of the API client this resource needs. It is defined
// here, by the consumer, so tests can fake it.
type databaseAPI interface {
	CreateDatabase(ctx context.Context, req client.CreateDatabaseRequest) (*client.DatabaseOrderReference, error)
	GetDatabase(ctx context.Context, id string) (*client.Database, error)
	ListDatabases(ctx context.Context) ([]client.Database, error)
	DeleteDatabase(ctx context.Context, id string) (*client.OperationReference, error)
	DeleteDatabaseWithFinalSnapshot(ctx context.Context, id, finalSnapshotName string) (*client.OperationReference, error)
	UpdateDatabase(ctx context.Context, id string, req client.UpdateDatabaseRequest) (*client.Database, error)
	ResizeDatabasePlan(ctx context.Context, id, planSlug string) (*client.OperationReference, error)
	ConfigureDatabasePooling(ctx context.Context, id string, req client.DatabasePoolingRequest) (*client.OperationReference, error)
	StartDatabase(ctx context.Context, id string) (*client.OperationReference, error)
	StopDatabase(ctx context.Context, id string) (*client.OperationReference, error)
	ReplaceDatabaseAccessRules(ctx context.Context, id string, cidrs []string) (*client.OperationReference, error)
	SetDatabaseSecurityGroups(ctx context.Context, id string, groupIDs []string) (*client.OperationReference, error)
	ChangeDatabasePassword(ctx context.Context, id, password string) (*client.OperationReference, error)
	ResizeDatabaseStorage(ctx context.Context, id string, storageGB int64) (*client.OperationReference, error)
	WaitForDatabaseOrder(ctx context.Context, id string) (*client.DatabaseOrder, error)
	WaitForOperation(ctx context.Context, id string, done client.DoneCheck) error
	WaitUntil(ctx context.Context, what string, done client.DoneCheck) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
	_ resource.ResourceWithModifyPlan  = &Resource{}
)

// Resource manages one managed database.
type Resource struct {
	api databaseAPI
}

// New is the factory the provider registers.
func New() resource.Resource {
	return &Resource{}
}

// Metadata sets the resource type name: pantechdynamics_database.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database"
}

// Schema describes the attributes.
func (r *Resource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	// For a computed argument: left out of the configuration it is planned as
	// unknown, which a plain RequiresReplace takes for a change, and so would
	// destroy the database on any update at all.
	replaceSet := []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseStateForUnknown()}
	replaceSetInt := []planmodifier.Int64{int64planmodifier.RequiresReplaceIfConfigured(), int64planmodifier.UseStateForUnknown()}
	replaceSetBool := []planmodifier.Bool{boolplanmodifier.RequiresReplaceIfConfigured(), boolplanmodifier.UseStateForUnknown()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A managed PostgreSQL, MySQL or MariaDB database on its own VM, reachable only from private networks and the CIDRs in access_rules. Creating one places an order that is paid first, from account credit or the default card, like an instance of the same plan, so it costs money. An order not paid within one hour expires (failure_code payment_expired) and nothing is provisioned. " +
			"The admin password is the write-only argument password_wo, so it is never stored in plan or state; this needs Terraform 1.11 or later. Access rules, security groups, the storage size (grow only), the password (through password_wo_version) and the power state can be changed in place. Every other argument replaces the database, which destroys its data.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Identifier of the database, starting with db_.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				Description: "Name of the database, 1 to 255 characters, unique in the account. Can be updated in place.",
				Required:    true,
				Validators:  []validator.String{resourcekit.NameLength("database", 255)},
			},
			"engine": schema.StringAttribute{
				Description: "Database engine: \"postgresql\", \"mysql\", \"mariadb\" or \"valkey\" (an in-memory key-value store that speaks the Redis protocol, for caches, sessions and job queues; offered where Managed Valkey is enabled for your organization). " +
					"See the pantechdynamics_database_engines data source. Features of the SQL engines (pooling, extensions, logical databases, users, replicas and so on) are refused on valkey with ENGINE_FEATURE_UNSUPPORTED. Changing it replaces the database.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.OneOf(client.EnginePostgreSQL, client.EngineMySQL, client.EngineMariaDB, client.EngineValkey)},
			},
			"version": schema.StringAttribute{
				Description:   "Engine version line, for example \"18\", from the pantechdynamics_database_engines data source. Changing it replaces the database.",
				Required:      true,
				PlanModifiers: replace,
			},
			"plan_slug": schema.StringAttribute{
				Description: "Plan that sizes the database (vCPU, memory, and the plan's disk_gb as the data volume), from the pantechdynamics_plans data source. Changing it vertically resizes the database in place.",
				Required:    true,
			},
			"zone_id": schema.StringAttribute{
				Description:   "Zone to create the database in, for example \"af-abj-2\" (a VPC zone, which needs subnet_id) or \"af-abj-1\" (a standard zone, which takes no subnet_id). See the pantechdynamics_regions data source. Changing it replaces the database.",
				Required:      true,
				PlanModifiers: replace,
			},
			"subnet_id": schema.StringAttribute{
				Description:   "Id of the VPC subnet to place the database in, from pantechdynamics_subnet. Required in a VPC zone, and must be omitted in a standard zone. Changing it replaces the database.",
				Optional:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.IDPrefix("subnet", "snet_")},
			},
			"source_snapshot_id": schema.StringAttribute{
				Description:   "Optional database snapshot id (snap_...) to restore the data volume from at creation. Changing it replaces the database.",
				Optional:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.IDPrefix("snapshot", "snap_")},
			},
			"final_snapshot_name": schema.StringAttribute{
				Description: "Optional name for a retained final snapshot taken immediately before deleting the database.",
				Optional:    true,
			},
			"tls_required": schema.BoolAttribute{
				Description: "True when the database enforces verified TLS 1.2+ and refuses plaintext connections.",
				Computed:    true,
			},
			"deletion_protection": schema.BoolAttribute{
				Description: "When true, server-side deletion protection blocks deleting this database until set to false.",
				Optional:    true,
				Computed:    true,
			},
			"tags": schema.MapAttribute{
				Description: "Customer-defined key-value tags (at most 20 pairs). Updated in place.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
			},
			"maintenance_window_day": schema.Int64Attribute{
				Description: "Preferred weekly maintenance day (0=Sunday .. 6=Saturday). Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"maintenance_window_hour_utc": schema.Int64Attribute{
				Description: "Preferred weekly maintenance hour in UTC (0-23). Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"auto_minor_version_upgrade": schema.BoolAttribute{
				Description: "Automatically apply minor engine and OS updates during the maintenance window. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"backup_window_hour_utc": schema.Int64Attribute{
				Description: "Preferred daily automated backup hour in UTC (0-23). Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"backup_retention_days": schema.Int64Attribute{
				Description: "Automated backup retention period in days (0-35). Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"pitr_enabled": schema.BoolAttribute{
				Description: "Keep the transaction log so a new database can be made as this one was at any second in its restore window. Needs backup_retention_days of 1 or more; turning it off deletes the kept log. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"restore_from_database_id": schema.StringAttribute{
				Description:   "Make this database a copy of another (db_...) as it was at restore_target_time. Set with restore_target_time, and the source's engine, version and zone_id. Changing it replaces the database.",
				Optional:      true,
				PlanModifiers: replace,
			},
			"restore_target_time": schema.StringAttribute{
				Description:   "The second (RFC 3339) to copy restore_from_database_id at, inside its restore window. Changing it replaces the database.",
				Optional:      true,
				PlanModifiers: replace,
			},
			"earliest_restorable_time": schema.StringAttribute{
				Description: "The earliest time (RFC 3339) a point-in-time copy of this database can be made at; null until the window opens.",
				Computed:    true,
			},
			"latest_restorable_time": schema.StringAttribute{
				Description: "The latest time (RFC 3339) a point-in-time copy of this database can be made at, usually 5 to 10 minutes behind now; null until the window opens.",
				Computed:    true,
			},
			"encrypted": schema.BoolAttribute{
				Description:   "Encrypt the data disk at rest, and so its snapshots and backups. Offered where the engine's `encryption_available` is true in `GET /public/v1/database-engines`. A read replica always follows its primary. Changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSetBool,
			},
			"kms_key_id": schema.StringAttribute{
				Description:   "Your own encryption key (ek_..., see `pantechdynamics_database_encryption_key`) for the data disk. Needs `encrypted = true` and an enabled key. Left out, Pantech manages the key. A read replica and a database restored from a snapshot always use their source's key. Changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSet,
			},
			"initial_database_name": schema.StringAttribute{
				Description:   "A database to create on the new server: a lowercase letter, then lowercase letters, digits or underscores, at most 63. PostgreSQL always has `defaultdb` too. Chosen at create; changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSet,
			},
			"charset": schema.StringAttribute{
				Description:   "Character set of new databases on the server, on MySQL and MariaDB, for example `latin1` (default `utf8mb4`). PostgreSQL is always `UTF8`. Chosen at create; changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSet,
			},
			"collation": schema.StringAttribute{
				Description:   "How text is sorted and compared by default: on MySQL and MariaDB a collation of the character set, for example `utf8mb4_unicode_ci`; on PostgreSQL `C.UTF-8` (the default), `C`, or a language such as `en-US`. Chosen at create; changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSet,
			},
			"timezone": schema.StringAttribute{
				Description:   "Time zone sessions start in, for example `Africa/Lagos` (default `UTC`). Chosen at create; changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSet,
			},
			"primary_database_id": schema.StringAttribute{
				Description:   "Set to a database's id (db_...) to make this database a read replica of it: a database of its own, with its own hostname, that copies the primary and then follows it, read only, on a different server. engine, version, zone_id and subnet_id must be the primary's; the admin login and password are the primary's, so do not set password_wo. It is billed like any database of its plan. A primary with read replicas cannot be deleted. Changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSet,
			},
			"replica_role": schema.StringAttribute{
				Description: "`replica` for a read replica, else `standalone`.",
				Computed:    true,
			},
			"replication_delay_seconds": schema.Int64Attribute{
				Description:   "For a read replica: how many seconds after its primary it applies each change, up to 86400 (24 hours), so a mistake on the primary can be left out by promoting the replica in time. Changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSetInt,
			},
			"ha_enabled": schema.BoolAttribute{
				Description:   "Keep a standby, a copy on another server host in the same zone, to fail over to. The standby is billed as a second database of the same plan. Not offered in zones with private networks, nor on a read replica. It protects against a server host failing, not the loss of a zone. Changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSetBool,
			},
			"standby_zone_id": schema.StringAttribute{
				Description: "Zone of the standby (the database's own zone, on another server host), or null when the database has none.",
				Computed:    true,
			},
			"pooling_enabled": schema.BoolAttribute{
				Description: "Run a connection pooler on the database's server: PgBouncer on PostgreSQL (port 6432), ProxySQL on MySQL and MariaDB (port 6033), at the database's hostname, with the same logins and TLS. Turned on once the database is running, and updated in place. Billed while it runs: the database's vCPUs, at least 2, at USD 0.0165 per vCPU-hour.",
				Optional:    true,
				Computed:    true,
			},
			"pool_mode": schema.StringAttribute{
				Description: "Connection pooling mode: `transaction` (the default) or `session`. Updated in place.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.String{resourcekit.OneOf("transaction", "session")},
			},
			"pool_size": schema.Int64Attribute{
				Description: "Server connections the pooler keeps per database and login, 1-500 (default 25). Updated in place.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.Int64{resourcekit.IntBetween(1, 500)},
			},
			"pooled_port": schema.Int64Attribute{
				Description: "The pooler's port while it runs, at the database's hostname; null while it does not.",
				Computed:    true,
			},
			"fallback_port": schema.Int64Attribute{
				Description: "For a MySQL or MariaDB database reached by its hostname from the internet: its own port, for clients that cannot send the hostname over TLS (the `mysql` command line before 8.1, older drivers). Null otherwise.",
				Computed:    true,
			},
			"pooled_hostname": schema.StringAttribute{
				Description: "Always null: the pooler runs at the database's own hostname, on `pooled_port`.",
				Computed:    true,
			},
			"storage_autoscaling_enabled": schema.BoolAttribute{
				Description: "Automatically grow data volume as disk usage rises. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"max_storage_gb": schema.Int64Attribute{
				Description: "Maximum storage cap in GB for autoscaling. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"custom_port": schema.Int64Attribute{
				Description:   "Port the engine listens on, 1024 to 65535 (default 5432 on PostgreSQL, 3306 on MySQL and MariaDB). 4444, 6032, 6033, 6070, 6432, 33060 and 33062 are used by the server itself and refused. Chosen at create; changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: replaceSetInt,
				Validators:    []validator.Int64{resourcekit.IntBetween(1024, 65535)},
			},
			"publicly_accessible": schema.BoolAttribute{
				Description: "Make a database in a VPC subnet reachable from the internet at `public_endpoint`, from the addresses its access rules allow. Its public address is billed by the hour while it is held, also while the database is stopped. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"public_endpoint": schema.StringAttribute{
				Description: "The hostname to connect to from the internet, on the same port. Null while public access is off or being set up, which takes about a minute: the next refresh shows it.",
				Computed:    true,
			},
			"private_link_enabled": schema.BoolAttribute{
				Description: "Whether the database has had a private endpoint in another VPC. Read-only: add one with `pantechdynamics_database_private_endpoint`.",
				Computed:    true,
			},
			"parameter_group_id": schema.StringAttribute{
				Description: "Optional parameter group id (dbpg_...) attached to this database. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"parameter_group_status": schema.StringAttribute{
				Description: "Whether the database runs the attached parameter group's current values: `pending` (applied within minutes of attaching or editing the group), `applied`, or `failed` (the database refused them and kept its previous values). Null without a group.",
				Computed:    true,
			},
			"parameter_group_error": schema.StringAttribute{
				Description: "Why the parameters were not applied when `parameter_group_status` is `failed`, for example `INVALID_PARAMETER`; otherwise null.",
				Computed:    true,
			},
			"pending_reboot": schema.BoolAttribute{
				Description: "True when static parameter changes require a reboot to take effect.",
				Computed:    true,
			},
			"performance_insights_enabled": schema.BoolAttribute{
				Description: "Record query insights. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"performance_insights_retention_days": schema.Int64Attribute{
				Description: "How many days query insights are kept. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"audit_logging_enabled": schema.BoolAttribute{
				Description: "Keep an audit log on the server: connections, schema and role changes on PostgreSQL; connections, schema, user and permission changes on MariaDB; every statement on MySQL, which slows a busy database. The last 1 GB or so is kept. Updated in place; on PostgreSQL a change takes effect at the next reboot (pending_reboot).",
				Optional:    true,
				Computed:    true,
			},
			"iam_auth_enabled": schema.BoolAttribute{
				Description: "Allow 15-minute logins that act as one of the database's users (temporary logins, `POST /databases/{id}/iam-token`). Turning it off stops new ones; those already given out end on time. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"backup_replication_region": schema.StringAttribute{
				Description: "Optional secondary region for cross-region backup replication. Updated in place.",
				Optional:    true,
				Computed:    true,
			},
			"auto_pause_minutes": schema.Int64Attribute{
				Description: "Pause the database after this many minutes with no connections, 15 to 10080; 0, the default, never does. A paused database is billed for storage only, and starts again by itself when someone connects: that first connection waits a few seconds. `desired_state` does not change. Not for a read replica or a database with a standby. Updated in place.",
				Optional:    true,
				Computed:    true,
				Validators:  []validator.Int64{autoPauseValidator{}},
			},
			"eviction_policy": schema.StringAttribute{
				Description: "Valkey only: what happens when the data reaches the plan's memory limit. \"noeviction\" (the default) refuses writes with an out-of-memory error and keeps every key: choose it for job queues (such as BullMQ) and anything you cannot lose. " +
					"The others remove keys to make room: \"allkeys-lru\" (least recently used, the usual choice for a cache), \"allkeys-lfu\" (least frequently used), \"volatile-lru\", \"volatile-lfu\" and \"volatile-ttl\" (only keys with an expiry). " +
					"Updated in place; the server applies a change within about 10 minutes. Refused for the SQL engines.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Validators:    []validator.String{resourcekit.OneOf(client.EvictionPolicies...)},
			},
			"connection_uri": schema.StringAttribute{
				Description: "Valkey only: the TLS connection URI, rediss://<admin_username>@<hostname>:<port>/0, without the password. Put the password after the user name (rediss://user:password@...) in your application's secret store, not in code, and verify the server with pantechdynamics_database_ca_certificate. Null for the SQL engines and before the database has a hostname.",
				Computed:    true,
			},
			"admin_username": schema.StringAttribute{
				Description:   "Admin login to connect with: 3 to 32 lowercase letters, digits or underscores, starting with a letter. Reserved names are refused: root, postgres, public, none, all, user, sys, system, replication, current_user, current_role and session_user, and any name starting with pg_, mysql, mariadb or pantech. Defaults to \"dbadmin\". It is not a superuser: on PostgreSQL and MySQL it can create further users and databases; on MariaDB it is the only login. Changing it replaces the database.",
				Optional:      true,
				Computed:      true,
				Default:       stringdefault.StaticString(client.DefaultDatabaseAdminUsername),
				PlanModifiers: replace,
				Validators:    []validator.String{adminUsernameValidator{}},
			},
			"access_rules": schema.SetAttribute{
				Description: "IPv4 CIDRs allowed to connect to the engine's port, at most 50, each /8 to /32 with its host bits clear (10.0.1.0/24, not 10.0.1.7/24) and each once (0.0.0.0/0 is refused). Together with the ranges security_group_ids adds, a database takes at most 1024 ranges. This is the database's own allow-list (security_group_ids can add more ranges; effective_access_rules shows the result): changing it replaces every rule in place, and removing a CIDR also ends connections already open from it. Omit it to keep the zone's default (the subnet's VPC CIDR in a VPC zone, none in a standard zone) and whatever the platform reports; set [] for no access.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseStateForUnknown(),
				},
				Validators: []validator.Set{accessRulesValidator{}},
			},
			"security_group_ids": schema.SetAttribute{
				Description: "Ids of up to 5 of your security groups (the 1024-range limit of access_rules counts their ranges too), from pantechdynamics_security_group, whose rules add allowed ranges alongside access_rules. Only ingress rules for tcp or all protocols whose ports include the engine's port and whose CIDR is IPv4 /8 or longer count; every other rule is listed in ignored_security_group_rules. The groups are never attached to the database server, and when a group's rules change the database follows automatically. Changing this list replaces the whole set in place; [] detaches every group. A group cannot be deleted while a database uses it.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.Set{
					setplanmodifier.UseStateForUnknown(),
				},
				Validators: []validator.Set{securityGroupIDsValidator{}},
			},
			"effective_access_rules": schema.ListNestedAttribute{
				Description: "The allow-list as the database applies it: its own access_rules plus the ranges its security groups add, each range once under its first source.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"cidr":     schema.StringAttribute{Computed: true, Description: "IPv4 range allowed."},
					"protocol": schema.StringAttribute{Computed: true, Description: "Always \"tcp\"."},
					"port":     schema.Int64Attribute{Computed: true, Description: "The engine's port."},
					"source":   schema.StringAttribute{Computed: true, Description: "\"access_rule\", or \"security_group:\" followed by the group's id."},
				}},
			},
			"ignored_security_group_rules": schema.ListNestedAttribute{
				Description: "Rules of the attached security groups that do not apply to the database, and why.",
				Computed:    true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"security_group_id": schema.StringAttribute{Computed: true, Description: "The group the rule belongs to."},
					"direction":         schema.StringAttribute{Computed: true, Description: "\"ingress\" or \"egress\"."},
					"protocol":          schema.StringAttribute{Computed: true, Description: "\"tcp\", \"udp\", \"icmp\" or \"all\"."},
					"port_range":        schema.StringAttribute{Computed: true, Description: "A port or range, or null for all ports."},
					"cidr":              schema.StringAttribute{Computed: true, Description: "The rule's range."},
					"reason":            schema.StringAttribute{Computed: true, Description: "egress_rule, protocol_not_tcp, port_not_covered, cidr_too_wide or cidr_not_ipv4."},
				}},
			},
			"desired_state": schema.StringAttribute{
				Description: "Whether the database should be \"running\" or \"stopped\". Defaults to \"running\". Changing it starts or stops the database in place. A password change needs it running, so it is started for the change and stopped again if it should be stopped.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(client.DatabaseRunning),
				Validators:  []validator.String{resourcekit.OneOf(client.DatabaseRunning, client.DatabaseStopped)},
			},
			"password_wo": schema.StringAttribute{
				Description: "Admin password, 16 to 128 printable ASCII characters with no spaces, quotes or backslashes. Write-only: Terraform sends it to the API and never stores it in plan or state, and the API never returns it. Requires Terraform 1.11 or later. It is required, except on a read replica (primary_database_id set), which signs in with its primary's password and must not set it: a password the API generates is returned only once and could not be kept out of state. Terraform cannot see a change to a write-only value: to change the password, change password_wo and increase password_wo_version together. Read it from a secret store or an ephemeral resource, not a literal.",
				Optional:    true,
				Sensitive:   true,
				WriteOnly:   true,
				Validators:  []validator.String{passwordValidator{}},
			},
			"password_wo_version": schema.Int64Attribute{
				Description: "Any number that you change whenever password_wo changes. A change sets the database's admin password to password_wo in place (the database must be running, and is started for it if needed). After an import it holds no value, so setting it sets the password.",
				Optional:    true,
			},
			"plan_id": schema.StringAttribute{
				Description:   "Identifier of the plan the database runs on.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"port": schema.Int64Attribute{
				Description:   "The port to connect to, for example 5432 for PostgreSQL and 3306 for MySQL and MariaDB. A MySQL or MariaDB database reached by its hostname from the internet keeps 3306 for clients that connect with TLS and send the hostname (the `mysql` command line needs `--tls-sni-servername=<hostname>`; the `mariadb` command line and current drivers send it); other clients use `fallback_port`.",
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"hostname": schema.StringAttribute{
				Description:   "Hostname to connect to, for example db-7k2q9x4m1a.af-abj-2.db.pantechdynamics.com. It resolves to the database's private address, or, while the database is reached by its hostname from the internet, to a public address; its access rules decide who can connect either way.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"private_ip": schema.StringAttribute{
				Description:   "Private IPv4 address of the database.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"storage_gb": schema.Int64Attribute{
				Description: "Size of the data disk in GB. Omit it for the plan's disk_gb. At least the plan's disk_gb (or the zone's min_gb when larger) and at most the zone's max_gb (2000 GB today); above that minimum it must be a multiple of the zone's step_gb (10 GB today), which the API checks. Read each zone's limits and price per GB from storage in pantechdynamics_database_engines. The upfront payment and the hourly storage price use this size. " +
					"Increasing it grows the disk in place, online and without a restart (the database must be running, so a stopped one is started for it and stopped again); storage is billed at the new size once the resize completes. It can never shrink: a smaller value is an error at plan time, and the database is never replaced for it. A resize made outside Terraform shows here after a refresh.",
				Optional:   true,
				Computed:   true,
				Validators: []validator.Int64{resourcekit.IntBetween(1, maxStorageGB)},
			},
			"data_volume_size_gb": schema.Int64Attribute{
				Description: "Size of the data disk in GB as in place and billed. It changes once a storage resize completes.",
				Computed:    true,
			},
			"observed_state": schema.StringAttribute{
				Description: "State of the database as the platform sees it, for example \"running\".",
				Computed:    true,
			},
			"failure_code": schema.StringAttribute{
				Description: "Why the database failed, when it has.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description:   "When the database was created, in RFC 3339 UTC, to the second.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"updated_at": schema.StringAttribute{
				Description: "When the database was last changed, in RFC 3339 UTC, to the second.",
				Computed:    true,
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(databaseAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create places the order, saves the database id straight away, then waits for
// the order to be paid and provisioned and for the database to run. Saving
// first means a timeout cannot orphan an order that has been paid for.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	password, ok := createPassword(ctx, req.Config, plan, &resp.Diagnostics)
	if !ok {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, plan.Timeouts.Create, defaultCreateTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	createReq, diags := toCreateRequest(ctx, plan, password)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	placed, err := placeOrder(ctx, r.api, createReq)
	if err != nil {
		addCreateError(&resp.Diagnostics, err)
		return
	}
	id := placed.databaseID()
	resp.Diagnostics.Append(resp.State.Set(ctx, pendingModel(plan, id, placed.adminUsername()))...)

	opID := ""
	if placed.Order != nil {
		order, err := r.api.WaitForDatabaseOrder(ctx, placed.Order.OrderID)
		if err != nil {
			addWaitError(&resp.Diagnostics, "Error creating database", id, err)
			return
		}
		if order.OperationID != nil {
			opID = *order.OperationID
		}
	}
	if err := r.waitFor(ctx, opID, "database "+id+" to run", r.hasObservedState(id, client.DatabaseRunning)); err != nil {
		addWaitError(&resp.Diagnostics, "Error creating database", id, err)
		return
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	// The create request takes no security groups, so they are attached after.
	if groups := knownSet(plan.SecurityGroupIDs); len(groups) > 0 {
		if err := r.setSecurityGroups(ctx, id, groups); err != nil {
			addUpdateError(&resp.Diagnostics, "Error attaching security groups to the new database", id, err)
			return
		}
		r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	// Pooling needs the running database's certificate, so it is turned on
	// once the database runs.
	if plan.PoolingEnabled.ValueBool() {
		if err := r.configurePooling(ctx, id, plan); err != nil {
			addUpdateError(&resp.Diagnostics, "Error turning on connection pooling on the new database", id, err)
			r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
			return
		}
		r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if plan.DesiredState.ValueString() != client.DatabaseStopped {
		return
	}

	// A database is always created running, so a requested stop comes after.
	if err := r.applyPower(ctx, id, client.DatabaseStopped); err != nil {
		addWaitError(&resp.Diagnostics, "Error stopping the new database", id, err)
		return
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
}

// Read refreshes state. A database that is gone or reported as deleted is
// removed from state, so the next plan recreates it.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	db, err := r.api.GetDatabase(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) || (err == nil && db.ObservedState == client.DatabaseDeleted) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading database", err, nil)
		return
	}
	next, diags := fromAPIResponse(state, db)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// Update applies the in-place changes: access rules, security groups, storage,
// password and power state. A storage resize or a password change needs the
// database running, so it is started first when
// needed, and the last step brings it to the state the configuration asks for.
// State is refreshed after each step, so a step that succeeded is not lost if a
// later one fails.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, plan.Timeouts.Update, defaultUpdateTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	id := state.ID.ValueString()
	rulesChanged := !plan.AccessRules.IsUnknown() && !plan.AccessRules.IsNull() && !plan.AccessRules.Equal(state.AccessRules)
	groupsChanged := !plan.SecurityGroupIDs.IsUnknown() && !plan.SecurityGroupIDs.IsNull() && !plan.SecurityGroupIDs.Equal(state.SecurityGroupIDs)
	passwordChanged := !plan.PasswordWOVersion.IsNull() && !plan.PasswordWOVersion.Equal(state.PasswordWOVersion)
	storageGrows := !plan.StorageGB.IsNull() && !plan.StorageGB.IsUnknown() &&
		(state.StorageGB.IsNull() || plan.StorageGB.ValueInt64() > state.StorageGB.ValueInt64())
	nameChanged := !plan.Name.IsUnknown() && !plan.Name.Equal(state.Name)
	protectionChanged := !plan.DeletionProtection.IsUnknown() && !plan.DeletionProtection.Equal(state.DeletionProtection)
	tagsChanged := !plan.Tags.IsUnknown() && !plan.Tags.Equal(state.Tags)
	maintDayChanged := !plan.MaintenanceWindowDay.IsUnknown() && !plan.MaintenanceWindowDay.Equal(state.MaintenanceWindowDay)
	maintHourChanged := !plan.MaintenanceWindowHourUTC.IsUnknown() && !plan.MaintenanceWindowHourUTC.Equal(state.MaintenanceWindowHourUTC)
	autoMinorChanged := !plan.AutoMinorVersionUpgrade.IsUnknown() && !plan.AutoMinorVersionUpgrade.Equal(state.AutoMinorVersionUpgrade)
	backupHourChanged := !plan.BackupWindowHourUTC.IsUnknown() && !plan.BackupWindowHourUTC.Equal(state.BackupWindowHourUTC)
	backupRetChanged := !plan.BackupRetentionDays.IsUnknown() && !plan.BackupRetentionDays.Equal(state.BackupRetentionDays)
	pitrChanged := !plan.PITREnabled.IsUnknown() && !plan.PITREnabled.Equal(state.PITREnabled)
	autoscaleChanged := !plan.StorageAutoscalingEnabled.IsUnknown() && !plan.StorageAutoscalingEnabled.Equal(state.StorageAutoscalingEnabled)
	maxStorageChanged := !plan.MaxStorageGB.IsUnknown() && !plan.MaxStorageGB.Equal(state.MaxStorageGB)
	publicChanged := !plan.PubliclyAccessible.IsUnknown() && !plan.PubliclyAccessible.Equal(state.PubliclyAccessible)
	paramGroupChanged := !plan.ParameterGroupID.IsUnknown() && !plan.ParameterGroupID.Equal(state.ParameterGroupID)
	piChanged := !plan.PerformanceInsightsEnabled.IsUnknown() && !plan.PerformanceInsightsEnabled.Equal(state.PerformanceInsightsEnabled)
	piRetChanged := !plan.PerformanceInsightsRetentionDays.IsUnknown() && !plan.PerformanceInsightsRetentionDays.Equal(state.PerformanceInsightsRetentionDays)
	auditChanged := !plan.AuditLoggingEnabled.IsUnknown() && !plan.AuditLoggingEnabled.Equal(state.AuditLoggingEnabled)
	iamChanged := !plan.IAMAuthEnabled.IsUnknown() && !plan.IAMAuthEnabled.Equal(state.IAMAuthEnabled)
	drRegionChanged := !plan.BackupReplicationRegion.IsUnknown() && !plan.BackupReplicationRegion.Equal(state.BackupReplicationRegion)
	autoPauseChanged := !plan.AutoPauseMinutes.IsUnknown() && !plan.AutoPauseMinutes.Equal(state.AutoPauseMinutes)
	evictionChanged := !plan.EvictionPolicy.IsUnknown() && !plan.EvictionPolicy.IsNull() && !plan.EvictionPolicy.Equal(state.EvictionPolicy)
	planChanged := !plan.PlanSlug.IsUnknown() && !state.PlanSlug.IsNull() && !plan.PlanSlug.Equal(state.PlanSlug)
	poolingChanged := poolingDiffers(plan, state)

	if nameChanged || protectionChanged || tagsChanged || maintDayChanged || maintHourChanged || autoMinorChanged || backupHourChanged || backupRetChanged || pitrChanged || autoscaleChanged || maxStorageChanged || publicChanged || paramGroupChanged || piChanged || piRetChanged || auditChanged || iamChanged || drRegionChanged || autoPauseChanged || evictionChanged {
		var upd client.UpdateDatabaseRequest
		if nameChanged {
			n := plan.Name.ValueString()
			upd.Name = &n
		}
		if protectionChanged {
			dp := plan.DeletionProtection.ValueBool()
			upd.DeletionProtection = &dp
		}
		if tagsChanged {
			t, diags := knownTags(ctx, plan.Tags)
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
			upd.Tags = &t
		}
		if maintDayChanged {
			v := plan.MaintenanceWindowDay.ValueInt64()
			upd.MaintenanceWindowDay = &v
		}
		if maintHourChanged {
			v := plan.MaintenanceWindowHourUTC.ValueInt64()
			upd.MaintenanceWindowHourUTC = &v
		}
		if autoMinorChanged {
			v := plan.AutoMinorVersionUpgrade.ValueBool()
			upd.AutoMinorVersionUpgrade = &v
		}
		if backupHourChanged {
			v := plan.BackupWindowHourUTC.ValueInt64()
			upd.BackupWindowHourUTC = &v
		}
		if backupRetChanged {
			v := plan.BackupRetentionDays.ValueInt64()
			upd.BackupRetentionDays = &v
		}
		if pitrChanged {
			v := plan.PITREnabled.ValueBool()
			upd.PITREnabled = &v
		}
		if autoscaleChanged {
			v := plan.StorageAutoscalingEnabled.ValueBool()
			upd.StorageAutoscalingEnabled = &v
		}
		if maxStorageChanged {
			upd.MaxStorageGB = resourcekit.IntPtr(plan.MaxStorageGB)
		}
		if publicChanged {
			v := plan.PubliclyAccessible.ValueBool()
			upd.PubliclyAccessible = &v
		}
		if paramGroupChanged {
			v := plan.ParameterGroupID.ValueString()
			upd.ParameterGroupID = &v
		}
		if piChanged {
			v := plan.PerformanceInsightsEnabled.ValueBool()
			upd.PerformanceInsightsEnabled = &v
		}
		if piRetChanged {
			upd.PerformanceInsightsRetentionDays = resourcekit.IntPtr(plan.PerformanceInsightsRetentionDays)
		}
		if auditChanged {
			v := plan.AuditLoggingEnabled.ValueBool()
			upd.AuditLoggingEnabled = &v
		}
		if iamChanged {
			v := plan.IAMAuthEnabled.ValueBool()
			upd.IAMAuthEnabled = &v
		}
		if drRegionChanged {
			v := plan.BackupReplicationRegion.ValueString()
			upd.BackupReplicationRegion = &v
		}
		if autoPauseChanged {
			upd.AutoPauseMinutes = resourcekit.IntPtr(plan.AutoPauseMinutes)
		}
		if evictionChanged {
			v := plan.EvictionPolicy.ValueString()
			upd.EvictionPolicy = &v
		}
		if _, err := r.api.UpdateDatabase(ctx, id, upd); err != nil {
			addUpdateError(&resp.Diagnostics, "Error updating database settings", id, err)
			return
		}
	}
	if planChanged {
		ref, err := r.api.ResizeDatabasePlan(ctx, id, plan.PlanSlug.ValueString())
		if err != nil {
			addUpdateError(&resp.Diagnostics, "Error resizing the database plan", id, err)
			r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
			return
		}
		if err := r.api.WaitForOperation(ctx, ref.OperationID, r.hasObservedState(id, state.ObservedState.ValueString())); err != nil {
			addUpdateError(&resp.Diagnostics, "Error waiting for database resize", id, err)
			r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
			return
		}
	}

	var password string
	if passwordChanged {
		if password, ok = configPassword(ctx, req.Config, &resp.Diagnostics); !ok {
			return
		}
	}

	if rulesChanged {
		cidrs, diags := cidrsOf(ctx, plan.AccessRules)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if err := r.replaceAccessRules(ctx, id, cidrs); err != nil {
			addUpdateError(&resp.Diagnostics, "Error replacing the access rules", id, err)
			return
		}
	}
	if groupsChanged {
		if err := r.setSecurityGroups(ctx, id, knownSet(plan.SecurityGroupIDs)); err != nil {
			addUpdateError(&resp.Diagnostics, "Error setting the security groups", id, err)
			return
		}
	}
	if storageGrows {
		if err := r.resizeStorage(ctx, id, plan.StorageGB.ValueInt64()); err != nil {
			addUpdateError(&resp.Diagnostics, "Error growing the database storage", id, err)
			r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
			return
		}
	}
	if poolingChanged {
		if err := r.applyPower(ctx, id, client.DatabaseRunning); err != nil {
			addUpdateError(&resp.Diagnostics, "Error starting the database to change its connection pooling", id, err)
			return
		}
		if err := r.configurePooling(ctx, id, plan); err != nil {
			addUpdateError(&resp.Diagnostics, "Error changing the database's connection pooling", id, err)
			r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
			return
		}
	}
	if passwordChanged {
		if err := r.applyPower(ctx, id, client.DatabaseRunning); err != nil {
			addUpdateError(&resp.Diagnostics, "Error starting the database to change its password", id, err)
			return
		}
		if err := r.changePassword(ctx, id, password); err != nil {
			addUpdateError(&resp.Diagnostics, "Error changing the database password", id, err)
			r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
			return
		}
	}
	if err := r.applyPower(ctx, id, plan.DesiredState.ValueString()); err != nil {
		addUpdateError(&resp.Diagnostics, "Error changing the database power state", id, err)
		return
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
}

// Delete removes the database and waits until it is gone. A database that is
// already gone counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, state.Timeouts.Delete, defaultDeleteTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	id := state.ID.ValueString()
	var (
		ref *client.OperationReference
		err error
	)
	if fs := knownString(state.FinalSnapshotName); fs != "" {
		ref, err = r.api.DeleteDatabaseWithFinalSnapshot(ctx, id, fs)
	} else {
		ref, err = r.api.DeleteDatabase(ctx, id)
	}
	if errors.Is(err, client.ErrNotFound) {
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error deleting database", err, nil)
		return
	}
	if err := r.api.WaitForOperation(ctx, ref.OperationID, r.isGone(id)); err != nil {
		resourcekit.AddWaitError(&resp.Diagnostics, "Error deleting database", "database", id, err)
	}
}

// ImportState adopts an existing database by id. Its password is not imported,
// because the API never returns it.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, "database", idPrefix, req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// refresh reads the database and stores it, keeping what only Terraform knows
// from prev.
func (r *Resource) refresh(ctx context.Context, prev model, id string, st *tfsdk.State, diags *diag.Diagnostics) {
	db, err := r.api.GetDatabase(ctx, id)
	if err != nil {
		resourcekit.AddAPIError(diags, "Error reading database after the change", err, nil)
		return
	}
	next, d := fromAPIResponse(prev, db)
	diags.Append(d...)
	diags.Append(st.Set(ctx, next)...)
}

// configPassword reads the write-only password from the configuration, the only
// place it exists. It is never logged.
func configPassword(ctx context.Context, cfg tfsdk.Config, diags *diag.Diagnostics) (string, bool) {
	var pw types.String
	diags.Append(cfg.GetAttribute(ctx, pathPassword, &pw)...)
	if diags.HasError() {
		return "", false
	}
	if pw.IsNull() || pw.IsUnknown() {
		diags.AddAttributeError(pathPassword, "Missing database password",
			"password_wo must be set to a known value when the database is created or password_wo_version changes. Write-only arguments need Terraform 1.11 or later.")
		return "", false
	}
	return pw.ValueString(), true
}

// createPassword is password_wo for a database, and nothing for a read
// replica, which signs in with its primary's password: the API refuses one.
func createPassword(ctx context.Context, cfg tfsdk.Config, plan model, diags *diag.Diagnostics) (string, bool) {
	if plan.PrimaryDatabaseID.IsNull() || plan.PrimaryDatabaseID.IsUnknown() {
		return configPassword(ctx, cfg, diags)
	}
	var pw types.String
	diags.Append(cfg.GetAttribute(ctx, pathPassword, &pw)...)
	if diags.HasError() {
		return "", false
	}
	if !pw.IsNull() {
		diags.AddAttributeError(pathPassword, "A read replica takes no password",
			"A read replica signs in with its primary's admin login and password. Remove password_wo.")
		return "", false
	}
	return "", true
}

// withTimeout applies the configured timeout, or fallback, to ctx.
func withTimeout(ctx context.Context, get resourcekit.Timeout, fallback time.Duration, diags *diag.Diagnostics) (context.Context, context.CancelFunc, bool) {
	d, timeoutDiags := get(ctx, fallback)
	diags.Append(timeoutDiags...)
	if diags.HasError() {
		return ctx, func() {}, false
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	return ctx, cancel, true
}
