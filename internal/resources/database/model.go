package database

import (
	"context"
	"slices"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// model maps the resource's attributes to Go. PasswordWO is write-only: it is in
// the configuration only, and always null in plan and state.
type model struct {
	ID                               types.String   `tfsdk:"id"`
	Name                             types.String   `tfsdk:"name"`
	Engine                           types.String   `tfsdk:"engine"`
	Version                          types.String   `tfsdk:"version"`
	PlanSlug                         types.String   `tfsdk:"plan_slug"`
	ZoneID                           types.String   `tfsdk:"zone_id"`
	SubnetID                         types.String   `tfsdk:"subnet_id"`
	AdminUsername                    types.String   `tfsdk:"admin_username"`
	AccessRules                      types.Set      `tfsdk:"access_rules"`
	SecurityGroupIDs                 types.Set      `tfsdk:"security_group_ids"`
	EffectiveRules                   types.List     `tfsdk:"effective_access_rules"`
	IgnoredRules                     types.List     `tfsdk:"ignored_security_group_rules"`
	DesiredState                     types.String   `tfsdk:"desired_state"`
	PasswordWO                       types.String   `tfsdk:"password_wo"`
	PasswordWOVersion                types.Int64    `tfsdk:"password_wo_version"`
	PlanID                           types.String   `tfsdk:"plan_id"`
	Port                             types.Int64    `tfsdk:"port"`
	Hostname                         types.String   `tfsdk:"hostname"`
	PrivateIP                        types.String   `tfsdk:"private_ip"`
	StorageGB                        types.Int64    `tfsdk:"storage_gb"`
	DataVolumeSizeGB                 types.Int64    `tfsdk:"data_volume_size_gb"`
	SourceSnapshotID                 types.String   `tfsdk:"source_snapshot_id"`
	FinalSnapshotName                types.String   `tfsdk:"final_snapshot_name"`
	TLSRequired                      types.Bool     `tfsdk:"tls_required"`
	DeletionProtection               types.Bool     `tfsdk:"deletion_protection"`
	Tags                             types.Map      `tfsdk:"tags"`
	MaintenanceWindowDay             types.Int64    `tfsdk:"maintenance_window_day"`
	MaintenanceWindowHourUTC         types.Int64    `tfsdk:"maintenance_window_hour_utc"`
	AutoMinorVersionUpgrade          types.Bool     `tfsdk:"auto_minor_version_upgrade"`
	BackupWindowHourUTC              types.Int64    `tfsdk:"backup_window_hour_utc"`
	BackupRetentionDays              types.Int64    `tfsdk:"backup_retention_days"`
	PITREnabled                      types.Bool     `tfsdk:"pitr_enabled"`
	RestoreFromDatabaseID            types.String   `tfsdk:"restore_from_database_id"`
	RestoreTargetTime                types.String   `tfsdk:"restore_target_time"`
	EarliestRestorableTime           types.String   `tfsdk:"earliest_restorable_time"`
	LatestRestorableTime             types.String   `tfsdk:"latest_restorable_time"`
	Encrypted                        types.Bool     `tfsdk:"encrypted"`
	KMSKeyID                         types.String   `tfsdk:"kms_key_id"`
	InitialDatabaseName              types.String   `tfsdk:"initial_database_name"`
	Charset                          types.String   `tfsdk:"charset"`
	Collation                        types.String   `tfsdk:"collation"`
	Timezone                         types.String   `tfsdk:"timezone"`
	PrimaryDatabaseID                types.String   `tfsdk:"primary_database_id"`
	ReplicaRole                      types.String   `tfsdk:"replica_role"`
	ReplicationDelaySeconds          types.Int64    `tfsdk:"replication_delay_seconds"`
	HAEnabled                        types.Bool     `tfsdk:"ha_enabled"`
	StandbyZoneID                    types.String   `tfsdk:"standby_zone_id"`
	PoolingEnabled                   types.Bool     `tfsdk:"pooling_enabled"`
	PoolMode                         types.String   `tfsdk:"pool_mode"`
	PoolSize                         types.Int64    `tfsdk:"pool_size"`
	PooledPort                       types.Int64    `tfsdk:"pooled_port"`
	FallbackPort                     types.Int64    `tfsdk:"fallback_port"`
	PooledHostname                   types.String   `tfsdk:"pooled_hostname"`
	StorageAutoscalingEnabled        types.Bool     `tfsdk:"storage_autoscaling_enabled"`
	MaxStorageGB                     types.Int64    `tfsdk:"max_storage_gb"`
	CustomPort                       types.Int64    `tfsdk:"custom_port"`
	PubliclyAccessible               types.Bool     `tfsdk:"publicly_accessible"`
	PublicEndpoint                   types.String   `tfsdk:"public_endpoint"`
	PrivateLinkEnabled               types.Bool     `tfsdk:"private_link_enabled"`
	ParameterGroupID                 types.String   `tfsdk:"parameter_group_id"`
	ParameterGroupStatus             types.String   `tfsdk:"parameter_group_status"`
	ParameterGroupError              types.String   `tfsdk:"parameter_group_error"`
	PendingReboot                    types.Bool     `tfsdk:"pending_reboot"`
	PerformanceInsightsEnabled       types.Bool     `tfsdk:"performance_insights_enabled"`
	PerformanceInsightsRetentionDays types.Int64    `tfsdk:"performance_insights_retention_days"`
	AuditLoggingEnabled              types.Bool     `tfsdk:"audit_logging_enabled"`
	IAMAuthEnabled                   types.Bool     `tfsdk:"iam_auth_enabled"`
	BackupReplicationRegion          types.String   `tfsdk:"backup_replication_region"`
	AutoPauseMinutes                 types.Int64    `tfsdk:"auto_pause_minutes"`
	EvictionPolicy                   types.String   `tfsdk:"eviction_policy"`
	ConnectionURI                    types.String   `tfsdk:"connection_uri"`
	ObservedState                    types.String   `tfsdk:"observed_state"`
	FailureCode                      types.String   `tfsdk:"failure_code"`
	CreatedAt                        types.String   `tfsdk:"created_at"`
	UpdatedAt                        types.String   `tfsdk:"updated_at"`
	Timeouts                         timeouts.Value `tfsdk:"timeouts"`
}

// effectiveRuleType and ignoredRuleType are the object types of the two
// computed lists that explain the allow-list.
var (
	effectiveRuleType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"cidr": types.StringType, "protocol": types.StringType, "port": types.Int64Type, "source": types.StringType,
	}}
	ignoredRuleType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"security_group_id": types.StringType, "direction": types.StringType, "protocol": types.StringType,
		"port_range": types.StringType, "cidr": types.StringType, "reason": types.StringType,
	}}
)

type effectiveRuleModel struct {
	CIDR     types.String `tfsdk:"cidr"`
	Protocol types.String `tfsdk:"protocol"`
	Port     types.Int64  `tfsdk:"port"`
	Source   types.String `tfsdk:"source"`
}

type ignoredRuleModel struct {
	SecurityGroupID types.String `tfsdk:"security_group_id"`
	Direction       types.String `tfsdk:"direction"`
	Protocol        types.String `tfsdk:"protocol"`
	PortRange       types.String `tfsdk:"port_range"`
	CIDR            types.String `tfsdk:"cidr"`
	Reason          types.String `tfsdk:"reason"`
}

// toCreateRequest builds the create body. password comes from the configuration,
// because a write-only value is never in the plan. An unset access_rules is
// omitted so the zone's default applies; an empty set is sent as [].
func toCreateRequest(ctx context.Context, plan model, password string) (client.CreateDatabaseRequest, diag.Diagnostics) {
	req := client.CreateDatabaseRequest{
		Name:                             plan.Name.ValueString(),
		Engine:                           plan.Engine.ValueString(),
		Version:                          plan.Version.ValueString(),
		PlanSlug:                         plan.PlanSlug.ValueString(),
		ZoneID:                           plan.ZoneID.ValueString(),
		SubnetID:                         knownString(plan.SubnetID),
		AdminUsername:                    knownString(plan.AdminUsername),
		Password:                         password,
		SourceSnapshotID:                 knownString(plan.SourceSnapshotID),
		StorageGB:                        resourcekit.IntPtr(plan.StorageGB),
		MaintenanceWindowDay:             resourcekit.IntPtr(plan.MaintenanceWindowDay),
		MaintenanceWindowHourUTC:         resourcekit.IntPtr(plan.MaintenanceWindowHourUTC),
		AutoMinorVersionUpgrade:          boolPtr(plan.AutoMinorVersionUpgrade),
		BackupWindowHourUTC:              resourcekit.IntPtr(plan.BackupWindowHourUTC),
		BackupRetentionDays:              resourcekit.IntPtr(plan.BackupRetentionDays),
		PITREnabled:                      boolPtr(plan.PITREnabled),
		RestoreFromDatabaseID:            knownString(plan.RestoreFromDatabaseID),
		RestoreTargetTime:                knownString(plan.RestoreTargetTime),
		Encrypted:                        boolPtr(plan.Encrypted),
		KMSKeyID:                         knownString(plan.KMSKeyID),
		InitialDatabaseName:              knownString(plan.InitialDatabaseName),
		Charset:                          knownString(plan.Charset),
		Collation:                        knownString(plan.Collation),
		Timezone:                         knownString(plan.Timezone),
		PrimaryDatabaseID:                knownString(plan.PrimaryDatabaseID),
		ReplicationDelaySeconds:          resourcekit.IntPtr(plan.ReplicationDelaySeconds),
		HAEnabled:                        boolPtr(plan.HAEnabled),
		StorageAutoscalingEnabled:        boolPtr(plan.StorageAutoscalingEnabled),
		MaxStorageGB:                     resourcekit.IntPtr(plan.MaxStorageGB),
		CustomPort:                       resourcekit.IntPtr(plan.CustomPort),
		PubliclyAccessible:               boolPtr(plan.PubliclyAccessible),
		ParameterGroupID:                 knownString(plan.ParameterGroupID),
		PerformanceInsightsEnabled:       boolPtr(plan.PerformanceInsightsEnabled),
		PerformanceInsightsRetentionDays: resourcekit.IntPtr(plan.PerformanceInsightsRetentionDays),
		AuditLoggingEnabled:              boolPtr(plan.AuditLoggingEnabled),
		IAMAuthEnabled:                   boolPtr(plan.IAMAuthEnabled),
		BackupReplicationRegion:          knownString(plan.BackupReplicationRegion),
		AutoPauseMinutes:                 resourcekit.IntPtr(plan.AutoPauseMinutes),
		EvictionPolicy:                   knownString(plan.EvictionPolicy),
	}
	if plan.AccessRules.IsNull() || plan.AccessRules.IsUnknown() {
		return req, nil
	}
	cidrs, diags := cidrsOf(ctx, plan.AccessRules)
	req.AccessRules = &cidrs
	return req, diags
}

// cidrsOf reads a set of CIDR strings, sorted so requests are deterministic.
func cidrsOf(ctx context.Context, set types.Set) ([]string, diag.Diagnostics) {
	cidrs := []string{}
	if set.IsNull() || set.IsUnknown() {
		return cidrs, nil
	}
	diags := set.ElementsAs(ctx, &cidrs, false)
	slices.Sort(cidrs)
	return cidrs, diags
}

// fromAPIResponse builds the state from the API object. prev supplies what the
// API does not return: plan_slug (it reports plan_id), the password version and
// the timeouts block. desired_state follows the API when it is running or
// stopped, so a database stopped outside Terraform shows as drift.
func fromAPIResponse(prev model, db *client.Database) (model, diag.Diagnostics) {
	cidrs := make([]string, 0, len(db.AccessRules))
	for _, r := range db.AccessRules {
		cidrs = append(cidrs, r.CIDR)
	}
	ctx := context.Background()
	var diags diag.Diagnostics
	rules, d := types.SetValueFrom(ctx, types.StringType, cidrs)
	diags.Append(d...)
	groups, d := types.SetValueFrom(ctx, types.StringType, nonNil(db.SecurityGroupIDs))
	diags.Append(d...)
	effective, d := types.ListValueFrom(ctx, effectiveRuleType, effectiveRules(db.EffectiveAccessRules))
	diags.Append(d...)
	ignored, d := types.ListValueFrom(ctx, ignoredRuleType, ignoredRules(db.IgnoredSecurityGroupRules))
	diags.Append(d...)

	desired := prev.DesiredState
	if db.DesiredState == client.DatabaseRunning || db.DesiredState == client.DatabaseStopped {
		desired = types.StringValue(db.DesiredState)
	}
	return model{
		ID:                               types.StringValue(db.ID),
		Name:                             types.StringValue(db.Name),
		Engine:                           types.StringValue(db.Engine),
		Version:                          types.StringValue(db.Version),
		PlanSlug:                         nullIfUnknown(prev.PlanSlug),
		ZoneID:                           types.StringValue(db.ZoneID),
		SubnetID:                         resourcekit.OptionalString(db.SubnetID),
		AdminUsername:                    types.StringValue(db.AdminUsername),
		AccessRules:                      rules,
		SecurityGroupIDs:                 groups,
		EffectiveRules:                   effective,
		IgnoredRules:                     ignored,
		DesiredState:                     desired,
		PasswordWO:                       types.StringNull(),
		PasswordWOVersion:                prev.PasswordWOVersion,
		PlanID:                           types.StringValue(db.PlanID),
		Port:                             types.Int64Value(db.Port),
		Hostname:                         resourcekit.OptionalString(db.Hostname),
		PrivateIP:                        resourcekit.OptionalString(db.PrivateIP),
		StorageGB:                        types.Int64Value(storageOf(db)),
		DataVolumeSizeGB:                 types.Int64Value(db.DataVolumeSizeGB),
		SourceSnapshotID:                 prev.SourceSnapshotID,
		FinalSnapshotName:                prev.FinalSnapshotName,
		TLSRequired:                      types.BoolValue(db.TLSRequired),
		DeletionProtection:               types.BoolValue(db.DeletionProtection),
		Tags:                             tagsFromAPI(ctx, db.Tags, &diags),
		MaintenanceWindowDay:             types.Int64Value(db.MaintenanceWindowDay),
		MaintenanceWindowHourUTC:         types.Int64Value(db.MaintenanceWindowHourUTC),
		AutoMinorVersionUpgrade:          types.BoolValue(db.AutoMinorVersionUpgrade),
		BackupWindowHourUTC:              types.Int64Value(db.BackupWindowHourUTC),
		BackupRetentionDays:              types.Int64Value(db.BackupRetentionDays),
		PITREnabled:                      types.BoolValue(db.PITREnabled),
		RestoreFromDatabaseID:            prev.RestoreFromDatabaseID,
		RestoreTargetTime:                prev.RestoreTargetTime,
		EarliestRestorableTime:           restorableTime(db.EarliestRestorableTime),
		LatestRestorableTime:             restorableTime(db.LatestRestorableTime),
		Encrypted:                        types.BoolValue(db.Encrypted),
		KMSKeyID:                         resourcekit.OptionalString(db.KMSKeyID),
		InitialDatabaseName:              chosen(prev.InitialDatabaseName, db.InitialDatabaseName),
		Charset:                          chosen(prev.Charset, db.Charset),
		Collation:                        chosen(prev.Collation, db.Collation),
		Timezone:                         chosen(prev.Timezone, db.Timezone),
		PrimaryDatabaseID:                resourcekit.OptionalString(db.PrimaryDatabaseID),
		ReplicaRole:                      types.StringValue(db.ReplicaRole),
		ReplicationDelaySeconds:          types.Int64Value(db.ReplicationDelaySeconds),
		HAEnabled:                        types.BoolValue(db.HAEnabled),
		StandbyZoneID:                    resourcekit.OptionalString(db.StandbyZoneID),
		PoolingEnabled:                   types.BoolValue(db.PoolingEnabled),
		PoolMode:                         types.StringValue(db.PoolMode),
		PoolSize:                         types.Int64Value(db.PoolSize),
		PooledPort:                       optionalInt64(db.PooledPort),
		FallbackPort:                     optionalInt64(db.FallbackPort),
		PooledHostname:                   resourcekit.OptionalString(db.PooledHostname),
		StorageAutoscalingEnabled:        types.BoolValue(db.StorageAutoscalingEnabled),
		MaxStorageGB:                     optionalInt64(db.MaxStorageGB),
		CustomPort:                       chosenInt(prev.CustomPort, db.CustomPort),
		PubliclyAccessible:               types.BoolValue(db.PubliclyAccessible),
		PublicEndpoint:                   resourcekit.OptionalString(db.PublicEndpoint),
		PrivateLinkEnabled:               types.BoolValue(db.PrivateLinkEnabled),
		ParameterGroupID:                 resourcekit.OptionalString(db.ParameterGroupID),
		ParameterGroupStatus:             resourcekit.OptionalString(db.ParameterGroupStatus),
		ParameterGroupError:              resourcekit.OptionalString(db.ParameterGroupError),
		PendingReboot:                    types.BoolValue(db.PendingReboot),
		PerformanceInsightsEnabled:       types.BoolValue(db.PerformanceInsightsEnabled),
		PerformanceInsightsRetentionDays: types.Int64Value(db.PerformanceInsightsRetentionDays),
		AuditLoggingEnabled:              types.BoolValue(db.AuditLoggingEnabled),
		IAMAuthEnabled:                   types.BoolValue(db.IAMAuthEnabled),
		BackupReplicationRegion:          resourcekit.OptionalString(db.BackupReplicationRegion),
		AutoPauseMinutes:                 types.Int64Value(db.AutoPauseMinutes),
		EvictionPolicy:                   types.StringPointerValue(db.EvictionPolicy),
		ConnectionURI:                    types.StringPointerValue(db.ConnectionURI),
		ObservedState:                    types.StringValue(db.ObservedState),
		FailureCode:                      resourcekit.OptionalString(db.FailureCode),
		CreatedAt:                        resourcekit.Timestamp(db.CreatedAt),
		UpdatedAt:                        resourcekit.Timestamp(db.UpdatedAt),
		Timeouts:                         prev.Timeouts,
	}, diags
}

// pendingModel is the state saved the moment the order is accepted. It holds the
// id, so a timeout cannot orphan a paid order, and no unknown values, which
// state may not contain.
func pendingModel(plan model, id, adminUsername string) model {
	m := plan
	m.ID = types.StringValue(id)
	m.PasswordWO = types.StringNull()
	if adminUsername != "" {
		m.AdminUsername = types.StringValue(adminUsername)
	}
	m.AdminUsername = nullIfUnknown(m.AdminUsername)
	if m.AccessRules.IsUnknown() {
		m.AccessRules = types.SetNull(types.StringType)
	}
	if m.SecurityGroupIDs.IsUnknown() {
		m.SecurityGroupIDs = types.SetNull(types.StringType)
	}
	m.EffectiveRules = types.ListNull(effectiveRuleType)
	m.IgnoredRules = types.ListNull(ignoredRuleType)
	m.PlanID = types.StringNull()
	m.Port = types.Int64Null()
	m.Hostname = types.StringNull()
	m.PrivateIP = types.StringNull()
	if m.StorageGB.IsUnknown() {
		m.StorageGB = types.Int64Null()
	}
	m.DataVolumeSizeGB = types.Int64Null()
	m.TLSRequired = types.BoolNull()
	if m.DeletionProtection.IsUnknown() {
		m.DeletionProtection = types.BoolValue(false)
	}
	if m.Tags.IsUnknown() {
		m.Tags = types.MapNull(types.StringType)
	}
	if m.MaintenanceWindowDay.IsUnknown() {
		m.MaintenanceWindowDay = types.Int64Value(0)
	}
	if m.MaintenanceWindowHourUTC.IsUnknown() {
		m.MaintenanceWindowHourUTC = types.Int64Value(3)
	}
	if m.AutoMinorVersionUpgrade.IsUnknown() {
		m.AutoMinorVersionUpgrade = types.BoolValue(true)
	}
	if m.BackupWindowHourUTC.IsUnknown() {
		m.BackupWindowHourUTC = types.Int64Value(2)
	}
	if m.BackupRetentionDays.IsUnknown() {
		m.BackupRetentionDays = types.Int64Value(7)
	}
	if m.PITREnabled.IsUnknown() {
		m.PITREnabled = types.BoolValue(false)
	}
	if m.Encrypted.IsUnknown() {
		m.Encrypted = types.BoolValue(false)
	}
	m.KMSKeyID = nullIfUnknown(m.KMSKeyID)
	m.InitialDatabaseName = nullIfUnknown(m.InitialDatabaseName)
	m.Charset = nullIfUnknown(m.Charset)
	m.Collation = nullIfUnknown(m.Collation)
	m.Timezone = nullIfUnknown(m.Timezone)
	m.PrimaryDatabaseID = nullIfUnknown(m.PrimaryDatabaseID)
	m.ReplicaRole = types.StringValue("standalone")
	if m.ReplicationDelaySeconds.IsUnknown() {
		m.ReplicationDelaySeconds = types.Int64Value(0)
	}
	if m.HAEnabled.IsUnknown() {
		m.HAEnabled = types.BoolValue(false)
	}
	m.StandbyZoneID = types.StringNull()
	if m.PoolingEnabled.IsUnknown() {
		m.PoolingEnabled = types.BoolValue(false)
	}
	m.PoolMode = nullIfUnknown(m.PoolMode)
	if m.PoolSize.IsUnknown() {
		m.PoolSize = types.Int64Value(25)
	}
	m.PooledPort = types.Int64Null()
	m.FallbackPort = types.Int64Null()
	m.PooledHostname = types.StringNull()
	if m.StorageAutoscalingEnabled.IsUnknown() {
		m.StorageAutoscalingEnabled = types.BoolValue(false)
	}
	if m.MaxStorageGB.IsUnknown() {
		m.MaxStorageGB = types.Int64Null()
	}
	if m.CustomPort.IsUnknown() {
		m.CustomPort = types.Int64Null()
	}
	if m.PubliclyAccessible.IsUnknown() {
		m.PubliclyAccessible = types.BoolValue(false)
	}
	m.PublicEndpoint = types.StringNull()
	if m.PrivateLinkEnabled.IsUnknown() {
		m.PrivateLinkEnabled = types.BoolValue(false)
	}
	m.ParameterGroupID = nullIfUnknown(m.ParameterGroupID)
	m.ParameterGroupStatus = nullIfUnknown(m.ParameterGroupStatus)
	m.ParameterGroupError = nullIfUnknown(m.ParameterGroupError)
	m.PendingReboot = types.BoolValue(false)
	if m.PerformanceInsightsEnabled.IsUnknown() {
		m.PerformanceInsightsEnabled = types.BoolValue(false)
	}
	if m.PerformanceInsightsRetentionDays.IsUnknown() {
		m.PerformanceInsightsRetentionDays = types.Int64Value(7)
	}
	if m.AuditLoggingEnabled.IsUnknown() {
		m.AuditLoggingEnabled = types.BoolValue(false)
	}
	if m.IAMAuthEnabled.IsUnknown() {
		m.IAMAuthEnabled = types.BoolValue(false)
	}
	m.BackupReplicationRegion = nullIfUnknown(m.BackupReplicationRegion)
	if m.AutoPauseMinutes.IsUnknown() {
		m.AutoPauseMinutes = types.Int64Value(0)
	}
	m.EvictionPolicy = nullIfUnknown(m.EvictionPolicy)
	m.ConnectionURI = types.StringNull()
	m.ObservedState = types.StringNull()
	m.FailureCode = types.StringNull()
	m.CreatedAt = types.StringNull()
	m.UpdatedAt = types.StringNull()
	return m
}

// storageOf is the size the data disk is, or is being grown to. Reporting the
// target of a resize in flight keeps an interrupted apply from sending it again.
func storageOf(db *client.Database) int64 {
	if db.PendingDataVolumeSizeGB != nil && *db.PendingDataVolumeSizeGB > db.DataVolumeSizeGB {
		return *db.PendingDataVolumeSizeGB
	}
	return db.DataVolumeSizeGB
}

func boolPtr(v types.Bool) *bool {
	if v.IsNull() || v.IsUnknown() {
		return nil
	}
	b := v.ValueBool()
	return &b
}

func optionalInt64(v *int64) types.Int64 {
	if v == nil {
		return types.Int64Null()
	}
	return types.Int64Value(*v)
}

func effectiveRules(in []client.DatabaseEffectiveAccessRule) []effectiveRuleModel {
	out := make([]effectiveRuleModel, 0, len(in))
	for _, r := range in {
		out = append(out, effectiveRuleModel{
			CIDR: types.StringValue(r.CIDR), Protocol: types.StringValue(r.Protocol),
			Port: types.Int64Value(r.Port), Source: types.StringValue(r.Source),
		})
	}
	return out
}

func ignoredRules(in []client.DatabaseIgnoredSecurityGroupRule) []ignoredRuleModel {
	out := make([]ignoredRuleModel, 0, len(in))
	for _, r := range in {
		out = append(out, ignoredRuleModel{
			SecurityGroupID: types.StringValue(r.SecurityGroupID), Direction: types.StringValue(r.Direction),
			Protocol: types.StringValue(r.Protocol), PortRange: types.StringPointerValue(r.PortRange),
			CIDR: types.StringValue(r.CIDR), Reason: types.StringValue(r.Reason),
		})
	}
	return out
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// knownSet reads a set of strings, sorted, or nil when it is null or unknown.
func knownSet(set types.Set) []string {
	if set.IsNull() || set.IsUnknown() {
		return nil
	}
	out, _ := cidrsOf(context.Background(), set)
	return out
}

func knownString(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return v.ValueString()
}

func nullIfUnknown(v types.String) types.String {
	if v.IsUnknown() {
		return types.StringNull()
	}
	return v
}

func tagsFromAPI(ctx context.Context, in map[string]string, diags *diag.Diagnostics) types.Map {
	if in == nil {
		in = map[string]string{}
	}
	m, d := types.MapValueFrom(ctx, types.StringType, in)
	diags.Append(d...)
	return m
}

func knownTags(ctx context.Context, m types.Map) (map[string]string, diag.Diagnostics) {
	out := map[string]string{}
	if m.IsNull() || m.IsUnknown() {
		return out, nil
	}
	diags := m.ElementsAs(ctx, &out, false)
	return out, diags
}

// restorableTime is a restore window bound as RFC 3339, or null when the
// window is not open.
func restorableTime(t *time.Time) types.String {
	if t == nil || t.IsZero() {
		return types.StringNull()
	}
	return types.StringValue(t.UTC().Format(time.RFC3339))
}

// chosen is a setting fixed at create. The API reports an engine's default as
// null and may spell a name its own way (utf8 is utf8mb3), so what the
// configuration said is kept: anything else would be an inconsistent result.
func chosen(prev types.String, reported *string) types.String {
	if prev.ValueString() != "" {
		return prev
	}
	return resourcekit.OptionalString(reported)
}

func chosenInt(prev types.Int64, reported *int64) types.Int64 {
	if !prev.IsNull() && !prev.IsUnknown() {
		return prev
	}
	return optionalInt64(reported)
}
