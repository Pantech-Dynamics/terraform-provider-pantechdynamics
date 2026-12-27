// Package image implements the pantechdynamics_image resource: a custom
// image made from a stopped instance or a snapshot of an instance's main
// disk, to launch new instances from with image_id.
package image

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

const (
	idPrefix = "cimg_"
	kind     = "image"

	// Imaging copies a whole disk, so it is given longer than the VPC
	// resources' default.
	defaultCreateTimeout = 60 * time.Minute
	defaultDeleteTimeout = 15 * time.Minute

	maxNameLength        = 64
	maxDescriptionLength = 255
)

// imageAPI is the part of the API client this resource needs.
type imageAPI interface {
	CreateImage(ctx context.Context, req client.CreateImageRequest) (*client.OperationReference, error)
	GetImage(ctx context.Context, id string) (*client.Image, error)
	UpdateImage(ctx context.Context, id string, req client.UpdateImageRequest) (*client.Image, error)
	DeleteImage(ctx context.Context, id string) (*client.OperationReference, error)
	GetOperation(ctx context.Context, id string) (*client.Operation, error)
	WaitUntil(ctx context.Context, what string, done client.DoneCheck) error
}

var (
	_ resource.Resource                   = &Resource{}
	_ resource.ResourceWithConfigure      = &Resource{}
	_ resource.ResourceWithImportState    = &Resource{}
	_ resource.ResourceWithValidateConfig = &Resource{}
)

// Resource manages one custom image.
type Resource struct {
	api imageAPI
}

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

type model struct {
	ID               types.String   `tfsdk:"id"`
	Name             types.String   `tfsdk:"name"`
	Description      types.String   `tfsdk:"description"`
	SourceInstanceID types.String   `tfsdk:"source_instance_id"`
	SourceSnapshotID types.String   `tfsdk:"source_snapshot_id"`
	Status           types.String   `tfsdk:"status"`
	SizeBytes        types.Int64    `tfsdk:"size_bytes"`
	MinDiskGB        types.Int64    `tfsdk:"min_disk_gb"`
	SourceImageID    types.String   `tfsdk:"source_image_id"`
	Zones            types.List     `tfsdk:"zones"`
	CreatedAt        types.String   `tfsdk:"created_at"`
	Timeouts         timeouts.Value `tfsdk:"timeouts"`
}

// Metadata sets the type name: pantechdynamics_image.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_image"
}

// Schema describes the attributes.
func (r *Resource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A custom image: a copy of one of your servers' main disk, to launch identical new instances from (image_id on pantechdynamics_instance), instead of installing the same software on each. " +
			"Make it from a **stopped** instance (source_instance_id) or from a snapshot of an instance's main disk (source_snapshot_id). " +
			"Before imaging, remove secrets, SSH host keys you do not want shared, and machine-specific files from the server: every instance launched from the image gets a copy. A launched instance gets a fresh Pantech agent identity on its first boot. " +
			"The image is made in its source's region and launches instances only there. It is billed per GiB-month of its stored size (size_bytes) at the snapshot rate, from when it is available until it is destroyed. " +
			"Encrypted servers, Windows servers and copied servers cannot be imaged. An instance cannot be started while an image is being made from it. Your organization can hold up to 25 images. " +
			"Destroying the image does not affect instances launched from it. Available where custom images are enabled for your organization.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description: "Identifier of the image, starting with cimg_. Use it as image_id on pantechdynamics_instance.", Computed: true, PlanModifiers: keep,
			},
			"name": schema.StringAttribute{
				Description: "Name of the image: 1 to 64 characters, with no space at the start or end. Changed in place.",
				Required:    true,
				Validators:  []validator.String{nameValidator{}},
			},
			"description": schema.StringAttribute{
				Description: "What the image holds, such as \"Ubuntu 24.04 + nginx, hardened 2026-12\". At most 255 characters. Changed in place.",
				Optional:    true,
				Validators:  []validator.String{resourcekit.MaxLength(maxDescriptionLength)},
			},
			"source_instance_id": schema.StringAttribute{
				Description: "A stopped instance (vm_...) to image its main disk. Stop it first (desired_state = \"stopped\" on pantechdynamics_instance), or use source_snapshot_id to image a running server from a snapshot. Set exactly one of source_instance_id and source_snapshot_id. Changing it replaces the image.",
				Optional:    true, PlanModifiers: replace,
				Validators: []validator.String{resourcekit.IDPrefix("instance", "vm_")},
			},
			"source_snapshot_id": schema.StringAttribute{
				Description: "A snapshot (snap_...) of an instance's main disk, from pantechdynamics_snapshot. A snapshot of a volume or database is refused. Set exactly one of source_instance_id and source_snapshot_id. Changing it replaces the image.",
				Optional:    true, PlanModifiers: replace,
				Validators: []validator.String{resourcekit.IDPrefix("snapshot", "snap_")},
			},
			"status": schema.StringAttribute{
				Description: "\"creating\", \"available\" (instances can be launched from it), \"failed\" or \"deleting\". Apply waits until it is available.", Computed: true,
			},
			"size_bytes": schema.Int64Attribute{
				Description:   "The image's stored size in bytes, which is billed (per GiB-month, rounded up to whole GiB, at the snapshot rate).",
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"min_disk_gb": schema.Int64Attribute{
				Description:   "The smallest plan disk, in GB, the image fits on. An instance from it needs a plan with at least this disk.",
				Computed:      true,
				PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"source_image_id": schema.StringAttribute{
				Description: "The catalogue image the source ran. Its minimums and agent support apply to instances from this image.", Computed: true, PlanModifiers: keep,
			},
			"zones": schema.ListAttribute{
				Description:   "Zones instances can be launched from the image in: those of its source's region.",
				Computed:      true,
				ElementType:   types.StringType,
				PlanModifiers: []planmodifier.List{listplanmodifier.UseStateForUnknown()},
			},
			"created_at": schema.StringAttribute{
				Description: "When the image was requested, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep,
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Delete: true}),
		},
	}
}

// Configure receives the API client from the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(imageAPI)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = api
}

// ValidateConfig requires exactly one source.
func (r *Resource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var inst, snap types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("source_instance_id"), &inst)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("source_snapshot_id"), &snap)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if inst.IsNull() == snap.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("source_instance_id"), "Set exactly one image source",
			"An image is made from either a stopped instance (source_instance_id) or a snapshot of an instance's main disk (source_snapshot_id). Set one of them, not both.")
	}
}

// Create starts the image, saves its id at once, so a timeout cannot orphan
// a billed image, then waits until it is available.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, diags := plan.Timeouts.Create(ctx, defaultCreateTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()

	ref, err := r.api.CreateImage(ctx, toCreateRequest(plan))
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error creating image", err, attributeFor, createHints)
		return
	}
	id := ref.ResourceID
	resp.Diagnostics.Append(resp.State.Set(ctx, pendingModel(plan, id))...)
	if err := r.api.WaitUntil(ctx, "image "+id+" to be available", r.isAvailable(id, ref.OperationID)); err != nil {
		resourcekit.AddWaitError(&resp.Diagnostics, "Error creating image", kind, id, err)
		r.saveCurrent(ctx, plan, id, &resp.State, &resp.Diagnostics)
		return
	}
	r.saveCurrent(ctx, plan, id, &resp.State, &resp.Diagnostics)
}

// Read refreshes state. An image deleted outside Terraform is removed from
// state, so the next plan makes it again.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	img, err := r.api.GetImage(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading image", err, nil)
		return
	}
	m, diags := fromAPIResponse(ctx, state, img)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Update renames the image or changes its description.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := client.UpdateImageRequest{}
	if !plan.Name.Equal(state.Name) {
		v := plan.Name.ValueString()
		body.Name = &v
	}
	if !plan.Description.Equal(state.Description) {
		v := plan.Description.ValueString() // null clears it
		body.Description = &v
	}
	id := state.ID.ValueString()
	img, err := r.api.UpdateImage(ctx, id, body)
	if err != nil {
		resourcekit.AddHintedAPIError(&resp.Diagnostics, "Error updating image", err, attributeFor, createHints)
		return
	}
	m, diags := fromAPIResponse(ctx, plan, img)
	resp.Diagnostics.Append(diags...)
	resp.Diagnostics.Append(resp.State.Set(ctx, m)...)
}

// Delete deletes the image and waits until it is gone. An image still
// being made (after an interrupted create) cannot be deleted yet, so the
// delete first waits for it to settle.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	d, diags := state.Timeouts.Delete(ctx, defaultDeleteTimeout)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()

	id := state.ID.ValueString()
	_, err := r.api.DeleteImage(ctx, id)
	if client.HasCode(err, client.CodeImageStillCreating) {
		if werr := r.api.WaitUntil(ctx, "image "+id+" to finish creating", r.isSettled(id)); werr != nil {
			resourcekit.AddWaitError(&resp.Diagnostics, "Error deleting image", kind, id, werr)
			return
		}
		_, err = r.api.DeleteImage(ctx, id)
	}
	if errors.Is(err, client.ErrNotFound) {
		return
	}
	if err != nil {
		resourcekit.AddHintedError(&resp.Diagnostics, "Error deleting image", err, deleteHints)
		return
	}
	if err := r.api.WaitUntil(ctx, "image "+id+" to be deleted", r.isGone(id)); err != nil {
		resourcekit.AddWaitError(&resp.Diagnostics, "Error deleting image", kind, id, err)
	}
}

// ImportState adopts an image by id. Its source is read back.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !resourcekit.CheckID(&resp.Diagnostics, kind, idPrefix, req.ID) {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}

// saveCurrent reads the image and saves it; on a read error the pending
// state already saved stays.
func (r *Resource) saveCurrent(ctx context.Context, prev model, id string, state interface {
	Set(context.Context, any) diag.Diagnostics
}, diags *diag.Diagnostics) {
	img, err := r.api.GetImage(context.WithoutCancel(ctx), id)
	if err != nil {
		return
	}
	m, d := fromAPIResponse(ctx, prev, img)
	diags.Append(d...)
	diags.Append(state.Set(ctx, m)...)
}

// isAvailable ends the create wait when the image is available. A failed
// image ends it with the operation's failure code and reason.
func (r *Resource) isAvailable(id, opID string) client.DoneCheck {
	return func(ctx context.Context) (bool, error) {
		img, err := r.api.GetImage(ctx, id)
		if errors.Is(err, client.ErrNotFound) {
			return false, nil // not visible yet
		}
		if err != nil {
			return false, err
		}
		switch status(img) {
		case client.ImageAvailable:
			return true, nil
		case client.ImageFailed:
			if opID != "" {
				if op, oerr := r.api.GetOperation(ctx, opID); oerr == nil && op.Status == client.OperationFailed {
					return false, &client.OperationError{Operation: *op}
				}
			}
			return false, fmt.Errorf("image %s failed. Check that the source is a stopped, unencrypted Linux instance (or a snapshot of one's main disk), then destroy the failed image and apply again", id)
		}
		return false, nil
	}
}

// isSettled ends a wait once the image is no longer being created.
func (r *Resource) isSettled(id string) client.DoneCheck {
	return func(ctx context.Context) (bool, error) {
		img, err := r.api.GetImage(ctx, id)
		if errors.Is(err, client.ErrNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return status(img) != client.ImageCreating, nil
	}
}

// isGone ends the delete wait when the image is not found.
func (r *Resource) isGone(id string) client.DoneCheck {
	return func(ctx context.Context) (bool, error) {
		_, err := r.api.GetImage(ctx, id)
		if errors.Is(err, client.ErrNotFound) {
			return true, nil
		}
		return false, err
	}
}

func status(img *client.Image) string {
	if img.Status == nil {
		return ""
	}
	return *img.Status
}

func toCreateRequest(m model) client.CreateImageRequest {
	return client.CreateImageRequest{
		Name:        m.Name.ValueString(),
		Description: m.Description.ValueString(),
		Source:      client.ImageSource{InstanceID: m.SourceInstanceID.ValueString(), SnapshotID: m.SourceSnapshotID.ValueString()},
	}
}

// pendingModel is the state saved right after the create is accepted.
func pendingModel(plan model, id string) model {
	plan.ID = types.StringValue(id)
	plan.Status = types.StringValue(client.ImageCreating)
	plan.SizeBytes = types.Int64Null()
	plan.MinDiskGB = types.Int64Null()
	plan.SourceImageID = types.StringNull()
	plan.Zones = types.ListNull(types.StringType)
	plan.CreatedAt = types.StringNull()
	return plan
}

// fromAPIResponse builds the state. A null description in the
// configuration stays null when the API reports an empty one.
func fromAPIResponse(ctx context.Context, prev model, img *client.Image) (model, diag.Diagnostics) {
	zones, diags := types.ListValueFrom(ctx, types.StringType, nonNil(img.Zones))
	desc := types.StringPointerValue(img.Description)
	if desc.ValueString() == "" && (prev.Description.IsNull() || prev.Description.IsUnknown()) {
		desc = types.StringNull()
	}
	return model{
		ID:               types.StringValue(img.ID),
		Name:             types.StringValue(img.Name),
		Description:      desc,
		SourceInstanceID: types.StringPointerValue(img.SourceInstanceID),
		SourceSnapshotID: types.StringPointerValue(img.SourceSnapshotID),
		Status:           types.StringPointerValue(img.Status),
		SizeBytes:        types.Int64PointerValue(img.SizeBytes),
		MinDiskGB:        types.Int64PointerValue(img.MinDiskGB),
		SourceImageID:    types.StringPointerValue(img.SourceImageID),
		Zones:            zones,
		CreatedAt:        resourcekit.Timestamp(img.CreatedAt),
		Timeouts:         prev.Timeouts,
	}, diags
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// attributeFor maps the fields a 422 can name to schema attributes.
func attributeFor(field string) (path.Path, bool) {
	switch field {
	case "name", "description":
		return path.Root(field), true
	case "source.instance_id":
		return path.Root("source_instance_id"), true
	case "source.snapshot_id":
		return path.Root("source_snapshot_id"), true
	default:
		return path.Path{}, false
	}
}

// Hints for the refusals a user can act on.
var (
	createHints = map[string]string{
		client.CodeCustomImagesNotEnabled: "Custom images are not enabled for your organization yet. Contact Pantech support to request access.",
		"IMAGE_LIMIT_REACHED":             "Your organization holds its limit of custom images (25). Destroy an image you no longer need, or contact support.",
		"IMAGE_SOURCE_NOT_STOPPED":        "The source instance is running. Set desired_state = \"stopped\" on it and apply, or image a snapshot of it with source_snapshot_id instead.",
		"IMAGE_SOURCE_NOT_READY":          "The server or snapshot is still being created or changed. Wait for it to settle, then apply again.",
		"IMAGE_SOURCE_NOT_BOOTABLE":       "The snapshot is of a volume or database, not an instance's main disk. Take a snapshot of the instance itself.",
		"IMAGE_SOURCE_ENCRYPTED":          "Encrypted disks cannot be made into images. Image an unencrypted server.",
		"IMAGE_SOURCE_NOT_SUPPORTED":      "Windows servers and copied servers cannot be imaged yet.",
		"ACCOUNT_SUSPENDED":               "The organization is suspended or owes money, so nothing new that bills can be created until it is paid.",
		"RESOURCE_NOT_FOUND":              "The source instance or snapshot is not in your organization. Check the id.",
	}
	deleteHints = map[string]string{
		"INSUFFICIENT_DELETE_SCOPE": "Deleting an image needs an API key with the delete scope.",
		"FORBIDDEN":                 "This API key's member or scope may not delete images.",
	}
)

// nameValidator checks 1 to 64 characters with no space at either end.
type nameValidator struct{}

func (nameValidator) Description(context.Context) string {
	return "must be 1 to 64 characters with no space at the start or end"
}

func (v nameValidator) MarkdownDescription(ctx context.Context) string { return v.Description(ctx) }

func (nameValidator) ValidateString(_ context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() {
		return
	}
	s := req.ConfigValue.ValueString()
	if s == "" || len([]rune(s)) > maxNameLength || strings.TrimSpace(s) != s {
		resp.Diagnostics.AddAttributeError(req.Path, "Invalid image name",
			fmt.Sprintf("An image name is 1 to %d characters with no space at the start or end, got %q.", maxNameLength, s))
	}
}
