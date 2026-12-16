package synapse

import (
	"reflect"
	"strings"
	"testing"
)

func TestOrderedObjectKeepsOrder(t *testing.T) {
	members, err := OrderedObject([]byte(`{"zeta": 1, "alpha": {"b": 2, "a": [1, 2]}, "mid": "x"}`))
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, m := range members {
		keys = append(keys, m.Key)
	}
	if want := []string{"zeta", "alpha", "mid"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("keys = %v, want %v", keys, want)
	}
	if got := string(members[1].Value); got != `{"b": 2, "a": [1, 2]}` {
		t.Errorf("nested value = %s, want it raw and in order", got)
	}
}

func TestOrderedObjectRejects(t *testing.T) {
	for _, in := range []string{
		`[1, 2]`,
		`"string"`,
		`{"a": 1} {"b": 2}`,
		`{"a": 1} trailing`,
		`{"a": }`,
		``,
	} {
		if _, err := OrderedObject([]byte(in)); err == nil {
			t.Errorf("OrderedObject(%q) succeeded, want an error", in)
		}
	}
}

func TestOrderedObjectAllowsTrailingWhitespace(t *testing.T) {
	if _, err := OrderedObject([]byte("{\"a\": 1}\n  \n")); err != nil {
		t.Errorf("OrderedObject with trailing whitespace: %v", err)
	}
}

func TestWithSchemaID(t *testing.T) {
	body := []byte(`{"title": "T", "$id": "old", "properties": {"b": {"type": "string"}, "a": {"type": "integer"}}}`)
	got, err := WithSchemaID(body, "https://repo/schema/type/registered/my.org-T-1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	want := `{"$id":"https://repo/schema/type/registered/my.org-T-1.0.0","title":"T","properties":{"b":{"type":"string"},"a":{"type":"integer"}}}`
	if string(got) != want {
		t.Errorf("WithSchemaID =\n%s\nwant\n%s", got, want)
	}
}

func TestWithoutSchemaID(t *testing.T) {
	got, err := WithoutSchemaID([]byte(`{"$id": "x", "z": 1, "a": {"$id": "nested kept"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"z":1,"a":{"$id":"nested kept"}}`; string(got) != want {
		t.Errorf("WithoutSchemaID = %s, want %s", got, want)
	}
	if _, err := WithoutSchemaID([]byte(`[]`)); err == nil {
		t.Error("WithoutSchemaID([]) succeeded, want an error")
	}
}

func TestWithoutSchemaIDRoundTripsWithSchemaID(t *testing.T) {
	body := []byte(`{"type":"object","properties":{"specimenID":{"type":"string"},"age":{"type":"integer"}}}`)
	withID, err := WithSchemaID(body, "id")
	if err != nil {
		t.Fatal(err)
	}
	back, err := WithoutSchemaID(withID)
	if err != nil {
		t.Fatal(err)
	}
	if string(back) != string(body) {
		t.Errorf("round trip = %s, want %s", back, body)
	}
}

func TestSchemaPropertyNames(t *testing.T) {
	names, err := SchemaPropertyNames([]byte(`{"properties": {"specimenID": {}, "individualID": {}, "age": {}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"specimenID", "individualID", "age"}; !reflect.DeepEqual(names, want) {
		t.Errorf("SchemaPropertyNames = %v, want %v", names, want)
	}

	props, err := SchemaProperties([]byte(`{"properties": {"a": {"type": "string"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(props) != 1 || props[0].Key != "a" || string(props[0].Value) != `{"type": "string"}` {
		t.Errorf("SchemaProperties = %+v", props)
	}
}

func TestSchemaPropertiesErrors(t *testing.T) {
	for in, wantMsg := range map[string]string{
		`{"type": "object"}`:     "missing a 'properties'",
		`{"properties": [1, 2]}`: "must be an object",
		`not json`:               "parsing JSON",
	} {
		_, err := SchemaProperties([]byte(in))
		if err == nil || !strings.Contains(err.Error(), wantMsg) {
			t.Errorf("SchemaProperties(%s) error = %v, want it to mention %q", in, err, wantMsg)
		}
	}
}
