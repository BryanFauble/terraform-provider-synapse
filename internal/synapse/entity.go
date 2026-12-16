package synapse

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

// Concrete types of the Synapse entities this provider manages.
const (
	ProjectConcreteType    = "org.sagebionetworks.repo.model.Project"
	FolderConcreteType     = "org.sagebionetworks.repo.model.Folder"
	RecordSetConcreteType  = "org.sagebionetworks.repo.model.RecordSet"
	EntityViewConcreteType = "org.sagebionetworks.repo.model.table.EntityView"
)

// Entity holds the fields of a Synapse entity that this provider reads. The
// type-specific fields are empty for entity types that do not have them.
type Entity struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ParentID     string `json:"parentId,omitempty"`
	Etag         string `json:"etag,omitempty"`
	ConcreteType string `json:"concreteType"`
	CreatedOn    string `json:"createdOn,omitempty"`
	ModifiedOn   string `json:"modifiedOn,omitempty"`
	CreatedBy    string `json:"createdBy,omitempty"`
	ModifiedBy   string `json:"modifiedBy,omitempty"`

	// Versionable entities (record sets, views).
	VersionNumber int64 `json:"versionNumber,omitempty"`

	// Record sets.
	DataFileHandleID string   `json:"dataFileHandleId,omitempty"`
	UpsertKey        []string `json:"upsertKey,omitempty"`

	// Views.
	ColumnIDs    []string `json:"columnIds,omitempty"`
	ScopeIDs     []string `json:"scopeIds,omitempty"`
	ViewTypeMask int64    `json:"viewTypeMask,omitempty"`
}

// GetEntity retrieves any entity by its syn ID.
func (c *Client) GetEntity(ctx context.Context, id string) (*Entity, error) {
	var result Entity
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}", asEntityID(id)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// CreateEntity creates an entity. body must carry a concreteType.
func (c *Client) CreateEntity(ctx context.Context, body interface{}) (*Entity, error) {
	var result Entity
	if err := c.do(ctx, http.MethodPost, reqPath("/entity"), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateEntity reads the entity, lets mutate change its JSON fields, and
// writes it back. Working on the raw JSON keeps fields this provider does not
// model, which a PUT would otherwise clear.
func (c *Client) UpdateEntity(ctx context.Context, id string, mutate func(fields map[string]interface{})) (*Entity, error) {
	var fields map[string]interface{}
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}", asEntityID(id)), nil, &fields); err != nil {
		return nil, err
	}
	mutate(fields)
	var result Entity
	if err := c.do(ctx, http.MethodPut, reqPath("/entity/{id}", asEntityID(id)), fields, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteEntity moves an entity to the trash.
func (c *Client) DeleteEntity(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/entity/{id}", asEntityID(id)), nil, nil)
}

// EntityPathHeader is one element of an entity's path.
type EntityPathHeader struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

// GetEntityPath returns the path from the Synapse root to the entity.
func (c *Client) GetEntityPath(ctx context.Context, id string) ([]EntityPathHeader, error) {
	var result struct {
		Path []EntityPathHeader `json:"path"`
	}
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}/path", asEntityID(id)), nil, &result); err != nil {
		return nil, err
	}
	return result.Path, nil
}

// ProjectIDOf returns the ID of the project that contains the entity (the
// entity itself if it is a project).
func (c *Client) ProjectIDOf(ctx context.Context, id string) (string, error) {
	path, err := c.GetEntityPath(ctx, id)
	if err != nil {
		return "", err
	}
	for _, h := range path {
		if h.Type == ProjectConcreteType {
			return h.ID, nil
		}
	}
	return "", fmt.Errorf("entity %s is not inside a project", id)
}

// SetEntityField sets or clears (when value is empty) a string field.
func SetEntityField(fields map[string]interface{}, key, value string) {
	if value == "" {
		delete(fields, key)
		return
	}
	fields[key] = value
}

// stripSynPrefix turns "syn123" into "123", which some endpoints require.
func stripSynPrefix(id string) string {
	return strings.TrimPrefix(strings.ToLower(id), "syn")
}

// UploadDestination describes where files uploaded into a container go.
type UploadDestination struct {
	ConcreteType      string      `json:"concreteType"`
	StorageLocationID json.Number `json:"storageLocationId"`
}

// Upload destination types that accept Synapse multipart uploads.
var multipartUploadDestinations = map[string]bool{
	"org.sagebionetworks.repo.model.file.S3UploadDestination":          true,
	"org.sagebionetworks.repo.model.file.ExternalS3UploadDestination":  true,
	"org.sagebionetworks.repo.model.file.ExternalGCPUploadDestination": true,
}

// GetUploadDestination returns the default upload destination of a project
// or folder.
func (c *Client) GetUploadDestination(ctx context.Context, containerID string) (*UploadDestination, error) {
	var result UploadDestination
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}/uploadDestination", asEntityID(containerID)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
