package client

import (
	"context"
	"errors"
	"net/http"
	"testing"
)

const instanceAccessSampleJSON = `{
	"window_days": 7,
	"available": true,
	"since": "2026-11-24T13:00:00Z",
	"until": "2026-12-01T13:00:00Z",
	"sources": [
		{
			"ip": "203.0.113.24",
			"port": 22,
			"service": "ssh",
			"count": 412,
			"first_seen": "2026-11-24T14:00:00Z",
			"last_seen": "2026-12-01T12:00:00Z",
			"country": "NG",
			"network": "Example Networks"
		},
		{
			"ip": "198.51.100.7",
			"port": 3389,
			"service": "rdp",
			"count": 3,
			"first_seen": "2026-11-30T09:00:00Z",
			"last_seen": "2026-11-30T09:00:00Z",
			"country": null,
			"network": null
		}
	]
}`

func TestGetInstanceAccess(t *testing.T) {
	ctx := context.Background()

	t.Run("success", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != "/v1/instances/vm_1/access" {
				t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
			}
			_, _ = w.Write([]byte(instanceAccessSampleJSON))
		})

		got, err := c.GetInstanceAccess(ctx, "vm_1")
		if err != nil {
			t.Fatalf("GetInstanceAccess: %v", err)
		}
		if got.WindowDays != 7 || !got.Available || got.Since == nil || got.Until == nil || len(got.Sources) != 2 {
			t.Fatalf("got = %+v", got)
		}
		ssh, rdp := got.Sources[0], got.Sources[1]
		if ssh.IP != "203.0.113.24" || ssh.Port != 22 || ssh.Service != AccessServiceSSH || ssh.Count != 412 ||
			ssh.FirstSeen == nil || ssh.LastSeen == nil || ssh.Country == nil || *ssh.Country != "NG" ||
			ssh.Network == nil || *ssh.Network != "Example Networks" {
			t.Fatalf("ssh source = %+v", ssh)
		}
		if rdp.Service != AccessServiceRDP || rdp.Port != 3389 || rdp.Country != nil || rdp.Network != nil {
			t.Fatalf("rdp source = %+v", rdp)
		}
	})

	t.Run("not collected", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"window_days":7,"available":false,"since":null,"until":null,"sources":[]}`))
		})
		got, err := c.GetInstanceAccess(ctx, "vm_1")
		if err != nil {
			t.Fatalf("GetInstanceAccess: %v", err)
		}
		if got.Available || got.Since != nil || got.Until != nil || len(got.Sources) != 0 {
			t.Fatalf("got = %+v", got)
		}
	})

	t.Run("not found", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(notFoundBody))
		})
		_, err := c.GetInstanceAccess(ctx, "vm_1")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
	})

	t.Run("unauthenticated", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"status":401,"code":"UNAUTHENTICATED"}`))
		})
		if _, err := c.GetInstanceAccess(ctx, "vm_1"); !HasCode(err, "UNAUTHENTICATED") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("retries 429 and 5xx, then succeeds", func(t *testing.T) {
		calls := 0
		c, waits := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			calls++
			switch calls {
			case 1:
				w.Header().Set("Retry-After", "1")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"status":429,"code":"RATE_LIMITED"}`))
			case 2:
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":503,"code":"SERVICE_UNAVAILABLE"}`))
			default:
				_, _ = w.Write([]byte(instanceAccessSampleJSON))
			}
		})
		if _, err := c.GetInstanceAccess(ctx, "vm_1"); err != nil {
			t.Fatalf("GetInstanceAccess: %v", err)
		}
		if calls != 3 || len(*waits) != 2 {
			t.Fatalf("calls = %d, waits = %v", calls, *waits)
		}
	})

	t.Run("malformed json", func(t *testing.T) {
		c, _ := newTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{bad`))
		})
		if _, err := c.GetInstanceAccess(ctx, "vm_1"); err == nil {
			t.Fatal("expected decode error")
		}
	})
}
