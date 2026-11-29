package function

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	. "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit/kittest"
)

// fakeAPI is an in-memory functions API.
type fakeAPI struct {
	fns      map[string]client.Function
	versions map[string][]client.FunctionVersion
	// buildResult is the state the next deploy's version finishes in.
	buildResult string
	failure     string
	deploys     []client.DeployFunctionRequest
	zips        [][]byte
	updates     []client.UpdateFunctionRequest
	deleted     []string
}

func newFake() *fakeAPI {
	return &fakeAPI{fns: map[string]client.Function{}, versions: map[string][]client.FunctionVersion{}, buildResult: client.FunctionVersionReady}
}

func (f *fakeAPI) CreateFunction(_ context.Context, req client.CreateFunctionRequest) (*client.Function, error) {
	fn := client.Function{ID: "fn_1", Name: req.Name, ZoneID: req.ZoneID, Auth: req.Auth, MaxConcurrency: 10, URL: "https://k3j9.fn.pantechdynamics.com", State: "active", CreatedAt: at()}
	f.fns[fn.ID] = fn
	return &fn, nil
}

func (f *fakeAPI) GetFunction(_ context.Context, id string) (*client.Function, error) {
	fn, ok := f.fns[id]
	if !ok {
		return nil, client.ErrNotFound
	}
	return &fn, nil
}

func (f *fakeAPI) UpdateFunction(_ context.Context, id string, req client.UpdateFunctionRequest) (*client.Function, error) {
	f.updates = append(f.updates, req)
	fn := f.fns[id]
	if req.Auth != nil {
		fn.Auth = *req.Auth
	}
	if req.MaxConcurrency != nil {
		fn.MaxConcurrency = *req.MaxConcurrency
	}
	f.fns[id] = fn
	return &fn, nil
}

func (f *fakeAPI) DeleteFunction(_ context.Context, id string) error {
	if _, ok := f.fns[id]; !ok {
		return client.ErrNotFound
	}
	delete(f.fns, id)
	f.deleted = append(f.deleted, id)
	return nil
}

func (f *fakeAPI) WaitForFunctionGone(context.Context, string) error { return nil }

func (f *fakeAPI) deploy(id string, req client.DeployFunctionRequest) *client.FunctionDeployment {
	f.deploys = append(f.deploys, req)
	n := int64(len(f.versions[id]) + 1)
	handler := req.Handler
	if handler == "" {
		handler = map[string]string{"go1.25": "main.Handler", "python3.14": "main.handler"}[req.Runtime]
		if handler == "" {
			handler = "index.handler"
		}
	}
	v := client.FunctionVersion{ID: "fnv_" + req.Runtime, FunctionID: id, Number: n, Runtime: req.Runtime, Handler: handler, MemoryMiB: req.MemoryMiB,
		TimeoutSeconds: req.TimeoutSeconds, Environment: hideSecrets(req.Environment), CodeSHA256: "sha-" + req.Runtime, State: f.buildResult}
	if f.buildResult == client.FunctionVersionFailed {
		v.FailureReason = &f.failure
	} else {
		fn := f.fns[id]
		fn.ActiveVersion, fn.LatestVersion = n, n
		f.fns[id] = fn
	}
	f.versions[id] = append(f.versions[id], v)
	return &client.FunctionDeployment{OperationID: "op_1", Version: v}
}

func hideSecrets(env []client.FunctionEnvironmentVariable) []client.FunctionEnvironmentVariable {
	out := make([]client.FunctionEnvironmentVariable, len(env))
	for i, e := range env {
		if e.Secret {
			e.Value = ""
		}
		out[i] = e
	}
	return out
}

func (f *fakeAPI) DeployFunction(_ context.Context, id string, req client.DeployFunctionRequest) (*client.FunctionDeployment, error) {
	return f.deploy(id, req), nil
}

func (f *fakeAPI) DeployFunctionZip(_ context.Context, id string, req client.DeployFunctionRequest, zip []byte) (*client.FunctionDeployment, error) {
	f.zips = append(f.zips, zip)
	return f.deploy(id, req), nil
}

func (f *fakeAPI) WaitForFunctionVersion(ctx context.Context, id string, number int64) (*client.FunctionVersion, error) {
	return f.FunctionVersionByNumber(ctx, id, number)
}

func (f *fakeAPI) FunctionVersionByNumber(_ context.Context, id string, number int64) (*client.FunctionVersion, error) {
	for _, v := range f.versions[id] {
		if v.Number == number {
			return &v, nil
		}
	}
	return nil, client.ErrNotFound
}

func at() *time.Time { t := time.Date(2026, 11, 29, 9, 0, 0, 0, time.UTC); return &t }

func testSchema(t *testing.T) schema.Schema { return SchemaOf(t, New()) }

func strMap(kv ...string) tftypes.Value {
	vals := map[string]tftypes.Value{}
	for i := 0; i+1 < len(kv); i += 2 {
		vals[kv[i]] = Str(kv[i+1])
	}
	return tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, vals)
}

// base is a new function's configured values; over replaces some.
func base(over map[string]tftypes.Value) map[string]tftypes.Value {
	m := map[string]tftypes.Value{
		"name": Str("hello"), "zone_id": Str("af-abj-1"), "auth": Str("key"), "runtime": Str("nodejs24"),
		"memory_mib": Num(128), "timeout_seconds": Num(30), "source_code": Str("export const handler = () => 1"), "source_filename": Str("index.mjs"),
		"environment": strMap("API_URL", "https://x.example"), "secret_environment": strMap("TOKEN", "s3cret"),
	}
	for k, v := range over {
		m[k] = v
	}
	return m
}

// planNew is the plan of a new function: computed attributes unknown.
func planNew(s schema.Schema, over map[string]tftypes.Value) tfsdk.Plan {
	m := base(over)
	for _, k := range []string{"id", "url", "code_sha256", "created_at"} {
		m[k] = UnknownStr()
	}
	if _, ok := m["handler"]; !ok {
		m["handler"] = UnknownStr()
	}
	m["max_concurrency"] = Unknown(tftypes.Number)
	m["active_version"] = Unknown(tftypes.Number)
	return Plan(s, m)
}

func getModel(t *testing.T, st tfsdk.State) model {
	t.Helper()
	var m model
	if d := st.Get(Ctx, &m); d.HasError() {
		t.Fatalf("reading state: %v", d)
	}
	return m
}

func create(t *testing.T, api *fakeAPI, over map[string]tftypes.Value) *resource.CreateResponse {
	t.Helper()
	s := testSchema(t)
	resp := &resource.CreateResponse{State: EmptyState(s)}
	(&Resource{api: api}).Create(Ctx, resource.CreateRequest{Plan: planNew(s, over)}, resp)
	return resp
}

// Create makes the function, deploys its file with its variables (sorted,
// the secret marked), waits for the build, and saves what serves.
func TestCreateDeploysAndWaits(t *testing.T) {
	api := newFake()
	resp := create(t, api, nil)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(api.deploys) != 1 {
		t.Fatalf("deploys = %d", len(api.deploys))
	}
	d := api.deploys[0]
	if d.Source == nil || d.Source.Filename != "index.mjs" || d.Runtime != "nodejs24" || d.Handler != "" ||
		len(d.Environment) != 2 || d.Environment[0].Name != "API_URL" || d.Environment[1].Name != "TOKEN" || !d.Environment[1].Secret || d.Environment[1].Value != "s3cret" {
		t.Fatalf("deploy = %+v", d)
	}
	m := getModel(t, resp.State)
	if m.ID.ValueString() != "fn_1" || m.ActiveVersion.ValueInt64() != 1 || m.Handler.ValueString() != "index.handler" ||
		m.CodeSHA256.ValueString() != "sha-nodejs24" || m.URL.IsUnknown() || m.MaxConcurrency.ValueInt64() != 10 {
		t.Fatalf("state = %+v", m)
	}
}

// A failed first build is an error with the compiler's words, and the
// function is in state (so Terraform taints it rather than losing it).
func TestCreateBuildFailure(t *testing.T) {
	api := newFake()
	api.buildResult, api.failure = client.FunctionVersionFailed, "./handler.go:9:9: undefined: notDefined"
	resp := create(t, api, map[string]tftypes.Value{"runtime": Str("go1.25"), "source_filename": Str("handler.go"), "source_code": Str("package main")})
	if !resp.Diagnostics.HasError() || !strings.Contains(ErrorText(resp.Diagnostics), "undefined: notDefined") {
		t.Fatalf("diags = %v", resp.Diagnostics)
	}
	if IsRemoved(resp.State) || getModel(t, resp.State).ID.ValueString() != "fn_1" {
		t.Fatal("the created function must stay in state")
	}
}

// A zip deploy reads the file and sends it as the code.
func TestCreateFromZip(t *testing.T) {
	zip := filepath.Join(t.TempDir(), "f.zip")
	if err := os.WriteFile(zip, []byte("PK zip bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	api := newFake()
	resp := create(t, api, map[string]tftypes.Value{
		"source_code": tftypes.NewValue(tftypes.String, nil), "source_filename": tftypes.NewValue(tftypes.String, nil),
		"source_zip": Str(zip), "source_zip_hash": Str("abc="), "runtime": Str("python3.14"),
	})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(api.zips) != 1 || string(api.zips[0]) != "PK zip bytes" || api.deploys[0].Source != nil {
		t.Fatalf("zips %q deploy %+v", api.zips, api.deploys[0])
	}
	if getModel(t, resp.State).Handler.ValueString() != "main.handler" {
		t.Fatal("handler should be the runtime's default")
	}
}

// stateAfterCreate is a created function's state.
func stateAfterCreate(t *testing.T, api *fakeAPI) tfsdk.State {
	t.Helper()
	resp := create(t, api, nil)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	return resp.State
}

// planFrom is an update plan: the state's values with some config changed.
func planFrom(t *testing.T, st tfsdk.State, over map[string]tftypes.Value) tfsdk.Plan {
	t.Helper()
	var raw map[string]tftypes.Value
	if err := st.Raw.As(&raw); err != nil {
		t.Fatal(err)
	}
	// A copy: the map As fills is the state's own.
	vals := make(map[string]tftypes.Value, len(raw))
	for k, v := range raw {
		vals[k] = v
	}
	for k, v := range over {
		vals[k] = v
	}
	return tfsdk.Plan{Schema: st.Schema, Raw: tftypes.NewValue(st.Raw.Type(), vals)}
}

func update(t *testing.T, api *fakeAPI, st tfsdk.State, over map[string]tftypes.Value) *resource.UpdateResponse {
	t.Helper()
	resp := &resource.UpdateResponse{State: st}
	(&Resource{api: api}).Update(Ctx, resource.UpdateRequest{Plan: planFrom(t, st, over), State: st}, resp)
	return resp
}

// Changing who may call it changes it in place, with no build.
func TestUpdateAuthOnly(t *testing.T) {
	api := newFake()
	st := stateAfterCreate(t, api)
	resp := update(t, api, st, map[string]tftypes.Value{"auth": Str("public")})
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	if len(api.updates) != 1 || *api.updates[0].Auth != "public" || len(api.deploys) != 1 {
		t.Fatalf("updates %+v, deploys %d", api.updates, len(api.deploys))
	}
	if getModel(t, resp.State).Auth.ValueString() != "public" {
		t.Fatal("auth not saved")
	}
}

// New code builds a new version; a failed build keeps the old code in state,
// so the next apply tries again.
func TestUpdateCode(t *testing.T) {
	api := newFake()
	st := stateAfterCreate(t, api)
	resp := update(t, api, st, map[string]tftypes.Value{"source_code": Str("export const handler = () => 2")})
	if resp.Diagnostics.HasError() || len(api.deploys) != 2 || getModel(t, resp.State).ActiveVersion.ValueInt64() != 2 {
		t.Fatalf("diags %v deploys %d", resp.Diagnostics, len(api.deploys))
	}
	api.buildResult, api.failure = client.FunctionVersionFailed, "SyntaxError: Unexpected token"
	resp = update(t, api, resp.State, map[string]tftypes.Value{"source_code": Str("export const handler = (")})
	if !resp.Diagnostics.HasError() || !strings.Contains(ErrorText(resp.Diagnostics), "SyntaxError") {
		t.Fatalf("diags = %v", resp.Diagnostics)
	}
	m := getModel(t, resp.State)
	if m.SourceCode.ValueString() != "export const handler = () => 2" || m.ActiveVersion.ValueInt64() != 2 {
		t.Fatalf("after a failed build, state = %+v", m)
	}
}

// Read follows what serves: a runtime changed outside Terraform shows as
// drift, a secret removed outside drops out, and a deleted function leaves
// state.
func TestReadDriftAndGone(t *testing.T) {
	api := newFake()
	st := stateAfterCreate(t, api)
	v := &api.versions["fn_1"][0]
	v.Runtime = "nodejs22"
	v.Environment = []client.FunctionEnvironmentVariable{{Name: "API_URL", Value: "https://y.example"}}
	resp := &resource.ReadResponse{State: st}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: st}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	m := getModel(t, resp.State)
	plain, _ := stringMap(Ctx, m.Environment)
	secret, _ := stringMap(Ctx, m.SecretEnv)
	if m.Runtime.ValueString() != "nodejs22" || plain["API_URL"] != "https://y.example" || len(secret) != 0 {
		t.Fatalf("state = %+v %v %v", m, plain, secret)
	}

	delete(api.fns, "fn_1")
	resp = &resource.ReadResponse{State: st}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: st}, resp)
	if !IsRemoved(resp.State) {
		t.Fatal("a deleted function must leave state")
	}
}

// Secrets read back keep their values from state.
func TestReadKeepsSecretValues(t *testing.T) {
	api := newFake()
	st := stateAfterCreate(t, api)
	resp := &resource.ReadResponse{State: st}
	(&Resource{api: api}).Read(Ctx, resource.ReadRequest{State: st}, resp)
	secret, _ := stringMap(Ctx, getModel(t, resp.State).SecretEnv)
	if secret["TOKEN"] != "s3cret" {
		t.Fatalf("secret = %v", secret)
	}
}

func TestDelete(t *testing.T) {
	api := newFake()
	st := stateAfterCreate(t, api)
	resp := &resource.DeleteResponse{State: st}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: st}, resp)
	if resp.Diagnostics.HasError() || len(api.deleted) != 1 {
		t.Fatalf("diags %v deleted %v", resp.Diagnostics, api.deleted)
	}
	resp = &resource.DeleteResponse{State: st}
	(&Resource{api: api}).Delete(Ctx, resource.DeleteRequest{State: st}, resp)
	if resp.Diagnostics.HasError() {
		t.Fatal("deleting a deleted function must succeed")
	}
}

func TestValidateConfig(t *testing.T) {
	s := testSchema(t)
	null := tftypes.NewValue(tftypes.String, nil)
	tests := []struct {
		name string
		over map[string]tftypes.Value
		want string
	}{
		{"fine", nil, ""},
		{"both sources", map[string]tftypes.Value{"source_zip": Str("f.zip"), "source_zip_hash": Str("h")}, "Two sources"},
		{"no source", map[string]tftypes.Value{"source_code": null, "source_filename": null}, "No source"},
		{"no filename", map[string]tftypes.Value{"source_filename": null}, "Missing source_filename"},
		{"no zip hash", map[string]tftypes.Value{"source_code": null, "source_filename": null, "source_zip": Str("f.zip")}, "Missing source_zip_hash"},
		{"set twice", map[string]tftypes.Value{"environment": strMap("TOKEN", "a")}, "Variable set twice"},
		{"reserved name", map[string]tftypes.Value{"environment": strMap("PANTECH_X", "a")}, "Invalid variable name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp := &resource.ValidateConfigResponse{}
			cfg := tfsdk.Config{Schema: s, Raw: Object(s, base(tt.over))}
			(&Resource{}).ValidateConfig(Ctx, resource.ValidateConfigRequest{Config: cfg}, resp)
			got := ErrorText(resp.Diagnostics)
			if tt.want == "" && got != "" || tt.want != "" && !strings.Contains(got, tt.want) {
				t.Fatalf("errors = %q, want %q", got, tt.want)
			}
		})
	}
}

// The API's not-found is ErrNotFound, which Read and Delete rely on.
func TestFakeNotFound(t *testing.T) {
	if _, err := newFake().GetFunction(Ctx, "fn_x"); !errors.Is(err, client.ErrNotFound) {
		t.Fatal(err)
	}
}
