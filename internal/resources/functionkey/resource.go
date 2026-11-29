// Package functionkey implements the pantechdynamics_function_key resource.
package functionkey

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

// keyAPI is the part of the API client this resource needs.
type keyAPI interface {
	CreateFunctionKey(ctx context.Context, functionID, name string) (*client.FunctionKeyWithSecret, error)
	ListFunctionKeys(ctx context.Context, functionID string) ([]client.FunctionKey, error)
	RevokeFunctionKey(ctx context.Context, functionID, keyID string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one key that callers send to a function whose auth is "key".
type Resource struct{ api keyAPI }

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID         types.String `tfsdk:"id"`
	FunctionID types.String `tfsdk:"function_id"`
	Name       types.String `tfsdk:"name"`
	Hint       types.String `tfsdk:"hint"`
	CreatedAt  types.String `tfsdk:"created_at"`
	Key        types.String `tfsdk:"key"`
}

// Metadata sets the resource type name: pantechdynamics_function_key.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_function_key"
}

var keyName = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,61}[a-z0-9])?$`)

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A function key: callers send it as \"Authorization: Bearer <key>\" or \"X-Function-Key: <key>\" to a function whose auth is \"key\". " +
			"The key is shown once, when it is created, and is kept in state as secret. Changing an argument replaces the key; destroying it revokes it at once.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Description: "Identifier of the key.", Computed: true, PlanModifiers: keep},
			"function_id": schema.StringAttribute{Description: "The function (fn_...).", Required: true, PlanModifiers: replace, Validators: []validator.String{resourcekit.IDPrefix("function", "fn_")}},
			"name": schema.StringAttribute{
				Description: "1 to 63 lowercase letters, digits and hyphens, starting with a letter, such as \"ci\".", Required: true, PlanModifiers: replace,
				Validators: []validator.String{nameValidator{}},
			},
			"hint":       schema.StringAttribute{Description: "The key's last characters, to tell keys apart.", Computed: true, PlanModifiers: keep},
			"created_at": schema.StringAttribute{Description: "When it was created, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep},
			"key": schema.StringAttribute{
				Description: "The key itself. The platform shows it only in the create response, so it exists only in Terraform state: treat the state as a secret. Null after an import.",
				Computed:    true, Sensitive: true, PlanModifiers: keep,
			},
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(keyAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create makes the key and saves it with its one-time secret.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	k, err := r.api.CreateFunctionKey(ctx, plan.FunctionID.ValueString(), plan.Name.ValueString())
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error creating function key", err, attributeFor)
		return
	}
	if k.Key == nil {
		resp.Diagnostics.AddWarning("Function key not returned",
			"The key "+k.ID+" was created, but the response that carried it was lost, so key is empty in state. Replace the resource to get a new key.")
	}
	m := fromAPI(plan.FunctionID.ValueString(), &k.FunctionKey, types.StringPointerValue(k.Key))
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Read finds the key among the function's keys; a revoked or missing key, or
// a deleted function, leaves state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	keys, err := r.api.ListFunctionKeys(ctx, state.FunctionID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading function key", err, nil)
		return
	}
	for i := range keys {
		if keys[i].ID == state.ID.ValueString() && keys[i].RevokedAt == nil {
			resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(state.FunctionID.ValueString(), &keys[i], state.Key))...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

// Update is never called: every argument replaces the key.
func (r *Resource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {}

// Delete revokes the key; one already gone counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.RevokeFunctionKey(ctx, state.FunctionID.ValueString(), state.ID.ValueString())
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error revoking function key", err, nil)
	}
}

// ImportState adopts a key as "<function_id>/<key_id>". Its secret stays null.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	fn, key, ok := strings.Cut(req.ID, "/")
	if !ok || !strings.HasPrefix(fn, "fn_") || key == "" {
		resp.Diagnostics.AddError("Invalid import id", "Import a function key as <function_id>/<key_id>, such as fn_abc/fnk_def.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("function_id"), fn)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), key)...)
}

func fromAPI(functionID string, k *client.FunctionKey, secret types.String) model {
	return model{
		ID: types.StringValue(k.ID), FunctionID: types.StringValue(functionID), Name: types.StringValue(k.Name),
		Hint: types.StringValue(k.Hint), CreatedAt: resourcekit.Timestamp(k.CreatedAt), Key: secret,
	}
}

func attributeFor(field string) (path.Path, bool) {
	if field == "name" {
		return path.Root("name"), true
	}
	return path.Path{}, false
}

type nameValidator struct{}

func (nameValidator) Description(context.Context) string {
	return "1 to 63 lowercase letters, digits and hyphens, starting with a letter"
}
func (v nameValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (nameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || keyName.MatchString(req.ConfigValue.ValueString()) {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Invalid key name", "Use 1 to 63 lowercase letters, digits and hyphens, starting with a letter.")
}
