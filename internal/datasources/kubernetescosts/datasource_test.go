package kubernetescosts

import (
	"testing"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

// Unpriced amounts stay null, so a report never shows a cost of 0 for
// nodes that could not be priced.
func TestFromAPIResponseUnpriced(t *testing.T) {
	ns := "shop"
	m := fromAPIResponse(&client.KubernetesCosts{
		ClusterID: "k8s_1", From: "2026-12-03", To: "2027-01-02", GroupBy: "namespace",
		Status: client.KubernetesCostStatus{State: "waiting"},
		Items:  []client.KubernetesCostItem{{Namespace: &ns, CPURequestCoreHours: 1.5}},
		Daily:  []client.KubernetesCostDay{{Date: "2026-12-03"}},
	})
	if m.ID.ValueString() != "k8s_1/2026-12-03/2027-01-02/namespace" {
		t.Errorf("id = %s", m.ID)
	}
	if !m.TotalMinor.IsNull() || !m.Currency.IsNull() || m.Forecast != nil || m.Priced.ValueBool() {
		t.Errorf("unpriced amounts must be null: %+v", m)
	}
	if !m.Items[0].CostMinor.IsNull() || m.Items[0].CPURequestCoreHours.ValueFloat64() != 1.5 || !m.Items[0].Workload.IsNull() {
		t.Errorf("item = %+v", m.Items[0])
	}
	if !m.Daily[0].TotalMinor.IsNull() {
		t.Errorf("day = %+v", m.Daily[0])
	}
}
