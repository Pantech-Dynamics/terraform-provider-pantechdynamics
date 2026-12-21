// Package databaseprivateendpoint implements the
// pantechdynamics_database_private_endpoint resource.
package databaseprivateendpoint

import (
	"context"
	"errors"
	"strings"
	"time"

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

// timeout bounds the wait for the endpoint: a few minutes in practice.
const timeout = 30 * time.Minute

// api is the part of the API client this resource needs.
type api interface {
	GetDatabasePrivateEndpoint(ctx context.Context, databaseID, id string) (*client.DatabasePrivateEndpoint, error)
	CreateDatabasePrivateEndpoint(ctx context.Context, databaseID, subnetID string) (*client.DatabasePrivateEndpoint, error)
	DeleteDatabasePrivateEndpoint(ctx context.Context, databaseID, id string) error
	WaitUntil(ctx context.Context, what string, done client.DoneCheck) error
}

// Resource manages one private endpoint of a database.
type Resource struct{ api api }

var (
	_ resource.Resource                = &Resource{}
	_ resource.ResourceWithConfigure   = &Resource{}
	_ resource.ResourceWithImportState = &Resource{}
)

// New is the factory the provider registers.
func New() resource.Resource { return &Resource{} }

// Configure receives the API client built by the provider.
func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	a, ok := req.ProviderData.(api)
	if !ok {
		resourcekit.ConfigureError(&resp.Diagnostics, req.ProviderData)
		return
	}
	r.api = a
}

type model struct {
	ID         types.String `tfsdk:"id"`
	DatabaseID types.String `tfsdk:"database_id"`
	SubnetID   types.String `tfsdk:"subnet_id"`
	Hostname   types.String `tfsdk:"hostname"`
	PrivateIP  types.String `tfsdk:"private_ip"`
	CreatedAt  types.String `tfsdk:"created_at"`
}

// Metadata sets the resource type name.
func (r *Resource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_private_endpoint"
}

// Schema describes the attributes.
func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	keep := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		Description: "A private address for a database in another of your VPCs. Only the database's port and its connection pooler's can be reached through it. " +
			"Billed by the hour as a server of the smallest plan without a public address, from when it is active until it is destroyed, also while the database is stopped. At most 5 per database, one per subnet. Changing an argument replaces it.",
		Attributes: map[string]schema.Attribute{
			"id":          schema.StringAttribute{Description: "Identifier of the endpoint (dbpe_...).", Computed: true, PlanModifiers: keep},
			"database_id": schema.StringAttribute{Description: "The database (db_...). It must be in a VPC subnet.", Required: true, PlanModifiers: replace, Validators: []validator.String{resourcekit.IDPrefix("database", "db_")}},
			"subnet_id":   schema.StringAttribute{Description: "An active subnet (snet_...) of another of your VPCs, in the database's zone.", Required: true, PlanModifiers: replace, Validators: []validator.String{resourcekit.IDPrefix("subnet", "snet_")}},
			"hostname":    schema.StringAttribute{Description: "The name applications in that VPC connect to. It is on the database's certificate.", Computed: true, PlanModifiers: keep},
			"private_ip":  schema.StringAttribute{Description: "Its address in the subnet. Use `hostname`: the address can change if the endpoint is rebuilt.", Computed: true},
			"created_at":  schema.StringAttribute{Description: "When it was created, in RFC 3339 UTC, to the second.", Computed: true, PlanModifiers: keep},
		},
	}
}

// Create adds the endpoint and waits until it can be connected to.
func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	db := plan.DatabaseID.ValueString()
	e, err := r.api.CreateDatabasePrivateEndpoint(ctx, db, plan.SubnetID.ValueString())
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error creating private endpoint", err, attributeFor)
		return
	}
	// Saved before the wait, so one that is slow to settle is not lost.
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(db, e))...)
	id := e.ID
	err = r.api.WaitUntil(ctx, "private endpoint "+id+" to be active", func(ctx context.Context) (bool, error) {
		got, err := r.api.GetDatabasePrivateEndpoint(ctx, db, id)
		if err != nil {
			return false, err
		}
		e = got
		if e.Status == "failed" {
			return false, errors.New("the private endpoint failed")
		}
		return e.Status == client.PrivateEndpointActive, nil
	})
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error waiting for private endpoint", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(db, e))...)
}

// Read refreshes the endpoint; a deleted one, or a deleted database, leaves
// state.
func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	db := state.DatabaseID.ValueString()
	e, err := r.api.GetDatabasePrivateEndpoint(ctx, db, state.ID.ValueString())
	if errors.Is(err, client.ErrNotFound) || err == nil && (e.Status == "deleting" || e.Status == "deleted") {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error reading private endpoint", err, nil)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, fromAPI(db, e))...)
}

// Update is never called: every argument replaces the endpoint.
func (r *Resource) Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse) {}

// Delete removes the endpoint and waits until its subnet is free of it, so
// the subnet can be destroyed in the same run.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	db, id := state.DatabaseID.ValueString(), state.ID.ValueString()
	err := r.api.DeleteDatabasePrivateEndpoint(ctx, db, id)
	if err == nil {
		err = r.api.WaitUntil(ctx, "private endpoint "+id+" to be deleted", func(ctx context.Context) (bool, error) {
			_, err := r.api.GetDatabasePrivateEndpoint(ctx, db, id)
			if errors.Is(err, client.ErrNotFound) {
				return true, nil
			}
			return false, err
		})
	}
	if err != nil && !errors.Is(err, client.ErrNotFound) {
		resourcekit.AddAPIError(&resp.Diagnostics, "Error deleting private endpoint", err, nil)
	}
}

// ImportState adopts an endpoint as "<database_id>/<endpoint_id>".
func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	db, id, ok := strings.Cut(req.ID, "/")
	if !ok || !strings.HasPrefix(db, "db_") || !strings.HasPrefix(id, "dbpe_") {
		resp.Diagnostics.AddError("Invalid import id", "Import a private endpoint as <database_id>/<endpoint_id>, such as db_abc/dbpe_def.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("database_id"), db)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

func fromAPI(databaseID string, e *client.DatabasePrivateEndpoint) model {
	return model{
		ID: types.StringValue(e.ID), DatabaseID: types.StringValue(databaseID), SubnetID: types.StringValue(e.SubnetID),
		Hostname: types.StringPointerValue(e.Hostname), PrivateIP: types.StringPointerValue(e.PrivateIP), CreatedAt: resourcekit.Timestamp(e.CreatedAt),
	}
}

func attributeFor(field string) (path.Path, bool) {
	if field == "subnet_id" {
		return path.Root("subnet_id"), true
	}
	return path.Path{}, false
}
