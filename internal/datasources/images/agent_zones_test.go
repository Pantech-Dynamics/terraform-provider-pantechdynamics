package images

import (
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

func agentCatalog() *fakeAPI {
	return &fakeAPI{images: []client.Image{
		{ID: "img_1", Slug: "ubuntu-24-04", Zones: []string{"af-abj-1", "af-abj-2"}, AgentSupported: true, AgentZones: []string{"af-abj-1", "af-abj-2"}, DynamicIPZones: []string{"af-abj-1", "af-abj-2"}},
		{ID: "img_2", Slug: "windows-server-2025", Zones: []string{"af-abj-1", "af-abj-2"}, AgentZones: []string{"af-abj-1"}, DynamicIPZones: []string{"af-abj-1"}},
		{ID: "img_3", Slug: "debian-12", Zones: []string{"af-abj-1"}, AgentZones: []string{}},
		// An older API: agent_supported only.
		{ID: "img_4", Slug: "ubuntu-26-04", Zones: []string{"af-abj-2"}, AgentSupported: true},
		// The agent and no dynamic IP.
		{ID: "img_5", Slug: "rocky-linux-8", Zones: []string{"af-abj-1"}, AgentSupported: true, AgentZones: []string{"af-abj-1"}, DynamicIPZones: []string{}},
	}}
}

func strs(in []types.String) []string {
	out := []string{}
	for _, s := range in {
		out = append(out, s.ValueString())
	}
	return out
}

func TestReadExposesAgentZones(t *testing.T) {
	resp := read(t, agentCatalog())
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got model
	resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
	want := map[string]struct{ agent, dynamicIP []string }{
		"ubuntu-24-04":        {[]string{"af-abj-1", "af-abj-2"}, []string{"af-abj-1", "af-abj-2"}},
		"windows-server-2025": {[]string{"af-abj-1"}, []string{"af-abj-1"}},
		"debian-12":           {},
		"ubuntu-26-04":        {[]string{"af-abj-2"}, []string{"af-abj-2"}},
		"rocky-linux-8":       {[]string{"af-abj-1"}, nil},
	}
	for _, img := range got.Images {
		slug := img.Slug.ValueString()
		if g := strs(img.AgentZones); !slices.Equal(g, want[slug].agent) {
			t.Errorf("%s agent_zones = %v, want %v", slug, g, want[slug].agent)
		}
		if g := strs(img.DynamicIPZones); !slices.Equal(g, want[slug].dynamicIP) {
			t.Errorf("%s dynamic_ip_zones = %v, want %v", slug, g, want[slug].dynamicIP)
		}
		if img.AgentZones == nil || img.DynamicIPZones == nil {
			t.Errorf("%s: a null list, want an empty one", slug)
		}
	}
}

func TestSingleReadExposesAgentZones(t *testing.T) {
	for slug, dynamicIP := range map[string][]string{"windows-server-2025": {"af-abj-1"}, "rocky-linux-8": {}} {
		resp := readOne(t, agentCatalog(), slug)
		if resp.Diagnostics.HasError() {
			t.Fatal(resp.Diagnostics)
		}
		var got singleModel
		resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
		if g := strs(got.AgentZones); !slices.Equal(g, []string{"af-abj-1"}) {
			t.Errorf("%s agent_zones = %v", slug, g)
		}
		if g := strs(got.DynamicIPZones); !slices.Equal(g, dynamicIP) {
			t.Errorf("%s dynamic_ip_zones = %v", slug, g)
		}
	}
}
