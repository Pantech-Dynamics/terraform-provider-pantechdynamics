package images

import (
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

func agentCatalog() *fakeAPI {
	return &fakeAPI{images: []client.Image{
		{ID: "img_1", Slug: "ubuntu-24-04", Zones: []string{"af-abj-1", "af-abj-2"}, AgentSupported: true, AgentZones: []string{"af-abj-1", "af-abj-2"}},
		{ID: "img_2", Slug: "windows-server-2025", Zones: []string{"af-abj-1", "af-abj-2"}, AgentZones: []string{"af-abj-1"}},
		{ID: "img_3", Slug: "debian-12", Zones: []string{"af-abj-1"}, AgentZones: []string{}},
		// An older API: agent_supported only.
		{ID: "img_4", Slug: "ubuntu-26-04", Zones: []string{"af-abj-2"}, AgentSupported: true},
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
	want := map[string][]string{
		"ubuntu-24-04":        {"af-abj-1", "af-abj-2"},
		"windows-server-2025": {"af-abj-1"},
		"debian-12":           {},
		"ubuntu-26-04":        {"af-abj-2"},
	}
	for _, img := range got.Images {
		if g := strs(img.AgentZones); !slices.Equal(g, want[img.Slug.ValueString()]) {
			t.Errorf("%s agent_zones = %v, want %v", img.Slug.ValueString(), g, want[img.Slug.ValueString()])
		}
	}
}

func TestSingleReadExposesAgentZones(t *testing.T) {
	resp := readOne(t, agentCatalog(), "windows-server-2025")
	if resp.Diagnostics.HasError() {
		t.Fatal(resp.Diagnostics)
	}
	var got singleModel
	resp.Diagnostics.Append(resp.State.Get(ctx, &got)...)
	if g := strs(got.AgentZones); !slices.Equal(g, []string{"af-abj-1"}) {
		t.Errorf("agent_zones = %v", g)
	}
}
