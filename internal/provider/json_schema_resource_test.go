package provider

import (
	"bytes"
	"context"
	"fmt"
	"regexp"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

const (
	schemaBodyV1 = `{
  "type": "object",
  "properties": {
    "specimenID": {"type": "string"},
    "individualID": {"type": "string"},
    "age": {"type": "integer"}
  },
  "required": ["specimenID"]
}`
	// The same schema, reformatted and with its keys reordered.
	schemaBodyV1Reformatted = `{"required":["specimenID"],"properties":{"age":{"type":"integer"},"individualID":{"type":"string"},"specimenID":{"type":"string"}},"type":"object"}`
	schemaBodyV2            = `{
  "type": "object",
  "properties": {
    "specimenID": {"type": "string"},
    "individualID": {"type": "string"},
    "age": {"type": "integer"},
    "tissue": {"type": "string", "enum": ["blood", "brain"]}
  },
  "required": ["specimenID"]
}`
)

func testJSONSchemaConfig(version, body, extra string) string {
	return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_schema_organization" "org" {
  name = "test.schemas"
}

resource "synapse_json_schema" "test" {
  organization = synapse_schema_organization.org.name
  name         = "Biospecimen"
  version      = %q
  body         = <<-EOT
%s
EOT

  lifecycle {
    create_before_destroy = true
  }
}
%s
`, version, body, extra)
}

const jsonSchemaBindingConfig = `
resource "synapse_project" "p" {
  name = "Schema Test Project"
}

resource "synapse_folder" "f" {
  name      = "Records"
  parent_id = synapse_project.p.id
}

resource "synapse_schema_binding" "b" {
  entity_id  = synapse_folder.f.id
  schema_uri = synapse_json_schema.test.uri
}
`

// schemaTestCheckBoundTo checks that the schema bound to synapse_folder.f is uri.
func schemaTestCheckBoundTo(fake *fakeSynapse, uri string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources["synapse_folder.f"]
		if !ok {
			return fmt.Errorf("synapse_folder.f not in state")
		}
		b := fake.Binding(rs.Primary.ID)
		if b == nil {
			return fmt.Errorf("no schema is bound to %s", rs.Primary.ID)
		}
		info, _ := b["jsonSchemaVersionInfo"].(map[string]interface{})
		if got := fieldString(info, "$id"); got != uri {
			return fmt.Errorf("%s is bound to %s, want %s", rs.Primary.ID, got, uri)
		}
		return nil
	}
}

func TestJSONSchemaResource(t *testing.T) {
	fake := newFakeSynapse(t)
	const addr = "synapse_json_schema.test"
	const v1 = "test.schemas-Biospecimen-1.0.0"
	const v2 = "test.schemas-Biospecimen-1.1.0"
	var registered []byte

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			for _, uri := range []string{v1, v2} {
				if fake.SchemaBody(uri) != nil {
					return fmt.Errorf("schema %s still registered", uri)
				}
			}
			return nil
		},
		Steps: []resource.TestStep{
			// Register a version.
			{
				Config: testJSONSchemaConfig("1.0.0", schemaBodyV1, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					// The URI is known at plan time.
					PreApply: []plancheck.PlanCheck{plancheck.ExpectKnownValue(addr, tfjsonpath.New("uri"), knownvalue.StringExact(v1))},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "id", v1),
					resource.TestCheckResourceAttr(addr, "uri", v1),
					resource.TestCheckResourceAttrSet(addr, "version_id"),
					resource.TestCheckResourceAttr(addr, "created_by", fakeUserID),
					func(*terraform.State) error {
						body := fake.SchemaBody(v1)
						if body == nil {
							return fmt.Errorf("schema %s not registered", v1)
						}
						wantID := []byte(`{"$id":"` + fake.srv.URL + `/repo/v1/schema/type/registered/` + v1 + `"`)
						if !bytes.HasPrefix(body, wantID) {
							return fmt.Errorf("registered body should start with its $id, got %s", body)
						}
						s, i, a := bytes.Index(body, []byte("specimenID")), bytes.Index(body, []byte("individualID")), bytes.Index(body, []byte(`"age"`))
						if s >= i || i >= a {
							return fmt.Errorf("property order not kept: %s", body)
						}
						return nil
					},
				),
			},
			// Reformatting the body only updates state.
			{
				PreConfig: func() { registered = fake.SchemaBody(v1) },
				Config:    testJSONSchemaConfig("1.0.0", schemaBodyV1Reformatted, ""),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionUpdate)},
				},
				Check: func(*terraform.State) error {
					if !bytes.Equal(fake.SchemaBody(v1), registered) {
						return fmt.Errorf("reformatting the body changed the registered schema")
					}
					return nil
				},
			},
			// Changing the body without a new version is an error.
			{
				Config:      testJSONSchemaConfig("1.0.0", schemaBodyV2, ""),
				ExpectError: regexp.MustCompile(`Schema version cannot change`),
			},
			// Import by URI.
			{
				Config:                  testJSONSchemaConfig("1.0.0", schemaBodyV1, ""),
				ResourceName:            addr,
				ImportState:             true,
				ImportStateId:           v1,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"body", "version_id", "created_on", "created_by"},
			},
			// Bind it, then bump the version: the new version is registered,
			// the binding moves to it, and the old version is deleted.
			{
				Config: testJSONSchemaConfig("1.0.0", schemaBodyV1, jsonSchemaBindingConfig),
				Check:  schemaTestCheckBoundTo(fake, v1),
			},
			{
				Config: testJSONSchemaConfig("1.1.0", schemaBodyV2, jsonSchemaBindingConfig),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreateBeforeDestroy),
						plancheck.ExpectResourceAction("synapse_schema_binding.b", plancheck.ResourceActionUpdate),
					},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(addr, "uri", v2),
					resource.TestCheckResourceAttr("synapse_schema_binding.b", "schema_uri", v2),
					schemaTestCheckBoundTo(fake, v2),
					func(*terraform.State) error {
						if fake.SchemaBody(v1) != nil {
							return fmt.Errorf("old version %s was not deleted", v1)
						}
						if fake.SchemaBody(v2) == nil {
							return fmt.Errorf("new version %s was not registered", v2)
						}
						return nil
					},
				),
			},
			// A version deleted outside Terraform is registered again.
			{
				PreConfig: func() {
					if err := schemaTestClient(fake).DeleteJSONSchema(context.Background(), v2); err != nil {
						t.Fatal(err)
					}
				},
				Config: testJSONSchemaConfig("1.1.0", schemaBodyV2, jsonSchemaBindingConfig),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(addr, plancheck.ResourceActionCreate)},
				},
				Check: func(*terraform.State) error {
					if fake.SchemaBody(v2) == nil {
						return fmt.Errorf("schema %s was not registered again", v2)
					}
					return nil
				},
			},
		},
	})
}

func TestJSONSchemaResource_validation(t *testing.T) {
	newFakeSynapse(t)
	cfg := func(name, version, body string) string {
		return fmt.Sprintf(`
provider "synapse" {}

resource "synapse_json_schema" "test" {
  organization = "test.schemas"
  name         = %q
  version      = %q
  body         = %q
}
`, name, version, body)
	}
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{Config: cfg("Bio-specimen", "1.0.0", `{}`), ExpectError: regexp.MustCompile(`schema name sections must start with a letter`)},
			{Config: cfg("Biospecimen", "1.0", `{}`), ExpectError: regexp.MustCompile(`semantic version`)},
			{Config: cfg("Biospecimen", "0.0.0", `{}`), ExpectError: regexp.MustCompile(`0.0.1 or higher`)},
			{Config: cfg("Biospecimen", "1.0.0", `[1, 2]`), ExpectError: regexp.MustCompile(`expected a JSON object`)},
			{Config: cfg("Biospecimen", "1.0.0", `{"type": `), ExpectError: regexp.MustCompile(`(?i)invalid JSON`)},
		},
	})
}

func TestJSONSchemaResource_importNeedsVersion(t *testing.T) {
	newFakeSynapse(t)
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: `
provider "synapse" {}

resource "synapse_json_schema" "test" {
  organization = "test.schemas"
  name         = "Biospecimen"
  version      = "1.0.0"
  body         = "{}"
}
`,
				ResourceName:  "synapse_json_schema.test",
				ImportState:   true,
				ImportStateId: "test.schemas-Biospecimen",
				ExpectError:   regexp.MustCompile(`the URI has no version`),
			},
		},
	})
}

func TestJSONSchemaResource_rejectsMalformedImportIDs(t *testing.T) {
	fake := newFakeSynapse(t)
	var steps []resource.TestStep
	for _, id := range append(malformedImportIDs, "test.schemas-Bio?x-1.0.0", "test.schemas-Biospecimen-1.0.0#", "test.schemas-Biospecimen-1.0.0/..") {
		steps = append(steps, resource.TestStep{
			Config: `
provider "synapse" {}

resource "synapse_json_schema" "test" {
  organization = "test.schemas"
  name         = "Biospecimen"
  version      = "1.0.0"
  body         = "{}"
}
`,
			ResourceName:  "synapse_json_schema.test",
			ImportState:   true,
			ImportStateId: id,
			ExpectError:   regexp.MustCompile(`(?s)Invalid import ID.*versioned\s+URI`),
		})
	}
	// Each part of the URI is validated in the configuration too.
	steps = append(steps, resource.TestStep{
		Config: `
provider "synapse" {}

resource "synapse_json_schema" "test" {
  organization = "test.schemas?x"
  name         = "Biospecimen"
  version      = "1.0.0"
  body         = "{}"
}
`,
		ExpectError: regexp.MustCompile(`organization\s+name\s+sections\s+must\s+start\s+with\s+a\s+letter`),
	})
	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps:                    steps,
	})
	if reqs := fake.Requests("/repo/v1/schema/"); len(reqs) > 0 {
		t.Errorf("malformed schema URIs reached Synapse: %v", reqs)
	}
}
