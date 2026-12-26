package acctest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// LastRelease is the release of the provider whose state the provider of
// the working tree has to read without a change: the last one that is
// published in the registries. It is named here and nowhere else.
//
// It moves in the first pull request after a release, together with the
// resources of that release in the configuration of TestAccReleasedState. A
// test of the repository holds it to the changelog, and fails when the next
// release or pre-release is prepared while it still names the one before
// the last.
const LastRelease = "0.4.0"

// The environment of the CLI and of the test framework that Released sets
// for one test.
const (
	// envCLISettings names the settings file of Terraform and of OpenTofu.
	envCLISettings = "TF_CLI_CONFIG_FILE"
	// envProviderNamespace is the namespace under which the framework offers
	// the provider of the working tree to the CLI. Without it that is
	// "hashicorp", and a state that the released provider wrote names the
	// provider by the namespace of its registry address.
	envProviderNamespace = resource.EnvTfAccProviderNamespace
)

// Release is LastRelease of the provider as a test uses it.
type Release struct {
	// Providers is what a step that runs the release gives as its
	// ExternalProviders.
	Providers map[string]resource.ExternalProvider
	// Address is the address under which the CLI knows the release, with
	// the host of its registry. A state names the provider of every resource
	// by it.
	Address string
	// Schema is what the release itself says it manages, and with which
	// attributes: the answer of the installed release, not of the working
	// tree.
	Schema *tfjson.ProviderSchema
}

// Released prepares the running test for steps that use LastRelease of the
// provider as the registry of the CLI has it. The steps of the same test
// that use the provider of the working tree find it under the same address,
// so that they read the state the release wrote as a user's next plan does.
//
// The release is downloaded once, with the command of the CLI that makes a
// mirror of the providers of a configuration, into a directory of the test:
// however many configurations the test applies, each installs from there.
// That one download needs the registry of the CLI, and GitHub, where the
// registry has the archive. A download that fails fails the test: a skip
// would let a full run pass without it.
//
// Both settings are variables of the process, which the framework reads
// whenever it runs the CLI. So the test must not run in parallel with
// others, and Go refuses t.Parallel in a test that called this.
func Released(t *testing.T) Release {
	t.Helper()
	cli := os.Getenv(envCLIPath)
	if cli == "" {
		t.Fatalf("%s is not set; hack/testacc.sh sets it", envCLIPath)
	}
	dir := t.TempDir()
	settings, err := mirrored(t.Context(), cli, dir)
	if err != nil {
		t.Fatal(err)
	}
	address, schema, err := installedSchema(t.Context(), cli, dir, settings)
	if err != nil {
		t.Fatal(err)
	}
	namespace, _, _ := strings.Cut(source(), "/")
	t.Setenv(envCLISettings, settings)
	t.Setenv(envProviderNamespace, namespace)
	return Release{
		Providers: map[string]resource.ExternalProvider{"mlflow": {Source: source(), VersionConstraint: LastRelease}},
		Address:   address,
		Schema:    schema,
	}
}

// The directories and the file of a test that uses the release: the mirror
// the release is downloaded into, the configuration that asks for it, and
// the settings with which the CLI installs from the mirror.
const (
	mirrorDirectory = "mirror"
	wantedDirectory = "wanted"
	settingsFile    = "cli.tfrc"
)

// mirrored downloads LastRelease with the CLI into a directory and returns
// the settings file with which the CLI installs the provider from there and
// from nowhere else: the provider of the working tree is handed to the CLI
// by the framework and is not installed.
func mirrored(ctx context.Context, cli, dir string) (string, error) {
	mirror, wanted := filepath.Join(dir, mirrorDirectory), filepath.Join(dir, wantedDirectory)
	settings := filepath.Join(dir, settingsFile)
	if err := os.Mkdir(wanted, 0o700); err != nil {
		return "", err
	}
	pinned := fmt.Sprintf("terraform {\n  required_providers {\n    mlflow = {\n      source  = %q\n"+
		"      version = %q\n    }\n  }\n}\n", source(), LastRelease)
	if err := os.WriteFile(filepath.Join(wanted, configurationFile), []byte(pinned), 0o600); err != nil {
		return "", err
	}
	download := exec.CommandContext(ctx, cli, "providers", "mirror", "-no-color", mirror)
	download.Dir = wanted
	download.Env = append(os.Environ(), "CHECKPOINT_DISABLE=1")
	if output, err := download.CombinedOutput(); err != nil {
		return "", fmt.Errorf("the registry of %s did not give release %s of the provider %s, which this test installs "+
			"from it to see that the provider of the working tree changes nothing in a state of that release: %w\n%s",
			filepath.Base(cli), LastRelease, source(), err, output)
	}
	only := fmt.Sprintf("provider_installation {\n  filesystem_mirror {\n    path = %q\n  }\n}\n", mirror)
	if err := os.WriteFile(settings, []byte(only), 0o600); err != nil {
		return "", err
	}
	return settings, nil
}

// installedSchema installs the release from the mirror, in the directory of
// the configuration that asked for it, and returns what the release says
// about itself: its address and its schema. Nothing is downloaded for it.
func installedSchema(ctx context.Context, cli, dir, settings string) (string, *tfjson.ProviderSchema, error) {
	var answer []byte
	for _, arguments := range [][]string{{"init", "-no-color", "-input=false"}, {"providers", "schema", "-json"}} {
		command := exec.CommandContext(ctx, cli, arguments...)
		command.Dir = filepath.Join(dir, wantedDirectory)
		command.Env = append(os.Environ(), envCLISettings+"="+settings, "CHECKPOINT_DISABLE=1")
		// The answer is JSON on the standard output; what the CLI has to
		// say besides goes to the other one.
		var besides bytes.Buffer
		command.Stderr = &besides
		output, err := command.Output()
		if err != nil {
			return "", nil, fmt.Errorf("release %s of the provider, installed from the mirror, did not say what it "+
				"manages: %s %s: %w\n%s%s", LastRelease, filepath.Base(cli), strings.Join(arguments, " "), err, output, &besides)
		}
		answer = output
	}
	return schemaOf(answer)
}

// schemaOf reads the answer of `providers schema -json` for a configuration
// that has the release and no other provider.
func schemaOf(answer []byte) (string, *tfjson.ProviderSchema, error) {
	var schemas tfjson.ProviderSchemas
	if err := json.Unmarshal(answer, &schemas); err != nil {
		return "", nil, fmt.Errorf("the schema of release %s of the provider: %w", LastRelease, err)
	}
	for address, schema := range schemas.Schemas {
		if len(schemas.Schemas) != 1 || !strings.HasSuffix(address, "/"+source()) || schema == nil {
			break
		}
		return address, schema, nil
	}
	return "", nil, fmt.Errorf("the schema of release %s of the provider is the one of %d providers, want of %s alone",
		LastRelease, len(schemas.Schemas), source())
}
