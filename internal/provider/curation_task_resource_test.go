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

// The project, folders, team, view and record set a task can point at.
const curationTestTaskBase = curationTestBaseConfig + `
resource "synapse_team" "curators" {
  name = "Curation test curators"
}

resource "synapse_schema_entity_view" "v" {
  name       = "Raw Data metadata"
  parent_id  = synapse_folder.a.id
  schema_uri = "` + curationTestSchemaURI + `"
}

resource "synapse_record_set" "rs" {
  name        = "Biospecimen records"
  parent_id   = synapse_folder.b.id
  upsert_keys = ["specimenID"]
  schema_uri  = "` + curationTestSchemaURI + `"
}
`

func taskTestConfig(body string) string {
	return curationTestTaskBase + "\nresource \"synapse_curation_task\" \"t\" {\n" + body + "\n}\n"
}

// curationTestCheckTask checks the task synapse_curation_task.t stored in the fake.
func curationTestCheckTask(fake *fakeSynapse, check func(task, props map[string]interface{}, s *terraform.State) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := curationTestAttr(s, "synapse_curation_task.t", "id")
		if err != nil {
			return err
		}
		task, ok := fake.CurationTask(id)
		if !ok {
			return fmt.Errorf("task %s is not in the fake", id)
		}
		props, _ := task["taskProperties"].(map[string]interface{})
		return check(task, props, s)
	}
}

func curationTestCheckNoTasks(fake *fakeSynapse, dataTypes ...string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		for _, id := range fake.CurationTaskIDs() {
			task, _ := fake.CurationTask(id)
			for _, dt := range dataTypes {
				if task["dataType"] == dt {
					return fmt.Errorf("curation task %s (%s) left after destroy", id, dt)
				}
			}
		}
		return nil
	}
}

func TestCurationTaskResource_fileBased(t *testing.T) {
	fake := curationTestFake(t)
	name := "synapse_curation_task.t"
	sameID := statecheck.CompareValue(compare.ValuesSame())

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             curationTestCheckNoTasks(fake, "RawDataFiles"),
		Steps: []resource.TestStep{
			{
				Config: taskTestConfig(`
  data_type             = "RawDataFiles"
  instructions          = "Annotate each uploaded file."
  assignee_principal_id = synapse_team.curators.id
  file_based = {
    upload_folder_id             = synapse_folder.a.id
    file_view_id                 = synapse_schema_entity_view.v.id
    suggested_authorization_mode = "SOURCE_BENEFACTOR"
  }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(name, "id"),
					resource.TestCheckResourceAttrSet(name, "created_on"),
					resource.TestCheckResourceAttrPair(name, "project_id", "synapse_project.p", "id"),
					resource.TestCheckResourceAttrPair(name, "assignee_principal_id", "synapse_team.curators", "id"),
					resource.TestCheckResourceAttrPair(name, "file_based.upload_folder_id", "synapse_folder.a", "id"),
					resource.TestCheckResourceAttrPair(name, "file_based.file_view_id", "synapse_schema_entity_view.v", "id"),
					resource.TestCheckNoResourceAttr(name, "record_based"),
					curationTestCheckTask(fake, func(task, props map[string]interface{}, s *terraform.State) error {
						team, err := curationTestAttr(s, "synapse_team.curators", "id")
						if err != nil {
							return err
						}
						if task["dataType"] != "RawDataFiles" || task["assigneePrincipalId"] != team ||
							props["concreteType"] != synapse.FileBasedMetadataTaskType ||
							props["suggestedAuthorizationMode"] != "SOURCE_BENEFACTOR" {
							return fmt.Errorf("unexpected task: %v", task)
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			// New instructions and authorization mode, and no assignee, in place.
			{
				Config: taskTestConfig(`
  data_type    = "RawDataFiles"
  instructions = "Annotate every file."
  file_based = {
    upload_folder_id             = synapse_folder.a.id
    file_view_id                 = synapse_schema_entity_view.v.id
    suggested_authorization_mode = "SESSION_OWNER"
  }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "instructions", "Annotate every file."),
					resource.TestCheckNoResourceAttr(name, "assignee_principal_id"),
					resource.TestCheckResourceAttr(name, "file_based.suggested_authorization_mode", "SESSION_OWNER"),
					curationTestCheckTask(fake, func(task, props map[string]interface{}, _ *terraform.State) error {
						if _, ok := task["assigneePrincipalId"]; ok {
							return fmt.Errorf("assignee not removed: %v", task)
						}
						if task["instructions"] != "Annotate every file." || props["suggestedAuthorizationMode"] != "SESSION_OWNER" {
							return fmt.Errorf("task not updated: %v", task)
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Dropping the authorization mode removes it from the task.
			{
				Config: taskTestConfig(`
  data_type    = "RawDataFiles"
  instructions = "Annotate every file."
  file_based = {
    upload_folder_id = synapse_folder.a.id
    file_view_id     = synapse_schema_entity_view.v.id
  }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(name, "file_based.suggested_authorization_mode"),
					curationTestCheckTask(fake, func(_, props map[string]interface{}, _ *terraform.State) error {
						if _, ok := props["suggestedAuthorizationMode"]; ok {
							return fmt.Errorf("authorization mode not removed: %v", props)
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			// A new upload folder replaces the task.
			{
				Config: taskTestConfig(`
  data_type    = "RawDataFiles"
  instructions = "Annotate every file."
  file_based = {
    upload_folder_id = synapse_folder.b.id
    file_view_id     = synapse_schema_entity_view.v.id
  }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionReplace)},
				},
				Check: resource.TestCheckResourceAttrPair(name, "file_based.upload_folder_id", "synapse_folder.b", "id"),
			},
		},
	})
}

func TestCurationTaskResource_recordBasedAndKindSwitch(t *testing.T) {
	fake := curationTestFake(t)
	name := "synapse_curation_task.t"
	newID := statecheck.CompareValue(compare.ValuesDiffer())

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             curationTestCheckNoTasks(fake, "BiospecimenRecords", "Biospecimens"),
		Steps: []resource.TestStep{
			{
				Config: taskTestConfig(`
  data_type    = "BiospecimenRecords"
  instructions = "Fill in one row for every specimen."
  record_based = {
    record_set_id = synapse_record_set.rs.id
  }`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(name, "project_id", "synapse_project.p", "id"),
					resource.TestCheckResourceAttrPair(name, "record_based.record_set_id", "synapse_record_set.rs", "id"),
					resource.TestCheckNoResourceAttr(name, "record_based.suggested_authorization_mode"),
					resource.TestCheckNoResourceAttr(name, "file_based"),
					curationTestCheckTask(fake, func(_, props map[string]interface{}, _ *terraform.State) error {
						if props["concreteType"] != synapse.RecordBasedMetadataTaskType {
							return fmt.Errorf("unexpected properties: %v", props)
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{newID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			{
				Config: taskTestConfig(`
  data_type    = "BiospecimenRecords"
  instructions = "Fill in one row for every specimen."
  record_based = {
    record_set_id                = synapse_record_set.rs.id
    suggested_authorization_mode = "SOURCE_BENEFACTOR"
  }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.TestCheckResourceAttr(name, "record_based.suggested_authorization_mode", "SOURCE_BENEFACTOR"),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// Switching to a file-based task replaces it.
			{
				Config: taskTestConfig(`
  data_type    = "BiospecimenRecords"
  instructions = "Fill in one row for every specimen."
  file_based = {
    upload_folder_id = synapse_folder.a.id
    file_view_id     = synapse_schema_entity_view.v.id
  }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(name, "record_based"),
					curationTestCheckTask(fake, func(_, props map[string]interface{}, _ *terraform.State) error {
						if props["concreteType"] != synapse.FileBasedMetadataTaskType {
							return fmt.Errorf("unexpected properties: %v", props)
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{newID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			// So does a new data type.
			{
				Config: taskTestConfig(`
  data_type    = "Biospecimens"
  instructions = "Fill in one row for every specimen."
  file_based = {
    upload_folder_id = synapse_folder.a.id
    file_view_id     = synapse_schema_entity_view.v.id
  }`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionReplace)},
				},
				ConfigStateChecks: []statecheck.StateCheck{newID.AddStateValue(name, tfjsonpath.New("id"))},
			},
		},
	})
	if n := len(fake.CurationTaskIDs()); n != 0 {
		t.Errorf("%d curation tasks left after destroy", n)
	}
}

func TestCurationTaskResource_existingDataType(t *testing.T) {
	fake := curationTestFake(t)
	var projectID string
	config := taskTestConfig(`
  data_type    = "Dup"
  instructions = "Annotate."
  file_based = {
    upload_folder_id = synapse_folder.a.id
    file_view_id     = synapse_schema_entity_view.v.id
  }`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: curationTestTaskBase,
				Check: resource.TestCheckResourceAttrWith("synapse_project.p", "id", func(v string) error {
					projectID = v
					return nil
				}),
			},
			// Three tasks made outside Terraform: the clash is on the second
			// page of the task list.
			{
				PreConfig: func() {
					for _, dt := range []string{"Other1", "Other2", "Dup"} {
						fake.AddCurationTask(map[string]interface{}{"projectId": projectID, "dataType": dt, "instructions": "x"})
					}
				},
				Config:      config,
				ExpectError: regexp.MustCompile(`(?s)already has curation task \d+ for data type "Dup".*terraform import`),
			},
		},
	})
}

func TestCurationTaskResource_validation(t *testing.T) {
	curationTestFake(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: taskTestConfig(`
  data_type    = "Both"
  instructions = "Annotate."
  file_based = {
    upload_folder_id = synapse_folder.a.id
    file_view_id     = synapse_schema_entity_view.v.id
  }
  record_based = {
    record_set_id = synapse_record_set.rs.id
  }`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Invalid Attribute Combination`),
			},
			{
				Config: taskTestConfig(`
  data_type    = "Neither"
  instructions = "Annotate."`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`Missing Attribute Configuration`),
			},
			{
				Config: taskTestConfig(`
  data_type    = "BadMode"
  instructions = "Annotate."
  record_based = {
    record_set_id                = synapse_record_set.rs.id
    suggested_authorization_mode = "EVERYONE"
  }`),
				PlanOnly:    true,
				ExpectError: regexp.MustCompile(`value must be one of`),
			},
		},
	})
}
