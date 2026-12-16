package synapse

import (
	"os"
	"path/filepath"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".synapseConfig")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTokenFromConfigFile(t *testing.T) {
	path := writeConfig(t, `
# a comment
[cache]
authtoken = not-this-one

[authentication]
username = someone
; another comment
AuthToken =  the-token

[endpoints]
authtoken = nor-this
`)
	got, err := TokenFromConfigFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != "the-token" {
		t.Errorf("TokenFromConfigFile = %q, want the-token", got)
	}
}

func TestTokenFromConfigFileColonSeparator(t *testing.T) {
	got, err := TokenFromConfigFile(writeConfig(t, "[Authentication]\nauthtoken: colon-token\n"))
	if err != nil || got != "colon-token" {
		t.Errorf("TokenFromConfigFile = %q, %v; want colon-token", got, err)
	}
}

func TestTokenFromConfigFileNoToken(t *testing.T) {
	got, err := TokenFromConfigFile(writeConfig(t, "[authentication]\nusername = x\n"))
	if err != nil || got != "" {
		t.Errorf("TokenFromConfigFile = %q, %v; want empty", got, err)
	}
}

func TestTokenFromConfigFileMissing(t *testing.T) {
	got, err := TokenFromConfigFile(filepath.Join(t.TempDir(), "does-not-exist"))
	if err != nil || got != "" {
		t.Errorf("TokenFromConfigFile(missing) = %q, %v; want empty and no error", got, err)
	}
	got, err = TokenFromConfigFile("")
	if err != nil || got != "" {
		t.Errorf("TokenFromConfigFile(\"\") = %q, %v; want empty and no error", got, err)
	}
}

func TestDefaultConfigFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got, want := DefaultConfigFile(), filepath.Join(home, ".synapseConfig"); got != want {
		t.Errorf("DefaultConfigFile = %q, want %q", got, want)
	}
}
