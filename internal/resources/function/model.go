package function

import (
	"context"
	"fmt"
	"os"
	"sort"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// model maps the resource's attributes to Go. The function's own settings
// (name, zone, auth, concurrency) and its serving version's code and settings
// live together, because a function is useless without code.
type model struct {
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	ZoneID         types.String `tfsdk:"zone_id"`
	Auth           types.String `tfsdk:"auth"`
	MaxConcurrency types.Int64  `tfsdk:"max_concurrency"`

	Runtime        types.String `tfsdk:"runtime"`
	Handler        types.String `tfsdk:"handler"`
	MemoryMiB      types.Int64  `tfsdk:"memory_mib"`
	TimeoutSeconds types.Int64  `tfsdk:"timeout_seconds"`
	Environment    types.Map    `tfsdk:"environment"`
	SecretEnv      types.Map    `tfsdk:"secret_environment"`

	SourceCode     types.String `tfsdk:"source_code"`
	SourceFilename types.String `tfsdk:"source_filename"`
	SourceZip      types.String `tfsdk:"source_zip"`
	SourceZipHash  types.String `tfsdk:"source_zip_hash"`

	URL           types.String   `tfsdk:"url"`
	DefaultURL    types.String   `tfsdk:"default_url"`
	ActiveVersion types.Int64    `tfsdk:"active_version"`
	CodeSHA256    types.String   `tfsdk:"code_sha256"`
	CreatedAt     types.String   `tfsdk:"created_at"`
	Timeouts      timeouts.Value `tfsdk:"timeouts"`
}

// toCreateRequest is the function itself, before any code.
func toCreateRequest(plan model) client.CreateFunctionRequest {
	req := client.CreateFunctionRequest{Name: plan.Name.ValueString(), ZoneID: plan.ZoneID.ValueString(), Auth: plan.Auth.ValueString()}
	if !plan.MaxConcurrency.IsNull() && !plan.MaxConcurrency.IsUnknown() {
		req.MaxConcurrency = plan.MaxConcurrency.ValueInt64()
	}
	return req
}

// toUpdateRequest sends what changed of the function's own settings, or nil
// when nothing did.
func toUpdateRequest(state, plan model) *client.UpdateFunctionRequest {
	var req client.UpdateFunctionRequest
	changed := false
	if !plan.Auth.Equal(state.Auth) {
		v := plan.Auth.ValueString()
		req.Auth, changed = &v, true
	}
	if !plan.MaxConcurrency.IsUnknown() && !plan.MaxConcurrency.IsNull() && !plan.MaxConcurrency.Equal(state.MaxConcurrency) {
		v := plan.MaxConcurrency.ValueInt64()
		req.MaxConcurrency, changed = &v, true
	}
	if !changed {
		return nil
	}
	return &req
}

// deployChanged reports whether the plan's code or settings differ from what
// state says is serving: only then is a new version built.
func deployChanged(state, plan model) bool {
	return !plan.Runtime.Equal(state.Runtime) ||
		(!plan.Handler.IsUnknown() && !plan.Handler.Equal(state.Handler)) ||
		!plan.MemoryMiB.Equal(state.MemoryMiB) || !plan.TimeoutSeconds.Equal(state.TimeoutSeconds) ||
		!plan.Environment.Equal(state.Environment) || !plan.SecretEnv.Equal(state.SecretEnv) ||
		!plan.SourceCode.Equal(state.SourceCode) || !plan.SourceFilename.Equal(state.SourceFilename) ||
		!plan.SourceZip.Equal(state.SourceZip) || !plan.SourceZipHash.Equal(state.SourceZipHash)
}

// toDeployRequest is the plan's settings, and its one inline file when the
// code is not a zip. Variables are sorted by name so the request is stable.
func toDeployRequest(ctx context.Context, plan model) (client.DeployFunctionRequest, diag.Diagnostics) {
	var diags diag.Diagnostics
	plain, d := stringMap(ctx, plan.Environment)
	diags.Append(d...)
	secret, d := stringMap(ctx, plan.SecretEnv)
	diags.Append(d...)
	req := client.DeployFunctionRequest{
		Runtime:        plan.Runtime.ValueString(),
		MemoryMiB:      plan.MemoryMiB.ValueInt64(),
		TimeoutSeconds: plan.TimeoutSeconds.ValueInt64(),
		Environment:    environment(plain, secret),
	}
	if !plan.Handler.IsNull() && !plan.Handler.IsUnknown() {
		req.Handler = plan.Handler.ValueString()
	}
	if !plan.SourceCode.IsNull() {
		req.Source = &client.FunctionSource{Filename: plan.SourceFilename.ValueString(), Content: plan.SourceCode.ValueString()}
	}
	return req, diags
}

// readZip loads the zip the plan names; nil when the code is one inline file.
func readZip(plan model) ([]byte, error) {
	if plan.SourceZip.IsNull() {
		return nil, nil
	}
	b, err := os.ReadFile(plan.SourceZip.ValueString())
	if err != nil {
		return nil, fmt.Errorf("reading source_zip: %w", err)
	}
	if len(b) > client.FunctionZipMaxBytes {
		return nil, fmt.Errorf("source_zip is %d bytes; the most is 25 MiB", len(b))
	}
	return b, nil
}

func environment(plain, secret map[string]string) []client.FunctionEnvironmentVariable {
	out := make([]client.FunctionEnvironmentVariable, 0, len(plain)+len(secret))
	for k, v := range plain {
		out = append(out, client.FunctionEnvironmentVariable{Name: k, Value: v})
	}
	for k, v := range secret {
		out = append(out, client.FunctionEnvironmentVariable{Name: k, Value: v, Secret: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func stringMap(ctx context.Context, m types.Map) (map[string]string, diag.Diagnostics) {
	out := map[string]string{}
	if m.IsNull() || m.IsUnknown() {
		return out, nil
	}
	diags := m.ElementsAs(ctx, &out, false)
	return out, diags
}

// withFunction copies the function's own fields from the API into m.
func withFunction(m model, f *client.Function) model {
	m.ID = types.StringValue(f.ID)
	m.Name = types.StringValue(f.Name)
	m.ZoneID = types.StringValue(f.ZoneID)
	m.Auth = types.StringValue(f.Auth)
	m.MaxConcurrency = types.Int64Value(f.MaxConcurrency)
	m.URL = types.StringValue(f.URL)
	m.DefaultURL = types.StringValue(f.DefaultURL)
	m.ActiveVersion = types.Int64Value(f.ActiveVersion)
	m.CreatedAt = resourcekit.Timestamp(f.CreatedAt)
	return m
}

// withVersion copies what the serving version says into m: runtime, handler,
// memory, timeout and plain variables are read back, so a change made outside
// Terraform shows as drift. Secret values are never returned, so the secret
// map keeps state's values for the names the version still has; a secret
// removed outside Terraform drops out, and the next plan adds it again.
func withVersion(ctx context.Context, m model, v *client.FunctionVersion) (model, diag.Diagnostics) {
	var diags diag.Diagnostics
	m.Runtime = types.StringValue(v.Runtime)
	m.Handler = types.StringValue(v.Handler)
	m.MemoryMiB = types.Int64Value(v.MemoryMiB)
	m.TimeoutSeconds = types.Int64Value(v.TimeoutSeconds)
	m.CodeSHA256 = types.StringValue(v.CodeSHA256)

	known, d := stringMap(ctx, m.SecretEnv)
	diags.Append(d...)
	plain, secret := map[string]string{}, map[string]string{}
	for _, e := range v.Environment {
		if !e.Secret {
			plain[e.Name] = e.Value
			continue
		}
		if val, ok := known[e.Name]; ok {
			secret[e.Name] = val
		}
	}
	m.Environment, d = mapOrNull(ctx, m.Environment, plain)
	diags.Append(d...)
	m.SecretEnv, d = mapOrNull(ctx, m.SecretEnv, secret)
	diags.Append(d...)
	return m, diags
}

// mapOrNull keeps a null map null while the API has nothing, so a config that
// never set the attribute shows no diff.
func mapOrNull(ctx context.Context, prior types.Map, values map[string]string) (types.Map, diag.Diagnostics) {
	if prior.IsNull() && len(values) == 0 {
		return types.MapNull(types.StringType), nil
	}
	return types.MapValueFrom(ctx, types.StringType, values)
}
