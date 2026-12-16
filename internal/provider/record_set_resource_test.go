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

// Schemas registered directly in the fake for the curation tests. Property
// order matters: it decides the order of the columns made from them.
const (
	curationTestSchemaURI  = "example.org-Biospecimen-1.0.0"
	curationTestSchemaURI2 = "example.org-Biospecimen-2.0.0"
	curationTestSchema     = `{"$id":"example.org-Biospecimen-1.0.0","type":"object","properties":{` +
		`"specimenID":{"type":"string"},` +
		`"individualID":{"type":"string"},` +
		`"assay":{"type":"string","enum":["rnaSeq","wgs"]},` +
		`"weight":{"type":["number","null"]},` +
		`"tags":{"type":"array","items":{"type":"string"}}}}`
	curationTestSchema2 = `{"$id":"example.org-Biospecimen-2.0.0","type":"object","properties":{` +
		`"specimenID":{"type":"string"},"tissue":{"type":"string"}}}`
)

// curationTestFake starts a fake Synapse with the test schemas registered.
func curationTestFake(t *testing.T) *fakeSynapse {
	fake := newFakeSynapse(t)
	fake.RegisterSchema(curationTestSchemaURI, curationTestSchema)
	fake.RegisterSchema(curationTestSchemaURI2, curationTestSchema2)
	return fake
}

const curationTestBaseConfig = `
provider "synapse" {}

resource "synapse_project" "p" {
  name = "Curation test project"
}

resource "synapse_folder" "a" {
  name      = "A"
  parent_id = synapse_project.p.id
}

resource "synapse_folder" "b" {
  name      = "B"
  parent_id = synapse_project.p.id
}
`

// curationTestAttr returns an attribute of a resource in state.
func curationTestAttr(s *terraform.State, name, attr string) (string, error) {
	rs, ok := s.RootModule().Resources[name]
	if !ok {
		return "", fmt.Errorf("%s not found in state", name)
	}
	v, ok := rs.Primary.Attributes[attr]
	if !ok {
		return "", fmt.Errorf("%s has no attribute %s", name, attr)
	}
	return v, nil
}

// curationTestCheckList checks every element of a list attribute.
func curationTestCheckList(name, attr string, want ...string) resource.TestCheckFunc {
	checks := []resource.TestCheckFunc{resource.TestCheckResourceAttr(name, attr+".#", fmt.Sprint(len(want)))}
	for i, w := range want {
		checks = append(checks, resource.TestCheckResourceAttr(name, fmt.Sprintf("%s.%d", attr, i), w))
	}
	return resource.ComposeAggregateTestCheckFunc(checks...)
}

// curationTestCheckEntity checks a stored entity in the fake.
func curationTestCheckEntity(fake *fakeSynapse, name string, check func(e map[string]interface{}, s *terraform.State) error) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		id, err := curationTestAttr(s, name, "id")
		if err != nil {
			return err
		}
		e, ok := fake.Entity(id)
		if !ok {
			return fmt.Errorf("%s (%s) is not in the fake", name, id)
		}
		return check(e, s)
	}
}

// curationTestCheckNoEntities checks that no entity of a type is left.
func curationTestCheckNoEntities(fake *fakeSynapse, concreteType string) resource.TestCheckFunc {
	return func(*terraform.State) error {
		if ids := fake.EntitiesOfType(concreteType); len(ids) > 0 {
			return fmt.Errorf("%s entities left after destroy: %v", concreteType, ids)
		}
		return nil
	}
}

func curationTestCheckCSV(fake *fakeSynapse, name, want string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		fh, err := curationTestAttr(s, name, "data_file_handle_id")
		if err != nil {
			return err
		}
		got, ok := fake.FileContent(fh)
		if !ok {
			return fmt.Errorf("file handle %s was not uploaded", fh)
		}
		if string(got) != want {
			return fmt.Errorf("record set CSV = %q, want %q", got, want)
		}
		return nil
	}
}

func recordSetTestConfig(body string) string {
	return curationTestBaseConfig + "\nresource \"synapse_record_set\" \"rs\" {\n" + body + "\n}\n"
}

func TestRecordSetResource(t *testing.T) {
	fake := curationTestFake(t)
	name := "synapse_record_set.rs"
	sameID := statecheck.CompareValue(compare.ValuesSame())
	sameFile := statecheck.CompareValue(compare.ValuesSame())
	sameEtag := statecheck.CompareValue(compare.ValuesSame())

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             curationTestCheckNoEntities(fake, synapse.RecordSetConcreteType),
		Steps: []resource.TestStep{
			// The CSV is the upsert keys, then column_order, then the rest of
			// the schema's properties in schema order.
			{
				Config: recordSetTestConfig(`
  name         = "Biospecimen records"
  description  = "One row per biospecimen"
  parent_id    = synapse_folder.a.id
  upsert_keys  = ["specimenID"]
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["weight"]`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttrSet(name, "id"),
					resource.TestCheckResourceAttrSet(name, "etag"),
					resource.TestCheckResourceAttr(name, "version_number", "1"),
					resource.TestCheckResourceAttr(name, "description", "One row per biospecimen"),
					resource.TestCheckResourceAttrPair(name, "parent_id", "synapse_folder.a", "id"),
					curationTestCheckList(name, "columns", "specimenID", "weight", "individualID", "assay", "tags"),
					curationTestCheckCSV(fake, name, "specimenID,weight,individualID,assay,tags\n"),
					curationTestCheckEntity(fake, name, func(e map[string]interface{}, _ *terraform.State) error {
						if e["concreteType"] != synapse.RecordSetConcreteType {
							return fmt.Errorf("concreteType = %v", e["concreteType"])
						}
						if fmt.Sprint(e["upsertKey"]) != "[specimenID]" {
							return fmt.Errorf("upsertKey = %v", e["upsertKey"])
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(name, tfjsonpath.New("id")),
					sameFile.AddStateValue(name, tfjsonpath.New("data_file_handle_id")),
				},
			},
			// Rename, move, drop the description and change the upsert keys in
			// place; the new schema_uri does not rewrite the CSV.
			{
				Config: recordSetTestConfig(`
  name        = "Renamed records"
  parent_id   = synapse_folder.b.id
  upsert_keys = ["specimenID", "individualID"]
  schema_uri  = "` + curationTestSchemaURI2 + `"`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "name", "Renamed records"),
					resource.TestCheckNoResourceAttr(name, "description"),
					resource.TestCheckResourceAttr(name, "version_number", "1"),
					resource.TestCheckResourceAttrPair(name, "parent_id", "synapse_folder.b", "id"),
					curationTestCheckList(name, "upsert_keys", "specimenID", "individualID"),
					curationTestCheckList(name, "columns", "specimenID", "weight", "individualID", "assay", "tags"),
					curationTestCheckCSV(fake, name, "specimenID,weight,individualID,assay,tags\n"),
					curationTestCheckEntity(fake, name, func(e map[string]interface{}, s *terraform.State) error {
						folder, err := curationTestAttr(s, "synapse_folder.b", "id")
						if err != nil {
							return err
						}
						if e["parentId"] != folder || e["name"] != "Renamed records" || e["description"] != nil {
							return fmt.Errorf("entity not updated: %v", e)
						}
						if fmt.Sprint(e["upsertKey"]) != "[specimenID individualID]" {
							return fmt.Errorf("upsertKey = %v", e["upsertKey"])
						}
						return nil
					}),
				),
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(name, tfjsonpath.New("id")),
					sameFile.AddStateValue(name, tfjsonpath.New("data_file_handle_id")),
					sameEtag.AddStateValue(name, tfjsonpath.New("etag")),
				},
			},
			// Only schema_uri and column_order change: nothing is sent to Synapse.
			{
				Config: recordSetTestConfig(`
  name         = "Renamed records"
  parent_id    = synapse_folder.b.id
  upsert_keys  = ["specimenID", "individualID"]
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["assay"]`),
				ConfigPlanChecks: resource.ConfigPlanChecks{
					PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(name, plancheck.ResourceActionUpdate)},
				},
				ConfigStateChecks: []statecheck.StateCheck{
					sameID.AddStateValue(name, tfjsonpath.New("id")),
					sameEtag.AddStateValue(name, tfjsonpath.New("etag")),
				},
			},
			// Import by ID. schema_uri comes from a binding (there is none here),
			// and column_order and columns only existed at creation.
			{
				ResourceName:            name,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"schema_uri", "column_order", "columns"},
			},
		},
	})
}

func TestRecordSetResource_importTakesBoundSchema(t *testing.T) {
	fake := curationTestFake(t)
	name := "synapse_record_set.rs"
	var recordSetID string
	config := recordSetTestConfig(`
  name        = "Records"
  parent_id   = synapse_folder.a.id
  upsert_keys = ["specimenID"]
  schema_uri  = "` + curationTestSchemaURI + `"`)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: config,
				Check: resource.TestCheckResourceAttrWith(name, "id", func(v string) error {
					recordSetID = v
					return nil
				}),
			},
			{
				PreConfig:               func() { fake.BindSchema(recordSetID, curationTestSchemaURI) },
				ResourceName:            name,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"columns"},
			},
		},
	})
}

func TestRecordSetResource_errors(t *testing.T) {
	fake := curationTestFake(t)

	resource.UnitTest(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories,
		CheckDestroy:             curationTestCheckNoEntities(fake, synapse.RecordSetConcreteType),
		Steps: []resource.TestStep{
			// Invalid configurations come first: the post-test destroy uses
			// the last step's configuration, which must be valid.
			{
				Config: recordSetTestConfig(`
  name        = "Records"
  parent_id   = synapse_folder.a.id
  upsert_keys = []
  schema_uri  = "` + curationTestSchemaURI + `"`),
				ExpectError: regexp.MustCompile(`(?s)upsert_keys.*at least 1`),
			},
			{
				Config: recordSetTestConfig(`
  name        = "Records"
  parent_id   = synapse_folder.a.id
  upsert_keys = ["sampleID"]
  schema_uri  = "` + curationTestSchemaURI + `"`),
				ExpectError: regexp.MustCompile(`not properties of the schema`),
			},
			{
				Config: recordSetTestConfig(`
  name         = "Records"
  parent_id    = synapse_folder.a.id
  upsert_keys  = ["specimenID"]
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["assay", "assay"]`),
				ExpectError: regexp.MustCompile(`duplicate values: assay`),
			},
			{
				Config: recordSetTestConfig(`
  name         = "Records"
  parent_id    = synapse_folder.a.id
  upsert_keys  = ["specimenID"]
  schema_uri   = "` + curationTestSchemaURI + `"
  column_order = ["nope"]`),
				ExpectError: regexp.MustCompile(`not available: nope`),
			},
			{
				Config: recordSetTestConfig(`
  name        = "Records"
  parent_id   = synapse_folder.a.id
  upsert_keys = ["specimenID"]
  schema_uri  = "example.org-Missing-1.0.0"`),
				ExpectError: regexp.MustCompile(`Error reading JSON schema example.org-Missing-1.0.0`),
			},
		},
	})
	if ids := fake.EntitiesOfType(synapse.RecordSetConcreteType); len(ids) > 0 {
		t.Errorf("failed creates left record sets behind: %s", strings.Join(ids, ", "))
	}
}
