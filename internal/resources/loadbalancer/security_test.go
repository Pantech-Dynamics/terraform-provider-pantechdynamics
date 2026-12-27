package loadbalancer

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resourcekit"
)

func TestSecurityFieldsPointAtTheirAttribute(t *testing.T) {
	for field, want := range map[string]string{
		"security.rate_limits[2].window_seconds": "rate_limit[2].window_seconds",
		"security.rate_limits":                   "rate_limit",
		"security.waf.mode":                      "waf.mode",
		"security.waf.exclusions[1].path_prefix": "waf.exclusion[1].path_prefix",
		"security.waf.disabled_rule_ids[3]":      "waf.disabled_rule_ids",
		"security.ip_allow[7]":                   "ip_allow",
		"security.geo":                           "geo",
		"security.geo.allow_countries[0]":        "geo.allow_countries",
		"security.trusted_proxies.header":        "trusted_proxies.header",
		"security.cidr_presets[0]":               "cidr_presets",
		"security":                               "protocol",
		"security.something_new":                 "protocol",
		"cidr_list[3]":                           "cidr_list",
		"name":                                   "name",
		"algorithm":                              "algorithm",
	} {
		p, ok := attributeFor(field)
		if !ok || p.String() != want {
			t.Errorf("%s: got %q (%v), want %q", field, p.String(), ok, want)
		}
	}
	if _, ok := attributeFor("not_a_field"); ok {
		t.Error("an unknown top-level field must not be mapped")
	}
}

// The API's per-field 422 becomes one attribute diagnostic per field, each
// with the code and the request id.
func TestPerFieldErrorsBecomeAttributeDiagnostics(t *testing.T) {
	err := &client.APIError{Status: 422, Code: "VALIDATION_FAILED", RequestID: "req_9", Errors: []client.FieldError{
		{Field: "name", Code: "INVALID_NAME", Message: "1 to 63 characters"},
		{Field: "cidr_list", Code: "IPV6_NOT_SUPPORTED", Message: "IPv4 only"},
		{Field: "security.rate_limits[0].window_seconds", Code: "INVALID_RATE_LIMIT_WINDOW", Message: "1 to 3600"},
	}}
	var diags diag.Diagnostics
	resourcekit.AddHintedAPIError(&diags, "Error creating load balancer", err, attributeFor, withSecurityHints(createHints))
	if diags.ErrorsCount() != 3 {
		t.Fatalf("%d diagnostics, want 3: %v", diags.ErrorsCount(), diags)
	}
	for _, d := range diags.Errors() {
		ad, ok := d.(diag.DiagnosticWithPath)
		if !ok {
			t.Fatalf("%v has no attribute path", d)
		}
		if ad.Path().String() == "rate_limit[0].window_seconds" && (!contains(d.Detail(), "INVALID_RATE_LIMIT_WINDOW") || !contains(d.Detail(), "req_9")) {
			t.Errorf("detail = %q", d.Detail())
		}
	}
}

func contains(s, sub string) bool { return strings.Contains(s, sub) }

func TestIPv4Problem(t *testing.T) {
	for in, ok := range map[string]bool{"203.0.113.7": true, "203.0.113.0/24": true, "203.0.113.7/24": false, "::1": false, "2001:db8::/32": false, "x": false, "0.0.0.0/0": true} {
		if (ipv4Problem(in) == "") != ok {
			t.Errorf("%s: problem %q, want ok = %v", in, ipv4Problem(in), ok)
		}
	}
}
