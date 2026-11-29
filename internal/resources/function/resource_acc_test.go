package function_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/client"
	"github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/provider"
)

// Acceptance tests run only with TF_ACC=1, against the staging API
// (PANTECHDYNAMICS_BASE_URL, PANTECHDYNAMICS_API_KEY) and PANTECHDYNAMICS_TEST_ZONE.
// A function costs nothing while it is not called; each test function is named
// tfacc-* and deleted again.
var protoV6Factories = map[string]func() (tfprotov6.ProviderServer, error){
	"pantechdynamics": providerserver.NewProtocol6WithError(provider.New("test")()),
}

func requireAcc(t *testing.T) {
	t.Helper()
	if os.Getenv("TF_ACC") == "" {
		t.Skip("set TF_ACC=1 to run acceptance tests")
	}
}

func preCheck(t *testing.T) {
	t.Helper()
	for _, env := range []string{"PANTECHDYNAMICS_BASE_URL", "PANTECHDYNAMICS_API_KEY", "PANTECHDYNAMICS_TEST_ZONE"} {
		if os.Getenv(env) == "" {
			t.Fatalf("%s must be set for acceptance tests", env)
		}
	}
}

func config(name, code, auth string) string {
	return fmt.Sprintf(`
resource "pantechdynamics_function" "test" {
  name            = %q
  zone_id         = %q
  auth            = %q
  runtime         = "nodejs24"
  source_filename = "index.mjs"
  source_code     = %q
  environment     = { GREETING = "hello" }
}

resource "pantechdynamics_function_key" "ci" {
  function_id = pantechdynamics_function.test.id
  name        = "ci"
}

resource "pantechdynamics_function_schedule" "daily" {
  function_id = pantechdynamics_function.test.id
  expression  = "0 6 * * *"
  time_zone   = "Africa/Lagos"
  input       = jsonencode({ report = "daily" })
  enabled     = false
}
`, name, os.Getenv("PANTECHDYNAMICS_TEST_ZONE"), auth, code)
}

// Create serves version 1; new code builds version 2; auth changes in place;
// import adopts it; a function deleted outside Terraform is created again.
func TestAccFunction(t *testing.T) {
	requireAcc(t)
	name := "tfacc-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)
	v1 := `export const handler = () => ({ status: 200, body: process.env.GREETING })`
	v2 := `export const handler = () => ({ status: 200, body: "v2" })`
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             checkDestroyed,
		Steps: []resource.TestStep{
			{
				Config: config(name, v1, "key"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestMatchResourceAttr("pantechdynamics_function.test", "id", regexp.MustCompile(`^fn_`)),
					resource.TestCheckResourceAttr("pantechdynamics_function.test", "active_version", "1"),
					resource.TestCheckResourceAttr("pantechdynamics_function.test", "handler", "index.handler"),
					resource.TestMatchResourceAttr("pantechdynamics_function.test", "url", regexp.MustCompile(`^https://`)),
					resource.TestCheckResourceAttrSet("pantechdynamics_function_key.ci", "key"),
					resource.TestCheckResourceAttr("pantechdynamics_function_schedule.daily", "enabled", "false"),
				),
			},
			{
				Config: config(name, v2, "public"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("pantechdynamics_function.test", "active_version", "2"),
					resource.TestCheckResourceAttr("pantechdynamics_function.test", "auth", "public"),
				),
			},
			{
				ResourceName:            "pantechdynamics_function.test",
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"source_code", "source_filename", "timeouts"},
			},
			{
				PreConfig: func() { deleteOutside(t, "pantechdynamics_function.test") },
				Config:    config(name, v2, "public"),
				Check:     resource.TestCheckResourceAttr("pantechdynamics_function.test", "active_version", "1"),
			},
		},
	})
}

// A build that fails names the error.
func TestAccFunctionBuildFailure(t *testing.T) {
	requireAcc(t)
	name := "tfacc-" + acctest.RandStringFromCharSet(8, acctest.CharSetAlphaNum)
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		CheckDestroy:             checkDestroyed,
		Steps: []resource.TestStep{{
			Config: fmt.Sprintf(`
resource "pantechdynamics_function" "bad" {
  name            = %q
  zone_id         = %q
  runtime         = "go1.25"
  source_filename = "handler.go"
  source_code     = "package main\n\nfunc Handler() {}\n"
}`, name, os.Getenv("PANTECHDYNAMICS_TEST_ZONE")),
			ExpectError: regexp.MustCompile(`Function build failed`),
		}},
	})
}

// deleteOutside deletes the tfacc-* functions behind Terraform's back.
func deleteOutside(t *testing.T, _ string) {
	t.Helper()
	c := apiClient(t)
	fs, err := c.ListFunctions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fs {
		if regexp.MustCompile(`^tfacc-`).MatchString(f.Name) && f.ID != "" {
			if err := c.DeleteFunction(context.Background(), f.ID); err != nil {
				t.Fatal(err)
			}
			if err := c.WaitForFunctionGone(context.Background(), f.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func apiClient(t *testing.T) *client.Client {
	t.Helper()
	c, err := client.New(os.Getenv("PANTECHDYNAMICS_BASE_URL"), os.Getenv("PANTECHDYNAMICS_API_KEY"), "test")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func checkDestroyed(s *terraform.State) error {
	c, err := client.New(os.Getenv("PANTECHDYNAMICS_BASE_URL"), os.Getenv("PANTECHDYNAMICS_API_KEY"), "test")
	if err != nil {
		return err
	}
	for _, rs := range s.RootModule().Resources {
		if rs.Type != "pantechdynamics_function" {
			continue
		}
		if _, err := c.GetFunction(context.Background(), rs.Primary.ID); !errors.Is(err, client.ErrNotFound) {
			return fmt.Errorf("function %s still exists (%v)", rs.Primary.ID, err)
		}
	}
	return nil
}
