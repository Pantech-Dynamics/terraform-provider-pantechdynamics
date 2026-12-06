package goal_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
)

// Acceptance tests run only with TF_ACC=1, against the staging API
// (PANTECHDYNAMICS_BASE_URL, PANTECHDYNAMICS_API_KEY). A goal costs nothing,
// and a cleanup_storage goal that asks for every change changes nothing by
// itself; each test goal is named tfacc-* and deleted again.

func requireAcc(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run acceptance tests")
	}
	for _, env := range []string{"PANTECHDYNAMICS_BASE_URL", "PANTECHDYNAMICS_API_KEY"} {
		if os.Getenv(env) == "" {
			t.Fatalf("%s must be set for acceptance tests", env)
		}
	}
}

func apiClient(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.New(os.Getenv("PANTECHDYNAMICS_BASE_URL"), os.Getenv("PANTECHDYNAMICS_API_KEY"), "tfacc")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func accConfig(name, status string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_goal" "test" {
  name     = %q
  kind     = "cleanup_storage"
  template = { snapshots = true }
  status   = %q
}`, name, status)
}

// Create, pause in place, import, drift (deleted outside Terraform) and destroy.
func TestAccGoal(t *testing.T) {
	requireAcc(t)
	name := "tfacc-" + acctest.RandString(8)
	const addr = "pantechdynamics_goal.test"
	var id string
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: factories(),
		CheckDestroy: func(*terraform.State) error {
			if id == "" {
				return nil
			}
			if _, err := apiClient(t).GetGoal(context.Background(), id); !errors.Is(err, client.ErrNotFound) {
				return fmt.Errorf("goal %s still there after destroy: %v", id, err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: accConfig(name, "active"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "approval_mode", "ask_every_change"),
					resource.TestCheckResourceAttr(addr, "template.snapshots", "true"),
					func(s *terraform.State) error { id = s.RootModule().Resources[addr].Primary.ID; return nil },
				),
			},
			{
				Config: accConfig(name, "paused"),
				Check:  resource.TestCheckResourceAttr(addr, "paused_reason", "paused_by_member"),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{
				PreConfig: func() {
					if err := apiClient(t).DeleteGoal(context.Background(), id); err != nil {
						t.Fatal(err)
					}
				},
				Config:             accConfig(name, "paused"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
