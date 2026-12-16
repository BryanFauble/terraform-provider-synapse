package synapse

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// ACL represents a Synapse entity Access Control List.
type ACL struct {
	ID             string           `json:"id"`
	Etag           string           `json:"etag,omitempty"`
	ResourceAccess []ResourceAccess `json:"resourceAccess"`
}

// ResourceAccess is one principal's permissions entry in an ACL.
type ResourceAccess struct {
	// PrincipalID is the Synapse principal (user or team) numeric ID.
	PrincipalID int64    `json:"principalId"`
	AccessType  []string `json:"accessType"`
}

// EntityHeader is the minimal response from the benefactor endpoint.
type EntityHeader struct {
	ID string `json:"id"`
}

// HasLocalACL returns true if the entity owns its own ACL rather than inheriting
// from a parent (its benefactor). Projects always have local ACLs. Folders inherit
// by default until a local ACL is explicitly created.
func (c *Client) HasLocalACL(ctx context.Context, entityID string) (bool, error) {
	var h EntityHeader
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}/benefactor", asEntityID(entityID)), nil, &h); err != nil {
		return false, err
	}
	return h.ID == entityID, nil
}

// GetACL retrieves the ACL for an entity.
func (c *Client) GetACL(ctx context.Context, entityID string) (*ACL, error) {
	var result ACL
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}/acl", asEntityID(entityID)), nil, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// UpsertACL creates or updates the ACL for an entity.
// If the entity already has a local ACL (e.g. a project), it is updated via PUT.
// If the entity inherits its ACL (e.g. a folder), a local ACL is created via POST,
// breaking inheritance.
func (c *Client) UpsertACL(ctx context.Context, entityID string, acl *ACL) (*ACL, error) {
	defer c.lock("entity-acl:" + entityID)()
	acl.ID = entityID

	hasLocal, err := c.HasLocalACL(ctx, entityID)
	if err != nil {
		return nil, err
	}

	if hasLocal {
		// GET the current ACL to retrieve the etag required by Synapse for PUT.
		current, err := c.GetACL(ctx, entityID)
		if err != nil {
			return nil, err
		}
		acl.Etag = current.Etag
		var result ACL
		if err := c.do(ctx, http.MethodPut, reqPath("/entity/{id}/acl", asEntityID(entityID)), acl, &result); err != nil {
			return nil, err
		}
		return &result, nil
	}

	var result ACL
	if err := c.do(ctx, http.MethodPost, reqPath("/entity/{id}/acl", asEntityID(entityID)), acl, &result); err != nil {
		return nil, err
	}
	return &result, nil
}

// DeleteACL removes the local ACL from an entity, restoring inheritance from its parent.
// For entities that must always have their own ACL (e.g. projects), the Synapse API
// will return a 403.
func (c *Client) DeleteACL(ctx context.Context, entityID string) error {
	return c.do(ctx, http.MethodDelete, reqPath("/entity/{id}/acl", asEntityID(entityID)), nil, nil)
}

// RemoveACL undoes an entity's ACL when the authoritative synapse_acl
// resource is destroyed. A project must always have its own ACL, so it is
// reset to the caller as its only administrator. Any other entity's local ACL
// is deleted, so the entity inherits its parent's ACL again.
//
// Whether the entity is a project is decided from its concrete type, never
// from how Synapse answers the delete: a folder whose ACL Synapse refuses to
// delete (for example with a 403 because the caller lacks permission) returns
// that error and its ACL is left unchanged, rather than being reset.
func (c *Client) RemoveACL(ctx context.Context, entityID string) error {
	entity, err := c.GetEntity(ctx, entityID)
	if err != nil {
		return err
	}
	if entity.ConcreteType == ProjectConcreteType {
		if err := c.ResetACLToCurrentUser(ctx, entityID); err != nil {
			return fmt.Errorf("resetting the ACL of project %s to only the caller: %w", entityID, err)
		}
		return nil
	}
	if err := c.DeleteACL(ctx, entityID); err != nil {
		return fmt.Errorf("deleting the local ACL of %s (%s), which was left unchanged: %w",
			entityID, shortConcreteType(entity.ConcreteType), err)
	}
	return nil
}

// shortConcreteType turns "org.sagebionetworks.repo.model.Folder" into "Folder".
func shortConcreteType(concreteType string) string {
	if i := strings.LastIndex(concreteType, "."); i >= 0 {
		return concreteType[i+1:]
	}
	return concreteType
}

// ResetACLToCurrentUser replaces the entity's ACL with a single entry granting
// full admin to the currently authenticated user. RemoveACL uses it when the
// ACL of a project is destroyed: projects can't lose their ACL, so it is reset
// to a safe minimal state instead, removing any team or other principal
// references. Callers must check that the entity is a project first.
func (c *Client) ResetACLToCurrentUser(ctx context.Context, entityID string) error {
	if err := ValidateEntityID(entityID); err != nil {
		return err
	}
	profile, err := c.GetMyProfile(ctx)
	if err != nil {
		return err
	}

	// OwnerID is the string representation of the principal's numeric ID.
	principalID, err := strconv.ParseInt(profile.OwnerID, 10, 64)
	if err != nil {
		return fmt.Errorf("parsing owner ID %q: %w", profile.OwnerID, err)
	}

	acl := &ACL{
		ResourceAccess: []ResourceAccess{
			{
				PrincipalID: principalID,
				AccessType:  []string{"READ", "DOWNLOAD", "CREATE", "UPDATE", "DELETE", "CHANGE_PERMISSIONS", "CHANGE_SETTINGS", "MODERATE"},
			},
		},
	}
	_, err = c.UpsertACL(ctx, entityID, acl)
	return err
}
