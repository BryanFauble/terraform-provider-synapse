package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/Sage-Bionetworks/terraform-provider-synapse/internal/synapse"
)

// hostileStrings are names and descriptions that anyone with edit access to a
// project, folder or team could set in Synapse.
var hostileStrings = []string{
	`${file(pathexpand("~/.synapseConfig"))}`,
	`description: ${file("~/.synapseConfig")} end`,
	// Needs no quotes, so it got through %q: a folder named ~/.synapseConfig
	// supplies the path.
	`${file(pathexpand(synapse_folder.synapseconfig.name))}`,
	`${data.synapse_user_profile.me.id}`,
	`%{ for x in ["a", "b"] }${x}%{ endfor }`,
	`%{if true}yes%{endif}`,
	`%{~ if true ~}trim%{~ endif ~}`,
	`$${already escaped} and %%{this too}`,
	`$$${x} and %%%{x}`,
	`${`,
	`%{`,
	`$`,
	`%`,
	`ends with $`,
	`ends with %`,
	`${}`,
	`$ {not a template}`,
	`"double" and 'single' quotes`,
	`" }` + "\n" + `resource "null_resource" "injected" {` + "\n" + `  x = "`,
	`back\slash, \n and \${x} written out, \\ and \"`,
	`trailing backslash \`,
	"line one\nline two\r\nline three\rline four",
	"\ttab and trailing newline\n",
	"nul \x00 bell \a backspace \b escape \x1b delete \x7f",
	"c1 controls \u0080 \u0085 \u009f",
	"line separator \u2028 paragraph separator \u2029",
	"bidi override \u202eevil\u202c isolate \u2066x\u2069 zero width \u200b\u200d",
	"byte order mark \ufeff and replacement \ufffd",
	"non-breaking\u00a0space and ideographic\u3000space",
	"emoji 🧬🧪 and astral \U0001F600",
	"private use \ue000 \U000F0000",
	"日本語のプロジェクト",
	"Größe café naïve",
	"<<EOF\nnot a heredoc\nEOF",
	"# not a comment",
	"// nor /* this */",
	"} ] ) , = .",
}

var generated = time.Date(2026, 1, 2, 15, 4, 5, 0, time.UTC)

func renderBytes(t *testing.T, data *importData) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := render(&buf, data, generated); err != nil {
		t.Fatalf("render: %v", err)
	}
	return buf.Bytes()
}

// parseOutput parses the rendered configuration and checks that it has only
// the top-level blocks synapse-import writes, so that nothing was injected.
func parseOutput(t *testing.T, out []byte) *hclsyntax.Body {
	t.Helper()
	file, diags := hclsyntax.ParseConfig(out, "main.tf", hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatalf("output does not parse: %s\n%s", diags.Error(), out)
	}
	body, ok := file.Body.(*hclsyntax.Body)
	if !ok {
		t.Fatalf("file body is %T, want *hclsyntax.Body", file.Body)
	}
	if len(body.Attributes) != 0 {
		t.Errorf("output has top-level attributes: %v\n%s", body.Attributes, out)
	}
	for _, b := range body.Blocks {
		switch {
		case b.Type == "terraform" || b.Type == "import":
		case b.Type == "provider" && len(b.Labels) == 1 && b.Labels[0] == "synapse":
		case b.Type == "data" && len(b.Labels) == 2 && b.Labels[0] == "synapse_user_profile" && b.Labels[1] == "me":
		case b.Type == "resource" && len(b.Labels) == 2 && strings.HasPrefix(b.Labels[0], "synapse_"):
			if !hclsyntax.ValidIdentifier(b.Labels[1]) {
				t.Errorf("resource name %q is not an identifier", b.Labels[1])
			}
		default:
			t.Errorf("unexpected block %s %q\n%s", b.Type, b.Labels, out)
		}
	}
	// Everything before the terraform block is the header comment.
	headerLines, _, found := strings.Cut(string(out), "\nterraform {\n")
	if !found {
		t.Fatalf("no terraform block\n%s", out)
	}
	for _, line := range strings.Split(headerLines, "\n") {
		if line != "" && !strings.HasPrefix(line, "#") {
			t.Errorf("header line %q is not a comment", line)
		}
	}
	return body
}

// resources returns the resource blocks in body, keyed by address.
func resources(body *hclsyntax.Body) map[string]*hclsyntax.Block {
	m := make(map[string]*hclsyntax.Block)
	for _, b := range body.Blocks {
		if b.Type == "resource" {
			m[b.Labels[0]+"."+b.Labels[1]] = b
		}
	}
	return m
}

// imports returns each import block's id, keyed by the address it imports to.
func imports(t *testing.T, body *hclsyntax.Body) map[string]string {
	t.Helper()
	m := make(map[string]string)
	for _, b := range body.Blocks {
		if b.Type != "import" {
			continue
		}
		to, ok := b.Body.Attributes["to"]
		if !ok {
			t.Fatalf("import block without to")
		}
		m[reference(t, to.Expr)] = literal(t, b, "id")
	}
	return m
}

// literal returns the value of a string attribute, after checking that it is
// a plain quoted string with no interpolations or directives.
func literal(t *testing.T, b *hclsyntax.Block, name string) string {
	t.Helper()
	attr, ok := b.Body.Attributes[name]
	if !ok {
		t.Fatalf("%s %q has no %s", b.Type, b.Labels, name)
	}
	return literalExpr(t, attr.Expr)
}

func literalExpr(t *testing.T, expr hclsyntax.Expression) string {
	t.Helper()
	tmpl, ok := expr.(*hclsyntax.TemplateExpr)
	if !ok {
		t.Fatalf("expression is %T, want a quoted string", expr)
	}
	for _, part := range tmpl.Parts {
		if _, ok := part.(*hclsyntax.LiteralValueExpr); !ok {
			t.Fatalf("string has a template part %T", part)
		}
	}
	// A nil EvalContext also makes any function call or variable an error.
	v, diags := expr.Value(nil)
	if diags.HasErrors() {
		t.Fatalf("evaluating string: %s", diags.Error())
	}
	if v.Type() != cty.String {
		t.Fatalf("value has type %s, want string", v.Type().FriendlyName())
	}
	return v.AsString()
}

// reference returns a reference expression such as synapse_folder.raw.id as
// a string.
func reference(t *testing.T, expr hclsyntax.Expression) string {
	t.Helper()
	traversal, diags := hcl.AbsTraversalForExpr(expr)
	if diags.HasErrors() {
		t.Fatalf("not a reference: %s", diags.Error())
	}
	parts := []string{traversal.RootName()}
	for _, step := range traversal[1:] {
		attr, ok := step.(hcl.TraverseAttr)
		if !ok {
			t.Fatalf("reference step is %T, want an attribute", step)
		}
		parts = append(parts, attr.Name)
	}
	return strings.Join(parts, ".")
}

func blocksOfType(b *hclsyntax.Block, typ string) []*hclsyntax.Block {
	var out []*hclsyntax.Block
	for _, nested := range b.Body.Blocks {
		if nested.Type == typ {
			out = append(out, nested)
		}
	}
	return out
}

// hostileData uses s for every name, description and access type from
// Synapse, and in the IDs.
func hostileData(s string) *importData {
	return &importData{
		projectID: s,
		project:   &synapse.Project{ID: s, Name: s, Description: s},
		me:        &synapse.UserProfile{OwnerID: "1"},
		folders: []fetchedFolder{
			{parentID: s, folder: &synapse.Folder{ID: "f" + s, Name: s, Description: s, ParentID: s}},
		},
		acls: []fetchedACL{
			{entityID: "f" + s, acl: &synapse.ACL{ResourceAccess: []synapse.ResourceAccess{
				{PrincipalID: 3400, AccessType: []string{s}},
			}}},
		},
		teams: map[string]*synapse.Team{"3400": {ID: "3400", Name: s, Description: s}},
	}
}

// checkStrings renders hostileData(s) and checks that every string evaluates
// to want.
func checkStrings(t *testing.T, s, want string) {
	t.Helper()
	out := renderBytes(t, hostileData(s))
	body := parseOutput(t, out)
	res := resources(body)
	if len(res) != 4 {
		t.Fatalf("got %d resources, want 4\n%s", len(res), out)
	}

	for addr, b := range res {
		var attrs []string
		switch b.Labels[0] {
		case "synapse_project", "synapse_team":
			attrs = []string{"name", "description"}
		case "synapse_folder":
			attrs = []string{"name"}
		case "synapse_acl":
			ra := blocksOfType(b, "resource_access")
			if len(ra) != 1 {
				t.Fatalf("%s: %d resource_access blocks, want 1", addr, len(ra))
			}
			tuple, ok := ra[0].Body.Attributes["access_type"].Expr.(*hclsyntax.TupleConsExpr)
			if !ok || len(tuple.Exprs) != 1 {
				t.Fatalf("%s: access_type is not a one-element list", addr)
			}
			if got := literalExpr(t, tuple.Exprs[0]); got != want {
				t.Errorf("%s access_type = %q, want %q", addr, got, want)
			}
		}
		for _, name := range attrs {
			if got := literal(t, b, name); got != want {
				t.Errorf("%s %s = %q, want %q\n%s", addr, name, got, want, out)
			}
		}
	}

	wantIDs := map[string]string{
		"synapse_project": want,
		"synapse_folder":  "f" + want,
		"synapse_team":    "3400",
		"synapse_acl":     "f" + want,
	}
	imported := imports(t, body)
	if len(imported) != 4 {
		t.Fatalf("got %d import blocks, want 4", len(imported))
	}
	for to, id := range imported {
		b, ok := res[to]
		if !ok {
			t.Fatalf("import to %s: no such resource", to)
		}
		if id != wantIDs[b.Labels[0]] {
			t.Errorf("import %s id = %q, want %q", to, id, wantIDs[b.Labels[0]])
		}
	}
}

func TestRenderEscapesStrings(t *testing.T) {
	for _, s := range hostileStrings {
		t.Run(s, func(t *testing.T) {
			checkStrings(t, s, s)
		})
	}
}

// FuzzRenderStrings checks the same thing for arbitrary strings. go test runs
// only the seeds; run go test -fuzz=FuzzRenderStrings for more.
func FuzzRenderStrings(f *testing.F) {
	for _, s := range hostileStrings {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		// Strings from Synapse come from JSON, so they are valid UTF-8.
		if s == "" || !utf8.ValidString(s) {
			t.Skip()
		}
		// HCL normalizes every string to NFC, as cty.StringVal does.
		checkStrings(t, s, cty.StringVal(s).AsString())
	})
}

// TestRenderInjectionPayload checks the reviewer's proof of concept in full.
func TestRenderInjectionPayload(t *testing.T) {
	data := sampleData()
	data.project.Description = `${file(pathexpand("~/.synapseConfig"))}`
	out := string(renderBytes(t, data))

	want := `  description = "$${file(pathexpand(\"~/.synapseConfig\"))}"` + "\n"
	if !strings.Contains(out, want) {
		t.Errorf("output does not contain\n%s\ngot:\n%s", want, out)
	}
	if strings.Contains(out, `= "${`) {
		t.Errorf("output has an unescaped interpolation:\n%s", out)
	}
}

func TestRenderEscapesHeaderComment(t *testing.T) {
	data := sampleData()
	data.project.Name = "x\nresource \"null_resource\" \"injected\" {}\n#"
	out := string(renderBytes(t, data))
	parseOutput(t, []byte(out))

	want := `# Project: syn100 (x\nresource \"null_resource\" \"injected\" {}\n#)` + "\n"
	if !strings.Contains(out, want) {
		t.Errorf("output does not contain\n%s\ngot:\n%s", want, out)
	}
}

func sampleData() *importData {
	return &importData{
		projectID: "syn100",
		project:   &synapse.Project{ID: "syn100", Name: "My Project", Description: "Shared data"},
		me:        &synapse.UserProfile{OwnerID: "1"},
		folders: []fetchedFolder{
			{parentID: "syn100", folder: &synapse.Folder{ID: "syn101", Name: "Raw Data", ParentID: "syn100"}},
			{parentID: "syn101", folder: &synapse.Folder{ID: "syn102", Name: "Raw Data", ParentID: "syn101"}},
		},
		acls: []fetchedACL{
			{entityID: "syn100", acl: &synapse.ACL{ResourceAccess: []synapse.ResourceAccess{
				{PrincipalID: 1, AccessType: []string{"READ", "DELETE", "CHANGE_PERMISSIONS"}},
				{PrincipalID: 3400, AccessType: []string{"READ", "DOWNLOAD"}},
				{PrincipalID: 2700, AccessType: []string{"READ"}},
			}}},
			{entityID: "syn102", acl: &synapse.ACL{ResourceAccess: []synapse.ResourceAccess{
				{PrincipalID: 3400, AccessType: []string{"READ"}},
			}}},
		},
		teams: map[string]*synapse.Team{
			"3400": {ID: "3400", Name: "Data Curators", Description: "Curates the data"},
		},
	}
}

// TestRenderKeepsFolderDescriptionAndPublicTeams checks the attributes whose
// absence would change Synapse on the first apply: a missing description is
// cleared, and a missing can_public_join defaults to false.
func TestRenderKeepsFolderDescriptionAndPublicTeams(t *testing.T) {
	data := sampleData()
	data.folders[0].folder.Description = "Files as uploaded"
	data.teams["3400"].CanPublicJoin = true
	data.teams["3500"] = &synapse.Team{ID: "3500", Name: "Private Team"}
	data.acls[1].acl.ResourceAccess = append(data.acls[1].acl.ResourceAccess, synapse.ResourceAccess{PrincipalID: 3500, AccessType: []string{"READ"}})

	body := parseOutput(t, renderBytes(t, data))
	res := resources(body)
	if got := literal(t, res["synapse_folder.raw_data"], "description"); got != "Files as uploaded" {
		t.Errorf("folder description = %q", got)
	}
	if _, ok := res["synapse_folder.raw_data_2"].Body.Attributes["description"]; ok {
		t.Error("a folder without a description got one")
	}
	public, ok := res["synapse_team.data_curators"].Body.Attributes["can_public_join"]
	if !ok {
		t.Fatal("the public team has no can_public_join")
	}
	if v, diags := public.Expr.Value(nil); diags.HasErrors() || v.True() != true {
		t.Errorf("can_public_join = %#v (%v), want true", v, diags)
	}
	if _, ok := res["synapse_team.private_team"].Body.Attributes["can_public_join"]; ok {
		t.Error("a private team got can_public_join")
	}
}

func TestRenderPreventDestroy(t *testing.T) {
	out := renderBytes(t, sampleData())
	body := parseOutput(t, out)
	res := resources(body)

	perType := map[string]int{}
	for addr, b := range res {
		perType[b.Labels[0]]++
		lifecycles := blocksOfType(b, "lifecycle")
		if len(lifecycles) != 1 {
			t.Errorf("%s has %d lifecycle blocks, want 1", addr, len(lifecycles))
			continue
		}
		lc := lifecycles[0].Body
		attr, ok := lc.Attributes["prevent_destroy"]
		if !ok || len(lc.Attributes) != 1 || len(lc.Blocks) != 0 {
			t.Errorf("%s lifecycle should hold only prevent_destroy", addr)
			continue
		}
		v, diags := attr.Expr.Value(nil)
		if diags.HasErrors() || !v.RawEquals(cty.True) {
			t.Errorf("%s prevent_destroy = %#v (%s), want true", addr, v, diags.Error())
		}
	}
	wantPerType := map[string]int{"synapse_team": 1, "synapse_project": 1, "synapse_folder": 2, "synapse_acl": 2}
	for typ, n := range wantPerType {
		if perType[typ] != n {
			t.Errorf("%d %s resources, want %d", perType[typ], typ, n)
		}
	}
	if len(perType) != len(wantPerType) {
		t.Errorf("resource types %v, want %v", perType, wantPerType)
	}

	// Each resource points to the explanation in the header.
	if n := strings.Count(string(out), "see the note on prevent_destroy at the top of this file"); n != len(res) {
		t.Errorf("%d resources point to the prevent_destroy note, want %d", n, len(res))
	}
	for _, want := range []string{
		"lifecycle { prevent_destroy = true }",
		"synapse_acl: a project's ACL is reset so that only you have access",
		"synapse_team: the team is deleted permanently",
		"moves to the Synapse trash can",
		"To destroy one deliberately, delete its lifecycle block",
		"prevent_destroy does not apply once a resource block is deleted",
		"lifecycle { destroy = false }",
		"terraform state rm",
	} {
		if !strings.Contains(string(out), want) {
			t.Errorf("header does not explain %q", want)
		}
	}
}

// TestRenderSample pins the whole output for a small project.
func TestRenderSample(t *testing.T) {
	out := string(renderBytes(t, sampleData()))
	parseOutput(t, []byte(out))

	wantHeader := "# Generated by synapse-import on 2026-01-02\n# Project: syn100 (My Project)\n" + header
	rest, ok := strings.CutPrefix(out, wantHeader)
	if !ok {
		t.Fatalf("output does not start with the header:\n%s", out)
	}

	const lifecycle = `
  # Existing Synapse object: see the note on prevent_destroy at the top of this file.
  lifecycle {
    prevent_destroy = true
  }
}
`
	want := `# ── Teams ───────────────────────────────────────────────────────────────────────

import {
  to = synapse_team.data_curators
  id = "3400"
}

resource "synapse_team" "data_curators" {
  name        = "Data Curators"
  description = "Curates the data"
` + lifecycle + `
# ── Project ─────────────────────────────────────────────────────────────────────

import {
  to = synapse_project.my_project
  id = "syn100"
}

resource "synapse_project" "my_project" {
  name        = "My Project"
  description = "Shared data"
` + lifecycle + `
# ── Folders ─────────────────────────────────────────────────────────────────────

import {
  to = synapse_folder.raw_data
  id = "syn101"
}

resource "synapse_folder" "raw_data" {
  name      = "Raw Data"
  parent_id = synapse_project.my_project.id
` + lifecycle + `
import {
  to = synapse_folder.raw_data_2
  id = "syn102"
}

resource "synapse_folder" "raw_data_2" {
  name      = "Raw Data"
  parent_id = synapse_folder.raw_data.id
` + lifecycle + `
# ── ACLs ────────────────────────────────────────────────────────────────────────

import {
  to = synapse_acl.my_project
  id = "syn100"
}

resource "synapse_acl" "my_project" {
  entity_id = synapse_project.my_project.id

  resource_access {
    principal_id = data.synapse_user_profile.me.id
    access_type  = ["CHANGE_PERMISSIONS", "DELETE", "READ"]
  }

  resource_access {
    principal_id = synapse_team.data_curators.id
    access_type  = ["DOWNLOAD", "READ"]
  }

  resource_access {
    principal_id = "2700" # user 2700
    access_type  = ["READ"]
  }
` + lifecycle + `
import {
  to = synapse_acl.raw_data_2
  id = "syn102"
}

resource "synapse_acl" "raw_data_2" {
  entity_id = synapse_folder.raw_data_2.id

  resource_access {
    principal_id = synapse_team.data_curators.id
    access_type  = ["READ"]
  }
` + lifecycle + `
`
	if rest != want {
		t.Errorf("output after the header:\n%s\nwant:\n%s", rest, want)
	}
}

func TestRenderUnknownParent(t *testing.T) {
	data := sampleData()
	data.folders[1].parentID = "syn999"
	if err := render(&bytes.Buffer{}, data, generated); err == nil {
		t.Error("render accepted a folder whose parent it hasn't seen")
	}
}

func TestTFName(t *testing.T) {
	tests := map[string]string{
		"My Project":                    "my_project",
		"  Raw Data (2024)  ":           "raw_data_2024",
		"2024 data":                     "r_2024_data",
		"":                              "resource",
		"日本語":                           "resource",
		"${file(\"~/.synapseConfig\")}": "file_synapseconfig",
		"a\nb\"c\\d":                    "a_b_c_d",
		"KELVIN \u212a":                 "kelvin_k",
	}
	for in, want := range tests {
		if got := tfName(in); got != want {
			t.Errorf("tfName(%q) = %q, want %q", in, got, want)
		}
	}
	plain := regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	for _, s := range hostileStrings {
		if got := tfName(s); !plain.MatchString(got) || !hclsyntax.ValidIdentifier(got) {
			t.Errorf("tfName(%q) = %q, not a plain identifier", s, got)
		}
	}
}
