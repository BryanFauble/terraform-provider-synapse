package provider

import (
	"fmt"
	"regexp"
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

func viewTestConfig(body string) string {
	return curationTestBaseConfig + "\nresource \"synapse_schema_entity_view\" \"v\" {\n" + body + "\n}\n"
}

// The fake's default view columns after the pinned name and id.
var curationTestDefaultColumns = []string{
	"createdBy", "etag", "type", "currentVersion", "parentId", "benefactorId", "projectId", "modifiedOn", "modifiedBy",
	"dataFileHandleId", "dataFileSizeBytes", "dataFileMD5Hex", "dataFileConcreteType", "dataFileBucket", "dataFileKey", "dataFileName",
}

func TestSchemaEntityViewResource(t *testing.T) {
	fake := curationTestFake(t)
	name := "synapse_schema_entity_view.v"
	sameID := statecheck.CompareValue(compare.ValuesSame())
	newID := statecheck.CompareValue(compare.ValuesDiffer())

	// name and id, then column_order, then the schema's properties, then the
	// remaining default columns.
	wantColumns := append([]string{"name", "id", "assay", "createdOn", "specimenID", "individualID", "weight", "tags"},
		curationTestDefaultColumns...)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             curationTestCheckNoEntities(fake, synapse.EntityViewConcreteType),
		Steps: []resource.TestStep{
			{
				Config: viewTestConfig(`
  name         = "Raw Data metadata"
  parent_id    = synapse_folder.a.id
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["assay", "createdOn"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(name, "id"),
					resource.TestCheckResourceAttrSet(name, "etag"),
					resource.TestCheckResourceAttr(name, "view_type_mask", "1"),
					resource.TestCheckResourceAttr(name, "view_types.#", "1"),
					resource.TestCheckTypeSetElemAttr(name, "view_types.*", "FILE"),
					curationTestCheckList(name, "columns", wantColumns...),
					curationTestCheckEntity(fake, name, func(e map[string]interface{}, s *terraform.State) error {
						folder, err := curationTestAttr(s, "synapse_folder.a", "id")
						if err != nil {
							return err
						}
						scope := fmt.Sprint(e["scopeIds"])
						if e["concreteType"] != synapse.EntityViewConcreteType || e["parentId"] != folder ||
							scope != "["+strings.TrimPrefix(folder, "syn")+"]" || fmt.Sprint(e["viewTypeMask"]) != "1" {
							return fmt.Errorf("unexpected view entity: %v", e)
						}
						types := fake.ViewColumnTypes(fieldString(e, "id"))
						want := map[string]string{
							"specimenID": "MEDIUMTEXT", "assay": "MEDIUMTEXT", "weight": "DOUBLE", "tags": "STRING_LIST",
							"id": "ENTITYID", "createdOn": "DATE",
						}
						for col, typ := range want {
							if types[col] != typ {
								return fmt.Errorf("column %s has type %q, want %q", col, types[col], typ)
							}
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(name, tfjsonpath.New("id")),
					newID.AddStateValue(name, tfjsonpath.New("id")),
				},
			},
			// Renaming keeps the view.
			{
				Config: viewTestConfig(`
  name         = "Renamed view"
  parent_id    = synapse_folder.a.id
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["assay", "createdOn"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "name", "Renamed view"),
					curationTestCheckList(name, "columns", wantColumns...),
				),
				ConfigStateChecks: []statecheck.StateCheck{sameID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			// New view types replace the view.
			{
				Config: viewTestConfig(`
  name         = "Renamed view"
  parent_id    = synapse_folder.a.id
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["assay", "createdOn"]
  view_types   = ["FILE", "FOLDER"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "view_type_mask", "9"),
					resource.TestCheckResourceAttr(name, "view_types.#", "2"),
				),
				ConfigStateChecks: []statecheck.StateCheck{newID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			// A new column order replaces the view too.
			{
				Config: viewTestConfig(`
  name         = "Renamed view"
  parent_id    = synapse_folder.a.id
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["weight"]
  view_types   = ["FILE", "FOLDER"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionReplace)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "columns.2", "weight"),
					resource.TestCheckResourceAttr(name, "columns.3", "specimenID"),
				),
				ConfigStateChecks: []statecheck.StateCheck{newID.AddStateValue(name, tfjsonpath.New("id"))},
			},
			{
				ResourceName:            name,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"schema_uri", "column_order"},
			},
		},
	})
}

func TestSchemaEntityViewResource_boundSchema(t *testing.T) {
	fake := curationTestFake(t)
	name := "synapse_schema_entity_view.v"
	var folderID string
	viewConfig := viewTestConfig(`
  name      = "From binding"
  parent_id = synapse_folder.a.id`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             curationTestCheckNoEntities(fake, synapse.EntityViewConcreteType),
		Steps: []resource.TestStep{
			{
				Config: curationTestBaseConfig,
				Check: resource.TestCheckResourceAttrWith("synapse_folder.a", "id", func(v string) error {
					folderID = v
					return nil
				}),
			},
			// Without schema_uri the parent must have a schema bound.
			{
				Config:      viewConfig,
				ExpectError: regexp.MustCompile(`no JSON schema is bound to syn\d+`),
			},
			{
				PreConfig: func() { fake.BindSchema(folderID, "example.org-Biospecimen") },
				Config:    viewConfig,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckNoResourceAttr(name, "schema_uri"),
					resource.TestCheckResourceAttr(name, "columns.0", "name"),
					resource.TestCheckResourceAttr(name, "columns.1", "id"),
					// The unversioned binding resolved to the latest version.
					resource.TestCheckResourceAttr(name, "columns.2", "specimenID"),
					resource.TestCheckResourceAttr(name, "columns.3", "tissue"),
				),
			},
		},
	})
}

func TestSchemaEntityViewResource_invalid(t *testing.T) {
	fake := curationTestFake(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             curationTestCheckNoEntities(fake, synapse.EntityViewConcreteType),
		Steps: []resource.TestStep{
			{
				Config: viewTestConfig(`
  name       = "Bad types"
  parent_id  = synapse_folder.a.id
  schema_uri = "` + curationTestSchemaURI + `"
  view_types = ["FILES"]`),
				ExpectError: regexp.MustCompile(`(?s)view_types.*value must be one of`),
			},
			{
				Config: viewTestConfig(`
  name         = "Bad order"
  parent_id    = synapse_folder.a.id
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["missing"]`),
				ExpectError: regexp.MustCompile(`not available: missing`),
			},
			// A view inside a view is rejected before anything is created.
			{
				Config: viewTestConfig(`
  name       = "Outer"
  parent_id  = synapse_folder.a.id
  schema_uri = "`+curationTestSchemaURI+`"`) + `
resource "synapse_schema_entity_view" "inner" {
  name       = "Inner"
  parent_id  = synapse_schema_entity_view.v.id
  schema_uri = "` + curationTestSchemaURI + `"
}
`,
				ExpectError: regexp.MustCompile(`can only show a folder or a project`),
			},
		},
	})
}
