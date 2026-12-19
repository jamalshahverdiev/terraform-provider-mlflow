package meta

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
)

// The acceptance test of the state that the last release wrote
// (TestAccReleasedState) follows the releases by hand: one constant names
// the release, and one configuration has what that release manages. These
// tests hold both to the changelog, which is where a release is written
// down.

const (
	// releasedStateTest is the file with the configuration of the test.
	releasedStateTest = "internal/provider/released_state_test.go"
	// releasedPin is the file that names the release.
	releasedPin = "internal/acctest/released.go"
)

var (
	fullRelease = regexp.MustCompile(`^\d+\.\d+\.\d+$`)
	// An entry of the changelog for something a release brought, which
	// TestReadmeAndChangelogNameEveryResource holds for everything the
	// provider registers.
	broughtEntry = regexp.MustCompile("(?m)^- (Resource|Data source) `(mlflow_[a-z_]+)`")
	// A block of the configuration of the test.
	configuredBlock = regexp.MustCompile(`(?m)^(resource|data) "(mlflow_[a-z_]+)" "`)
)

// releasedConfiguration returns the configuration that TestAccReleasedState
// applies with the last release.
func releasedConfiguration(t *testing.T) string {
	t.Helper()
	const start = "\nconst releasedConfiguration = `\n"
	_, rest, found := strings.Cut(read(t, releasedStateTest), start)
	if !found {
		t.Fatalf("%s has no `const releasedConfiguration`, written as one raw text", releasedStateTest)
	}
	configuration, _, closed := strings.Cut(rest, "`")
	if !closed {
		t.Fatalf("the configuration in %s does not end", releasedStateTest)
	}
	return configuration
}

// releasedStateProblems says what is wrong between the changelog, the
// release that the test of the released state is pinned to, and the
// configuration that it applies.
func releasedStateProblems(changelog, pinned, configuration string) []string {
	if !fullRelease.MatchString(pinned) {
		return []string{fmt.Sprintf("the test is pinned to %q, which is no full release: three numbers, as in 1.2.3", pinned)}
	}
	// The releases of the changelog, newest first, and the full ones among
	// them. A pre-release is none to pin: its state is not one that every
	// user has.
	var headings, full []string
	for _, heading := range releaseHeading.FindAllStringSubmatch(changelog, -1) {
		headings = append(headings, heading[1])
		if fullRelease.MatchString(heading[1]) {
			full = append(full, heading[1])
		}
	}
	at := slices.Index(full, pinned)
	if at < 0 {
		return []string{fmt.Sprintf("the test is pinned to %s, and the changelog has no section `## v%s`; "+
			"its full releases are %v", pinned, pinned, full)}
	}
	var problems []string
	if at > 0 {
		// The release that is being prepared has its heading and is in no
		// registry yet, so the pin may be one full release behind the newest
		// heading. Any heading above that release, the one of a pre-release
		// too, says that the release was published and that the next one is
		// prepared: a pre-release goes to the registries for good as a full
		// release does.
		next := full[at-1]
		if after := slices.Index(headings, next); after > 0 {
			problems = append(problems, fmt.Sprintf("the test is pinned to %s, and the changelog has %s and %s after it: "+
				"the pin was not moved after the release of %s. It moves in the first pull request after a release, "+
				"before the next one is prepared, a pre-release included", pinned, next, headings[0], next))
		}
	}

	// What the release and the ones before it brought.
	_, upToPinned, _ := strings.Cut(changelog, "\n## v"+pinned+"\n")
	brought := map[string]bool{}
	for _, entry := range broughtEntry.FindAllStringSubmatch(upToPinned, -1) {
		kind := "resource"
		if entry[1] == "Data source" {
			kind = "data"
		}
		brought[kind+" "+entry[2]] = true
	}
	configured := map[string]bool{}
	for _, block := range configuredBlock.FindAllStringSubmatch(configuration, -1) {
		configured[block[1]+" "+block[2]] = true
	}
	for _, block := range slices.Sorted(mapKeys(brought)) {
		if !configured[block] {
			kind, name, _ := strings.Cut(block, " ")
			problems = append(problems, fmt.Sprintf("the configuration of the test has no `%s %q`, which the changelog "+
				"lists for a release up to %s", kind, name, pinned))
		}
	}
	for _, block := range slices.Sorted(mapKeys(configured)) {
		if !brought[block] {
			kind, name, _ := strings.Cut(block, " ")
			problems = append(problems, fmt.Sprintf("the configuration of the test has `%s %q`, which the changelog "+
				"lists for no release up to %s: that release cannot apply it", kind, name, pinned))
		}
	}
	if len(brought) == 0 {
		problems = append(problems, fmt.Sprintf("the changelog lists no resource and no data source for a release up to %s; "+
			"the test no longer reads its entries", pinned))
	}
	return problems
}

// TestReleasedStateTestFollowsTheLastRelease: the test that applies a
// configuration with the last release and plans it with the working tree
// is about the release that users have, with everything that release
// manages.
func TestReleasedStateTestFollowsTheLastRelease(t *testing.T) {
	t.Parallel()
	for _, problem := range releasedStateProblems(read(t, "CHANGELOG.md"), acctest.LastRelease, releasedConfiguration(t)) {
		t.Errorf("%s (the release is named in %s, the configuration is in %s)", problem, releasedPin, releasedStateTest)
	}
	// The release is named once: the test of the state reads the constant.
	for _, path := range []string{releasedStateTest, releasedPin} {
		content := read(t, path)
		if path == releasedPin {
			content = strings.Replace(content, `const LastRelease = "`+acctest.LastRelease+`"`, "", 1)
		}
		if strings.Contains(content, `"`+acctest.LastRelease+`"`) {
			t.Errorf("%s:%d names the release %s a second time; acctest.LastRelease is the one place",
				path, lineOf(content, `"`+acctest.LastRelease+`"`), acctest.LastRelease)
		}
	}
	// The step that moves the release is written where the steps of a
	// release are, and in the guide.
	for _, path := range []string{"RELEASING.md", "AGENTS.md"} {
		for _, named := range []string{"LastRelease", releasedPin, releasedStateTest} {
			if !strings.Contains(read(t, path), named) {
				t.Errorf("%s does not name %s, which the first pull request after a release changes", path, named)
			}
		}
	}
}

func TestReleasedStateProblemsAreFound(t *testing.T) {
	t.Parallel()
	const (
		first = "## v0.1.0\n\n- Resource `mlflow_experiment`: an experiment.\n- Data source `mlflow_experiment`: one by its name.\n" +
			"- Data source `mlflow_server`: the server.\n- Every resource can be imported.\n"
		second = "## v0.2.0\n\n- Resource `mlflow_gateway_secret`: a secret.\n\n"
		third  = "## v0.3.0\n\n- Data source `mlflow_gateway_secret`: a secret.\n\n"
		header = "# Changelog\n\n## Unreleased\n\n"
		// The pre-release of a release has a section until the release takes
		// it in.
		candidate = "## v0.2.0-rc.1\n\n- Resource `mlflow_gateway_secret`: a secret.\n\n"
		// The pre-release of the release after the second.
		later = "## v0.3.0-rc.1\n\n- Data source `mlflow_gateway_secret`: a secret.\n\n"

		ofTheFirst = "resource \"mlflow_experiment\" \"this\" {\n}\n\nresource \"mlflow_experiment\" \"bare\" {\n}\n\n" +
			"data \"mlflow_experiment\" \"this\" {\n}\n\ndata \"mlflow_server\" \"this\" {}\n"
		ofTheSecond = ofTheFirst + "\nresource \"mlflow_gateway_secret\" \"this\" {\n}\n"
	)
	tests := []struct {
		name          string
		changelog     string
		pinned        string
		configuration string
		want          []string
	}{
		{name: "the one release", changelog: header + first, pinned: "0.1.0", configuration: ofTheFirst},
		{
			name:      "what is not released yet is nothing the configuration has to have",
			changelog: header + "- Resource `mlflow_gateway_secret`: a secret.\n\n" + first, pinned: "0.1.0", configuration: ofTheFirst,
		},
		{
			// The pull request that prepares 0.2.0 cannot move the pin: no
			// registry has 0.2.0 yet.
			name: "the next release is prepared", changelog: header + second + first, pinned: "0.1.0", configuration: ofTheFirst,
		},
		{
			name: "a pre-release is no release to follow", changelog: header + candidate + first, pinned: "0.1.0",
			configuration: ofTheFirst,
		},
		{
			name: "the pin was moved after the release", changelog: header + second + first, pinned: "0.2.0",
			configuration: ofTheSecond,
		},
		{
			name: "the pin was moved and the configuration was not", changelog: header + second + first, pinned: "0.2.0",
			configuration: ofTheFirst,
			want: []string{"the configuration of the test has no `resource \"mlflow_gateway_secret\"`, which the changelog " +
				"lists for a release up to 0.2.0"},
		},
		{
			// A state of the last release has what the releases before it
			// brought, and a configuration that follows the last one keeps it.
			name: "the pin was moved, and what an older release brought left the configuration", changelog: header + second + first,
			pinned: "0.2.0", configuration: strings.Replace(ofTheSecond, "data \"mlflow_server\" \"this\" {}\n", "", 1),
			want: []string{"the configuration of the test has no `data \"mlflow_server\"`, which the changelog lists for a " +
				"release up to 0.2.0"},
		},
		{
			name: "the step was forgotten and the release after it is prepared", changelog: header + third + second + first,
			pinned: "0.1.0", configuration: ofTheFirst,
			want: []string{"the test is pinned to 0.1.0, and the changelog has 0.2.0 and 0.3.0 after it: the pin was not " +
				"moved after the release of 0.2.0. It moves in the first pull request after a release, before the next one " +
				"is prepared, a pre-release included"},
		},
		{
			// A pre-release is published in both registries for good, like
			// a full release: it is not prepared with a state nobody tested.
			name:      "the step was forgotten and a pre-release of the release after it is prepared",
			changelog: header + later + second + first, pinned: "0.1.0", configuration: ofTheFirst,
			want: []string{"the test is pinned to 0.1.0, and the changelog has 0.2.0 and 0.3.0-rc.1 after it: the pin was " +
				"not moved after the release of 0.2.0. It moves in the first pull request after a release, before the " +
				"next one is prepared, a pre-release included"},
		},
		{
			name:      "the pin was moved, and a pre-release of the next release is prepared",
			changelog: header + later + second + first, pinned: "0.2.0", configuration: ofTheSecond,
		},
		{
			// The second pre-release of the release that follows the pin: the
			// first one is published, and neither has a state to follow.
			name:      "two pre-releases of the next release",
			changelog: header + strings.Replace(candidate, "rc.1", "rc.2", 1) + candidate + first, pinned: "0.1.0",
			configuration: ofTheFirst,
		},
		{
			name: "a resource of the release is not in the configuration", changelog: header + first, pinned: "0.1.0",
			configuration: "resource \"mlflow_experiment\" \"this\" {\n}\n\ndata \"mlflow_server\" \"this\" {}\n",
			want: []string{"the configuration of the test has no `data \"mlflow_experiment\"`, which the changelog lists " +
				"for a release up to 0.1.0"},
		},
		{
			name: "the configuration has what the release does not", changelog: header + second + first, pinned: "0.1.0",
			configuration: ofTheSecond,
			want: []string{"the configuration of the test has `resource \"mlflow_gateway_secret\"`, which the changelog " +
				"lists for no release up to 0.1.0: that release cannot apply it"},
		},
		{
			name: "a release the changelog does not have", changelog: header + first, pinned: "0.2.0", configuration: ofTheFirst,
			want: []string{"the test is pinned to 0.2.0, and the changelog has no section `## v0.2.0`; its full releases are [0.1.0]"},
		},
		{
			name: "a pre-release", changelog: header + candidate + first, pinned: "0.2.0-rc.1", configuration: ofTheSecond,
			want: []string{"the test is pinned to \"0.2.0-rc.1\", which is no full release: three numbers, as in 1.2.3"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := releasedStateProblems(tc.changelog, tc.pinned, tc.configuration); !slices.Equal(got, tc.want) {
				t.Errorf("releasedStateProblems() =\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(tc.want, "\n  "))
			}
		})
	}
}
