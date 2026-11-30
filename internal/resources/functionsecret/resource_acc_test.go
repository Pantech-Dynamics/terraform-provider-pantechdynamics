package functionsecret_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/provider"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/resources/functionsecret"
)

// Acceptance tests run only with TF_ACC=1, against the staging API
// (PANTECHDYNAMICS_BASE_URL, PANTECHDYNAMICS_API_KEY). A secret costs nothing;
// each test secret is named TFACC_* and deleted again.
var protoV6Factories = map[string]func() (tfprotov6.ProviderServer, error){
	"pantechdynamics": providerserver.NewProtocol6WithError(provider.New("test")()),
}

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

func config(name, value string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_function_secret" "test" {
  name  = %q
  value = %q
}`, name, value)
}

func apiClient(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.New(os.Getenv("PANTECHDYNAMICS_BASE_URL"), os.Getenv("PANTECHDYNAMICS_API_KEY"), "tfacc")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// Create, change the value in place, import, drift (deleted outside
// Terraform) and destroy.
func TestAccFunctionSecret(t *testing.T) {
	requireAcc(t)
	name := "TFACC_" + strings.ToUpper(acctest.RandString(8))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy: func(*terraform.State) error {
			if _, err := apiClient(t).GetFunctionSecret(context.Background(), name); !errors.Is(err, client.ErrNotFound) {
				return fmt.Errorf("secret %s still there after destroy: %v", name, err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config(name, "one"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("pantechdynamics_function_secret.test", "id", name),
					resource.TestCheckResourceAttr("pantechdynamics_function_secret.test", "digest", functionsecret.Digest("one")),
				),
			},
			{
				Config: config(name, "two"),
				Check:  resource.TestCheckResourceAttr("pantechdynamics_function_secret.test", "digest", functionsecret.Digest("two")),
			},
			{
				ResourceName: "pantechdynamics_function_secret.test", ImportState: true, ImportStateId: name,
				ImportStateVerify: true, ImportStateVerifyIgnore: []string{"value"},
			},
			{
				PreConfig: func() {
					if err := apiClient(t).DeleteFunctionSecret(context.Background(), name); err != nil {
						t.Fatal(err)
					}
				},
				Config:             config(name, "two"),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}
