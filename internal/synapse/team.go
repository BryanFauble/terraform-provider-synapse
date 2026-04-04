package synapse

import (
	"context"
	"fmt"
	"net/http"
)

// Team represents a Synapse Team.
// Team IDs are integers (not "syn"-prefixed), but are formatted as strings
// in Terraform so they can be used directly as ACL principal_id values.
type Team struct {
	ID          string `json:"id,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Etag        string `json:"etag,omitempty"`
	CreatedOn   string `json:"createdOn,omitempty"`
	ModifiedOn  string `json:"modifiedOn,omitempty"`
	CreatedBy   string `json:"createdBy,omitempty"`
}

func (c *Client) CreateTeam(ctx context.Context, name, description string) (*Team, error) {
	body := &Team{Name: name, Description: description}
	var result Team
	if err := c.do(ctx, http.MethodPost, "/team", body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) GetTeam(ctx context.Context, id string) (*Team, error) {
	var result Team
	if err := c.do(ctx, http.MethodGet, "/team/"+id, nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) UpdateTeam(ctx context.Context, id, name, description string) (*Team, error) {
	current, err := c.GetTeam(ctx, id)
	if err != nil {
		return nil, err
	}
	current.Name = name
	current.Description = description

	var result Team
	if err := c.do(ctx, http.MethodPut, fmt.Sprintf("/team/%s", id), current, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

func (c *Client) DeleteTeam(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, "/team/"+id, nil, nil)
}
