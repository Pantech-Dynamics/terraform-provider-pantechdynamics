package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"
)

// Database engines the API accepts in a create request.
const (
	EnginePostgreSQL = "postgresql"
	EngineMySQL      = "mysql"
	EngineMariaDB    = "mariadb"
)

// Database states. Desired is running, stopped or deleted. Observed adds the
// transitions and failed.
const (
	DatabasePending      = "pending"
	DatabaseProvisioning = "provisioning"
	DatabaseRunning      = "running"
	DatabaseStopping     = "stopping"
	DatabaseStopped      = "stopped"
	DatabaseDeleting     = "deleting"
	DatabaseDeleted      = "deleted"
	DatabaseFailed       = "failed"
)

// DefaultDatabaseAdminUsername is the admin login the API uses when a create
// request names none.
const DefaultDatabaseAdminUsername = "dbadmin"

// DatabaseEngineVersion is one version line of an engine, and the zones it can
// be created in.
type DatabaseEngineVersion struct {
	Version string   `json:"version"`
	EOLDate *string  `json:"eol_date"`
	Zones   []string `json:"zones"`
}

// DatabaseStorageOption is one zone's allowed data disk sizes for a new or
// grown database, and the price per GB. MinGB 0 means the plan's disk_gb is
// the minimum. The price and currency are nil when the zone is not priced.
type DatabaseStorageOption struct {
	ZoneID               string  `json:"zone_id"`
	MinGB                int64   `json:"min_gb"`
	MinIsPlanDisk        bool    `json:"min_is_plan_disk"`
	MaxGB                int64   `json:"max_gb"`
	StepGB               int64   `json:"step_gb"`
	PricePerGBMonthMinor *int64  `json:"price_per_gb_month_minor"`
	Currency             *string `json:"currency"`
}

// EngineValkey is Managed Valkey, an in-memory key-value store.
const EngineValkey = "valkey"

// EvictionPolicies are the eviction policies a Valkey database may use;
// the first, noeviction, is the default.
var EvictionPolicies = []string{"noeviction", "allkeys-lru", "volatile-lru", "allkeys-lfu", "volatile-lfu", "volatile-ttl"}

// DatabaseEngine is an engine offered for new databases.
type DatabaseEngine struct {
	Engine      string                  `json:"engine"`
	DisplayName string                  `json:"display_name"`
	Port        int64                   `json:"port"`
	Versions    []DatabaseEngineVersion `json:"versions"`
	Storage     []DatabaseStorageOption `json:"storage"`
	// DefaultEvictionPolicy and EvictionPolicies are Valkey's; nil and
	// empty for the SQL engines.
	DefaultEvictionPolicy *string  `json:"default_eviction_policy"`
	EvictionPolicies      []string `json:"eviction_policies"`
}

// DatabaseAccessRule allows TCP to the engine's port from one IPv4 CIDR.
type DatabaseAccessRule struct {
	CIDR     string `json:"cidr"`
	Protocol string `json:"protocol"`
	Port     int64  `json:"port"`
}

// DatabaseEffectiveAccessRule is one range the database accepts. Source is
// "access_rule" or "security_group:<id>".
type DatabaseEffectiveAccessRule struct {
	CIDR     string `json:"cidr"`
	Protocol string `json:"protocol"`
	Port     int64  `json:"port"`
	Source   string `json:"source"`
}

// DatabaseIgnoredSecurityGroupRule is a rule of an attached security group that
// does not apply to the database. PortRange is nil for all ports.
type DatabaseIgnoredSecurityGroupRule struct {
	SecurityGroupID string  `json:"security_group_id"`
	Direction       string  `json:"direction"`
	Protocol        string  `json:"protocol"`
	PortRange       *string `json:"port_range"`
	CIDR            string  `json:"cidr"`
	Reason          string  `json:"reason"`
}

// Database is a managed database. It never carries a password.
type Database struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Engine           string `json:"engine"`
	Version          string `json:"version"`
	Port             int64  `json:"port"`
	PlanID           string `json:"plan_id"`
	DataVolumeSizeGB int64  `json:"data_volume_size_gb"`
	// PendingDataVolumeSizeGB is the size a storage resize in flight is growing
	// the data disk to, or nil when none is running.
	PendingDataVolumeSizeGB *int64               `json:"pending_data_volume_size_gb"`
	ZoneID                  string               `json:"zone_id"`
	SubnetID                *string              `json:"subnet_id"`
	Hostname                *string              `json:"hostname"`
	PrivateIP               *string              `json:"private_ip"`
	AdminUsername           string               `json:"admin_username"`
	DesiredState            string               `json:"desired_state"`
	ObservedState           string               `json:"observed_state"`
	Generation              int64                `json:"generation"`
	ObservedGeneration      int64                `json:"observed_generation"`
	AccessRules             []DatabaseAccessRule `json:"access_rules"`

	// SecurityGroupIDs are the groups attached as extra sources of allowed
	// ranges. EffectiveAccessRules is the allow-list as applied: the access
	// rules plus the ranges the groups add. IgnoredSecurityGroupRules are the
	// groups' rules that do not apply to the database, with the reason.
	SecurityGroupIDs                 []string                           `json:"security_group_ids"`
	EffectiveAccessRules             []DatabaseEffectiveAccessRule      `json:"effective_access_rules"`
	IgnoredSecurityGroupRules        []DatabaseIgnoredSecurityGroupRule `json:"ignored_security_group_rules"`
	FailureCode                      *string                            `json:"failure_code"`
	CreatedAt                        *time.Time                         `json:"created_at"`
	UpdatedAt                        *time.Time                         `json:"updated_at"`
	TLSRequired                      bool                               `json:"tls_required"`
	DeletionProtection               bool                               `json:"deletion_protection"`
	Tags                             map[string]string                  `json:"tags"`
	DiskTotalBytes                   *int64                             `json:"disk_total_bytes"`
	DiskUsedBytes                    *int64                             `json:"disk_used_bytes"`
	DiskAvailBytes                   *int64                             `json:"disk_avail_bytes"`
	DiskUsedPercent                  *int64                             `json:"disk_used_percent"`
	PendingPlanID                    *string                            `json:"pending_plan_id"`
	TLSCertificateNotAfter           *time.Time                         `json:"tls_certificate_not_after"`
	MaintenanceWindowDay             int64                              `json:"maintenance_window_day"`
	MaintenanceWindowHourUTC         int64                              `json:"maintenance_window_hour_utc"`
	AutoMinorVersionUpgrade          bool                               `json:"auto_minor_version_upgrade"`
	BackupWindowHourUTC              int64                              `json:"backup_window_hour_utc"`
	BackupRetentionDays              int64                              `json:"backup_retention_days"`
	PITREnabled                      bool                               `json:"pitr_enabled"`
	EarliestRestorableTime           *time.Time                         `json:"earliest_restorable_time"`
	LatestRestorableTime             *time.Time                         `json:"latest_restorable_time"`
	Encrypted                        bool                               `json:"encrypted"`
	KMSKeyID                         *string                            `json:"kms_key_id"`
	InitialDatabaseName              *string                            `json:"initial_database_name"`
	Charset                          *string                            `json:"charset"`
	Collation                        *string                            `json:"collation"`
	Timezone                         *string                            `json:"timezone"`
	PrimaryDatabaseID                *string                            `json:"primary_database_id"`
	ReplicaRole                      string                             `json:"replica_role"`
	ReplicationLagMS                 *int64                             `json:"replication_lag_ms"`
	ReplicationDelaySeconds          int64                              `json:"replication_delay_seconds"`
	HAEnabled                        bool                               `json:"ha_enabled"`
	StandbyZoneID                    *string                            `json:"standby_zone_id"`
	PoolingEnabled                   bool                               `json:"pooling_enabled"`
	PoolMode                         string                             `json:"pool_mode"`
	PoolSize                         int64                              `json:"pool_size"`
	PooledPort                       *int64                             `json:"pooled_port"`
	FallbackPort                     *int64                             `json:"fallback_port"`
	PooledHostname                   *string                            `json:"pooled_hostname"`
	StorageAutoscalingEnabled        bool                               `json:"storage_autoscaling_enabled"`
	MaxStorageGB                     *int64                             `json:"max_storage_gb"`
	CustomPort                       *int64                             `json:"custom_port"`
	PubliclyAccessible               bool                               `json:"publicly_accessible"`
	PublicEndpoint                   *string                            `json:"public_endpoint"`
	PrivateLinkEnabled               bool                               `json:"private_link_enabled"`
	ParameterGroupID                 *string                            `json:"parameter_group_id"`
	ParameterGroupStatus             *string                            `json:"parameter_group_status"`
	ParameterGroupError              *string                            `json:"parameter_group_error"`
	PendingReboot                    bool                               `json:"pending_reboot"`
	PerformanceInsightsEnabled       bool                               `json:"performance_insights_enabled"`
	PerformanceInsightsRetentionDays int64                              `json:"performance_insights_retention_days"`
	AuditLoggingEnabled              bool                               `json:"audit_logging_enabled"`
	IAMAuthEnabled                   bool                               `json:"iam_auth_enabled"`
	BackupReplicationRegion          *string                            `json:"backup_replication_region"`
	AutoPauseMinutes                 int64                              `json:"auto_pause_minutes"`
	// EvictionPolicy is Valkey's eviction policy; nil for the SQL engines.
	EvictionPolicy *string `json:"eviction_policy"`
	// ConnectionURI is Valkey's rediss:// URI without the password; nil for
	// the SQL engines and before the database has a hostname.
	ConnectionURI *string `json:"connection_uri"`
}

// CreateDatabaseRequest orders a database. AccessRules nil means the zone's
// default rule, and an empty, non-nil slice means none. Password is the admin
// password: it is sent once and never stored.
type CreateDatabaseRequest struct {
	Name             string    `json:"name"`
	Engine           string    `json:"engine"`
	Version          string    `json:"version"`
	PlanSlug         string    `json:"plan_slug"`
	ZoneID           string    `json:"zone_id"`
	SubnetID         string    `json:"subnet_id,omitempty"`
	AccessRules      *[]string `json:"access_rules,omitempty"`
	AdminUsername    string    `json:"admin_username,omitempty"`
	Password         string    `json:"password,omitempty"`
	SourceSnapshotID string    `json:"source_snapshot_id,omitempty"`
	// StorageGB is the data disk size; nil means the plan's disk_gb.
	StorageGB                        *int64 `json:"storage_gb,omitempty"`
	MaintenanceWindowDay             *int64 `json:"maintenance_window_day,omitempty"`
	MaintenanceWindowHourUTC         *int64 `json:"maintenance_window_hour_utc,omitempty"`
	AutoMinorVersionUpgrade          *bool  `json:"auto_minor_version_upgrade,omitempty"`
	BackupWindowHourUTC              *int64 `json:"backup_window_hour_utc,omitempty"`
	BackupRetentionDays              *int64 `json:"backup_retention_days,omitempty"`
	PITREnabled                      *bool  `json:"pitr_enabled,omitempty"`
	RestoreFromDatabaseID            string `json:"restore_from_database_id,omitempty"`
	RestoreTargetTime                string `json:"restore_target_time,omitempty"`
	Encrypted                        *bool  `json:"encrypted,omitempty"`
	KMSKeyID                         string `json:"kms_key_id,omitempty"`
	InitialDatabaseName              string `json:"initial_database_name,omitempty"`
	Charset                          string `json:"charset,omitempty"`
	Collation                        string `json:"collation,omitempty"`
	Timezone                         string `json:"timezone,omitempty"`
	PrimaryDatabaseID                string `json:"primary_database_id,omitempty"`
	ReplicationDelaySeconds          *int64 `json:"replication_delay_seconds,omitempty"`
	HAEnabled                        *bool  `json:"ha_enabled,omitempty"`
	PoolingEnabled                   *bool  `json:"pooling_enabled,omitempty"`
	PoolMode                         string `json:"pool_mode,omitempty"`
	PoolSize                         *int64 `json:"pool_size,omitempty"`
	StorageAutoscalingEnabled        *bool  `json:"storage_autoscaling_enabled,omitempty"`
	MaxStorageGB                     *int64 `json:"max_storage_gb,omitempty"`
	CustomPort                       *int64 `json:"custom_port,omitempty"`
	EvictionPolicy                   string `json:"eviction_policy,omitempty"`
	PubliclyAccessible               *bool  `json:"publicly_accessible,omitempty"`
	ParameterGroupID                 string `json:"parameter_group_id,omitempty"`
	PerformanceInsightsEnabled       *bool  `json:"performance_insights_enabled,omitempty"`
	PerformanceInsightsRetentionDays *int64 `json:"performance_insights_retention_days,omitempty"`
	AuditLoggingEnabled              *bool  `json:"audit_logging_enabled,omitempty"`
	IAMAuthEnabled                   *bool  `json:"iam_auth_enabled,omitempty"`
	BackupReplicationRegion          string `json:"backup_replication_region,omitempty"`
	AutoPauseMinutes                 *int64 `json:"auto_pause_minutes,omitempty"`
}

// DatabaseOrderReference is the 202 body of a database create. Password is set
// only when the API generated it, and only in the response that created the
// order: a replay of the same Idempotency-Key returns it null.
type DatabaseOrderReference struct {
	OrderID          string  `json:"order_id"`
	DatabaseID       string  `json:"database_id"`
	Status           string  `json:"status"`
	OperationID      *string `json:"operation_id"`
	FailureCode      *string `json:"failure_code"`
	AmountMinor      int64   `json:"amount_minor"`
	Currency         string  `json:"currency"`
	AdminUsername    string  `json:"admin_username"`
	PasswordReturned bool    `json:"password_returned"`
	Password         *string `json:"password"`
}

// DatabaseOrder is the payment and provisioning state of a database order. Its
// statuses are the instance order's.
type DatabaseOrder struct {
	ID            string     `json:"id"`
	DatabaseID    string     `json:"database_id"`
	Status        string     `json:"status"`
	OperationID   *string    `json:"operation_id"`
	FailureCode   *string    `json:"failure_code"`
	AmountMinor   int64      `json:"amount_minor"`
	Currency      string     `json:"currency"`
	AdminUsername string     `json:"admin_username"`
	CreatedAt     *time.Time `json:"created_at"`
	UpdatedAt     *time.Time `json:"updated_at"`
}

// DatabaseOrderError is returned when a database order ends in a failed state.
type DatabaseOrderError struct {
	Order DatabaseOrder
}

// Error carries the status, the failure code and the order id, so a user can
// quote them to support.
func (e *DatabaseOrderError) Error() string {
	msg := fmt.Sprintf("database order %s ended as %s", e.Order.ID, e.Order.Status)
	if e.Order.FailureCode != nil && *e.Order.FailureCode != "" {
		msg += " (" + *e.Order.FailureCode + ")"
	}
	switch explanation := orderFailureExplanation(e.Order.FailureCode); {
	case explanation != "":
		msg += ": " + explanation
	case e.Order.Status == OrderPaymentFailed:
		msg += ": the payment was not taken, nothing was provisioned"
	default:
		msg += ": any payment taken is returned to your credit"
	}
	return msg
}

type databaseAccessRuleRequest struct {
	CIDR string `json:"cidr"`
}

type replaceDatabaseAccessRulesRequest struct {
	Rules []databaseAccessRuleRequest `json:"rules"`
}

type setDatabaseSecurityGroupsRequest struct {
	SecurityGroupIDs []string `json:"security_group_ids"`
}

type resizeDatabaseStorageRequest struct {
	StorageGB int64 `json:"storage_gb"`
}

type changeDatabasePasswordRequest struct {
	Password string `json:"password"`
}

// ListDatabaseEngines returns the engines and version lines offered for new
// databases.
func (c *Client) ListDatabaseEngines(ctx context.Context) ([]DatabaseEngine, error) {
	engines, err := listAll[DatabaseEngine](ctx, c, "/database-engines")
	if err != nil {
		return nil, fmt.Errorf("listing database engines: %w", err)
	}
	return engines, nil
}

// CreateDatabase orders a database and returns the order to follow. It spends
// money. It is retried on gateway errors because the API replays a create on the
// same Idempotency-Key and returns the same order, so a retry cannot pay twice.
// The replay carries no generated password, which is why callers choose one.
func (c *Client) CreateDatabase(ctx context.Context, req CreateDatabaseRequest) (*DatabaseOrderReference, error) {
	var ref DatabaseOrderReference
	if err := c.do(ctx, http.MethodPost, "/databases", req, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating database: %w", err)
	}
	return &ref, nil
}

// GetDatabase returns one database, or ErrNotFound.
func (c *Client) GetDatabase(ctx context.Context, id string) (*Database, error) {
	var db Database
	if err := c.do(ctx, http.MethodGet, databasePath(id), nil, &db); err != nil {
		return nil, fmt.Errorf("getting database %s: %w", id, err)
	}
	return &db, nil
}

// ListDatabases returns every database, following the cursor.
func (c *Client) ListDatabases(ctx context.Context) ([]Database, error) {
	dbs, err := listAll[Database](ctx, c, "/databases")
	if err != nil {
		return nil, fmt.Errorf("listing databases: %w", err)
	}
	return dbs, nil
}

// DeleteDatabase starts deleting a database. It replays on the same key.
func (c *Client) DeleteDatabase(ctx context.Context, id string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodDelete, databasePath(id), nil, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("deleting database %s: %w", id, err)
	}
	return &ref, nil
}

// StartDatabase starts a stopped database. It replays on the same key.
func (c *Client) StartDatabase(ctx context.Context, id string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPost, databasePath(id)+"/start", nil, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("starting database %s: %w", id, err)
	}
	return &ref, nil
}

// StopDatabase stops a running database. It replays on the same key.
func (c *Client) StopDatabase(ctx context.Context, id string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPost, databasePath(id)+"/stop", nil, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("stopping database %s: %w", id, err)
	}
	return &ref, nil
}

// ReplaceDatabaseAccessRules replaces the whole allow-list with cidrs. An empty
// list removes every rule. It replays on the same key.
func (c *Client) ReplaceDatabaseAccessRules(ctx context.Context, id string, cidrs []string) (*OperationReference, error) {
	req := replaceDatabaseAccessRulesRequest{Rules: make([]databaseAccessRuleRequest, 0, len(cidrs))}
	for _, cidr := range cidrs {
		req.Rules = append(req.Rules, databaseAccessRuleRequest{CIDR: cidr})
	}
	var ref OperationReference
	if err := c.do(ctx, http.MethodPut, databasePath(id)+"/access-rules", req, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("replacing access rules of database %s: %w", id, err)
	}
	return &ref, nil
}

// SetDatabaseSecurityGroups replaces the security groups attached to the
// database; an empty list detaches every group. A group only adds the CIDRs of
// its ingress rules that cover the engine's port. It replays on the same key.
func (c *Client) SetDatabaseSecurityGroups(ctx context.Context, id string, groupIDs []string) (*OperationReference, error) {
	if groupIDs == nil {
		groupIDs = []string{}
	}
	var ref OperationReference
	if err := c.do(ctx, http.MethodPut, databasePath(id)+"/security-groups", setDatabaseSecurityGroupsRequest{SecurityGroupIDs: groupIDs}, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("setting security groups of database %s: %w", id, err)
	}
	return &ref, nil
}

// ChangeDatabasePassword sets the admin password. The database must be running.
// The password is never logged: errors name only the database.
func (c *Client) ChangeDatabasePassword(ctx context.Context, id, password string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPut, databasePath(id)+"/password", changeDatabasePasswordRequest{Password: password}, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("changing the password of database %s: %w", id, err)
	}
	return &ref, nil
}

// ResizeDatabaseStorage grows the data disk to storageGB. The disk only grows,
// the database must be running, and one resize runs at a time. It replays on
// the same key.
func (c *Client) ResizeDatabaseStorage(ctx context.Context, id string, storageGB int64) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPost, databasePath(id)+"/resize-storage", resizeDatabaseStorageRequest{StorageGB: storageGB}, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("resizing the storage of database %s: %w", id, err)
	}
	return &ref, nil
}

// CreateDatabaseSnapshot starts a crash-consistent snapshot of the database's
// data disk. It replays on the same key.
func (c *Client) CreateDatabaseSnapshot(ctx context.Context, databaseID, name string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPost, databasePath(databaseID)+"/snapshots", createSnapshotRequest{Name: name}, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating snapshot %q of database %s: %w", name, databaseID, err)
	}
	return &ref, nil
}

// GetDatabaseSnapshot returns one snapshot of the database, or ErrNotFound. A
// snapshot of anything else is not found here.
func (c *Client) GetDatabaseSnapshot(ctx context.Context, databaseID, snapshotID string) (*Snapshot, error) {
	var snap Snapshot
	if err := c.do(ctx, http.MethodGet, databaseSnapshotPath(databaseID, snapshotID), nil, &snap); err != nil {
		return nil, fmt.Errorf("getting snapshot %s of database %s: %w", snapshotID, databaseID, err)
	}
	return &snap, nil
}

// ListDatabaseSnapshots returns the database's snapshots, following the cursor.
func (c *Client) ListDatabaseSnapshots(ctx context.Context, databaseID string) ([]Snapshot, error) {
	snaps, err := listAll[Snapshot](ctx, c, databasePath(databaseID)+"/snapshots")
	if err != nil {
		return nil, fmt.Errorf("listing snapshots of database %s: %w", databaseID, err)
	}
	return snaps, nil
}

// DeleteDatabaseSnapshot starts deleting one snapshot of the database. It
// replays on the same key.
func (c *Client) DeleteDatabaseSnapshot(ctx context.Context, databaseID, snapshotID string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodDelete, databaseSnapshotPath(databaseID, snapshotID), nil, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("deleting snapshot %s of database %s: %w", snapshotID, databaseID, err)
	}
	return &ref, nil
}

// GetDatabaseOrder returns an order, or ErrNotFound.
func (c *Client) GetDatabaseOrder(ctx context.Context, id string) (*DatabaseOrder, error) {
	var order DatabaseOrder
	if err := c.do(ctx, http.MethodGet, "/database-orders/"+url.PathEscape(id), nil, &order); err != nil {
		return nil, fmt.Errorf("getting database order %s: %w", id, err)
	}
	return &order, nil
}

// WaitForDatabaseOrder polls until the order is provisioned, and returns it so
// the caller can follow its operation. A failed or declined order is returned as
// a *DatabaseOrderError. Callers set the deadline through ctx.
func (c *Client) WaitForDatabaseOrder(ctx context.Context, id string) (*DatabaseOrder, error) {
	var settled *DatabaseOrder
	err := c.pollUntil(ctx, "database order "+id, func(ctx context.Context) (bool, string, error) {
		order, err := c.GetDatabaseOrder(ctx, id)
		if err != nil {
			return false, "", err
		}
		switch order.Status {
		case OrderProvisioned:
			settled = order
			return true, order.Status, nil
		case OrderFailed, OrderPaymentFailed:
			return false, order.Status, &DatabaseOrderError{Order: *order}
		}
		return false, order.Status, nil
	})
	if err != nil {
		return nil, err
	}
	return settled, nil
}

// UpdateDatabaseRequest updates mutable database metadata in place.
type UpdateDatabaseRequest struct {
	Name                             *string            `json:"name,omitempty"`
	DeletionProtection               *bool              `json:"deletion_protection,omitempty"`
	Tags                             *map[string]string `json:"tags,omitempty"`
	MaintenanceWindowDay             *int64             `json:"maintenance_window_day,omitempty"`
	MaintenanceWindowHourUTC         *int64             `json:"maintenance_window_hour_utc,omitempty"`
	AutoMinorVersionUpgrade          *bool              `json:"auto_minor_version_upgrade,omitempty"`
	BackupWindowHourUTC              *int64             `json:"backup_window_hour_utc,omitempty"`
	BackupRetentionDays              *int64             `json:"backup_retention_days,omitempty"`
	PITREnabled                      *bool              `json:"pitr_enabled,omitempty"`
	StorageAutoscalingEnabled        *bool              `json:"storage_autoscaling_enabled,omitempty"`
	MaxStorageGB                     *int64             `json:"max_storage_gb,omitempty"`
	PubliclyAccessible               *bool              `json:"publicly_accessible,omitempty"`
	ParameterGroupID                 *string            `json:"parameter_group_id,omitempty"`
	PerformanceInsightsEnabled       *bool              `json:"performance_insights_enabled,omitempty"`
	PerformanceInsightsRetentionDays *int64             `json:"performance_insights_retention_days,omitempty"`
	AuditLoggingEnabled              *bool              `json:"audit_logging_enabled,omitempty"`
	IAMAuthEnabled                   *bool              `json:"iam_auth_enabled,omitempty"`
	BackupReplicationRegion          *string            `json:"backup_replication_region,omitempty"`
	AutoPauseMinutes                 *int64             `json:"auto_pause_minutes,omitempty"`
	EvictionPolicy                   *string            `json:"eviction_policy,omitempty"`
}

// GetDatabaseCACertificate returns the PEM-encoded managed database root CA.
func (c *Client) GetDatabaseCACertificate(ctx context.Context) (string, error) {
	var resp struct {
		CertificatePEM string `json:"certificate_pem"`
	}
	if err := c.do(ctx, http.MethodGet, "/database-ca-certificate", nil, &resp); err != nil {
		return "", fmt.Errorf("getting database CA certificate: %w", err)
	}
	return resp.CertificatePEM, nil
}

// UpdateDatabase updates a database's display name, deletion protection and/or tags.
func (c *Client) UpdateDatabase(ctx context.Context, id string, req UpdateDatabaseRequest) (*Database, error) {
	var db Database
	if err := c.do(ctx, http.MethodPatch, databasePath(id), req, &db, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating database %s: %w", id, err)
	}
	return &db, nil
}

// ResizeDatabasePlan vertically scales a database to another active compute plan.
// DatabasePoolingRequest turns a database's connection pooler on or off.
// An empty PoolMode or a zero PoolSize leaves the server's default.
type DatabasePoolingRequest struct {
	Enabled  bool   `json:"enabled"`
	PoolMode string `json:"pool_mode,omitempty"`
	PoolSize int64  `json:"pool_size,omitempty"`
}

// ConfigureDatabasePooling sends a pooling change; follow the operation.
func (c *Client) ConfigureDatabasePooling(ctx context.Context, id string, req DatabasePoolingRequest) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPut, databasePath(id)+"/pooling", req, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("configuring connection pooling on database %s: %w", id, err)
	}
	return &ref, nil
}

func (c *Client) ResizeDatabasePlan(ctx context.Context, id, planSlug string) (*OperationReference, error) {
	var ref OperationReference
	if err := c.do(ctx, http.MethodPost, databasePath(id)+"/resize", map[string]string{"plan_slug": planSlug}, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("resizing database %s to plan %q: %w", id, planSlug, err)
	}
	return &ref, nil
}

// DeleteDatabaseWithFinalSnapshot deletes a database, optionally retaining a named final snapshot.
func (c *Client) DeleteDatabaseWithFinalSnapshot(ctx context.Context, id, finalSnapshotName string) (*OperationReference, error) {
	p := databasePath(id)
	if finalSnapshotName != "" {
		p += "?final_snapshot_name=" + url.QueryEscape(finalSnapshotName)
	}
	var ref OperationReference
	if err := c.do(ctx, http.MethodDelete, p, nil, &ref, replaySafe()); err != nil {
		return nil, fmt.Errorf("deleting database %s: %w", id, err)
	}
	return &ref, nil
}

// databasePath escapes the id so a malformed value cannot alter the URL path.
func databasePath(id string) string {
	return "/databases/" + url.PathEscape(id)
}

// databaseSnapshotPath escapes both ids so a malformed value cannot alter the path.
func databaseSnapshotPath(databaseID, snapshotID string) string {
	return databasePath(databaseID) + "/snapshots/" + url.PathEscape(snapshotID)
}
