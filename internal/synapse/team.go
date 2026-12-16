package synapse

import (
	"context"
	"net/http"
)

// Team represents a Synapse Team.
// Team IDs are integers (not "syn"-prefixed), but are formatted as strings
// in Terraform so they can be used directly as ACL principal_id values.
type Team struct {
	ID            string `json:"id,omitempty"`
	Name          string `json:"name"`
	Description   string `json:"description,omitempty"`
	CanPublicJoin bool   `json:"canPublicJoin"`
	Etag          string `json:"etag,omitempty"`
	CreatedOn     string `json:"createdOn,omitempty"`
	ModifiedOn    string `json:"modifiedOn,omitempty"`
	CreatedBy     string `json:"createdBy,omitempty"`
}

// CreateTeam creates a team. The caller becomes its administrator.
func (c *Client) CreateTeam(ctx context.Context, name, description string, canPublicJoin bool) (*Team, error) {
	body := &Team{Name: name, Description: description, CanPublicJoin: canPublicJoin}
	var result Team
	if err := c.do(ctx, http.MethodPost, reqPath("/team"), body, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// GetTeam retrieves a team by its numeric ID.
func (c *Client) GetTeam(ctx context.Context, id string) (*Team, error) {
	var result Team
	if err := c.do(ctx, http.MethodGet, reqPath("/team/{id}", asNumericID("team", id)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpdateTeam updates a team's metadata with PUT /team. The current team is
// read first so fields this provider does not manage (such as its icon) are
// kept.
func (c *Client) UpdateTeam(ctx context.Context, id, name, description string, canPublicJoin bool) (*Team, error) {
	var fields map[string]interface{}
	if err := c.do(ctx, http.MethodGet, reqPath("/team/{id}", asNumericID("team", id)), nil, &fields); err != nil {
		return nil, err
	}
	fields["name"] = name
	SetEntityField(fields, "description", description)
	fields["canPublicJoin"] = canPublicJoin

	var result Team
	if err := c.do(ctx, http.MethodPut, reqPath("/team"), fields, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteTeam deletes a team.
func (c *Client) DeleteTeam(ctx context.Context, id string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/team/{id}", asNumericID("team", id)), nil, nil)
}
