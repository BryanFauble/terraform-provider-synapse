package synapse

import (
	"context"
	"net/http"
)

// Project represents a Synapse Project entity.
type Project struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Description  string `json:"description,omitempty"`
	ParentID     string `json:"parentId,omitempty"`
	Etag         string `json:"etag,omitempty"`
	CreatedOn    string `json:"createdOn,omitempty"`
	ModifiedOn   string `json:"modifiedOn,omitempty"`
	CreatedBy    string `json:"createdBy,omitempty"`
	ModifiedBy   string `json:"modifiedBy,omitempty"`
	ConcreteType string `json:"concreteType"`
}

// CreateProject creates a new Synapse project.
func (c *Client) CreateProject(ctx context.Context, name, description string) (*Project, error) {
	body := &Project{
		ConcreteType: ProjectConcreteType,
		Name:         name,
		Description:  description,
	}
	var result Project
	if err := c.do(ctx, http.MethodPost, reqPath("/entity"), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetProject retrieves a Synapse project by its syn ID (e.g. "syn12345678").
func (c *Client) GetProject(ctx context.Context, id string) (*Project, error) {
	var result Project
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}", asEntityID(id)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateProject updates a Synapse project's name and description. etag is
// required for optimistic concurrency. The current entity is read first and
// changed in place, so server-managed fields (such as parentId) and fields
// this provider does not manage are kept.
func (c *Client) UpdateProject(ctx context.Context, id, etag, name, description string) (*Project, error) {
	var fields map[string]interface{}
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}", asEntityID(id)), nil, &fields); err != nil {
		return nil, err
	}
	fields["name"] = name
	SetEntityField(fields, "description", description)
	if etag != "" {
		fields["etag"] = etag
	}

	var result Project
	if err := c.do(ctx, http.MethodPut, reqPath("/entity/{id}", asEntityID(id)), fields, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteProject deletes a Synapse project by its syn ID.
func (c *Client) DeleteProject(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/entity/{id}", asEntityID(id)), nil, nil)
}
