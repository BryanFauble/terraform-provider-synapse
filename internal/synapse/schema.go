package synapse

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var (
	namePartRE      = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]*$`)
	semanticVersion = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
)

func checkDottedName(kind, name string) error {
	for _, part := range strings.Split(name, ".") {
		if part == "" {
			return fmt.Errorf("%s name sections must not be empty: %q", kind, name)
		}
		if !namePartRE.MatchString(part) {
			return fmt.Errorf("%s name sections must start with a letter and contain only letters and digits: %q", kind, name)
		}
	}
	return nil
}

// ValidateOrganizationName checks a JSON schema organization name: 6 to 250
// characters in dot-separated sections that start with a letter and contain
// only letters and digits, and not containing "sagebionetworks".
func ValidateOrganizationName(name string) error {
	if len(name) < 6 || len(name) > 250 {
		return fmt.Errorf("organization name must be 6 to 250 characters long: %q", name)
	}
	if strings.Contains(strings.ToLower(name), "sagebionetworks") {
		return fmt.Errorf("organization name must not contain 'sagebionetworks': %q", name)
	}
	return checkDottedName("organization", name)
}

// ValidateSchemaName checks a JSON schema name: dot-separated sections that
// start with a letter and contain only letters and digits.
func ValidateSchemaName(name string) error {
	return checkDottedName("schema", name)
}

// ValidateSemanticVersion checks a JSON schema version such as 1.0.0.
func ValidateSemanticVersion(version string) error {
	if !semanticVersion.MatchString(version) {
		return fmt.Errorf("schema version must be a semantic version such as 1.0.0: %q", version)
	}
	if version == "0.0.0" {
		return errors.New("schema version must start at 0.0.1 or higher")
	}
	return nil
}

// SchemaURI is the URI Synapse gives a registered schema version, e.g.
// my.org-Biospecimen-1.0.0. Without a version it names the latest version.
func SchemaURI(organization, name, version string) string {
	uri := organization + "-" + name
	if version != "" {
		uri += "-" + version
	}
	return uri
}

// ParseSchemaURI splits a schema URI into organization, name and version.
// The version is empty for an unversioned URI. Each part must be valid (see
// ValidateOrganizationName, ValidateSchemaName and ValidateSemanticVersion),
// so a URI never holds characters such as "/", "?" or "#".
func ParseSchemaURI(uri string) (organization, name, version string, err error) {
	parts := strings.Split(uri, "-")
	switch len(parts) {
	case 2:
		organization, name = parts[0], parts[1]
	case 3:
		organization, name, version = parts[0], parts[1], parts[2]
	default:
		return "", "", "", fmt.Errorf("%q is not a schema URI of the form <organization>-<name>[-<version>]", uri)
	}
	if organization == "" || name == "" {
		return "", "", "", fmt.Errorf("%q is not a schema URI of the form <organization>-<name>[-<version>]", uri)
	}
	// Only the characters are checked, not the rules for creating an
	// organization (length, no "sagebionetworks"): a URI may name a schema in
	// an existing organization such as Synapse's own org.sagebionetworks.
	if err := checkDottedName("organization", organization); err != nil {
		return "", "", "", fmt.Errorf("%q is not a valid schema URI: %w", uri, err)
	}
	if err := ValidateSchemaName(name); err != nil {
		return "", "", "", fmt.Errorf("%q is not a valid schema URI: %w", uri, err)
	}
	if version != "" {
		if err := ValidateSemanticVersion(version); err != nil {
			return "", "", "", fmt.Errorf("%q is not a valid schema URI: %w", uri, err)
		}
	}
	return organization, name, version, nil
}

// ValidateSchemaURI checks a versioned or unversioned schema URI, such as
// my.org-Biospecimen-1.0.0 or my.org-Biospecimen.
func ValidateSchemaURI(uri string) error {
	_, _, _, err := ParseSchemaURI(uri)
	return err
}

// SameSchema reports whether a bound schema URI satisfies the declared one:
// the same URI, or a version of a declared unversioned URI.
func SameSchema(declared, bound string) bool {
	if declared == "" || bound == "" {
		return declared == bound
	}
	return bound == declared || strings.HasPrefix(bound, declared+"-")
}

// ── Organizations ────────────────────────────────────────────────────────────

// Organization is a JSON schema organization.
type Organization struct {
	ID        FlexString `json:"id"`
	Name      string     `json:"name"`
	CreatedOn string     `json:"createdOn,omitempty"`
	CreatedBy string     `json:"createdBy,omitempty"`
}

// CreateOrganization creates a JSON schema organization.
func (c *Client) CreateOrganization(ctx context.Context, name string) (*Organization, error) {
	var result Organization
	body := map[string]string{"organizationName": name}
	if err := c.do(ctx, http.MethodPost, reqPath("/schema/organization"), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetOrganization returns a JSON schema organization by name.
func (c *Client) GetOrganization(ctx context.Context, name string) (*Organization, error) {
	var result Organization
	if err := c.do(ctx, http.MethodGet, reqPath("/schema/organization").withQuery(url.Values{"name": {name}}), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteOrganization deletes a JSON schema organization. Synapse refuses if
// it still has schemas.
func (c *Client) DeleteOrganization(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/schema/organization/{id}", asNumericID("schema organization", id)), nil, nil)
}

// GetOrganizationACL returns the ACL of a JSON schema organization.
func (c *Client) GetOrganizationACL(ctx context.Context, id string) (*ACL, error) {
	var result ACL
	if err := c.do(ctx, http.MethodGet, reqPath("/schema/organization/{id}/acl", asNumericID("schema organization", id)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// SetOrganizationGrants writes grants for specific principals to an
// organization's ACL and removes the principals in remove, leaving every
// other entry alone.
func (c *Client) SetOrganizationGrants(ctx context.Context, id string, grants []Grant, remove map[int64]bool) error {
	defer c.lock("org-acl:" + id)()
	acl, err := c.GetOrganizationACL(ctx, id)
	if err != nil {
		return err
	}
	acl.ResourceAccess = ApplyGrants(acl.ResourceAccess, grants, remove)
	return c.do(ctx, http.MethodPut, reqPath("/schema/organization/{id}/acl", asNumericID("schema organization", id)), acl, nil)
}

// ── JSON schemas ─────────────────────────────────────────────────────────────

// JSONSchemaVersionInfo describes one registered version of a JSON schema.
type JSONSchemaVersionInfo struct {
	OrganizationID   FlexString `json:"organizationId"`
	OrganizationName string     `json:"organizationName"`
	SchemaID         FlexString `json:"schemaId"`
	ID               string     `json:"$id"`
	SchemaName       string     `json:"schemaName"`
	VersionID        FlexString `json:"versionId"`
	SemanticVersion  string     `json:"semanticVersion"`
	JSONSHA256Hex    string     `json:"jsonSHA256Hex"`
	CreatedOn        string     `json:"createdOn"`
	CreatedBy        string     `json:"createdBy"`
}

// RegisterJSONSchema registers one version of a JSON schema. Synapse sets the
// body's top-level "$id"; any "$id" in body is replaced.
func (c *Client) RegisterJSONSchema(ctx context.Context, organization, name, version string, body []byte) (*JSONSchemaVersionInfo, error) {
	uri := SchemaURI(organization, name, version)
	if err := ValidateSchemaURI(uri); err != nil {
		return nil, err
	}
	schema, err := WithSchemaID(body, c.baseURL+"/schema/type/registered/"+uri)
	if err != nil {
		return nil, fmt.Errorf("schema body: %w", err)
	}
	request := map[string]interface{}{
		"concreteType": "org.sagebionetworks.repo.model.schema.CreateSchemaRequest",
		"schema":       json.RawMessage(schema),
		"dryRun":       false,
	}
	var response struct {
		NewVersionInfo JSONSchemaVersionInfo `json:"newVersionInfo"`
	}
	if err := c.runAsyncJob(ctx, "/schema/type/create/async", request, &response); err != nil {
		return nil, fmt.Errorf("registering schema %s: %w", uri, err)
	}
	return &response.NewVersionInfo, nil
}

// GetJSONSchemaBody returns the body of a registered schema. An unversioned
// URI returns the latest version.
func (c *Client) GetJSONSchemaBody(ctx context.Context, uri string) ([]byte, error) {
	var raw json.RawMessage
	if err := c.do(ctx, http.MethodGet, reqPath("/schema/type/registered/{uri}", asSchemaURI(uri)), nil, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// DeleteJSONSchema deletes a registered schema version (or, for an
// unversioned URI, every version).
func (c *Client) DeleteJSONSchema(ctx context.Context, uri string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/schema/type/registered/{uri}", asSchemaURI(uri)), nil, nil)
}

// runAsyncJob starts a Synapse asynchronous job at path, such as
// /schema/type/create/async, and waits for its response.
func (c *Client) runAsyncJob(ctx context.Context, path string, request, out interface{}) error {
	var start struct {
		Token string `json:"token"`
	}
	if err := c.do(ctx, http.MethodPost, reqPath(path+"/start"), request, &start); err != nil {
		return err
	}
	poll := reqPath(path+"/get/{token}", asSegment(start.Token))
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	for {
		var raw json.RawMessage
		status, err := c.request(ctx, http.MethodGet, c.baseURL, poll, nil, &raw)
		if err != nil {
			return err
		}
		var job struct {
			JobState     string `json:"jobState"`
			ErrorMessage string `json:"errorMessage"`
			ErrorDetails string `json:"errorDetails"`
		}
		_ = json.Unmarshal(raw, &job)
		switch {
		case job.JobState == "FAILED":
			msg := job.ErrorMessage
			if msg == "" {
				msg = job.ErrorDetails
			}
			return fmt.Errorf("asynchronous job failed: %s", msg)
		case status != http.StatusAccepted && job.JobState != "PROCESSING":
			return json.Unmarshal(raw, out)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for asynchronous job %s: %w", start.Token, ctx.Err())
		case <-time.After(c.pollInterval):
		}
	}
}

// ── Schema bindings ──────────────────────────────────────────────────────────

// JSONSchemaBinding is a JSON schema bound to an entity.
type JSONSchemaBinding struct {
	JSONSchemaVersionInfo    JSONSchemaVersionInfo `json:"jsonSchemaVersionInfo"`
	ObjectType               string                `json:"objectType"`
	EnableDerivedAnnotations bool                  `json:"enableDerivedAnnotations"`
	CreatedOn                string                `json:"createdOn"`
	CreatedBy                string                `json:"createdBy"`
}

// BindJSONSchema binds a schema to a project, folder or record set, replacing
// any schema bound to it before.
func (c *Client) BindJSONSchema(ctx context.Context, entityID, schemaURI string, enableDerivedAnnotations bool) (*JSONSchemaBinding, error) {
	body := map[string]interface{}{
		"entityId":                 entityID,
		"schema$id":                schemaURI,
		"enableDerivedAnnotations": enableDerivedAnnotations,
	}
	var result JSONSchemaBinding
	if err := c.do(ctx, http.MethodPut, reqPath("/entity/{id}/schema/binding", asEntityID(entityID)), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetJSONSchemaBinding returns the schema bound to an entity. It returns a
// NotFoundError if none is bound.
func (c *Client) GetJSONSchemaBinding(ctx context.Context, entityID string) (*JSONSchemaBinding, error) {
	var result JSONSchemaBinding
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}/schema/binding", asEntityID(entityID)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UnbindJSONSchema removes the schema bound to an entity.
func (c *Client) UnbindJSONSchema(ctx context.Context, entityID string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/entity/{id}/schema/binding", asEntityID(entityID)), nil, nil)
}
