package instance

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// maxUserDataBytes is the API's limit on user_data: 10 KiB of UTF-8.
const maxUserDataBytes = 10240

// userDataPrefixes are the kinds of cloud-init user data the API accepts.
var userDataPrefixes = []string{"#cloud-config", "#!", "#cloud-boothook", "## template: jinja", "Content-Type: multipart/mixed"}

// privateImported marks, in the resource's private state, an instance that
// was brought in with terraform import. Its creation-time inputs (user_data,
// app_settings) were never in state, so they cannot be compared.
const (
	privateImported   = "imported"
	privateAppChecked = "app_checked"
)

// userDataValidator checks user_data as the API does, at plan time, without
// ever echoing the content: it may hold secrets.
type userDataValidator struct{}

func (userDataValidator) Description(context.Context) string {
	return "must be at most 10 KiB of UTF-8 cloud-init user data starting with #cloud-config, #!, #cloud-boothook, ## template: jinja or Content-Type: multipart/mixed"
}

func (v userDataValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (userDataValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	if problem := userDataProblem(req.ConfigValue.ValueString()); problem != "" {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid user_data", problem)
	}
}

// userDataProblem explains why the API would refuse s, or returns "". The
// message never quotes s.
func userDataProblem(s string) string {
	switch {
	case len(s) > maxUserDataBytes:
		return fmt.Sprintf("user_data is %d bytes; the limit is %d bytes (10 KiB). Move large files to a download the script fetches, or bake them into a custom image (pantechdynamics_image).", len(s), maxUserDataBytes)
	case !utf8.ValidString(s):
		return "user_data is not valid UTF-8 text. Send the text itself: base64 and gzip are not accepted. In Terraform, use file(\"cloud-init.yaml\") or templatefile(...), not filebase64."
	}
	for _, p := range userDataPrefixes {
		if strings.HasPrefix(s, p) {
			return ""
		}
	}
	return "user_data must start with #cloud-config (a YAML mapping), #! (a script such as #!/bin/bash), #cloud-boothook, ## template: jinja, or Content-Type: multipart/mixed. Base64, gzip and #include are not accepted."
}

// userDataReplace replaces the instance when user_data changes, because it
// runs only at the first boot and this provider does not rebuild disks.
// One exception: an imported instance has no user_data in state, so naming
// the user data it was created with must not destroy it. That is accepted
// only when the API says the instance has user data.
func userDataReplace(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	if !req.StateValue.IsNull() || req.Private == nil {
		resp.RequiresReplace = true
		return
	}
	b, _ := req.Private.GetKey(ctx, privateImported)
	var present types.Bool
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("user_data_present"), &present)...)
	if string(b) == "true" && present.ValueBool() {
		resp.Diagnostics.AddAttributeWarning(req.Path, "user_data cannot be compared on an imported instance",
			"The API never returns user data, so Terraform cannot check that this is what the instance was created with. It is stored as configured and the instance is kept. A later change to user_data replaces the instance.")
		return
	}
	resp.RequiresReplace = true
}

// replaceUnlessAdopted replaces the instance when app_settings change,
// except on an imported instance, whose settings were never in state.
func replaceUnlessAdopted(ctx context.Context, req planmodifier.ObjectRequest, resp *objectplanmodifier.RequiresReplaceIfFuncResponse) {
	if !req.StateValue.IsNull() || req.Private == nil {
		resp.RequiresReplace = true
		return
	}
	b, _ := req.Private.GetKey(ctx, privateImported)
	if string(b) == "true" {
		resp.Diagnostics.AddAttributeWarning(req.Path, "app_settings cannot be compared on an imported instance",
			"The app's settings are used once, at the first boot, and the API does not return them as sent. They are stored as configured and the instance is kept. A later change replaces the instance.")
		return
	}
	resp.RequiresReplace = true
}
