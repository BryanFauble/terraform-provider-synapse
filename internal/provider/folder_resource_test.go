package provider

import (
	"fmt"
	"regexp"
	"testing"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-testing/compare"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/statecheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func testFolderConfig(parent, description string) string {
	desc := ""
	if description != "" {
		desc = fmt.Sprintf("description = %q", description)
	}
	return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_project" "p" {
  name = "Folder Test Project"
}

resource "synapse_folder" "a" {
  name      = "A"
  parent_id = synapse_project.p.id
}

resource "synapse_folder" "b" {
  name      = "B"
  parent_id = synapse_project.p.id
}

resource "synapse_folder" "c" {
  name      = "C"
  parent_id = synapse_folder.%s.id
  %s
}
`, parent, desc)
}

func TestFolderResource(t *testing.T) {
	fake := newFakeSynapse(t)
	addr := "synapse_folder.c"
	sameID := statecheck.CompareValue(compare.ValuesSame())
	var innerID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             coreTestCheckNoneLeft(fake, synapse.FolderConcreteType),
		Steps: []resource.TestStep{
			{
				Config: testFolderConfig("a", "Raw files"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "name", "C"),
					resource.TestCheckResourceAttr(addr, "description", "Raw files"),
					resource.TestCheckResourceAttrPair(addr, "parent_id", "synapse_folder.a", "id"),
					resource.TestCheckResourceAttrSet(addr, "etag"),
					resource.TestCheckResourceAttr(addr, "created_by", fakeUserID),
					coreTestCheckEntity(fake, addr, map[string]string{"description": "Raw files", "concreteType": synapse.FolderConcreteType}),
					// Put something in C that Terraform does not manage.
					func(s *terraform.State) error {
						id, err := coreTestID(s, addr)
						if err != nil {
							return err
						}
						fake.mu.Lock()
						defer fake.mu.Unlock()
						e, status, reason := fake.createEntity(map[string]interface{}{
							"concreteType": synapse.FolderConcreteType, "name": "inner", "parentId": id,
						})
						if e == nil {
							return fmt.Errorf("creating inner folder: %d %s", status, reason)
						}
						innerID = fieldString(e, "id")
						return nil
					},
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(addr, tfjsonpath.New("id"))},
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Changing parent_id moves the folder in place, with its contents.
			{
				Config: testFolderConfig("b", "Moved files"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "parent_id", "synapse_folder.b", "id"),
					resource.TestCheckResourceAttr(addr, "description", "Moved files"),
					func(s *terraform.State) error {
						b, err := coreTestID(s, "synapse_folder.b")
						if err != nil {
							return err
						}
						return coreTestCheckEntity(fake, addr, map[string]string{"parentId": b, "description": "Moved files"})(s)
					},
					func(s *terraform.State) error {
						c, err := coreTestID(s, addr)
						if err != nil {
							return err
						}
						inner, ok := fake.Entity(innerID)
						if !ok {
							return fmt.Errorf("the folder's contents (%s) were lost in the move", innerID)
						}
						if got := fieldString(inner, "parentId"); got != c {
							return fmt.Errorf("inner folder parent = %s, want %s", got, c)
						}
						return nil
					},
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(addr, tfjsonpath.New("id"))},
			},
			// Removing the description clears it.
			{
				Config: testFolderConfig("b", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(addr, "description"),
					coreTestCheckEntity(fake, addr, map[string]string{"description": ""}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(addr, tfjsonpath.New("id"))},
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
		},
	})
}

func TestFolderResourceNameClash(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "synapse" {}

resource "synapse_project" "p" {
  name = "Clash Project"
}

resource "synapse_folder" "one" {
  name      = "Same"
  parent_id = synapse_project.p.id
}

resource "synapse_folder" "two" {
  name      = "Same"
  parent_id = synapse_folder.one.parent_id
  depends_on = [synapse_folder.one]
}
`,
				ExpectError: regexp.MustCompile(`already\s+exists`),
			},
		},
	})
}

func TestFolderResourceEmptyDescriptionRejected(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "synapse" {}

resource "synapse_folder" "f" {
  name        = "F"
  parent_id   = "syn1"
  description = ""
}
`,
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?s)description.*length`),
			},
		},
	})
}
