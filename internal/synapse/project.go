// Copyright IBM Corp. 2021, 2025
// SPDX-License-Identifier: MPL-2.0

package synapse

import (
	"context"
	"net/http"
)

const projectConcreteType = "org.sagebionetworks.repo.model.Project"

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
		ConcreteType: projectConcreteType,
		Name:         name,
		Description:  description,
	}
	var result Project
	if err := c.do(ctx, http.MethodPost, "/entity", body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetProject retrieves a Synapse project by its syn ID (e.g. "syn12345678").
func (c *Client) GetProject(ctx context.Context, id string) (*Project, error) {
	var result Project
	if err := c.do(ctx, http.MethodGet, "/entity/"+id, nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateProject updates a Synapse project. etag is required for optimistic concurrency.
// It fetches the current entity first to preserve server-managed fields (e.g. parentId)
// that the Synapse API requires to be present in PUT requests.
func (c *Client) UpdateProject(ctx context.Context, id, etag, name, description string) (*Project, error) {
	current, err := c.GetProject(ctx, id)
	if err != nil {
		return nil, err
	}
	current.Name = name
	current.Description = description
	current.Etag = etag

	var result Project
	if err := c.do(ctx, http.MethodPut, "/entity/"+id, current, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteProject deletes a Synapse project by its syn ID.
func (c *Client) DeleteProject(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/entity/"+id, nil, nil)
}
