// Copyright IBM Corp. 2021, 2025
// SPDX-License-Identifier: MPL-2.0

package provider

import (
	"os"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
)

// testAccProtoV6ProviderFactories instantiates the provider for acceptance tests.
var testAccProtoV6ProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"synapse": providerserver.NewProtocol6WithError(New("test")()),
}

// testAccPreCheck ensures SYNAPSE_AUTH_TOKEN is set before any acceptance test runs.
func testAccPreCheck(t *testing.T) {
	t.Helper()
	if v := os.Getenv("SYNAPSE_AUTH_TOKEN"); v == "" {
		t.Fatal("SYNAPSE_AUTH_TOKEN must be set for acceptance tests")
	}
}
