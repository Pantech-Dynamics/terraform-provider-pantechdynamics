// Package functionsecret implements the pantechdynamics_function_secret resource.
package functionsecret

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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

// secretAPI is the part of the API client this resource needs.
type secretAPI interface {
	SetFunctionSecret(ctx context.Context, name, value string) (*client.FunctionSecret, error)
	GetFunctionSecret(ctx context.Context, name string) (*client.FunctionSecret, error)
	DeleteFunctionSecret(ctx context.Context, name string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one function secret: an environment variable every
// function of the organization gets, without a deploy.
type Resource struct{ api secretAPI }

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	Value     types.String `tfsdk:"value"`
	Digest    types.String `tfsdk:"digest"`
	UpdatedAt types.String `tfsdk:"updated_at"`
}

// Metadata sets the resource type name: pantechdynamics_function_secret.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_function_secret"
}

var secretName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A function secret: an environment variable every function of the organization gets, changed without a deploy " +
			"(running copies restart with the new value within about a minute). A function's own variable of the same name wins. " +
			"The value is stored encrypted and never returned by the API; Terraform keeps it in state as secret. " +
			"Changing the value updates it in place; changing the name replaces the secret.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Description: "The secret's name.", Computed: true, PlanModifiers: keep},
			"name": schema.StringAttribute{
				Description: "Letters, digits and underscores, not starting with a digit or PANTECH_ (the built-in variables), such as \"STRIPE_SECRET_KEY\".",
				Required:    true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Validators: []validator.String{nameValidator{}},
			},
			"value": schema.StringAttribute{
				Description: "The value, at most 4 KiB. A value changed outside Terraform shows as a change, and apply sets this one again.",
				Required:    true, Sensitive: true,
				Validators: []validator.String{valueValidator{}},
			},
			"digest":     schema.StringAttribute{Description: "The value's SHA-256 in hex, as the API reports it.", Computed: true},
			"updated_at": schema.StringAttribute{Description: "When the value last changed, in RFC 3339 UTC, to the second.", Computed: true},
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(secretAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create sets the secret.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.api.SetFunctionSecret(ctx, plan.Name.ValueString(), plan.Value.ValueString())
	if err != nil && ambiguous(err) {
		// The write may have landed before the answer was lost: adopt the
		// secret when it holds exactly the planned value.
		if got, gerr := r.api.GetFunctionSecret(ctx, plan.Name.ValueString()); gerr == nil && got.Digest == Digest(plan.Value.ValueString()) {
			s, err = got, nil
		}
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error setting function secret", err, attributeFor)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(s, plan.Value))...)
}

// ambiguous reports whether a failed write may still have been applied: a
// transport error or a 5xx, not a refusal the API answered with.
func ambiguous(err error) bool {
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		return apiErr.Status >= 500
	}
	return !errors.Is(err, client.ErrNotFound) && !errors.Is(err, client.ErrNoRoute)
}

// Read finds the secret. A missing secret leaves state; a value changed
// outside Terraform (its digest no longer matches state's value) nulls the
// value in state, so the next plan sets the configured value again. Null, not
// "", because "" is a value a secret may hold.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.api.GetFunctionSecret(ctx, state.Name.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading function secret", err, nil)
		return
	}
	value := state.Value
	if value.IsNull() || value.IsUnknown() || Digest(value.ValueString()) != s.Digest {
		value = types.StringNull()
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(s, value))...)
}

// Update sets the new value under the same name.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	s, err := r.api.SetFunctionSecret(ctx, plan.Name.ValueString(), plan.Value.ValueString())
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error setting function secret", err, attributeFor)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(s, plan.Value))...)
}

// Delete removes the secret; one already gone counts as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.api.DeleteFunctionSecret(ctx, state.Name.ValueString()); err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error deleting function secret", err, nil)
	}
}

// ImportState adopts a secret by its name. The API never returns a value, so
// the first plan after an import sets the configured value again.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !secretName.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import id", "Import a function secret by its name, such as STRIPE_SECRET_KEY.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// Digest is the SHA-256 of a value in hex, the way the API reports it.
func Digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func fromAPI(s *client.FunctionSecret, value types.String) model {
	return model{
		ID: types.StringValue(s.Name), Name: types.StringValue(s.Name), Value: value,
		Digest: types.StringValue(s.Digest), UpdatedAt: resourcekit.Timestamp(s.UpdatedAt),
	}
}

func attributeFor(field string) (path.Path, bool) {
	if field == "secrets" {
		return path.Root("value"), true
	}
	return path.Path{}, false
}

type nameValidator struct{}

func (nameValidator) Description(context.Context) string {
	return "letters, digits and underscores, not starting with a digit or PANTECH_"
}
func (v nameValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }
func (nameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	v := req.ConfigValue.ValueString()
	if !secretName.MatchString(v) || strings.HasPrefix(strings.ToUpper(v), "PANTECH_") {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid secret name",
			"Use letters, digits and underscores, not starting with a digit or PANTECH_ (the built-in variables).")
	}
}

type valueValidator struct{}

func (valueValidator) Description(context.Context) string { return "at most 4 KiB" }
func (v valueValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}
func (valueValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || len(req.ConfigValue.ValueString()) <= 4<<10 {
		return
	}
	resp.Diagnostics.AddAttributeError(req.Path, "Secret value too large", "A function secret's value may be at most 4 KiB.")
}
