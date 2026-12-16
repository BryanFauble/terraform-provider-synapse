package provider

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Every test here starts the fake first, so even a token found by mistake
// is only ever sent to the fake (or to a closed local port).

const profileConfig = `
data "synapse_user_profile" "me" {}
`

func profileStep(providerBlock string) resource.TestStep {
	return resource.TestStep{
		Config: providerBlock + profileConfig,
		Check:  resource.TestCheckResourceAttr("data.synapse_user_profile.me", "id", fakeUserID),
	}
}

func TestProviderMissingToken(t *testing.T) {
	newFakeSynapse(t)
	t.Setenv("SYNAPSE_AUTH_TOKEN", "")
	t.Setenv("HOME", t.TempDir()) // no ~/.synapseConfig

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      `provider "synapse" {}` + profileConfig,
				ExpectError: regexp.MustCompile(`Missing Synapse auth token`),
			},
		},
	})
}

func TestProviderTokenFromSynapseConfig(t *testing.T) {
	newFakeSynapse(t)
	home := t.TempDir()
	config := "[authentication]\nusername = fake-user\nauthtoken = " + fakeToken + "\n"
	if err := os.WriteFile(filepath.Join(home, ".synapseConfig"), []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SYNAPSE_AUTH_TOKEN", "")
	t.Setenv("HOME", home)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    []resource.TestStep{profileStep(`provider "synapse" {}`)},
	})
}

func TestProviderTokenPrecedence(t *testing.T) {
	newFakeSynapse(t)
	t.Setenv("SYNAPSE_AUTH_TOKEN", "wrong-token")
	t.Setenv("HOME", t.TempDir())

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// The environment token is used without auth_token ...
			{
				Config:      `provider "synapse" {}` + profileConfig,
				ExpectError: regexp.MustCompile(`missing or wrong token`),
			},
			// ... and auth_token in the provider block overrides it.
			profileStep(fmt.Sprintf(`provider "synapse" { auth_token = %q }`, fakeToken)),
		},
	})
}

func TestProviderEndpointPrecedence(t *testing.T) {
	fake := newFakeSynapse(t)
	// A closed local port: nothing listens there.
	t.Setenv("SYNAPSE_REPO_ENDPOINT", "http://127.0.0.1:1/repo/v1")

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// The environment endpoint is used without repo_endpoint ...
			{
				Config:      `provider "synapse" {}` + profileConfig,
				ExpectError: regexp.MustCompile(`127\.0\.0\.1:1`),
			},
			// ... repo_endpoint in the provider block overrides it ...
			profileStep(fmt.Sprintf(`provider "synapse" { repo_endpoint = %q }`, fake.srv.URL+"/repo/v1")),
			// ... and an explicit endpoint wins over staging.
			profileStep(fmt.Sprintf(`provider "synapse" {
  staging       = true
  repo_endpoint = %q
  file_endpoint = %q
}`, fake.srv.URL+"/repo/v1", fake.srv.URL+"/file/v1")),
		},
	})
}
