package datasources_test

import (
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// The instance access data source's failures, which order nothing. Reading a
// real instance's sources is a step of TestAccInstance_lifecycle, which reuses
// the one instance that test pays for.
func TestAccInstanceAccessDataSource_failures(t *testing.T) {
	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { preCheck(t) },
		ProtoV6ProviderFactories: protoV6Factories,
		Steps: []resource.TestStep{
			// Failures first, because the final destroy step reuses the last
			// config, which must therefore be a valid one.
			{
				Config:      `data "pantechdynamics_instance_access" "x" { instance_id = "i-0123456789" }`,
				ExpectError: regexp.MustCompile(`Invalid instance id`),
			},
			{
				Config:      `data "pantechdynamics_instance_access" "x" { instance_id = "vm_tfaccdoesnotexist" }`,
				ExpectError: regexp.MustCompile(`Error reading instance access`),
			},
			{
				Config: `data "pantechdynamics_regions" "all" {}`,
				Check:  resource.TestCheckResourceAttr("data.pantechdynamics_regions.all", "id", "regions"),
			},
		},
	})
}
