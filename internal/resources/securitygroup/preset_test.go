package securitygroup

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

var https = [4]string{"ingress", "tcp", "443", "preset:cloudflare"}

// A source_preset rule reads back as the one rule written, although the API
// stores one rule per range: the expansion never shows as a change.
func TestSourcePresetRuleReadsBackAsWritten(t *testing.T) {
	s := testSchema(t)
	api := seeded()
	resp := resource.CreateResponse{State: emptyState(s)}
	newTestResource(api).Create(ctx, resource.CreateRequest{Plan: planFor(s, "", "edge", https, ssh)}, &resp)
	if resp.Diagnostics.HasError() {
		t.Fatal(errorText(resp.Diagnostics))
	}
	if n := len(api.groups[len(api.groups)-1].Rules); n != 4 {
		t.Fatalf("the API holds %d rules, want 4 (3 expanded + ssh)", n)
	}
	m := getModel(t, resp.State)
	if len(m.Rules.Elements()) != 2 {
		t.Fatalf("state has %d rules, want the 2 written", len(m.Rules.Elements()))
	}
	var rules []ruleModel
	m.Rules.ElementsAs(ctx, &rules, false)
	found := false
	for _, r := range rules {
		if r.SourcePreset.ValueString() == "cloudflare" {
			found = r.CIDR.IsNull()
		}
	}
	if !found {
		t.Fatalf("rules = %+v, want the preset rule with a null cidr", rules)
	}
	want, _ := rulesFromSet(ctx, m.Rules)
	if !sameRules(api.groups[len(api.groups)-1].Rules, want) {
		t.Fatal("the expanded rules must compare equal to the one written, or every update would wait forever")
	}
}

func TestCollapseExpandedKeepsDistinctPorts(t *testing.T) {
	cf := "cloudflare"
	got := collapseExpanded([]client.SecurityGroupRule{
		{Direction: "ingress", Protocol: "tcp", PortRange: "443", CIDR: "173.245.48.0/20", SourcePreset: &cf},
		{Direction: "ingress", Protocol: "tcp", PortRange: "443", CIDR: "103.21.244.0/22", SourcePreset: &cf},
		{Direction: "ingress", Protocol: "tcp", PortRange: "80", CIDR: "173.245.48.0/20", SourcePreset: &cf},
		{Direction: "ingress", Protocol: "tcp", PortRange: "22", CIDR: "10.0.0.0/8"},
	})
	if len(got) != 3 || got[0].CIDR != "" || got[2].SourcePreset != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestSourcePresetValidation(t *testing.T) {
	str := types.StringValue
	null := types.StringNull()
	for name, tc := range map[string]struct {
		r    ruleModel
		want string
	}{
		"neither":        {ruleModel{Direction: str("ingress"), Protocol: str("tcp"), CIDR: null, SourcePreset: null}, "needs a source"},
		"both":           {ruleModel{Direction: str("ingress"), Protocol: str("tcp"), CIDR: str("10.0.0.0/8"), SourcePreset: str("cloudflare")}, "not both"},
		"unknown preset": {ruleModel{Direction: str("ingress"), Protocol: str("tcp"), CIDR: null, SourcePreset: str("akamai")}, "must be \"cloudflare\""},
		"egress":         {ruleModel{Direction: str("egress"), Protocol: str("tcp"), CIDR: null, SourcePreset: str("cloudflare")}, "ingress rules only"},
	} {
		got := strings.Join(validateRule(tc.r), "\n")
		if !strings.Contains(got, tc.want) {
			t.Errorf("%s: problems = %q, want %q", name, got, tc.want)
		}
	}
	if p := validateRule(ruleModel{Direction: str("ingress"), Protocol: str("tcp"), PortRange: str("443"), CIDR: null, SourcePreset: str("cloudflare")}); len(p) != 0 {
		t.Errorf("a valid preset rule: %v", p)
	}
}
