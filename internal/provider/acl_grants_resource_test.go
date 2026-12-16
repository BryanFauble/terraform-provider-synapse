package provider

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func testGrantsBlock(entity string, grants ...string) string {
	return fmt.Sprintf(`
resource "synapse_acl_grants" "g" {
  entity_id = %s
%s
}
`, entity, strings.Join(grants, "\n"))
}

func testGrant(principal, access string) string {
	return fmt.Sprintf(`
  grant {
    principal_id = %s
    access_type  = %s
  }`, principal, access)
}

func TestACLGrantsResourceInheritingFolder(t *testing.T) {
	fake := newFakeSynapse(t)
	var folderID string
	const outsider = "555=READ"

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// The folder inherits; granting copies the project's ACL down so the
			// creator keeps administrator access.
			{
				Config: testACLConfig(testGrantsBlock("synapse_folder.f.id",
					testGrant("synapse_team.t.id", `["READ", "DOWNLOAD"]`),
					testGrant(`"AUTHENTICATED_USERS"`, `["READ"]`))),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_folder.f", &folderID),
					resource.TestCheckResourceAttrPair("synapse_acl_grants.g", "id", "synapse_folder.f", "id"),
					resource.TestCheckResourceAttr("synapse_acl_grants.g", "grant.#", "2"),
					resource.TestCheckTypeSetElemNestedAttrs("synapse_acl_grants.g", "grant.*", map[string]string{"principal_id": "AUTHENTICATED_USERS"}),
					coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{
						coreTestAdmin, "team=DOWNLOAD,READ", "AUTHENTICATED_USERS=READ",
					}),
					// Someone grants access outside Terraform.
					func(*terraform.State) error {
						acl := fake.LocalACL(folderID)
						fake.SetLocalACL(folderID, append(acl.ResourceAccess, synapse.ResourceAccess{PrincipalID: 555, AccessType: []string{"READ"}}))
						return nil
					},
				),
			},
			// Updating changes and removes only managed principals; the outside
			// grant and the creator are left alone.
			{
				Config: testACLConfig(testGrantsBlock("synapse_folder.f.id",
					testGrant("synapse_team.t.id", `["READ"]`),
					testGrant(`"PUBLIC"`, `["READ"]`))),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("synapse_acl_grants.g", plancheck.ResourceActionUpdate)},
				},
				Check: coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{
					coreTestAdmin, "team=READ", "PUBLIC=READ", outsider,
				}),
			},
			// The local ACL is deleted outside Terraform: the grants are re-applied
			// by copying the inherited ACL down again.
			{
				PreConfig: func() { fake.SetLocalACL(folderID, nil) },
				Config: testACLConfig(testGrantsBlock("synapse_folder.f.id",
					testGrant("synapse_team.t.id", `["READ"]`),
					testGrant(`"PUBLIC"`, `["READ"]`))),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("synapse_acl_grants.g", plancheck.ResourceActionUpdate)},
				},
				Check: coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{
					coreTestAdmin, "team=READ", "PUBLIC=READ",
				}),
			},
			// This resource created the folder's local ACL, so destroying it
			// restores inheritance.
			{
				Config: testACLConfig(""),
				Check:  coreTestCheckLocalACL(fake, "synapse_folder.f", "", nil),
			},
		},
	})
}

func TestACLGrantsResourceProject(t *testing.T) {
	fake := newFakeSynapse(t)
	var projectID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testACLConfig(testGrantsBlock("synapse_project.p.id",
					testGrant("synapse_team.t.id", `["READ", "DOWNLOAD", "CREATE"]`))),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_project.p", &projectID),
					coreTestCheckLocalACL(fake, "synapse_project.p", "synapse_team.t", []string{coreTestAdmin, "team=CREATE,DOWNLOAD,READ"}),
				),
			},
			// Granting the creator through the resource and then dropping it
			// would remove their access, so only the team is ever managed here.
			// Destroying the resource removes only its own principals.
			{
				Config: testACLConfig(""),
				Check: func(*terraform.State) error {
					acl := fake.LocalACL(projectID)
					if acl == nil {
						return fmt.Errorf("project %s lost its ACL", projectID)
					}
					if got := coreTestSummary(acl.ResourceAccess, coreTestNames()); len(got) != 1 || got[0] != coreTestAdmin {
						return fmt.Errorf("project ACL = %v, want only the creator", got)
					}
					return nil
				},
			},
		},
	})
}

func TestACLGrantsResourceFolderWithOwnACL(t *testing.T) {
	fake := newFakeSynapse(t)
	var folderID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			// The folder already has a local ACL (made outside the grants
			// resource) before the grants are added.
			{
				Config: testACLConfig(""),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_folder.f", &folderID),
					func(*terraform.State) error {
						fake.SetLocalACL(folderID, []synapse.ResourceAccess{
							{PrincipalID: 1000, AccessType: []string{"CHANGE_PERMISSIONS", "READ"}},
							{PrincipalID: 777, AccessType: []string{"READ"}},
						})
						return nil
					},
				),
			},
			{
				Config: testACLConfig(testGrantsBlock("synapse_folder.f.id", testGrant("synapse_team.t.id", `["READ"]`))),
				Check:  coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{"me=CHANGE_PERMISSIONS,READ", "777=READ", "team=READ"}),
			},
			// It did not create the local ACL, so destroying keeps it and removes
			// only the team.
			{
				Config: testACLConfig(""),
				Check:  coreTestCheckLocalACL(fake, "synapse_folder.f", "", []string{"me=CHANGE_PERMISSIONS,READ", "777=READ"}),
			},
		},
	})
}

func TestACLGrantsResourceImport(t *testing.T) {
	newFakeSynapse(t)
	config := testACLConfig(testGrantsBlock("synapse_folder.f.id", testGrant("synapse_team.t.id", `["READ"]`)))

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: config},
			// Importing by entity ID manages no principals yet, so the next
			// plan adds the configured grants instead of revoking the
			// creator's access.
			{
				ResourceName:      "synapse_acl_grants.g",
				ImportState:       true,
				ImportStateIdFunc: func(s *terraform.State) (string, error) { return coreTestID(s, "synapse_folder.f") },
				ImportStateCheck: func(states []*terraform.InstanceState) error {
					if len(states) != 1 {
						return fmt.Errorf("imported %d states, want 1", len(states))
					}
					attrs := states[0].Attributes
					if attrs["grant.#"] != "0" {
						return fmt.Errorf("imported grants = %s, want 0: %v", attrs["grant.#"], attrs)
					}
					if attrs["entity_id"] != states[0].ID {
						return fmt.Errorf("entity_id %q != id %q", attrs["entity_id"], states[0].ID)
					}
					return nil
				},
			},
		},
	})
}

// An import block adopts an existing local ACL: the configured grants are
// added and every other entry, the creator's included, is kept.
func TestACLGrantsResourceImportBlockKeepsOtherEntries(t *testing.T) {
	f := newFakeSynapse(t)
	var folderID string
	creator, _ := strconv.ParseInt(fakeUserID, 10, 64)
	config := testACLConfig(testGrantsBlock("synapse_folder.f.id", testGrant("synapse_team.t.id", `["READ"]`)) + `
import {
  to = synapse_acl_grants.g
  id = synapse_folder.f.id
}
`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: testACLConfig(""), Check: coreTestCaptureID("synapse_folder.f", &folderID)},
			{
				PreConfig: func() {
					f.SetLocalACL(folderID, []synapse.ResourceAccess{
						{PrincipalID: creator, AccessType: fakeAdminAccess},
						{PrincipalID: 555, AccessType: []string{"READ"}},
					})
				},
				Config: config,
				Check: func(s *terraform.State) error {
					acl := f.LocalACL(folderID)
					if acl == nil {
						return fmt.Errorf("folder %s lost its local ACL", folderID)
					}
					got := map[int64]bool{}
					for _, e := range acl.ResourceAccess {
						got[e.PrincipalID] = true
					}
					if !got[creator] || !got[555] || len(got) != 3 {
						return fmt.Errorf("ACL entries = %+v, want creator, 555 and the team", acl.ResourceAccess)
					}
					return nil
				},
			},
			{Config: config, PlanOnly: true},
		},
	})
}

func TestACLGrantsResourceValidation(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testACLConfig(testGrantsBlock("synapse_folder.f.id",
					testGrant(`"PUBLIC"`, `["READ"]`), testGrant(`"273949"`, `["DOWNLOAD"]`))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Duplicate principal`),
			},
			{
				Config:      testACLConfig(testGrantsBlock("synapse_folder.f.id", testGrant(`"syn123"`, `["READ"]`))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid principal`),
			},
			{
				Config:      testACLConfig(testGrantsBlock("synapse_folder.f.id", testGrant(`"PUBLIC"`, `["read"]`))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`upper-case access type`),
			},
			{
				Config:      testACLConfig(testGrantsBlock("synapse_folder.f.id", testGrant(`"PUBLIC"`, `[]`))),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`at least 1`),
			},
			{
				Config:      testACLConfig(testGrantsBlock("synapse_folder.f.id")),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`(?i)grant`),
			},
		},
	})
}

// A dynamic grant block over values only known after apply makes the whole
// block set unknown during validation.
func TestACLGrantsResourceUnknownDynamicGrants(t *testing.T) {
	fake := newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testACLConfig(`
resource "synapse_acl_grants" "g" {
  entity_id = synapse_folder.f.id

  dynamic "grant" {
    # The conditional makes the whole collection unknown until apply.
    for_each = synapse_team.t.id == "" ? [] : [synapse_team.t.id]
    content {
      principal_id = grant.value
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
