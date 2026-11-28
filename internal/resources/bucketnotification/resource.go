// Package bucketnotification implements the pantechdynamics_bucket_notification
// resource: object event notification rules on an object storage bucket.
package bucketnotification

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	bucketPrefix       = "bkt_"
	notificationPrefix = "bnt_"
	maxName            = 64
)

// notificationAPI is the part of the API client this resource needs.
type notificationAPI interface {
	CreateBucketNotification(ctx context.Context, bucketID string, req client.CreateBucketNotificationRequest) (*client.BucketNotification, error)
	ListBucketNotifications(ctx context.Context, bucketID string) ([]client.BucketNotification, error)
	UpdateBucketNotification(ctx context.Context, bucketID, notificationID string, req client.UpdateBucketNotificationRequest) (*client.BucketNotification, error)
	DeleteBucketNotification(ctx context.Context, bucketID, notificationID string) error
}

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// Resource manages one object event notification rule on a bucket.
type Resource struct {
	api notificationAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID         types.String `tfsdk:"id"`
	BucketID   types.String `tfsdk:"bucket_id"`
	Name       types.String `tfsdk:"name"`
	Events     types.Set    `tfsdk:"events"`
	Prefix     types.String `tfsdk:"prefix"`
	Suffix     types.String `tfsdk:"suffix"`
	TargetType types.String `tfsdk:"target_type"`
	TargetID   types.String `tfsdk:"target_id"`
	Enabled    types.Bool   `tfsdk:"enabled"`
	CreatedAt  types.String `tfsdk:"created_at"`
	UpdatedAt  types.String `tfsdk:"updated_at"`
}

// Metadata sets the type name: pantechdynamics_bucket_notification.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bucket_notification"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "Subscribes a webhook or function to object created or removed events in an object storage bucket. " +
			"Changing bucket_id, name, target_type, or target_id replaces the rule; events, prefix, suffix, and enabled change in place.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Identifier of the notification rule, starting with bnt_.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"bucket_id": schema.StringAttribute{
				Description:   "Identifier of the bucket, starting with bkt_. Changing it replaces the notification rule.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.IDPrefix("bucket", bucketPrefix)},
			},
			"name": schema.StringAttribute{
				Description:   "Name for the notification rule, unique within the bucket, at most 64 characters. Changing it replaces the notification rule.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.NameLength("bucket notification", maxName)},
			},
			"events": schema.SetAttribute{
				Description: "Object events that trigger delivery: \"object.created\", \"object.removed\", or both. Changes in place.",
				Required:    true,
				ElementType: types.StringType,
				Validators:  []validator.Set{eventsValidator{}},
			},
			"prefix": schema.StringAttribute{
				Description: "Optional object key prefix filter, such as \"uploads/\". Empty matches every key. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"suffix": schema.StringAttribute{
				Description: "Optional object key suffix filter, such as \".jpg\". Empty matches every key. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
			},
			"target_type": schema.StringAttribute{
				Description:   "Kind of destination that receives matching events: \"webhook\" or \"function\". Changing it replaces the notification rule.",
				Required:      true,
				PlanModifiers: replace,
				Validators:    []validator.String{resourcekit.OneOf(client.BucketNotificationTargetWebhook, client.BucketNotificationTargetFunction)},
			},
			"target_id": schema.StringAttribute{
				Description:   "Identifier of the target webhook or function. Changing it replaces the notification rule.",
				Required:      true,
				PlanModifiers: replace,
			},
			"enabled": schema.BoolAttribute{
				Description: "Whether the notification rule is active. Defaults to true. Changes in place.",
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
			},
			"created_at": schema.StringAttribute{
				Description:   "When the notification rule was created, in RFC 3339 UTC, to the second.",
				Computed:      true,
				PlanModifiers: keep,
			},
			"updated_at": schema.StringAttribute{
				Description: "When the notification rule was last updated, in RFC 3339 UTC, to the second.",
				Computed:    true,
			},
		},
	}
}

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(notificationAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// Create adds a notification rule to the bucket.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	events, diags := setStrings(ctx, plan.Events)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	enabled := plan.Enabled.ValueBool()
	created, err := r.api.CreateBucketNotification(ctx, plan.BucketID.ValueString(), client.CreateBucketNotificationRequest{
		Name:       plan.Name.ValueString(),
		Events:     events,
		Prefix:     plan.Prefix.ValueString(),
		Suffix:     plan.Suffix.ValueString(),
		TargetType: plan.TargetType.ValueString(),
		TargetID:   plan.TargetID.ValueString(),
		Enabled:    &enabled,
	})
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating bucket notification", err, attributeFor, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(ctx, created, &resp.Diagnostics))...)
}

// Read refreshes state from the bucket's notification list. A deleted bucket or
// notification rule is removed from state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	n, err := r.find(ctx, state.BucketID.ValueString(), state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error reading bucket notification", err, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(ctx, n, &resp.Diagnostics))...)
}

// Update changes events, prefix, suffix, and enabled in place.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var patch client.UpdateBucketNotificationRequest
	changed := false

	wantEvents, d := setStrings(ctx, plan.Events)
	resp.Diagnostics.Append(d...)
	hadEvents, d := setStrings(ctx, state.Events)
	resp.Diagnostics.Append(d...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !slices.Equal(wantEvents, hadEvents) {
		patch.Events, changed = &wantEvents, true
	}
	if !plan.Prefix.Equal(state.Prefix) {
		p := plan.Prefix.ValueString()
		patch.Prefix, changed = &p, true
	}
	if !plan.Suffix.Equal(state.Suffix) {
		s := plan.Suffix.ValueString()
		patch.Suffix, changed = &s, true
	}
	if !plan.Enabled.Equal(state.Enabled) {
		e := plan.Enabled.ValueBool()
		patch.Enabled, changed = &e, true
	}

	if !changed {
		resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
		return
	}

	updated, err := r.api.UpdateBucketNotification(ctx, state.BucketID.ValueString(), state.ID.ValueString(), patch)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating bucket notification", err, attributeFor, hints)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPIResponse(ctx, updated, &resp.Diagnostics))...)
}

// Delete removes the notification rule from the bucket. One already gone counts
// as success.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.api.DeleteBucketNotification(ctx, state.BucketID.ValueString(), state.ID.ValueString())
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error deleting bucket notification", err, hints)
	}
}

// ImportState adopts a notification rule as "<bucket_id>/<notification_id>".
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	bucketID, notifID, ok := strings.Cut(req.ID, "/")
	if !ok || bucketID == "" || notifID == "" || strings.Contains(notifID, "/") {
		resp.Diagnostics.AddError("Invalid import id",
			fmt.Sprintf("Expected \"<bucket_id>/<notification_id>\" (for example \"bkt_.../bnt_...\"), got %q.", req.ID))
		return
	}
	if !resourcekit.CheckID(&resp.Diagnostics, "bucket", bucketPrefix, bucketID) ||
		!resourcekit.CheckID(&resp.Diagnostics, "bucket notification", notificationPrefix, notifID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("bucket_id"), bucketID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), notifID)...)
}

func (r *Resource) find(ctx context.Context, bucketID, notifID string) (*client.BucketNotification, error) {
	rules, err := r.api.ListBucketNotifications(ctx, bucketID)
	if err != nil {
		return nil, err
	}
	for i := range rules {
		if rules[i].ID == notifID {
			return &rules[i], nil
		}
	}
	return nil, fmt.Errorf("bucket notification %s: %w", notifID, client.ErrNotFound)
}

func fromAPIResponse(ctx context.Context, n *client.BucketNotification, diags *diag.Diagnostics) model {
	events := n.Events
	if events == nil {
		events = []string{}
	}
	evSet, d := types.SetValueFrom(ctx, types.StringType, events)
	diags.Append(d...)
	return model{
		ID:         types.StringValue(n.ID),
		BucketID:   types.StringValue(n.BucketID),
		Name:       types.StringValue(n.Name),
		Events:     evSet,
		Prefix:     types.StringValue(n.Prefix),
		Suffix:     types.StringValue(n.Suffix),
		TargetType: types.StringValue(n.TargetType),
		TargetID:   types.StringValue(n.TargetID),
		Enabled:    types.BoolValue(n.Enabled),
		CreatedAt:  resourcekit.Timestamp(n.CreatedAt),
		UpdatedAt:  resourcekit.Timestamp(n.UpdatedAt),
	}
}

func setStrings(ctx context.Context, s types.Set) ([]string, diag.Diagnostics) {
	if s.IsNull() || s.IsUnknown() {
		return nil, nil
	}
	var out []string
	diags := s.ElementsAs(ctx, &out, false)
	slices.Sort(out)
	return out, diags
}

func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "bucket_id", "name", "events", "prefix", "suffix", "target_type", "target_id", "enabled":
		return path.Root(field), true
	}
	return path.Path{}, false
}

var hints = map[string]string{
	client.CodeObjectStorageNotEnabled: "Object storage is in closed beta and is not switched on for your organization. Ask support to join the beta.",
	client.CodeBucketNotFound:          "No bucket with this id exists in your organization.",
	"WEBHOOK_NOT_FOUND":                "No webhook with target_id exists in your organization. Create it first with pantechdynamics_webhook.",
	"FUNCTION_NOT_FOUND":               "No function with target_id exists in your organization.",
	"OBJECT_STORAGE_UNAVAILABLE":       "Object storage is not answering right now. Try again shortly.",
	"FORBIDDEN":                        "The API key's role may not manage bucket notifications. Use a key created by an owner or admin.",
	"INSUFFICIENT_SCOPE":               "Managing bucket notifications needs an API key with the write scope.",
	"INSUFFICIENT_DELETE_SCOPE":        "Deleting a bucket notification needs an API key with the delete scope.",
}

// eventsValidator requires at least one allowed event name.
type eventsValidator struct{}

func (eventsValidator) Description(context.Context) string {
	return "must contain at least one of: object.created, object.removed"
}

func (v eventsValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (eventsValidator) ValidateSet(_ context.Context, req validator.SetRequest, resp *validator.SetResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	elems := req.ConfigValue.Elements()
	if len(elems) == 0 {
		resp.Diagnostics.AddAttributeError(req.Path, "Empty events set",
			"Specify at least one event: \"object.created\" or \"object.removed\".")
		return
	}
	for _, e := range elems {
		s, ok := e.(types.String)
		if !ok || s.IsNull() || s.IsUnknown() {
			continue
		}
		v := s.ValueString()
		if v != client.BucketNotificationEventCreated && v != client.BucketNotificationEventRemoved {
			resp.Diagnostics.AddAttributeError(req.Path, "Invalid notification event",
				fmt.Sprintf("Expected \"object.created\" or \"object.removed\", got %q.", v))
		}
	}
}
