package acctest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The commands that stand in for a CLI here take any arguments: one always
// succeeds and one always fails, as a CLI does whose registry is not there.
func standIn(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("this system has no %q to stand in for a CLI: %v", name, err)
	}
	return path
}

func TestMirrored(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	settings, err := mirrored(t.Context(), standIn(t, "true"), dir)
	if err != nil {
		t.Fatalf("mirrored() = %v", err)
	}
	// What the CLI is asked to mirror: the release, and nothing newer.
	asked, err := os.ReadFile(filepath.Join(dir, wantedDirectory, configurationFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{`source  = "jamalshahverdiev/mlflow"`, `version = "` + LastRelease + `"`} {
		if !strings.Contains(string(asked), line) {
			t.Errorf("the configuration that is mirrored has no line %q:\n%s", line, asked)
		}
	}
	// And where the CLI then installs from: the mirror alone, so that no
	// configuration of the test goes to a registry again.
	written, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	want := "provider_installation {\n  filesystem_mirror {\n    path = \"" + filepath.Join(dir, mirrorDirectory) + "\"\n  }\n}\n"
	if string(written) != want {
		t.Errorf("the settings of the CLI are\n%s\nwant\n%s", written, want)
	}
}

// A registry that does not answer is a failure that says what was asked of
// it, and never a skip.
func TestMirroredSaysWhatTheRegistryDidNotGive(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cli  string
	}{
		{name: "the CLI fails", cli: standIn(t, "false")},
		{name: "there is no such CLI", cli: filepath.Join(t.TempDir(), "terraform")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			settings, err := mirrored(t.Context(), tc.cli, dir)
			want := "the registry of " + filepath.Base(tc.cli) + " did not give release " + LastRelease +
				" of the provider jamalshahverdiev/mlflow"
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("mirrored() = %q, %v; want an error with %q", settings, err, want)
			}
			if _, statErr := os.Stat(filepath.Join(dir, settingsFile)); statErr == nil {
				t.Error("the settings of the CLI were written although nothing was downloaded")
			}
		})
	}
}

// What the release says about itself is read from the one provider of the
// answer, which has to be the release.
func TestSchemaOf(t *testing.T) {
	t.Parallel()
	const (
		ofTheRelease = `"registry.opentofu.org/jamalshahverdiev/mlflow":{"provider":{"version":0,"block":{}},` +
			`"resource_schemas":{"mlflow_experiment":{"version":0,"block":{"attributes":{` +
			`"name":{"type":"string","required":true},"tags":{"type":["map","string"],"optional":true},` +
			`"id":{"type":"string","computed":true}}}}}}`
		ofAnother = `"registry.terraform.io/hashicorp/null":{"provider":{"version":0,"block":{}}}`
		answer    = `{"format_version":"1.0","provider_schemas":{%s}}`
	)
	tests := []struct {
		name    string
		answer  string
		wantErr string
	}{
		{name: "the release alone", answer: fmt.Sprintf(answer, ofTheRelease)},
		{name: "another provider beside it", answer: fmt.Sprintf(answer, ofTheRelease+","+ofAnother), wantErr: "the one of 2 providers"},
		{name: "another provider alone", answer: fmt.Sprintf(answer, ofAnother), wantErr: "want of jamalshahverdiev/mlflow alone"},
		{
			name:    "a provider whose name only ends like it",
			answer:  fmt.Sprintf(answer, strings.Replace(ofTheRelease, "/jamalshahverdiev/", "/not-jamalshahverdiev/", 1)),
			wantErr: "want of jamalshahverdiev/mlflow alone",
		},
		{name: "no provider", answer: fmt.Sprintf(answer, ""), wantErr: "the one of 0 providers"},
		{name: "no JSON", answer: "Error: Inconsistent dependency lock file", wantErr: "the schema of release " + LastRelease},
		{name: "nothing", answer: "", wantErr: "the schema of release " + LastRelease},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			address, schema, err := schemaOf([]byte(tc.answer))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("schemaOf() = %q, %v; want an error with %q", address, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("schemaOf() = %v", err)
			}
			if address != "registry.opentofu.org/jamalshahverdiev/mlflow" {
				t.Errorf("the address is %q, want the one the answer has", address)
			}
			attributes := schema.ResourceSchemas["mlflow_experiment"].Block.Attributes
			if len(attributes) != 3 || !attributes["name"].Required || !attributes["tags"].Optional || !attributes["id"].Computed {
				t.Errorf("the attributes of the experiment are %+v", attributes)
			}
		})
	}
}

// A release that cannot be asked fails the test with what the CLI said.
func TestInstalledSchemaSaysWhatFailed(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, wantedDirectory), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, cli, wantErr string }{
		{name: "the CLI fails", cli: standIn(t, "false"), wantErr: "did not say what it manages: false init"},
		// It succeeds and prints nothing, which is no schema.
		{name: "the CLI answers nothing", cli: standIn(t, "true"), wantErr: "the schema of release " + LastRelease},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			address, _, err := installedSchema(t.Context(), tc.cli, dir, filepath.Join(dir, settingsFile))
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("installedSchema() = %q, %v; want an error with %q", address, err, tc.wantErr)
			}
		})
	}
}
