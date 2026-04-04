// synapse-import generates a complete main.tf from an existing Synapse project.
//
// It walks the project's folder hierarchy, collects ACLs and referenced teams,
// then emits Terraform resource definitions with import blocks ready to apply.
//
// Usage:
//
//	SYNAPSE_AUTH_TOKEN=... synapse-import <project-syn-id> > main.tf
//	terraform apply   # imports all resources into state
package main

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "Usage: synapse-import <project-syn-id>")
		fmt.Fprintln(os.Stderr, "       SYNAPSE_AUTH_TOKEN must be set")
		os.Exit(1)
	}
	projectID := os.Args[1]

	authToken := os.Getenv("SYNAPSE_AUTH_TOKEN")
	if authToken == "" {
		fmt.Fprintln(os.Stderr, "error: SYNAPSE_AUTH_TOKEN is not set")
		os.Exit(1)
	}

	ctx := context.Background()
	client := synapse.NewClient(authToken)

	cfg, err := collect(ctx, client, projectID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	generate(cfg)
}

// ── Data collection ───────────────────────────────────────────────────────────

type folderNode struct {
	ref      synapse.EntityRef
	folder   *synapse.Folder
	tfName   string
	parentTF string // TF expression for parent_id, e.g. synapse_project.foo.id
}

type aclNode struct {
	entityID   string
	entityTF   string // TF expression for entity_id
	aclTFName  string // TF resource name for this ACL
	acl        *synapse.ACL
}

type teamNode struct {
	team   *synapse.Team
	tfName string
}

type config struct {
	projectID    string
	project      *synapse.Project
	projectTF    string
	me           *synapse.UserProfile
	folders      []folderNode
	teams        map[string]*teamNode // keyed by team ID string
	acls         []aclNode
}

func collect(ctx context.Context, client *synapse.Client, projectID string) (*config, error) {
	cfg := &config{
		projectID: projectID,
		teams:     make(map[string]*teamNode),
	}

	// Current user
	fmt.Fprintln(os.Stderr, "Fetching user profile...")
	me, err := client.GetMyProfile(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching user profile: %w", err)
	}
	cfg.me = me

	// Project
	fmt.Fprintf(os.Stderr, "Fetching project %s...\n", projectID)
	project, err := client.GetProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("fetching project: %w", err)
	}
	cfg.project = project
	cfg.projectTF = tfName(project.Name)

	// Folder hierarchy (BFS)
	fmt.Fprintln(os.Stderr, "Walking folder hierarchy...")
	// parentTF maps synapse ID -> TF expression for parent_id
	parentTFMap := map[string]string{
		projectID: fmt.Sprintf("synapse_project.%s.id", cfg.projectTF),
	}
	queue := []string{projectID}
	nameRegistry := newNameRegistry()
	nameRegistry.reserve(cfg.projectTF)

	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]

		children, err := client.GetFolderChildren(ctx, parentID)
		if err != nil {
			return nil, fmt.Errorf("listing children of %s: %w", parentID, err)
		}

		for _, child := range children {
			folder, err := client.GetFolder(ctx, child.ID)
			if err != nil {
				return nil, fmt.Errorf("fetching folder %s: %w", child.ID, err)
			}

			name := nameRegistry.unique(tfName(folder.Name))
			node := folderNode{
				ref:      child,
				folder:   folder,
				tfName:   name,
				parentTF: parentTFMap[parentID],
			}
			cfg.folders = append(cfg.folders, node)
			parentTFMap[child.ID] = fmt.Sprintf("synapse_folder.%s.id", name)
			queue = append(queue, child.ID)
		}
	}

	// ACLs — collect for project and any folder with a local ACL
	fmt.Fprintln(os.Stderr, "Fetching ACLs...")
	aclNameRegistry := newNameRegistry()

	addACL := func(entityID, entityTF, baseName string) error {
		hasLocal, err := client.HasLocalACL(ctx, entityID)
		if err != nil {
			return fmt.Errorf("checking ACL for %s: %w", entityID, err)
		}
		if !hasLocal {
			return nil
		}
		acl, err := client.GetACL(ctx, entityID)
		if err != nil {
			return fmt.Errorf("fetching ACL for %s: %w", entityID, err)
		}
		cfg.acls = append(cfg.acls, aclNode{
			entityID:  entityID,
			entityTF:  entityTF,
			aclTFName: aclNameRegistry.unique(baseName),
			acl:       acl,
		})
		return nil
	}

	if err := addACL(projectID, fmt.Sprintf("synapse_project.%s.id", cfg.projectTF), cfg.projectTF); err != nil {
		return nil, err
	}
	for _, f := range cfg.folders {
		if err := addACL(f.folder.ID, fmt.Sprintf("synapse_folder.%s.id", f.tfName), f.tfName); err != nil {
			return nil, err
		}
	}

	// Teams — discover from ACL principals
	fmt.Fprintln(os.Stderr, "Resolving ACL principals...")
	teamNameRegistry := newNameRegistry()
	for _, aclNode := range cfg.acls {
		for _, ra := range aclNode.acl.ResourceAccess {
			principalID := fmt.Sprintf("%d", ra.PrincipalID)
			if principalID == me.OwnerID {
				continue // current user, handled separately
			}
			if _, seen := cfg.teams[principalID]; seen {
				continue
			}
			team, err := client.GetTeam(ctx, principalID)
			if err != nil {
				if synapse.IsNotFound(err) {
					continue // it's a user, not a team
				}
				return nil, fmt.Errorf("fetching team %s: %w", principalID, err)
			}
			cfg.teams[principalID] = &teamNode{
				team:   team,
				tfName: teamNameRegistry.unique(tfName(team.Name)),
			}
		}
	}

	return cfg, nil
}

// ── Code generation ───────────────────────────────────────────────────────────

func generate(cfg *config) {
	w := os.Stdout
	now := time.Now().Format("2006-01-02")

	fmt.Fprintf(w, "# Generated by synapse-import on %s\n", now)
	fmt.Fprintf(w, "# Project: %s (%s)\n", cfg.projectID, cfg.project.Name)
	fmt.Fprintf(w, "#\n")
	fmt.Fprintf(w, "# Apply with: terraform apply\n\n")

	fmt.Fprintf(w, `terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

provider "synapse" {}

# Current authenticated user — used in ACL resource_access blocks.
data "synapse_user_profile" "me" {}

`)

	// Teams
	if len(cfg.teams) > 0 {
		section(w, "Teams")
		// Sort for deterministic output
		teamIDs := make([]string, 0, len(cfg.teams))
		for id := range cfg.teams {
			teamIDs = append(teamIDs, id)
		}
		sort.Strings(teamIDs)

		for _, id := range teamIDs {
			t := cfg.teams[id]
			importBlock(w, fmt.Sprintf("synapse_team.%s", t.tfName), id)
			fmt.Fprintf(w, "resource \"synapse_team\" %q {\n", t.tfName)
			fmt.Fprintf(w, "  name        = %q\n", t.team.Name)
			if t.team.Description != "" {
				fmt.Fprintf(w, "  description = %q\n", t.team.Description)
			}
			fmt.Fprintf(w, "}\n\n")
		}
	}

	// Project
	section(w, "Project")
	importBlock(w, fmt.Sprintf("synapse_project.%s", cfg.projectTF), cfg.projectID)
	fmt.Fprintf(w, "resource \"synapse_project\" %q {\n", cfg.projectTF)
	fmt.Fprintf(w, "  name        = %q\n", cfg.project.Name)
	if cfg.project.Description != "" {
		fmt.Fprintf(w, "  description = %q\n", cfg.project.Description)
	}
	fmt.Fprintf(w, "}\n\n")

	// Folders
	if len(cfg.folders) > 0 {
		section(w, "Folders")
		for _, f := range cfg.folders {
			importBlock(w, fmt.Sprintf("synapse_folder.%s", f.tfName), f.folder.ID)
			fmt.Fprintf(w, "resource \"synapse_folder\" %q {\n", f.tfName)
			fmt.Fprintf(w, "  name      = %q\n", f.folder.Name)
			fmt.Fprintf(w, "  parent_id = %s\n", f.parentTF)
			fmt.Fprintf(w, "}\n\n")
		}
	}

	// ACLs
	if len(cfg.acls) > 0 {
		section(w, "ACLs")
		for _, a := range cfg.acls {
			importBlock(w, fmt.Sprintf("synapse_acl.%s", a.aclTFName), a.entityID)
			fmt.Fprintf(w, "resource \"synapse_acl\" %q {\n", a.aclTFName)
			fmt.Fprintf(w, "  entity_id = %s\n\n", a.entityTF)
			for _, ra := range a.acl.ResourceAccess {
				writeResourceAccess(w, cfg, ra)
			}
			fmt.Fprintf(w, "}\n\n")
		}
	}
}

func writeResourceAccess(w *os.File, cfg *config, ra synapse.ResourceAccess) {
	principalID := fmt.Sprintf("%d", ra.PrincipalID)
	sorts := sortedStrings(ra.AccessType)

	fmt.Fprintf(w, "  resource_access {\n")

	if principalID == cfg.me.OwnerID {
		fmt.Fprintf(w, "    principal_id = data.synapse_user_profile.me.id\n")
	} else if t, ok := cfg.teams[principalID]; ok {
		fmt.Fprintf(w, "    principal_id = synapse_team.%s.id\n", t.tfName)
	} else {
		fmt.Fprintf(w, "    principal_id = %q # user %s\n", principalID, principalID)
	}

	fmt.Fprintf(w, "    access_type  = [%s]\n", formatAccessTypes(sorts))
	fmt.Fprintf(w, "  }\n\n")
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func importBlock(w *os.File, to, id string) {
	fmt.Fprintf(w, "import {\n  to = %s\n  id = %q\n}\n\n", to, id)
}

func section(w *os.File, title string) {
	line := strings.Repeat("─", 77-len(title)-1)
	fmt.Fprintf(w, "# ── %s %s\n\n", title, line)
}

func formatAccessTypes(types []string) string {
	quoted := make([]string, len(types))
	for i, t := range types {
		quoted[i] = fmt.Sprintf("%q", t)
	}
	return strings.Join(quoted, ", ")
}

func sortedStrings(s []string) []string {
	out := make([]string, len(s))
	copy(out, s)
	sort.Strings(out)
	return out
}

var nonAlphanumRE = regexp.MustCompile(`[^a-z0-9]+`)

// tfName converts an arbitrary string into a valid Terraform resource name.
func tfName(s string) string {
	s = strings.ToLower(s)
	s = nonAlphanumRE.ReplaceAllString(s, "_")
	s = strings.Trim(s, "_")
	if s == "" {
		s = "resource"
	}
	// TF names can't start with a digit
	if s[0] >= '0' && s[0] <= '9' {
		s = "r_" + s
	}
	return s
}

// nameRegistry tracks used TF names and generates unique ones.
type nameRegistry struct {
	used map[string]int
}

func newNameRegistry() *nameRegistry {
	return &nameRegistry{used: make(map[string]int)}
}

func (r *nameRegistry) reserve(name string) {
	r.used[name]++
}

func (r *nameRegistry) unique(base string) string {
	if r.used[base] == 0 {
		r.used[base]++
		return base
	}
	for i := 2; ; i++ {
		candidate := fmt.Sprintf("%s_%d", base, i)
		if r.used[candidate] == 0 {
			r.used[candidate]++
			return candidate
		}
	}
}
