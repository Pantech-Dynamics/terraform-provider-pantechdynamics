// Package alerttypes implements the pantechdynamics_alert_types data
// source: the alert type catalogue of Monitoring and alerts, with each
// type's parameters, defaults and ranges.
package alerttypes

import (
	"context"
	"errors"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// alertTypesAPI is the part of the API client this data source needs.
type alertTypesAPI interface {
	ListAlertTypes(ctx context.Context) ([]client.AlertType, error)
}

var _ datasource.DataSourceWithConfigure = &DataSource{}

// DataSource lists the alert types.
type DataSource struct {
	api alertTypesAPI
}

// New is the factory the provider registers.
func New() datasource.DataSource { return &DataSource{} }

type model struct {
	ID         types.String `tfsdk:"id"`
	AlertTypes []typeModel  `tfsdk:"alert_types"`
}

type typeModel struct {
	Type        types.String `tfsdk:"type"`
	Title       types.String `tfsdk:"title"`
	Description types.String `tfsdk:"description"`
	Cadence     types.String `tfsdk:"cadence"`
	Severity    types.String `tfsdk:"severity"`
	Parameters  []paramModel `tfsdk:"parameters"`
}

type paramModel struct {
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
	Default     types.Int64  `tfsdk:"default"`
	Min         types.Int64  `tfsdk:"min"`
	Max         types.Int64  `tfsdk:"max"`
}

// Metadata sets the type name: pantechdynamics_alert_types.
func (d *DataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_alert_types"
}

// Schema describes the attributes.
func (d *DataSource) Schema(_ context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	str := func(desc string) schema.Attribute { return schema.StringAttribute{Computed: true, Description: desc} }
	num := func(desc string) schema.Attribute { return schema.Int64Attribute{Computed: true, Description: desc} }
	resp.Schema = schema.Schema{
		Description: "The alert types of Monitoring and alerts (part of Pantech Pro): what each type of pantechdynamics_alert_rule watches, how often it is checked, and its parameters with their defaults and ranges. " +
			"Each type is one rule per organization. Needs alerts:Read, and an organization with Pantech Pro.",
		Attributes: map[string]schema.Attribute{
			"id": str("Always \"alert_types\"."),
			"alert_types": schema.ListNestedAttribute{
				Computed:    true,
				Description: "The types, in a stable order.",
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"type":        str("The type, the value of type on pantechdynamics_alert_rule, such as 'vm_burst'."),
					"title":       str("Its title, such as \"Many servers created\"."),
					"description": str("What it watches."),
					"cadence":     str("How often it is checked: \"minute\" or \"hour\"."),
					"severity":    str("How serious its alerts are: \"info\", \"warning\" or \"critical\"."),
					"parameters": schema.ListNestedAttribute{
						Computed:    true,
						Description: "Its parameters, the keys of parameters on pantechdynamics_alert_rule. Empty for a type without any.",
						NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
							"name":        str("The parameter's name."),
							"description": str("What it sets."),
							"default":     num("Its value when the rule leaves it out."),
							"min":         num("The smallest value accepted."),
							"max":         num("The largest value accepted."),
						}},
					},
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
	api, ok := req.ProviderData.(alertTypesAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	d.api = api
}

// Read lists the types.
func (d *DataSource) Read(ctx context.Context, _ datasource.ReadRequest, resp *datasource.ReadResponse) {
	ts, err := d.api.ListAlertTypes(ctx)
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading alert types", err, hints(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(ts))...)
}

// hints explains the refusals specific to alerts. The renewal hint names
// the end of the grace period when the API gives it.
func hints(err error) map[string]string {
	renew := "Pantech Pro's renewal could not be paid. Renew Pro from the organization's Pro page."
	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.GraceUntil != "" {
		renew = "Pantech Pro renewal failed; renew by " + apiErr.GraceUntil + " from the organization's Pro page."
	}
	return map[string]string{
		client.CodeProRequired:        "Monitoring and alerts are part of Pantech Pro, and your organization does not have it. Start Pro from the organization's Pro page.",
		client.CodeProRenewalRequired: renew,
		client.CodeAlertsUnavailable:  "Monitoring and alerts are not available yet. Try again later.",
		"ACCESS_DENIED":               "The member who created this API key lacks alerts:Read. Use a key created by someone who has it.",
	}
}

func fromAPIResponse(ts []client.AlertType) model {
	m := model{ID: types.StringValue("alert_types"), AlertTypes: make([]typeModel, 0, len(ts))}
	for _, t := range ts {
		params := make([]paramModel, 0, len(t.Parameters))
		for _, p := range t.Parameters {
			params = append(params, paramModel{
				Name: types.StringValue(p.Name), Description: types.StringValue(p.Description),
				Default: types.Int64Value(p.Default), Min: types.Int64Value(p.Min), Max: types.Int64Value(p.Max),
			})
		}
		m.AlertTypes = append(m.AlertTypes, typeModel{
			Type: types.StringValue(t.Type), Title: types.StringValue(t.Title), Description: types.StringValue(t.Description),
			Cadence: types.StringValue(t.Cadence), Severity: types.StringValue(t.Severity), Parameters: params,
		})
	}
	return m
}
