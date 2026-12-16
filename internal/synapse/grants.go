package synapse

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Well-known Synapse principals that can be granted access by name.
var WellKnownPrincipals = map[string]int64{
	"AUTHENTICATED_USERS": 273948,
	"PUBLIC":              273949,
}

// ParsePrincipalID turns a numeric principal ID or the name of a well-known
// principal (PUBLIC, AUTHENTICATED_USERS) into a numeric principal ID.
func ParsePrincipalID(s string) (int64, error) {
	if id, ok := WellKnownPrincipals[strings.ToUpper(strings.TrimSpace(s))]; ok {
		return id, nil
	}
	id, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("principal %q is not a numeric principal ID, PUBLIC or AUTHENTICATED_USERS", s)
	}
	return id, nil
}

// Grant is the set of permissions one principal gets.
type Grant struct {
	PrincipalID int64
	AccessType  []string
}

// NormalizeGrants returns grants sorted by principal with upper-cased, sorted
// and de-duplicated access types. A principal listed twice keeps the last
// entry.
func NormalizeGrants(grants []Grant) []Grant {
	byPrincipal := map[int64][]string{}
	for _, g := range grants {
		seen := map[string]bool{}
		var access []string
		for _, a := range g.AccessType {
			a = strings.ToUpper(a)
			if !seen[a] {
				seen[a] = true
				access = append(access, a)
			}
		}
		sort.Strings(access)
		byPrincipal[g.PrincipalID] = access
	}
	out := make([]Grant, 0, len(byPrincipal))
	for p, a := range byPrincipal {
		out = append(out, Grant{PrincipalID: p, AccessType: a})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PrincipalID < out[j].PrincipalID })
	return out
}

// ApplyGrants sets grants on the ACL entries and drops the principals in
// remove. Entries for any other principal are kept as they are, so the
// creator's administrator access is never lost.
func ApplyGrants(entries []ResourceAccess, grants []Grant, remove map[int64]bool) []ResourceAccess {
	normalized := NormalizeGrants(grants)
	managed := map[int64]bool{}
	for _, g := range normalized {
		managed[g.PrincipalID] = true
	}
	out := make([]ResourceAccess, 0, len(entries)+len(managed))
	for _, e := range entries {
		if managed[e.PrincipalID] || remove[e.PrincipalID] {
			continue
		}
		out = append(out, e)
	}
	for _, g := range normalized {
		if len(g.AccessType) > 0 {
			out = append(out, ResourceAccess(g))
		}
	}
	return out
}

// GrantsFor returns the ACL entries of the given principals as grants. With
// no principals, every entry is returned.
func GrantsFor(entries []ResourceAccess, principals map[int64]bool) []Grant {
	var out []Grant
	for _, e := range entries {
		if len(principals) == 0 || principals[e.PrincipalID] {
			out = append(out, Grant(e))
		}
	}
	return NormalizeGrants(out)
}

// GetBenefactor returns the ID of the entity whose ACL governs the entity:
// itself if it has a local ACL.
func (c *Client) GetBenefactor(ctx context.Context, entityID string) (string, error) {
	var h EntityHeader
	if err := c.do(ctx, http.MethodGet, reqPath("/entity/{id}/benefactor", asEntityID(entityID)), nil, &h); err != nil {
		return "", err
	}
	return h.ID, nil
}

// GetLocalACL returns the entity's own ACL, or nil if it inherits its
// permissions from a benefactor.
func (c *Client) GetLocalACL(ctx context.Context, entityID string) (*ACL, error) {
	benefactor, err := c.GetBenefactor(ctx, entityID)
	if err != nil {
		return nil, err
	}
	if benefactor != entityID {
		return nil, nil
	}
	return c.GetACL(ctx, entityID)
}

// SetEntityGrants writes grants for specific principals to an entity's local
// ACL and removes the principals in remove, leaving every other entry alone.
//
// If the entity inherits its permissions, the inherited ACL is copied down
// first so nobody loses access, and createdLocalACL is true.
func (c *Client) SetEntityGrants(ctx context.Context, entityID string, grants []Grant, remove map[int64]bool) (createdLocalACL bool, err error) {
	defer c.lock("entity-acl:" + entityID)()

	benefactor, err := c.GetBenefactor(ctx, entityID)
	if err != nil {
		return false, err
	}
	if benefactor != entityID {
		inherited, err := c.GetACL(ctx, benefactor)
		if err != nil {
			return false, fmt.Errorf("reading inherited ACL of %s from %s: %w", entityID, benefactor, err)
		}
		acl := &ACL{ID: entityID, ResourceAccess: ApplyGrants(inherited.ResourceAccess, grants, remove)}
		if err := c.do(ctx, http.MethodPost, reqPath("/entity/{id}/acl", asEntityID(entityID)), acl, nil); err != nil {
			return false, err
		}
		return true, nil
	}

	acl, err := c.GetACL(ctx, entityID)
	if err != nil {
		return false, err
	}
	acl.ResourceAccess = ApplyGrants(acl.ResourceAccess, grants, remove)
	if err := c.do(ctx, http.MethodPut, reqPath("/entity/{id}/acl", asEntityID(entityID)), acl, nil); err != nil {
		return false, err
	}
	return false, nil
}

// RemoveEntityGrants removes the principals' entries from the entity's local
// ACL. Nothing happens if the entity has no local ACL.
//
// With restoreInheritance (the caller created the local ACL by copying the
// inherited one down), the local ACL is deleted instead, so the entity
// inherits again, but only if every entry other than the principals' still
// grants exactly what the entity would inherit: the ACL of its parent's
// benefactor. Otherwise deleting it could widen access, for example when
// someone removed AUTHENTICATED_USERS from the copy by hand, so only the
// principals are removed and the local ACL is kept; notRestored then says why.
func (c *Client) RemoveEntityGrants(ctx context.Context, entityID string, principals map[int64]bool, restoreInheritance bool) (notRestored string, err error) {
	defer c.lock("entity-acl:" + entityID)()

	acl, err := c.GetLocalACL(ctx, entityID)
	if err != nil || acl == nil {
		return "", err
	}
	if restoreInheritance {
		benefactor, inherited, readErr := c.inheritedACL(ctx, entityID)
		if readErr != nil {
			notRestored = fmt.Sprintf("the ACL that %s would inherit could not be read to check it: %v", entityID, readErr)
		} else if diffs := accessDifferences(acl.ResourceAccess, inherited.ResourceAccess, principals); len(diffs) > 0 {
			notRestored = fmt.Sprintf("the entries of %[1]s for principals other than the managed ones differ "+
				"from the ACL of %[2]s, which %[1]s would inherit: %[3]s", entityID, benefactor, strings.Join(diffs, "; "))
		} else {
			return "", c.DeleteACL(ctx, entityID)
		}
	}
	acl.ResourceAccess = ApplyGrants(acl.ResourceAccess, nil, principals)
	if err := c.do(ctx, http.MethodPut, reqPath("/entity/{id}/acl", asEntityID(entityID)), acl, nil); err != nil {
		return "", err
	}
	return notRestored, nil
}

// inheritedACL returns the ACL the entity would have without its local ACL,
// which is that of its parent's benefactor, and the benefactor's ID.
func (c *Client) inheritedACL(ctx context.Context, entityID string) (string, *ACL, error) {
	entity, err := c.GetEntity(ctx, entityID)
	if err != nil {
		return "", nil, err
	}
	if entity.ParentID == "" {
		return "", nil, fmt.Errorf("%s has no parent", entityID)
	}
	benefactor, err := c.GetBenefactor(ctx, entity.ParentID)
	if err != nil {
		return "", nil, err
	}
	acl, err := c.GetACL(ctx, benefactor)
	if err != nil {
		return "", nil, err
	}
	return benefactor, acl, nil
}

// accessSets returns ACL entries as each principal's set of access types.
// Entries for one principal are merged, and principals left with no access
// type are left out.
func accessSets(entries []ResourceAccess) map[int64]map[string]bool {
	out := map[int64]map[string]bool{}
	for _, e := range entries {
		for _, a := range e.AccessType {
			if out[e.PrincipalID] == nil {
				out[e.PrincipalID] = map[string]bool{}
			}
			out[e.PrincipalID][strings.ToUpper(a)] = true
		}
	}
	return out
}

// accessDifferences compares two ACLs as sets of principal -> access types,
// skipping the principals in ignore. It returns one description per
// principal whose access differs, sorted by principal; none means both ACLs
// grant the same access.
func accessDifferences(local, inherited []ResourceAccess, ignore map[int64]bool) []string {
	l, i := accessSets(local), accessSets(inherited)
	principals := map[int64]bool{}
	for p := range l {
		principals[p] = true
	}
	for p := range i {
		principals[p] = true
	}
	ids := make([]int64, 0, len(principals))
	for p := range principals {
		if !ignore[p] && !sameSet(l[p], i[p]) {
			ids = append(ids, p)
		}
	}
	sort.Slice(ids, func(a, b int) bool { return ids[a] < ids[b] })

	out := make([]string, 0, len(ids))
	for _, p := range ids {
		out = append(out, fmt.Sprintf("%s has %s locally but %s when inherited",
			principalName(p), describeAccess(l[p]), describeAccess(i[p])))
	}
	return out
}

func sameSet(a, b map[string]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for k := range a {
		if !b[k] {
			return false
		}
	}
	return true
}

func describeAccess(access map[string]bool) string {
	if len(access) == 0 {
		return "no access"
	}
	out := make([]string, 0, len(access))
	for a := range access {
		out = append(out, a)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

// principalName names a principal in messages, spelling out the well-known
// ones.
func principalName(id int64) string {
	for name, wellKnown := range WellKnownPrincipals {
		if id == wellKnown {
			return fmt.Sprintf("%s (%d)", name, id)
		}
	}
	return fmt.Sprintf("principal %d", id)
}
