package meta

import (
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

const providerName = "terraform-provider-mlflow"

func sha256Of(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// platforms returns what hack/archives.sh expects a release to be built for.
func platforms(t *testing.T) []string {
	t.Helper()
	output, status := script(t, root, t.TempDir(), "hack/archives.sh", nil, "platforms")
	if status != 0 {
		t.Fatalf("hack/archives.sh platforms: status %d\n%s", status, output)
	}
	return strings.Fields(output)
}

// zipOf returns a zip archive with the given files.
func zipOf(t *testing.T, files map[string]string) string {
	t.Helper()
	var buffer strings.Builder
	writer := zip.NewWriter(&buffer)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.String()
}

// callsItself is a stand-in for the provider that answers as the flag -version
// does. What else the script may need of the machine is not there: it starts
// the binary without its environment.
func callsItself(version string) string {
	return "#!/bin/sh\n[ \"$*\" = -version ] && echo \"" + version + "$PASSPHRASE\"\n"
}

// builtFiles returns what goreleaser leaves in dist/ for a version: the
// archives, their checksums and a signature.
func builtFiles(t *testing.T, version string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, platform := range platforms(t) {
		binary := providerName + "_v" + version
		if strings.HasPrefix(platform, "windows_") {
			binary += ".exe"
		}
		files[providerName+"_"+version+"_"+platform+".zip"] = zipOf(t, map[string]string{
			"LICENSE": "licence", binary: callsItself(version),
		})
	}
	sumFiles(t, files, version)
	files["metadata.json"] = `{"version": "` + version + `"}`
	return files
}

// sumFiles writes the checksum file for the archives among the files, and
// its signature.
func sumFiles(t *testing.T, files map[string]string, version string) {
	t.Helper()
	lines := []string{sha256Of(read(t, "terraform-registry-manifest.json")) + "  " + providerName + "_" + version + "_manifest.json"}
	for name, content := range files {
		if strings.HasSuffix(name, ".zip") {
			lines = append(lines, sha256Of(content)+"  "+name)
		}
	}
	slices.Sort(lines)
	sums := providerName + "_" + version + "_SHA256SUMS"
	files[sums] = strings.Join(lines, "\n") + "\n"
	files[sums+".sig"] = "signature"
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
}

// TestArchivesAreChecked: hack/archives.sh finds what the registries or the
// CLIs would stumble over.
func TestArchivesAreChecked(t *testing.T) {
	t.Parallel()
	const version = "0.1.0-rc.1"
	archive := func(platform string) string { return providerName + "_" + version + "_" + platform + ".zip" }
	const sums = providerName + "_" + version + "_SHA256SUMS"
	tests := []struct {
		name, want string
		change     func(t *testing.T, files map[string]string)
	}{
		{name: "a release", change: func(*testing.T, map[string]string) {}},
		{name: "a platform is missing", want: "the archives in dist/", change: func(t *testing.T, files map[string]string) {
			delete(files, archive("linux_arm"))
			sumFiles(t, files, version)
		}},
		{name: "another name for a platform", want: "the archives in dist/", change: func(t *testing.T, files map[string]string) {
			files[archive("linux_armv6")] = files[archive("linux_arm")]
			delete(files, archive("linux_arm"))
			sumFiles(t, files, version)
		}},
		{name: "no checksums", want: "has no " + sums, change: func(_ *testing.T, files map[string]string) {
			delete(files, sums)
		}},
		{name: "the manifest has no checksum", want: "the files that", change: func(_ *testing.T, files map[string]string) {
			var kept []string
			for line := range strings.Lines(files[sums]) {
				if !strings.Contains(line, "manifest") {
					kept = append(kept, line)
				}
			}
			files[sums] = strings.Join(kept, "")
		}},
		{name: "an archive is not the one that was summed", want: "are not those", change: func(t *testing.T, files map[string]string) {
			files[archive("linux_amd64")] = zipOf(t, map[string]string{"LICENSE": "other"})
		}},
		{name: "the binary has no v in its name", want: "the files in the archive for linux_amd64", change: func(t *testing.T, files map[string]string) {
			files[archive("linux_amd64")] = zipOf(t, map[string]string{"LICENSE": "licence", providerName + "_" + version: version})
			sumFiles(t, files, version)
		}},
		{name: "the binary calls itself dev", want: "calls itself 'dev'", change: func(t *testing.T, files map[string]string) {
			// The version is in the file all the same, as that of a dependency.
			files[archive("linux_amd64")] = zipOf(t, map[string]string{
				"LICENSE": "licence", providerName + "_v" + version: callsItself("dev") + "# dep v" + version + "\n",
			})
			sumFiles(t, files, version)
		}},
		{name: "the binary does not start", want: "does not start", change: func(t *testing.T, files map[string]string) {
			files[archive("linux_amd64")] = zipOf(t, map[string]string{"LICENSE": "licence", providerName + "_v" + version: "\x7fELF"})
			sumFiles(t, files, version)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree := releaseTree(t, preamble)
			files := builtFiles(t, version)
			tc.change(t, files)
			writeFiles(t, filepath.Join(tree, "dist"), files)
			bin := t.TempDir()
			fakeTool(t, bin, "uname", "echo Linux x86_64")
			output, status := script(t, tree, bin, "hack/archives.sh", []string{"PASSPHRASE=secret"}, "check", version)
			if (status == 0) != (tc.want == "") || !strings.Contains(output, tc.want) {
				t.Errorf("status %d, output\n%s\nwant %q", status, output, tc.want)
			}
		})
	}
}

// schema returns what `providers schema -json` prints for a provider with
// these data sources and resources.
func schema(t *testing.T, dataSources, resources []string) string {
	t.Helper()
	blocks := func(names []string) map[string]any {
		found := map[string]any{}
		for _, name := range names {
			found[name] = map[string]any{}
		}
		return found
	}
	content, err := json.Marshal(map[string]any{"provider_schemas": map[string]any{
		"registry.example.org/jamalshahverdiev/mlflow": map[string]any{
			"data_source_schemas": blocks(dataSources), "resource_schemas": blocks(resources),
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// cliStandIn writes stand-ins for both CLIs that write down the
// configuration they were given and answer as if they had installed the
// provider. The first inits fail, as many as failing says, each with the
// words of failedInit. Without a schema the provider that was installed does
// not start.
func cliStandIn(t *testing.T, bin, installed, schema string, failing int) {
	t.Helper()
	writeFile(t, filepath.Join(bin, "schema.json"), schema)
	for _, cli := range []string{"terraform", "tofu"} {
		fakeTool(t, bin, cli, `case "$1" in
init)
  { echo "`+cli+` $*"; cat main.tf "$TF_CLI_CONFIG_FILE"; ls -A | sed 's/^/holds /'; env | sed 's/^/env /'; } >> "`+bin+`/cli.log"
  echo init >> "`+bin+`/inits"
  number="$(wc -l < "`+bin+`/inits")"
  if [ "$number" -le `+strconv.Itoa(failing)+` ]; then
    echo "Error: no available releases match the given constraints (init $number)" >&2
    exit 1
  fi
  echo "`+installed+`"
  ;;
providers)
  [ -s "`+bin+`/schema.json" ] || { echo "Error: Failed to load plugin schemas" >&2; exit 1; }
  cat "`+bin+`/schema.json"
  ;;
esac`)
	}
}

// failedInit returns what the stand-in for a CLI prints when its init of
// that number fails. The number is how a test tells which init a script
// showed.
func failedInit(number int) string {
	return "Error: no available releases match the given constraints (init " + strconv.Itoa(number) + ")"
}

// written returns what a stand-in wrote into a file of its directory, and
// nothing when it never wrote there.
func written(t *testing.T, bin, name string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(bin, name))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return string(content)
}

// initsOf returns how often the stand-ins of cliStandIn were told to init.
func initsOf(t *testing.T, bin string) int {
	t.Helper()
	return strings.Count(written(t, bin, "inits"), "\n")
}

// sleepStandIn writes a stand-in for sleep that writes down how long it was
// told to wait, a line for each call, and does not wait.
func sleepStandIn(t *testing.T, bin string) {
	t.Helper()
	fakeTool(t, bin, "sleep", `echo "$1" >> "`+bin+`/slept"`)
}

const (
	signedInstall   = "- Installed jamalshahverdiev/mlflow v0.1.0-rc.1 (self-signed, key ID 0123456789ABCDEF)"
	unsignedInstall = "- Installed jamalshahverdiev/mlflow v0.1.0-rc.1. Signature validation was skipped"
	// notInstalled is the exit status of hack/check-install.sh for an init
	// that failed, which is the one failure hack/verify-release.sh tries again.
	notInstalled = 3
)

// TestCheckInstall: what counts as installed, that nothing of the machine
// answers for the registry, and that the exit status tells an init that
// failed from everything that is wrong after one that worked.
func TestCheckInstall(t *testing.T) {
	t.Parallel()
	dataSources, resources := registered(t)
	all := schema(t, dataSources, resources)
	tests := []struct {
		name, installed, schema, mirror, want string
		failing, status                       int
	}{
		{name: "from the registry", installed: signedInstall, schema: all},
		{name: "from a mirror, which has no signature", installed: unsignedInstall, schema: all, mirror: "/srv/mirror"},
		{name: "a registry without the key", installed: unsignedInstall, schema: all, want: "without checking a signature", status: 1},
		{
			name: "a provider that lost a resource", installed: signedInstall, status: 1,
			schema: schema(t, dataSources, resources[1:]), want: "0.1.0-rc.1 has the resources",
		},
		{
			name: "a provider without data sources", installed: signedInstall, status: 1,
			schema: schema(t, nil, resources), want: "0.1.0-rc.1 has the data sources\n(none)",
		},
		{
			name: "a provider that does not start", installed: signedInstall, status: 1,
			want: "Error: Failed to load plugin schemas\ninstall: terraform could not start jamalshahverdiev/mlflow 0.1.0-rc.1\n",
		},
		{
			name: "an init that fails", installed: signedInstall, schema: all, failing: 1, status: notInstalled,
			want: failedInit(1) + "\ninstall: terraform init did not install jamalshahverdiev/mlflow 0.1.0-rc.1\n",
		},
		{
			name: "an init that fails with a mirror", installed: unsignedInstall, schema: all, mirror: "/srv/mirror",
			failing: 1, status: notInstalled, want: failedInit(1) + "\ninstall: terraform init did not install",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bin := t.TempDir()
			cliStandIn(t, bin, tc.installed, tc.schema, tc.failing)
			sleepStandIn(t, bin)
			args := []string{"terraform", "0.1.0-rc.1"}
			if tc.mirror != "" {
				args = append(args, tc.mirror)
			}
			output, status := script(t, root, bin, "hack/check-install.sh",
				[]string{"TF_PLUGIN_CACHE_DIR=/cache", "TF_CLI_CONFIG_FILE=/home/me/.terraformrc"}, args...)
			if status != tc.status || !strings.Contains(output, tc.want) {
				t.Errorf("status %d, output\n%s\nwant the status %d and %q", status, output, tc.status, tc.want)
			}
			// Whoever waits for a registry is the caller: the script installs once.
			if inits, slept := initsOf(t, bin), written(t, bin, "slept"); inits != 1 || slept != "" {
				t.Errorf("the script ran init %d times and waited %q between them, want one init and no wait", inits, slept)
			}
			log := readFile(t, filepath.Join(bin, "cli.log"))
			for _, line := range []string{`source  = "jamalshahverdiev/mlflow"`, `version = "0.1.0-rc.1"`, "holds main.tf\nenv "} {
				if !strings.Contains(log, line) {
					t.Errorf("the CLI was started without %q:\n%s", line, log)
				}
			}
			if direct := strings.Contains(log, "direct {}"); direct == (tc.mirror != "") ||
				strings.Contains(log, `path = "`+tc.mirror+`"`) == direct {
				t.Errorf("with the mirror %q the CLI installs from\n%s", tc.mirror, log)
			}
			if strings.Contains(log, "/cache") || strings.Contains(log, "/home/me") {
				t.Errorf("the CLI sees the configuration of the machine:\n%s", log)
			}
		})
	}

	// Neither is an init that failed: a caller that tries such an init again
	// would wait for a command line to change.
	for name, call := range map[string]struct {
		args   []string
		status int
	}{
		"a wrong usage":           {args: []string{"terraform"}, status: 2},
		"a CLI that is not there": {args: []string{"a-cli-nobody-has", "0.1.0-rc.1"}, status: 1},
	} {
		if output, status := script(t, root, t.TempDir(), "hack/check-install.sh", nil, call.args...); status != call.status {
			t.Errorf("%s: status %d, want %d:\n%s", name, status, call.status, output)
		}
	}
}

// TestTryOfTheArchivesIsFinal: hack/archives.sh installs from a mirror that
// it made of the archives. Nothing is on its way there, so an init that fails
// is not tried again.
func TestTryOfTheArchivesIsFinal(t *testing.T) {
	t.Parallel()
	const version = "0.1.0-rc.1"
	dataSources, resources := registered(t)
	for name, failing := range map[string]int{"an init that installs": 0, "an init that fails": 1} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tree := releaseTree(t, preamble)
			writeFiles(t, filepath.Join(tree, "dist"), builtFiles(t, version))
			// The script holds what was installed to the examples of its tree.
			for _, name := range dataSources {
				writeFile(t, filepath.Join(tree, "examples/data-sources", name, "data-source.tf"), "")
			}
			for _, name := range resources {
				writeFile(t, filepath.Join(tree, "examples/resources", name, "resource.tf"), "")
			}
			bin := t.TempDir()
			fakeTool(t, bin, "uname", "echo Linux x86_64")
			cliStandIn(t, bin, unsignedInstall, schema(t, dataSources, resources), failing)
			sleepStandIn(t, bin)
			output, status := script(t, tree, bin, "hack/archives.sh", nil, "try", "terraform")
			want := "terraform installed and started jamalshahverdiev/mlflow " + version
			if failing > 0 {
				want = failedInit(1) + "\ninstall: terraform init did not install jamalshahverdiev/mlflow " + version
			}
			if (status == 0) != (failing == 0) || !strings.Contains(output, "checksums that fit") || !strings.Contains(output, want) {
				t.Errorf("status %d, output\n%s\nwant the archives checked and %q", status, output, want)
			}
			if inits, slept := initsOf(t, bin), written(t, bin, "slept"); inits != 1 || slept != "" {
				t.Errorf("the script ran init %d times and waited %q between them, want one init and no wait", inits, slept)
			}
			if log := written(t, bin, "cli.log"); !strings.Contains(log, "filesystem_mirror") || strings.Contains(log, "direct {}") {
				t.Errorf("the CLI was not told to install from the mirror alone:\n%s", log)
			}
		})
	}
}

// publication is one run of hack/publish-release.sh with stand-ins for git,
// gpg, goreleaser and gh, so that nothing is signed, built or published and
// everything the script decides is visible.
type publication struct {
	tag string
	// public changes the files of a release that is public already; nil means
	// there is none.
	public func(files map[string]string)
	// draft changes the files goreleaser leaves in the draft, and built those
	// it leaves in dist/ after it uploaded them.
	draft, built func(files map[string]string)
	// git is the stand-in for git, when it is not cleanGit.
	git string
	// key is the line gpg prints for the key, and failing the gpg command
	// that fails.
	key, failing string
	// unconfirmed makes the last call to GitHub fail.
	unconfirmed bool
	env         map[string]string
	args        []string
}

const rsaKey = "sec:u:4096:1:0123456789ABCDEF:1700000000:::u:::scESC:::+:::23::0:"

// assetsOf returns the files of a release as the API describes them. The
// checksum file has the id 42.
func assetsOf(files map[string]string) []map[string]any {
	assets := make([]map[string]any, 0, len(files))
	for name, content := range files {
		id := 100 + len(assets)
		if strings.HasSuffix(name, "_SHA256SUMS") {
			id = 42
		}
		assets = append(assets, map[string]any{
			"id": id, "name": name, "digest": "sha256:" + sha256Of(content), "state": "uploaded",
		})
	}
	return assets
}

func releaseLine(t *testing.T, id int, tag string, draft bool, assets []map[string]any) string {
	t.Helper()
	line, err := json.Marshal(map[string]any{
		"id": id, "tag_name": tag, "draft": draft, "html_url": "https://example.org/" + tag, "assets": assets,
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

// run returns the output of the script, its exit status and what the
// stand-ins wrote down.
func (p publication) run(t *testing.T) (output string, status int, log string) {
	t.Helper()
	version := strings.TrimPrefix(p.tag, "v")
	tree := releaseTree(t, preamble+"## Unreleased\n\n## "+p.tag+"\n\n- One.\n")
	git := p.git
	if git == "" {
		git = cleanGit
	}
	bin := gitStandIn(t, git)
	fakeTool(t, bin, "uname", "echo Linux x86_64")

	built := builtFiles(t, version)
	sums := built[providerName+"_"+version+"_SHA256SUMS"]
	uploaded := maps.Clone(built)
	delete(uploaded, "metadata.json")
	uploaded[providerName+"_"+version+"_manifest.json"] = read(t, "terraform-registry-manifest.json")
	published := maps.Clone(uploaded)
	if p.built != nil {
		p.built(built)
	}
	writeFiles(t, filepath.Join(bin, "dist"), built)
	if p.draft != nil {
		p.draft(uploaded)
	}
	writeFile(t, filepath.Join(bin, "draft"), releaseLine(t, 7, p.tag, true, assetsOf(uploaded)))

	// What GitHub has before the run: other releases, and the one of the tag
	// when it is public.
	before := releaseLine(t, 1, "v0.0.1", false, nil) + releaseLine(t, 2, "v0.0.2", true, nil)
	if p.public != nil {
		p.public(published)
		before += releaseLine(t, 3, p.tag, false, assetsOf(published))
		writeFile(t, filepath.Join(bin, "asset"), published[providerName+"_"+version+"_SHA256SUMS"])
	}
	writeFile(t, filepath.Join(bin, "releases"), before)

	fakeTool(t, bin, "gh", `echo "gh $*" >> "`+bin+`/log"
case "$*" in
*--paginate*) cat "`+bin+`/releases" ;;
*"Accept: application/octet-stream repos/owner/name/releases/assets/42") cat "`+bin+`/asset" ;;
*PATCH*)
  for argument; do case "$argument" in body=@*) sed 's/^/notes /' "${argument#body=@}" >> "`+bin+`/log" ;; esac; done
  `+map[bool]string{true: "exit 1", false: "echo https://example.org/published"}[p.unconfirmed]+` ;;
esac`)
	key := p.key
	if key == "" {
		key = rsaKey
	}
	writeFile(t, filepath.Join(bin, "keys"), key+"\nfpr:::::::::0123456789ABCDEF0123456789ABCDEF01234567:\n")
	failing := p.failing
	if failing == "" {
		failing = "nothing"
	}
	fakeTool(t, bin, "gpg", `echo "gpg $*" >> "`+bin+`/log"
case "$*" in
*`+failing+`*) exit 2 ;;
*--list-secret-keys*) cat "`+bin+`/keys" ;;
esac`)
	fakeTool(t, bin, "gpgconf", "")
	fakeTool(t, bin, "goreleaser", `echo "goreleaser $* for $GORELEASER_CURRENT_TAG" >> "`+bin+`/log"
env | grep -E '^(GPG_PRIVATE_KEY|PASSPHRASE)=' >> "`+bin+`/log"
cp -r "`+bin+`/dist" .
cat "`+bin+`/draft" >> "`+bin+`/releases"`)

	env := map[string]string{
		"GORELEASER": filepath.Join(bin, "goreleaser"), "GPG_PRIVATE_KEY": "the private key", "PASSPHRASE": "the passphrase",
		"GITHUB_REPOSITORY": "owner/name", "GITHUB_TOKEN": "token",
		"CHECKED_SUMS": sha256Of(sums),
	}
	maps.Copy(env, p.env)
	variables := make([]string, 0, len(env))
	for name, value := range env {
		variables = append(variables, name+"="+value)
	}
	output, status = script(t, tree, bin, "hack/publish-release.sh", variables, append(p.args, p.tag)...)
	if content, err := os.ReadFile(filepath.Join(bin, "log")); err == nil {
		log = string(content)
	}
	return output, status, log
}

// TestPublishMakesTheDraftPublic: the one step that cannot be taken back is
// the last one, and the secrets do not reach goreleaser.
func TestPublishMakesTheDraftPublic(t *testing.T) {
	t.Parallel()
	for tag, latest := range map[string]string{"v0.1.0-rc.1": "false", "v0.1.0": "true"} {
		output, status, log := publication{tag: tag}.run(t)
		if status != 0 || !strings.Contains(output, tag+" is public: https://example.org/published") {
			t.Fatalf("%s: status %d\n%s", tag, status, output)
		}
		lines := strings.Split(strings.TrimSpace(log), "\n")
		last := lines[len(lines)-2]
		if !strings.HasPrefix(last, "gh api --method PATCH repos/owner/name/releases/7 --field draft=false "+
			"--raw-field make_latest="+latest+" ") || lines[len(lines)-1] != "notes - One." {
			t.Errorf("%s: the run ends with %q, want the draft made public with its notes", tag, lines[len(lines)-2:])
		}
		if strings.Count(log, "PATCH") != 1 || !strings.Contains(log, "goreleaser release --clean for "+tag+"\n") {
			t.Errorf("%s: the script called\n%s", tag, log)
		}
		if strings.Contains(log, "the passphrase") || strings.Contains(log, "the private key") ||
			strings.Contains(output, "the passphrase") || strings.Contains(output, "the private key") {
			t.Errorf("%s: a secret reached a command line, goreleaser or the log of the job:\n%s\n%s", tag, log, output)
		}
	}
}

// TestPublishDryRun: everything up to the upload, and not one question to
// GitHub.
func TestPublishDryRun(t *testing.T) {
	t.Parallel()
	output, status, log := publication{
		tag: "v0.1.0-rc.1", args: []string{"--dry-run"},
		env: map[string]string{"GITHUB_REPOSITORY": "", "GITHUB_TOKEN": "", "CHECKED_SUMS": ""},
	}.run(t)
	if status != 0 || !strings.Contains(output, "nothing was uploaded") {
		t.Errorf("status %d\n%s", status, output)
	}
	if strings.Contains(log, "gh ") || !strings.Contains(log, "goreleaser release --clean --skip=publish for v0.1.0-rc.1\n") {
		t.Errorf("a dry run called\n%s", log)
	}
}

// TestPublishRefuses: nothing becomes public when anything is not as it was
// checked, and a release that is public is not touched.
func TestPublishRefuses(t *testing.T) {
	t.Parallel()
	const tag, sums = "v0.1.0-rc.1", providerName + "_0.1.0-rc.1_SHA256SUMS"
	const archive = providerName + "_0.1.0-rc.1_linux_amd64.zip"
	tests := []struct {
		name string
		with publication
		want string
		// ends is true when the run ends well.
		ends bool
		// built is true when goreleaser ran.
		built bool
	}{
		{name: "no key", with: publication{env: map[string]string{"GPG_PRIVATE_KEY": ""}}, want: "GPG_PRIVATE_KEY or PASSPHRASE is empty"},
		{name: "no passphrase", with: publication{env: map[string]string{"PASSPHRASE": ""}}, want: "GPG_PRIVATE_KEY or PASSPHRASE is empty"},
		{name: "nothing was checked", with: publication{env: map[string]string{"CHECKED_SUMS": ""}}, want: "CHECKED_SUMS"},
		{name: "not a key", with: publication{failing: "--import"}, want: "not a private key gpg can import"},
		{name: "a wrong passphrase", with: publication{failing: "trial.sig"}, want: "cannot sign"},
		{
			name: "an elliptic curve", want: "has to be RSA",
			with: publication{key: strings.Replace(rsaKey, ":4096:1:", ":255:22:", 1)},
		},
		{name: "a short key", with: publication{key: strings.Replace(rsaKey, ":4096:", ":2048:", 1)}, want: "at least 4096 bits"},
		{name: "two keys", with: publication{key: rsaKey + "\n" + rsaKey}, want: "has to hold one key"},
		{
			// The signature of every run is another one.
			name: "public and complete", want: "public already and complete", ends: true,
			with: publication{public: func(files map[string]string) { files[sums+".sig"] = "another signature" }},
		},
		{
			name: "public without its checksums", want: "release the next version",
			with: publication{public: func(files map[string]string) { delete(files, sums) }},
		},
		{
			name: "public without an archive", want: "release the next version",
			with: publication{public: func(files map[string]string) { delete(files, archive) }},
		},
		{
			name: "public with another archive", want: "release the next version",
			with: publication{public: func(files map[string]string) { files[archive] = "replaced" }},
		},
		{
			name: "public with another manifest", want: "release the next version",
			with: publication{public: func(files map[string]string) { files[providerName+"_0.1.0-rc.1_manifest.json"] = "{}" }},
		},
		{
			name: "public without a signature the registries find", want: "release the next version",
			with: publication{public: func(files map[string]string) {
				files[sums+".asc"] = files[sums+".sig"]
				delete(files, sums+".sig")
			}},
		},
		{
			name: "public with a file too many", want: "release the next version",
			with: publication{public: func(files map[string]string) { files["notes.txt"] = "more" }},
		},
		{
			name: "public and built from something else", want: "release the next version",
			with: publication{public: func(files map[string]string) {
				files[archive] = "another build"
				files[sums] = strings.Replace(files[sums], "  "+archive, "0  "+archive, 1)
			}},
		},
		{
			// A run can be approved weeks after its checks.
			name: "a tree that is not the tag", want: " M main.go",
			with: publication{git: strings.Replace(cleanGit, "status) ;;", "status) echo ' M main.go' ;;", 1)},
		},
		{
			name: "a tag beside main", want: "not part of main",
			with: publication{git: strings.Replace(cleanGit, "merge-base) ;;", "merge-base) exit 1 ;;", 1)},
		},
		{
			name: "an archive that was not built", want: "the archives in dist/", built: true,
			with: publication{built: func(files map[string]string) { delete(files, archive) }},
		},
		{
			name: "other archives than those that were tried", with: publication{env: map[string]string{"CHECKED_SUMS": "0"}},
			want: "not the ones that were tried", built: true,
		},
		{name: "a signature of another key", with: publication{failing: "--verify"}, want: "the signature of the checksums", built: true},
		{
			name: "a file is missing in the draft", want: "does not have the files that were built", built: true,
			with: publication{draft: func(files map[string]string) { delete(files, sums+".sig") }},
		},
		{
			name: "a file of the draft is another one", want: "does not have the files that were built", built: true,
			with: publication{draft: func(files map[string]string) {
				files[archive] = "cut off"
			}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.with.tag = tag
			output, status, log := tc.with.run(t)
			if (status == 0) != tc.ends || !strings.Contains(output, tc.want) {
				t.Errorf("status %d, output\n%s\nwant %q", status, output, tc.want)
			}
			if strings.Contains(log, "PATCH") {
				t.Errorf("the release was made public or changed:\n%s", log)
			}
			if built := strings.Contains(log, "goreleaser release"); built != tc.built {
				t.Errorf("goreleaser ran: %t, want %t", built, tc.built)
			}
		})
	}

	t.Run("no confirmation", func(t *testing.T) {
		t.Parallel()
		output, status, _ := publication{tag: tag, unconfirmed: true}.run(t)
		if status == 0 || !strings.Contains(output, "Start the job again") {
			t.Errorf("status %d, output\n%s", status, output)
		}
	})
}

// registry is a stand-in for a registry that answers the first requests for
// the list of versions with the first answers, and the last one from then on.
// It offers the package of a version at once.
func registry(t *testing.T, answers ...string) (address string, asked *atomic.Int32) {
	t.Helper()
	return registryWithPackagesAfter(t, 0, answers...)
}

// registryWithPackagesAfter is a registry that answers the first questions for
// the package of a version with a 404, as one does that lists a version
// before it offers its packages. It takes a question only as both CLIs send
// it, and compresses its lists, as a registry does for them.
func registryWithPackagesAfter(t *testing.T, refused int32, answers ...string) (address string, asked *atomic.Int32) {
	t.Helper()
	asked = new(atomic.Int32)
	var packages atomic.Int32
	const provider = "/v1/providers/jamalshahverdiev/mlflow/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version, isPackage := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, provider), "/download/linux/amd64")
		if encoding := r.Header.Values("Accept-Encoding"); !slices.Equal(encoding, []string{"gzip"}) {
			t.Errorf("the registry was asked %s with Accept-Encoding %q, and the CLIs ask with gzip alone: "+
				"a registry may keep another copy of its answer for another request", r.URL.Path, encoding)
		}
		switch {
		case r.Method != http.MethodGet || !strings.HasPrefix(r.URL.Path, provider):
			t.Errorf("the registry was asked %s %s", r.Method, r.URL.Path)
		case isPackage && version != "" && !strings.Contains(version, "/"):
			if packages.Add(1) <= refused {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte("{}"))
			return
		case r.URL.Path != provider+"versions":
			t.Errorf("the registry was asked %s %s", r.Method, r.URL.Path)
		}
		switch answer := answers[min(int(asked.Add(1)), len(answers))-1]; answer {
		case "404":
			http.NotFound(w, r)
		case "503":
			http.Error(w, "later", http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Encoding", "gzip")
			compressed := gzip.NewWriter(w)
			_, _ = compressed.Write([]byte(answer))
			_ = compressed.Close()
		}
	}))
	t.Cleanup(server.Close)
	return server.URL, asked
}

// versionList returns the answer of a registry that lists the versions.
func versionList(t *testing.T, protocol string, platforms []string, versions ...string) string {
	t.Helper()
	built := make([]map[string]string, 0, len(platforms))
	for _, platform := range platforms {
		system, arch, _ := strings.Cut(platform, "_")
		built = append(built, map[string]string{"os": system, "arch": arch})
	}
	list := make([]map[string]any, 0, len(versions))
	for _, version := range versions {
		list = append(list, map[string]any{"version": version, "protocols": []string{protocol}, "platforms": built})
	}
	content, err := json.Marshal(map[string]any{"versions": list})
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// uninstalled is the heading of RELEASING.md that hack/verify-release.sh names
// for a version that a registry lists and the CLI never installed.
const uninstalled = "A registry lists a version and the CLI does not install it"

// TestVerifyRelease runs hack/verify-release.sh against a local server. The
// stand-in for sleep writes down how long it was told to wait and does not
// wait. An init is tried four times here.
func TestVerifyRelease(t *testing.T) {
	t.Parallel()
	const version = "0.1.0-rc.1"
	all := platforms(t)
	listed := versionList(t, "6.0", all, "0.0.9", version)
	other := versionList(t, "6.0", all, "0.0.9", "0.1.0")
	dataSources, resources := registered(t)
	everything := schema(t, dataSources, resources)
	const try = " init did not install jamalshahverdiev/mlflow 0.1.0-rc.1, try "
	const incomplete = "lists jamalshahverdiev/mlflow 0.1.0-rc.1, and not as this tree builds it"
	tests := []struct {
		name, cli string
		answers   []string
		// refused is how often the registry answers the question for the
		// package of the version with a 404.
		refused int32
		// installed and schema are what the CLI answers after an init that
		// worked, when that is not a signed install of everything.
		installed, schema string
		// unstarted is a provider that was installed and does not start.
		unstarted bool
		// interval is what the script is told to wait, when that is not what
		// it waits by default.
		interval int
		// failing is how many of the first inits fail.
		failing int
		// want is in the output, each of once exactly once, and nothing of
		// without.
		want, once, without []string
		fails               bool
		// asked is how often the registry was asked for its list, and inits
		// how often the CLI was told to install.
		asked int32
		inits int
	}{
		{
			name: "there at once", cli: "terraform", answers: []string{listed}, asked: 1, inits: 1,
			want: []string{"lists jamalshahverdiev/mlflow 0.1.0-rc.1", "installed and started"}, without: []string{try},
		},
		{
			name: "there after a while", cli: "tofu", answers: []string{"404", "503", "<html>", other, listed}, asked: 5, inits: 1,
			want: []string{"waiting for jamalshahverdiev/mlflow 0.1.0-rc.1 in the OpenTofu registry", "installed and started"},
		},
		{
			name: "listed before its packages", cli: "tofu", answers: []string{listed}, refused: 2, asked: 3, inits: 1,
			want: []string{"(the version in its list, and no package of it yet (HTTP 404))", "installed and started"},
		},
		{
			name: "the packages never come", cli: "tofu", answers: []string{listed}, refused: 100, fails: true, asked: 6,
			want: []string{
				"after 6 questions", "The OpenTofu registry lists jamalshahverdiev/mlflow 0.1.0-rc.1 and does not offer its\npackages yet",
				"keeps an answer for 20 minutes", "Never move or reuse the tag",
			},
		},
		{
			// What is known of the cache of one registry is not said of the other.
			name: "the packages of Terraform never come", cli: "terraform", answers: []string{listed}, refused: 100, fails: true, asked: 6,
			want: []string{
				"the Terraform Registry does not list", "The last answer: the version in its list, and no package of it yet (HTTP 404).",
				"The registry lists jamalshahverdiev/mlflow 0.1.0-rc.1 and does not offer its packages yet", "Never move or reuse the tag",
			},
			without: []string{"OpenTofu", "20 minutes"},
		},
		{
			name: "Terraform never learns of it", cli: "terraform", answers: []string{other}, fails: true, asked: 6,
			want: []string{"after 6 questions", "Resync", "terraform-registry@hashicorp.com", "Never move or reuse the tag v0.1.0-rc.1"},
		},
		{
			name: "Terraform does not know the provider", cli: "terraform", answers: []string{"404"}, fails: true, asked: 6,
			want: []string{"Publish > Provider", "Never move or reuse the tag"},
		},
		{
			name: "OpenTofu never learns of it", cli: "tofu", answers: []string{other}, fails: true, asked: 6,
			want: []string{"Start this check again in a few hours", "Never move or reuse the tag"},
		},
		{
			name: "OpenTofu does not know the provider", cli: "tofu", answers: []string{"404"}, fails: true, asked: 6,
			want: []string{"Submit new Provider", "Never move or reuse the tag"},
		},
		{
			name: "the registry is down", cli: "terraform", answers: []string{"503"}, fails: true, asked: 6,
			want: []string{"The last answer: HTTP 503"},
		},
		{
			// Waited for like a version that is missing, and then said for
			// what it is: a release that the registry read in part, or one
			// that lacks something for good.
			name: "without the manifest", cli: "terraform", answers: []string{versionList(t, "5.0", all, version)}, fails: true, asked: 6,
			want: []string{`"protocols":["5.0"]`, incomplete, "/releases/tag/v0.1.0-rc.1", "release the\nnext version", "Never move or reuse the tag"},
		},
		{
			name: "without a platform", cli: "tofu", answers: []string{versionList(t, "6.0", all[1:], version)}, fails: true, asked: 6,
			want: []string{"and not with", incomplete, "Start this check\nagain", "Never move or reuse the tag"},
		},
		{
			// The registry is not asked again: it has the version, and the
			// CLI is what was told otherwise.
			name: "an init that fails twice", cli: "terraform", answers: []string{listed}, failing: 2, asked: 1, inits: 3,
			want: []string{"installed and started"},
			once: []string{
				"lists jamalshahverdiev/mlflow 0.1.0-rc.1", "verify: terraform" + try + "1 of 4. The next one is in 30 seconds.\n",
				"verify: terraform" + try + "2 of 4. The next one is in 30 seconds.\n",
			},
			without: []string{try + "3", "Error:", "install: terraform init did not install", "Start this check again", "Never move or reuse"},
		},
		{
			// With another interval, which both waits are told.
			name: "an init that fails after a wait for the version", cli: "tofu", answers: []string{other, listed}, refused: 1,
			failing: 1, asked: 3, inits: 2, interval: 7,
			want: []string{"installed and started"}, once: []string{"verify: tofu" + try + "1 of 4. The next one is in 7 seconds.\n"},
			without: []string{"Error:", "30 seconds"},
		},
		{
			name: "Terraform never installs it", cli: "terraform", answers: []string{listed}, failing: 100, fails: true, asked: 1, inits: 4,
			want: []string{
				try + "3 of 4.", "This script asks as\nthe CLI does, for the copy that the CLI is given",
				"Start this check again. Where the init then fails as it did now, RELEASING.md\n" +
					"has what is left to do, under\n\"" + uninstalled + "\".",
				"Never move or reuse the tag v0.1.0-rc.1",
			},
			once: []string{
				"Error:", failedInit(4) + "\ninstall: terraform init did not install jamalshahverdiev/mlflow 0.1.0-rc.1\n" +
					"verify: terraform init did not install jamalshahverdiev/mlflow 0.1.0-rc.1 in 4 tries, 30 seconds apart, " +
					"although the Terraform Registry lists the version and offers its package.",
			},
			without: []string{try + "4", "installed and started"},
		},
		{
			name: "OpenTofu never installs it", cli: "tofu", answers: []string{listed}, failing: 100, fails: true, asked: 1, inits: 4,
			want: []string{
				"keeps every answer for 20\nminutes", "Start this check again", `"` + uninstalled + `".`, "Never move or reuse the tag",
				"in 4 tries, 30 seconds apart, although the OpenTofu registry lists the version",
			},
			once:    []string{"Error:", failedInit(4)},
			without: []string{"Terraform Registry"},
		},
		{
			// What an init that worked leaves is no matter of time.
			name: "installed without a signature", cli: "tofu", answers: []string{listed}, installed: unsignedInstall,
			fails: true, asked: 1, inits: 1,
			want: []string{"without checking a signature"}, without: []string{try, "Start this check again"},
		},
		{
			name: "installed with another schema", cli: "terraform", answers: []string{listed},
			schema: schema(t, dataSources, resources[1:]), fails: true, asked: 1, inits: 1,
			want: []string{"0.1.0-rc.1 has the resources"}, without: []string{try, "Start this check again"},
		},
		{
			name: "installed and not started", cli: "tofu", answers: []string{listed}, unstarted: true, fails: true, asked: 1, inits: 1,
			want:    []string{"Error: Failed to load plugin schemas\ninstall: tofu could not start jamalshahverdiev/mlflow 0.1.0-rc.1\n"},
			without: []string{try, "Start this check again"},
		},
		{
			name: "installed without a signature after an init that failed", cli: "terraform", answers: []string{listed},
			installed: unsignedInstall, failing: 1, fails: true, asked: 1, inits: 2,
			want: []string{"without checking a signature"}, once: []string{try}, without: []string{"Error:", "Start this check again"},
		},
	}
	if !strings.Contains(read(t, "RELEASING.md"), "\n### "+uninstalled+"\n") {
		t.Errorf("RELEASING.md has no heading %q, which the script sends its reader to", uninstalled)
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bin := t.TempDir()
			installed, answered := signedInstall, everything
			if tc.installed != "" {
				installed = tc.installed
			}
			if tc.schema != "" {
				answered = tc.schema
			}
			if tc.unstarted {
				answered = ""
			}
			cliStandIn(t, bin, installed, answered, tc.failing)
			sleepStandIn(t, bin)
			address, asked := registryWithPackagesAfter(t, tc.refused, tc.answers...)
			env := []string{"TERRAFORM_REGISTRY=" + address, "TOFU_REGISTRY=" + address, "VERIFY_ATTEMPTS=6", "VERIFY_INSTALL_ATTEMPTS=4"}
			interval := 30
			if tc.interval != 0 {
				interval = tc.interval
				env = append(env, "VERIFY_INTERVAL="+strconv.Itoa(interval))
			}
			output, status := script(t, root, bin, "hack/verify-release.sh", env, "v"+version, tc.cli)
			if (status != 0) != tc.fails {
				t.Errorf("status %d, want a failure: %t", status, tc.fails)
			}
			for _, want := range tc.want {
				if !strings.Contains(output, want) {
					t.Errorf("the output has no %q:\n%s", want, output)
				}
			}
			for _, once := range tc.once {
				if count := strings.Count(output, once); count != 1 {
					t.Errorf("the output has %q %d times, want once:\n%s", once, count, output)
				}
			}
			for _, without := range tc.without {
				if strings.Contains(output, without) {
					t.Errorf("the output has %q:\n%s", without, output)
				}
			}
			if got := asked.Load(); got != tc.asked {
				t.Errorf("the registry was asked %d times, want %d", got, tc.asked)
			}
			if got := initsOf(t, bin); got != tc.inits {
				t.Errorf("the CLI was told to install %d times, want %d", got, tc.inits)
			}
			// A wait between two questions and between two tries, and none
			// after the last of either.
			waits := int(tc.asked) - 1 + max(tc.inits-1, 0)
			if slept, want := written(t, bin, "slept"), strings.Repeat(strconv.Itoa(interval)+"\n", waits); slept != want {
				t.Errorf("the script waited %q between its questions and its tries, want %q", slept, want)
			}
		})
	}
}

// TestVerifyReleaseLooksAtBothRegistries: without a CLI both are looked at,
// also when the first one does not have the release.
func TestVerifyReleaseLooksAtBothRegistries(t *testing.T) {
	t.Parallel()
	dataSources, resources := registered(t)
	bin := t.TempDir()
	cliStandIn(t, bin, signedInstall, schema(t, dataSources, resources), 0)
	sleepStandIn(t, bin)
	missing, _ := registry(t, "404")
	has, _ := registry(t, versionList(t, "6.0", platforms(t), "0.1.0-rc.1"))
	output, status := script(t, root, bin, "hack/verify-release.sh",
		[]string{"TERRAFORM_REGISTRY=" + missing, "TOFU_REGISTRY=" + has, "VERIFY_ATTEMPTS=1"}, "v0.1.0-rc.1")
	if status == 0 || !strings.Contains(output, "The Terraform Registry does not know") ||
		!strings.Contains(output, "tofu installed and started") {
		t.Errorf("status %d, output\n%s", status, output)
	}

	for _, args := range [][]string{nil, {"0.1.0"}, {"v0.1.0", "pulumi"}, {"v0.1.0$(id)"}, {"v0.1.0", "tofu", "more"}} {
		if output, status := script(t, root, bin, "hack/verify-release.sh", []string{"VERIFY_ATTEMPTS=1"}, args...); status == 0 {
			t.Errorf("verify-release.sh %q ended well:\n%s", args, output)
		}
	}

	// A number that is none is refused before anything is asked: as the bound
	// of the tries of an install it would let them go on until the timeout of
	// the job, which ends without the output of an init and without the way on.
	never, asked := registry(t, versionList(t, "6.0", platforms(t), "0.1.0-rc.1"))
	for _, variable := range []string{"VERIFY_INTERVAL", "VERIFY_ATTEMPTS", "VERIFY_INSTALL_ATTEMPTS"} {
		for _, value := range []string{"ten", "1O", "2.5", "0", "-1", " 3"} {
			output, status := script(t, root, bin, "hack/verify-release.sh",
				[]string{"TERRAFORM_REGISTRY=" + never, "TOFU_REGISTRY=" + never, variable + "=" + value}, "v0.1.0-rc.1")
			if want := "verify: " + variable + " is a whole number above zero, got '" + value + "'\n"; status == 0 || output != want {
				t.Errorf("%s=%q: status %d, output\n%s\nwant a failure with nothing but %q", variable, value, status, output, want)
			}
		}
	}
	if got := asked.Load(); got != 0 {
		t.Errorf("with a number that is none the registry was asked %d times, want no question", got)
	}
}

// TestVerifyReleaseFitsItsJobs: what hack/verify-release.sh waits by default
// is what the two jobs of the release workflow give it, less five minutes. A
// job that is cut off by its timeout fails without the last answer of the
// registry and without the way on. The header of the script and the steps of
// a release say the same numbers.
func TestVerifyReleaseFitsItsJobs(t *testing.T) {
	t.Parallel()
	text := read(t, "hack/verify-release.sh")
	defaults := map[string]int{}
	for _, match := range regexp.MustCompile(`(?m)^[A-Z_]+="\$\{(VERIFY_[A-Z_]+):-([0-9]+)\}"$`).FindAllStringSubmatch(text, -1) {
		value, err := strconv.Atoi(match[2])
		if err != nil {
			t.Fatal(err)
		}
		defaults[match[1]] = value
	}
	interval, questions, tries := defaults["VERIFY_INTERVAL"], defaults["VERIFY_ATTEMPTS"], defaults["VERIFY_INSTALL_ATTEMPTS"]
	if len(defaults) != 3 || interval < 1 || questions < 1 || tries < 1 {
		t.Fatalf("the defaults of the script are %v, want an interval, a number of questions and a number of tries", defaults)
	}
	// The script waits between two questions and between two tries, which
	// TestVerifyRelease holds it to.
	waiting, installing := (questions-1)*interval, (tries-1)*interval
	minutes := func(seconds int) int { return (seconds + 59) / 60 }

	// The defaults are the numbers of the jobs only while the workflow gives
	// the script no others, for a step, a job or all of them.
	if strings.Contains(read(t, releaseWorkflow), "VERIFY_") {
		t.Errorf("%s names a variable of hack/verify-release.sh: its jobs run with the defaults of the script, "+
			"which are what this test holds to their timeout", releaseWorkflow)
	}

	const spare = 5 * 60
	parsed := parseWorkflow(t, releaseWorkflow)
	timeout := parsed.Jobs["verify-terraform"].TimeoutMinutes
	for _, name := range []string{"verify-terraform", "verify-opentofu"} {
		job := parsed.Jobs[name]
		if job.TimeoutMinutes != timeout {
			t.Errorf("job %q has %d minutes and the other one %d: the script has one set of defaults for both", name, job.TimeoutMinutes, timeout)
		}
		if left := job.TimeoutMinutes*60 - waiting - installing; left < spare {
			t.Errorf("job %q has %d minutes, of which the script waits %d seconds for the version and %d for an install: "+
				"%d seconds are left, want %d at least", name, job.TimeoutMinutes, waiting, installing, left, spare)
		}
	}

	flat := func(text string) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(text, "\n#", "\n")), " ")
	}
	header, _, found := strings.Cut(text, "\nset -euo pipefail\n")
	if !found {
		t.Fatal("the script has no header that ends with its options")
	}
	for _, page := range []struct {
		name, text string
		sentences  []string
	}{
		{name: "the header of hack/verify-release.sh", text: header, sentences: []string{
			fmt.Sprintf("every VERIFY_INTERVAL seconds (%d), VERIFY_ATTEMPTS times (%d), which is a wait of up to %d minutes",
				interval, questions, minutes(waiting)),
			fmt.Sprintf("VERIFY_INSTALL_ATTEMPTS times in all (%d), which is up to %d minutes more", tries, minutes(installing)),
			fmt.Sprintf("%d minutes. The script sleeps %d times %d seconds between its questions and %d times %d seconds between "+
				"its tries, which is %d minutes. Of the %d that are left",
				timeout, questions-1, interval, tries-1, interval, minutes(waiting+installing), timeout-minutes(waiting+installing)),
		}},
		{name: "RELEASING.md", text: read(t, "RELEASING.md"), sentences: []string{
			fmt.Sprintf("wait for up to %d minutes for the version", minutes(waiting)),
			fmt.Sprintf("is tried again for up to %d minutes", minutes(installing)),
			fmt.Sprintf("every %d seconds and %d times in all", interval, tries),
		}},
	} {
		for _, sentence := range page.sentences {
			if !strings.Contains(flat(page.text), sentence) {
				t.Errorf("%s does not say %q, which is what the defaults of the script and the timeout of its jobs come to",
					page.name, sentence)
			}
		}
	}
}
