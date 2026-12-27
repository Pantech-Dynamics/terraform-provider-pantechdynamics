package instance

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// hostnameLabel is an RFC 1123 label: letters, digits and hyphens, not starting
// or ending with a hyphen, 1 to 63 characters.
var hostnameLabel = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?$`)

// nameValidator checks the instance name. The API says the name becomes the
// hostname, 1 to 63 characters. The backend itself accepted spaces and 64
// characters on rename, so this is stricter than the backend on purpose: an
// instance whose hostname is not a valid label is a trap, and a failed order
// still costs money.
type nameValidator struct{}

var _ validator.String = nameValidator{}

func (nameValidator) Description(context.Context) string {
	return "must be 1 to 63 letters, digits or hyphens, and cannot start or end with a hyphen, because it becomes the hostname"
}

func (v nameValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (nameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if name := req.ConfigValue.ValueString(); !hostnameLabel.MatchString(name) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid name",
			fmt.Sprintf("The name becomes the hostname, so it must be 1 to 63 letters, digits or hyphens and cannot start or end with a hyphen, got %q.", name))
	}
}

// oneOf rejects a string that is not in a fixed set. It is a few lines, so it
// lives here rather than adding the framework-validators module.
type oneOf struct {
	allowed []string
}

var _ validator.String = oneOf{}

func (v oneOf) Description(context.Context) string {
	return "value must be one of: " + strings.Join(v.allowed, ", ")
}

func (v oneOf) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (v oneOf) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if !slices.Contains(v.allowed, req.ConfigValue.ValueString()) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid value",
			fmt.Sprintf("Expected one of %s, got %q.", strings.Join(v.allowed, ", "), req.ConfigValue.ValueString()))
	}
}

// ValidateConfig rejects a security group, the private database network, or
// dynamic_ip on a VPC instance, and requires security_group_id when dynamic_ip
// is set. The platform refuses these only after the order is placed, and a
// refused order can still reserve credit, so they stop at plan time.
func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var subnet, network, group types.String
	var privateNetwork types.Bool
	var dynamicIP types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("subnet_id"), &subnet)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("network_id"), &network)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("security_group_id"), &group)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, pathPrivateNetwork, &privateNetwork)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("dynamic_ip"), &dynamicIP)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if problem := privateNetworkProblem(subnet, privateNetwork); problem != "" {
		resp.Diagnostics.AddAttributeError(pathPrivateNetwork, "private_network not allowed in a VPC", problem)
	}
	if !subnet.IsNull() && !group.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("security_group_id"), "security_group_id not allowed in a VPC",
			"An instance in a subnet is protected by the subnet's firewall rules, not a security group. Remove security_group_id, or remove subnet_id for a standard instance.")
	}
	r.validateImageChoice(ctx, req, resp)
	if !dynamicIP.IsNull() {
		if !subnet.IsNull() || !network.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("dynamic_ip"), "dynamic_ip not allowed in a VPC",
				"Dynamic IP is available only on standard instances. Remove dynamic_ip, or remove subnet_id and network_id.")
		}
		if group.IsNull() || (!group.IsUnknown() && strings.TrimSpace(group.ValueString()) == "") {
			resp.Diagnostics.AddAttributeError(path.Root("dynamic_ip"), "dynamic_ip requires security_group_id",
				"Dynamic IP requires an explicit security_group_id whose inbound rules exclude the zone's private network. Set security_group_id, or remove dynamic_ip.")
		}
	}
}

// ModifyPlan requires ssh_key_id when an instance is created. Images have no
// password login, so the platform refuses a create without a key; catching
// it at plan time keeps an order from ever being attempted. It applies to
// creates only: an imported instance holds no ssh_key_id and stays valid.
func (r *Resource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if !req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var key types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("ssh_key_id"), &key)...)
	if resp.Diagnostics.HasError() || key.IsUnknown() {
		return
	}
	requireImage(ctx, req, resp)
	if key.IsNull() || strings.TrimSpace(key.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("ssh_key_id"), "ssh_key_id is required to create an instance",
			"Images have no password login, so a new instance needs an SSH key to log in with. Set ssh_key_id to the id of a pantechdynamics_ssh_key (or one from pantechdynamics_ssh_key data source).")
	}
}

// validateImageChoice checks the image, user data and app combinations the
// API refuses (IMAGE_REFERENCE_CONFLICT, APP_IMAGE_MISMATCH,
// APP_USER_DATA_CONFLICT), before an order can be placed.
func (r *Resource) validateImageChoice(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var imageSlug, imageID, appSlug, userData types.String
	var encrypted types.Bool
	var appSettings types.Object
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("image_slug"), &imageSlug)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("image_id"), &imageID)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("app_slug"), &appSlug)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("user_data"), &userData)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("encrypted"), &encrypted)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("app_settings"), &appSettings)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !imageSlug.IsNull() && !imageID.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("image_id"), "Set image_slug or image_id, not both",
			"image_id names an image by its id (such as a custom image, cimg_...) instead of image_slug. Remove one of them.")
	}
	if !appSettings.IsNull() && appSlug.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("app_settings"), "app_settings needs app_slug",
			"app_settings configures a one-click app. Set app_slug, or remove app_settings.")
	}
	if appSlug.IsNull() {
		return
	}
	if !imageID.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("image_id"), "image_id cannot be used with app_slug",
			"A one-click app installs on its own image. Remove image_id; leave image_slug out too, or set it to the app's image_slug from pantechdynamics_apps.")
	}
	if !userData.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("user_data"), "user_data cannot be used with app_slug",
			"A one-click app's installer is the instance's first-boot user data. Remove user_data, or remove app_slug and install the software yourself with user_data.")
	}
	if !encrypted.IsNull() && !encrypted.IsUnknown() && encrypted.ValueBool() {
		resp.Diagnostics.AddAttributeError(path.Root("encrypted"), "encrypted cannot be used with app_slug",
			"One-click apps install on their own plain image. Remove encrypted, or remove app_slug.")
	}
}

// imageIDValidator rejects values that cannot be an image id, such as a
// slug put in the wrong attribute.
type imageIDValidator struct{}

func (imageIDValidator) Description(context.Context) string {
	return "must be an image id from pantechdynamics_image or pantechdynamics_images"
}

func (v imageIDValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (imageIDValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v := req.ConfigValue.ValueString()
	if !imageIDPattern.MatchString(v) {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid image id",
			fmt.Sprintf("%q is not an image id. Ids look like cimg_06gk3x9tq7m2v8r4y1c5d0zp8w (a custom image). To use a catalogue image by its slug, such as ubuntu-24-04, set image_slug instead.", v))
	}
}

// imageIDPattern is a prefixed id: a lower-case prefix, an underscore and
// letters or digits.
var imageIDPattern = regexp.MustCompile(`^[a-z]+_[A-Za-z0-9]+$`)

// requireImage refuses a create that names no image: image_slug and
// image_id are optional only because app_slug brings its own image. It
// runs on creates only; an existing instance has them in state.
func requireImage(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Config.Raw.IsNull() {
		return
	}
	var imageSlug, imageID, appSlug types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("image_slug"), &imageSlug)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("image_id"), &imageID)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("app_slug"), &appSlug)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if imageSlug.IsNull() && imageID.IsNull() && appSlug.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("image_slug"), "An image is required to create an instance",
			"Set image_slug to a catalogue image (pantechdynamics_images), image_id to one of your custom images (pantechdynamics_image), or app_slug to a one-click app (pantechdynamics_apps), which brings its own image.")
	}
}
