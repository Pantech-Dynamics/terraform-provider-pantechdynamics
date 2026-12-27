// Package function implements the pantechdynamics_function resource.
package function

import (
	"context"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// idPrefix is the prefix every function id carries.
const idPrefix = "fn_"

// Default waits: a Go build or a large zip of dependencies takes minutes.
const (
	defaultBuildTimeout  = 15 * time.Minute
	defaultDeleteTimeout = 5 * time.Minute
)

// functionAPI is the part of the API client this resource needs, defined here
// so tests can fake it.
type functionAPI interface {
	CreateFunction(ctx context.Context, req client.CreateFunctionRequest) (*client.Function, error)
	GetFunction(ctx context.Context, id string) (*client.Function, error)
	UpdateFunction(ctx context.Context, id string, req client.UpdateFunctionRequest) (*client.Function, error)
	DeleteFunction(ctx context.Context, id string) error
	WaitForFunctionGone(ctx context.Context, id string) error
	DeployFunction(ctx context.Context, id string, req client.DeployFunctionRequest) (*client.FunctionDeployment, error)
	DeployFunctionZip(ctx context.Context, id string, req client.DeployFunctionRequest, zip []byte) (*client.FunctionDeployment, error)
	WaitForFunctionVersion(ctx context.Context, id string, number int64) (*client.FunctionVersion, error)
	FunctionVersionByNumber(ctx context.Context, id string, number int64) (*client.FunctionVersion, error)
}

var (
	_ resource.Resource                   = &Resource{}
	_ resource.ResourceWithConfigure      = &Resource{}
	_ resource.ResourceWithImportState    = &Resource{}
	_ resource.ResourceWithValidateConfig = &Resource{}
)

// Resource manages one serverless function and the code it serves.
type Resource struct {
	api functionAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

// Metadata sets the resource type name: pantechdynamics_function.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_function"
}

var functionName = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Schema describes the attributes.
func (r *Resource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A serverless function: code that runs on each request to its own HTTPS URL, scales with traffic and costs nothing while idle. " +
			"Changing the code or its settings (runtime, handler, memory, timeout, variables) builds a new version and waits until it serves; the version that was serving keeps serving until then, and if the build fails. " +
			"name and zone_id replace the function (and its URL). auth and max_concurrency change in place without a build. " +
			"If the first build fails on create, the function is marked tainted and replaced on the next apply.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Identifier of the function, starting with fn_.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Description:   "1 to 63 lowercase letters, digits and hyphens, starting with a letter. Changing it replaces the function.",
				Required:      true,
				Validators:    []validator.String{nameValidator{}},
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"zone_id": schema.StringAttribute{
				Description:   "The zone it runs in, such as \"af-abj-1\". Changing it replaces the function.",
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"auth": schema.StringAttribute{
				Description: "Who may call its URL: \"key\" (callers send one of its pantechdynamics_function_key keys; the default) or \"public\" (anyone with the URL).",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("key"),
				Validators:  []validator.String{resourcekit.OneOf("key", "public")},
			},
			"max_concurrency": schema.Int64Attribute{
				Description:   "The most calls it runs at once, 1 to 50. Defaults to the platform's (10).",
				Optional:      true,
				Computed:      true,
				Validators:    []validator.Int64{resourcekit.IntBetween(1, 50)},
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"runtime": schema.StringAttribute{
				Description: "The language and version: " + strings.Join(client.FunctionRuntimes, ", ") + ". go1.25 is deprecated: it still deploys, but use go1.27 for Go.",
				Required:    true,
				Validators:  []validator.String{resourcekit.OneOf(client.FunctionRuntimes...)},
			},
			"handler": schema.StringAttribute{
				Description: "What is called: \"file.export\" for Node.js, Bun and PHP (default \"index.handler\") and Ruby (default \"handler.handler\"), " +
					"\"module.function\" for Python (default \"main.handler\"), or \"main.Name\" for Go (default \"main.Handler\"). Left out, the runtime's default.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{keepHandlerWhileRuntime{}},
			},
			"memory_mib": schema.Int64Attribute{
				Description: "Memory per instance: 128 (the default), 256, 512, 1024 or 2048 MiB.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(128),
				Validators:  []validator.Int64{memoryValidator{}},
			},
			"timeout_seconds": schema.Int64Attribute{
				Description: "How long one request may run, 1 to 900 seconds. Defaults to 30.",
				Optional:    true,
				Computed:    true,
				Default:     int64default.StaticInt64(30),
				Validators:  []validator.Int64{resourcekit.IntBetween(1, 900)},
			},
			"environment": schema.MapAttribute{
				Description: "Environment variables, by name. Names are letters, digits and underscores, not starting with a digit or PANTECH_; at most 4 KiB in all, secrets included.",
				Optional:    true,
				ElementType: types.StringType,
			},
			"secret_environment": schema.MapAttribute{
				Description: "Environment variables stored encrypted and never shown again, for API keys and passwords. The values are kept in Terraform state: treat the state as a secret. A name may not also be in environment.",
				Optional:    true,
				Sensitive:   true,
				ElementType: types.StringType,
			},
			"source_code": schema.StringAttribute{
				Description: "The code as one file, at most 256 KiB, named by source_filename. Set this or source_zip.",
				Optional:    true,
			},
			"source_filename": schema.StringAttribute{
				Description: "The file name of source_code, with no folders, such as \"index.mjs\", \"main.py\" or \"handler.go\". Required with source_code.",
				Optional:    true,
			},
			"source_zip": schema.StringAttribute{
				Description: "Path to a zip of the function's folder, at most 25 MiB (250 MiB unpacked); its dependency file (package.json, requirements.txt, go.mod, Gemfile or composer.json) is installed when it builds. Set this or source_code, with source_zip_hash.",
				Optional:    true,
			},
			"source_zip_hash": schema.StringAttribute{
				Description: "A hash of the zip's content, such as filebase64sha256(\"function.zip\"), so a changed zip builds a new version. Required with source_zip.",
				Optional:    true,
			},
			"url": schema.StringAttribute{
				Description:   "The function's HTTPS URL: `https://<name>-<project code>.fn.pantechdynamics.com`, or `default_url` when the name is too long for a readable one.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"default_url": schema.StringAttribute{
				Description:   "The function's other HTTPS URL, `https://<random>.fn.pantechdynamics.com`, which keeps working.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"active_version": schema.Int64Attribute{
				Description: "The version number serving, 0 before the first build succeeds.",
				Computed:    true,
			},
			"code_sha256": schema.StringAttribute{
				Description: "SHA-256 of the code the serving version was built from.",
				Computed:    true,
			},
			"created_at": schema.StringAttribute{
				Description:   "When the function was created, in RFC 3339 UTC, to the second.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		},
	}
}

// ValidateConfig checks what the schema cannot: one source, its companion
// attribute, and no variable named twice.
func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg model
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(validateSources(cfg)...)
	resp.Diagnostics.Append(validateVariables(ctx, cfg)...)
}

func validateSources(cfg model) diag.Diagnostics {
	var diags diag.Diagnostics
	code, zip := !cfg.SourceCode.IsNull(), !cfg.SourceZip.IsNull()
	if cfg.SourceCode.IsUnknown() || cfg.SourceZip.IsUnknown() {
		return diags
	}
	switch {
	case code && zip:
		diags.AddAttributeError(path.Root("source_zip"), "Two sources", "Set source_code or source_zip, not both.")
	case !code && !zip:
		diags.AddAttributeError(path.Root("source_code"), "No source", "Set source_code (one file) or source_zip (a zip of a folder).")
	case code && cfg.SourceFilename.IsNull():
		diags.AddAttributeError(path.Root("source_filename"), "Missing source_filename", "source_code needs source_filename, such as \"index.mjs\".")
	case zip && cfg.SourceZipHash.IsNull():
		diags.AddAttributeError(path.Root("source_zip_hash"), "Missing source_zip_hash", "source_zip needs source_zip_hash, such as filebase64sha256(\"function.zip\"), so a changed zip is deployed.")
	}
	if zip && !cfg.SourceFilename.IsNull() {
		diags.AddAttributeError(path.Root("source_filename"), "Unused source_filename", "source_filename goes with source_code; a zip has its own file names.")
	}
	return diags
}

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

func validateVariables(ctx context.Context, cfg model) diag.Diagnostics {
	var diags diag.Diagnostics
	plain, d := stringMap(ctx, cfg.Environment)
	diags.Append(d...)
	secret, d := stringMap(ctx, cfg.SecretEnv)
	diags.Append(d...)
	check := func(attr string, m map[string]string) {
		for k := range m {
			if !envName.MatchString(k) || strings.HasPrefix(strings.ToUpper(k), "PANTECH_") {
				diags.AddAttributeError(path.Root(attr), "Invalid variable name", k+": use letters, digits and underscores, not starting with a digit or PANTECH_.")
			}
		}
	}
	check("environment", plain)
	check("secret_environment", secret)
	for k := range secret {
		if _, ok := plain[k]; ok {
			diags.AddAttributeError(path.Root("secret_environment"), "Variable set twice", k+" is in both environment and secret_environment.")
		}
	}
	return diags
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(functionAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create adds the function, saves it at once (so a failed build never leaves
// it unknown to Terraform), then deploys its code and waits for the build.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, plan.Timeouts.Create, defaultBuildTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	f, err := r.api.CreateFunction(ctx, toCreateRequest(plan))
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating function", err, attributeFor, createHints)
		return
	}
	saved := withFunction(plan, f)
	saved.CodeSHA256 = types.StringNull()
	if plan.Handler.IsUnknown() {
		saved.Handler = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, saved)...)
	if resp.Diagnostics.HasError() {
		return
	}

	deployed, ok := r.deploy(ctx, saved, plan, &resp.Diagnostics)
	if !ok {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, deployed)...)
}

// Read refreshes state from the API. A function deleted outside Terraform is
// removed from state so the next plan creates it again.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	f, err := r.api.GetFunction(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading function", err, nil)
		return
	}
	m := withFunction(state, f)
	if f.ActiveVersion > 0 {
		v, err := r.api.FunctionVersionByNumber(ctx, f.ID, f.ActiveVersion)
		if err != nil && !errors.Is(err, client.ErrNotFound) {
			resourcekit.AddAPIError(&resp.Diagnostics, "Error reading the function's serving version", err, nil)
			return
		}
		if v != nil {
			var d diag.Diagnostics
			m, d = withVersion(ctx, m, v)
			resp.Diagnostics.Append(d...)
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update changes auth and concurrency in place, and builds a new version when
// the code or its settings changed. A failed build keeps the old code in
// state, so the next apply tries again.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, plan.Timeouts.Update, defaultBuildTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	current := state
	current.Timeouts = plan.Timeouts
	if body := toUpdateRequest(state, plan); body != nil {
		f, err := r.api.UpdateFunction(ctx, state.ID.ValueString(), *body)
		if err != nil {
			resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating function", err, attributeFor, updateHints)
			return
		}
		current = withFunction(current, f)
	}
	if !deployChanged(state, plan) {
		out := plan
		out.ID, out.URL, out.CreatedAt = current.ID, current.URL, current.CreatedAt
		out.Auth, out.MaxConcurrency = current.Auth, current.MaxConcurrency
		out.ActiveVersion, out.CodeSHA256, out.Handler = current.ActiveVersion, current.CodeSHA256, current.Handler
		resp.Diagnostics.Append(resp.State.Set(ctx, out)...)
		return
	}
	// Saved first: if the build fails, state still holds what is serving, plus
	// the auth and concurrency already changed.
	resp.Diagnostics.Append(resp.State.Set(ctx, current)...)
	if resp.Diagnostics.HasError() {
		return
	}
	deployed, ok := r.deploy(ctx, current, plan, &resp.Diagnostics)
	if !ok {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, deployed)...)
}

// deploy builds a version from plan's code and settings and waits for it. On
// success it returns base with the plan's deploy attributes and the version's
// facts; on failure it adds an error and returns false.
func (r *Resource) deploy(ctx context.Context, base, plan model, diags *diag.Diagnostics) (model, bool) {
	id := base.ID.ValueString()
	body, d := toDeployRequest(ctx, plan)
	diags.Append(d...)
	if diags.HasError() {
		return base, false
	}
	zip, err := readZip(plan)
	if err != nil {
		diags.AddAttributeError(path.Root("source_zip"), "Error reading the zip", err.Error())
		return base, false
	}
	var dep *client.FunctionDeployment
	if zip != nil {
		dep, err = r.api.DeployFunctionZip(ctx, id, body, zip)
	} else {
		dep, err = r.api.DeployFunction(ctx, id, body)
	}
	if err != nil {
		resourcekit.AddHintedAPIError(diags, "Error deploying function code", err, attributeFor, deployHints)
		return base, false
	}
	v, err := r.api.WaitForFunctionVersion(ctx, id, dep.Version.Number)
	if err != nil {
		resourcekit.AddWaitError(diags, "Error waiting for the function's build", "function", id, err)
		return base, false
	}
	if v.State == client.FunctionVersionFailed {
		reason := "the build did not finish"
		if v.FailureReason != nil && *v.FailureReason != "" {
			reason = *v.FailureReason
		}
		diags.AddError("Function build failed",
			"Version "+strconv.FormatInt(v.Number, 10)+" of "+base.Name.ValueString()+" failed to build, and the version that was serving still serves:\n\n"+reason)
		return base, false
	}
	out := base
	out.Runtime, out.MemoryMiB, out.TimeoutSeconds = plan.Runtime, plan.MemoryMiB, plan.TimeoutSeconds
	out.Environment, out.SecretEnv = plan.Environment, plan.SecretEnv
	out.SourceCode, out.SourceFilename, out.SourceZip, out.SourceZipHash = plan.SourceCode, plan.SourceFilename, plan.SourceZip, plan.SourceZipHash
	out.Handler = types.StringValue(v.Handler)
	out.CodeSHA256 = types.StringValue(v.CodeSHA256)
	out.ActiveVersion = types.Int64Value(v.Number)
	out.Timeouts = plan.Timeouts
	return out, true
}

// Delete deletes the function and waits until it is gone. One already gone
// counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, state.Timeouts.Delete, defaultDeleteTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()
	id := state.ID.ValueString()
	if err := r.api.DeleteFunction(ctx, id); err != nil {
		if errors.Is(err, client.ErrNotFound) {
			return
		}
		resourcekit.AddAPIError(&resp.Diagnostics, "Error deleting function", err, nil)
		return
	}
	if err := r.api.WaitForFunctionGone(ctx, id); err != nil {
		resourcekit.AddWaitError(&resp.Diagnostics, "Error waiting for the function to be deleted", "function", id, err)
	}
}

// ImportState adopts an existing function by id. Its code cannot be read back:
// set source_code or source_zip in the configuration, and the next apply
// deploys it as a new version.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, "function", idPrefix, req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// attributeFor maps the fields a 422 can name to schema attributes.
func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "name", "zone_id", "auth", "max_concurrency", "runtime", "handler", "memory_mib", "timeout_seconds":
		return path.Root(field), true
	case "environment":
		return path.Root("environment"), true
	case "source", "source.content", "code":
		return path.Root("source_code"), true
	case "source.filename":
		return path.Root("source_filename"), true
	default:
		return path.Path{}, false
	}
}

var (
	createHints = map[string]string{
		client.CodeFunctionNameTaken:    "A function with this name already exists in the zone. Pick another name, or import the existing one with terraform import.",
		client.CodeFunctionLimitReached: "Your organization has the most functions it may have. Delete one first.",
		"INSUFFICIENT_SCOPE":            "Managing functions needs an API key with the write scope.",
	}
	updateHints = map[string]string{
		"INSUFFICIENT_SCOPE": "Managing functions needs an API key with the write scope.",
	}
	deployHints = map[string]string{
		client.CodeFunctionCodeTooLarge: "The zip is over 25 MiB zipped or 250 MiB unpacked. Leave out what the function does not need, such as tests and build tools.",
		"INSUFFICIENT_SCOPE":            "Deploying needs an API key with the write scope.",
	}
)

// nameValidator checks the function name rule at plan time.
type nameValidator struct{}

func (nameValidator) Description(context.Context) string {
	return "1 to 63 lowercase letters, digits and hyphens, starting with a letter"
}
func (v nameValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (nameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || functionName.MatchString(req.ConfigValue.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid function name", "Use 1 to 63 lowercase letters, digits and hyphens, starting with a letter and not ending with a hyphen.")
}

// memoryValidator allows the sizes the platform offers.
type memoryValidator struct{}

func (memoryValidator) Description(context.Context) string {
	return "one of 128, 256, 512, 1024, 2048"
}
func (v memoryValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (memoryValidator) ValidateInt64(_ context.Context, req validator.Int64Request, resp *validator.Int64Response) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	switch req.ConfigValue.ValueInt64() {
	case 128, 256, 512, 1024, 2048:
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid memory_mib", "Use 128, 256, 512, 1024 or 2048.")
}

// keepHandlerWhileRuntime keeps the handler state holds when the config leaves
// it out and the runtime is unchanged; after a runtime change the new
// runtime's default applies, so it is left unknown.
type keepHandlerWhileRuntime struct{}

func (keepHandlerWhileRuntime) Description(context.Context) string {
	return "Keeps the default handler while the runtime is unchanged."
}
func (m keepHandlerWhileRuntime) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}
func (keepHandlerWhileRuntime) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if !req.ConfigValue.IsNull() || req.StateValue.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}
	var planRuntime, stateRuntime types.String
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("runtime"), &planRuntime)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("runtime"), &stateRuntime)...)
	if planRuntime.Equal(stateRuntime) {
		resp.PlanValue = req.StateValue
	}
}

// withTimeout applies the configured timeout, or fallback, to ctx.
func withTimeout(ctx context.Context, get resourcekit.Timeout, fallback time.Duration, diags *diag.Diagnostics) (context.Context, context.CancelFunc, bool) {
	d, timeoutDiags := get(ctx, fallback)
	diags.Append(timeoutDiags...)
	if diags.HasError() {
		return ctx, func() {}, false
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	return ctx, cancel, true
}
