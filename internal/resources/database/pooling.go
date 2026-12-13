package database

import (
	"context"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

// configurePooling sends the plan's pooling settings and waits for the
// server to apply them. The database must be running.
func (r *Resource) configurePooling(ctx context.Context, id string, plan model) error {
	req := client.DatabasePoolingRequest{Enabled: plan.PoolingEnabled.ValueBool()}
	if !plan.PoolMode.IsNull() && !plan.PoolMode.IsUnknown() {
		req.PoolMode = plan.PoolMode.ValueString()
	}
	if !plan.PoolSize.IsNull() && !plan.PoolSize.IsUnknown() {
		req.PoolSize = plan.PoolSize.ValueInt64()
	}
	ref, err := r.api.ConfigureDatabasePooling(ctx, id, req)
	if err != nil {
		return err
	}
	return r.api.WaitForOperation(ctx, ref.OperationID, r.hasPooling(id, req))
}

// hasPooling reports whether the server runs what req asks for: the pooler
// confirmed (pooled_port set) with the asked mode and size, or no pooler.
func (r *Resource) hasPooling(id string, req client.DatabasePoolingRequest) client.DoneCheck {
	return func(ctx context.Context) (bool, error) {
		db, err := r.api.GetDatabase(ctx, id)
		if err != nil {
			return false, err
		}
		if db.ObservedState == client.DatabaseFailed {
			return false, failedError(db)
		}
		running := db.PooledPort != nil && *db.PooledPort > 0
		if !req.Enabled {
			return !running && !db.PoolingEnabled, nil
		}
		return running && db.PoolingEnabled &&
			(req.PoolMode == "" || db.PoolMode == req.PoolMode) &&
			(req.PoolSize == 0 || db.PoolSize == req.PoolSize), nil
	}
}

// poolingDiffers reports whether the plan asks for different pooling than
// the state holds: on or off, or, while on, another mode or pool size.
func poolingDiffers(plan, state model) bool {
	if plan.PoolingEnabled.IsUnknown() {
		return false
	}
	if !plan.PoolingEnabled.Equal(state.PoolingEnabled) {
		return true
	}
	if !plan.PoolingEnabled.ValueBool() {
		return false
	}
	modeChanged := !plan.PoolMode.IsUnknown() && !plan.PoolMode.IsNull() && !plan.PoolMode.Equal(state.PoolMode)
	sizeChanged := !plan.PoolSize.IsUnknown() && !plan.PoolSize.IsNull() && !plan.PoolSize.Equal(state.PoolSize)
	return modeChanged || sizeChanged
}
