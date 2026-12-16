package provider

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"testing"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// testUploadDestinationConfig sets the upload destination of target (p for
// the project, f for the folder) to locations, such as "a, b". With an
// empty target it leaves the upload destination out.
func testUploadDestinationConfig(target, locations string) string {
	dest := ""
	if target != "" {
		entity := map[string]string{"p": "synapse_project.p", "f": "synapse_folder.f"}[target]
		dest = fmt.Sprintf(`
resource "synapse_upload_destination" "test" {
  entity_id = %s.id
  locations = [%s]
}
`, entity, locations)
	}
	return `
provider "synapse" {}

resource "synapse_project" "p" {
  name = "Upload Destination Test Project"
}

resource "synapse_folder" "f" {
  name      = "Raw Data"
  parent_id = synapse_project.p.id
}

resource "synapse_storage_location" "a" {
  bucket = "bucket-a"
}

resource "synapse_storage_location" "b" {
  bucket = "bucket-b"
}

locals {
  a = synapse_storage_location.a.storage_location_id
  b = synapse_storage_location.b.storage_location_id
}
` + dest
}

// uploadTestCheckLocations checks the own upload setting of the entity at
// entityAddr against the IDs of the storage locations named in want, in
// order.
func uploadTestCheckLocations(fake *fakeSynapse, entityAddr string, want ...string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		entityID, err := coreTestID(s, entityAddr)
		if err != nil {
			return err
		}
		var ids []int64
		for _, name := range want {
			id, err := coreTestID(s, "synapse_storage_location."+name)
			if err != nil {
				return err
			}
			n, _ := strconv.ParseInt(id, 10, 64)
			ids = append(ids, n)
		}
		got, ok := fake.UploadLocations(entityID)
		if !ok {
			return fmt.Errorf("%s has no upload setting of its own", entityID)
		}
		if !slices.Equal(got, ids) {
			return fmt.Errorf("%s uploads to %v, want %v", entityID, got, ids)
		}
		return nil
	}
}

func uploadTestCheckNoSetting(fake *fakeSynapse, entityAddr string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		entityID, err := coreTestID(s, entityAddr)
		if err != nil {
			return err
		}
		if got, ok := fake.UploadLocations(entityID); ok {
			return fmt.Errorf("%s still has its own upload setting %v", entityID, got)
		}
		return nil
	}
}

func TestUploadDestinationResource(t *testing.T) {
	fake := newFakeSynapse(t)
	const addr = "synapse_upload_destination.test"
	var projectID, folderID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			for _, id := range []string{projectID, folderID} {
				if got, ok := fake.UploadLocations(id); ok {
					return fmt.Errorf("%s still has its own upload setting %v", id, got)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: testUploadDestinationConfig("p", "local.a, local.b"),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_project.p", &projectID),
					coreTestCaptureID("synapse_folder.f", &folderID),
					resource.TestCheckResourceAttrPair(addr, "id", "synapse_project.p", "id"),
					resource.TestCheckResourceAttrPair(addr, "locations.0", "synapse_storage_location.a", "storage_location_id"),
					resource.TestCheckResourceAttrPair(addr, "locations.1", "synapse_storage_location.b", "storage_location_id"),
					uploadTestCheckLocations(fake, "synapse_project.p", "a", "b"),
				),
			},
			// Reordering updates the setting in place and keeps the order.
			{
				Config: testUploadDestinationConfig("p", "local.b, local.a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: uploadTestCheckLocations(fake, "synapse_project.p", "b", "a"),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// A setting deleted outside Terraform reads as no locations, and is
			// put back by an update.
			{
				PreConfig:          func() { fake.SetUploadSetting(projectID, nil) },
				RefreshState:       true,
				ExpectNonEmptyPlan: true,
				Check:              resource.TestCheckResourceAttr(addr, "locations.#", "0"),
			},
			{
				Config: testUploadDestinationConfig("p", "local.b, local.a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: uploadTestCheckLocations(fake, "synapse_project.p", "b", "a"),
			},
			// Moving it to the folder replaces it: the project's setting is
			// deleted and the folder gets its own.
			{
				Config: testUploadDestinationConfig("f", "local.a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "entity_id", "synapse_folder.f", "id"),
					uploadTestCheckLocations(fake, "synapse_folder.f", "a"),
					uploadTestCheckNoSetting(fake, "synapse_project.p"),
				),
			},
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// A folder deleted outside Terraform takes its setting with it.
			{
				PreConfig: func() {
					fake.mu.Lock()
					defer fake.mu.Unlock()
					fake.deleteEntity(folderID)
				},
				Config: testUploadDestinationConfig("f", "local.a"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_folder.f", &folderID),
					uploadTestCheckLocations(fake, "synapse_folder.f", "a"),
				),
			},
		},
	})
}

func TestUploadDestinationResourceAdoptsExistingSetting(t *testing.T) {
	fake := newFakeSynapse(t)
	var projectID, settingID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: testUploadDestinationConfig("", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_project.p", &projectID),
					// The project already uploads somewhere, set outside Terraform.
					func(*terraform.State) error {
						fake.SetUploadSetting(projectID, []int64{1})
						settingID = fake.UploadSettingID(projectID)
						return nil
					},
				),
			},
			{
				Config: testUploadDestinationConfig("p", "local.a"),
				Check: resource.ComposeAggregateTestCheckFunc(
					uploadTestCheckLocations(fake, "synapse_project.p", "a"),
					func(*terraform.State) error {
						if got := fake.UploadSettingID(projectID); got != settingID {
							return fmt.Errorf("upload setting %s was replaced by %s, want it updated", settingID, got)
						}
						if posts := fake.RequestsTo("POST", "/repo/v1/projectSettings"); len(posts) != 0 {
							return fmt.Errorf("created a second upload setting: %v", posts)
						}
						return nil
					},
				),
			},
		},
	})
}

// TestAccStorageLocationAndUploadDestination needs SYNAPSE_TEST_S3_BUCKET, an
// S3 bucket whose owner.txt lists the caller. Synapse cannot delete storage
// locations, so the location stays after the test; later runs get the same
// one back.
func TestAccStorageLocationAndUploadDestination(t *testing.T) {
	c := liveClient(t)
	bucket := os.Getenv("SYNAPSE_TEST_S3_BUCKET")
	if bucket == "" {
		t.Skip("set SYNAPSE_TEST_S3_BUCKET to an S3 bucket whose owner.txt lists the caller")
	}
	ctx := context.Background()
	me, err := c.GetMyProfile(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const addr = "synapse_upload_destination.test"
	// Project names are global in Synapse.
	name := "TF Acceptance Upload Destination " + liveRunID()
	config := func(entity string) string {
		return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_project" "p" {
  name = %q
}

resource "synapse_folder" "f" {
  name      = "Uploads"
  parent_id = synapse_project.p.id
}

resource "synapse_storage_location" "s3" {
  bucket = %q
}

# Identical settings, so Synapse returns the same location.
resource "synapse_storage_location" "again" {
  bucket     = %q
  depends_on = [synapse_storage_location.s3]
}

resource "synapse_upload_destination" "test" {
  entity_id = %s.id
  locations = [synapse_storage_location.s3.storage_location_id]
}
`, name, bucket, bucket, entity)
	}
	// liveLocations checks the own upload setting of the entity at
	// entityAddr: the storage location, or none when want is false.
	liveLocations := func(entityAddr string, want bool) resource.TestCheckFunc {
		return func(s *terraform.State) error {
			entityID, err := coreTestID(s, entityAddr)
			if err != nil {
				return err
			}
			location, err := stateAttr(s, "synapse_storage_location.s3", "storage_location_id")
			if err != nil {
				return err
			}
			setting, err := c.GetUploadSetting(ctx, entityID)
			if err != nil {
				return err
			}
			switch {
			case !want && setting != nil:
				return fmt.Errorf("%s still has its own upload setting %v", entityID, setting.Locations)
			case want && (setting == nil || len(setting.Locations) != 1 || strconv.FormatInt(setting.Locations[0], 10) != location):
				return fmt.Errorf("%s upload setting = %+v, want location %s", entityID, setting, location)
			}
			return nil
		}
	}
	var projectID string

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			_, err := c.GetEntity(ctx, projectID)
			if !synapse.IsNotFound(err) {
				return fmt.Errorf("project %s still exists after destroy (err = %v)", projectID, err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: config("synapse_project.p"),
				Check: resource.ComposeAggregateTestCheckFunc(
					coreTestCaptureID("synapse_project.p", &projectID),
					resource.TestCheckResourceAttrPair("synapse_storage_location.again", "id", "synapse_storage_location.s3", "id"),
					resource.TestCheckResourceAttr("synapse_storage_location.s3", "created_by", me.OwnerID),
					liveLocations("synapse_project.p", true),
				),
			},
			{ResourceName: addr, ImportState: true, ImportStateVerify: true},
			{ResourceName: "synapse_storage_location.s3", ImportState: true, ImportStateVerify: true},
			{
				Config: config("synapse_folder.f"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					liveLocations("synapse_folder.f", true),
					liveLocations("synapse_project.p", false),
				),
			},
		},
	})
}
