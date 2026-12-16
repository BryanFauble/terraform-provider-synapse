package provider

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// schemaTestClient returns an API client pointed at the fake, for changing
// it "outside Terraform" in PreConfig steps.
func schemaTestClient(f *fakeSynapse) *synapse.Client {
	return synapse.NewClientWithOptions(synapse.Options{
		AuthToken:    fakeToken,
		RepoEndpoint: f.srv.URL + "/repo/v1",
		FileEndpoint: f.srv.URL + "/file/v1",
		MaxRetries:   -1,
	})
}

// schemaTestACLSummary renders ACL entries as sorted "principal=ACCESS,ACCESS" strings.
func schemaTestACLSummary(entries []synapse.ResourceAccess) []string {
	var out []string
	for _, e := range entries {
		access := append([]string(nil), e.AccessType...)
		sort.Strings(access)
		out = append(out, strconv.FormatInt(e.PrincipalID, 10)+"="+strings.Join(access, ","))
	}
	sort.Strings(out)
	return out
}

func schemaTestCheckOrgACL(f *fakeSynapse, name string, want ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		acl := f.OrganizationACL(name)
		if acl == nil {
			return fmt.Errorf("organization %s does not exist", name)
		}
		sort.Strings(want)
		if got := schemaTestACLSummary(acl.ResourceAccess); strings.Join(got, " ") != strings.Join(want, " ") {
			return fmt.Errorf("organization %s ACL = %v, want %v", name, got, want)
		}
		return nil
	}
}

func testSchemaOrganizationConfig(grants string) string {
	return `
provider "synapse" {}

resource "synapse_team" "curators" {
  name = "Org Test Curators"
}

resource "synapse_schema_organization" "test" {
  name = "test.org"
` + grants + `
}
`
}

func TestSchemaOrganizationResource(t *testing.T) {
	fake := newFakeSynapse(t)
	const addr = "synapse_schema_organization.test"
	creator := "1000=CHANGE_PERMISSIONS,CREATE,DELETE,READ,UPDATE"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if fake.OrganizationACL("test.org") != nil {
				return fmt.Errorf("organization test.org still exists")
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Create with grants; the creator keeps its access.
			{
				Config: testSchemaOrganizationConfig(`
  grant {
    principal_id = synapse_team.curators.id
    access_type  = ["CREATE", "READ"]
  }
  grant {
    principal_id = "PUBLIC"
    access_type  = ["READ"]
  }
`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "test.org"),
					resource.TestCheckResourceAttr(addr, "name", "test.org"),
					resource.TestCheckResourceAttrSet(addr, "organization_id"),
					resource.TestCheckResourceAttr(addr, "created_by", fakeUserID),
					resource.TestCheckResourceAttr(addr, "grant.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs(addr, "grant.*", map[string]string{"principal_id": "PUBLIC"}),
					func(s *terraform.State) error {
						team := s.RootModule().Resources["synapse_team.curators"].Primary.ID
						return schemaTestCheckOrgACL(fake, "test.org", creator, team+"=CREATE,READ", "273949=READ")(s)
					},
				),
			},
			// The PUBLIC spelling does not cause a perpetual diff.
			{
				Config: testSchemaOrganizationConfig(`
  grant {
    principal_id = synapse_team.curators.id
    access_type  = ["READ", "CREATE"]
  }
  grant {
    principal_id = "PUBLIC"
    access_type  = ["READ"]
  }
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()},
				},
			},
			// Removing a grant removes only that principal.
			{
				Config: testSchemaOrganizationConfig(`
  grant {
    principal_id = synapse_team.curators.id
    access_type  = ["READ"]
  }
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: func(s *terraform.State) error {
					team := s.RootModule().Resources["synapse_team.curators"].Primary.ID
					return schemaTestCheckOrgACL(fake, "test.org", creator, team+"=READ")(s)
				},
			},
			// Import by name manages no grants until they are applied.
			{
				ResourceName:            addr,
				ImportState:             true,
				ImportStateId:           "test.org",
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"grant"},
			},
			// A grant removed outside Terraform is put back.
			{
				PreConfig: func() {
					client := schemaTestClient(fake)
					org, err := client.GetOrganization(context.Background(), "test.org")
					if err != nil {
						t.Fatal(err)
					}
					acl := fake.OrganizationACL("test.org")
					if err := client.SetOrganizationGrants(context.Background(), org.ID.String(), nil, schemaTestRemoveAllBut(acl.ResourceAccess, 1000)); err != nil {
						t.Fatal(err)
					}
				},
				Config: testSchemaOrganizationConfig(`
  grant {
    principal_id = synapse_team.curators.id
    access_type  = ["READ"]
  }
`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: func(s *terraform.State) error {
					team := s.RootModule().Resources["synapse_team.curators"].Primary.ID
					return schemaTestCheckOrgACL(fake, "test.org", creator, team+"=READ")(s)
				},
			},
			// Renaming replaces the organization.
			{
				Config: `
provider "synapse" {}

resource "synapse_team" "curators" {
  name = "Org Test Curators"
}

resource "synapse_schema_organization" "test" {
  name = "test.renamed"
}
`,
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", "test.renamed"),
					resource.TestCheckResourceAttr(addr, "grant.#", "0"),
					func(*terraform.State) error {
						if fake.OrganizationACL("test.org") != nil {
							return fmt.Errorf("old organization test.org was not deleted")
						}
						return nil
					},
					schemaTestCheckOrgACL(fake, "test.renamed", creator),
				),
			},
		},
	})
}

// schemaTestRemoveAllBut returns every principal of entries except keep.
func schemaTestRemoveAllBut(entries []synapse.ResourceAccess, keep int64) map[int64]bool {
	out := map[int64]bool{}
	for _, e := range entries {
		if e.PrincipalID != keep {
			out[e.PrincipalID] = true
		}
	}
	return out
}

func TestSchemaOrganizationResource_validation(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "synapse" {}

resource "synapse_schema_organization" "test" {
  name = "1bad"
}
`,
				ExpectError: regexp.MustCompile(`organization name must be 6 to 250 characters`),
			},
			{
				Config: `
provider "synapse" {}

resource "synapse_schema_organization" "test" {
  name = "my.sagebionetworks.org"
}
`,
				ExpectError: regexp.MustCompile(`must not contain 'sagebionetworks'`),
			},
			{
				Config: `
provider "synapse" {}

resource "synapse_schema_organization" "test" {
  name = "valid.org"
  grant {
    principal_id = "PUBLIC"
    access_type  = ["READ"]
  }
  grant {
    principal_id = "273949"
    access_type  = ["CREATE"]
  }
}
`,
				ExpectError: regexp.MustCompile(`Duplicate principal`),
			},
		},
	})
}
