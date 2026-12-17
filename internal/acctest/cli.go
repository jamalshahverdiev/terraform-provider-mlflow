package acctest

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/provider"
)

// CLI is a directory in which a test runs Terraform or OpenTofu itself,
// the way a user does: with the provider as a program of its own, whose
// log goes where the CLI writes its trace. The test framework runs the
// provider inside the test process, where that log does not exist.
type CLI struct {
	// Dir holds the configuration and everything the CLI writes.
	Dir string
	env []string
}

// The files of a CLI directory that the test writes itself or asks for.
const (
	configurationFile = "main.tf"
	// TraceFile is the log of the CLI and of the provider, at the level
	// that leaves nothing out.
	TraceFile = "trace.log"
)

// NewCLI builds the provider of this working tree and writes a
// configuration for it, as Write does.
func NewCLI(t *testing.T, configuration string) CLI {
	t.Helper()
	bin := t.TempDir()
	build := exec.CommandContext(t.Context(), "go", "build", "-o", filepath.Join(bin, "terraform-provider-mlflow"), ".")
	build.Dir = repositoryRoot(t)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the provider: %v\n%s", err, output)
	}
	settings := filepath.Join(bin, "cli.tfrc")
	overrides := fmt.Sprintf("provider_installation {\n  dev_overrides {\n    %q = %q\n  }\n  direct {}\n}\n",
		source(), bin)
	if err := os.WriteFile(settings, []byte(overrides), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	c := CLI{Dir: dir, env: append(os.Environ(),
		"TF_CLI_CONFIG_FILE="+settings, "TF_LOG=TRACE", "TF_LOG_PATH="+filepath.Join(dir, TraceFile), "CHECKPOINT_DISABLE=1",
	)}
	c.Write(t, configuration)
	return c
}

// source is the address of the provider without the host, which is another
// one for each CLI.
func source() string {
	_, source, _ := strings.Cut(provider.Address, "/")
	return source
}

// Write replaces the configuration. The block that says where the provider
// comes from is added when the configuration has none.
func (c CLI) Write(t *testing.T, configuration string) {
	t.Helper()
	if !strings.Contains(configuration, "required_providers") {
		configuration = fmt.Sprintf("terraform {\n  required_providers {\n    mlflow = {\n"+
			"      source = %q\n    }\n  }\n}\n\n%s", source(), configuration)
	}
	if err := os.WriteFile(filepath.Join(c.Dir, configurationFile), []byte(configuration), 0o600); err != nil {
		t.Fatal(err)
	}
}

// With returns the CLI with further variables in its environment, each as
// "NAME=value".
func (c CLI) With(env ...string) CLI {
	c.env = slices.Concat(c.env, env)
	return c
}

// Run runs a command of the CLI and returns what it printed. A command
// that fails fails the test.
func (c CLI) Run(t *testing.T, arguments ...string) string {
	t.Helper()
	output, err := c.output(t, arguments)
	if err != nil {
		t.Fatalf("%s: %v\n%s", strings.Join(arguments, " "), err, output)
	}
	return output
}

// Fails runs a command that has to fail and returns what it printed.
func (c CLI) Fails(t *testing.T, arguments ...string) string {
	t.Helper()
	output, err := c.output(t, arguments)
	if _, exited := errors.AsType[*exec.ExitError](err); !exited {
		t.Fatalf("%s did not fail: %v\n%s", strings.Join(arguments, " "), err, output)
	}
	return output
}

func (c CLI) output(t *testing.T, arguments []string) (string, error) {
	t.Helper()
	command := exec.CommandContext(t.Context(), os.Getenv(envCLIPath), arguments...)
	command.Dir, command.Env = c.Dir, c.env
	output, err := command.CombinedOutput()
	return string(output), err
}

// FilesWith returns the files in the directory that hold a text.
func (c CLI) FilesWith(t *testing.T, text string) []string {
	t.Helper()
	return filesWith(t, c.Dir, text)
}

// filesWith returns the files below a directory that hold a text, as it is
// or in base64, which is how a state keeps the private data of a resource.
// A saved plan is a compressed archive, so each of its parts is looked at, under
// the name "<file>:<part>". The configuration is left out, as a file and as
// the copy of it that a plan holds: what is written there is in no need of
// a search.
func filesWith(t *testing.T, dir, text string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() || filepath.Ext(path) == ".tf" {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name := strings.TrimPrefix(path, dir+string(filepath.Separator))
		if holds(content, text) {
			found = append(found, name)
		}
		archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
		if err != nil {
			return nil //nolint:nilerr // A file that is no archive has no parts to look at.
		}
		for _, part := range archive.File {
			if strings.HasPrefix(part.Name, "tfconfig") {
				continue
			}
			opened, err := part.Open()
			if err != nil {
				return err
			}
			unpacked, err := io.ReadAll(opened)
			_ = opened.Close()
			if err != nil {
				return err
			}
			if holds(unpacked, text) {
				found = append(found, name+":"+part.Name)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("search %s: %v", dir, err)
	}
	return found
}

// base64Run is what may be a value in base64.
var base64Run = regexp.MustCompile(`[A-Za-z0-9+/]+={0,2}`)

// holds reports whether a content has a text in it, also inside a value in
// base64, and inside one within another: the private data of a resource is
// a value in base64 whose own values are in base64 once more.
func holds(content []byte, text string) bool {
	if bytes.Contains(content, []byte(text)) {
		return true
	}
	for _, run := range base64Run.FindAll(content, -1) {
		if len(run) < base64.StdEncoding.EncodedLen(len(text)) {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(string(run))
		if err == nil && holds(decoded, text) {
			return true
		}
	}
	return false
}
