package synapse

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// IDs from configuration, state or `terraform import` end up in request
// paths. A "#" or "?" in one would cut the path short ("syn123#" makes
// DELETE /entity/syn123#/schema/binding a DELETE of the entity), and "/" or
// ".." would point it at another object. So every request path is built by
// reqPath from a fixed template and values that were checked first, and
// Client.do takes only such a path, never a plain string.

var (
	entityIDRE  = regexp.MustCompile(`^syn[0-9]+$`)
	numericIDRE = regexp.MustCompile(`^[0-9]+$`)

	// A template is literal path segments made only of letters, and
	// {placeholders}, such as /entity/{id}/acl. Since syn IDs, numeric IDs
	// and schema URIs all contain digits or punctuation, a value pasted into
	// the template instead of passed as a placeholder is rejected.
	templateRE    = regexp.MustCompile(`^(/([A-Za-z]+|\{[A-Za-z]+\}))+$`)
	placeholderRE = regexp.MustCompile(`^\{[A-Za-z]+\}$`)
)

// ValidateEntityID checks a Synapse entity ID such as syn12345678.
func ValidateEntityID(id string) error {
	if !entityIDRE.MatchString(id) {
		return fmt.Errorf("%q is not a Synapse entity ID such as syn12345678", id)
	}
	return nil
}

// ValidateNumericID checks a numeric Synapse ID, such as the ID of a team,
// principal, schema organization or curation task. kind names the ID in the
// error.
func ValidateNumericID(kind, id string) error {
	if !numericIDRE.MatchString(id) {
		return fmt.Errorf("%q is not a %s ID: it must contain only digits", id, kind)
	}
	return nil
}

// pathValue is a value checked for use in a request path. Make one with
// asEntityID, asNumericID, asSchemaURI or asSegment.
type pathValue struct {
	value string
	err   error
}

// asEntityID is an entity ID, which must look like syn12345678.
func asEntityID(id string) pathValue {
	return pathValue{value: id, err: ValidateEntityID(id)}
}

// asNumericID is a numeric ID of the given kind, such as "team".
func asNumericID(kind, id string) pathValue {
	return pathValue{value: id, err: ValidateNumericID(kind, id)}
}

// asSchemaURI is a JSON schema URI such as my.org-Biospecimen-1.0.0.
func asSchemaURI(uri string) pathValue {
	return pathValue{value: uri, err: ValidateSchemaURI(uri)}
}

// asSegment is an opaque value Synapse handed out, such as an upload ID or
// an asynchronous job token. It is escaped so it stays one path segment.
func asSegment(s string) pathValue {
	if s == "" || s == "." || s == ".." {
		return pathValue{err: fmt.Errorf("%q is not a valid path segment", s)}
	}
	return pathValue{value: url.PathEscape(s)}
}

// apiPath is the path, and optional query, of a Synapse REST request,
// relative to the service's base URL. The zero value is not a valid path.
type apiPath struct {
	path  string
	query url.Values
	err   error
}

// reqPath fills the {placeholders} of template, in order, with values. The
// result carries the error of the first value that failed its check, and
// Client.do returns that error without sending anything.
func reqPath(template string, values ...pathValue) apiPath {
	if !templateRE.MatchString(template) {
		return apiPath{err: fmt.Errorf("invalid request path template %q", template)}
	}
	segments := strings.Split(template, "/")[1:]
	var b strings.Builder
	next := 0
	for _, s := range segments {
		b.WriteByte('/')
		if !placeholderRE.MatchString(s) {
			b.WriteString(s)
			continue
		}
		if next == len(values) {
			return apiPath{err: fmt.Errorf("request path template %q has more placeholders than values", template)}
		}
		v := values[next]
		next++
		if v.err != nil {
			return apiPath{err: v.err}
		}
		b.WriteString(v.value)
	}
	if next != len(values) {
		return apiPath{err: fmt.Errorf("request path template %q has fewer placeholders than values", template)}
	}
	return apiPath{path: b.String()}
}

// withQuery returns the path with a query string. Values are encoded, so
// they cannot add parameters or change the path.
func (p apiPath) withQuery(q url.Values) apiPath {
	p.query = q
	return p
}

// String returns the path and query as sent.
func (p apiPath) String() string {
	if len(p.query) == 0 {
		return p.path
	}
	return p.path + "?" + p.query.Encode()
}

// check returns why the path must not be sent, or nil.
func (p apiPath) check() error {
	if p.err != nil {
		return p.err
	}
	if p.path == "" {
		return fmt.Errorf("empty request path")
	}
	return nil
}
