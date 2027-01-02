// Package kubernetescostinsights implements the
// pantechdynamics_kubernetes_cost_insights resource: whether a managed
// Kubernetes cluster's costs are collected, by namespace and workload.
package kubernetescostinsights

import (
	"context"
	"errors"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const clusterPrefix = "k8s_"

// costInsightsAPI is the part of the API client this resource needs.
type costInsightsAPI interface {
	GetKubernetesCostInsights(ctx context.Context, clusterID string) (*client.KubernetesCostInsights, error)
	SetKubernetesCostInsights(ctx context.Context, clusterID string, enabled bool) (*client.KubernetesCostInsights, error)
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one cluster's cost collection setting.
type Resource struct {
	api costInsightsAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID             types.String `tfsdk:"id"`
	ClusterID      types.String `tfsdk:"cluster_id"`
	Enabled        types.Bool   `tfsdk:"enabled"`
	State          types.String `tfsdk:"state"`
	UsageAvailable types.Bool   `tfsdk:"usage_available"`
	LastSampleAt   types.String `tfsdk:"last_sample_at"`
}

// Metadata sets the type name: pantechdynamics_kubernetes_cost_insights.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_kubernetes_cost_insights"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Whether the costs of a pantechdynamics_kubernetes_cluster are collected, so you can see what each namespace and workload costs (pantechdynamics_kubernetes_cluster_costs), with a forecast and recommendations. " +
			"Collection is on for every cluster until you turn it off, and costs nothing extra. It runs a read-only add-on in the cluster (a ServiceAccount pantech-cost-reader in kube-system that can read nodes, pods and workloads, and cannot read Secrets, ConfigMaps or ServiceAccounts); " +
			"names of your namespaces and workloads are never shared outside Pantech. enabled = false stops collecting and removes the add-on within about five minutes; figures already collected are kept for 90 days. " +
			"Declare it at most once per cluster. Destroying it only removes it from Terraform state and leaves collection as it is (with a warning). " +
			"Needs kubernetes:ManageInsights to change and kubernetes:ReadCosts to read.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "The cluster's id.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"cluster_id": schema.StringAttribute{
				Description:   "Id of the cluster, starting with k8s_. Changing it replaces the resource.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators:    []validator.String{resourcekit.IDPrefix("Kubernetes cluster", clusterPrefix)},
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the cluster's costs are collected. Changed in place.",
				Required:    true,
			},
			"state": schema.StringAttribute{
				Description: "How collection is going: \"collecting\", \"waiting\" (nothing measured yet), \"off\" (turned off), \"paused\" (paused by Pantech), \"excluded\", \"not_running\" (the cluster is not running), " +
					"\"unreachable\" (the cluster did not answer) or \"usage_unavailable\" (requests are read, but usage is not: turn the cluster's metrics-server add-on on).",
				Computed: true,
			},
			"usage_available": schema.BoolAttribute{Description: "Whether what workloads actually use is measured, not only what they request.", Computed: true},
			"last_sample_at":  schema.StringAttribute{Description: "When the cluster was last measured, in RFC 3339 UTC, or null.", Computed: true},
		},
	}
}

// Configure receives the API client from the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(costInsightsAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create sets collection as configured. Setting it to what it already is
// changes nothing.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

// Read refreshes state; a deleted cluster removes the resource.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	out, err := r.api.GetKubernetesCostInsights(ctx, state.ClusterID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading Kubernetes cost insights", err, readHints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(out))...)
}

// Update turns collection on or off.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	r.apply(ctx, req.Plan, &resp.State, &resp.Diagnostics)
}

// Delete only removes the resource from state: collection is a setting of
// the cluster, on unless turned off, so it is left as it is.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.AddWarning("Kubernetes cost insights left unchanged",
		"Destroying pantechdynamics_kubernetes_cost_insights only removes it from Terraform state. Cost collection of cluster "+state.ClusterID.ValueString()+
			" stays enabled = "+strconv.FormatBool(state.Enabled.ValueBool())+". Change enabled and apply first if you want a different value.")
}

// ImportState adopts a cluster's setting by the cluster's id.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, "Kubernetes cluster", clusterPrefix, req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("cluster_id"), req.ID)...)
}

func (r *Resource) apply(ctx context.Context, plan tfsdk.Plan, st *tfsdk.State, diags *diag.Diagnostics) {
	var m model
	diags.Append(plan.Get(ctx, &m)...)
	if diags.HasError() {
		return
	}
	out, err := r.api.SetKubernetesCostInsights(ctx, m.ClusterID.ValueString(), m.Enabled.ValueBool())
	if err != nil {
		resourcekit.AddHintedAPIError(diags, "Error setting Kubernetes cost insights", err, attributeFor, writeHints)
		return
	}
	diags.Append(st.Set(ctx, fromAPIResponse(out))...)
}

func fromAPIResponse(out *client.KubernetesCostInsights) model {
	return model{
		ID:             types.StringValue(out.ClusterID),
		ClusterID:      types.StringValue(out.ClusterID),
		Enabled:        types.BoolValue(out.Enabled),
		State:          types.StringValue(out.Status.State),
		UsageAvailable: types.BoolValue(out.Status.UsageAvailable),
		LastSampleAt:   resourcekit.OptionalString(out.Status.LastSampleAt),
	}
}

func attributeFor(field string) (path.Path, bool) {
	if field == "enabled" {
		return path.Root(field), true
	}
	return path.Path{}, false
}

const unavailableHint = "Cost insights cannot be read right now. Try again in a minute."

var (
	readHints = map[string]string{
		client.CodeKubernetesCostsUnavailable: unavailableHint,
		"ACCESS_DENIED":                       "The member who created this API key lacks kubernetes:ReadCosts. Use a key created by someone who has it.",
	}
	writeHints = map[string]string{
		client.CodeKubernetesCostsUnavailable: unavailableHint,
		client.CodeKubernetesClusterNotFound:  "No Kubernetes cluster with this id exists in your organization, or it was deleted. Check cluster_id.",
		"ACCESS_DENIED":                       "The member who created this API key lacks kubernetes:ManageInsights. Use a key created by someone who has it.",
		"INSUFFICIENT_SCOPE":                  "Changing cost insights needs an API key with the write scope.",
	}
)
