package meta

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// releaseTree copies the scripts of a release and what they read into a
// directory of its own, with the given changelog.
func releaseTree(t *testing.T, changelog string) string {
	t.Helper()
	dir := t.TempDir()
	files := slices.Concat([]string{"go.mod", "terraform-registry-manifest.json"}, walk(t, "hack"))
	for _, file := range files {
		writeFile(t, filepath.Join(dir, file), read(t, file))
		if isExecutable(file) {
			if err := os.Chmod(filepath.Join(dir, file), 0o755); err != nil {
				t.Fatal(err)
			}
		}
	}
	writeFile(t, filepath.Join(dir, "CHANGELOG.md"), changelog)
	writeFile(t, filepath.Join(dir, "README.md"), readmeOf(changelog))
	return dir
}

var releaseHeading = regexp.MustCompile(`(?m)^## v(\S+)$`)

// constraintOf returns the version constraint that belongs to a changelog:
// the newest full release and its patches, or the newest pre-release alone
// while there is nothing else. It is empty before the first release.
func constraintOf(changelog string) string {
	releases := releaseHeading.FindAllStringSubmatch(changelog, -1)
	for _, release := range releases {
		if !strings.Contains(release[1], "-") {
			return "~> " + release[1]
		}
	}
	if len(releases) == 0 {
		return ""
	}
	return releases[0][1]
}

const (
	unpublishedNote   = "> Nothing is published yet."
	unpublishedReadme = "# A provider\n\n" + unpublishedNote + " Until then\n> there is nothing.\n\n```terraform\n" +
		"      version = \"~> 0.1.0\"\n```\n\nMore.\n"
)

// readmeOf returns a README as the releases of a changelog leave it.
func readmeOf(changelog string) string {
	constraint := constraintOf(changelog)
	if constraint == "" {
		return unpublishedReadme
	}
	return "# A provider\n\n```terraform\n      version = \"" + constraint + "\"\n```\n\nMore.\n"
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	// Among these files are the scripts that releaseTree makes executable.
	if err := writeToRun(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// script runs a script of the tree with stand-ins from bin before the tools
// of the system on its PATH, and returns its output and its exit status.
func script(t *testing.T, tree, bin, name string, env []string, args ...string) (string, int) {
	t.Helper()
	path, err := filepath.Abs(filepath.Join(tree, name))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("bash", append([]string{path}, args...)...)
	// Not the tree: the scripts have to find it by themselves.
	command.Dir = t.TempDir()
	command.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}, env...)
	output, err := command.CombinedOutput()
	if err == nil {
		return string(output), 0
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("%s did not run: %v", name, err)
	}
	return string(output), exit.ExitCode()
}

// cleanGit is a stand-in for git in a tree without changes, whose tag is on
// the commit that is checked out and on main, and where nothing changed since
// the release was prepared.
const cleanGit = `case "$1" in
status) ;;
rev-parse) echo 0123456789abcdef ;;
merge-base) ;;
show-ref) exit 1 ;;
log) echo 0123456789abcdef ;;
diff) ;;
*) echo "the script called git $*" >&2; exit 64 ;;
esac`

// gitStandIn returns a directory for the PATH with that git.
func gitStandIn(t *testing.T, body string) string {
	t.Helper()
	bin := t.TempDir()
	fakeTool(t, bin, "git", body)
	return bin
}

const preamble = "# Changelog\n\nNewest first.\n\n"

// TestReleasePrepareWritesTheSection: what `make release-prepare` leaves in
// the changelog, and that the check of the release and its notes agree.
func TestReleasePrepareWritesTheSection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, tag, changelog, want, notes string
	}{
		{
			name: "the first pre-release", tag: "v0.1.0-rc.1",
			changelog: "## Unreleased\n\n- One.\n  - Part of one.\n- Two.\n",
			want:      "## Unreleased\n\n## v0.1.0-rc.1\n\n- One.\n  - Part of one.\n- Two.\n",
			notes:     "- One.\n  - Part of one.\n- Two.\n",
		},
		{
			name: "a second pre-release says what is new since the first", tag: "v0.1.0-rc.2",
			changelog: "## Unreleased\n\n- Fixed.\n\n## v0.1.0-rc.1\n\n- One.\n",
			want:      "## Unreleased\n\n## v0.1.0-rc.2\n\n- Fixed.\n\n## v0.1.0-rc.1\n\n- One.\n",
			notes:     "- Fixed.\n",
		},
		{
			name: "a full release with the changes of its pre-release and no other", tag: "v0.1.0",
			changelog: "## Unreleased\n\n## v0.1.0-rc.1\n\n- One.\n- Two.\n",
			want:      "## Unreleased\n\n## v0.1.0\n\n- One.\n- Two.\n",
			notes:     "- One.\n- Two.\n",
		},
		{
			name: "a full release takes in all that came after the last full one", tag: "v0.2.0",
			changelog: "## Unreleased\n\n- Last.\n\n## v0.2.0-rc.2\n\n- Fixed.\n\n## v0.2.0-rc.1\n\n- New.\n\n" +
				"## v0.1.0\n\n- One.\n\n## v0.0.1\n\n- Zero.\n",
			want:  "## Unreleased\n\n## v0.2.0\n\n- Last.\n- Fixed.\n- New.\n\n## v0.1.0\n\n- One.\n\n## v0.0.1\n\n- Zero.\n",
			notes: "- Last.\n- Fixed.\n- New.\n",
		},
		{
			name: "a pre-release leaves the full release before it alone", tag: "v0.2.0-beta.1",
			changelog: "## Unreleased\n\n### Upgrade notes\n\nRead this.\n\n- New.\n\n## v0.1.0\n\n- One.\n",
			want:      "## Unreleased\n\n## v0.2.0-beta.1\n\n### Upgrade notes\n\nRead this.\n\n- New.\n\n## v0.1.0\n\n- One.\n",
			notes:     "### Upgrade notes\n\nRead this.\n\n- New.\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree, bin := releaseTree(t, preamble+tc.changelog), gitStandIn(t, cleanGit)
			if output, status := script(t, tree, bin, "hack/release.sh", nil, "prepare", tc.tag); status != 0 {
				t.Fatalf("prepare %s: status %d\n%s", tc.tag, status, output)
			}
			if got := readFile(t, filepath.Join(tree, "CHANGELOG.md")); got != preamble+tc.want {
				t.Errorf("the changelog is\n%s\nwant\n%s", got, preamble+tc.want)
			}
			if got, want := readFile(t, filepath.Join(tree, "README.md")), readmeOf(tc.want); got != want {
				t.Errorf("the README is\n%s\nwant\n%s", got, want)
			}
			if output, status := script(t, tree, bin, "hack/release.sh", nil, "check", tc.tag); status != 0 {
				t.Errorf("the prepared tree is not the release %s: status %d\n%s", tc.tag, status, output)
			}
			if notes, status := script(t, tree, bin, "hack/release.sh", nil, "notes", tc.tag); status != 0 || notes != tc.notes {
				t.Errorf("the notes are (status %d)\n%s\nwant\n%s", status, notes, tc.notes)
			}
		})
	}
}

// TestReadmeSaysWhatIsReleased: what users copy from the README is a version
// that exists. Until the first release there is none, and the README says so;
// hack/release.sh changes both with the changelog. A release that was given
// up is reverted, which takes back both.
func TestReadmeSaysWhatIsReleased(t *testing.T) {
	t.Parallel()
	readme, constraint := read(t, "README.md"), constraintOf(read(t, "CHANGELOG.md"))
	if hasNote := strings.Contains(readme, unpublishedNote); hasNote != (constraint == "") {
		t.Errorf("README.md says that nothing is published yet: %t; the changelog has a release: %t", hasNote, constraint != "")
	}
	if constraint != "" && !strings.Contains(readme, `version = "`+constraint+`"`) {
		t.Errorf("README.md does not have the version constraint %q of the releases in the changelog", constraint)
	}
}

// TestReleasePrepareRunsOnThisTree: the changelog and the README of the
// repository are ones the script can read. Two releases in a row, as the
// first two will be.
func TestReleasePrepareRunsOnThisTree(t *testing.T) {
	t.Parallel()
	changelog := strings.Replace(read(t, "CHANGELOG.md"), "## Unreleased\n", "## Unreleased\n\n- A change.\n", 1)
	tree, bin := releaseTree(t, changelog), gitStandIn(t, cleanGit)
	writeFile(t, filepath.Join(tree, "README.md"), read(t, "README.md"))
	var notes [2]string
	for i, tag := range []string{"v999.0.0-rc.1", "v999.0.0"} {
		if output, status := script(t, tree, bin, "hack/release.sh", nil, "prepare", tag); status != 0 {
			t.Fatalf("prepare %s: status %d\n%s", tag, status, output)
		}
		var status int
		if notes[i], status = script(t, tree, bin, "hack/release.sh", nil, "notes", tag); status != 0 {
			t.Fatalf("notes %s: status %d\n%s", tag, status, notes[i])
		}
		// The links of the notes lead to the files as the tag has them, which
		// is the one difference there may be.
		notes[i] = strings.ReplaceAll(notes[i], "/blob/"+tag+"/", "/blob/")
		readme := readFile(t, filepath.Join(tree, "README.md"))
		want := constraintOf(readFile(t, filepath.Join(tree, "CHANGELOG.md")))
		if !strings.Contains(readme, `version = "`+want+`"`) || strings.Contains(readme, unpublishedNote) {
			t.Errorf("after prepare %s the README lacks the constraint %q, or says that nothing is published:\n%s", tag, want, readme)
		}
	}
	if !strings.HasPrefix(notes[0], "- A change.\n") {
		t.Errorf("the notes of the pre-release do not start with its change:\n%s", notes[0])
	}
	// The tree may be at a pre-release itself, whose changes the full release
	// then takes in as well.
	if !strings.HasPrefix(notes[1], notes[0]) {
		t.Errorf("the notes of the full release are\n%s\nand its pre-release had\n%s", notes[1], notes[0])
	}
}

// TestReleasePrepareRefuses: whatever is refused leaves the changelog as it
// was.
func TestReleasePrepareRefuses(t *testing.T) {
	t.Parallel()
	const changes = "## Unreleased\n\n- New.\n\n"
	tests := []struct {
		name, tag, changelog, want string
	}{
		{"no version", "", changes, "has to be a tag such as"},
		{"no v", "0.1.0", changes, "has to be a tag such as"},
		{"two numbers", "v0.1", changes, "has to be a tag such as"},
		{"a leading zero", "v0.01.0", changes, "has to be a tag such as"},
		{"a suffix without a number", "v0.1.0-rc", changes, "has to be a tag such as"},
		{"a suffix without its dot", "v0.1.0-rc1", changes, "has to be a tag such as"},
		{"another suffix", "v0.1.0-next.1", changes, "has to be a tag such as"},
		{"build metadata", "v0.1.0+1", changes, "has to be a tag such as"},
		{"a second line", "v0.1.0\nv0.2.0", changes, "has to be a tag such as"},
		{"a command", "v0.1.0$(id)", changes, "has to be a tag such as"},
		{"the version of the last release", "v0.1.0", changes + "## v0.1.0\n\n- One.\n", "v0.1.0 does not"},
		{"an earlier version", "v0.9.0", changes + "## v0.10.0\n\n- One.\n", "v0.9.0 does not"},
		{"a pre-release of the last release", "v0.1.0-rc.2", changes + "## v0.1.0\n\n- One.\n", "v0.1.0-rc.2 does not"},
		{"an earlier pre-release", "v0.1.0-rc.9", changes + "## v0.1.0-rc.10\n\n- One.\n", "v0.1.0-rc.9 does not"},
		{"a beta after a candidate", "v0.1.0-beta.2", changes + "## v0.1.0-rc.1\n\n- One.\n", "v0.1.0-beta.2 does not"},
		{"nothing to release", "v0.1.0", "## Unreleased\n", "there is nothing under 'Unreleased'"},
		{
			"nothing new since the last full release", "v0.2.0",
			"## Unreleased\n\n\n## v0.1.0\n\n- One.\n", "there is nothing under 'Unreleased'",
		},
		{
			"nothing new since the last pre-release", "v0.1.0-rc.2",
			"## Unreleased\n\n## v0.1.0-rc.1\n\n- One.\n", "there is nothing under 'Unreleased'",
		},
		{"no section Unreleased", "v0.2.0", "## v0.1.0\n\n- One.\n", "has to be '## Unreleased'"},
		{"no section at all", "v0.2.0", "", "has no section '## Unreleased'"},
		{"a heading that is no version", "v0.2.0", changes + "## Version 0.1.0\n\n- One.\n", "which is no tag"},
		{"two sections Unreleased", "v0.2.0", changes + changes, "which is no tag"},
		{
			"sections in the wrong order", "v0.3.0",
			changes + "## v0.1.0\n\n- One.\n\n## v0.2.0\n\n- Two.\n", "the newest release comes first",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree := releaseTree(t, preamble+tc.changelog)
			output, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, "prepare", tc.tag)
			if status == 0 || !strings.Contains(output, tc.want) {
				t.Errorf("prepare %q: status %d, output %q; want a refusal with %q", tc.tag, status, output, tc.want)
			}
			if got := readFile(t, filepath.Join(tree, "CHANGELOG.md")); got != preamble+tc.changelog {
				t.Errorf("prepare %q was refused and changed the changelog:\n%s", tc.tag, got)
			}
			if got := readFile(t, filepath.Join(tree, "README.md")); got != readmeOf(tc.changelog) {
				t.Errorf("prepare %q was refused and changed the README:\n%s", tc.tag, got)
			}
		})
	}
}

// TestReleaseOrder: what comes after what, seen through prepare.
func TestReleaseOrder(t *testing.T) {
	t.Parallel()
	ascending := []string{
		"v0.1.0-alpha.1", "v0.1.0-alpha.2", "v0.1.0-beta.1", "v0.1.0-rc.1", "v0.1.0-rc.2", "v0.1.0-rc.10", "v0.1.0",
		"v0.1.1-alpha.1", "v0.1.1", "v0.1.9", "v0.1.10", "v0.2.0-rc.1", "v0.2.0", "v0.10.0", "v1.0.0", "v10.0.0",
	}
	for i, last := range ascending {
		tree := releaseTree(t, preamble+"## Unreleased\n\n- New.\n\n## "+last+"\n\n- Old.\n")
		before := readFile(t, filepath.Join(tree, "CHANGELOG.md"))
		for _, j := range []int{i - 1, i, i + 1} {
			if j < 0 || j >= len(ascending) {
				continue
			}
			output, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, "prepare", ascending[j])
			if accepted := status == 0; accepted != (j > i) {
				t.Errorf("%s after %s: accepted %t\n%s", ascending[j], last, accepted, output)
			}
			writeFile(t, filepath.Join(tree, "CHANGELOG.md"), before)
		}
	}
}

// TestReleaseCheckRefuses: the workflow publishes only what passes this
// check.
func TestReleaseCheckRefuses(t *testing.T) {
	t.Parallel()
	const prepared = "## Unreleased\n\n## v0.2.0\n\n- New.\n\n## v0.1.0\n\n- One.\n"
	tests := []struct {
		name, tag, changelog, git, want string
	}{
		{name: "the release", tag: "v0.2.0", changelog: prepared},
		{name: "a tag that is no version", tag: "v0.2", changelog: prepared, want: "has to be a tag such as"},
		{name: "a tag without a section", tag: "v0.3.0", changelog: prepared, want: "has no section '## v0.3.0'"},
		{name: "a tag without its suffix", tag: "v0.2.0-rc.1", changelog: prepared, want: "has no section '## v0.2.0-rc.1'"},
		{name: "an earlier release", tag: "v0.1.0", changelog: prepared, want: "is v0.2.0, not v0.1.0"},
		{
			name: "changes the notes do not name", tag: "v0.2.0",
			changelog: "## Unreleased\n\n- More.\n\n## v0.2.0\n\n- New.\n", want: "changes under 'Unreleased'",
		},
		{
			name: "an empty section", tag: "v0.2.0",
			changelog: "## Unreleased\n\n## v0.2.0\n\n## v0.1.0\n\n- One.\n", want: "is empty",
		},
		{
			name: "a pre-release that was not taken in", tag: "v0.2.0",
			changelog: "## Unreleased\n\n## v0.2.0\n\n- New.\n\n## v0.2.0-rc.1\n\n- Other.\n", want: "still has the section v0.2.0-rc.1",
		},
		{
			name: "changes that are not committed", tag: "v0.2.0", changelog: prepared,
			git: `echo " M main.go"`, want: " M main.go",
		},
		{name: "no repository", tag: "v0.2.0", changelog: prepared, git: "exit 128", want: "no git repository"},
		{
			name: "a change after it was prepared", tag: "v0.2.0", changelog: prepared, want: "\nmain.go\nRevert the pull request",
			git: `case "$*" in
"log --max-count=1 --format=%H -G ^## v0\.2\.0$ -- CHANGELOG.md") echo 0123 ;;
"diff --name-only 0123 HEAD -- . :!CHANGELOG.md :!README.md") echo main.go ;;
esac`,
		},
		{
			name: "a history without its preparation", tag: "v0.2.0", changelog: prepared, want: "is this the whole history?",
			git: `[ "$1" != diff ] || echo main.go`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			git := tc.git
			if git == "" {
				git = cleanGit
			}
			output, status := script(t, releaseTree(t, preamble+tc.changelog), gitStandIn(t, git),
				"hack/release.sh", nil, "check", tc.tag)
			if (status == 0) != (tc.want == "") || !strings.Contains(output, tc.want) {
				t.Errorf("check %s: status %d, output %q; want %q", tc.tag, status, output, tc.want)
			}
		})
	}
}

// TestReleaseReadme: a README the script cannot keep is refused before
// anything is changed, and one that is not that of the release is found by
// the check.
func TestReleaseReadme(t *testing.T) {
	t.Parallel()
	const prepared = preamble + "## Unreleased\n\n## v0.2.0\n\n- New.\n"
	for name, readme := range map[string]string{
		"no constraint":   "# A provider\n",
		"two constraints": strings.Repeat("      version = \"~> 0.1.0\"\n", 2),
	} {
		changelog := preamble + "## Unreleased\n\n- New.\n"
		tree := releaseTree(t, changelog)
		writeFile(t, filepath.Join(tree, "README.md"), readme)
		output, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, "prepare", "v0.1.0")
		if status == 0 || !strings.Contains(output, "exactly one line") ||
			readFile(t, filepath.Join(tree, "CHANGELOG.md")) != changelog {
			t.Errorf("%s: prepare has the status %d and the output %q, or changed the changelog", name, status, output)
		}
	}
	for want, readme := range map[string]string{
		`has the version constraint "~> 0.1.0"`: readmeOf("## v0.1.0\n"),
		"nothing is published yet":              unpublishedNote + "\n\n" + readmeOf(prepared),
	} {
		tree := releaseTree(t, prepared)
		writeFile(t, filepath.Join(tree, "README.md"), readme)
		output, status := script(t, tree, gitStandIn(t, cleanGit), "hack/release.sh", nil, "check", "v0.2.0")
		if status == 0 || !strings.Contains(output, want) {
			t.Errorf("check: status %d, output %q; want a refusal with %q", status, output, want)
		}
	}
}

// TestReleaseTagged: a tag is released only from the commit of main it is
// on.
func TestReleaseTagged(t *testing.T) {
	t.Parallel()
	const changelog = preamble + "## Unreleased\n"
	tests := []struct {
		name, tag, git, want string
	}{
		{name: "on main", tag: "v0.1.0", git: cleanGit},
		{name: "no version", tag: "vnext", git: cleanGit, want: "has to be a tag such as"},
		{name: "no such tag", tag: "v0.1.0", git: `[ "$1" != rev-parse ]`, want: "there is no tag v0.1.0"},
		{
			name: "another commit", tag: "v0.1.0", want: "is not on the commit that is checked out",
			git: `case "$*" in *HEAD*) echo 1 ;; rev-parse*) echo 2 ;; esac`,
		},
		{
			name: "a commit of a branch", tag: "v0.1.0", want: "not part of main",
			git: `case "$1" in rev-parse) echo 1 ;; merge-base) exit 1 ;; esac`,
		},
		{name: "a branch of the same name", tag: "v0.1.0", git: `[ "$1" != rev-parse ] || echo 1`, want: "there is a branch named v0.1.0"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, status := script(t, releaseTree(t, changelog), gitStandIn(t, tc.git), "hack/release.sh", nil, "tagged", tc.tag)
			if (status == 0) != (tc.want == "") || !strings.Contains(output, tc.want) {
				t.Errorf("tagged %s: status %d, output %q; want %q", tc.tag, status, output, tc.want)
			}
		})
	}
}

// TestReleaseNotesLinkToTheTag: on the release page a link into the tree
// leads nowhere, so the notes have the address of the file at the tag.
func TestReleaseNotesLinkToTheTag(t *testing.T) {
	t.Parallel()
	const changelog = preamble + "## Unreleased\n\n## v0.1.0\n\n" +
		"- See [the docs](docs/index.md#schema), [the site](https://mlflow.org/x) and [below](#other).\n"
	const want = "- See [the docs](https://github.com/jamalshahverdiev/terraform-provider-mlflow/blob/v0.1.0/docs/index.md#schema), " +
		"[the site](https://mlflow.org/x) and [below](#other).\n"
	tree := releaseTree(t, changelog)
	if got, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, "notes", "v0.1.0"); status != 0 || got != want {
		t.Errorf("the notes are (status %d)\n%s\nwant\n%s", status, got, want)
	}
	if output, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, "notes", "v0.2.0"); status == 0 {
		t.Errorf("a release without a section has notes:\n%s", output)
	}
}

// TestReleaseNotesHaveEachParagraphOnOneLine: GitHub shows every line break
// in the body of a release as a break, and the changelog is wrapped. The
// notes have the lines of a paragraph joined, and everything else as the
// changelog has it: what a section has had so far, and what one may come to
// have.
func TestReleaseNotesHaveEachParagraphOnOneLine(t *testing.T) {
	t.Parallel()
	const tree = "https://github.com/jamalshahverdiev/terraform-provider-mlflow/blob/v0.1.0/"
	tests := []struct {
		name, section, want string
	}{
		{
			name:    "an entry that is wrapped",
			section: "- One that is\n  wrapped over\n  three lines.\n- Two.\n",
			want:    "- One that is wrapped over three lines.\n- Two.\n",
		},
		{
			name:    "an item inside an entry",
			section: "- One.\n  - Part of one,\n    which goes on.\n  - Another part.\n- Two\n  goes on.\n",
			want:    "- One.\n  - Part of one, which goes on.\n  - Another part.\n- Two goes on.\n",
		},
		{
			name:    "a paragraph in front of the entries, and a line that is not indented",
			section: "The first release: this\nand that,\n  and more.\n\n- One\ngoes on.\n- Two.\n",
			want:    "The first release: this and that, and more.\n\n- One goes on.\n- Two.\n",
		},
		{
			name:    "a second paragraph of an entry",
			section: "- One\n  goes on.\n\n  More of one,\n  which goes on.\n- Two.\n",
			want:    "- One goes on.\n\n  More of one, which goes on.\n- Two.\n",
		},
		{
			name: "a fenced block in an entry, and what follows it",
			section: "- One:\n\n  ```hcl\n  resource \"a\" \"b\" {\n    name = \"x\"\n  }\n  ```\n  after the block\n" +
				"  it goes on.\n- Two.\n",
			want: "- One:\n\n  ```hcl\n  resource \"a\" \"b\" {\n    name = \"x\"\n  }\n  ```\n  after the block " +
				"it goes on.\n- Two.\n",
		},
		{
			name:    "a fenced block right after a line of an entry",
			section: "- One\n  goes on:\n  ```\n  a\n  b\n  ```\n",
			want:    "- One goes on:\n  ```\n  a\n  b\n  ```\n",
		},
		{
			name: "a fence of tildes, with what looks like an item, a shorter fence and a fence too far in",
			section: "~~~~\ntext\n  that is wrapped\n- no item\n  of a list\n~~~\n```\n     ~~~~\nstill\n  inside\n~~~~\n" +
				"Text\nafter it.\n",
			want: "~~~~\ntext\n  that is wrapped\n- no item\n  of a list\n~~~\n```\n     ~~~~\nstill\n  inside\n~~~~\n" +
				"Text after it.\n",
		},
		{
			name:    "a fence of the other character inside a fenced block",
			section: "~~~\n```\nfirst line\nsecond line\n```\n~~~\nText\ngoes on.\n",
			want:    "~~~\n```\nfirst line\nsecond line\n```\n~~~\nText goes on.\n",
		},
		{
			name:    "a fence on the line of an item",
			section: "- ```\n  a\n  b\n  ```\n- Two\n  goes on.\n",
			want:    "- ```\n  a\n  b\n  ```\n- Two goes on.\n",
		},
		{
			name:    "a fenced block that is not closed",
			section: "- One\n  goes on.\n\n```\na\nb\n",
			want:    "- One goes on.\n\n```\na\nb\n",
		},
		{
			name: "an indented block, in an entry and outside",
			section: "- One:\n\n      first line\n      - second line\n      third line\n\n  More of one,\n  which goes on.\n\n" +
				"Text.\n\n    first line\n    second line\n",
			want: "- One:\n\n      first line\n      - second line\n      third line\n\n  More of one, which goes on.\n\n" +
				"Text.\n\n    first line\n    second line\n",
		},
		{
			name:    "a line that is far in goes on with a paragraph, and begins none",
			section: "- One\n        goes on.\n-      block\n       of an item\n",
			want:    "- One goes on.\n-      block\n       of an item\n",
		},
		{
			name:    "a heading, and the text under it",
			section: "### Upgrade notes\nRead this,\nall of it.\n\n#### More\n\n- One\n  goes on.\n",
			want:    "### Upgrade notes\nRead this, all of it.\n\n#### More\n\n- One goes on.\n",
		},
		{
			name: "a table, with the bars in front and without",
			section: "| a | b |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n\nhead | of a table\n--- | ---\nx | y\nz | w\n\n" +
				"Text\ngoes on.\n",
			want: "| a | b |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n\nhead | of a table\n--- | ---\nx | y\nz | w\n\n" +
				"Text goes on.\n",
		},
		{
			name: "a quote and a line of HTML, up to the next empty line",
			section: "> A quote\nthat goes on.\n\n- One.\n  > A quote in an entry\n  that goes on.\n\n<details>\n" +
				"<summary>More</summary>\ntext\nmore text\n</details>\n\nText\ngoes on.\n",
			want: "> A quote\nthat goes on.\n\n- One.\n  > A quote in an entry\n  that goes on.\n\n<details>\n" +
				"<summary>More</summary>\ntext\nmore text\n</details>\n\nText goes on.\n",
		},
		{
			name:    "a quote on the line of an item, and what follows it",
			section: "- > A quote\n  that goes on\n  and on.\n- Two\n  goes on.\n",
			want:    "- > A quote\n  that goes on\n  and on.\n- Two goes on.\n",
		},
		{
			name: "entries behind an entry with a table, with a quote or with a line that looks like HTML",
			section: "- One with a table:\n\n  | a | b |\n  |---|---|\n  | 1 | 2 |\n- Two is\n  wrapped.\n- Three:\n" +
				"  > A quote\n  > of two lines.\n  - Part of three\n    is wrapped.\n- An import ID is\n" +
				"  <username>/<resource_type> and\n  goes on.\n1. Five is\n   wrapped.\n",
			want: "- One with a table:\n\n  | a | b |\n  |---|---|\n  | 1 | 2 |\n- Two is wrapped.\n- Three:\n" +
				"  > A quote\n  > of two lines.\n  - Part of three is wrapped.\n- An import ID is\n" +
				"  <username>/<resource_type> and\n  goes on.\n1. Five is wrapped.\n",
		},
		{
			name:    "a heading right behind a quote, and the text under it",
			section: "> A quote\nthat goes on.\n### More\nText\ngoes on.\n",
			want:    "> A quote\nthat goes on.\n### More\nText goes on.\n",
		},
		{
			name:    "a line break that the text asks for",
			section: "- One  \n  breaks here\\\n  and here,\n  and goes on.\n",
			want:    "- One  \n  breaks here\\\n  and here, and goes on.\n",
		},
		{
			name:    "a numbered list, and a number at the start of a line",
			section: "1. One\n   goes on.\n2) Two\n   goes on.\n\nA year, as\n1986. That line\nstays.\n",
			want:    "1. One goes on.\n2) Two goes on.\n\nA year, as\n1986. That line stays.\n",
		},
		{
			name:    "a list right after a paragraph",
			section: "Text that ends\n- with an item\n  that goes on\n* and another\n+ and a third\n  one.\n",
			want:    "Text that ends\n- with an item that goes on\n* and another\n+ and a third one.\n",
		},
		{
			name:    "a rule, the line under a heading and the definition of a link",
			section: "Text\ngoes on.\n\n---\n\nA heading\n=========\n\n[docs]: https://mlflow.org/x\n[more]: https://mlflow.org/y\n",
			want:    "Text goes on.\n\n---\n\nA heading\n=========\n\n[docs]: https://mlflow.org/x\n[more]: https://mlflow.org/y\n",
		},
		{
			name:    "what only looks like the start of something goes on with the paragraph",
			section: "- One\n  #23 and\n  *more* and\n  [a link](#other) and\n  -1 and\n  `code`.\n",
			want:    "- One #23 and *more* and [a link](#other) and -1 and `code`.\n",
		},
		{
			name:    "a line that is indented with a tab",
			section: "Text\n\tgoes on.\n\n\tA block\n\tof two lines.\n\n- One\n\tgoes on.\n\n\tMore of one,\n\twhich goes on.\n",
			want:    "Text goes on.\n\n\tA block\n\tof two lines.\n\n- One goes on.\n\n\tMore of one, which goes on.\n",
		},
		{
			name:    "a link whose text is wrapped, and code that is",
			section: "- See [the docs\n  of it](docs/index.md#schema) and `terraform\n  plan`.\n",
			want:    "- See [the docs of it](" + tree + "docs/index.md#schema) and `terraform plan`.\n",
		},
		{
			name:    "space at the end of a line",
			section: "- One \n  goes on.\t\n  And on.\n",
			want:    "- One goes on. And on.\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tree := releaseTree(t, preamble+"## Unreleased\n\n## v0.1.0\n\n"+tc.section)
			if got, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, "notes", "v0.1.0"); status != 0 || got != tc.want {
				t.Errorf("the notes are (status %d)\n%s\nwant\n%s", status, got, tc.want)
			}
		})
	}
}

// TestReleaseNotesOfThisTreeLoseNoWord: the notes of every section of the
// changelog are that section, word for word. What differs is where a line
// ends, and where a link into the tree leads. And the wrapping is gone where
// a line can only have been wrapped: an entry and the lines of plain text
// right behind it are one line of the notes. Whatever else a section comes
// to have, such as a table or a line break that the text asks for, is held
// to nothing here: TestReleaseNotesHaveEachParagraphOnOneLine has each form.
func TestReleaseNotesOfThisTreeLoseNoWord(t *testing.T) {
	t.Parallel()
	changelog := read(t, "CHANGELOG.md")
	tree := releaseTree(t, changelog)
	headings := releaseHeading.FindAllStringIndex(changelog, -1)
	if len(headings) == 0 {
		t.Skip("the changelog has no release yet")
	}
	for i, heading := range headings {
		tag := changelog[heading[0]+len("## ") : heading[1]]
		section := changelog[heading[1]:]
		if i+1 < len(headings) {
			section = changelog[heading[1]:headings[i+1][0]]
		}
		notes, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, "notes", tag)
		if status != 0 {
			t.Errorf("notes %s: status %d\n%s", tag, status, notes)
			continue
		}
		atTheTag := "](https://github.com/jamalshahverdiev/terraform-provider-mlflow/blob/" + tag + "/"
		linked := strings.ReplaceAll(notes, atTheTag, "](")
		if got, want := strings.Fields(linked), strings.Fields(section); !slices.Equal(got, want) {
			t.Errorf("the notes of %s do not have the words of its section:\n%s", tag, notes)
		}
		for _, entry := range wrappedEntries(section) {
			if !slices.ContainsFunc(strings.Split(linked, "\n"), func(line string) bool { return strings.HasPrefix(line, entry) }) {
				t.Errorf("the notes of %s have no line that starts with an entry and the lines behind it:\n%s", tag, entry)
			}
		}
	}
}

// wrappedEntries returns, for each entry of a section that is wrapped, the
// entry with the lines of plain text right behind it, as one line. It reads
// no more of Markdown than it is sure of: an entry begins a line with a
// hyphen and a letter or code, a line of plain text is indented and begins
// with one of the two, and neither is in a fenced block or behind a line
// break that the text asks for.
func wrappedEntries(section string) []string {
	var entries []string
	entry, lines, fence := "", 0, ""
	end := func() {
		if lines > 1 {
			entries = append(entries, entry)
		}
		entry, lines = "", 0
	}
	for line := range strings.SplitSeq(section, "\n") {
		text := strings.TrimLeft(line, " \t")
		if opened := fenceStart.FindString(text); opened != "" {
			end()
			switch {
			case fence == "":
				fence = opened
			case opened[0] == fence[0] && len(opened) >= len(fence) && strings.TrimSpace(text[len(opened):]) == "":
				fence = ""
			}
			continue
		}
		switch {
		case fence != "":
		case entryStart.MatchString(line):
			end()
			entry, lines = line, 1
		case entry != "" && text != line && plainStart.MatchString(text):
			entry, lines = strings.TrimRight(entry, " \t")+" "+text, lines+1
		default:
			end()
		}
		if strings.HasSuffix(line, "  ") || strings.HasSuffix(line, `\`) {
			end()
		}
	}
	end()
	return entries
}

var (
	// fenceStart matches the fence that a line without its indentation
	// begins with.
	fenceStart = regexp.MustCompile("^(`{3,}|~{3,})")
	// entryStart matches a line that begins an entry of the changelog with
	// plain text, and plainStart a line without its indentation that begins
	// with plain text.
	entryStart = regexp.MustCompile("^- [A-Za-z`]")
	plainStart = regexp.MustCompile("^[A-Za-z`]")
)

func TestReleaseScriptUsage(t *testing.T) {
	t.Parallel()
	tree := releaseTree(t, preamble)
	for _, args := range [][]string{nil, {"prepare"}, {"publish", "v0.1.0"}, {"check", "v0.1.0", "v0.2.0"}, {"load_changelog", ""}} {
		if output, status := script(t, tree, t.TempDir(), "hack/release.sh", nil, args...); status == 0 || !strings.Contains(output, "usage:") {
			t.Errorf("release.sh %q: status %d, output %q; want its usage", args, status, output)
		}
	}
}

// TestNoVersionConstraintIsWrittenByHand: the version of a release is in the
// changelog and in the README, where hack/release.sh writes it. Any other
// example with a constraint would have to be changed for every release, and
// one that is forgotten installs an old provider.
func TestNoVersionConstraintIsWrittenByHand(t *testing.T) {
	t.Parallel()
	constraint := regexp.MustCompile(`(?m)^\s*version\s*=\s*"`)
	for _, path := range slices.Concat([]string{"CONTRIBUTING.md"}, walk(t, "docs"), walk(t, "templates"), walk(t, "examples")) {
		if found := constraint.FindString(read(t, path)); found != "" {
			t.Errorf("%s:%d has a version constraint; nothing keeps it in step with the releases",
				path, lineOf(read(t, path), found))
		}
	}
}

// goreleaserConfig is .goreleaser.yml. It has every key the file uses, and no
// other may be used: goreleaser has many that run a command or publish
// somewhere else, such as hooks and publishers, and a release is built from
// the tree as it is and published by hack/publish-release.sh alone.
type goreleaserConfig struct {
	Version     int
	ProjectName string `yaml:"project_name"`
	Builds      []struct {
		ID, Main, Binary string
		Env              []string
		Flags            []string
		Ldflags          []string
		Targets          []string
		ModTimestamp     string `yaml:"mod_timestamp"`
	}
	Archives []struct {
		ID           string
		Formats      []string
		NameTemplate string `yaml:"name_template"`
		Files        []struct {
			Src  string
			Info struct {
				Mode  int
				Mtime string
			}
		}
	}
	Checksum struct {
		NameTemplate string `yaml:"name_template"`
		Algorithm    string
		ExtraFiles   []goreleaserFile `yaml:"extra_files"`
	}
	Signs []struct {
		Artifacts, Signature, Cmd string
		Args                      []string
	}
	Snapshot struct {
		VersionTemplate string `yaml:"version_template"`
	}
	Release struct {
		GitHub       struct{ Owner, Name string } `yaml:"github"`
		NameTemplate string                       `yaml:"name_template"`
		Draft        bool
		// A string, because goreleaser takes "auto" as well as a boolean.
		Prerelease           string
		ReplaceExistingDraft bool             `yaml:"replace_existing_draft"`
		ExtraFiles           []goreleaserFile `yaml:"extra_files"`
	}
	Changelog struct{ Disable bool }
}

type goreleaserFile struct {
	Glob         string
	NameTemplate string `yaml:"name_template"`
}

// decodeGoreleaser reads a configuration of goreleaser and refuses a key that
// goreleaserConfig does not have.
func decodeGoreleaser(text string) (goreleaserConfig, error) {
	var config goreleaserConfig
	decoder := yaml.NewDecoder(strings.NewReader(text))
	decoder.KnownFields(true)
	err := decoder.Decode(&config)
	return config, err
}

func TestGoreleaserRunsNothingElse(t *testing.T) {
	t.Parallel()
	config := read(t, ".goreleaser.yml")
	if _, err := decodeGoreleaser(config); err != nil {
		t.Fatalf(".goreleaser.yml: %v", err)
	}
	for key, text := range map[string]string{
		"publishers": config + "publishers: [{name: x, cmd: \"true\"}]\n",
		"before":     config + "before: {hooks: [\"true\"]}\n",
		"hooks":      strings.Replace(config, "    main: .\n", "    main: .\n    hooks: {post: \"true\"}\n", 1),
	} {
		if _, err := decodeGoreleaser(text); err == nil || !strings.Contains(err.Error(), "field "+key+" not found") {
			t.Errorf("a configuration with %q is read with the error %v, want it refused", key, err)
		}
	}
}

// TestArchivesAreWhatTheRegistriesRead: the registries find the files of a
// release by their names, and a version that was published with other names
// cannot be repaired. What is built is checked by hack/archives.sh; this test
// holds the configuration, the script, the manifest and main.go together.
func TestArchivesAreWhatTheRegistriesRead(t *testing.T) {
	t.Parallel()
	config, err := decodeGoreleaser(read(t, ".goreleaser.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(config.Builds) != 1 || len(config.Archives) != 1 || len(config.Signs) != 1 {
		t.Fatalf(".goreleaser.yml has %d builds, %d archives and %d signatures, want one of each",
			len(config.Builds), len(config.Archives), len(config.Signs))
	}
	build, archive, sign := config.Builds[0], config.Archives[0], config.Signs[0]

	for what, values := range map[string][2]string{
		"project_name":          {config.ProjectName, "terraform-provider-mlflow"},
		"the binary":            {build.Binary, "{{ .ProjectName }}_v{{ .Version }}"},
		"the archive":           {archive.NameTemplate, "{{ .ProjectName }}_{{ .Version }}_{{ .Os }}_{{ .Arch }}"},
		"the archive's format":  {strings.Join(archive.Formats, ","), "zip"},
		"the checksums":         {config.Checksum.NameTemplate, "{{ .ProjectName }}_{{ .Version }}_SHA256SUMS"},
		"the algorithm":         {config.Checksum.Algorithm, "sha256"},
		"what is signed":        {sign.Artifacts, "checksum"},
		"the signature":         {sign.Signature, "${artifact}.sig"},
		"the signing command":   {sign.Cmd, "gpg"},
		"the repository":        {config.Release.GitHub.Owner + "/" + config.Release.GitHub.Name, "jamalshahverdiev/terraform-provider-mlflow"},
		"prerelease":            {config.Release.Prerelease, "auto"},
		"the environment":       {strings.Join(build.Env, ","), "CGO_ENABLED=0"},
		"the flags":             {strings.Join(build.Flags, ","), "-trimpath,-buildvcs=false"},
		"the time of the files": {build.ModTimestamp, "{{ .CommitTimestamp }}"},
	} {
		if values[0] != values[1] {
			t.Errorf(".goreleaser.yml: %s is %q, want %q", what, values[0], values[1])
		}
	}
	if slices.Contains(sign.Args, "--armor") || !slices.Contains(sign.Args, "--detach-sign") {
		t.Errorf("the signature is made with %q; the registries read a binary, detached one", sign.Args)
	}
	manifest := []goreleaserFile{{"terraform-registry-manifest.json", "{{ .ProjectName }}_{{ .Version }}_manifest.json"}}
	if !slices.Equal(config.Checksum.ExtraFiles, manifest) || !slices.Equal(config.Release.ExtraFiles, manifest) {
		t.Errorf("the checksums cover %v and the release has %v besides the archives, want %v in both",
			config.Checksum.ExtraFiles, config.Release.ExtraFiles, manifest)
	}

	// A draft, which hack/publish-release.sh makes public after it compared
	// it, and no notes made from commits.
	if !config.Release.Draft || !config.Release.ReplaceExistingDraft || !config.Changelog.Disable {
		t.Errorf("draft %t, replace_existing_draft %t, changelog.disable %t; want all of them",
			config.Release.Draft, config.Release.ReplaceExistingDraft, config.Changelog.Disable)
	}

	// The variable the linker sets. It says nothing when there is none.
	if !slices.Contains(strings.Fields(strings.Join(build.Ldflags, " ")), "main.version={{") ||
		!strings.Contains(read(t, "main.go"), "\nvar version = \"dev\"\n") ||
		!strings.Contains(read(t, "main.go"), "provider.New(version)") {
		t.Errorf("the version of the release does not reach the provider: ldflags %q set main.version, "+
			"which main.go has to declare and to pass on", build.Ldflags)
	}

	// What users were promised. A platform that is taken away leaves those
	// who run on it without the next version.
	promised := []string{
		"linux_amd64", "linux_arm64", "linux_arm", "darwin_amd64", "darwin_arm64", "windows_amd64", "freebsd_amd64",
	}
	if !slices.Equal(build.Targets, promised) {
		t.Errorf(".goreleaser.yml builds %q, want %q", build.Targets, promised)
	}
	if checked := platforms(t); !slices.Equal(checked, promised) {
		t.Errorf("hack/archives.sh expects the platforms %q, want %q", checked, promised)
	}
	// The owner counts the archives on the release page by this sentence.
	if want := "for the seven zip archives, "; len(promised) != 7 || !strings.Contains(read(t, "RELEASING.md"), want) {
		t.Errorf("a release has %d archives, and RELEASING.md has to say so: %q", len(promised), want)
	}
}

// TestManifestNamesTheProtocolThatIsServed: the registries tell the CLIs the
// protocol of the manifest, and a CLI does not install a provider of a
// protocol it does not speak.
func TestManifestNamesTheProtocolThatIsServed(t *testing.T) {
	t.Parallel()
	var manifest struct {
		Version  int `json:"version"`
		Metadata struct {
			ProtocolVersions []string `json:"protocol_versions"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal([]byte(read(t, "terraform-registry-manifest.json")), &manifest); err != nil {
		t.Fatal(err)
	}
	// The plugin framework serves protocol 6 unless it is told otherwise.
	served := "6.0"
	if match := regexp.MustCompile(`ProtocolVersion:\s*(\d+)`).FindStringSubmatch(read(t, "main.go")); match != nil {
		served = match[1] + ".0"
	}
	if manifest.Version != 1 || !slices.Equal(manifest.Metadata.ProtocolVersions, []string{served}) {
		t.Errorf("the manifest has version %d and protocols %v, want 1 and [%s]",
			manifest.Version, manifest.Metadata.ProtocolVersions, served)
	}
}

// TestReleasingNamesWhatExists: the steps of a release are followed by hand,
// months apart, and a command that was renamed is found at the worst moment.
func TestReleasingNamesWhatExists(t *testing.T) {
	t.Parallel()
	guide, targets := read(t, "RELEASING.md"), makeTargets(t)
	calls := regexp.MustCompile("(?m)(?:^ *|`)make ([a-z-]+)").FindAllStringSubmatch(guide, -1)
	if len(calls) < 5 {
		t.Errorf("only %d calls of make were found; the test no longer reads what it should", len(calls))
	}
	for _, call := range calls {
		if !targets[call[1]] {
			t.Errorf("RELEASING.md calls `make %s`, which is no target of the Makefile", call[1])
		}
	}
	for _, path := range regexp.MustCompile(`hack/[a-z-]+\.sh|\.github/workflows/[a-z]+\.yml`).FindAllString(guide, -1) {
		if !exists(path) {
			t.Errorf("RELEASING.md names %s, which does not exist", path)
		}
	}
	for _, name := range []string{"GPG_PRIVATE_KEY", "PASSPHRASE", "Install from the Terraform Registry"} {
		if !strings.Contains(guide, name) || !strings.Contains(read(t, releaseWorkflow), name) {
			t.Errorf("RELEASING.md and the release workflow do not both name %s", name)
		}
	}
}

// TestReleasingChecksTheTagBeforeThePush: a pushed tag spends its version, so
// whatever can refuse it runs before, and a failure keeps the rest of the
// block from running however it is pasted.
func TestReleasingChecksTheTagBeforeThePush(t *testing.T) {
	t.Parallel()
	const block = `   git switch main && git pull --ff-only &&
     make release-check TAG=v1.2.3 &&
     git tag --annotate v1.2.3 --message v1.2.3 &&
     hack/release.sh tagged v1.2.3 &&
     git push origin v1.2.3
`
	guide := read(t, "RELEASING.md")
	if !strings.Contains(guide, "   ```shell\n"+block+"   ```\n") {
		t.Errorf("RELEASING.md does not tag with\n%s", block)
	}
	if strings.Count(guide, "git push") != 1 {
		t.Error("RELEASING.md pushes in another place than the block that checks the tag")
	}
}

// publishJob is the one job that may write and read secrets.
const publishJob = "publish"

func checkReleaseTrigger(t *testing.T, parsed workflow) {
	t.Helper()
	var push map[string][]string
	node := parsed.On["push"]
	if err := node.Decode(&push); err != nil || len(parsed.On) != 1 ||
		len(push) != 1 || !slices.Equal(push["tags"], []string{"v*"}) {
		t.Errorf("the release workflow has to start for pushed tags v* and for nothing else, got %v (error %v)",
			slices.Sorted(maps.Keys(parsed.On)), err)
	}
}

// scalars returns the values of a node that is a text or a list of texts.
func scalars(node yaml.Node) []string {
	if node.Kind == yaml.ScalarNode {
		return []string{node.Value}
	}
	var values []string
	for _, child := range node.Content {
		values = append(values, child.Value)
	}
	return values
}

// commandsOf returns what the steps of a job run, in order.
func commandsOf(job job) []string {
	var commands []string
	for _, step := range job.Steps {
		if step.Run != "" {
			commands = append(commands, strings.TrimSpace(step.Run))
		}
	}
	return commands
}

// TestReleaseWorkflowPublishesOnlyWhatWasChecked: the exceptions the release
// workflow has from the rules of the others, and what they are tied to. The
// job that publishes starts after every check, waits for a person, and is
// the only one with a secret or a token that writes.
func TestReleaseWorkflowPublishesOnlyWhatWasChecked(t *testing.T) {
	t.Parallel()
	parsed := parseWorkflow(t, releaseWorkflow)
	names := slices.Sorted(maps.Keys(parsed.Jobs))
	if want := []string{"acceptance", "check", publishJob, "verify-opentofu", "verify-terraform"}; !slices.Equal(names, want) {
		t.Fatalf("the jobs are %v, want %v", names, want)
	}
	for name, want := range map[string][]string{
		"check": nil, "acceptance": nil, publishJob: {"check", "acceptance"},
		"verify-terraform": {publishJob}, "verify-opentofu": {publishJob},
	} {
		if got := scalars(parsed.Jobs[name].Needs); !slices.Equal(got, want) {
			t.Errorf("job %q needs %v, want %v", name, got, want)
		}
		// A condition could start the job although a check failed.
		if parsed.Jobs[name].If != "" {
			t.Errorf("job %q has `if: %s`", name, parsed.Jobs[name].If)
		}
		environment := scalars(parsed.Jobs[name].Environment)
		if name == publishJob {
			if !slices.Equal(environment, []string{"release"}) {
				t.Errorf("the job that publishes runs in the environment %v, want release, whose reviewer approves it", environment)
			}
		} else if len(environment) != 0 {
			t.Errorf("job %q runs in the environment %v, whose secrets it does not need", name, environment)
		}
	}
	if got := parsed.Jobs[publishJob].Permissions; !maps.Equal(got, map[string]string{"contents": "write"}) {
		t.Errorf("the job that publishes has the permissions %v, want contents: write", got)
	}

	if parsed.Concurrency.Group != "release-${{ github.ref }}" || parsed.Concurrency.CancelInProgress.Value != "false" {
		t.Errorf("concurrency is %q with cancel-in-progress %q; a release is one run for a tag, never cut off",
			parsed.Concurrency.Group, parsed.Concurrency.CancelInProgress.Value)
	}
	if !maps.Equal(parsed.Env, map[string]string{"TAG": "${{ github.ref_name }}"}) {
		t.Errorf("the workflow sets %v, want TAG alone", parsed.Env)
	}

	for name, want := range map[string][]string{
		"check": {
			`hack/release.sh tagged "$TAG"`, `hack/release.sh check "$TAG"`, "make test", "make docs",
			strings.TrimSpace(generatedFilesCheck("generated files are out of date in the tagged commit")),
			`make release-build TAG="$TAG"`, "make release-try TF_CLI=terraform", "make release-try TF_CLI=tofu",
			`echo "sums=$(cat dist/*_SHA256SUMS | sha256sum | cut -d ' ' -f 1)" >> "$GITHUB_OUTPUT"`,
		},
		"acceptance": {
			"make server-up", "make testacc TF_CLI=terraform TF_CLI_VERSION=" + newestLane(t, "terraform"),
			"hack/server.sh logs", "make server-down",
		},
		publishJob:         {"make goreleaser", `hack/publish-release.sh "$TAG"`},
		"verify-terraform": {`hack/verify-release.sh "$TAG" terraform`},
		"verify-opentofu":  {`hack/verify-release.sh "$TAG" tofu`},
	} {
		if got := commandsOf(parsed.Jobs[name]); !slices.Equal(got, want) {
			t.Errorf("job %q runs\n  %q\nwant\n  %q", name, got, want)
		}
	}
	checkInputs(t, parsed)
	checkSecrets(t, parsed)
}

// checkInputs: which commit each job works on, and what it builds it with.
// Without an input a checkout has the commit of the tag and nothing of the
// history, which the check of the tag needs. And what is released is built
// without the cache, which any run on main can write.
func checkInputs(t *testing.T, parsed workflow) {
	t.Helper()
	uncached := map[string]string{"go-version-file": "go.mod", "cache": "false"}
	inputs := map[string]map[string]map[string]string{
		"actions/checkout": {
			"check":    {"fetch-depth": "0"},
			publishJob: {"fetch-depth": "0", "persist-credentials": "false"},
		},
		"actions/setup-go": {
			"check": uncached, publishJob: uncached, "acceptance": {"go-version-file": "go.mod"},
		},
	}
	for name, job := range parsed.Jobs {
		checkouts := 0
		for _, step := range job.Steps {
			action, _, _ := strings.Cut(step.Uses, "@")
			wanted, held := inputs[action]
			if !held {
				continue
			}
			if action == "actions/checkout" {
				checkouts++
			}
			if !maps.Equal(step.With, wanted[name]) {
				t.Errorf("job %q gives %s the inputs %v, want %v", name, action, step.With, wanted[name])
			}
		}
		if checkouts != 1 {
			t.Errorf("job %q has %d checkouts, want one", name, checkouts)
		}
	}
}

// checkSecrets: the secrets and the token that writes reach the last step of
// the job that publishes, and nothing else in the workflow.
func checkSecrets(t *testing.T, parsed workflow) {
	t.Helper()
	publish := parsed.Jobs[publishJob]
	want := map[string]string{
		"GPG_PRIVATE_KEY": "${{ secrets.GPG_PRIVATE_KEY }}",
		"PASSPHRASE":      "${{ secrets.PASSPHRASE }}",
		"GITHUB_TOKEN":    "${{ github.token }}",
		"CHECKED_SUMS":    "${{ needs.check.outputs.sums }}",
	}
	if got := publish.Steps[len(publish.Steps)-1].Env; !maps.Equal(got, want) {
		t.Errorf("the step that publishes has the environment %v, want %v", got, want)
	}
	if want := (map[string]string{"sums": "${{ steps.archives.outputs.sums }}"}); !maps.Equal(parsed.Jobs["check"].Outputs, want) {
		t.Errorf("the job that checks gives on %v, want %v", parsed.Jobs["check"].Outputs, want)
	}
	if last := parsed.Jobs["check"].Steps[len(parsed.Jobs["check"].Steps)-1]; last.ID != "archives" {
		t.Errorf("the step that writes the checksums down has the id %q, and the output reads them from \"archives\"", last.ID)
	}
	// TestWorkflowsReadNoSecret counts the expressions: each is in the workflow
	// once, and so nowhere but in the places above.
	if len(publish.Env) != 0 {
		t.Errorf("the job that publishes sets %v for all of its steps", publish.Env)
	}
	for _, step := range publish.Steps[:len(publish.Steps)-1] {
		if len(step.Env) != 0 {
			t.Errorf("the step %q of the job that publishes has the environment %v; only the last step needs one",
				firstLine(step.Name, step.Uses), step.Env)
		}
	}
}
