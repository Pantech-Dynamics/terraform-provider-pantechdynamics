package client

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type item struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func TestNew(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		apiKey  string
		wantErr bool
	}{
		{"ok", "https://api.example.com/v1", "PAN_x", false},
		{"trailing slash ok", "https://api.example.com/v1/", "PAN_x", false},
		{"no scheme", "api.example.com/v1", "PAN_x", true},
		{"wrong scheme", "ftp://api.example.com", "PAN_x", true},
		{"plain http refused", "http://api.example.com/public/v1", "PAN_x", true},
		{"plain http to an address refused", "http://203.0.113.10/public/v1", "PAN_x", true},
		{"http localhost ok", "http://localhost:8080/public/v1", "PAN_x", false},
		{"http 127.0.0.1 ok", "http://127.0.0.1:8080/public/v1", "PAN_x", false},
		{"http ::1 ok", "http://[::1]:8080/public/v1", "PAN_x", false},
		{"localhost look-alike refused", "http://localhost.example.com/public/v1", "PAN_x", true},
		{"credentials in url refused", "https://user:pass@api.example.com/public/v1", "PAN_x", true},
		{"empty url", "", "PAN_x", true},
		{"empty key", "https://api.example.com/v1", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(tt.baseURL, tt.apiKey, "test")
			if (err != nil) != tt.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestPlainHTTPErrorExplainsTheRisk(t *testing.T) {
	_, err := New("http://api.example.com/public/v1", "PAN_secret", "test")
	if err == nil || !strings.Contains(err.Error(), "unencrypted") || !strings.Contains(err.Error(), "https://") || strings.Contains(err.Error(), "PAN_secret") {
		t.Fatalf("err = %v", err)
	}
}

// A redirect is never followed, so the API key cannot be sent elsewhere.
func TestRedirectsAreNotFollowed(t *testing.T) {
	var elsewhere bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		elsewhere = true
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	c, err := New(srv.URL+"/v1", "PAN_x", "test", WithMaxAttempts(1))
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := c.do(context.Background(), http.MethodGet, "/things", nil, &out); err == nil {
		t.Fatal("a redirect was treated as success")
	}
	if elsewhere {
		t.Fatal("the redirect was followed")
	}
}

func TestUserAgentProduct(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("User-Agent")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	c, _ := New(srv.URL+"/v1", "PAN_x", "0.18.0", WithUserAgentProduct("pulumi-pantech/1.0.0"))
	var out map[string]any
	if err := c.do(context.Background(), http.MethodGet, "/x", nil, &out); err != nil {
		t.Fatal(err)
	}
	if got != "pulumi-pantech/1.0.0 terraform-provider-pantechdynamics/0.18.0" {
		t.Fatalf("User-Agent = %q", got)
	}
	for _, bad := range []string{"", " lead", "a\r\nX-Evil: 1", "naïve/1", strings.Repeat("a", 201)} {
		if ValidUserAgentProduct(bad) {
			t.Errorf("%q accepted", bad)
		}
	}
	if !ValidUserAgentProduct("pulumi-pantech/1.0.0 (pulumi)") {
		t.Error("a normal product refused")
	}
}

func TestDoSuccessAndHeaders(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer PAN_test" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("User-Agent"); got != "terraform-provider-pantechdynamics/test" {
			t.Errorf("User-Agent = %q", got)
		}
		if r.URL.Path != "/v1/things" {
			t.Errorf("path = %q", r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"name":"a"`) {
			t.Errorf("body = %s", body)
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":"x_1","name":"a"}`))
	})

	var out item
	if err := c.do(context.Background(), http.MethodPost, "/things", item{Name: "a"}, &out); err != nil {
		t.Fatal(err)
	}
	if out.ID != "x_1" {
		t.Fatalf("out = %+v", out)
	}
}

func TestDoErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		check      func(error) bool
	}{
		{"not found", 404, notFoundBody, 404, func(e error) bool { return errors.Is(e, ErrNotFound) }},
		{"no route", 404, `{"status":404,"code":"GATEWAY_NO_ROUTE"}`, 404, func(e error) bool { return errors.Is(e, ErrNoRoute) && !errors.Is(e, ErrNotFound) }},
		{"unauthenticated", 401, `{"status":401,"code":"UNAUTHENTICATED"}`, 401, func(e error) bool { return !errors.Is(e, ErrNotFound) }},
		{"validation not retried", 422, `{"status":422,"code":"VALIDATION_FAILED"}`, 422, func(e error) bool { return true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})

			err := c.do(context.Background(), http.MethodGet, "/x", nil, nil)

			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Status != tt.wantStatus {
				t.Fatalf("err = %v, want APIError with status %d", err, tt.wantStatus)
			}
			if !tt.check(err) {
				t.Fatalf("unexpected error classification: %v", err)
			}
			if calls != 1 {
				t.Fatalf("calls = %d, want 1 (4xx must not be retried)", calls)
			}
		})
	}
}

func TestDoMalformedJSON(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{not json`))
	})
	var out item
	err := c.do(context.Background(), http.MethodGet, "/x", nil, &out)
	if err == nil || !strings.Contains(err.Error(), "decoding response") {
		t.Fatalf("err = %v, want decoding error", err)
	}
}

func TestDoNoContent(t *testing.T) {
	c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	if err := c.do(context.Background(), http.MethodDelete, "/x", nil, nil); err != nil {
		t.Fatal(err)
	}
}

// WithTimeout must bound each attempt: a server slower than the timeout fails
// the call, and a longer timeout lets the same server succeed.
func TestWithTimeoutBoundsEachRequest(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(300 * time.Millisecond)
		_, _ = w.Write([]byte(`{"data":[],"next_cursor":null}`))
	}))
	t.Cleanup(slow.Close)

	short, err := New(slow.URL+"/v1", "PAN_test", "test", WithTimeout(50*time.Millisecond), WithMaxAttempts(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := short.ListSSHKeys(context.Background()); err == nil {
		t.Error("a 50ms timeout against a 300ms server should fail")
	}

	long, err := New(slow.URL+"/v1", "PAN_test", "test", WithTimeout(5*time.Second), WithMaxAttempts(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := long.ListSSHKeys(context.Background()); err != nil {
		t.Errorf("a 5s timeout against a 300ms server should succeed: %v", err)
	}
}
