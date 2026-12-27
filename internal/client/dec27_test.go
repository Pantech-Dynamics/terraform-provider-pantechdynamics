package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// recorded is one request a test server saw.
type recorded struct {
	method, path, query, idemKey string
	body                         map[string]any
}

// recordingServer answers every request with status and body, and records it.
func recordingServer(t *testing.T, status int, body string) (*Client, *[]recorded) {
	t.Helper()
	var seen []recorded
	c, _ := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		rec := recorded{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, idemKey: r.Header.Get("Idempotency-Key")}
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &rec.body); err != nil {
				t.Errorf("request body is not JSON: %s", raw)
			}
		}
		seen = append(seen, rec)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	return c, &seen
}

func TestCreateInstanceSendsImageIDUserDataAndApp(t *testing.T) {
	c, seen := recordingServer(t, 202, `{"order_id":"ord_1","instance_id":"vm_1","status":"awaiting_payment"}`)
	pub := true
	_, err := c.CreateInstance(context.Background(), CreateInstanceRequest{
		Name: "web", PlanSlug: "starter", ImageID: "cimg_1", UserData: "#cloud-config\npackages: [nginx]\n",
		AppSlug: "wordpress", AppSettings: &AppSettings{AdminEmail: "ops@example.com", PublicIP: &pub},
	})
	if err != nil {
		t.Fatal(err)
	}
	b := (*seen)[0].body
	if _, ok := b["image_slug"]; ok {
		t.Errorf("an empty image_slug must be left out (the API refuses it with image_id): %v", b)
	}
	if b["image_id"] != "cimg_1" || b["user_data"] != "#cloud-config\npackages: [nginx]\n" || b["app_slug"] != "wordpress" {
		t.Errorf("body = %v", b)
	}
	settings, _ := b["app_settings"].(map[string]any)
	if settings["admin_email"] != "ops@example.com" || settings["public_ip"] != true || settings["domain"] != nil {
		t.Errorf("app_settings = %v", settings)
	}
}

func TestInstanceReadsUserDataPresentAndCustomImage(t *testing.T) {
	c, _ := recordingServer(t, 200, `{"id":"vm_1","name":"web","image_id":"img_ubuntu","image_slug":"ubuntu-24-04","user_data_present":true,"custom_image_id":"cimg_1","desired_state":"running","observed_state":"running","tags":{}}`)
	inst, err := c.GetInstance(context.Background(), "vm_1")
	if err != nil {
		t.Fatal(err)
	}
	if !inst.UserDataPresent || derefString(inst.CustomImageID) != "cimg_1" {
		t.Fatalf("inst = %+v", inst)
	}
}

func TestCustomImageCalls(t *testing.T) {
	t.Run("create sends one source and an idempotency key", func(t *testing.T) {
		c, seen := recordingServer(t, 202, `{"operation_id":"op_1","resource_id":"cimg_1","status":"submitted"}`)
		ref, err := c.CreateImage(context.Background(), CreateImageRequest{Name: "golden", Source: ImageSource{SnapshotID: "snap_1"}})
		if err != nil || ref.ResourceID != "cimg_1" {
			t.Fatalf("ref = %+v, err = %v", ref, err)
		}
		r := (*seen)[0]
		src, _ := r.body["source"].(map[string]any)
		if r.method != http.MethodPost || r.path != "/v1/images" || r.idemKey == "" || src["snapshot_id"] != "snap_1" || src["instance_id"] != nil {
			t.Fatalf("request = %+v", r)
		}
		if _, ok := r.body["description"]; ok {
			t.Errorf("an empty description must be left out: %v", r.body)
		}
	})
	t.Run("get decodes custom fields", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"id":"cimg_1","slug":"cimg_1","name":"golden","version":"","zones":["af-abj-1"],"visibility":"private","owner":"org","status":"available","size_bytes":2147483648,"min_disk_gb":25,"source_snapshot_id":"snap_1","source_image_id":"img_ubuntu","created_at":"2026-12-27T10:00:00Z"}`)
		img, err := c.GetImage(context.Background(), "cimg_1")
		if err != nil {
			t.Fatal(err)
		}
		if img.Visibility != "private" || derefString(img.Status) != ImageAvailable || *img.SizeBytes != 2147483648 || *img.MinDiskGB != 25 || img.CreatedAt == nil {
			t.Fatalf("img = %+v", img)
		}
	})
	t.Run("IMAGE_NOT_FOUND on 404 is not found", func(t *testing.T) {
		c, _ := recordingServer(t, 404, `{"status":404,"code":"IMAGE_NOT_FOUND"}`)
		if _, err := c.GetImage(context.Background(), "cimg_x"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("IMAGE_NOT_FOUND inside a 422 is not 'gone'", func(t *testing.T) {
		c, _ := recordingServer(t, 422, `{"status":422,"code":"IMAGE_NOT_FOUND"}`)
		if _, err := c.CreateInstance(context.Background(), CreateInstanceRequest{Name: "a", PlanSlug: "p", ImageSlug: "x"}); errors.Is(err, ErrNotFound) {
			t.Fatal("a 422 must never read as a missing resource")
		}
	})
	t.Run("list by visibility", func(t *testing.T) {
		c, seen := recordingServer(t, 200, `{"data":[],"next_cursor":null}`)
		if _, err := c.ListImagesByVisibility(context.Background(), "private"); err != nil {
			t.Fatal(err)
		}
		if (*seen)[0].query != "visibility=private" {
			t.Fatalf("query = %q", (*seen)[0].query)
		}
	})
	t.Run("rename and delete", func(t *testing.T) {
		c, seen := recordingServer(t, 200, `{"id":"cimg_1","slug":"cimg_1","name":"new","version":"","zones":[]}`)
		name := "new"
		if _, err := c.UpdateImage(context.Background(), "cimg_1", UpdateImageRequest{Name: &name}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.DeleteImage(context.Background(), "cimg_1"); err != nil {
			t.Fatal(err)
		}
		if (*seen)[0].method != http.MethodPatch || (*seen)[1].method != http.MethodDelete || (*seen)[1].idemKey == "" {
			t.Fatalf("requests = %+v (a delete keeps sending an Idempotency-Key, although it is optional)", *seen)
		}
	})
}

func TestTunnelCalls(t *testing.T) {
	tunnelJSON := `{"id":"tun_1","name":"demo","hostname":"demo.tunnels.example","url":"https://demo.tunnels.example","description":"","status":"offline","takedown_reason":null,"connections":[],"last_seen_at":null,"traffic_this_month":{"bytes_in":0,"bytes_out":0,"requests":0},"custom_domains":[],"run_command":"pantech-tunnel http 3000 --name demo","created_at":"2026-12-27T10:00:00Z"}`
	t.Run("create", func(t *testing.T) {
		c, seen := recordingServer(t, 201, tunnelJSON)
		tun, err := c.CreateTunnel(context.Background(), CreateTunnelRequest{Name: "demo"})
		if err != nil || tun.Hostname != "demo.tunnels.example" {
			t.Fatalf("tun = %+v, err = %v", tun, err)
		}
		if (*seen)[0].idemKey == "" {
			t.Error("missing Idempotency-Key")
		}
	})
	t.Run("not enabled", func(t *testing.T) {
		c, _ := recordingServer(t, 403, `{"status":403,"code":"TUNNELS_NOT_ENABLED"}`)
		_, err := c.CreateTunnel(context.Background(), CreateTunnelRequest{})
		if !HasCode(err, CodeTunnelsNotEnabled) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("missing tunnel", func(t *testing.T) {
		c, _ := recordingServer(t, 404, `{"status":404,"code":"TUNNEL_NOT_FOUND"}`)
		if _, err := c.GetTunnel(context.Background(), "tun_x"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("detach certificate sends null", func(t *testing.T) {
		c, seen := recordingServer(t, 200, `{"id":"tud_1","tunnel_id":"tun_1","hostname":"app.example.com","status":"verified","serving":false,"records":[],"certificate_id":null}`)
		if _, err := c.SetTunnelDomainCertificate(context.Background(), "tun_1", "tud_1", nil); err != nil {
			t.Fatal(err)
		}
		r := (*seen)[0]
		if v, ok := r.body["certificate_id"]; !ok || v != nil || r.path != "/v1/tunnels/tun_1/domains/tud_1" {
			t.Fatalf("request = %+v", r)
		}
	})
	t.Run("credential create is never retried", func(t *testing.T) {
		c, seen := recordingServer(t, 502, `{"status":502,"code":"BAD_GATEWAY"}`)
		if _, err := c.CreateTunnelCredential(context.Background(), CreateTunnelCredentialRequest{Name: "laptop"}); err == nil {
			t.Fatal("want an error")
		}
		if len(*seen) != 1 {
			t.Fatalf("%d attempts: a credential's secret is shown once, so its create must not be retried", len(*seen))
		}
	})
	t.Run("credential create returns its secret", func(t *testing.T) {
		c, _ := recordingServer(t, 201, `{"id":"tuc_1","name":"laptop","status":"active","enrollment_expires_at":null,"last_used_at":null,"created_at":"2026-12-27T10:00:00Z","revoked_at":null,"secret":"ptc_s","enrollment_code":null,"login_command":"pantech-tunnel login"}`)
		cred, err := c.CreateTunnelCredential(context.Background(), CreateTunnelCredentialRequest{Name: "laptop"})
		if err != nil || derefString(cred.Secret) != "ptc_s" || cred.ID != "tuc_1" {
			t.Fatalf("cred = %+v, err = %v", cred, err)
		}
	})
	t.Run("summary", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"domain":"tunnels.example","edges":[{"id":"e1","address":"198.51.100.1"}],"client_download_url":null,"tunnels":1,"free_tunnels":1,"billable_tunnels":0,"max_tunnels":10,"data_bytes":5,"free_data_bytes":10,"billable_data_bytes":0,"data_capped":true,"interstitial":true,"prices":null}`)
		s, err := c.GetTunnelSummary(context.Background())
		if err != nil || s.MaxTunnels != 10 || len(s.Edges) != 1 || s.Prices != nil {
			t.Fatalf("s = %+v, err = %v", s, err)
		}
	})
}

func TestLoadBalancerSecurityCalls(t *testing.T) {
	t.Run("put sends every list, empty or not", func(t *testing.T) {
		c, seen := recordingServer(t, 202, `{"operation_id":"op_1","resource_id":"lb_1","status":"submitted"}`)
		_, err := c.SetLoadBalancerSecurity(context.Background(), "lb_1", LoadBalancerSecurity{
			WAF:        &LoadBalancerWAF{Mode: "detect", Paranoia: 1, DisabledRuleIDs: []int64{}, Exclusions: []LoadBalancerWAFExclusion{}},
			RateLimits: []LoadBalancerRateLimit{}, IPAllow: []string{}, IPDeny: []string{"203.0.113.0/24"}, CIDRPresets: []string{},
		})
		if err != nil {
			t.Fatal(err)
		}
		r := (*seen)[0]
		if r.method != http.MethodPut || r.path != "/v1/load-balancers/lb_1/security" {
			t.Fatalf("request = %+v", r)
		}
		for _, k := range []string{"rate_limits", "ip_allow", "cidr_presets"} {
			if v, ok := r.body[k].([]any); !ok || len(v) != 0 {
				t.Errorf("%s = %v, want [] (left out would keep nothing either, but [] is explicit)", k, r.body[k])
			}
		}
	})
	t.Run("per-field 422 is kept", func(t *testing.T) {
		c, _ := recordingServer(t, 422, `{"status":422,"code":"VALIDATION_FAILED","errors":[{"field":"security.rate_limits[0].window_seconds","code":"INVALID_RATE_LIMIT_WINDOW","message":"1 to 3600"}]}`)
		_, err := c.SetLoadBalancerSecurity(context.Background(), "lb_1", LoadBalancerSecurity{})
		if !HasFieldCode(err, "security.rate_limits[0].window_seconds", "INVALID_RATE_LIMIT_WINDOW") {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("lb decodes appliance and waf status", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"id":"lb_1","name":"web","appliance":{"vcpu":2,"memory_mb":2048,"waf_capable":true},"security":{"waf":{"mode":"block","paranoia":2,"fail_closed":false,"body_inspect_limit_kb":16,"disabled_rule_ids":[942190],"exclusions":[]},"rate_limits":[],"ip_allow":[],"ip_deny":[],"cidr_presets":["cloudflare"]},"waf_status":{"state":"active","reported_at":null,"engine_down_since":null}}`)
		lb, err := c.GetLoadBalancer(context.Background(), "lb_1")
		if err != nil {
			t.Fatal(err)
		}
		if !lb.Appliance.WAFCapable || lb.Security.WAF.Mode != "block" || lb.WAFStatus.State != "active" || lb.Security.CIDRPresets[0] != "cloudflare" {
			t.Fatalf("lb = %+v", lb)
		}
	})
	t.Run("ip preset", func(t *testing.T) {
		c, seen := recordingServer(t, 200, `{"name":"cloudflare","cidrs":["173.245.48.0/20"],"updated_at":null,"source":"https://example.com/ips"}`)
		p, err := c.GetIPPreset(context.Background(), "cloudflare")
		if err != nil || len(p.CIDRs) != 1 || (*seen)[0].path != "/v1/ip-presets/cloudflare" {
			t.Fatalf("p = %+v, err = %v", p, err)
		}
	})
	t.Run("unknown ip preset", func(t *testing.T) {
		c, _ := recordingServer(t, 404, `{"status":404,"code":"IP_PRESET_NOT_FOUND"}`)
		if _, err := c.GetIPPreset(context.Background(), "nope"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestSecurityGroupRuleSourcePreset(t *testing.T) {
	preset := "cloudflare"
	b, err := json.Marshal(SecurityGroupRule{Direction: "ingress", Protocol: "tcp", PortRange: "443", SourcePreset: &preset})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"cidr":""`) || !strings.Contains(string(b), `"source_preset":"cloudflare"`) {
		t.Fatalf("json = %s, want an empty cidr with the preset", b)
	}
	b, _ = json.Marshal(SecurityGroupRule{Direction: "ingress", Protocol: "tcp", CIDR: "10.0.0.0/8"})
	if strings.Contains(string(b), "source_preset") {
		t.Fatalf("json = %s, a written rule must not send source_preset", b)
	}
}

func TestAppsAndRateCardAndIAM(t *testing.T) {
	t.Run("apps", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"data":[{"slug":"wordpress","name":"WordPress","version":"6.7","min_plan_slug":"starter","minimums":{"vcpu":1,"memory_mb":1024,"disk_gb":25},"image_slug":"ubuntu-24-04","ports":[{"port":443,"protocol":"tcp","purpose":"https","admin_page":false}],"admin_mode":"first_visitor","licence":{"name":"GPL-2.0-or-later","url":"https://example.org/licence"}}],"next_cursor":null}`)
		apps, err := c.ListApps(context.Background())
		if err != nil || len(apps) != 1 || apps[0].Minimums.DiskGB != 25 || apps[0].Ports[0].Port != 443 {
			t.Fatalf("apps = %+v, err = %v", apps, err)
		}
	})
	t.Run("instance without an app", func(t *testing.T) {
		c, _ := recordingServer(t, 404, `{"status":404,"code":"INSTANCE_APP_NOT_FOUND"}`)
		if _, err := c.GetInstanceApp(context.Background(), "vm_1"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("instance app has no password field", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"instance_id":"vm_1","app_slug":"wordpress","app_name":"WordPress","app_version":"6.7","admin_mode":"preseeded","admin_username":"admin","password":"must-not-be-kept","password_available":true,"ports":[]}`)
		a, err := c.GetInstanceApp(context.Background(), "vm_1")
		if err != nil || a.AppSlug != "wordpress" || !a.PasswordAvailable {
			t.Fatalf("a = %+v, err = %v", a, err)
		}
		if strings.Contains(strings.ToLower(string(mustJSON(t, a))), "must-not-be-kept") {
			t.Fatal("InstanceApp must not carry a password")
		}
	})
	t.Run("instance app in a VPC lists its subnet rules", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"instance_id":"vm_1","app_slug":"wordpress","firewall_managed":false,"public_ip_state":"requested","ports":[],"subnet_id":"sub_1","subnet_access":"not_configured","required_subnet_rules":[{"number":null,"direction":"ingress","protocol":"tcp","port_start":22,"port_end":22,"source":"203.0.113.7/32","action":"allow","purpose":"SSH","present":true},{"number":5000,"direction":"ingress","protocol":"tcp","port_start":443,"port_end":443,"source":"0.0.0.0/0","action":"allow","purpose":"Web","present":false}],"added_subnet_rule_ids":["fwr_9"]}`)
		a, err := c.GetInstanceApp(context.Background(), "vm_1")
		if err != nil || *a.SubnetID != "sub_1" || *a.SubnetAccess != "not_configured" || len(a.RequiredSubnetRules) != 2 ||
			a.RequiredSubnetRules[0].Number != nil || *a.RequiredSubnetRules[1].Number != 5000 || a.RequiredSubnetRules[1].Present ||
			len(a.AddedSubnetRuleIDs) != 1 {
			t.Fatalf("a = %+v, err = %v", a, err)
		}
	})
	t.Run("rate card", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"nominal_month_hours":730,"vat_rate_basis_points":750,"prices_include_vat":false,"meters":[{"meter":"waf","product":"networking","name":"WAF","kind":"charge","reference_quantity":1,"reference_unit":"hour","prices":[{"currency":"NGN","priced":true,"unit_price_micros":1000,"reference_amount_micros":1000,"reference_amount_minor":0}]}],"plans":[],"appliance_load_balancer":[{"currency":"NGN","priced":true,"amount_minor":100,"unpriced_reason":null}],"dns_free_zones":1,"kubernetes_control_plane_minor":0,"object_storage_monthly_minimum":[]}`)
		rc, err := c.GetRateCard(context.Background())
		if err != nil || rc.NominalMonthHours != 730 || *rc.Meters[0].Prices[0].UnitPriceMicros != 1000 || *rc.ApplianceLoadBalancer[0].AmountMinor != 100 {
			t.Fatalf("rc = %+v, err = %v", rc, err)
		}
	})
	t.Run("iam actions carry destructive", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"data":[{"action":"tunnels:Delete","service":"tunnels","description":"d","resource_types":["tunnel"],"read":false,"destructive":true},{"action":"tunnels:Read","service":"tunnels","read":true}],"next_cursor":null}`)
		as, err := c.ListIAMActions(context.Background())
		if err != nil || !as[0].Destructive || as[1].Destructive {
			t.Fatalf("as = %+v, err = %v", as, err)
		}
	})
	t.Run("valkey database", func(t *testing.T) {
		c, _ := recordingServer(t, 200, `{"id":"db_1","engine":"valkey","eviction_policy":"allkeys-lru","connection_uri":"rediss://dbadmin@db.example:6379/0"}`)
		db, err := c.GetDatabase(context.Background(), "db_1")
		if err != nil || derefString(db.EvictionPolicy) != "allkeys-lru" || derefString(db.ConnectionURI) == "" {
			t.Fatalf("db = %+v, err = %v", db, err)
		}
	})
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
