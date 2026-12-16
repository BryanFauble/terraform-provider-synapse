package synapse

import (
	"reflect"
	"strings"
	"testing"
)

const bioSchema = `{
	"type": "object",
	"properties": {
		"individualID": {"type": "string"},
		"specimenID": {"type": "string"},
		"age": {"type": "integer"},
		"tissue": {"enum": ["blood", "brain"]}
	}
}`

func TestRecordSetColumns(t *testing.T) {
	got, err := RecordSetColumns([]byte(bioSchema), []string{"specimenID"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"specimenID", "individualID", "age", "tissue"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RecordSetColumns = %v, want %v", got, want)
	}

	got, err = RecordSetColumns([]byte(bioSchema), []string{"specimenID", "individualID"}, []string{"tissue", "specimenID"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"specimenID", "individualID", "tissue", "age"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RecordSetColumns with column_order = %v, want %v", got, want)
	}
}

func TestRecordSetColumnsErrors(t *testing.T) {
	cases := []struct {
		upsert, order []string
		wantMsg       string
	}{
		{nil, nil, "upsert_keys"},
		{[]string{"specimenID", "nope"}, nil, "nope"},
		{[]string{"specimenID"}, []string{"missing"}, "missing"},
		{[]string{"specimenID"}, []string{"age", "age"}, "duplicate"},
	}
	for _, c := range cases {
		_, err := RecordSetColumns([]byte(bioSchema), c.upsert, c.order)
		if err == nil || !strings.Contains(err.Error(), c.wantMsg) {
			t.Errorf("RecordSetColumns(%v, %v) error = %v, want it to mention %q", c.upsert, c.order, err, c.wantMsg)
		}
	}
	if _, err := RecordSetColumns([]byte(`{"type": "object"}`), []string{"a"}, nil); err == nil {
		t.Error("schema without properties accepted")
	}
}

func names(cols []ColumnModel) []string {
	out := make([]string, len(cols))
	for i, c := range cols {
		out[i] = c.Name()
	}
	return out
}

func TestSchemaViewColumns(t *testing.T) {
	schemaCols := []ColumnModel{
		{"name": "specimenID", "columnType": "MEDIUMTEXT"},
		{"name": "name", "columnType": "MEDIUMTEXT"}, // replaced by the default "name"
		{"name": "age", "columnType": "INTEGER"},
	}
	defaults := []ColumnModel{
		{"id": "1", "name": "id", "columnType": "ENTITYID"},
		{"id": "2", "name": "name", "columnType": "STRING", "maximumSize": float64(256)},
		{"id": "3", "name": "createdOn", "columnType": "DATE"},
	}

	got, err := SchemaViewColumns(schemaCols, defaults, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"name", "id", "specimenID", "age", "createdOn"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("SchemaViewColumns = %v, want %v", names(got), want)
	}
	if got[0]["columnType"] != "STRING" || got[0]["id"] != "2" {
		t.Errorf("name column = %v, want the default column", got[0])
	}

	got, err = SchemaViewColumns(schemaCols, defaults, []string{"createdOn", "age", "name"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"name", "id", "createdOn", "age", "specimenID"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("SchemaViewColumns with column_order = %v, want %v", names(got), want)
	}

	if _, err := SchemaViewColumns(schemaCols, defaults, []string{"unknown"}); err == nil {
		t.Error("unknown column_order entry accepted")
	}
}

func TestSchemaViewColumnsWithoutDefaultPins(t *testing.T) {
	got, err := SchemaViewColumns([]ColumnModel{{"name": "b"}, {"name": "a"}}, nil, []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b"}; !reflect.DeepEqual(names(got), want) {
		t.Errorf("SchemaViewColumns = %v, want %v", names(got), want)
	}
}
