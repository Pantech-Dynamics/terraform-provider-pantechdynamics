package instance

import (
	"context"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

// model maps the resource's attributes to Go. The tfsdk tags tie each field to
// an attribute name in the schema.
type model struct {
	ID              types.String   `tfsdk:"id"`
	Name            types.String   `tfsdk:"name"`
	PlanSlug        types.String   `tfsdk:"plan_slug"`
	ImageSlug       types.String   `tfsdk:"image_slug"`
	ImageID         types.String   `tfsdk:"image_id"`
	CustomImageID   types.String   `tfsdk:"custom_image_id"`
	UserData        types.String   `tfsdk:"user_data"`
	UserDataPresent types.Bool     `tfsdk:"user_data_present"`
	AppSlug         types.String   `tfsdk:"app_slug"`
	AppSettings     types.Object   `tfsdk:"app_settings"`
	App             types.Object   `tfsdk:"app"`
	Encrypted       types.Bool     `tfsdk:"encrypted"`
	DeletionProtect types.Bool     `tfsdk:"deletion_protection"`
	SSHKeyID        types.String   `tfsdk:"ssh_key_id"`
	Region          types.String   `tfsdk:"region"`
	SecurityGroupID types.String   `tfsdk:"security_group_id"`
	SubnetID        types.String   `tfsdk:"subnet_id"`
	NetworkID       types.String   `tfsdk:"network_id"`
	Tags            types.Map      `tfsdk:"tags"`
	DesiredState    types.String   `tfsdk:"desired_state"`
	ObservedState   types.String   `tfsdk:"observed_state"`
	Zone            types.String   `tfsdk:"zone"`
	PublicIPv4      types.String   `tfsdk:"public_ipv4"`
	PrivateIPv4     types.String   `tfsdk:"private_ipv4"`
	PrivateNetwork  types.Bool     `tfsdk:"private_network"`
	PrivateNetIP    types.String   `tfsdk:"private_network_ip"`
	DynamicIP       types.Object   `tfsdk:"dynamic_ip"`
	CreatedAt       types.String   `tfsdk:"created_at"`
	UpdatedAt       types.String   `tfsdk:"updated_at"`
	Timeouts        timeouts.Value `tfsdk:"timeouts"`
}

// dynamicIPModel maps the creation-time dynamic_ip nested object.
type dynamicIPModel struct {
	Schedule    types.String `tfsdk:"schedule"`
	Connections types.String `tfsdk:"connections"`
}

var dynamicIPAttrTypes = map[string]attr.Type{
	"schedule":    types.StringType,
	"connections": types.StringType,
}

// toCreateRequest turns the plan into an API request. Unset optional values are
// omitted so the backend applies its defaults.
func toCreateRequest(ctx context.Context, m model) (client.CreateInstanceRequest, diag.Diagnostics) {
	req := client.CreateInstanceRequest{
		Name:            m.Name.ValueString(),
		PlanSlug:        m.PlanSlug.ValueString(),
		ImageSlug:       knownString(m.ImageSlug),
		ImageID:         knownString(m.ImageID),
		UserData:        knownString(m.UserData),
		AppSlug:         knownString(m.AppSlug),
		SSHKeyID:        knownString(m.SSHKeyID),
		Region:          knownString(m.Region),
		SecurityGroupID: knownString(m.SecurityGroupID),
		SubnetID:        knownString(m.SubnetID),
		NetworkID:       knownString(m.NetworkID),
	}
	if !m.Encrypted.IsNull() && !m.Encrypted.IsUnknown() {
		encrypted := m.Encrypted.ValueBool()
		req.Encrypted = &encrypted
	}

	settings, diags := toAppSettings(ctx, m.AppSettings)
	req.AppSettings = settings
	if !m.Tags.IsNull() && !m.Tags.IsUnknown() {
		diags.Append(m.Tags.ElementsAs(ctx, &req.Tags, false)...)
	}
	if !m.DynamicIP.IsNull() && !m.DynamicIP.IsUnknown() {
		var dip dynamicIPModel
		diags.Append(m.DynamicIP.As(ctx, &dip, basetypes.ObjectAsOptions{})...)
		if !diags.HasError() {
			req.AddressRotation = &client.CreateInstanceDynamicIP{
				Schedule:    dip.Schedule.ValueString(),
				Connections: knownString(dip.Connections),
			}
		}
	}
	return req, diags
}

// knownString returns the value, or "" when it is null or unknown.
func knownString(v types.String) string {
	if v.IsNull() || v.IsUnknown() {
		return ""
	}
	return v.ValueString()
}

// fromAPIResponse builds the state from the API object. prev supplies what the
// API never returns: the timeouts block, ssh_key_id, dynamic_ip, user_data,
// app_slug, app_settings and the app (read by its own call), because
// GET /instances/{id} does not report them.
func fromAPIResponse(ctx context.Context, prev model, inst *client.Instance) (model, diag.Diagnostics) {
	tags := inst.Tags
	if tags == nil {
		tags = map[string]string{}
	}
	tagValue, diags := types.MapValueFrom(ctx, types.StringType, tags)

	sshKey := prev.SSHKeyID
	if sshKey.IsUnknown() {
		sshKey = types.StringNull()
	}

	dynamicIP := prev.DynamicIP
	if dynamicIP.IsNull() || dynamicIP.IsUnknown() {
		dynamicIP = types.ObjectNull(dynamicIPAttrTypes)
	}

	return model{
		ID:              types.StringValue(inst.ID),
		Name:            types.StringValue(inst.Name),
		PlanSlug:        types.StringValue(inst.PlanSlug),
		ImageSlug:       types.StringValue(inst.ImageSlug),
		ImageID:         stateImageID(prev.ImageID, inst),
		CustomImageID:   types.StringPointerValue(inst.CustomImageID),
		UserData:        nullIfUnknown(prev.UserData),
		UserDataPresent: types.BoolValue(inst.UserDataPresent),
		AppSlug:         nullIfUnknown(prev.AppSlug),
		AppSettings:     nullObjectIfUnknown(prev.AppSettings, appSettingsAttrTypes),
		App:             nullObjectIfUnknown(prev.App, appAttrTypes),
		Encrypted:       types.BoolValue(inst.Encrypted),
		DeletionProtect: types.BoolValue(inst.DeletionProtection),
		SSHKeyID:        sshKey,
		Region:          types.StringValue(inst.Region),
		SecurityGroupID: types.StringValue(inst.SecurityGroupID),
		SubnetID:        types.StringPointerValue(inst.SubnetID),
		NetworkID:       types.StringPointerValue(inst.NetworkID),
		Tags:            tagValue,
		DesiredState:    types.StringValue(inst.DesiredState),
		ObservedState:   types.StringValue(inst.ObservedState),
		Zone:            types.StringValue(inst.Zone),
		PublicIPv4:      types.StringPointerValue(inst.PublicIPv4),
		PrivateIPv4:     types.StringPointerValue(inst.PrivateIPv4),
		PrivateNetwork:  types.BoolValue(onPrivateNetwork(inst.PrivateNetworkState)),
		PrivateNetIP:    types.StringPointerValue(inst.PrivateNetworkIP),
		DynamicIP:       dynamicIP,
		CreatedAt:       timestampValue(inst.CreatedAt),
		UpdatedAt:       timestampValue(inst.UpdatedAt),
		Timeouts:        prev.Timeouts,
	}, diags
}

// pendingModel is the state saved the moment an order is accepted, before any
// wait. It carries the id, so a timeout or a cancel cannot orphan a paid order,
// and it holds no unknown values, which state may not contain.
func pendingModel(plan model, id string) model {
	tags := plan.Tags
	if tags.IsUnknown() {
		tags = types.MapNull(types.StringType)
	}
	dynamicIP := plan.DynamicIP
	if dynamicIP.IsNull() || dynamicIP.IsUnknown() {
		dynamicIP = types.ObjectNull(dynamicIPAttrTypes)
	}
	return model{
		ID:              types.StringValue(id),
		Name:            plan.Name,
		PlanSlug:        plan.PlanSlug,
		ImageSlug:       nullIfUnknown(plan.ImageSlug),
		ImageID:         nullIfUnknown(plan.ImageID),
		CustomImageID:   types.StringNull(),
		UserData:        nullIfUnknown(plan.UserData),
		UserDataPresent: types.BoolNull(),
		AppSlug:         nullIfUnknown(plan.AppSlug),
		AppSettings:     nullObjectIfUnknown(plan.AppSettings, appSettingsAttrTypes),
		App:             types.ObjectNull(appAttrTypes),
		Encrypted:       nullIfUnknownBool(plan.Encrypted),
		DeletionProtect: types.BoolNull(),
		SSHKeyID:        nullIfUnknown(plan.SSHKeyID),
		Region:          nullIfUnknown(plan.Region),
		SecurityGroupID: nullIfUnknown(plan.SecurityGroupID),
		SubnetID:        nullIfUnknown(plan.SubnetID),
		NetworkID:       nullIfUnknown(plan.NetworkID),
		Tags:            tags,
		DesiredState:    nullIfUnknown(plan.DesiredState),
		ObservedState:   types.StringNull(),
		Zone:            types.StringNull(),
		PublicIPv4:      types.StringNull(),
		PrivateIPv4:     types.StringNull(),
		PrivateNetwork:  pendingBool(plan.PrivateNetwork),
		PrivateNetIP:    types.StringNull(),
		DynamicIP:       dynamicIP,
		CreatedAt:       types.StringNull(),
		UpdatedAt:       types.StringNull(),
		Timeouts:        plan.Timeouts,
	}
}

// stateImageID keeps the configured image_id when the instance runs it:
// for a custom image the API reports, as image_id, the catalogue image it
// was made from and names the custom image in custom_image_id, so reading
// image_id back as it is would replace the instance on every plan.
func stateImageID(prev types.String, inst *client.Instance) types.String {
	if !prev.IsNull() && !prev.IsUnknown() {
		v := prev.ValueString()
		if v == inst.ImageID || (inst.CustomImageID != nil && *inst.CustomImageID == v) {
			return prev
		}
	}
	return types.StringValue(inst.ImageID)
}

// nullObjectIfUnknown is nullIfUnknown for an object.
func nullObjectIfUnknown(v types.Object, attrTypes map[string]attr.Type) types.Object {
	if v.IsUnknown() {
		return types.ObjectNull(attrTypes)
	}
	return v
}

// pendingBool is the configured value, or false while the API has not said:
// a new instance starts without the interface.
func pendingBool(v types.Bool) types.Bool {
	if v.IsUnknown() || v.IsNull() {
		return types.BoolValue(false)
	}
	return v
}

func nullIfUnknown(v types.String) types.String {
	if v.IsUnknown() {
		return types.StringNull()
	}
	return v
}

// timestampValue formats a time to whole seconds. Whole seconds keep state
// stable if the backend varies the fractional digits, as it does elsewhere.
func timestampValue(t *time.Time) types.String {
	if t == nil {
		return types.StringNull()
	}
	return types.StringValue(t.UTC().Format(time.RFC3339))
}

// nullIfUnknownBool is nullIfUnknown for a bool.
func nullIfUnknownBool(v types.Bool) types.Bool {
	if v.IsUnknown() {
		return types.BoolNull()
	}
	return v
}
