// Package provider exports the Pantech Dynamics Terraform provider's
// constructor, for programs that embed the provider rather than run it as a
// plugin (for example a bridge that generates another tool's provider from
// this one). Terraform users do not need it.
package provider

import (
	fwprovider "github.com/hashicorp/terraform-plugin-framework/provider"

	internal "github.com/Pantech-Dynamics/terraform-provider-pantechdynamics/internal/provider"
)

// New returns a provider factory for the given release version. It is the
// same provider Terraform runs.
func New(version string) func() fwprovider.Provider {
	return internal.New(version)
}

// NewWithUserAgent is New with a User-Agent product token, such as
// "pulumi-pantech/1.0.0", sent in front of the provider's own token on every
// API call, so the embedding program's traffic is identified as its own. An
// empty or invalid product (control characters, non-ASCII, over 200
// characters) is left out.
func NewWithUserAgent(version, product string) func() fwprovider.Provider {
	return internal.NewWithUserAgent(version, product)
}
