package provider

import (
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func testSchemaBindingConfig(schemaURI, derived string) string {
	return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_project" "p" {
  name = "Binding Test Project"
}

resource "synapse_folder" "f" {
  name      = "Raw Data"
  parent_id = synapse_project.p.id
}

resource "synapse_schema_binding" "test" {
  entity_id  = synapse_folder.f.id
  schema_uri = %q
  %s
}
`, schemaURI, derived)
}

func TestSchemaBindingResource(t *testing.T) {
	fake := newFakeSynapse(t)
	fake.RegisterSchema("test.bind-Thing-1.0.0", `{"type":"object","properties":{"a":{"type":"string"}}}`)
	fake.RegisterSchema("test.bind-Thing-2.0.0", `{"type":"object","properties":{"b":{"type":"string"}}}`)
	const addr = "synapse_schema_binding.test"
	var folderID string

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if folderID != "" && fake.Binding(folderID) != nil {
				return fmt.Errorf("a schema is still bound to %s", folderID)
			}
			return nil
		},
		Steps: []resource.TestStep{
			// An unversioned URI binds the latest version and stays unversioned
			// in state, with no perpetual diff.
			{
				Config: testSchemaBindingConfig("test.bind-Thing", ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrPair(addr, "id", "synapse_folder.f", "id"),
					resource.TestCheckResourceAttr(addr, "schema_uri", "test.bind-Thing"),
					resource.TestCheckResourceAttr(addr, "bound_schema_uri", "test.bind-Thing-2.0.0"),
					resource.TestCheckResourceAttr(addr, "enable_derived_annotations", "false"),
					resource.TestCheckResourceAttrSet(addr, "created_on"),
					func(s *terraform.State) error {
						folderID = s.RootModule().Resources["synapse_folder.f"].Primary.ID
						return schemaTestCheckBoundTo(fake, "test.bind-Thing-2.0.0")(s)
					},
				),
			},
			// Turning on derived annotations updates the binding in place.
			{
				Config: testSchemaBindingConfig("test.bind-Thing", "enable_derived_annotations = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "enable_derived_annotations", "true"),
					resource.TestCheckResourceAttr(addr, "bound_schema_uri", "test.bind-Thing-2.0.0"),
					func(*terraform.State) error {
						if derived, _ := fake.Binding(folderID)["enableDerivedAnnotations"].(bool); !derived {
							return fmt.Errorf("derived annotations not enabled on %s", folderID)
						}
						return nil
					},
				),
			},
			// Pin a version.
			{
				Config: testSchemaBindingConfig("test.bind-Thing-1.0.0", "enable_derived_annotations = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "schema_uri", "test.bind-Thing-1.0.0"),
					resource.TestCheckResourceAttr(addr, "bound_schema_uri", "test.bind-Thing-1.0.0"),
					schemaTestCheckBoundTo(fake, "test.bind-Thing-1.0.0"),
				),
			},
			// Import by entity ID.
			{
				ResourceName:      addr,
				ImportState:       true,
				ImportStateVerify: true,
			},
			// A schema bound outside Terraform is noticed and put back.
			{
				PreConfig: func() { fake.BindSchema(folderID, "test.bind-Thing-2.0.0") },
				Config:    testSchemaBindingConfig("test.bind-Thing-1.0.0", "enable_derived_annotations = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: schemaTestCheckBoundTo(fake, "test.bind-Thing-1.0.0"),
			},
			// A binding removed outside Terraform is created again.
			{
				PreConfig: func() {
					if err := schemaTestClient(fake).UnbindJSONSchema(context.Background(), folderID); err != nil {
						t.Fatal(err)
					}
				},
				Config: testSchemaBindingConfig("test.bind-Thing-1.0.0", "enable_derived_annotations = true"),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
				Check: schemaTestCheckBoundTo(fake, "test.bind-Thing-1.0.0"),
			},
		},
	})
}

func TestSchemaBindingResource_unknownSchema(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      testSchemaBindingConfig("test.bind-Missing-1.0.0", ""),
				ExpectError: regexp.MustCompile(`Error binding schema test.bind-Missing-1.0.0`),
			},
		},
	})
}

// malformedImportIDs would point a request at another object if pasted into
// its path: importing "syn123#" used to succeed, and the destroy that
// followed sent DELETE /entity/syn123 instead of unbinding the schema.
var malformedImportIDs = []string{"syn123#", "syn123?x", "syn1/../2", "org-Name?-1.0.0"}

func TestSchemaBindingResource_rejectsMalformedIDs(t *testing.T) {
	fake := newFakeSynapse(t)
	fake.RegisterSchema("test.bind-Thing-1.0.0", `{"type":"object","properties":{"a":{"type":"string"}}}`)
	config := func(entityID, schemaURI string) string {
		return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_schema_binding" "test" {
  entity_id  = %q
  schema_uri = %q
}
`, entityID, schemaURI)
	}
	var steps []resource.TestStep
	for _, id := range malformedImportIDs {
		steps = append(steps, resource.TestStep{
			Config:        config("syn1", "test.bind-Thing-1.0.0"),
			ResourceName:  "synapse_schema_binding.test",
			ImportState:   true,
			ImportStateId: id,
			ExpectError:   regexp.MustCompile(`(?s)Invalid import ID.*is\s+not\s+a\s+Synapse\s+entity\s+ID`),
		})
	}
	for _, id := range []string{"syn123#", "syn123?x", "syn1/../2", "123"} {
		steps = append(steps, resource.TestStep{
			Config:      config(id, "test.bind-Thing-1.0.0"),
			ExpectError: regexp.MustCompile(`(?s)entity_id.*is\s+not\s+a\s+Synapse\s+entity\s+ID`),
		})
	}
	for _, uri := range []string{"org-Name?-1.0.0", "test.bind-Thing?x", "test.bind-Thing/../x-1.0.0", "test.bind-Thing-1.0.0#"} {
		steps = append(steps, resource.TestStep{
			Config:      config("syn1", uri),
			ExpectError: regexp.MustCompile(`(?s)schema_uri.*not\s+a\s+valid\s+schema\s+URI`),
		})
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
	if reqs := fake.Requests("/repo/v1/entity/"); len(reqs) > 0 {
		t.Errorf("malformed IDs reached Synapse: %v", reqs)
	}
}
