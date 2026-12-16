package synapse

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The cases mirror the column type rules of the Synapse Python client's
// curator extension (_get_column_type_from_js_property and friends).
func TestColumnTypeForProperty(t *testing.T) {
	cases := map[string]string{
		`{"type": "string"}`:                                           ColumnTypeMediumText,
		`{"type": "number"}`:                                           ColumnTypeDouble,
		`{"type": "integer"}`:                                          ColumnTypeInteger,
		`{"type": "boolean"}`:                                          ColumnTypeBoolean,
		`{"type": "object"}`:                                           ColumnTypeMediumText,
		`{"type": "null"}`:                                             ColumnTypeMediumText,
		`{"type": "date"}`:                                             ColumnTypeMediumText,
		`{}`:                                                           ColumnTypeMediumText,
		`{"description": "no type"}`:                                   ColumnTypeMediumText,
		`{"enum": ["a", "b"]}`:                                         ColumnTypeMediumText,
		`{"type": "integer", "enum": [1, 2]}`:                          ColumnTypeMediumText,
		`{"type": ["integer", "null"]}`:                                ColumnTypeInteger,
		`{"type": ["null", "boolean"]}`:                                ColumnTypeBoolean,
		`{"type": ["string", "integer"]}`:                              ColumnTypeMediumText,
		`{"type": ["null"]}`:                                           ColumnTypeMediumText,
		`{"type": []}`:                                                 ColumnTypeMediumText,
		`{"type": "array"}`:                                            ColumnTypeStringList,
		`{"type": "array", "items": {"type": "string"}}`:               ColumnTypeStringList,
		`{"type": "array", "items": {"type": "integer"}}`:              ColumnTypeIntegerList,
		`{"type": "array", "items": {"type": "boolean"}}`:              ColumnTypeBooleanList,
		`{"type": "array", "items": {"type": "number"}}`:               ColumnTypeStringList,
		`{"type": "array", "items": {"enum": [1, 2]}}`:                 ColumnTypeStringList,
		`{"type": "array", "items": [{"type": "integer"}]}`:            ColumnTypeStringList,
		`{"type": ["array", "null"], "items": {"type": "integer"}}`:    ColumnTypeIntegerList,
		`{"oneOf": [{"type": "integer"}, {"type": "null"}]}`:           ColumnTypeInteger,
		`{"oneOf": [{"type": "number"}]}`:                              ColumnTypeDouble,
		`{"oneOf": [{"type": "integer"}, {"type": "string"}]}`:         ColumnTypeMediumText,
		`{"oneOf": [{"enum": ["a"]}, {"type": "null"}]}`:               ColumnTypeMediumText,
		`{"oneOf": [{"type": "array", "items": {"type": "boolean"}}]}`: ColumnTypeBooleanList,
		`{"oneOf": ["not an object", {"type": "boolean"}]}`:            ColumnTypeBoolean,
		`{"oneOf": []}`:                                                ColumnTypeMediumText,
		`{"oneOf": "not a list"}`:                                      ColumnTypeMediumText,
		`"not an object"`:                                              ColumnTypeMediumText,
	}
	for in, want := range cases {
		if got := ColumnTypeForProperty(json.RawMessage(in)); got != want {
			t.Errorf("ColumnTypeForProperty(%s) = %s, want %s", in, got, want)
		}
	}
}

func TestColumnsFromSchema(t *testing.T) {
	cols, err := ColumnsFromSchema([]byte(`{"properties": {
		"specimenID": {"type": "string"},
		"age": {"type": "integer"},
		"tissues": {"type": "array", "items": {"type": "string"}}
	}}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []ColumnModel{
		{"name": "specimenID", "columnType": ColumnTypeMediumText},
		{"name": "age", "columnType": ColumnTypeInteger},
		{"name": "tissues", "columnType": ColumnTypeStringList},
	}
	if !reflect.DeepEqual(cols, want) {
		t.Errorf("ColumnsFromSchema = %v, want %v", cols, want)
	}
	if _, err := ColumnsFromSchema([]byte(`{"type": "object"}`)); err == nil {
		t.Error("ColumnsFromSchema without properties succeeded, want an error")
	}
}

func TestColumnModelAccessors(t *testing.T) {
	if got := (ColumnModel{"id": "123", "name": "n"}).ID(); got != "123" {
		t.Errorf("ID() = %q", got)
	}
	if got := (ColumnModel{"id": float64(456)}).ID(); got != "456" {
		t.Errorf("ID() from number = %q", got)
	}
	if got := (ColumnModel{"id": json.Number("789")}).ID(); got != "789" {
		t.Errorf("ID() from json.Number = %q", got)
	}
	if got := (ColumnModel{}).ID(); got != "" {
		t.Errorf("ID() without id = %q", got)
	}
	if got := (ColumnModel{"name": "n"}).Name(); got != "n" {
		t.Errorf("Name() = %q", got)
	}
}

func TestResolveColumnOrder(t *testing.T) {
	available := []string{"a", "b", "c", "d", "e"}
	cases := []struct {
		pinned, requested, want []string
	}{
		{nil, nil, []string{"a", "b", "c", "d", "e"}},
		{[]string{"c"}, nil, []string{"c", "a", "b", "d", "e"}},
		{[]string{"d", "b"}, []string{"e"}, []string{"d", "b", "e", "a", "c"}},
		// A pinned column named again in requested keeps its pinned place.
		{[]string{"b"}, []string{"e", "b", "a"}, []string{"b", "e", "a", "c", "d"}},
	}
	for _, c := range cases {
		got, err := ResolveColumnOrder(available, c.pinned, c.requested)
		if err != nil {
			t.Errorf("ResolveColumnOrder(%v, %v): %v", c.pinned, c.requested, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("ResolveColumnOrder(%v, %v) = %v, want %v", c.pinned, c.requested, got, c.want)
		}
	}

	if _, err := ResolveColumnOrder(available, nil, []string{"a", "zzz"}); err == nil || !strings.Contains(err.Error(), "zzz") {
		t.Errorf("unknown requested column error = %v, want it to name zzz", err)
	}
}

func TestValidateColumnOrder(t *testing.T) {
	if err := ValidateColumnOrder(nil); err != nil {
		t.Errorf("ValidateColumnOrder(nil) = %v", err)
	}
	if err := ValidateColumnOrder([]string{"a", "b"}); err != nil {
		t.Errorf("ValidateColumnOrder(a, b) = %v", err)
	}
	if err := ValidateColumnOrder([]string{"a", ""}); err == nil {
		t.Error("empty column name accepted")
	}
	err := ValidateColumnOrder([]string{"a", "b", "a"})
	if err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Errorf("duplicate error = %v", err)
	}
}

func TestViewTypeMask(t *testing.T) {
	cases := []struct {
		names []string
		want  int64
	}{
		{[]string{"FILE"}, 0x01},
		{[]string{"file", "FOLDER"}, 0x09},
		{[]string{"FILE", "FILE"}, 0x01},
		{[]string{"PROJECT", "TABLE", "VIEW", "DOCKER"}, 0x02 | 0x04 | 0x10 | 0x20},
		{[]string{"SUBMISSION_VIEW", "DATASET", "DATASET_COLLECTION", "MATERIALIZED_VIEW"}, 0x40 | 0x80 | 0x100 | 0x200},
	}
	for _, c := range cases {
		got, err := ViewTypeMask(c.names)
		if err != nil || got != c.want {
			t.Errorf("ViewTypeMask(%v) = %d, %v; want %d", c.names, got, err, c.want)
		}
	}
	if _, err := ViewTypeMask([]string{"FILE", "NOPE"}); err == nil || !strings.Contains(err.Error(), "NOPE") {
		t.Errorf("unknown view type error = %v", err)
	}
	if _, err := ViewTypeMask(nil); err == nil {
		t.Error("empty view types accepted")
	}
	names := ViewTypeNames()
	if len(names) != len(ViewTypeMasks) || names[0] != "DATASET" {
		t.Errorf("ViewTypeNames = %v, want sorted names", names)
	}
}
