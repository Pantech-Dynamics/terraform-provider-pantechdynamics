package alertrule

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

// The API publishes the alert type catalogue (every type, its parameters,
// defaults and ranges) with the rule list. The resource uses it to catch a
// wrong type or parameter at plan time, and to put a parameter removed from
// the configuration back to its default. It never fails a plan because the
// catalogue could not be read: the API checks everything again.

// ModifyPlan checks type and parameters against the catalogue when either
// changes, so an unchanged rule costs no extra request. A parameter whose
// value is not known yet (it comes from another resource) has its name
// checked now and its value at apply, by the API.
func (r *Resource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || r.api == nil {
		return
	}
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.Type.IsUnknown() || plan.Parameters.IsUnknown() {
		return
	}
	if !req.State.Raw.IsNull() {
		var state model
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() || (plan.Type.Equal(state.Type) && plan.Parameters.Equal(state.Parameters)) {
			return
		}
	}
	// A catalogue that cannot be read checks nothing: the apply explains why.
	types, _ := r.catalogue(ctx)
	checkAgainstCatalogue(plan.Type.ValueString(), plannedParams(plan.Parameters), types, &resp.Diagnostics)
}

// plannedParams reads the planned parameters for the catalogue check
// without converting them all to numbers, which fails on a value that is
// not known yet. Each name maps to its value, or to nil while the value is
// unknown.
func plannedParams(m types.Map) map[string]*int64 {
	if m.IsNull() || m.IsUnknown() {
		return nil
	}
	out := make(map[string]*int64, len(m.Elements()))
	for k, v := range m.Elements() {
		n, ok := v.(types.Int64)
		if !ok || n.IsNull() || n.IsUnknown() {
			out[k] = nil
			continue
		}
		value := n.ValueInt64()
		out[k] = &value
	}
	return out
}

// catalogue reads the type catalogue. It fails, for example, without
// Pantech Pro.
func (r *Resource) catalogue(ctx context.Context) ([]client.AlertType, error) {
	return r.api.ListAlertTypes(ctx)
}

func findType(types []client.AlertType, name string) (client.AlertType, bool) {
	for _, t := range types {
		if t.Type == name {
			return t, true
		}
	}
	return client.AlertType{}, false
}

// checkAgainstCatalogue reports an unknown type, an unknown parameter and a
// value out of its range. A nil value is not known yet, so only its name is
// checked. An empty catalogue checks nothing.
func checkAgainstCatalogue(ruleType string, params map[string]*int64, catalogue []client.AlertType, diags *diag.Diagnostics) {
	if len(catalogue) == 0 {
		return
	}
	spec, ok := findType(catalogue, ruleType)
	if !ok {
		names := make([]string, 0, len(catalogue))
		for _, t := range catalogue {
			names = append(names, t.Type)
		}
		diags.AddAttributeError(path.Root("type"), "Unknown alert type",
			fmt.Sprintf("%q is not an alert type. The types are: %s. The pantechdynamics_alert_types data source lists them with their parameters.", ruleType, strings.Join(names, ", ")))
		return
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		v := params[k]
		var p *client.AlertParamSpec
		for i := range spec.Parameters {
			if spec.Parameters[i].Name == k {
				p = &spec.Parameters[i]
			}
		}
		at := path.Root("parameters").AtMapKey(k)
		switch {
		case p == nil && len(spec.Parameters) == 0:
			diags.AddAttributeError(at, "Unknown alert parameter", fmt.Sprintf("%s takes no parameters; remove %q.", ruleType, k))
		case p == nil:
			diags.AddAttributeError(at, "Unknown alert parameter", fmt.Sprintf("%q is not a parameter of %s. Its parameters are: %s.", k, ruleType, paramNames(spec)))
		case v != nil && (*v < p.Min || *v > p.Max):
			diags.AddAttributeError(at, "Alert parameter out of range", fmt.Sprintf("%s of %s must be between %d and %d, got %d.", k, ruleType, p.Min, p.Max, *v))
		}
	}
}

func paramNames(t client.AlertType) string {
	names := make([]string, 0, len(t.Parameters))
	for _, p := range t.Parameters {
		names = append(names, p.Name)
	}
	return strings.Join(names, ", ")
}

// resetDropped adds to req the default of each parameter the configuration
// no longer sets, where the rule does not already use it. It returns the
// parameters it could not reset, because the rule's type in the catalogue
// has no default for them.
func resetDropped(req *client.UpdateAlertRuleRequest, dropped []string, effective map[string]int64, spec client.AlertType, haveSpec bool) []string {
	var unreset []string
	for _, k := range dropped {
		var def *int64
		if haveSpec {
			for _, p := range spec.Parameters {
				if p.Name == k {
					d := p.Default
					def = &d
				}
			}
		}
		if def == nil {
			unreset = append(unreset, k)
			continue
		}
		if cur, ok := effective[k]; ok && cur == *def {
			continue
		}
		if req.Parameters == nil {
			req.Parameters = map[string]int64{}
		}
		req.Parameters[k] = *def
	}
	return unreset
}
