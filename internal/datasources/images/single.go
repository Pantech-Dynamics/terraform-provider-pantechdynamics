package images

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/datasources/lookup"
)

var (
	_ datasource.DataSource              = &SingleDataSource{}
	_ datasource.DataSourceWithConfigure = &SingleDataSource{}
)

// SingleDataSource looks up one image by slug, id or name: a catalogue
// image, or one of the organization's custom images.
type SingleDataSource struct {
	api imageAPI
}

// NewSingle is the factory the provider registers.
func NewSingle() datasource.DataSource {
	return &SingleDataSource{}
}

// singleModel is one image plus the lookup keys.
type singleModel = imageModel

// Metadata sets the type name: pantechdynamics_image.
func (d *SingleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_image"
}

// Schema describes the attributes: one of slug, id or name goes in, the rest
// comes out.
func (d *SingleDataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := imageAttributes()
	attrs["slug"] = schema.StringAttribute{
		Description: "Slug of a catalogue image to look up, for example \"ubuntu-24-04\". It must match exactly. Set exactly one of slug, id and name.",
		Optional:    true,
		Computed:    true,
	}
	attrs["id"] = schema.StringAttribute{
		Description: "Id of the image to look up, such as a custom image's cimg_.... Set exactly one of slug, id and name.",
		Optional:    true,
		Computed:    true,
	}
	attrs["name"] = schema.StringAttribute{
		Description: "Name of the image to look up, such as the name you gave a custom image. It must match exactly and only one image may have it; catalogue names such as \"Ubuntu\" repeat across versions, so look those up by slug. Set exactly one of slug, id and name.",
		Optional:    true,
		Computed:    true,
	}
	resp.Schema = schema.Schema{
		Description: "Looks up one image: a catalogue image by slug, or any image, including your organization's custom images (pantechdynamics_image), by id or name. " +
			"Use it to fail early on a wrong slug, to read the zones an image can be used in, or to find a custom image made elsewhere and launch it with image_id. Use pantechdynamics_images to list them all.",
		Attributes: attrs,
	}
}

// Configure receives the API client from the provider.
func (d *SingleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(imageAPI)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected an API client, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	d.api = api
}

// Read fetches the images and picks the one asked for.
func (d *SingleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config singleModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	key, attr, value, ok := lookupKey(config)
	if !ok {
		resp.Diagnostics.AddError("Set exactly one of slug, id and name",
			"pantechdynamics_image looks an image up by its slug (catalogue images, such as \"ubuntu-24-04\"), its id (such as a custom image's cimg_...) or its name. Set one of them.")
		return
	}

	images, err := d.api.ListImages(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading images", err.Error())
		return
	}

	var found []client.Image
	for _, img := range images {
		if key(img) == value {
			found = append(found, img)
		}
	}
	switch {
	case len(found) == 0:
		valid := make([]string, 0, len(images))
		for _, img := range images {
			if v := key(img); v != "" {
				valid = append(valid, v)
			}
		}
		resp.Diagnostics.AddAttributeError(path.Root(attr), "Image not found", lookup.NotFound("image", attr, value, "", valid))
		return
	case len(found) > 1:
		ids := make([]string, 0, len(found))
		for _, img := range found {
			ids = append(ids, img.ID)
		}
		resp.Diagnostics.AddAttributeError(path.Root(attr), "More than one image has this name",
			fmt.Sprintf("%d images are named %q (ids %s). Look the image up by id, or by slug for a catalogue image.", len(found), value, strings.Join(ids, ", ")))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(found).Images[0])...)
}

// lookupKey returns how to match the configured key: the image field to
// compare, the attribute name and the wanted value. ok is false unless
// exactly one of slug, id and name is set.
func lookupKey(m singleModel) (key func(client.Image) string, attr, value string, ok bool) {
	set := 0
	for _, v := range []types.String{m.Slug, m.ID, m.Name} {
		if !v.IsNull() && !v.IsUnknown() {
			set++
		}
	}
	switch {
	case set != 1:
		return nil, "", "", false
	case !m.Slug.IsNull():
		return func(i client.Image) string { return i.Slug }, "slug", m.Slug.ValueString(), true
	case !m.ID.IsNull():
		return func(i client.Image) string { return i.ID }, "id", m.ID.ValueString(), true
	default:
		return func(i client.Image) string { return i.Name }, "name", m.Name.ValueString(), true
	}
}
