package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const functionJSON = `{"id":"fn_1","name":"hello","zone_id":"af-abj-1","url":"https://k3j9.fn.pantechdynamics.com","auth":"key","max_concurrency":10,"latest_version":0,"active_version":0,"state":"active","created_at":"2026-11-29T09:00:00Z"}`

func versionJSON(number int, state string, failure string) string {
	f := "null"
	if failure != "" {
		f = `"` + failure + `"`
	}
	return `{"id":"fnv_` + state + `","function_id":"fn_1","number":` + itoa(number) + `,"runtime":"go1.25","handler":"main.Handler","memory_mib":128,"timeout_seconds":30,"environment":[{"name":"A","value":"1","secret":false},{"name":"S","value":"","secret":true}],"code_sha256":"ab","state":"` + state + `","failure_reason":` + f + `,"active":` + boolStr(state == "ready") + `,"created_at":"2026-11-29T09:00:00Z","finished_at":null}`
}

func itoa(n int) string     { return strconv.Itoa(n) }
func boolStr(b bool) string { return strconv.FormatBool(b) }

func TestCreateAndGetFunction(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/functions":
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"name":"hello"`) || strings.Contains(string(body), "max_concurrency") {
				t.Errorf("create body = %s", body)
			}
			w.WriteHeader(201)
			_, _ = w.Write([]byte(strings.Replace(functionJSON, "}", `,"operation_id":"op_1"}`, 1)))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/functions/fn_1":
			_, _ = w.Write([]byte(functionJSON))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/functions/fn_gone":
			_, _ = w.Write([]byte(strings.Replace(functionJSON, `"state":"active"`, `"state":"deleted"`, 1)))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"status":404,"code":"FUNCTION_NOT_FOUND"}`))
		}
	})
	ctx := context.Background()
	f, err := c.CreateFunction(ctx, CreateFunctionRequest{Name: "hello", ZoneID: "af-abj-1"})
	if err != nil || f.ID != "fn_1" || f.URL == "" || f.CreatedAt == nil {
		t.Fatalf("create = %+v %v", f, err)
	}
	if _, err := c.GetFunction(ctx, "fn_1"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"fn_gone", "fn_none"} {
		if _, err := c.GetFunction(ctx, id); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: err = %v, want ErrNotFound", id, err)
		}
	}
}

// A zip deploy is multipart: the settings as a JSON "spec" part without
// source, then the zip as the "code" part.
func TestDeployFunctionZip(t *testing.T) {
	zip := []byte("PK\x03\x04 not really a zip")
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/functions/fn_1/deploy" || r.Header.Get("Idempotency-Key") == "" {
			t.Errorf("got %s %s", r.Method, r.URL.Path)
		}
		mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mt != "multipart/form-data" {
			t.Fatalf("content type %q: %v", r.Header.Get("Content-Type"), err)
		}
		mr := multipart.NewReader(r.Body, params["boundary"])
		spec, _ := mr.NextPart()
		specBody, _ := io.ReadAll(spec)
		var got map[string]any
		if spec.FormName() != "spec" || json.Unmarshal(specBody, &got) != nil || got["runtime"] != "go1.25" || got["source"] != nil {
			t.Errorf("spec part %q = %s", spec.FormName(), specBody)
		}
		code, _ := mr.NextPart()
		codeBody, _ := io.ReadAll(code)
		if code.FormName() != "code" || string(codeBody) != string(zip) {
			t.Errorf("code part %q = %q", code.FormName(), codeBody)
		}
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"operation_id":"op_1","status":"submitting","version":` + versionJSON(2, "building", "") + `}`))
	})
	d, err := c.DeployFunctionZip(context.Background(), "fn_1", DeployFunctionRequest{Runtime: "go1.25", Source: &FunctionSource{Filename: "x", Content: "y"}}, zip)
	if err != nil || d.Version.Number != 2 || d.Version.State != FunctionVersionBuilding {
		t.Fatalf("deploy = %+v %v", d, err)
	}
}

func TestDeployFunctionInline(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("Content-Type") != "application/json" || !strings.Contains(string(body), `"source":{"filename":"index.mjs","content":"x"}`) {
			t.Errorf("inline deploy %s: %s", r.Header.Get("Content-Type"), body)
		}
		w.WriteHeader(202)
		_, _ = w.Write([]byte(`{"operation_id":"op_1","status":"submitting","version":` + versionJSON(1, "building", "") + `}`))
	})
	if _, err := c.DeployFunction(context.Background(), "fn_1", DeployFunctionRequest{Runtime: "nodejs24", Source: &FunctionSource{Filename: "index.mjs", Content: "x"}}); err != nil {
		t.Fatal(err)
	}
}

// The wait returns the version once it is no longer building, ready or failed.
func TestWaitForFunctionVersion(t *testing.T) {
	for _, final := range []struct{ state, failure string }{{"ready", ""}, {"failed", "undefined: notDefined"}} {
		var calls atomic.Int32
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			state, failure := "building", ""
			if calls.Add(1) > 1 {
				state, failure = final.state, final.failure
			}
			_, _ = w.Write([]byte(`{"data":[` + versionJSON(2, state, failure) + `,` + versionJSON(1, "ready", "") + `],"next_cursor":null}`))
		})
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		v, err := c.WaitForFunctionVersion(ctx, "fn_1", 2)
		cancel()
		if err != nil || v.State != final.state || derefString(v.FailureReason) != final.failure || len(v.Environment) != 2 {
			t.Fatalf("%s: %+v %v", final.state, v, err)
		}
	}
}

func TestFunctionScheduleLookupAndKeys(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/functions/fn_1/schedules":
			_, _ = w.Write([]byte(`{"data":[{"id":"fns_1","function_id":"fn_1","expression":"*/5 * * * *","time_zone":"UTC","description":"","input":{"a":1},"state":"active","next_run_at":null,"last_run_at":null,"created_at":"2026-11-29T09:00:00Z"}],"next_cursor":null}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/functions/fn_1/keys":
			w.WriteHeader(201)
			_, _ = w.Write([]byte(`{"id":"fnk_1","function_id":"fn_1","name":"ci","hint":"abcd","created_at":"2026-11-29T09:00:00Z","revoked_at":null,"key":"pfk_secret"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/functions/fn_1/keys/fnk_1":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"status":404,"code":"FUNCTION_SCHEDULE_NOT_FOUND"}`))
		}
	})
	ctx := context.Background()
	s, err := c.GetFunctionSchedule(ctx, "fn_1", "fns_1")
	if err != nil || s.Expression != "*/5 * * * *" || string(s.Input) != `{"a":1}` {
		t.Fatalf("schedule = %+v %v", s, err)
	}
	if _, err := c.GetFunctionSchedule(ctx, "fn_1", "fns_other"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing schedule: %v", err)
	}
	if err := c.DeleteFunctionSchedule(ctx, "fn_1", "fns_gone"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("FUNCTION_SCHEDULE_NOT_FOUND should be ErrNotFound: %v", err)
	}
	k, err := c.CreateFunctionKey(ctx, "fn_1", "ci")
	if err != nil || derefString(k.Key) != "pfk_secret" || k.Hint != "abcd" {
		t.Fatalf("key = %+v %v", k, err)
	}
	if err := c.RevokeFunctionKey(ctx, "fn_1", "fnk_1"); err != nil {
		t.Fatal(err)
	}
}

func TestFunctionSecrets(t *testing.T) {
	list := `{"data":[{"name":"STRIPE_KEY","digest":"ab","updated_at":"2026-11-30T09:00:00Z"}]}`
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/v1/function-secrets":
			body, _ := io.ReadAll(r.Body)
			if string(body) != `{"secrets":[{"name":"STRIPE_KEY","value":"sk_live"}]}` || r.Header.Get("Idempotency-Key") == "" {
				t.Errorf("set body = %s", body)
			}
			_, _ = w.Write([]byte(list))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/function-secrets":
			_, _ = w.Write([]byte(list))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/function-secrets/STRIPE_KEY":
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
			_, _ = w.Write([]byte(`{"status":404,"code":"FUNCTION_SECRET_NOT_FOUND"}`))
		}
	})
	ctx := context.Background()
	s, err := c.SetFunctionSecret(ctx, "STRIPE_KEY", "sk_live")
	if err != nil || s.Digest != "ab" || s.UpdatedAt == nil {
		t.Fatalf("set = %+v %v", s, err)
	}
	if got, err := c.GetFunctionSecret(ctx, "STRIPE_KEY"); err != nil || got.Name != "STRIPE_KEY" {
		t.Fatalf("get = %+v %v", got, err)
	}
	if _, err := c.GetFunctionSecret(ctx, "OTHER"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing secret: %v", err)
	}
	if err := c.DeleteFunctionSecret(ctx, "STRIPE_KEY"); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteFunctionSecret(ctx, "OTHER"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
}

// Secret calls fail cleanly on every error class, retrying only what is safe:
// a write retries a 429 and a 502-504 (it replays), never a plain 500; a
// read retries a 429 and any 5xx. Three attempts at most.
func TestFunctionSecretErrors(t *testing.T) {
	for _, tc := range []struct {
		name               string
		status             int
		body               string
		setCalls, getCalls int32
	}{
		{"401", 401, `{"status":401,"code":"UNAUTHENTICATED"}`, 1, 1},
		{"429", 429, `{"status":429,"code":"RATE_LIMITED"}`, 3, 3},
		{"500", 500, `{"status":500,"code":"INTERNAL"}`, 1, 3},
		{"503", 503, `{"status":503,"code":"FUNCTION_SECRETS_UNAVAILABLE"}`, 3, 3},
		{"malformed json", 200, `{not json`, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Content-Type", "application/problem+json")
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			ctx := context.Background()
			if _, err := c.SetFunctionSecret(ctx, "STRIPE_KEY", "sk_live"); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("set: err = %v", err)
			}
			if got := calls.Swap(0); got != tc.setCalls {
				t.Errorf("set: %d attempts, want %d", got, tc.setCalls)
			}
			if _, err := c.GetFunctionSecret(ctx, "STRIPE_KEY"); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("get: err = %v", err)
			}
			if got := calls.Swap(0); got != tc.getCalls {
				t.Errorf("get: %d attempts, want %d", got, tc.getCalls)
			}
		})
	}
}
