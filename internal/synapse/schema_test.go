package synapse

import "testing"

func TestValidateOrganizationName(t *testing.T) {
	valid := []string{"my.org", "example.org", "abcdef", "A1b2c3.D4", "org.with.many.parts"}
	for _, n := range valid {
		if err := ValidateOrganizationName(n); err != nil {
			t.Errorf("ValidateOrganizationName(%q) = %v, want nil", n, err)
		}
	}
	invalid := []string{
		"short",                   // fewer than 6 characters
		string(make([]byte, 251)), // more than 250
		"my..org",                 // empty section
		".myorg",                  // empty first section
		"myorg.",                  // empty last section
		"1my.org",                 // section starts with a digit
		"my.2org",
		"my-org.x",            // hyphen
		"my_org.x",            // underscore
		"sagebionetworks.org", // reserved
		"my.SageBioNetworks",
	}
	for _, n := range invalid {
		if err := ValidateOrganizationName(n); err == nil {
			t.Errorf("ValidateOrganizationName(%q) = nil, want an error", n)
		}
	}
}

func TestValidateSchemaName(t *testing.T) {
	for _, n := range []string{"Biospecimen", "a", "my.schema.v2"} {
		if err := ValidateSchemaName(n); err != nil {
			t.Errorf("ValidateSchemaName(%q) = %v", n, err)
		}
	}
	for _, n := range []string{"", "bio-specimen", "2bio", "bio..x", "bio_x"} {
		if err := ValidateSchemaName(n); err == nil {
			t.Errorf("ValidateSchemaName(%q) = nil, want an error", n)
		}
	}
}

func TestValidateSemanticVersion(t *testing.T) {
	for _, v := range []string{"0.0.1", "1.0.0", "10.20.30"} {
		if err := ValidateSemanticVersion(v); err != nil {
			t.Errorf("ValidateSemanticVersion(%q) = %v", v, err)
		}
	}
	for _, v := range []string{"0.0.0", "1.0", "1", "v1.0.0", "1.0.0-alpha", "1.0.0.0", ""} {
		if err := ValidateSemanticVersion(v); err == nil {
			t.Errorf("ValidateSemanticVersion(%q) = nil, want an error", v)
		}
	}
}

func TestSchemaURI(t *testing.T) {
	if got := SchemaURI("my.org", "Bio", "1.0.0"); got != "my.org-Bio-1.0.0" {
		t.Errorf("SchemaURI = %q", got)
	}
	if got := SchemaURI("my.org", "Bio", ""); got != "my.org-Bio" {
		t.Errorf("unversioned SchemaURI = %q", got)
	}
}

func TestParseSchemaURI(t *testing.T) {
	org, name, version, err := ParseSchemaURI("my.org-Bio.specimen-1.2.3")
	if err != nil || org != "my.org" || name != "Bio.specimen" || version != "1.2.3" {
		t.Errorf("ParseSchemaURI = %q %q %q %v", org, name, version, err)
	}
	org, name, version, err = ParseSchemaURI("my.org-Bio")
	if err != nil || org != "my.org" || name != "Bio" || version != "" {
		t.Errorf("unversioned ParseSchemaURI = %q %q %q %v", org, name, version, err)
	}
	bad := []string{
		"", "noseparator", "a-b-c-d", "-Bio-1.0.0", "my.org--1.0.0", "my.org-",
		// Each part must follow its own grammar, so a URI cannot carry
		// characters that change a request path.
		"org-Name?-1.0.0", "my.org-Name?-1.0.0", "my.org-Bio-1.0.0#", "my.org-Bio?x", "my.org-Bio/../x-1.0.0",
		"my.org-Bio-1.0.0/..", "my.org-Bio%2F-1.0.0", "../my.org-Bio", "my.org-Bio-1.0", "my.org-Bio-0.0.0",
		"my.org-2Bio", "2org-Bio",
	}
	for _, uri := range bad {
		if _, _, _, err := ParseSchemaURI(uri); err == nil {
			t.Errorf("ParseSchemaURI(%q) succeeded, want an error", uri)
		}
		if err := ValidateSchemaURI(uri); err == nil {
			t.Errorf("ValidateSchemaURI(%q) = nil, want an error", uri)
		}
	}
	// A URI may name a schema in an existing organization that could not be
	// created today, such as Synapse's own or a short legacy name.
	for _, uri := range []string{"my.org-Bio", "my.org-Bio.specimen-1.2.3", "example.org-Biospecimen-0.0.1",
		"org.sagebionetworks-repo.model.FileEntity", "org.sagebionetworks-Foo-1.0.0", "short-Bio-1.0.0"} {
		if err := ValidateSchemaURI(uri); err != nil {
			t.Errorf("ValidateSchemaURI(%q) = %v", uri, err)
		}
	}
}

func TestSameSchema(t *testing.T) {
	cases := []struct {
		declared, bound string
		want            bool
	}{
		{"my.org-Bio-1.0.0", "my.org-Bio-1.0.0", true},
		{"my.org-Bio", "my.org-Bio-1.0.0", true},
		{"my.org-Bio", "my.org-Bio", true},
		{"my.org-Bio-1.0.0", "my.org-Bio-2.0.0", false},
		{"my.org-Bio", "my.org-Biospecimen-1.0.0", false},
		{"my.org-Bio-1.0.0", "my.org-Bio", false},
		{"", "", true},
		{"", "my.org-Bio-1.0.0", false},
		{"my.org-Bio", "", false},
	}
	for _, c := range cases {
		if got := SameSchema(c.declared, c.bound); got != c.want {
			t.Errorf("SameSchema(%q, %q) = %v, want %v", c.declared, c.bound, got, c.want)
		}
	}
}
