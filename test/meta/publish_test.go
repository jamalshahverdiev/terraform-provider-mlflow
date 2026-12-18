package meta

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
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
// provider.
func cliStandIn(t *testing.T, bin, installed, schema string) {
	t.Helper()
	writeFile(t, filepath.Join(bin, "schema.json"), schema)
	for _, cli := range []string{"terraform", "tofu"} {
		fakeTool(t, bin, cli, `case "$1" in
init)
  { echo "`+cli+` $*"; cat main.tf "$TF_CLI_CONFIG_FILE"; ls -A | sed 's/^/holds /'; env | sed 's/^/env /'; } >> "`+bin+`/cli.log"
  echo "`+installed+`"
  ;;
providers) cat "`+bin+`/schema.json" ;;
esac`)
	}
}

const signedInstall = "- Installed jamalshahverdiev/mlflow v0.1.0-rc.1 (self-signed, key ID 0123456789ABCDEF)"

// TestCheckInstall: what counts as installed, and that nothing of the
// machine answers for the registry.
func TestCheckInstall(t *testing.T) {
	t.Parallel()
	dataSources, resources := registered(t)
	all := schema(t, dataSources, resources)
	unsigned := "- Installed jamalshahverdiev/mlflow v0.1.0-rc.1. Signature validation was skipped"
	tests := []struct {
		name, installed, schema, mirror, want string
	}{
		{name: "from the registry", installed: signedInstall, schema: all},
		{name: "from a mirror, which has no signature", installed: unsigned, schema: all, mirror: "/srv/mirror"},
		{name: "a registry without the key", installed: unsigned, schema: all, want: "without checking a signature"},
		{
			name: "a provider that lost a resource", installed: signedInstall,
			schema: schema(t, dataSources, resources[1:]), want: "0.1.0-rc.1 has the resources",
		},
		{
			name: "a provider without data sources", installed: signedInstall,
			schema: schema(t, nil, resources), want: "0.1.0-rc.1 has the data sources\n(none)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bin := t.TempDir()
			cliStandIn(t, bin, tc.installed, tc.schema)
			args := []string{"terraform", "0.1.0-rc.1"}
			if tc.mirror != "" {
				args = append(args, tc.mirror)
			}
			output, status := script(t, root, bin, "hack/check-install.sh",
				[]string{"TF_PLUGIN_CACHE_DIR=/cache", "TF_CLI_CONFIG_FILE=/home/me/.terraformrc"}, args...)
			if (status == 0) != (tc.want == "") || !strings.Contains(output, tc.want) {
				t.Errorf("status %d, output\n%s\nwant %q", status, output, tc.want)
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
// before it offers its packages.
func registryWithPackagesAfter(t *testing.T, refused int32, answers ...string) (address string, asked *atomic.Int32) {
	t.Helper()
	asked = new(atomic.Int32)
	var packages atomic.Int32
	const provider = "/v1/providers/jamalshahverdiev/mlflow/"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		version, isPackage := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, provider), "/download/linux/amd64")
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
			_, _ = w.Write([]byte(answer))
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

// TestVerifyRelease runs hack/verify-release.sh against a local server. The
// stand-in for sleep writes down how long it was told to wait and does not
// wait.
func TestVerifyRelease(t *testing.T) {
	t.Parallel()
	const version = "0.1.0-rc.1"
	all := platforms(t)
	listed := versionList(t, "6.0", all, "0.0.9", version)
	other := versionList(t, "6.0", all, "0.0.9", "0.1.0")
	tests := []struct {
		name, cli string
		answers   []string
		// refused is how often the registry answers the question for the
		// package of the version with a 404.
		refused int32
		want    []string
		fails   bool
		asked   int32
	}{
		{name: "there at once", cli: "terraform", answers: []string{listed}, want: []string{"lists jamalshahverdiev/mlflow 0.1.0-rc.1", "installed and started"}, asked: 1},
		{
			name: "there after a while", cli: "tofu", answers: []string{"404", "503", "<html>", other, listed},
			want: []string{"waiting for jamalshahverdiev/mlflow 0.1.0-rc.1 in the OpenTofu registry", "installed and started"}, asked: 5,
		},
		{
			name: "listed before its packages", cli: "tofu", answers: []string{listed}, refused: 2, asked: 3,
			want: []string{"(the version in its list, and no package of it yet (HTTP 404))", "installed and started"},
		},
		{
			name: "the packages never come", cli: "tofu", answers: []string{listed}, refused: 100, fails: true, asked: 6,
			want: []string{"after 6 questions", "does not offer its packages yet", "Never move or reuse the tag"},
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
			name: "without the manifest", cli: "terraform", answers: []string{versionList(t, "5.0", all, version)}, fails: true, asked: 6,
			want: []string{`"protocols":["5.0"]`},
		},
		{
			name: "without a platform", cli: "terraform", answers: []string{versionList(t, "6.0", all[1:], version)}, fails: true, asked: 6,
			want: []string{"and not with"},
		},
	}
	dataSources, resources := registered(t)
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bin := t.TempDir()
			cliStandIn(t, bin, signedInstall, schema(t, dataSources, resources))
			fakeTool(t, bin, "sleep", `echo "$1" >> "`+bin+`/slept"`)
			address, asked := registryWithPackagesAfter(t, tc.refused, tc.answers...)
			output, status := script(t, root, bin, "hack/verify-release.sh",
				[]string{"TERRAFORM_REGISTRY=" + address, "TOFU_REGISTRY=" + address, "VERIFY_ATTEMPTS=6"}, "v"+version, tc.cli)
			if (status != 0) != tc.fails {
				t.Errorf("status %d, want a failure: %t", status, tc.fails)
			}
			for _, want := range tc.want {
				if !strings.Contains(output, want) {
					t.Errorf("the output has no %q:\n%s", want, output)
				}
			}
			if got := asked.Load(); got != tc.asked {
				t.Errorf("the registry was asked %d times, want %d", got, tc.asked)
			}
			var slept string
			if tc.asked > 1 {
				slept = readFile(t, filepath.Join(bin, "slept"))
			}
			if want := strings.Repeat("30\n", int(tc.asked)-1); slept != want {
				t.Errorf("the script waited %q between its questions, want %q", slept, want)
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
	cliStandIn(t, bin, signedInstall, schema(t, dataSources, resources))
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
}
