package provider

import (
	"fmt"
	"path/filepath"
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

// Destroying grants that copied a folder's ACL down deletes the folder's
// local ACL only if its other entries still match the project's ACL, which
// here also grants AUTHENTICATED_USERS READ.
func TestACLGrantsResourceDestroyRestoresInheritanceOnlyIfUnchanged(t *testing.T) {
	creator, _ := strconv.ParseInt(fakeUserID, 10, 64)
	admin := synapse.ResourceAccess{PrincipalID: creator, AccessType: fakeAdminAccess}
	allUsers := synapse.ResourceAccess{PrincipalID: synapse.WellKnownPrincipals["AUTHENTICATED_USERS"], AccessType: []string{"READ"}}

	cases := []struct {
		name string
		// editCopy changes the folder's copy of the project's ACL by hand.
		editCopy func(fake *fakeSynapse, folderID string)
		// wantAfter is the folder's local ACL after the destroy; nil means it
		// inherits again.
		wantAfter []string
	}{
		{name: "unchanged", wantAfter: nil},
		{
			name: "changed by hand",
			// An administrator removes AUTHENTICATED_USERS from the folder:
			// inheriting would give every registered user READ again.
			editCopy: func(fake *fakeSynapse, folderID string) {
				var kept []synapse.ResourceAccess
				for _, e := range fake.LocalACL(folderID).ResourceAccess {
					if e.PrincipalID != allUsers.PrincipalID {
						kept = append(kept, e)
					}
				}
				fake.SetLocalACL(folderID, kept)
			},
			wantAfter: []string{coreTestAdmin},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fake := newFakeSynapse(t)
			var projectID, folderID string
			resource.UnitTest(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
				Steps: []resource.TestStep{
					{
						Config: testACLConfig(""),
						Check: resource.ComposeAggregateTestCheckFunc(
							coreTestCaptureID("synapse_project.p", &projectID),
							coreTestCaptureID("synapse_folder.f", &folderID),
							func(*terraform.State) error {
								fake.SetLocalACL(projectID, []synapse.ResourceAccess{admin, allUsers})
								return nil
							},
						),
					},
					{
						Config: testACLConfig(testGrantsBlock("synapse_folder.f.id", testGrant("synapse_team.t.id", `["READ", "DOWNLOAD"]`))),
						Check: resource.ComposeAggregateTestCheckFunc(
							coreTestCheckLocalACL(fake, "synapse_folder.f", "synapse_team.t", []string{
								coreTestAdmin, "AUTHENTICATED_USERS=READ", "team=DOWNLOAD,READ",
							}),
							func(*terraform.State) error {
								if c.editCopy != nil {
									c.editCopy(fake, folderID)
								}
								return nil
							},
						),
					},
					{
						Config: testACLConfig(""),
						Check: resource.ComposeAggregateTestCheckFunc(
							coreTestCheckLocalACL(fake, "synapse_folder.f", "", c.wantAfter),
							coreTestCheckLocalACL(fake, "synapse_project.p", "", []string{coreTestAdmin, "AUTHENTICATED_USERS=READ"}),
						),
					},
				},
			})
		})
	}
}

// The test framework does not show warnings, so this test runs the Terraform
// CLI on the synapse_acl_grants example and reads its output.
func TestACLGrantsResourceWarnsWhenInheritanceNotRestored(t *testing.T) {
	fake := newFakeSynapse(t)
	tf := newTerraformRunner(t, "examples/resources/synapse_acl_grants")
	tf.write(filepath.Join(tf.dir, "provider.tf"), `
terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

provider "synapse" {}
`)
	const warning = "Inheritance not restored"
	destroyGrants := func() string {
		out := tf.run("destroy", "-input=false", "-auto-approve", "-target=synapse_acl_grants.raw_data")
		// Undo the CLI's line wrapping and box drawing.
		return strings.Join(strings.Fields(strings.ReplaceAll(out, "│", " ")), " ")
	}

	tf.run("init", "-input=false")
	tf.run("apply", "-input=false", "-auto-approve")
	project, folder := tf.id("synapse_project.study"), tf.id("synapse_folder.raw_data")
	if fake.LocalACL(folder) == nil {
		t.Fatal("the example did not give the folder a local ACL")
	}
	tf.expectNoChanges()

	// Nothing changed by hand: inheritance is restored without a warning.
	if out := destroyGrants(); strings.Contains(out, warning) {
		t.Errorf("warned although the folder's ACL was unchanged:\n%s", out)
	}
	if acl := fake.LocalACL(folder); acl != nil {
		t.Errorf("folder still has a local ACL %+v, want it to inherit", acl.ResourceAccess)
	}

	// The project is shared with every registered user, and an
	// administrator removes them from the folder's copy.
	creator, _ := strconv.ParseInt(fakeUserID, 10, 64)
	allUsers := synapse.WellKnownPrincipals["AUTHENTICATED_USERS"]
	admin := synapse.ResourceAccess{PrincipalID: creator, AccessType: fakeAdminAccess}
	fake.SetLocalACL(project, []synapse.ResourceAccess{admin, {PrincipalID: allUsers, AccessType: []string{"READ"}}})
	tf.run("apply", "-input=false", "-auto-approve")
	var copied []synapse.ResourceAccess
	for _, e := range fake.LocalACL(folder).ResourceAccess {
		if e.PrincipalID != allUsers {
			copied = append(copied, e)
		}
	}
	fake.SetLocalACL(folder, copied)

	out := destroyGrants()
	var missing []string
	for _, want := range []string{
		"Warning: " + warning + " on " + folder,
		"AUTHENTICATED_USERS (273948) has no access locally but READ when inherited",
		"ACL of " + project,
	} {
		if !strings.Contains(out, want) {
			missing = append(missing, want)
		}
	}
	if len(missing) > 0 {
		t.Errorf("destroy output does not contain %q:\n%s", missing, out)
	}
	acl := fake.LocalACL(folder)
	if acl == nil {
		t.Fatal("the folder inherits again, which gives every registered user READ")
	}
	if got := coreTestSummary(acl.ResourceAccess, coreTestNames()); strings.Join(got, " ") != coreTestAdmin {
		t.Errorf("folder ACL = %v, want only the creator", got)
	}
}
