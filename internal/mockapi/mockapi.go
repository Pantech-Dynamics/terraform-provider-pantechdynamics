// Package mockapi is an in-memory stand-in for the public API, for tests that
// run Terraform itself against the provider (resource.UnitTest) without a
// live backend. Tests register a handler per route and keep the objects in
// their own maps, so each handler answers the way the real endpoint does.
//
// It is imported only by external _test packages: it imports the provider,
// so a resource package's own tests cannot import it without a cycle.
package mockapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/provider"
)

// Prefix is the base path the provider is pointed at.
const Prefix = "/public/v1"

// Request is what a handler sees: the method, the path variables named in
// the route pattern, the raw body and the query.
type Request struct {
	Method string
	Path   string
	Vars   map[string]string
	Body   []byte
	Query  map[string][]string
	Header http.Header
}

// Decode unmarshals the body into v, failing the test on bad JSON.
func (r *Request) Decode(t *testing.T, v any) {
	t.Helper()
	if err := json.Unmarshal(r.Body, v); err != nil {
		t.Errorf("%s %s: body is not the expected JSON: %v", r.Method, r.Path, err)
	}
}

// Handler answers one request with a status and a body to encode as JSON
// (nil for none). A string body is sent as it is.
type Handler func(r *Request) (int, any)

type route struct {
	method  string
	pattern []string
	handler Handler
}

// Server is the mock API.
type Server struct {
	t      *testing.T
	mu     sync.Mutex
	routes []route
	writes []string
	// Bodies holds every write's body by "METHOD path", latest last.
	bodies map[string][][]byte
}

// New starts the mock and points the provider at it through the
// environment, as a user would with PANTECHDYNAMICS_BASE_URL.
func New(t *testing.T) *Server {
	t.Helper()
	s := &Server{t: t, bodies: map[string][][]byte{}}
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	t.Setenv("PANTECHDYNAMICS_BASE_URL", srv.URL+Prefix)
	t.Setenv("PANTECHDYNAMICS_API_KEY", "PAN_test")
	return s
}

// Handle registers a route. Pattern segments in braces ({id}) are variables.
func (s *Server) Handle(method, pattern string, h Handler) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routes = append(s.routes, route{method: method, pattern: strings.Split(strings.Trim(pattern, "/"), "/"), handler: h})
}

// ServeHTTP routes a request. Every write must carry an Idempotency-Key,
// and every request the API key.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, Prefix)
	if r.Header.Get("Authorization") != "Bearer PAN_test" {
		s.t.Errorf("%s %s without the API key", r.Method, path)
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		s.t.Errorf("%s %s: reading the body: %v", r.Method, path, err)
	}
	s.mu.Lock()
	if r.Method != http.MethodGet {
		if r.Header.Get("Idempotency-Key") == "" {
			s.t.Errorf("%s %s without an Idempotency-Key", r.Method, path)
		}
		s.writes = append(s.writes, r.Method+" "+path)
		s.bodies[r.Method+" "+path] = append(s.bodies[r.Method+" "+path], body)
	}
	routes := append([]route(nil), s.routes...)
	s.mu.Unlock()

	segs := strings.Split(strings.Trim(path, "/"), "/")
	for _, rt := range routes {
		vars, ok := match(rt, r.Method, segs)
		if !ok {
			continue
		}
		status, out := rt.handler(&Request{Method: r.Method, Path: path, Vars: vars, Body: body, Query: r.URL.Query(), Header: r.Header})
		write(w, status, out)
		return
	}
	s.t.Errorf("unexpected request %s %s", r.Method, path)
	write(w, http.StatusNotFound, Problem(404, "GATEWAY_NO_ROUTE", "no route"))
}

func match(rt route, method string, segs []string) (map[string]string, bool) {
	if rt.method != method || len(rt.pattern) != len(segs) {
		return nil, false
	}
	vars := map[string]string{}
	for i, p := range rt.pattern {
		if strings.HasPrefix(p, "{") && strings.HasSuffix(p, "}") {
			vars[p[1:len(p)-1]] = segs[i]
			continue
		}
		if p != segs[i] {
			return nil, false
		}
	}
	return vars, true
}

func write(w http.ResponseWriter, status int, out any) {
	switch v := out.(type) {
	case nil:
		w.WriteHeader(status)
	case string:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(v))
	default:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
}

// Problem is a problem+json body.
func Problem(status int, code, detail string) map[string]any {
	return map[string]any{"status": status, "code": code, "title": http.StatusText(status), "detail": detail, "request_id": "req_mock"}
}

// List is a list response with no further page.
func List[T any](items []T) map[string]any {
	if items == nil {
		items = []T{}
	}
	return map[string]any{"data": items, "next_cursor": nil}
}

// CountWrites counts the writes whose "METHOD path" starts with prefix.
func (s *Server) CountWrites(prefix string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, w := range s.writes {
		if strings.HasPrefix(w, prefix) {
			n++
		}
	}
	return n
}

// LastBody is the body of the latest write to "METHOD path", or nil.
func (s *Server) LastBody(key string) []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.bodies[key]
	if len(b) == 0 {
		return nil
	}
	return b[len(b)-1]
}

// RequireTerraform skips a mock-server run when no Terraform CLI is at hand,
// as in a CI job that does not set one up.
func RequireTerraform(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC_TERRAFORM_PATH") != "" {
		return
	}
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("no terraform on PATH: set TF_ACC_TERRAFORM_PATH to run the mock-server tests")
	}
}

// Factories serves the provider in-process to Terraform.
func Factories() map[string]func() (tfprotov6.ProviderServer, error) {
	return map[string]func() (tfprotov6.ProviderServer, error){
		"pantechdynamics": providerserver.NewProtocol6WithError(provider.New("test")()),
	}
}
