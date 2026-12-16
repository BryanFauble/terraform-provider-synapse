package synapse

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// ObjectMember is one member of a JSON object, in document order.
type ObjectMember struct {
	Key   string
	Value json.RawMessage
}

// OrderedObject parses a JSON object and returns its members in document
// order. Go maps lose that order, and the order of a schema's properties
// decides the order of the columns made from it.
func OrderedObject(raw []byte) ([]ObjectMember, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("parsing JSON: %w", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, errors.New("expected a JSON object")
	}
	var members []ObjectMember
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("parsing JSON: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return nil, errors.New("parsing JSON: expected an object key")
		}
		var value json.RawMessage
		if err := dec.Decode(&value); err != nil {
			return nil, fmt.Errorf("parsing JSON value of %q: %w", key, err)
		}
		members = append(members, ObjectMember{Key: key, Value: value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, fmt.Errorf("parsing JSON: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("parsing JSON: unexpected data after the object")
	}
	return members, nil
}

// encodeObject writes members back out as a compact JSON object.
func encodeObject(members []ObjectMember) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, m := range members {
		if i > 0 {
			buf.WriteByte(',')
		}
		key, err := json.Marshal(m.Key)
		if err != nil {
			return nil, err
		}
		buf.Write(key)
		buf.WriteByte(':')
		var value bytes.Buffer
		if err := json.Compact(&value, m.Value); err != nil {
			return nil, fmt.Errorf("value of %q: %w", m.Key, err)
		}
		buf.Write(value.Bytes())
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// WithoutSchemaID returns the schema body without its top-level "$id",
// which Synapse sets when a schema is registered. Member order is kept.
func WithoutSchemaID(body []byte) ([]byte, error) {
	members, err := OrderedObject(body)
	if err != nil {
		return nil, err
	}
	kept := members[:0]
	for _, m := range members {
		if m.Key != "$id" {
			kept = append(kept, m)
		}
	}
	return encodeObject(kept)
}

// WithSchemaID returns the schema body with its top-level "$id" set to id,
// placed first. Member order is otherwise kept.
func WithSchemaID(body []byte, id string) ([]byte, error) {
	members, err := OrderedObject(body)
	if err != nil {
		return nil, err
	}
	idValue, err := json.Marshal(id)
	if err != nil {
		return nil, err
	}
	out := []ObjectMember{{Key: "$id", Value: idValue}}
	for _, m := range members {
		if m.Key != "$id" {
			out = append(out, m)
		}
	}
	return encodeObject(out)
}

// SchemaProperties returns the members of a JSON schema's "properties", in
// document order.
func SchemaProperties(body []byte) ([]ObjectMember, error) {
	members, err := OrderedObject(body)
	if err != nil {
		return nil, err
	}
	for _, m := range members {
		if m.Key == "properties" {
			props, err := OrderedObject(m.Value)
			if err != nil {
				return nil, errors.New("the 'properties' field of the JSON schema must be an object")
			}
			return props, nil
		}
	}
	return nil, errors.New("the JSON schema is missing a 'properties' field")
}

// SchemaPropertyNames returns the names of a JSON schema's properties, in
// document order.
func SchemaPropertyNames(body []byte) ([]string, error) {
	props, err := SchemaProperties(body)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(props))
	for i, p := range props {
		names[i] = p.Key
	}
	return names, nil
}
