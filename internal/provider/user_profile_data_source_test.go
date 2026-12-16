package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestUserProfileDataSource(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "synapse" {}

data "synapse_user_profile" "me" {}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("data.synapse_user_profile.me", "id", fakeUserID),
					resource.TestCheckResourceAttr("data.synapse_user_profile.me", "username", "fake-user"),
				),
			},
		},
	})
}
