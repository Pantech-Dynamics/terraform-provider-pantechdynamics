package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strconv"
	"time"
)

// Problem codes the functions endpoints return.
const (
	// CodeFunctionNotFound is the 404 for a function id that is not in the
	// organization. It counts as ErrNotFound.
	CodeFunctionNotFound = "FUNCTION_NOT_FOUND"
	// CodeFunctionNameTaken is the 409 for a name already used in the zone.
	CodeFunctionNameTaken = "FUNCTION_NAME_TAKEN"
	// CodeFunctionLimitReached is the 403 when the organization has the most
	// functions it may have.
	CodeFunctionLimitReached = "FUNCTION_LIMIT_REACHED"
	// CodeFunctionCodeTooLarge is the 413 for a zip over 25 MiB (250 MiB unpacked).
	CodeFunctionCodeTooLarge = "FUNCTION_CODE_TOO_LARGE"
)

// FunctionZipMaxBytes is the most a zipped deploy may be (250 MiB unpacked).
const FunctionZipMaxBytes = 25 << 20

// Function version states.
const (
	FunctionVersionBuilding = "building"
	FunctionVersionReady    = "ready"
	FunctionVersionFailed   = "failed"
)

// FunctionRuntimes lists every runtime a deploy may name: a language and its
// version.
var FunctionRuntimes = []string{"nodejs22", "nodejs24", "python3.12", "python3.13", "python3.14", "bun1.3", "go1.25", "go1.27", "ruby3.3", "php8.4"}

// Function is a serverless function: code that runs on each request to its own
// URL. Its code and settings are versions (FunctionVersion).
type Function struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	ZoneID         string     `json:"zone_id"`
	URL            string     `json:"url"`
	DefaultURL     string     `json:"default_url"`
	Auth           string     `json:"auth"`
	MaxConcurrency int64      `json:"max_concurrency"`
	LatestVersion  int64      `json:"latest_version"`
	ActiveVersion  int64      `json:"active_version"`
	State          string     `json:"state"`
	CreatedAt      *time.Time `json:"created_at"`
}

// CreateFunctionRequest adds a function, with no code yet.
type CreateFunctionRequest struct {
	Name           string `json:"name"`
	ZoneID         string `json:"zone_id"`
	Auth           string `json:"auth,omitempty"`
	MaxConcurrency int64  `json:"max_concurrency,omitempty"`
}

// UpdateFunctionRequest changes who may call a function and how many calls it
// runs at once. A nil field keeps its value.
type UpdateFunctionRequest struct {
	Auth           *string `json:"auth,omitempty"`
	MaxConcurrency *int64  `json:"max_concurrency,omitempty"`
}

// FunctionEnvironmentVariable is one environment variable of a version. A
// secret's value is never returned: it reads back as "".
type FunctionEnvironmentVariable struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Secret bool   `json:"secret"`
}

// FunctionVersion is one deploy of a function's code and settings.
type FunctionVersion struct {
	ID             string                        `json:"id"`
	FunctionID     string                        `json:"function_id"`
	Number         int64                         `json:"number"`
	Runtime        string                        `json:"runtime"`
	Handler        string                        `json:"handler"`
	MemoryMiB      int64                         `json:"memory_mib"`
	TimeoutSeconds int64                         `json:"timeout_seconds"`
	Environment    []FunctionEnvironmentVariable `json:"environment"`
	CodeSHA256     string                        `json:"code_sha256"`
	State          string                        `json:"state"`
	FailureReason  *string                       `json:"failure_reason"`
	Active         bool                          `json:"active"`
	CreatedAt      *time.Time                    `json:"created_at"`
	FinishedAt     *time.Time                    `json:"finished_at"`
}

// FunctionSource is one inline source file.
type FunctionSource struct {
	Filename string `json:"filename"`
	Content  string `json:"content"`
}

// DeployFunctionRequest is a deploy's settings. Source is set for one inline
// file and left nil for a zip, which travels as its own part.
type DeployFunctionRequest struct {
	Runtime        string                        `json:"runtime"`
	Handler        string                        `json:"handler,omitempty"`
	MemoryMiB      int64                         `json:"memory_mib,omitempty"`
	TimeoutSeconds int64                         `json:"timeout_seconds,omitempty"`
	Environment    []FunctionEnvironmentVariable `json:"environment,omitempty"`
	Source         *FunctionSource               `json:"source,omitempty"`
}

// FunctionDeployment is a deploy's answer: the new version, building.
type FunctionDeployment struct {
	OperationID string          `json:"operation_id"`
	Status      string          `json:"status"`
	Version     FunctionVersion `json:"version"`
}

// FunctionKey is a key callers send to a function that needs one. The secret
// itself is only in the create response (FunctionKeyWithSecret).
type FunctionKey struct {
	ID         string     `json:"id"`
	FunctionID string     `json:"function_id"`
	Name       string     `json:"name"`
	Hint       string     `json:"hint"`
	CreatedAt  *time.Time `json:"created_at"`
	RevokedAt  *time.Time `json:"revoked_at"`
}

// FunctionKeyWithSecret is the create response. Key is nil when the create was
// replayed on the same Idempotency-Key, because the backend shows it once.
type FunctionKeyWithSecret struct {
	FunctionKey
	Key *string `json:"key"`
}

// FunctionSchedule calls a function on a timetable.
type FunctionSchedule struct {
	ID          string          `json:"id"`
	FunctionID  string          `json:"function_id"`
	Expression  string          `json:"expression"`
	TimeZone    string          `json:"time_zone"`
	Description string          `json:"description"`
	Input       json.RawMessage `json:"input"`
	State       string          `json:"state"`
	NextRunAt   *time.Time      `json:"next_run_at"`
	LastRunAt   *time.Time      `json:"last_run_at"`
	CreatedAt   *time.Time      `json:"created_at"`
}

// CreateFunctionScheduleRequest adds a schedule.
type CreateFunctionScheduleRequest struct {
	Expression  string          `json:"expression"`
	TimeZone    string          `json:"time_zone,omitempty"`
	Description string          `json:"description,omitempty"`
	Input       json.RawMessage `json:"input,omitempty"`
}

// UpdateFunctionScheduleRequest changes a schedule. A nil field keeps its value.
type UpdateFunctionScheduleRequest struct {
	Expression  *string          `json:"expression,omitempty"`
	TimeZone    *string          `json:"time_zone,omitempty"`
	Description *string          `json:"description,omitempty"`
	Input       *json.RawMessage `json:"input,omitempty"`
	State       *string          `json:"state,omitempty"`
}

// CreateFunction adds a function with no code. The backend replays a create on
// the same Idempotency-Key, so it is retried on gateway errors.
func (c *Client) CreateFunction(ctx context.Context, req CreateFunctionRequest) (*Function, error) {
	var f Function
	if err := c.do(ctx, http.MethodPost, "/functions", req, &f, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating function: %w", err)
	}
	return &f, nil
}

// GetFunction returns one function. A deleted one, or one that does not exist,
// returns ErrNotFound.
func (c *Client) GetFunction(ctx context.Context, id string) (*Function, error) {
	var f Function
	if err := c.do(ctx, http.MethodGet, functionPath(id), nil, &f); err != nil {
		return nil, fmt.Errorf("getting function %s: %w", id, err)
	}
	if f.State == "deleted" {
		return nil, fmt.Errorf("getting function %s: %w", id, ErrNotFound)
	}
	return &f, nil
}

// ListFunctions returns every function of the organization that is not deleted.
func (c *Client) ListFunctions(ctx context.Context) ([]Function, error) {
	all, err := listAll[Function](ctx, c, "/functions")
	if err != nil {
		return nil, fmt.Errorf("listing functions: %w", err)
	}
	out := make([]Function, 0, len(all))
	for _, f := range all {
		if f.State != "deleted" {
			out = append(out, f)
		}
	}
	return out, nil
}

// UpdateFunction changes the fields set in req. Applying it twice changes
// nothing more, so it is retried on gateway errors.
func (c *Client) UpdateFunction(ctx context.Context, id string, req UpdateFunctionRequest) (*Function, error) {
	var f Function
	if err := c.do(ctx, http.MethodPatch, functionPath(id), req, &f, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating function %s: %w", id, err)
	}
	return &f, nil
}

// DeleteFunction starts deleting a function, its versions, keys and schedules
// (202). It returns ErrNotFound when the function is already gone. Callers that
// need it gone wait with WaitForFunctionGone.
func (c *Client) DeleteFunction(ctx context.Context, id string) error {
	if err := c.do(ctx, http.MethodDelete, functionPath(id), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting function %s: %w", id, err)
	}
	return nil
}

// WaitForFunctionGone polls until the function reads as deleted or not found.
func (c *Client) WaitForFunctionGone(ctx context.Context, id string) error {
	return c.WaitUntil(ctx, "function "+id+" to be deleted", func(ctx context.Context) (bool, error) {
		_, err := c.GetFunction(ctx, id)
		if errors.Is(err, ErrNotFound) {
			return true, nil
		}
		return false, err
	})
}

// DeployFunction builds a new version from one inline file (req.Source).
func (c *Client) DeployFunction(ctx context.Context, id string, req DeployFunctionRequest) (*FunctionDeployment, error) {
	var d FunctionDeployment
	if err := c.do(ctx, http.MethodPost, functionPath(id)+"/deploy", req, &d, replaySafe()); err != nil {
		return nil, fmt.Errorf("deploying function %s: %w", id, err)
	}
	return &d, nil
}

// DeployFunctionZip builds a new version from a zip of a folder: req (without
// Source) as the spec part, then the zip as the code part.
func (c *Client) DeployFunctionZip(ctx context.Context, id string, req DeployFunctionRequest, zip []byte) (*FunctionDeployment, error) {
	req.Source = nil
	body, contentType, err := deployMultipart(req, zip)
	if err != nil {
		return nil, fmt.Errorf("deploying function %s: %w", id, err)
	}
	var d FunctionDeployment
	if err := c.do(ctx, http.MethodPost, functionPath(id)+"/deploy", nil, &d, rawBody(body, contentType), replaySafe()); err != nil {
		return nil, fmt.Errorf("deploying function %s: %w", id, err)
	}
	return &d, nil
}

// deployMultipart is the zip deploy's body: a JSON spec part and a code part.
func deployMultipart(req DeployFunctionRequest, zip []byte) ([]byte, string, error) {
	spec, err := json.Marshal(req)
	if err != nil {
		return nil, "", fmt.Errorf("encoding deploy spec: %w", err)
	}
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="spec"`)
	h.Set("Content-Type", "application/json")
	part, err := w.CreatePart(h)
	if err != nil {
		return nil, "", err
	}
	if _, err := part.Write(spec); err != nil {
		return nil, "", err
	}
	h = textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="code"; filename="code.zip"`)
	h.Set("Content-Type", "application/zip")
	if part, err = w.CreatePart(h); err != nil {
		return nil, "", err
	}
	if _, err := part.Write(zip); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}

// ListFunctionVersions returns every version of a function, newest first.
func (c *Client) ListFunctionVersions(ctx context.Context, id string) ([]FunctionVersion, error) {
	vs, err := listAll[FunctionVersion](ctx, c, functionPath(id)+"/versions")
	if err != nil {
		return nil, fmt.Errorf("listing versions of function %s: %w", id, err)
	}
	return vs, nil
}

// FunctionVersionByNumber finds version number of a function, or ErrNotFound.
func (c *Client) FunctionVersionByNumber(ctx context.Context, id string, number int64) (*FunctionVersion, error) {
	vs, err := c.ListFunctionVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	for i := range vs {
		if vs[i].Number == number {
			return &vs[i], nil
		}
	}
	return nil, fmt.Errorf("version %d of function %s: %w", number, id, ErrNotFound)
}

// WaitForFunctionVersion polls until version number finishes building, and
// returns it, ready or failed. Callers set the deadline through ctx.
func (c *Client) WaitForFunctionVersion(ctx context.Context, id string, number int64) (*FunctionVersion, error) {
	var last *FunctionVersion
	err := c.WaitUntil(ctx, "version "+strconv.FormatInt(number, 10)+" of function "+id, func(ctx context.Context) (bool, error) {
		v, err := c.FunctionVersionByNumber(ctx, id, number)
		if err != nil {
			return false, err
		}
		last = v
		return v.State != FunctionVersionBuilding, nil
	})
	if err != nil {
		return nil, err
	}
	return last, nil
}

// CreateFunctionKey adds a key. Key in the answer is the secret, shown once.
func (c *Client) CreateFunctionKey(ctx context.Context, functionID, name string) (*FunctionKeyWithSecret, error) {
	var k FunctionKeyWithSecret
	body := struct {
		Name string `json:"name"`
	}{name}
	if err := c.do(ctx, http.MethodPost, functionPath(functionID)+"/keys", body, &k, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating key for function %s: %w", functionID, err)
	}
	return &k, nil
}

// ListFunctionKeys returns a function's keys, revoked ones included.
func (c *Client) ListFunctionKeys(ctx context.Context, functionID string) ([]FunctionKey, error) {
	ks, err := listAll[FunctionKey](ctx, c, functionPath(functionID)+"/keys")
	if err != nil {
		return nil, fmt.Errorf("listing keys of function %s: %w", functionID, err)
	}
	return ks, nil
}

// RevokeFunctionKey refuses a key from now on. It returns ErrNotFound when the
// key is not there.
func (c *Client) RevokeFunctionKey(ctx context.Context, functionID, keyID string) error {
	if err := c.do(ctx, http.MethodDelete, functionPath(functionID)+"/keys/"+url.PathEscape(keyID), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("revoking key %s of function %s: %w", keyID, functionID, err)
	}
	return nil
}

// FunctionSecret is a secret every function of the organization gets as an
// environment variable. The API never returns its value: Digest is the
// value's SHA-256 in hex, which changes when the value does.
type FunctionSecret struct {
	Name      string     `json:"name"`
	Digest    string     `json:"digest"`
	UpdatedAt *time.Time `json:"updated_at"`
}

// SetFunctionSecret adds or replaces one secret and returns it. Functions get
// the value within about a minute, without a deploy.
func (c *Client) SetFunctionSecret(ctx context.Context, name, value string) (*FunctionSecret, error) {
	type secretValue struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	body := struct {
		Secrets []secretValue `json:"secrets"`
	}{[]secretValue{{name, value}}}
	var out struct {
		Data []FunctionSecret `json:"data"`
	}
	// Setting the same value again changes nothing, so a retry is safe.
	if err := c.do(ctx, http.MethodPut, "/function-secrets", body, &out, replaySafe()); err != nil {
		return nil, fmt.Errorf("setting function secret %s: %w", name, err)
	}
	for i := range out.Data {
		if out.Data[i].Name == name {
			return &out.Data[i], nil
		}
	}
	return nil, fmt.Errorf("setting function secret %s: the API's answer does not list it", name)
}

// GetFunctionSecret returns one secret, or ErrNotFound. The API has no
// single-secret read, so it lists the secrets and matches.
func (c *Client) GetFunctionSecret(ctx context.Context, name string) (*FunctionSecret, error) {
	all, err := listAll[FunctionSecret](ctx, c, "/function-secrets")
	if err != nil {
		return nil, fmt.Errorf("listing function secrets: %w", err)
	}
	for i := range all {
		if all[i].Name == name {
			return &all[i], nil
		}
	}
	return nil, ErrNotFound
}

// DeleteFunctionSecret removes a secret. It returns ErrNotFound when the
// secret is not there.
func (c *Client) DeleteFunctionSecret(ctx context.Context, name string) error {
	if err := c.do(ctx, http.MethodDelete, "/function-secrets/"+url.PathEscape(name), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting function secret %s: %w", name, err)
	}
	return nil
}

// CreateFunctionSchedule adds a schedule.
func (c *Client) CreateFunctionSchedule(ctx context.Context, functionID string, req CreateFunctionScheduleRequest) (*FunctionSchedule, error) {
	var s FunctionSchedule
	if err := c.do(ctx, http.MethodPost, functionPath(functionID)+"/schedules", req, &s, replaySafe()); err != nil {
		return nil, fmt.Errorf("creating schedule for function %s: %w", functionID, err)
	}
	return &s, nil
}

// GetFunctionSchedule returns one schedule, or ErrNotFound. The API has no
// single-schedule read, so it lists the function's schedules and matches.
func (c *Client) GetFunctionSchedule(ctx context.Context, functionID, scheduleID string) (*FunctionSchedule, error) {
	all, err := listAll[FunctionSchedule](ctx, c, functionPath(functionID)+"/schedules")
	if err != nil {
		return nil, fmt.Errorf("listing schedules of function %s: %w", functionID, err)
	}
	for i := range all {
		if all[i].ID == scheduleID {
			return &all[i], nil
		}
	}
	return nil, fmt.Errorf("schedule %s of function %s: %w", scheduleID, functionID, ErrNotFound)
}

// UpdateFunctionSchedule changes the fields set in req.
func (c *Client) UpdateFunctionSchedule(ctx context.Context, functionID, scheduleID string, req UpdateFunctionScheduleRequest) (*FunctionSchedule, error) {
	var s FunctionSchedule
	if err := c.do(ctx, http.MethodPatch, schedulePath(functionID, scheduleID), req, &s, replaySafe()); err != nil {
		return nil, fmt.Errorf("updating schedule %s of function %s: %w", scheduleID, functionID, err)
	}
	return &s, nil
}

// DeleteFunctionSchedule removes a schedule. It returns ErrNotFound when it is
// already gone.
func (c *Client) DeleteFunctionSchedule(ctx context.Context, functionID, scheduleID string) error {
	if err := c.do(ctx, http.MethodDelete, schedulePath(functionID, scheduleID), nil, nil, replaySafe()); err != nil {
		return fmt.Errorf("deleting schedule %s of function %s: %w", scheduleID, functionID, err)
	}
	return nil
}

// functionPath escapes the id so a malformed value cannot alter the URL path.
func functionPath(id string) string {
	return "/functions/" + url.PathEscape(id)
}

func schedulePath(functionID, scheduleID string) string {
	return functionPath(functionID) + "/schedules/" + url.PathEscape(scheduleID)
}
