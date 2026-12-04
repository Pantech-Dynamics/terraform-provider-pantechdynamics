// Package images implements the pantechdynamics_images data source.
package images

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

// imageAPI is the part of the API client this data source needs, defined here by
// the consumer so tests can fake it.
type imageAPI interface {
	ListImages(ctx context.Context) ([]client.Image, error)
}

var (
	_ datasource.DataSource              = &DataSource{}
	_ datasource.DataSourceWithConfigure = &DataSource{}
)

// DataSource lists the operating system images a customer can choose.
type DataSource struct {
	api imageAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource {
	return &DataSource{}
}

// Metadata sets the type name: pantechdynamics_images.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_images"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Lists the operating system images available for instances. Use an image's slug as the image when creating an instance, and check that its zones include the zone you are creating in. Encrypted images have encrypted set to true.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Always \"images\". Present because every data source needs an id.",
				Computed:    true,
			},
			"images": schema.ListNestedAttribute{
				Description:  "The available images.",
				Computed:     true,
				NestedObject: schema.NestedAttributeObject{Attributes: imageAttributes()},
			},
		},
	}
}

// imageAttributes describes one image. The list and the single-image data source
// share it, so an image reads the same in both.
func imageAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":      schema.StringAttribute{Computed: true, Description: "Identifier of the image."},
		"slug":    schema.StringAttribute{Computed: true, Description: "Stable short name of the image, used when creating an instance."},
		"name":    schema.StringAttribute{Computed: true, Description: "Operating system name, for example Ubuntu."},
		"version": schema.StringAttribute{Computed: true, Description: "Operating system version, for example 24.04 LTS."},
		"zones": schema.ListAttribute{
			Computed:    true,
			ElementType: types.StringType,
			Description: "Zones the image can be used in.",
		},
		"encrypted": schema.BoolAttribute{
			Computed:    true,
			Description: "True for an encrypted image: the instance's disk, its snapshots and backups are encrypted at rest, each instance with its own key. Encrypted images are listed only once encrypted VMs are enabled for your organization (on request).",
		},
		"encrypted_variant_of": schema.StringAttribute{
			Computed:    true,
			Description: "On an encrypted image, the slug of the plain image it is the encrypted variant of, for example \"ubuntu-24-04\" for \"ubuntu-24-04-encrypted\". Null on a plain image.",
		},
		"agent_zones": schema.ListAttribute{
			Computed:    true,
			ElementType: types.StringType,
			Description: "Zones where an instance from this image can have the Pantech agent (agent_enabled in the API). Every zone in zones for a Linux image the agent runs on; for Windows Server, only the zones where its image sets the agent up on first boot; empty otherwise.",
		},
		"dynamic_ip_zones": schema.ListAttribute{
			Computed:    true,
			ElementType: types.StringType,
			Description: "Zones where an instance from this image can have a dynamic IP (dynamic_ip on pantechdynamics_instance, or pantechdynamics_dynamic_ip). The same as agent_zones, and empty for an image the agent runs on that a dynamic IP is not offered on (Ubuntu 20.04 and 22.04, CentOS Stream 9 and 10, Rocky Linux 8 and openSUSE Leap 15.5).",
		},
	}
}

// Configure receives the API client from the provider. Terraform calls it early
// with no data, so a nil ProviderData is normal and ignored.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

// Read fetches the images and stores them in state.
func (d *DataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	images, err := d.api.ListImages(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Error reading images", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(images))...)
}
