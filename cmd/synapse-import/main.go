// synapse-import generates a complete main.tf from an existing Synapse project.
//
// It walks the project's folder hierarchy, collects ACLs and referenced teams,
// then emits Terraform resource definitions with import blocks ready to apply.
// Every imported resource gets lifecycle { prevent_destroy = true }: these are
// existing objects that other people use, and destroying them is hard to undo.
//
// Usage:
//
//	SYNAPSE_AUTH_TOKEN=... synapse-import <project-syn-id> > main.tf
//	terraform plan    # check that it only imports
//	terraform apply   # imports all resources into state
package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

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

	data, err := collect(ctx, client, projectID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	if err := render(os.Stdout, data, time.Now()); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// ── Data collection ───────────────────────────────────────────────────────────

// importData is everything synapse-import reads from Synapse. collect fills it
// in; render turns it into Terraform configuration without any network calls.
type importData struct {
	projectID string // as given on the command line
	project   *synapse.Project
	me        *synapse.UserProfile
	folders   []fetchedFolder          // breadth-first, so each folder comes after its parent
	acls      []fetchedACL             // local ACLs only: the project's, then folders' in the order above
	teams     map[string]*synapse.Team // teams among the ACL principals, keyed by principal ID
}

type fetchedFolder struct {
	parentID string // Synapse ID of the parent project or folder
	folder   *synapse.Folder
}

type fetchedACL struct {
	entityID string
	acl      *synapse.ACL
}

func collect(ctx context.Context, client *synapse.Client, projectID string) (*importData, error) {
	data := &importData{
		projectID: projectID,
		teams:     make(map[string]*synapse.Team),
	}

	// Current user
	fmt.Fprintln(os.Stderr, "Fetching user profile...")
	me, err := client.GetMyProfile(ctx)
	if err != nil {
		return nil, fmt.Errorf("fetching user profile: %w", err)
	}
	data.me = me

	// Project
	fmt.Fprintf(os.Stderr, "Fetching project %s...\n", projectID)
	project, err := client.GetProject(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("fetching project: %w", err)
	}
	data.project = project

	// Folder hierarchy (BFS)
	fmt.Fprintln(os.Stderr, "Walking folder hierarchy...")
	queue := []string{projectID}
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
			data.folders = append(data.folders, fetchedFolder{parentID: parentID, folder: folder})
			queue = append(queue, folder.ID)
		}
	}

	// ACLs — collect for project and any folder with a local ACL
	fmt.Fprintln(os.Stderr, "Fetching ACLs...")
	entityIDs := []string{projectID}
	for _, f := range data.folders {
		entityIDs = append(entityIDs, f.folder.ID)
	}
	for _, entityID := range entityIDs {
		hasLocal, err := client.HasLocalACL(ctx, entityID)
		if err != nil {
			return nil, fmt.Errorf("checking ACL for %s: %w", entityID, err)
		}
		if !hasLocal {
			continue
		}
		acl, err := client.GetACL(ctx, entityID)
		if err != nil {
			return nil, fmt.Errorf("fetching ACL for %s: %w", entityID, err)
		}
		data.acls = append(data.acls, fetchedACL{entityID: entityID, acl: acl})
	}

	// Teams — discover from ACL principals
	fmt.Fprintln(os.Stderr, "Resolving ACL principals...")
	for _, a := range data.acls {
		for _, ra := range a.acl.ResourceAccess {
			principalID := strconv.FormatInt(ra.PrincipalID, 10)
			if principalID == me.OwnerID {
				continue // current user, handled separately
			}
			if _, seen := data.teams[principalID]; seen {
				continue
			}
			team, err := client.GetTeam(ctx, principalID)
			if err != nil {
				if synapse.IsNotFound(err) {
					continue // it's a user, not a team
				}
				return nil, fmt.Errorf("fetching team %s: %w", principalID, err)
			}
			data.teams[principalID] = team
		}
	}

	return data, nil
}

// ── Code generation ───────────────────────────────────────────────────────────

// header follows the generated-by lines at the top of the output.
const header = `#
# Run terraform plan and check that it only imports, then terraform apply.
#
# Every resource below is an existing Synapse object that other people may rely
# on, so each one has lifecycle { prevent_destroy = true }. Terraform then
# refuses any plan that would destroy or replace it, including terraform destroy.
# Destroying these objects is hard or impossible to undo:
#   - synapse_acl: a project's ACL is reset so that only you have access, and a
#     folder goes back to inheriting its parent's ACL. The grants are lost.
#   - synapse_team: the team is deleted permanently.
#   - synapse_project, synapse_folder: the project or folder, with everything
#     in it, moves to the Synapse trash can.
#
# To destroy one deliberately, delete its lifecycle block, check what
# terraform plan says it will destroy, then apply.
#
# prevent_destroy does not apply once a resource block is deleted: Terraform
# then plans to destroy the object. To stop managing an object but keep it in
# Synapse, replace its resource block with a removed block that sets
# lifecycle { destroy = false } (Terraform 1.7 or later), or run
# terraform state rm.

terraform {
  required_providers {
    synapse = {
      source = "Sage-Bionetworks/synapse"
    }
  }
}

provider "synapse" {}

# Current authenticated user — used in ACL resource_access blocks.
data "synapse_user_profile" "me" {}

`

// render writes the Terraform configuration for data to w. It makes no network
// calls.
//
// Names, descriptions and IDs come from Synapse, and anyone who can edit them
// can put HCL template sequences in them. So each one is written as a string
// literal built by hclwrite, never with fmt's %q: hclwrite escapes ${ and %{ as
// $${ and %%{, and uses only escapes that HCL understands. Resource names come
// from tfName, so they are always plain identifiers.
func render(w io.Writer, data *importData, generated time.Time) error {
	var out bytes.Buffer
	fmt.Fprintf(&out, "# Generated by synapse-import on %s\n", generated.Format("2006-01-02"))
	fmt.Fprintf(&out, "# Project: %s (%s)\n", commentSafe(data.projectID), commentSafe(data.project.Name))
	out.WriteString(header)

	f := hclwrite.NewEmptyFile()
	body := f.Body()

	// Teams. Sort for deterministic output.
	teamNames := make(map[string]string, len(data.teams)) // principal ID -> resource name
	if len(data.teams) > 0 {
		section(body, "Teams")
		teamIDs := make([]string, 0, len(data.teams))
		for id := range data.teams {
			teamIDs = append(teamIDs, id)
		}
		sort.Strings(teamIDs)

		registry := newNameRegistry()
		for _, id := range teamIDs {
			t := data.teams[id]
			name := registry.unique(tfName(t.Name))
			teamNames[id] = name
			importedResource(body, "synapse_team", name, id, func(b *hclwrite.Body) {
				b.SetAttributeValue("name", cty.StringVal(t.Name))
				if t.Description != "" {
					b.SetAttributeValue("description", cty.StringVal(t.Description))
				}
				// can_public_join defaults to false: leaving it out would make
				// a public team private on the first apply.
				if t.CanPublicJoin {
					b.SetAttributeValue("can_public_join", cty.True)
				}
			})
		}
	}

	// Project
	section(body, "Project")
	projectName := tfName(data.project.Name)
	importedResource(body, "synapse_project", projectName, data.projectID, func(b *hclwrite.Body) {
		b.SetAttributeValue("name", cty.StringVal(data.project.Name))
		if data.project.Description != "" {
			b.SetAttributeValue("description", cty.StringVal(data.project.Description))
		}
	})

	// entities maps the Synapse ID of the project and each folder to its
	// resource address.
	entities := map[string]address{data.projectID: {"synapse_project", projectName}}

	// Folders
	folderNames := newNameRegistry()
	folderNames.reserve(projectName)
	if len(data.folders) > 0 {
		section(body, "Folders")
		for _, f := range data.folders {
			parent, ok := entities[f.parentID]
			if !ok {
				return fmt.Errorf("folder %s: parent %s is not the project or an earlier folder", f.folder.ID, f.parentID)
			}
			name := folderNames.unique(tfName(f.folder.Name))
			importedResource(body, "synapse_folder", name, f.folder.ID, func(b *hclwrite.Body) {
				b.SetAttributeValue("name", cty.StringVal(f.folder.Name))
				// Leaving the description out would clear it on the first apply.
				if f.folder.Description != "" {
					b.SetAttributeValue("description", cty.StringVal(f.folder.Description))
				}
				b.SetAttributeTraversal("parent_id", parent.attr("id"))
			})
			entities[f.folder.ID] = address{"synapse_folder", name}
		}
	}

	// ACLs
	if len(data.acls) > 0 {
		section(body, "ACLs")
		registry := newNameRegistry()
		for _, a := range data.acls {
			entity, ok := entities[a.entityID]
			if !ok {
				return fmt.Errorf("ACL for %s: not the project or one of its folders", a.entityID)
			}
			importedResource(body, "synapse_acl", registry.unique(entity.name), a.entityID, func(b *hclwrite.Body) {
				b.SetAttributeTraversal("entity_id", entity.attr("id"))
				for _, ra := range a.acl.ResourceAccess {
					b.AppendNewline()
					writeResourceAccess(b.AppendNewBlock("resource_access", nil).Body(), data.me, teamNames, ra)
				}
			})
		}
	}

	out.Write(f.Bytes())
	_, err := w.Write(hclwrite.Format(out.Bytes()))
	return err
}

func writeResourceAccess(b *hclwrite.Body, me *synapse.UserProfile, teamNames map[string]string, ra synapse.ResourceAccess) {
	principalID := strconv.FormatInt(ra.PrincipalID, 10)

	if principalID == me.OwnerID {
		b.SetAttributeTraversal("principal_id", traversal("data", "synapse_user_profile", "me", "id"))
	} else if name, ok := teamNames[principalID]; ok {
		b.SetAttributeTraversal("principal_id", address{"synapse_team", name}.attr("id"))
	} else {
		// A user: the ID as a string literal, with a trailing comment. The
		// comment holds only digits.
		b.SetAttributeRaw("principal_id", append(
			hclwrite.TokensForValue(cty.StringVal(principalID)),
			&hclwrite.Token{Type: hclsyntax.TokenComment, Bytes: []byte("# user " + principalID)},
		))
	}

	accessTypes := sortedStrings(ra.AccessType)
	values := make([]cty.Value, len(accessTypes))
	for i, t := range accessTypes {
		values[i] = cty.StringVal(t)
	}
	if len(values) == 0 {
		b.SetAttributeValue("access_type", cty.ListValEmpty(cty.String))
	} else {
		b.SetAttributeValue("access_type", cty.ListVal(values))
	}
}

// ── Helpers ───────────────────────────────────────────────────────────────────

// address is a resource address such as synapse_folder.raw_data.
type address struct {
	resourceType string
	name         string
}

// attr returns a reference to one of the resource's attributes, such as
// synapse_folder.raw_data.id.
func (a address) attr(name string) hcl.Traversal {
	return traversal(a.resourceType, a.name, name)
}

// traversal builds a reference such as synapse_team.admins.id. hclwrite writes
// traversal steps unquoted, so each must be an identifier; tfName guarantees
// this for resource names, and this panics if that ever stops being true.
func traversal(root string, attrs ...string) hcl.Traversal {
	t := hcl.Traversal{hcl.TraverseRoot{Name: root}}
	for _, a := range attrs {
		t = append(t, hcl.TraverseAttr{Name: a})
	}
	for _, step := range append([]string{root}, attrs...) {
		if !hclsyntax.ValidIdentifier(step) {
			panic(fmt.Sprintf("synapse-import: %q is not an HCL identifier", step))
		}
	}
	return t
}

// importedResource appends an import block and a resource block for an
// existing Synapse object. fill sets the resource's arguments. The resource
// gets lifecycle { prevent_destroy = true }; the header explains why.
func importedResource(body *hclwrite.Body, resourceType, name, id string, fill func(*hclwrite.Body)) {
	addr := address{resourceType, name}

	imp := body.AppendNewBlock("import", nil).Body()
	imp.SetAttributeTraversal("to", traversal(addr.resourceType, addr.name))
	imp.SetAttributeValue("id", cty.StringVal(id))
	body.AppendNewline()

	res := body.AppendNewBlock("resource", []string{resourceType, name}).Body()
	fill(res)
	res.AppendNewline()
	comment(res, "Existing Synapse object: see the note on prevent_destroy at the top of this file.")
	res.AppendNewBlock("lifecycle", nil).Body().SetAttributeValue("prevent_destroy", cty.True)
	body.AppendNewline()
}

func section(body *hclwrite.Body, title string) {
	line := strings.Repeat("─", 77-len(title)-1)
	comment(body, fmt.Sprintf("── %s %s", title, line))
	body.AppendNewline()
}

// comment appends a "# text" line to body. text is written as is, so it must
// not contain a newline or anything from Synapse that hasn't been through
// commentSafe.
func comment(body *hclwrite.Body, text string) {
	body.AppendUnstructuredTokens(hclwrite.Tokens{
		{Type: hclsyntax.TokenComment, Bytes: []byte("# " + text + "\n")},
	})
}

// commentSafe escapes s for a "#" comment the way an HCL string literal would,
// so a newline (or any other control or invisible character) in a name from
// Synapse can't end the comment and start a line of configuration.
func commentSafe(s string) string {
	quoted := hclwrite.TokensForValue(cty.StringVal(s)).Bytes()
	return string(quoted[1 : len(quoted)-1]) // drop the quotes
}

func sortedStrings(s []string) []string {
	out := make([]string, len(s))
	copy(out, s)
	sort.Strings(out)
	return out
}

var nonAlphanumRE = regexp.MustCompile(`[^a-z0-9]+`)

// tfName converts an arbitrary string into a valid Terraform resource name. The
// result has only ASCII lowercase letters, digits and underscores, and starts
// with a letter.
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
