package provider

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAccProjectResource(t *testing.T) {
	resourceName := "synapse_project.test"

	resource.Test(t, resource.TestCase{
		PreCheck:                 func() { testAccPreCheck(t) },
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// Create and verify
			{
				Config: testAccProjectResourceConfig("TF Acceptance Test Project", "Created by Terraform acceptance tests"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", "TF Acceptance Test Project"),
					resource.TestCheckResourceAttr(resourceName, "description", "Created by Terraform acceptance tests"),
					resource.TestCheckResourceAttrSet(resourceName, "id"),
					resource.TestCheckResourceAttrSet(resourceName, "etag"),
					resource.TestCheckResourceAttrSet(resourceName, "created_on"),
					resource.TestCheckResourceAttrSet(resourceName, "created_by"),
				),
			},
			// Import by syn ID
			{
				ResourceName:      resourceName,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Update name and description
			{
				Config: testAccProjectResourceConfig("TF Acceptance Test Project (updated)", "Updated by Terraform"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(resourceName, "name", "TF Acceptance Test Project (updated)"),
					resource.TestCheckResourceAttr(resourceName, "description", "Updated by Terraform"),
					resource.TestCheckResourceAttrSet(resourceName, "etag"),
				),
			},
		},
	})
}

func testAccProjectResourceConfig(name, description string) string {
	return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_project" "test" {
  name        = %q
  description = %q
}
`, name, description)
}

// TestProjectResource runs the project lifecycle against the fake Synapse.
func TestProjectResource(t *testing.T) {
	fake := newFakeSynapse(t)
	addr := "synapse_project.test"
	sameID := statecheck.CompareValue(compare.ValuesSame())

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             coreTestCheckNoneLeft(fake, synapse.ProjectConcreteType),
		Steps: []resource.TestStep{
			{
				Config: testAccProjectResourceConfig("Fake Project", "First description"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "Fake Project"),
					resource.TestCheckResourceAttr(addr, "description", "First description"),
					resource.TestCheckResourceAttrSet(addr, "etag"),
					resource.TestCheckResourceAttr(addr, "created_by", fakeUserID),
					coreTestCheckEntity(fake, addr, map[string]string{
						"name": "Fake Project", "description": "First description", "parentId": fakeRootID,
						"concreteType": synapse.ProjectConcreteType,
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(addr, tfjsonpath.New("id"))},
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				Config: testAccProjectResourceConfig("Fake Project (renamed)", "Second description"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "Fake Project (renamed)"),
					coreTestCheckEntity(fake, addr, map[string]string{"name": "Fake Project (renamed)", "description": "Second description"}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(addr, tfjsonpath.New("id"))},
			},
		},
	})
}

func TestProjectResourceRecreatedWhenDeletedOutside(t *testing.T) {
	fake := newFakeSynapse(t)
	addr := "synapse_project.test"
	var firstID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testAccProjectResourceConfig("Gone Project", "d"),
				Check:  coreTestCaptureID(addr, &firstID),
			},
			{
				PreConfig: func() {
					fake.mu.Lock()
					fake.deleteEntity(firstID)
					fake.mu.Unlock()
				},
				Config: testAccProjectResourceConfig("Gone Project", "d"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
				Check: func(s *terraform.State) error {
					id, err := coreTestID(s, addr)
					if err != nil {
						return err
					}
					if id == firstID {
						return fmt.Errorf("project was not recreated: still %s", id)
					}
					return nil
				},
			},
		},
	})
}

// ── helpers shared by the core resource tests ───────────────────────────────

// coreTestID returns the ID of a resource in the Terraform state.
func coreTestID(s *terraform.State, addr string) (string, error) {
	rs, ok := s.RootModule().Resources[addr]
	if !ok {
		return "", fmt.Errorf("%s is not in the state", addr)
	}
	return rs.Primary.ID, nil
}

// coreTestAttr returns an attribute of a resource in the Terraform state.
func coreTestAttr(s *terraform.State, addr, attr string) (string, error) {
	rs, ok := s.RootModule().Resources[addr]
	if !ok {
		return "", fmt.Errorf("%s is not in the state", addr)
	}
	return rs.Primary.Attributes[attr], nil
}

// coreTestCaptureID stores a resource's ID for later steps.
func coreTestCaptureID(addr string, into *string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := coreTestID(s, addr)
		*into = id
		return err
	}
}

// coreTestCheckEntity checks string fields of the entity a resource manages,
// as the fake stores it. A want value of "" means the field must be absent.
func coreTestCheckEntity(fake *fakeSynapse, addr string, want map[string]string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := coreTestID(s, addr)
		if err != nil {
			return err
		}
		e, ok := fake.Entity(id)
		if !ok {
			return fmt.Errorf("%s (%s) does not exist in the fake", addr, id)
		}
		for k, v := range want {
			if got := fieldString(e, k); got != v {
				return fmt.Errorf("%s (%s) field %s = %q, want %q", addr, id, k, got, v)
			}
		}
		return nil
	}
}

// coreTestCheckNoneLeft checks that no entity of the type is left.
func coreTestCheckNoneLeft(fake *fakeSynapse, concreteType string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if ids := fake.EntitiesOfType(concreteType); len(ids) > 0 {
			return fmt.Errorf("%s left after destroy: %v", concreteType, ids)
		}
		return nil
	}
}

// coreTestSummary renders ACL entries as sorted "principal=ACCESS,ACCESS"
// strings. Principals are given by name (e.g. "me", "team") through names.
func coreTestSummary(entries []synapse.ResourceAccess, names map[int64]string) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		access := append([]string(nil), e.AccessType...)
		sort.Strings(access)
		name, ok := names[e.PrincipalID]
		if !ok {
			name = strconv.FormatInt(e.PrincipalID, 10)
		}
		out = append(out, name+"="+strings.Join(access, ","))
	}
	sort.Strings(out)
	return out
}

// coreTestNames maps well-known principals and the fake user to short names.
func coreTestNames() map[int64]string {
	me, _ := strconv.ParseInt(fakeUserID, 10, 64)
	return map[int64]string{me: "me", 273948: "AUTHENTICATED_USERS", 273949: "PUBLIC"}
}

// coreTestCheckLocalACL checks the local ACL of the entity a resource
// manages. With want nil, the entity must have no local ACL (inherit).
// teamAddr, if set, names the synapse_team whose ID is shown as "team".
func coreTestCheckLocalACL(fake *fakeSynapse, addr, teamAddr string, want []string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := coreTestID(s, addr)
		if err != nil {
			return err
		}
		names := coreTestNames()
		if teamAddr != "" {
			teamID, err := coreTestID(s, teamAddr)
			if err != nil {
				return err
			}
			n, _ := strconv.ParseInt(teamID, 10, 64)
			names[n] = "team"
		}
		acl := fake.LocalACL(id)
		if want == nil {
			if acl != nil {
				return fmt.Errorf("%s (%s) has a local ACL %v, want it to inherit", addr, id, coreTestSummary(acl.ResourceAccess, names))
			}
			return nil
		}
		if acl == nil {
			return fmt.Errorf("%s (%s) has no local ACL, want %v", addr, id, want)
		}
		got := coreTestSummary(acl.ResourceAccess, names)
		sort.Strings(want)
		if strings.Join(got, " ") != strings.Join(want, " ") {
			return fmt.Errorf("%s (%s) ACL = %v, want %v", addr, id, got, want)
		}
		return nil
	}
}

const coreTestAdmin = "me=CHANGE_PERMISSIONS,CHANGE_SETTINGS,CREATE,DELETE,DOWNLOAD,MODERATE,READ,UPDATE"
