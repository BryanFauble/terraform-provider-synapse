package synapse

import (
	"context"
	"net/http"
)

// EntityRef is a lightweight reference to a child entity.
type EntityRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Type string `json:"type"`
}

type entityChildrenRequest struct {
	ParentID      string   `json:"parentId"`
	IncludeTypes  []string `json:"includeTypes"`
	NextPageToken string   `json:"nextPageToken,omitempty"`
}

type entityChildrenResponse struct {
	Page          []EntityRef `json:"page"`
	NextPageToken string      `json:"nextPageToken"`
}

// GetFolderChildren returns all direct folder children of a given entity,
// handling pagination automatically.
func (c *Client) GetFolderChildren(ctx context.Context, parentID string) ([]EntityRef, error) {
	var all []EntityRef
	var nextPageToken string

	for {
		body := entityChildrenRequest{
			ParentID:      parentID,
			IncludeTypes:  []string{"folder"},
			NextPageToken: nextPageToken,
		}
		var resp entityChildrenResponse
		if err := c.do(ctx, http.MethodPost, reqPath("/entity/children"), body, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Page...)
		if resp.NextPageToken == "" {
			break
		}
		nextPageToken = resp.NextPageToken
	}
	return all, nil
}
