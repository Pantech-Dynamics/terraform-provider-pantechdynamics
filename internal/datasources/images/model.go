package images

import (
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

// model maps the data source's attributes to Go.
type model struct {
	ID     types.String `tfsdk:"id"`
	Images []imageModel `tfsdk:"images"`
}

type imageModel struct {
	ID      types.String   `tfsdk:"id"`
	Slug    types.String   `tfsdk:"slug"`
	Name    types.String   `tfsdk:"name"`
	Version types.String   `tfsdk:"version"`
	Zones   []types.String `tfsdk:"zones"`

	Encrypted          types.Bool   `tfsdk:"encrypted"`
	EncryptedVariantOf types.String `tfsdk:"encrypted_variant_of"`

	AgentZones     []types.String `tfsdk:"agent_zones"`
	DynamicIPZones []types.String `tfsdk:"dynamic_ip_zones"`

	Visibility    types.String `tfsdk:"visibility"`
	Description   types.String `tfsdk:"description"`
	Status        types.String `tfsdk:"status"`
	SizeBytes     types.Int64  `tfsdk:"size_bytes"`
	MinDiskGB     types.Int64  `tfsdk:"min_disk_gb"`
	SourceImageID types.String `tfsdk:"source_image_id"`
}

// visibility is the image's visibility; an older API that does not send it
// lists only the catalogue.
func visibility(img client.Image) string {
	if img.Visibility == "" {
		return "public"
	}
	return img.Visibility
}

func stringValues(in []string) []types.String {
	out := make([]types.String, 0, len(in))
	for _, s := range in {
		out = append(out, types.StringValue(s))
	}
	return out
}

// fromAPIResponse builds the state from the API's images.
func fromAPIResponse(images []client.Image) model {
	m := model{ID: types.StringValue("images"), Images: make([]imageModel, 0, len(images))}
	for _, img := range images {
		zones := make([]types.String, 0, len(img.Zones))
		for _, z := range img.Zones {
			zones = append(zones, types.StringValue(z))
		}
		m.Images = append(m.Images, imageModel{
			ID:      types.StringValue(img.ID),
			Slug:    types.StringValue(img.Slug),
			Name:    types.StringValue(img.Name),
			Version: types.StringValue(img.Version),
			Zones:   zones,

			Encrypted:          types.BoolValue(img.Encrypted),
			EncryptedVariantOf: types.StringPointerValue(img.EncryptedVariantOf),

			AgentZones:     stringValues(img.AgentZoneList()),
			DynamicIPZones: stringValues(img.DynamicIPZoneList()),

			Visibility:    types.StringValue(visibility(img)),
			Description:   types.StringPointerValue(img.Description),
			Status:        types.StringPointerValue(img.Status),
			SizeBytes:     types.Int64PointerValue(img.SizeBytes),
			MinDiskGB:     types.Int64PointerValue(img.MinDiskGB),
			SourceImageID: types.StringPointerValue(img.SourceImageID),
		})
	}
	return m
}
