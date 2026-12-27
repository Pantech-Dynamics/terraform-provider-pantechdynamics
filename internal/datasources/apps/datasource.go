// Package apps implements the pantechdynamics_apps data source.
package apps

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

type appsAPI interface {
	ListApps(ctx context.Context) ([]client.App, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource lists the one-click app catalogue.
type DataSource struct {
	api appsAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID       types.String `tfsdk:"id"`
	Category types.String `tfsdk:"category"`
	Apps     []appModel   `tfsdk:"apps"`
}

type appModel struct {
	Slug               types.String `tfsdk:"slug"`
	Name               types.String `tfsdk:"name"`
	Version            types.String `tfsdk:"version"`
	Summary            types.String `tfsdk:"summary"`
	Description        types.String `tfsdk:"description"`
	Category           types.String `tfsdk:"category"`
	Licence            types.String `tfsdk:"licence"`
	LicenceURL         types.String `tfsdk:"licence_url"`
	MinPlanSlug        types.String `tfsdk:"min_plan_slug"`
	MinVCPU            types.Int64  `tfsdk:"min_vcpu"`
	MinMemoryMB        types.Int64  `tfsdk:"min_memory_mb"`
	MinDiskGB          types.Int64  `tfsdk:"min_disk_gb"`
	ImageSlug          types.String `tfsdk:"image_slug"`
	Ports              []portModel  `tfsdk:"ports"`
	AdminMode          types.String `tfsdk:"admin_mode"`
	AdminEmailRequired types.Bool   `tfsdk:"admin_email_required"`
	DomainSupported    types.Bool   `tfsdk:"domain_supported"`
	InstallMinutes     types.Int64  `tfsdk:"install_minutes"`
	DocsURL            types.String `tfsdk:"docs_url"`
	ProjectURL         types.String `tfsdk:"project_url"`
}

type portModel struct {
	Port      types.Int64  `tfsdk:"port"`
	Protocol  types.String `tfsdk:"protocol"`
	Purpose   types.String `tfsdk:"purpose"`
	AdminPage types.Bool   `tfsdk:"admin_page"`
}

// Metadata sets the type name: pantechdynamics_apps.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_apps"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: desc} }
	num := func(desc string) schema.Attribute { return schema.Int64Attribute{Computed: true, Description: desc} }
	flag := func(desc string) schema.Attribute { return schema.BoolAttribute{Computed: true, Description: desc} }
	resp.Schema = schema.Schema{
		Description: "Lists the one-click apps an instance can be created with (app_slug on pantechdynamics_instance): pinned, tested versions installed at the first boot, with the plan each needs and the ports it opens. Available where one-click apps are enabled for your organization.",
		Attributes: map[string]schema.Attribute{
			"id":       str("\"apps\", or \"apps/<category>\" when filtered."),
			"category": schema.StringAttribute{Optional: true, Description: "Only apps of this category, such as \"cms\"."},
			"apps": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The apps, in the order the API lists them.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"slug":          str("Use it as app_slug, such as \"wordpress\"."),
					"name":          str("The app's name."),
					"version":       str("The version Pantech installs, pinned and tested."),
					"summary":       str("One line about the app."),
					"description":   str("What the app is for."),
					"category":      str("Its category."),
					"licence":       str("The app's licence (an SPDX identifier where there is one)."),
					"licence_url":   str("Where the licence is published."),
					"min_plan_slug": str("The smallest plan it was tested on; a smaller one is refused (APP_PLAN_TOO_SMALL)."),
					"min_vcpu":      num("The fewest vCPUs the plan must have."),
					"min_memory_mb": num("The least memory, in MB, the plan must have."),
					"min_disk_gb":   num("The smallest disk, in GB, the plan must have."),
					"image_slug":    str("The only image the app installs on; used when image_slug is left out."),
					"ports": schema.ListNestedAttribute{
						Computed:    true,
						Description: "The ports the app listens on.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"port":       num("The port."),
							"protocol":   str("\"tcp\"."),
							"purpose":    str("What it is for, such as \"https\"."),
							"admin_page": flag("The port of the admin page of an app whose first visitor becomes the administrator; it answers only admin_access_cidr until you open it."),
						}},
					},
					"admin_mode":           str("\"preseeded\" (an administrator with a generated password, revealed once outside Terraform) or \"first_visitor\" (the first person to open the admin page becomes the administrator, so it is limited to your address until opened)."),
					"admin_email_required": flag("Whether app_settings.admin_email is required."),
					"domain_supported":     flag("Whether app_settings.domain is accepted."),
					"install_minutes":      num("About how long the first-boot install takes."),
					"docs_url":             str("The app's documentation."),
					"project_url":          str("The app's project page."),
				}},
			},
		},
	}
}

// Configure receives the API client from the provider.
func (d *DataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(appsAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read lists the catalogue.
func (d *DataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var cfg model
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	apps, err := d.api.ListApps(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error listing apps", err, map[string]string{
			client.CodeAppsNotEnabled: "One-click apps are not enabled for your organization yet. Contact Pantech support to request access.",
		})
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(cfg.Category, apps))...)
}

func fromAPIResponse(category types.String, apps []client.App) model {
	id := "apps"
	if !category.IsNull() {
		id += "/" + category.ValueString()
	}
	m := model{ID: types.StringValue(id), Category: category, Apps: []appModel{}}
	for _, a := range apps {
		if !category.IsNull() && a.Category != category.ValueString() {
			continue
		}
		ports := make([]portModel, 0, len(a.Ports))
		for _, p := range a.Ports {
			ports = append(ports, portModel{Port: types.Int64Value(p.Port), Protocol: types.StringValue(p.Protocol), Purpose: types.StringValue(p.Purpose), AdminPage: types.BoolValue(p.AdminPage)})
		}
		m.Apps = append(m.Apps, appModel{
			Slug: types.StringValue(a.Slug), Name: types.StringValue(a.Name), Version: types.StringValue(a.Version), Summary: types.StringValue(a.Summary),
			Description: types.StringValue(a.Description), Category: types.StringValue(a.Category), Licence: types.StringValue(a.Licence.Name),
			LicenceURL: types.StringValue(a.Licence.URL), MinPlanSlug: types.StringValue(a.MinPlanSlug), MinVCPU: types.Int64Value(a.Minimums.VCPU),
			MinMemoryMB: types.Int64Value(a.Minimums.MemoryMB), MinDiskGB: types.Int64Value(a.Minimums.DiskGB), ImageSlug: types.StringValue(a.ImageSlug),
			Ports: ports, AdminMode: types.StringValue(a.AdminMode), AdminEmailRequired: types.BoolValue(a.AdminEmailRequired),
			DomainSupported: types.BoolValue(a.DomainSupported), InstallMinutes: types.Int64Value(a.InstallMinutes),
			DocsURL: types.StringValue(a.DocsURL), ProjectURL: types.StringValue(a.ProjectURL),
		})
	}
	return m
}
