
package synapse

import (
	"context"
	"net/http"
)

const folderConcreteType = "org.sagebionetworks.repo.model.Folder"

// Folder represents a Synapse Folder entity.
// A folder must have a parent — either a Project or another Folder.
type Folder struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	ParentID     string `json:"parentId"`
	Etag         string `json:"etag,omitempty"`
	CreatedOn    string `json:"createdOn,omitempty"`
	ModifiedOn   string `json:"modifiedOn,omitempty"`
	CreatedBy    string `json:"createdBy,omitempty"`
	ModifiedBy   string `json:"modifiedBy,omitempty"`
	ConcreteType string `json:"concreteType"`
}

// CreateFolder creates a new Synapse folder under the given parent (project or folder).
func (c *Client) CreateFolder(ctx context.Context, name, parentID string) (*Folder, error) {
	body := &Folder{
		ConcreteType: folderConcreteType,
		Name:         name,
		ParentID:     parentID,
	}
	var result Folder
	if err := c.do(ctx, http.MethodPost, "/entity", body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetFolder retrieves a Synapse folder by its syn ID.
func (c *Client) GetFolder(ctx context.Context, id string) (*Folder, error) {
	var result Folder
	if err := c.do(ctx, http.MethodGet, "/entity/"+id, nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateFolder updates a Synapse folder. etag is required for optimistic concurrency.
func (c *Client) UpdateFolder(ctx context.Context, id, etag, name, parentID string) (*Folder, error) {
	body := &Folder{
		ID:           id,
		ConcreteType: folderConcreteType,
		Name:         name,
		ParentID:     parentID,
		Etag:         etag,
	}
	var result Folder
	if err := c.do(ctx, http.MethodPut, "/entity/"+id, body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteFolder deletes a Synapse folder by its syn ID.
func (c *Client) DeleteFolder(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/entity/"+id, nil, nil)
}
