package database

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

var _ resource.ResourceWithValidateConfig = &Resource{}

// ValidateConfig refuses eviction_policy on a SQL engine, which the API
// answers with ENGINE_FEATURE_UNSUPPORTED only after a paid order is placed.
func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var engine, eviction types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("engine"), &engine)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("eviction_policy"), &eviction)...)
	if resp.Diagnostics.HasError() || engine.IsNull() || engine.IsUnknown() || eviction.IsNull() {
		return
	}
	if engine.ValueString() != client.EngineValkey {
		resp.Diagnostics.AddAttributeError(path.Root("eviction_policy"), "eviction_policy is for Valkey only",
			"eviction_policy decides which keys an in-memory Valkey database drops when it is full; "+engine.ValueString()+" databases do not have one. Remove eviction_policy, or set engine = \"valkey\".")
	}
}
