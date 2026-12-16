package synapse

import (
	"context"
	"net/http"
)

// Folder represents a Synapse Folder entity.
// A folder must have a parent — either a Project or another Folder.
type Folder struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ParentID     string `json:"parentId"`
	Etag         string `json:"etag,omitempty"`
	CreatedOn    string `json:"createdOn,omitempty"`
	ModifiedOn   string `json:"modifiedOn,omitempty"`
	CreatedBy    string `json:"createdBy,omitempty"`
	ModifiedBy   string `json:"modifiedBy,omitempty"`
	ConcreteType string `json:"concreteType"`
}

// CreateFolder creates a new Synapse folder under the given parent (project or folder).
func (c *Client) CreateFolder(ctx context.Context, name, description, parentID string) (*Folder, error) {
	body := &Folder{
		ConcreteType: FolderConcreteType,
		Name:         name,
		Description:  description,
		ParentID:     parentID,
	}
	var result Folder
	if err := c.do(ctx, http.MethodPost, reqPath("/entity"), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetFolder retrieves a Synapse folder by its syn ID.
func (c *Client) GetFolder(ctx context.Context, id string) (*Folder, error) {
	var result Folder
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}", asEntityID(id)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateFolder renames, re-describes or moves a Synapse folder. etag is
// required for optimistic concurrency. Changing parentID moves the folder and
// everything in it.
func (c *Client) UpdateFolder(ctx context.Context, id, etag, name, description, parentID string) (*Folder, error) {
	var fields map[string]interface{}
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}", asEntityID(id)), nil, &fields); err != nil {
		return nil, err
	}
	fields["name"] = name
	fields["parentId"] = parentID
	SetEntityField(fields, "description", description)
	if etag != "" {
		fields["etag"] = etag
	}
	var result Folder
	if err := c.do(ctx, http.MethodPut, reqPath("/entity/{id}", asEntityID(id)), fields, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteFolder deletes a Synapse folder by its syn ID.
func (c *Client) DeleteFolder(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/entity/{id}", asEntityID(id)), nil, nil)
}
