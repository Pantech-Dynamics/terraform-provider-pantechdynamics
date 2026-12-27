// Package instance implements the pantechdynamics_instance resource.
package instance

import (
	"context"
	"errors"
	"fmt"
	"github.com/hashicorp/terraform-plugin-log/tflog"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework-timeouts/resource/timeouts"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

const (
	// idPrefix is the prefix every instance id carries.
	idPrefix = "vm_"

	// Provisioning took about 40 seconds on dev but the platform is not always
	// that quick, and delete took about 2.5 minutes.
	defaultCreateTimeout = 30 * time.Minute
	defaultUpdateTimeout = 10 * time.Minute
	defaultDeleteTimeout = 30 * time.Minute
)

// instanceAPI is the part of the API client this resource needs. It is defined
// here, by the consumer, so tests can fake it.
type instanceAPI interface {
	CreateInstance(ctx context.Context, req client.CreateInstanceRequest) (*client.InstanceOrderReference, error)
	GetInstance(ctx context.Context, id string) (*client.Instance, error)
	ListInstances(ctx context.Context) ([]client.Instance, error)
	ListImages(ctx context.Context) ([]client.Image, error)
	GetInstanceApp(ctx context.Context, id string) (*client.InstanceApp, error)
	RenameInstance(ctx context.Context, id, name string) (*client.OperationReference, error)
	StartInstance(ctx context.Context, id string) (*client.OperationReference, error)
	StopInstance(ctx context.Context, id string) (*client.OperationReference, error)
	ResizeInstance(ctx context.Context, id, planSlug string) (*client.OperationReference, error)
	ChangeInstanceSSHKey(ctx context.Context, id, sshKeyID string) (*client.OperationReference, error)
	ChangeInstanceSecurityGroup(ctx context.Context, id, securityGroupID string) (*client.OperationReference, error)
	AttachInstancePrivateNetwork(ctx context.Context, id string) (*client.OperationReference, error)
	DetachInstancePrivateNetwork(ctx context.Context, id string) (*client.OperationReference, error)
	DeleteInstance(ctx context.Context, id string) (*client.OperationReference, error)
	WaitForInstanceOrder(ctx context.Context, id string) (*client.InstanceOrder, error)
	WaitForOperation(ctx context.Context, id string, done client.DoneCheck) error
	WaitUntil(ctx context.Context, what string, done client.DoneCheck) error
}

var (
	_ resource.Resource                   = &Resource{}
	_ resource.ResourceWithConfigure      = &Resource{}
	_ resource.ResourceWithImportState    = &Resource{}
	_ resource.ResourceWithValidateConfig = &Resource{}
	_ resource.ResourceWithModifyPlan     = &Resource{}
)

// Resource manages one instance.
type Resource struct {
	api instanceAPI
}

// New is the factory the provider registers.
func New() resource.Resource {
	return &Resource{}
}

// Metadata sets the resource type name: pantechdynamics_instance.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_instance"
}

// Schema describes the attributes.
func (r *Resource) Schema(ctx context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "A virtual machine. Creating one places an order that is paid from account credit or the default card, so it costs money. The name, power state, plan (bigger only), SSH key and security group can be changed in place, and a plan, key or security group change restarts the instance. Changing the image, region, tags, user_data or app replaces the instance, which destroys its disk. It can start from a catalogue image (image_slug), one of your custom images (image_id), or a one-click app (app_slug), and run cloud-init user_data at its first boot.",
		Attributes: withAttributes(appSchemaAttributes(), map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Description:   "Identifier of the instance, starting with vm_.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				Description: "Name of the instance, which becomes its hostname: 1 to 63 letters, digits or hyphens, not starting or ending with a hyphen. Should be unique, because the API accepts a duplicate name and then fails the order. Can be changed in place.",
				Required:    true,
				Validators:  []validator.String{nameValidator{}},
			},
			"plan_slug": schema.StringAttribute{
				Description: "Plan to use, from the pantechdynamics_plans data source. Changing it to a bigger plan resizes the instance in place: it is stopped, resized, which takes several minutes, and restarted, and the disk grows with the plan. Instances only grow, so a smaller plan is refused. To move to a smaller one, replace the instance with `terraform apply -replace`, which destroys its disk.",
				Required:    true,
			},
			"image_slug": schema.StringAttribute{
				Description: "Operating system image to use, from the pantechdynamics_images data source, such as \"ubuntu-24-04\". Set exactly one of image_slug, image_id or app_slug (with app_slug, image_slug may also be set to the app's own image). " +
					"Left out, it is read back from the instance. Changing it replaces the instance.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"image_id": schema.StringAttribute{
				Description: "Instead of image_slug: an image's id, such as one of your custom images (cimg_..., from pantechdynamics_image). " +
					"A custom image launches only in the region it was made in, needs a plan whose disk is at least its min_disk_gb, and keeps the minimums of the image it was made from. " +
					"Cannot be set with image_slug or app_slug. Left out, it is read back from the instance: for an instance from a custom image that is the catalogue image it was made from, and custom_image_id names the custom image. Changing it replaces the instance.",
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
				Validators: []validator.String{imageIDValidator{}},
			},
			"custom_image_id": schema.StringAttribute{
				Description:   "The custom image (cimg_...) the instance was launched from, or null.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"user_data": schema.StringAttribute{
				Description: "Cloud-init user data run once, on the instance's first boot: the text itself (not base64), at most 10 KiB, starting with #cloud-config, #! (a script), #cloud-boothook, ## template: jinja or Content-Type: multipart/mixed. " +
					"Use file() or templatefile() to keep it in its own file. It runs after Pantech's own first-boot setup and adds to it: it never replaces the SSH key, hostname or agent setup. Not for Windows images, and not with app_slug. " +
					"**It is sensitive:** the API keeps it encrypted only until the instance is set up, never logs it and never returns it, but Terraform keeps it in state, so treat the state as a secret and prefer fetching real secrets at boot over writing them here. " +
					"Changing it replaces the instance, which destroys its disk, because user data runs only at the first boot. Because the API never returns it, a change made outside Terraform is noticed only through user_data_present.",
				Optional:      true,
				Sensitive:     true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(userDataReplace, "Changing user_data replaces the instance.", "Changing user_data replaces the instance.")},
				Validators:    []validator.String{userDataValidator{}},
			},
			"user_data_present": schema.BoolAttribute{
				Description:   "Whether the instance was created (or last rebuilt) with user data, as the API reports. If it turns false while user_data is set, the instance was rebuilt outside Terraform and the next plan replaces it.",
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"encrypted": schema.BoolAttribute{
				Description:   "Whether the instance's disk, snapshots and backups are encrypted at rest, with a key of its own. Set true to create the encrypted version of image_slug (refused with ENCRYPTION_NOT_SUPPORTED when the image has none available to you), or name an encrypted image (encrypted = true in pantechdynamics_images) directly. An encrypted instance needs outbound access to Pantech's key servers at every boot. Left out, the image decides. Changing it replaces the instance.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown(), boolplanmodifier.RequiresReplace()},
			},
			"deletion_protection": schema.BoolAttribute{
				Description:   "Whether deletion of the instance is refused. It is set by Pantech support, not through Terraform; while it is true, destroying the instance fails.",
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"ssh_key_id": schema.StringAttribute{
				Description: "Id of the SSH key to install, from pantechdynamics_ssh_key. Required to create an instance: images have no password login, so a plan without it fails. Changing it gives the instance the new key in place: it is restarted, about two minutes of downtime, and afterwards only the new key logs in (keys added on the server by hand keep working). A stopped instance is started for the change. The API does not report which key an instance holds, so Terraform cannot detect a change made outside it, and after an import it holds no value and is not compared. Removing it changes nothing on the instance.",
				Optional:    true,
			},
			"region": schema.StringAttribute{
				Description: "Region to create the instance in, for example af-abj. Defaults to the platform's default region. Changing it replaces the instance.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"security_group_id": schema.StringAttribute{
				Description:   "Id of the security group to use, from pantechdynamics_security_group. Defaults to the account's default group, which every such instance shares. It is empty for an instance in a VPC subnet, which has no security group. Changing it updates the instance in place, but the platform only accepts the change on a stopped instance, so the instance is stopped, switched, and started again if it should be running.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"subnet_id": schema.StringAttribute{
				Description: "Id of the VPC subnet to place the instance in, from pantechdynamics_subnet. A VPC instance has only a private address: attach a pantechdynamics_public_ip to reach it from outside. It cannot use a security group, because the subnet's firewall rules apply instead. Omit it for a standard instance. Changing it replaces the instance.",
				Optional:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.RequiresReplace(),
				},
			},
			"network_id": schema.StringAttribute{
				Description: "Id of the VPC network the instance is in. It follows from subnet_id, so it is normally left unset. Changing it replaces the instance.",
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"tags": schema.MapAttribute{
				Description: "Free-form key and value labels. Changing them replaces the instance.",
				ElementType: types.StringType,
				Optional:    true,
				Computed:    true,
				PlanModifiers: []planmodifier.Map{
					mapplanmodifier.UseStateForUnknown(),
					mapplanmodifier.RequiresReplaceIfConfigured(),
				},
			},
			"desired_state": schema.StringAttribute{
				Description: "Whether the instance should be \"running\" or \"stopped\". Defaults to \"running\". Changing it starts or stops the instance in place. A stopped instance is billed for storage only. The provider never asks for a state the instance is already in, because the API fails that operation and leaves the instance failed.",
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(client.InstanceRunning),
				Validators:  []validator.String{oneOf{allowed: []string{client.InstanceRunning, client.InstanceStopped}}},
			},
			"observed_state": schema.StringAttribute{
				Description: "State of the instance as the platform sees it, for example \"running\".",
				Computed:    true,
			},
			"zone": schema.StringAttribute{
				Description:   "Zone the instance runs in, for example af-abj-1.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"public_ipv4": schema.StringAttribute{
				Description: "Public IPv4 address, or null when the instance has none.",
				Computed:    true,
			},
			"private_ipv4": schema.StringAttribute{
				Description: "IPv4 address of the instance on its network.",
				Computed:    true,
			},
			"private_network": schema.BoolAttribute{
				Description: "Whether the instance has a second network interface on its zone's private database network, so it can reach managed databases by their private address. Standard instances only (no subnet_id), in a zone that has the network. Changing it attaches or detaches the interface in place, without a restart, on a running or stopped instance. Omit it to leave the interface as it is. " +
					"The instance's security group must let in nothing from the private network's range (private_network_cidr of the zone's standard placement in pantechdynamics_region, 10.250.0.0/20 in af-abj-1 today), including through 0.0.0.0/0 or ICMP rules, because a group applies to every interface: the API refuses the attach with SECURITY_GROUP_ALLOWS_PRIVATE_NETWORK and names the rules to narrow, and while attached it refuses rule changes and group changes that would let the range in. " +
					"Inside the guest the interface stays down until configured: on Ubuntu add it to netplan with dhcp4: true and dhcp4-overrides {use-routes: false, use-dns: false}, then netplan apply.",
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"private_network_ip": schema.StringAttribute{
				Description:   "Address of the private database network interface once attached, or null. Allow it on a pantechdynamics_database as a /32 in access_rules.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{privateIPFollowsAttachment{}},
			},
			"dynamic_ip": schema.SingleNestedAttribute{
				Description: "Creation-time option that enables Dynamic IP (a rotating outbound public IPv4 address) as soon as the instance starts. " +
					"Requires a standard instance (no subnet_id or network_id), an image whose dynamic_ip_zones (pantechdynamics_image) include the zone the instance goes to, and an explicit security_group_id whose inbound rules exclude the zone's private network. " +
					"The upfront payment includes the schedule's surcharge: every_12_hours (+60%), daily (+50%), weekly (+40%), or monthly (+30%). " +
					"Changing or removing this attribute replaces the instance. To manage Dynamic IP independently or change its schedule in place without replacing the instance, use the pantechdynamics_dynamic_ip resource instead, and do not manage Dynamic IP for the same instance in both places.",
				Optional:      true,
				PlanModifiers: []planmodifier.Object{objectplanmodifier.RequiresReplace()},
				Attributes: map[string]schema.Attribute{
					"schedule": schema.StringAttribute{
						Description: "How often the outbound public address rotates: \"every_12_hours\", \"daily\", \"weekly\", or \"monthly\".",
						Required:    true,
						Validators: []validator.String{oneOf{allowed: []string{
							client.DynamicIPScheduleEvery12Hours,
							client.DynamicIPScheduleDaily,
							client.DynamicIPScheduleWeekly,
							client.DynamicIPScheduleMonthly,
						}}},
					},
					"connections": schema.StringAttribute{
						Description: "How open outbound connections behave on rotation: \"keep\" (default) lets open connections finish on the previous address; \"move\" switches them immediately.",
						Optional:    true,
						Computed:    true,
						Default:     stringdefault.StaticString(client.DynamicIPConnectionsKeep),
						Validators: []validator.String{oneOf{allowed: []string{
							client.DynamicIPConnectionsKeep,
							client.DynamicIPConnectionsMove,
						}}},
					},
				},
			},
			"created_at": schema.StringAttribute{
				Description:   "When the instance was created, in RFC 3339 UTC, to the second.",
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"updated_at": schema.StringAttribute{
				Description: "When the instance was last changed, in RFC 3339 UTC, to the second.",
				Computed:    true,
			},
			"timeouts": timeouts.Attributes(ctx, timeouts.Opts{Create: true, Update: true, Delete: true}),
		}),
	}
}

// withAttributes merges attribute maps into the first one.
func withAttributes(into map[string]schema.Attribute, more map[string]schema.Attribute) map[string]schema.Attribute {
	for k, v := range more {
		into[k] = v
	}
	return into
}

// replaceUnlessImported replaces the instance when the value differs from the
// state, but not when the state holds none. The API never reports the SSH key,
// so an imported instance has none in state, and replacing it for that would
// destroy a machine to fix a gap in our own data.
// sshKeyChanged reports a key to install: a new one where state held another.
// State holds none after an import, and then nothing is compared, so adopting
// an imported instance never restarts it; removing the key from the
// configuration changes nothing on the instance either.
func sshKeyChanged(state, plan types.String) bool {
	return !state.IsNull() && knownString(plan) != "" && !plan.Equal(state)
}

// Configure receives the API client built by the provider. Terraform calls it
// early with no data, so a nil ProviderData is normal and ignored.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	api, ok := req.ProviderData.(instanceAPI)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("Expected an API client, got %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	r.api = api
}

// Create places the order, saves the instance id straight away, then waits for
// the order and for the instance to run. Saving first means a timeout or a
// cancel cannot orphan an order that has already been paid for.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, plan.Timeouts.Create, defaultCreateTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	createReq, diags := toCreateRequest(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	placed, err := placeOrder(ctx, r.api, createReq)
	if err != nil {
		addCreateError(&resp.Diagnostics, err)
		return
	}
	id := placed.instanceID()
	resp.Diagnostics.Append(resp.State.Set(ctx, pendingModel(plan, id))...)

	if placed.Order != nil {
		if _, err := r.api.WaitForInstanceOrder(ctx, placed.Order.OrderID); err != nil {
			addWaitError(&resp.Diagnostics, "Error creating instance", id, err)
			return
		}
	}
	if err := r.api.WaitUntil(ctx, "instance "+id+" to run", r.isRunning(id)); err != nil {
		addWaitError(&resp.Diagnostics, "Error creating instance", id, err)
		return
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.PrivateNetwork.IsUnknown() && plan.PrivateNetwork.ValueBool() {
		if err := r.setPrivateNetwork(ctx, id, true); err != nil {
			addPrivateNetworkError(&resp.Diagnostics, "Error attaching the new instance to the private network", id, err)
			r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
			return
		}
		r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if plan.DesiredState.ValueString() != client.InstanceStopped {
		return
	}

	// An instance is always created running, so a requested stop comes after.
	if err := r.applyPower(ctx, id, client.InstanceStopped); err != nil {
		addWaitError(&resp.Diagnostics, "Error stopping the new instance", id, err)
		return
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
}

// Read refreshes state from the API. An instance that is gone, or reported as
// deleted, is removed from state so the next plan recreates it. A deleted
// instance stays readable with observed_state "deleted", unlike most resources.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	inst, err := r.api.GetInstance(ctx, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) || (err == nil && inst.ObservedState == client.InstanceDeleted) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		addAPIError(&resp.Diagnostics, "Error reading instance", err)
		return
	}

	r.keepConfiguredImage(ctx, state, inst)
	next, diags := fromAPIResponse(ctx, state, inst)
	resp.Diagnostics.Append(diags...)
	next.UserData = userDataAfterRead(state.UserData, inst)
	r.adoptImportedApp(ctx, req, resp, &next)
	if !next.AppSlug.IsNull() {
		next.App = r.readApp(ctx, inst.ID, state.App, &resp.Diagnostics)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, next)...)
}

// userDataAfterRead is the user_data to keep in state. The API never
// returns user data, only whether the instance has some, so user_data set in
// state while the instance reports none means it was rebuilt outside
// Terraform: state drops it, and the next plan shows the configured value as
// a change, which replaces the instance.
func userDataAfterRead(prev types.String, inst *client.Instance) types.String {
	if !prev.IsNull() && !prev.IsUnknown() && !inst.UserDataPresent {
		return types.StringNull()
	}
	return nullIfUnknown(prev)
}

// adoptImportedApp fills app_slug, once, on an instance brought in with
// terraform import, so a configuration naming its app does not replace it.
func (r *Resource) adoptImportedApp(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse, next *model) {
	if req.Private == nil || resp.Private == nil || !next.AppSlug.IsNull() {
		return
	}
	imported, _ := req.Private.GetKey(ctx, privateImported)
	checked, _ := req.Private.GetKey(ctx, privateAppChecked)
	if string(imported) != "true" || string(checked) == "true" {
		return
	}
	if a, ok := r.adoptApp(ctx, next.ID.ValueString()); ok {
		next.AppSlug = types.StringValue(a.AppSlug)
	}
	resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateAppChecked, []byte("true"))...)
}

// keepConfiguredImage keeps the image_slug the configuration names when the
// instance reports that image's encrypted variant: encrypted = true on a
// plain image creates the instance from the variant, which has a slug of its
// own, and reading that slug back would replace the instance on every plan.
// Any other difference is left as drift. A catalogue that cannot be read
// leaves the reported slug too.
func (r *Resource) keepConfiguredImage(ctx context.Context, prev model, inst *client.Instance) {
	configured := prev.ImageSlug.ValueString()
	if !inst.Encrypted || prev.ImageSlug.IsNull() || prev.ImageSlug.IsUnknown() || configured == "" || inst.ImageSlug == configured {
		return
	}
	images, err := r.api.ListImages(ctx)
	if err != nil {
		tflog.Warn(ctx, "could not read the image catalogue to compare image_slug", map[string]any{"error": err.Error()})
		return
	}
	for _, img := range images {
		if img.Slug == inst.ImageSlug && img.EncryptedVariantOf != nil && *img.EncryptedVariantOf == configured {
			inst.ImageSlug = configured
			return
		}
	}
}

// Update applies the in-place changes: private network, rename, security group,
// plan and power state. Every other change replaces the instance.
//
// The order saves downtime. A security group change needs the instance stopped
// and a resize needs it running, so a group change leaves it stopped, a resize
// starts it only because it must, and the last step brings it to the state the
// configuration asks for. State is refreshed after each step, so a step that
// succeeded is not lost if a later one fails.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel, ok := withTimeout(ctx, plan.Timeouts.Update, defaultUpdateTimeout, &resp.Diagnostics)
	if !ok {
		return
	}
	defer cancel()

	id := state.ID.ValueString()
	renamed := !plan.Name.Equal(state.Name)
	groupChanged := knownString(plan.SecurityGroupID) != "" && !plan.SecurityGroupID.Equal(state.SecurityGroupID)
	planChanged := !plan.PlanSlug.Equal(state.PlanSlug)
	keyChanged := sshKeyChanged(state.SSHKeyID, plan.SSHKeyID)
	powerChanged := !plan.DesiredState.Equal(state.DesiredState)
	wantNetwork := !plan.PrivateNetwork.IsNull() && !plan.PrivateNetwork.IsUnknown()
	attach := wantNetwork && plan.PrivateNetwork.ValueBool() && !state.PrivateNetwork.ValueBool()
	detach := wantNetwork && !plan.PrivateNetwork.ValueBool() && state.PrivateNetwork.ValueBool()

	// Detach first: while attached, the platform refuses a move to a group that
	// lets in the private range.
	if detach {
		if err := r.setPrivateNetwork(ctx, id, false); err != nil {
			addPrivateNetworkError(&resp.Diagnostics, "Error detaching the instance from the private network", id, err)
			r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
			return
		}
		r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if renamed {
		if !r.rename(ctx, id, plan, &resp.State, &resp.Diagnostics) {
			return
		}
	}
	if groupChanged {
		if err := r.changeSecurityGroup(ctx, id, plan.SecurityGroupID.ValueString()); err != nil {
			addUpdateError(&resp.Diagnostics, "Error changing the security group", id, err)
			r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
			return
		}
		r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	if planChanged {
		if err := r.resize(ctx, id, plan.PlanSlug.ValueString()); err != nil {
			addUpdateError(&resp.Diagnostics, "Error resizing the instance", id, err)
			r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
			return
		}
		r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	if keyChanged {
		if err := r.changeSSHKey(ctx, id, plan.SSHKeyID.ValueString()); err != nil {
			addUpdateError(&resp.Diagnostics, "Error changing the SSH key", id, err)
			r.refresh(ctx, state, id, &resp.State, &resp.Diagnostics)
			return
		}
		r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}

	// Attach last: a group change in the same apply may be what makes the group
	// acceptable for the private network.
	if attach {
		if err := r.setPrivateNetwork(ctx, id, true); err != nil {
			addPrivateNetworkError(&resp.Diagnostics, "Error attaching the instance to the private network", id, err)
			r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
			return
		}
	}

	// A group change, a resize or a key change moves the instance, so the power
	// state is checked again even when the configuration did not change it.
	if powerChanged || groupChanged || planChanged || keyChanged {
		if err := r.applyPower(ctx, id, plan.DesiredState.ValueString()); err != nil {
			addWaitError(&resp.Diagnostics, "Error changing the instance power state", id, err)
			r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
			return
		}
	}
	r.refresh(ctx, plan, id, &resp.State, &resp.Diagnostics)
}

// rename renames the instance and saves the result. It reports whether to go on.
func (r *Resource) rename(ctx context.Context, id string, plan model, state interface {
	Set(context.Context, any) diag.Diagnostics
}, diags *diag.Diagnostics) bool {
	ref, err := r.api.RenameInstance(ctx, id, plan.Name.ValueString())
	if err != nil {
		addAPIError(diags, "Error renaming instance", err)
		return false
	}
	if err := r.api.WaitForOperation(ctx, ref.OperationID, r.hasName(id, plan.Name.ValueString())); err != nil {
		addWaitError(diags, "Error renaming instance", id, err)
		return false
	}
	r.refresh(ctx, plan, id, state, diags)
	return !diags.HasError()
}

// Delete removes the instance and waits until it is gone. An instance that never
// existed, such as one whose order failed, counts as already deleted.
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
	ref, err := r.api.DeleteInstance(ctx, id)
	if errors.Is(err, client.ErrNotFound) {
		return
	}
	if err != nil {
		addDeleteError(&resp.Diagnostics, err)
		return
	}
	if err := r.api.WaitForOperation(ctx, ref.OperationID, r.isGone(id)); err != nil {
		addWaitError(&resp.Diagnostics, "Error deleting instance", id, err)
		return
	}
	// A one-click app instance in a VPC with a public IP answers with the
	// release of that address; the platform deletes the instance itself
	// about a minute later. Wait for it to be gone, so resources it sits in
	// (its subnet, its network) can be destroyed after it.
	if err := r.api.WaitUntil(ctx, "instance "+id+" to be deleted", r.isGone(id)); err != nil {
		addWaitError(&resp.Diagnostics, "Error deleting instance", id, err)
	}
}

// ImportState adopts an existing instance by id. A wrong id fails here with a
// clear message instead of a 404 afterwards.
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !strings.HasPrefix(req.ID, idPrefix) {
		resp.Diagnostics.AddError("Invalid instance id", fmt.Sprintf("Expected an id starting with %q, got %q.", idPrefix, req.ID))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	// user_data and app_settings were never in state; the marker lets a
	// configuration that names them adopt the instance instead of replacing it.
	if resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, privateImported, []byte("true"))...)
	}
}

// refresh reads the instance and writes it to state. After an accepted write the
// instance must exist, so a 404 here is an error, not a removal.
func (r *Resource) refresh(ctx context.Context, prev model, id string, state interface {
	Set(context.Context, any) diag.Diagnostics
}, diags *diag.Diagnostics) {
	inst, err := r.api.GetInstance(ctx, id)
	if err != nil {
		addAPIError(diags, "Error reading instance after the change", err)
		return
	}
	r.keepConfiguredImage(ctx, prev, inst)
	next, d := fromAPIResponse(ctx, prev, inst)
	diags.Append(d...)
	if !next.AppSlug.IsNull() {
		next.App = r.readApp(ctx, id, prev.App, diags)
	}
	diags.Append(state.Set(ctx, next)...)
}

// isRunning finishes a create when the instance runs. A failed instance ends the
// wait at once, with the reason the platform gave.
func (r *Resource) isRunning(id string) client.DoneCheck {
	return func(ctx context.Context) (bool, error) {
		inst, err := r.api.GetInstance(ctx, id)
		if errors.Is(err, client.ErrNotFound) {
			return false, nil // not visible yet
		}
		if err != nil {
			return false, err
		}
		if inst.ObservedState == client.InstanceFailed {
			return false, fmt.Errorf("instance %s failed%s", id, failureText(inst.Failure))
		}
		return inst.ObservedState == client.InstanceRunning, nil
	}
}

// hasName finishes a rename when the instance carries the new name.
func (r *Resource) hasName(id, want string) client.DoneCheck {
	return func(ctx context.Context) (bool, error) {
		inst, err := r.api.GetInstance(ctx, id)
		if err != nil {
			return false, err
		}
		return inst.Name == want, nil
	}
}

// isGone finishes a delete when the instance no longer exists. A deleted
// instance stays readable with observed_state "deleted", so both count.
func (r *Resource) isGone(id string) client.DoneCheck {
	return func(ctx context.Context) (bool, error) {
		inst, err := r.api.GetInstance(ctx, id)
		if errors.Is(err, client.ErrNotFound) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		return inst.ObservedState == client.InstanceDeleted, nil
	}
}

func failureText(f *client.InstanceFailure) string {
	if f == nil {
		return ""
	}
	return ": " + f.Code + ": " + f.Reason
}

// withTimeout applies the configured timeout, or the default, to ctx.
func withTimeout(ctx context.Context, get func(context.Context, time.Duration) (time.Duration, diag.Diagnostics), fallback time.Duration, diags *diag.Diagnostics) (context.Context, context.CancelFunc, bool) {
	d, timeoutDiags := get(ctx, fallback)
	diags.Append(timeoutDiags...)
	if diags.HasError() {
		return ctx, func() {}, false
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	return ctx, cancel, true
}
