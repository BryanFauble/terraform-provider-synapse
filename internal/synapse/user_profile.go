package synapse

import (
	"context"
	"net/http"
)

// UserProfile holds the authenticated user's Synapse profile.
type UserProfile struct {
	// OwnerID is the principal ID (numeric, as a string) used in ACL entries.
	OwnerID  string `json:"ownerId"`
	UserName string `json:"userName"`
}

// GetMyProfile returns the profile for the currently authenticated user.
func (c *Client) GetMyProfile(ctx context.Context) (*UserProfile, error) {
	var result UserProfile
	if err := c.do(ctx, http.MethodGet, reqPath("/userProfile"), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}
