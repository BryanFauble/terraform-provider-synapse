package synapse

import (
	"bufio"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// DefaultConfigFile returns the path of the Synapse client configuration
// file, ~/.synapseConfig.
func DefaultConfigFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".synapseConfig")
}

// TokenFromConfigFile returns the authtoken in the [authentication] section
// of a Synapse client configuration file, or "" if there is none. A missing
// file is not an error.
func TokenFromConfigFile(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()

	section := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			section = strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			key, value, ok = strings.Cut(line, ":")
		}
		if ok && section == "authentication" && strings.ToLower(strings.TrimSpace(key)) == "authtoken" {
			return strings.TrimSpace(value), nil
		}
	}
	return "", scanner.Err()
}
