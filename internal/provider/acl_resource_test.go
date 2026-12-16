package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testACLConfig is a project, a folder and a team, plus extra.
func testACLConfig(extra string) string {
	return `
provider "synapse" {}

data "synapse_user_profile" "me" {}

resource "synapse_project" "p" {
  name = "ACL Test Project"
}

resource "synapse_folder" "f" {
  name      = "Restricted"
  parent_id = synapse_project.p.id
}

resource "synapse_team" "t" {
  name = "ACL Test Team"
}
` + extra
}

const coreTestAdminAccess = `["READ", "DOWNLOAD", "CREATE", "UPDATE", "DELETE", "CHANGE_PERMISSIONS", "CHANGE_SETTINGS", "MODERATE"]`

func testACLBlocks(entity string, entries ...string) string {
	return fmt.Sprintf(`
resource "synapse_acl" "acl" {
  entity_id = %s
%s
}
`, entity, strings.Join(entries, "\n"))
}

func testACLEntry(principal, access string) string {
	return fmt.Sprintf(`
  resource_access {
    principal_id = %s
    access_type  = %s
  }`, principal, access)
}

func TestACLResourceProject(t *testing.T) {
	fake := newFakeSynapse(t)
	me := testACLEntry("data.synapse_user_profile.me.id", coreTestAdminAccess)
	team := testACLEntry("synapse_team.t.id", `["READ", "DOWNLOAD"]`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// PUBLIC and AUTHENTICATED_USERS are accepted by name and stay that
			// way in state (the post-apply plan must be empty).
			{
				Config: testACLConfig(testACLBlocks("synapse_project.p.id", me, team,
					testACLEntry(`"PUBLIC"`, `["READ"]`),
					testACLEntry(`"authenticated_users"`, `["READ", "DOWNLOAD"]`))),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair("synapse_acl.acl", "id", "synapse_project.p", "id"),
					resource.TestCheckResourceAttr("synapse_acl.acl", "resource_access.#", "4"),
					resource.TestCheckTypeSetElemNestedAttrs("synapse_acl.acl", "resource_access.*", map[string]string{"principal_id": "PUBLIC"}),
					resource.TestCheckTypeSetElemNestedAttrs("synapse_acl.acl", "resource_access.*", map[string]string{"principal_id": "authenticated_users"}),
					coreTestCheckLocalACL(fake, "synapse_project.p", "synapse_team.t", []string{
						coreTestAdmin, "team=DOWNLOAD,READ", "PUBLIC=READ", "AUTHENTICATED_USERS=DOWNLOAD,READ",
					}),
				),
			},
			// The resource is authoritative: dropping entries removes them.
			{
				Config: testACLConfig(testACLBlocks("synapse_project.p.id", me, team)),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("synapse_acl.acl", plancheck.ResourceActionUpdate)},
				},
				Check: coreTestCheckLocalACL(fake, "synapse_project.p", "synapse_team.t", []string{coreTestAdmin, "team=DOWNLOAD,READ"}),
			},
			// Numeric principal IDs for the well-known groups work too.
			{
				Config: testACLConfig(testACLBlocks("synapse_project.p.id", me, testACLEntry(`"273949"`, `["READ"]`))),
				Check:  coreTestCheckLocalACL(fake, "synapse_project.p", "", []string{coreTestAdmin, "PUBLIC=READ"}),
			},
			// Destroying a project ACL resets it to the current user only.
			{
				Config: testACLConfig(""),
				Check:  coreTestCheckLocalACL(fake, "synapse_project.p", "", []string{coreTestAdmin}),
			},
		},
	})
}

func TestACLResourceFolder(t *testing.T) {
	fake := newFakeSynapse(t)
	me := testACLEntry("data.synapse_user_profile.me.id", coreTestAdminAccess)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testACLConfig(""),
				Check:  coreTestCheckLocalACL(fake, "synapse_folder.f", "", nil),
			},
			// On an inheriting folder the ACL is created, breaking inheritance.
			{
				Config: testACLConfig(testACLBlocks("synapse_folder.f.id", me, testACLEntry("synapse_team.t.id", `["READ"]`))),
				Check:  coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{coreTestAdmin, "team=READ"}),
			},
			{
				ResourceName:      "synapse_acl.acl",
				ImportState:       true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) { return coreTestID(s, "synapse_folder.f") },
				ImportStateVerify: true,
			},
			// Destroying it deletes the folder's ACL, restoring inheritance.
			{
				Config: testACLConfig(""),
				Check:  coreTestCheckLocalACL(fake, "synapse_folder.f", "", nil),
			},
		},
	})
}

func TestACLResourceRejectsDuplicateAndInvalidPrincipals(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testACLConfig(testACLBlocks("synapse_project.p.id",
					testACLEntry(`"PUBLIC"`, `["READ"]`), testACLEntry(`"273949"`, `["DOWNLOAD"]`))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Duplicate principal`),
			},
			{
				Config:      testACLConfig(testACLBlocks("synapse_project.p.id", testACLEntry(`"EVERYONE"`, `["READ"]`))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid principal`),
			},
		},
	})
}

// A dynamic block over values only known after apply makes the whole
// resource_access set unknown during validation.
func TestACLResourceUnknownDynamicEntries(t *testing.T) {
	fake := newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testACLConfig(`
resource "synapse_acl" "acl" {
  entity_id = synapse_folder.f.id

  resource_access {
    principal_id = data.synapse_user_profile.me.id
    access_type  = ` + coreTestAdminAccess + `
  }

  dynamic "resource_access" {
    # The conditional makes the whole collection unknown until apply.
    for_each = synapse_team.t.id == "" ? [] : [synapse_team.t.id]
    content {
      principal_id = resource_access.value
      access_type  = ["READ"]
    }
  }
}
`),
				Check: coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{coreTestAdmin, "team=READ"}),
			},
		},
	})
}

// Destroy tells a project, whose ACL is reset to the caller, from a folder,
// whose local ACL is deleted, by the entity's type. A 403 from deleting a
// folder's ACL used to be taken to mean "this is a project", so the folder's
// ACL was reset to the caller alone.
func TestACLResourceDestroyDetectsProjectsByType(t *testing.T) {
	fake := newFakeSynapse(t)
	var projectID, folderID string
	me := testACLEntry("data.synapse_user_profile.me.id", coreTestAdminAccess)
	team := testACLEntry("synapse_team.t.id", `["READ"]`)
	projectACL := testACLBlocks("synapse_project.p.id", me, team)
	folderACL := `
resource "synapse_acl" "folder" {
  entity_id = synapse_folder.f.id
` + me + team + `
}
`

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testACLConfig(projectACL + folderACL),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_project.p", &projectID),
					coreTestCaptureID("synapse_folder.f", &folderID),
					coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{coreTestAdmin, "team=READ"}),
				),
			},
			// Synapse refuses to delete the folder's ACL: the destroy fails
			// and the ACL is not reset.
			{
				PreConfig:   func() { fake.ForbidACLDelete(folderID, true) },
				Config:      testACLConfig(projectACL),
				ExpectError: regexp.MustCompile(`Error removing the Synapse ACL of syn`),
			},
			{
				PreConfig: func() {
					acl := fake.LocalACL(folderID)
					if acl == nil || len(acl.ResourceAccess) != 2 {
						t.Errorf("after the refused delete, folder ACL = %+v, want it unchanged with the team", acl)
					}
					fake.ForbidACLDelete(folderID, false)
				},
				Config: testACLConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCheckLocalACL(fake, "synapse_folder.f", "", nil),
					coreTestCheckLocalACL(fake, "synapse_project.p", "", []string{coreTestAdmin}),
					func(*terraform.State) error {
						if got := fake.RequestsTo("DELETE", "/repo/v1/entity/"+projectID+"/acl"); len(got) != 0 {
							return fmt.Errorf("asked Synapse to delete the project's ACL %d times; a project is known by its type", len(got))
						}
						if got := fake.RequestsTo("DELETE", "/repo/v1/entity/"+folderID+"/acl"); len(got) != 2 {
							return fmt.Errorf("deleted the folder's ACL %d times, want 2 (refused, then done)", len(got))
						}
						return nil
					},
				),
			},
		},
	})
}
