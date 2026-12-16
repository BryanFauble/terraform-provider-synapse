package synapse

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// Synapse column types used for columns made from a JSON schema.
const (
	ColumnTypeMediumText  = "MEDIUMTEXT"
	ColumnTypeDouble      = "DOUBLE"
	ColumnTypeInteger     = "INTEGER"
	ColumnTypeBoolean     = "BOOLEAN"
	ColumnTypeStringList  = "STRING_LIST"
	ColumnTypeIntegerList = "INTEGER_LIST"
	ColumnTypeBooleanList = "BOOLEAN_LIST"
)

var scalarColumnTypes = map[string]string{
	"string":  ColumnTypeMediumText,
	"number":  ColumnTypeDouble,
	"integer": ColumnTypeInteger,
	"boolean": ColumnTypeBoolean,
}

var listColumnTypes = map[string]string{
	"string":  ColumnTypeStringList,
	"integer": ColumnTypeIntegerList,
	"boolean": ColumnTypeBooleanList,
}

// ViewTypeMasks maps entity type names to the bits of an entity view's
// viewTypeMask.
var ViewTypeMasks = map[string]int64{
	"FILE":               0x01,
	"PROJECT":            0x02,
	"TABLE":              0x04,
	"FOLDER":             0x08,
	"VIEW":               0x10,
	"DOCKER":             0x20,
	"SUBMISSION_VIEW":    0x40,
	"DATASET":            0x80,
	"DATASET_COLLECTION": 0x100,
	"MATERIALIZED_VIEW":  0x200,
}

// ViewTypeNames returns the accepted view type names, sorted.
func ViewTypeNames() []string {
	names := make([]string, 0, len(ViewTypeMasks))
	for n := range ViewTypeMasks {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// ViewTypeMask combines view type names into a viewTypeMask.
func ViewTypeMask(names []string) (int64, error) {
	var mask int64
	for _, n := range names {
		bit, ok := ViewTypeMasks[strings.ToUpper(n)]
		if !ok {
			return 0, fmt.Errorf("unknown view type %q; expected one of %s", n, strings.Join(ViewTypeNames(), ", "))
		}
		mask |= bit
	}
	if mask == 0 {
		return 0, fmt.Errorf("at least one view type is required")
	}
	return mask, nil
}

// ColumnTypeForProperty returns the Synapse column type for a JSON schema
// property, following the curator extension of the Synapse Python client:
// enums are MEDIUMTEXT, arrays become list columns, nullable single types use
// that type, and anything undetermined is MEDIUMTEXT.
func ColumnTypeForProperty(raw json.RawMessage) string {
	var prop map[string]interface{}
	if err := json.Unmarshal(raw, &prop); err != nil {
		return ColumnTypeMediumText
	}
	if _, ok := prop["enum"]; ok {
		return ColumnTypeMediumText
	}
	if t, ok := prop["type"]; ok {
		jsType, ok := singleType(t)
		if !ok {
			return ColumnTypeMediumText
		}
		if jsType == "array" {
			return listColumnType(prop)
		}
		if ct, ok := scalarColumnTypes[jsType]; ok {
			return ct
		}
		return ColumnTypeMediumText
	}
	if oneOf, ok := prop["oneOf"].([]interface{}); ok {
		return oneOfColumnType(oneOf)
	}
	return ColumnTypeMediumText
}

// singleType returns the JSON schema type, ignoring "null" in a list of
// types. ok is false if there is not exactly one non-null type.
func singleType(t interface{}) (string, bool) {
	switch v := t.(type) {
	case string:
		return v, true
	case []interface{}:
		var types []string
		for _, item := range v {
			if s, ok := item.(string); ok && s != "null" {
				types = append(types, s)
			} else if !ok {
				return "", false
			}
		}
		if len(types) == 1 {
			return types[0], true
		}
	}
	return "", false
}

func listColumnType(prop map[string]interface{}) string {
	items, ok := prop["items"].(map[string]interface{})
	if !ok {
		return ColumnTypeStringList
	}
	if _, ok := items["enum"]; ok {
		return ColumnTypeStringList
	}
	if t, ok := items["type"].(string); ok {
		if ct, ok := listColumnTypes[t]; ok {
			return ct
		}
	}
	return ColumnTypeStringList
}

func oneOfColumnType(oneOf []interface{}) string {
	var typed []map[string]interface{}
	for _, item := range oneOf {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if _, ok := m["enum"]; ok {
			return ColumnTypeMediumText
		}
		if t, ok := m["type"]; ok && t != "null" {
			typed = append(typed, m)
		}
	}
	if len(typed) != 1 {
		return ColumnTypeMediumText
	}
	t, _ := typed[0]["type"].(string)
	if t == "array" {
		return listColumnType(typed[0])
	}
	if ct, ok := scalarColumnTypes[t]; ok {
		return ct
	}
	return ColumnTypeMediumText
}

// ValidateColumnOrder checks a requested column order without knowing the
// available columns: every entry must be a non-empty, unique name.
func ValidateColumnOrder(requested []string) error {
	seen := map[string]bool{}
	var dupes []string
	for _, c := range requested {
		if c == "" {
			return fmt.Errorf("column_order must not contain empty column names")
		}
		if seen[c] {
			dupes = append(dupes, c)
		}
		seen[c] = true
	}
	if len(dupes) > 0 {
		return fmt.Errorf("column_order contains duplicate values: %s", strings.Join(dupes, ", "))
	}
	return nil
}

// ResolveColumnOrder returns the pinned columns, then the requested columns
// not already placed, then the remaining available columns in their existing
// order. Every requested column must be available.
func ResolveColumnOrder(available, pinned, requested []string) ([]string, error) {
	if err := ValidateColumnOrder(requested); err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, c := range available {
		have[c] = true
	}
	var unknown []string
	for _, c := range requested {
		if !have[c] {
			unknown = append(unknown, c)
		}
	}
	if len(unknown) > 0 {
		return nil, fmt.Errorf("column_order names columns that are not available: %s (available: %s)",
			strings.Join(unknown, ", "), strings.Join(available, ", "))
	}
	placed := map[string]bool{}
	var out []string
	for _, group := range [][]string{pinned, requested, available} {
		for _, c := range group {
			if !placed[c] {
				placed[c] = true
				out = append(out, c)
			}
		}
	}
	return out, nil
}

// ColumnModel is a Synapse column model. It is kept as raw JSON fields so the
// default view columns can be sent back exactly as Synapse described them.
type ColumnModel map[string]interface{}

// Name returns the column name.
func (c ColumnModel) Name() string {
	s, _ := c["name"].(string)
	return s
}

// ID returns the column model ID, or "" if it has none yet.
func (c ColumnModel) ID() string {
	switch v := c["id"].(type) {
	case string:
		return v
	case float64:
		return fmt.Sprintf("%.0f", v)
	case json.Number:
		return v.String()
	}
	return ""
}

// ColumnsFromSchema returns one column per property of a JSON schema, in the
// order of its properties.
func ColumnsFromSchema(body []byte) ([]ColumnModel, error) {
	props, err := SchemaProperties(body)
	if err != nil {
		return nil, err
	}
	cols := make([]ColumnModel, len(props))
	for i, p := range props {
		cols[i] = ColumnModel{"name": p.Key, "columnType": ColumnTypeForProperty(p.Value)}
	}
	return cols, nil
}

// GetDefaultViewColumns returns the default columns of an entity view with
// the given viewTypeMask.
func (c *Client) GetDefaultViewColumns(ctx context.Context, viewTypeMask int64) ([]ColumnModel, error) {
	var result struct {
		List []ColumnModel `json:"list"`
	}
	path := reqPath("/column/tableview/defaults").withQuery(url.Values{
		"viewEntityType": {"entityview"},
		"viewTypeMask":   {strconv.FormatInt(viewTypeMask, 10)},
	})
	if err := c.do(ctx, http.MethodGet, path, nil, &result); err != nil {
		return nil, err
	}
	return result.List, nil
}

// columnModelConcreteType is the concreteType of a ColumnModel.
const columnModelConcreteType = "org.sagebionetworks.repo.model.table.ColumnModel"

// CreateColumnModels creates (or finds, since column models are immutable and
// shared) column models and returns them with their IDs, in the same order.
func (c *Client) CreateColumnModels(ctx context.Context, columns []ColumnModel) ([]ColumnModel, error) {
	// Synapse decodes each element of a ListWrapper by its own concreteType.
	list := make([]ColumnModel, len(columns))
	for i, col := range columns {
		cp := ColumnModel{"concreteType": columnModelConcreteType}
		for k, v := range col {
			if k != "id" {
				cp[k] = v
			}
		}
		list[i] = cp
	}
	body := map[string]interface{}{
		"concreteType": "org.sagebionetworks.repo.model.ListWrapper",
		"list":         list,
	}
	var result struct {
		List []ColumnModel `json:"list"`
	}
	if err := c.do(ctx, http.MethodPost, reqPath("/column/batch"), body, &result); err != nil {
		return nil, err
	}
	if len(result.List) != len(columns) {
		return nil, fmt.Errorf("creating column models: sent %d, got %d back", len(columns), len(result.List))
	}
	return result.List, nil
}

// GetColumnModel returns one column model by ID.
func (c *Client) GetColumnModel(ctx context.Context, id string) (ColumnModel, error) {
	var result ColumnModel
	if err := c.do(ctx, http.MethodGet, reqPath("/column/{id}", asNumericID("column model", id)), nil, &result); err != nil {
		return nil, err
	}
	return result, nil
}
