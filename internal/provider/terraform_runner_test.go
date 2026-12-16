package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-plugin"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6/tf6server"
)

const providerAddress = "registry.terraform.io/sage-bionetworks/synapse"

// terraformRunner runs the Terraform CLI against this provider, served from
// the test process, in a temporary copy of parts of the repository.
type terraformRunner struct {
	t   *testing.T
	bin string
	dir string
	env []string
}

// newTerraformRunner copies the given repository paths into a temporary
// directory (keeping their layout, so relative module sources still work),
// serves the provider and returns a runner working in the first path.
func newTerraformRunner(t *testing.T, paths ...string) *terraformRunner {
	t.Helper()
	bin := os.Getenv("TF_ACC_TERRAFORM_PATH")
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("terraform"); err != nil {
			t.Skip("terraform is not installed")
		}
	}
	root := t.TempDir()
	for _, p := range paths {
		if err := os.CopyFS(filepath.Join(root, p), os.DirFS(filepath.Join("..", "..", p))); err != nil {
			t.Fatalf("copying %s: %v", p, err)
		}
	}
	// An empty CLI configuration, so the developer's own (for example
	// dev_overrides for this provider) does not interfere.
	cliConfig := filepath.Join(root, "terraformrc")
	if err := os.WriteFile(cliConfig, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return &terraformRunner{
		t:   t,
		bin: bin,
		dir: filepath.Join(root, paths[0]),
		env: append(os.Environ(),
			"TF_REATTACH_PROVIDERS="+serveProvider(t),
			"TF_CLI_CONFIG_FILE="+cliConfig,
			"TF_IN_AUTOMATION=1",
			"CHECKPOINT_DISABLE=1",
		),
	}
}

// serveProvider serves the provider in this process and returns the
// TF_REATTACH_PROVIDERS value that points Terraform at it.
func serveProvider(t *testing.T) string {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	reattach := make(chan *plugin.ReattachConfig)
	closed := make(chan struct{})
	go func() {
		err := tf6server.Serve(providerAddress, providerserver.NewProtocol6(New("test")()),
			tf6server.WithDebug(ctx, reattach, closed),
			tf6server.WithGoPluginLogger(hclog.NewNullLogger()),
			tf6server.WithLoggingSink(t),
		)
		if err != nil {
			t.Errorf("serving the provider: %v", err)
		}
	}()
	cfg := <-reattach
	t.Cleanup(func() {
		cancel()
		<-closed
	})
	b, err := json.Marshal(map[string]interface{}{
		providerAddress: map[string]interface{}{
			"Protocol":        string(cfg.Protocol),
			"ProtocolVersion": cfg.ProtocolVersion,
			"Pid":             cfg.Pid,
			"Test":            true,
			"Addr":            map[string]string{"Network": cfg.Addr.Network(), "String": cfg.Addr.String()},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// exec runs terraform and returns its combined output and exit code.
func (r *terraformRunner) exec(args ...string) (string, int) {
	r.t.Helper()
	cmd := exec.Command(r.bin, append([]string{"-chdir=" + r.dir}, args...)...)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(out), exit.ExitCode()
	}
	if err != nil {
		r.t.Fatalf("terraform %s: %v", strings.Join(args, " "), err)
	}
	return string(out), 0
}

// run runs terraform and fails the test if it fails.
func (r *terraformRunner) run(args ...string) string {
	r.t.Helper()
	out, code := r.exec(append(args, "-no-color")...)
	if code != 0 {
		r.t.Fatalf("terraform %s failed (exit %d):\n%s", strings.Join(args, " "), code, out)
	}
	return out
}

// expectNoChanges fails the test if a plan would change anything.
func (r *terraformRunner) expectNoChanges() {
	r.t.Helper()
	out, code := r.exec("plan", "-input=false", "-detailed-exitcode", "-no-color")
	if code != 0 {
		r.t.Fatalf("expected an empty plan, got exit %d:\n%s", code, out)
	}
}

// destroyOnCleanup destroys whatever the configuration manages when the test
// ends, however it ends. Tests against a real Synapse use it so a failed
// check does not leave resources behind.
func (r *terraformRunner) destroyOnCleanup() {
	r.t.Cleanup(func() {
		if out, code := r.exec("destroy", "-input=false", "-auto-approve", "-no-color"); code != 0 {
			r.t.Errorf("cleanup: terraform destroy failed, remove what is left by hand:\n%s", out)
		}
	})
}

// output returns a root module output.
func (r *terraformRunner) output(name string) string {
	r.t.Helper()
	return strings.TrimSpace(r.run("output", "-raw", name))
}

// attr returns an attribute of a resource in the root module's state.
func (r *terraformRunner) attr(address, attr string) string {
	r.t.Helper()
	var state struct {
		Values struct {
			RootModule struct {
				Resources []struct {
					Address string                 `json:"address"`
					Values  map[string]interface{} `json:"values"`
				} `json:"resources"`
			} `json:"root_module"`
		} `json:"values"`
	}
	if err := json.Unmarshal([]byte(r.run("show", "-json")), &state); err != nil {
		r.t.Fatal(err)
	}
	for _, res := range state.Values.RootModule.Resources {
		if res.Address == address {
			if s, ok := res.Values[attr].(string); ok {
				return s
			}
		}
	}
	r.t.Fatalf("%s.%s is not in the state", address, attr)
	return ""
}

func (r *terraformRunner) write(path, content string) {
	r.t.Helper()
	if err := os.WriteFile(path, []byte(content), fs.FileMode(0o600)); err != nil {
		r.t.Fatal(err)
	}
}

// edit replaces old with new in a file of the working directory.
func (r *terraformRunner) edit(file, old, new string) {
	r.t.Helper()
	path := filepath.Join(r.dir, file)
	b, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		r.t.Fatalf("%s does not contain %q", file, old)
	}
	r.write(path, strings.Replace(string(b), old, new, 1))
}
