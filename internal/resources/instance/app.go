package instance

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-framework/types/basetypes"
	"github.com/hashicorp/terraform-plugin-log/tflog"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// appSettingsModel maps the creation-time app_settings object.
type appSettingsModel struct {
	AdminEmail      types.String `tfsdk:"admin_email"`
	Domain          types.String `tfsdk:"domain"`
	AdminAccessCIDR types.String `tfsdk:"admin_access_cidr"`
	PublicIP        types.Bool   `tfsdk:"public_ip"`
}

var appSettingsAttrTypes = map[string]attr.Type{
	"admin_email":       types.StringType,
	"domain":            types.StringType,
	"admin_access_cidr": types.StringType,
	"public_ip":         types.BoolType,
}

var appPortAttrTypes = map[string]attr.Type{
	"port":    types.Int64Type,
	"purpose": types.StringType,
	"source":  types.StringType,
}

var appAttrTypes = map[string]attr.Type{
	"name":               types.StringType,
	"version":            types.StringType,
	"admin_mode":         types.StringType,
	"admin_username":     types.StringType,
	"admin_email":        types.StringType,
	"domain":             types.StringType,
	"url":                types.StringType,
	"password_available": types.BoolType,
	"password_shown":     types.BoolType,
	"admin_access_cidr":  types.StringType,
	"admin_open":         types.BoolType,
	"firewall_managed":   types.BoolType,
	"public_ip_state":    types.StringType,
	"ports":              types.ListType{ElemType: types.ObjectType{AttrTypes: appPortAttrTypes}},
	"install_minutes":    types.Int64Type,
	"docs_url":           types.StringType,
}

// appSchemaAttributes are the app_slug, app_settings and app attributes.
func appSchemaAttributes() map[string]schema.Attribute {
	computedStr := func(d string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: d} }
	computedBool := func(d string) schema.Attribute { return schema.BoolAttribute{Computed: true, Description: d} }
	return map[string]schema.Attribute{
		"app_slug": schema.StringAttribute{
			Description: "A one-click app to install on the instance's first boot, such as \"wordpress\", from the pantechdynamics_apps data source. " +
				"The app's own image is used, so leave image_slug out (or set it to the app's image_slug); image_id, user_data and encrypted = true cannot be used with it. " +
				"The plan must meet the app's minimums. Outside a VPC, an instance created without security_group_id gets a firewall of its own that opens the app's ports, with SSH only from your address. " +
				"The app's generated administrator password is never read by Terraform, so it never enters the state: reveal it once in the console, the CLI or the API. " +
				"Changing it replaces the instance, which destroys its disk. Available where one-click apps are enabled for your organization.",
			Optional:      true,
			PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			Validators:    []validator.String{appSlugValidator{}},
		},
		"app_settings": schema.SingleNestedAttribute{
			Description: "Settings for app_slug, used once at the first boot. Which ones an app takes is in pantechdynamics_apps (admin_email_required, domain_supported). Changing them replaces the instance.",
			Optional:    true,
			PlanModifiers: []planmodifier.Object{
				objectplanmodifier.RequiresReplaceIf(replaceUnlessAdopted, "Changing app_settings replaces the instance.", "Changing app_settings replaces the instance."),
			},
			Attributes: map[string]schema.Attribute{
				"admin_email": schema.StringAttribute{
					Description: "The administrator's email address, at most 254 characters. Required for an app whose admin_email_required is true.",
					Optional:    true,
					Validators:  []validator.String{emailValidator{}},
				},
				"domain": schema.StringAttribute{
					Description: "For apps with domain_supported: the host name the app is served at, such as \"blog.example.com\". Point its DNS at the instance yourself.",
					Optional:    true,
					Validators:  []validator.String{resourcekit.DomainName("app domain")},
				},
				"admin_access_cidr": schema.StringAttribute{
					Description: "For apps whose first visitor becomes the administrator: the public IPv4 address, or a /16 to /32 range, that may reach the admin page and SSH until you open the page. " +
						"Left out, the address the API is called from is used. Set it when Terraform runs somewhere else (a CI runner) so only you can claim the app. Private and reserved ranges are refused.",
					Optional:   true,
					Validators: []validator.String{adminAccessCIDRValidator{}},
				},
				"public_ip": schema.BoolAttribute{
					Description: "In a VPC subnet only: give the instance a static public address once it runs, and open the app's ports in the subnet's firewall. The address is billed as a static IP.",
					Optional:    true,
				},
			},
		},
		"app": schema.SingleNestedAttribute{
			Description: "The one-click app installed on the instance, read from the API; null for an instance without one. It never includes the administrator password.",
			Computed:    true,
			Attributes: map[string]schema.Attribute{
				"name":               computedStr("The app's name, such as \"WordPress\"."),
				"version":            computedStr("The version installed."),
				"admin_mode":         computedStr("\"preseeded\" (an administrator was created with a generated password, shown once) or \"first_visitor\" (the first person to open the admin page becomes the administrator)."),
				"admin_username":     computedStr("The administrator login Pantech created, or null."),
				"admin_email":        computedStr("The administrator's email address, or null."),
				"domain":             computedStr("The host name the app is served at, or null."),
				"url":                computedStr("Where the app answers once installed; null until the instance has an address."),
				"password_available": computedBool("Whether the generated password can still be revealed (once)."),
				"password_shown":     computedBool("Whether the generated password has been revealed."),
				"admin_access_cidr":  computedStr("The address range the admin page and SSH answer while the admin page is locked."),
				"admin_open":         computedBool("Whether the admin page answers everyone. Until it does, only admin_access_cidr reaches it."),
				"firewall_managed":   computedBool("Whether Pantech made and manages the firewall rules for the app."),
				"public_ip_state":    computedStr("In a VPC with public_ip: \"pending\", \"requested\" or \"failed\"; \"none\" otherwise."),
				"ports": schema.ListNestedAttribute{
					Computed:    true,
					Description: "The firewall rules made for the app.",
					NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
						"port":    schema.Int64Attribute{Computed: true, Description: "The port."},
						"purpose": computedStr("What it is for, such as \"https\"."),
						"source":  computedStr("Who it admits: 0.0.0.0/0, or your address."),
					}},
				},
				"install_minutes": schema.Int64Attribute{Computed: true, Description: "About how long the first-boot install takes."},
				"docs_url":        computedStr("The app's documentation."),
			},
		},
	}
}

// toAppSettings turns the configured app_settings into the API's shape.
func toAppSettings(ctx context.Context, obj types.Object) (*client.AppSettings, diag.Diagnostics) {
	if obj.IsNull() || obj.IsUnknown() {
		return nil, nil
	}
	var m appSettingsModel
	diags := obj.As(ctx, &m, basetypes.ObjectAsOptions{})
	if diags.HasError() {
		return nil, diags
	}
	s := &client.AppSettings{
		AdminEmail:      knownString(m.AdminEmail),
		Domain:          knownString(m.Domain),
		AdminAccessCIDR: knownString(m.AdminAccessCIDR),
	}
	if !m.PublicIP.IsNull() && !m.PublicIP.IsUnknown() {
		v := m.PublicIP.ValueBool()
		s.PublicIP = &v
	}
	return s, diags
}

// appValue builds the computed app object from the API.
func appValue(a *client.InstanceApp) (types.Object, diag.Diagnostics) {
	if a == nil {
		return types.ObjectNull(appAttrTypes), nil
	}
	ports := make([]attr.Value, 0, len(a.Ports))
	var diags diag.Diagnostics
	for _, p := range a.Ports {
		v, d := types.ObjectValue(appPortAttrTypes, map[string]attr.Value{
			"port": types.Int64Value(p.Port), "purpose": types.StringValue(p.Purpose), "source": types.StringValue(p.Source),
		})
		diags.Append(d...)
		ports = append(ports, v)
	}
	list, d := types.ListValue(types.ObjectType{AttrTypes: appPortAttrTypes}, ports)
	diags.Append(d...)
	obj, d := types.ObjectValue(appAttrTypes, map[string]attr.Value{
		"name":               types.StringValue(a.AppName),
		"version":            types.StringValue(a.AppVersion),
		"admin_mode":         types.StringValue(a.AdminMode),
		"admin_username":     types.StringPointerValue(a.AdminUsername),
		"admin_email":        types.StringPointerValue(a.AdminEmail),
		"domain":             types.StringPointerValue(a.Domain),
		"url":                types.StringPointerValue(a.URL),
		"password_available": types.BoolValue(a.PasswordAvailable),
		"password_shown":     types.BoolValue(a.PasswordShown),
		"admin_access_cidr":  types.StringPointerValue(a.AdminAccessCIDR),
		"admin_open":         types.BoolValue(a.AdminOpen),
		"firewall_managed":   types.BoolValue(a.FirewallManaged),
		"public_ip_state":    types.StringValue(a.PublicIPState),
		"ports":              list,
		"install_minutes":    types.Int64Value(a.InstallMinutes),
		"docs_url":           types.StringPointerValue(a.DocsURL),
	})
	diags.Append(d...)
	return obj, diags
}

// readApp reads the app of an instance created with one. An instance
// without one has a null app. Where apps have since been turned off for the
// organization, the previous value is kept with a warning, so a refresh
// still works.
func (r *Resource) readApp(ctx context.Context, id string, prev types.Object, diags *diag.Diagnostics) types.Object {
	a, err := r.api.GetInstanceApp(ctx, id)
	switch {
	case errors.Is(err, client.ErrNotFound):
		return types.ObjectNull(appAttrTypes)
	case client.HasCode(err, client.CodeAppsNotEnabled) || client.HasCode(err, "FORBIDDEN") || client.HasCode(err, "ACCESS_DENIED") || client.HasCode(err, "INSUFFICIENT_SCOPE"):
		diags.AddWarning("Could not read the instance's app", fmt.Sprintf("The app of instance %s could not be read, so app keeps its last value: %s", id, err))
		if prev.IsUnknown() {
			return types.ObjectNull(appAttrTypes)
		}
		return prev
	case err != nil:
		addAPIError(diags, "Error reading the instance's app", err)
		return prev
	}
	obj, d := appValue(a)
	diags.Append(d...)
	return obj
}

// adoptApp finds the app of an instance just imported, so app_slug is known
// and a configuration that names it does not replace the instance. An
// instance without an app, or an organization without apps, leaves it null.
func (r *Resource) adoptApp(ctx context.Context, id string) (*client.InstanceApp, bool) {
	a, err := r.api.GetInstanceApp(ctx, id)
	if err != nil {
		if !errors.Is(err, client.ErrNotFound) {
			tflog.Debug(ctx, "imported instance: app not read", map[string]any{"instance_id": id, "error": err.Error()})
		}
		return nil, false
	}
	return a, true
}

// appSlugPattern is a catalogue slug: lower-case letters, digits and dashes.
var appSlugPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

type appSlugValidator struct{}

func (appSlugValidator) Description(context.Context) string {
	return "must be an app slug from pantechdynamics_apps, such as \"wordpress\""
}

func (v appSlugValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (appSlugValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !appSlugPattern.MatchString(req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid app slug",
			fmt.Sprintf("%q is not an app slug. Slugs are lower-case letters, digits and dashes, such as \"wordpress\": list them with the pantechdynamics_apps data source.", req.ConfigValue.ValueString()))
	}
}

// emailPattern mirrors the API's rule: letters, digits and ". _ % + -"
// before the @, and a host name after it.
var emailPattern = regexp.MustCompile(`^[A-Za-z0-9._%+-]+@[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?)+$`)

type emailValidator struct{}

func (emailValidator) Description(context.Context) string {
	return "must be an email address of at most 254 characters"
}

func (v emailValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (emailValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	if len(s) > 254 || !emailPattern.MatchString(s) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid email address",
			fmt.Sprintf("%q is not an email address the API accepts: at most 254 characters, with letters, digits and . _ %% + - before the @, such as \"ops@example.com\".", s))
	}
}

// adminAccessCIDRValidator checks a public IPv4 address or a /16 to /32 range.
type adminAccessCIDRValidator struct{}

func (adminAccessCIDRValidator) Description(context.Context) string {
	return "must be a public IPv4 address, or a range from /16 to /32"
}

func (v adminAccessCIDRValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

func (adminAccessCIDRValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if problem := adminAccessProblem(req.ConfigValue.ValueString()); problem != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid admin_access_cidr", problem)
	}
}

// adminAccessProblem explains why s is not a public IPv4 address or a /16
// to /32 range, or returns "".
func adminAccessProblem(s string) string {
	raw := s
	if !strings.Contains(s, "/") {
		s += "/32"
	}
	p, err := netip.ParsePrefix(s)
	if err != nil || !p.Addr().Is4() {
		return fmt.Sprintf("%q is not an IPv4 address or range. Use your public address, such as \"203.0.113.7\", or a range such as \"203.0.113.0/24\".", raw)
	}
	if p.Bits() < 16 {
		return fmt.Sprintf("%q is wider than /16. Narrow it to the addresses you work from: anyone in the range could claim the app's admin page.", raw)
	}
	a := p.Masked().Addr()
	if a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() || a.IsMulticast() || cgnat.Contains(a) {
		return fmt.Sprintf("%q is a private or reserved range, which never reaches the instance from the internet. Use your public address.", raw)
	}
	return ""
}

// cgnat is the shared address space carriers use (RFC 6598), never public.
var cgnat = netip.MustParsePrefix("100.64.0.0/10")
