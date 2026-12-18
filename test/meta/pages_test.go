package meta

import (
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// repositoryPages are the pages that are read on GitHub and nowhere else.
func repositoryPages(t *testing.T) []string {
	t.Helper()
	return append([]string{"README.md", "CHANGELOG.md", "AGENTS.md", "RELEASING.md", "CONTRIBUTING.md", "SECURITY.md"},
		glob(t, ".github/*.md")...)
}

var (
	codeFence = regexp.MustCompile("(?ms)^ *```.*?^ *```")
	codeSpan  = regexp.MustCompile("`[^`\n]*`")
	// The target of a link. A link text may be code, which is why the text
	// is not part of the expression.
	linkTarget = regexp.MustCompile(`\]\(([^()\s]+)\)`)
	heading    = regexp.MustCompile(`(?m)^#+ +(.+)$`)
	anchorTag  = regexp.MustCompile(`<a id="([^"]+)">`)
	// What GitHub and both registries leave out of the anchor of a heading.
	notInAnchor = regexp.MustCompile(`[^\p{L}\p{N} _-]`)
	elsewhere   = regexp.MustCompile(`^(https?|mailto):`)
)

// linksOf returns the targets of the links of a page. What is in a code
// block or a code span is an example and no link.
func linksOf(page string) []string {
	text := codeSpan.ReplaceAllString(codeFence.ReplaceAllString(page, ""), "")
	matches := linkTarget.FindAllStringSubmatch(text, -1)
	targets := make([]string, len(matches))
	for i, match := range matches {
		targets[i] = match[1]
	}
	return targets
}

// anchorsOf returns the anchors of a page: one for each heading, and those
// the documentation generator writes for nested attributes.
func anchorsOf(page string) []string {
	headings := heading.FindAllStringSubmatch(codeFence.ReplaceAllString(page, ""), -1)
	anchors := make([]string, 0, len(headings))
	for _, match := range headings {
		text := notInAnchor.ReplaceAllString(strings.ToLower(match[1]), "")
		anchors = append(anchors, strings.ReplaceAll(text, " ", "-"))
	}
	for _, match := range anchorTag.FindAllStringSubmatch(page, -1) {
		anchors = append(anchors, match[1])
	}
	return anchors
}

// registryPage is a page the registries show: the index, or one in a
// directory they know.
var registryPage = regexp.MustCompile(`^docs/(index|(guides|resources|data-sources)/[a-z_-]+)\.md$`)

// brokenLink says what is wrong with a link of a page, or nothing.
func brokenLink(t *testing.T, page, target string) string {
	t.Helper()
	if elsewhere.MatchString(target) {
		return ""
	}
	file, anchor, _ := strings.Cut(target, "#")
	linked := page
	if file != "" {
		linked = path.Join(path.Dir(page), file)
		if strings.HasPrefix(file, "/") || !exists(linked) {
			return "there is no such file"
		}
	}
	// Both registries resolve a link to another page of the documentation as
	// GitHub does, with the extension .md or without. They have no other
	// file of the repository.
	if strings.HasPrefix(page, "docs/") && !registryPage.MatchString(linked) {
		return "the registries do not show that file"
	}
	if anchor != "" && !slices.Contains(anchorsOf(read(t, linked)), anchor) {
		return "the page has no such heading"
	}
	return ""
}

// TestLinksLeadSomewhere: a link to another page or heading of this
// repository has to have something at its end, on GitHub and, for what is in
// docs/, in the registries.
func TestLinksLeadSomewhere(t *testing.T) {
	t.Parallel()
	checked := 0
	for _, page := range slices.Concat(repositoryPages(t), walk(t, "docs")) {
		content := read(t, page)
		for _, target := range linksOf(content) {
			if elsewhere.MatchString(target) {
				continue
			}
			checked++
			if broken := brokenLink(t, page, target); broken != "" {
				t.Errorf("%s:%d links to %q: %s", page, lineOf(content, "]("+target+")"), target, broken)
			}
		}
	}
	if checked < 40 {
		t.Errorf("only %d links were checked; the test no longer reads what it should", checked)
	}
}

func TestBrokenLinksAreFound(t *testing.T) {
	t.Parallel()
	const guide = "docs/guides/compatibility.md"
	for _, tc := range []struct {
		page, target string
		broken       bool
	}{
		{"docs/index.md", "guides/compatibility.md", false},
		{"docs/index.md", "guides/compatibility.md#mlflow", false},
		{"docs/index.md", "#schema", false},
		{"docs/index.md", "https://mlflow.org", false},
		{guide, "../resources/webhook.md#nestedatt--events", false},
		{guide, "authentication.md", false},
		{"README.md", "docs/index.md", false},
		// Without the extension the registries find the page, and GitHub
		// does not.
		{guide, "../resources/webhook", true},
		{guide, "../resources/nothing.md", true},
		{guide, "../resources/webhook.md#nothing", true},
		{guide, "/docs/resources/webhook.md", true},
		{guide, "../../README.md", true},
		{"docs/index.md", "resources", true},
	} {
		if broken := brokenLink(t, tc.page, tc.target); (broken != "") != tc.broken {
			t.Errorf("a link from %s to %q: %q, want it broken: %t", tc.page, tc.target, broken, tc.broken)
		}
	}
	const page = "See [a](b.md) and [`c`](d.md#e).\n\n```terraform\nx = [1](no.md)\n```\n\n`[f](no.md)`\n"
	if got, want := linksOf(page), []string{"b.md", "d.md#e"}; !slices.Equal(got, want) {
		t.Errorf("linksOf() = %q, want %q", got, want)
	}
}

// TestIndexLinksToEveryPage: the first page a user opens leads to each of the
// others, and so does the README to what it says the provider manages.
func TestIndexLinksToEveryPage(t *testing.T) {
	t.Parallel()
	fromIndex, fromReadme := linksOf(read(t, "docs/index.md")), linksOf(read(t, "README.md"))
	for _, page := range walk(t, "docs") {
		if link := strings.TrimPrefix(page, "docs/"); page != "docs/index.md" && !slices.Contains(fromIndex, link) {
			t.Errorf("docs/index.md has no link to %s", link)
		}
		if !slices.Contains(fromReadme, page) {
			t.Errorf("README.md has no link to %s", page)
		}
	}
}

// A file of a page, as the generator leaves it in a text that had a link.
var pageFile = regexp.MustCompile(`[\w./-]+\.md\b`)

// TestNoFrontMatterNamesAFile: the description in the front matter of a page
// is plain text. The generator writes the description of a schema there and
// makes of a link its text followed by its target, which is a file name in
// the middle of a sentence. So the description of a resource or a data
// source has no link to a page; the body of the page has them.
func TestNoFrontMatterNamesAFile(t *testing.T) {
	t.Parallel()
	for _, page := range walk(t, "docs") {
		matter, _, closed := strings.Cut(strings.TrimPrefix(read(t, page), "---\n"), "\n---\n")
		var header struct {
			Description string `yaml:"description"`
		}
		if err := yaml.Unmarshal([]byte(matter), &header); !closed || err != nil || header.Description == "" {
			t.Errorf("%s has no front matter with a description (%v)", page, err)
			continue
		}
		if file := pageFile.FindString(header.Description); file != "" {
			t.Errorf("the description in the front matter of %s names the file %s: take the link out of the "+
				"description of the schema, and link from the text of the page", page, file)
		}
	}
}

// What a value that is a choice is called in a sentence: the `what` of a
// `choice` in the provider.
var choiceKind = regexp.MustCompile(`\bwhat:\s+"([^"]+)"`)

// TestCompatibilityGuideNamesWhatIsLeftToANewerServer: the provider refuses
// in the plan what no tested release has, and leaves it to a server that is
// newer than all of them. The guide lists what is left. Each such check
// stands behind the same condition, so a file that has the condition and is
// not known here is a check the guide does not name yet.
func TestCompatibilityGuideNamesWhatIsLeftToANewerServer(t *testing.T) {
	t.Parallel()
	const condition = "capability.Newest().Less("
	_, paragraph, found := strings.Cut(capability.Guide(), "**A server newer than")
	if !found {
		t.Fatal("the compatibility guide has no paragraph about a server newer than the tested releases")
	}
	paragraph, _, _ = strings.Cut(paragraph, "\n\n")
	paragraph = strings.Join(strings.Fields(paragraph), " ")

	// The events of a webhook are checked in a function of their own, and
	// every other choice through the `choice` that names it.
	left := []string{"events"}
	var leaving []string
	for _, file := range glob(t, "internal/provider/*.go") {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		source := read(t, file)
		if strings.Contains(source, condition) {
			leaving = append(leaving, path.Base(file))
		}
		for _, kind := range choiceKind.FindAllStringSubmatch(source, -1) {
			left = append(left, kind[1])
		}
	}
	if want := []string{"choice.go", "webhook_resource.go"}; !slices.Equal(leaving, want) {
		t.Errorf("the files of the provider that leave a check to a newer server are %v, want %v: say in the "+
			"compatibility guide what else is left to such a server, and here where", leaving, want)
	}
	if len(left) == 1 {
		t.Fatal("no choice was found in the provider; the test reads the source wrong")
	}
	for _, kind := range left {
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(kind) + `\b`).MatchString(paragraph) {
			t.Errorf("the compatibility guide does not say that the %s is left to a server newer than the tested "+
				"releases:\n%s", kind, paragraph)
		}
	}
}

// TestPagesNameMakeTargetsThatExist: a command that a contributor copies from
// the README or the guide to contributing.
func TestPagesNameMakeTargetsThatExist(t *testing.T) {
	t.Parallel()
	targets, found := makeTargets(t), 0
	for _, page := range []string{"README.md", "CONTRIBUTING.md", ".github/pull_request_template.md"} {
		for _, call := range regexp.MustCompile("(?m)(?:^|`)make ((?:[a-z-]+ ?)+)").FindAllStringSubmatch(read(t, page), -1) {
			for target := range strings.FieldsSeq(call[1]) {
				found++
				if !targets[target] {
					t.Errorf("%s calls `make %s`, which is no target of the Makefile", page, target)
				}
			}
		}
	}
	if found < 10 {
		t.Errorf("only %d targets were found; the test no longer reads what it should", found)
	}
}

// issueForm is the part of an issue form of GitHub that these tests read.
type issueForm struct {
	Name, Description string
	Body              []struct {
		Type, ID   string
		Attributes struct {
			Label, Description, Value string
			Options                   []struct {
				Label    string
				Required bool
			}
		}
		Validations struct{ Required bool }
	}
}

// TestIssueFormsAskWhatDecidesABug: what the provider does depends on the
// release of the server, how it is deployed, the CLI and its own version. A
// report without them starts with a question. And an issue is public, which
// the form says before anything can be pasted into it.
func TestIssueFormsAskWhatDecidesABug(t *testing.T) {
	t.Parallel()
	for _, form := range []string{"bug", "feature"} {
		var parsed issueForm
		if err := yaml.Unmarshal([]byte(read(t, ".github/ISSUE_TEMPLATE/"+form+".yml")), &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed.Name == "" || parsed.Description == "" || len(parsed.Body) == 0 {
			t.Fatalf("the form %q has no name, no description or no body, and GitHub does not show it", form)
		}
		if first := parsed.Body[0]; first.Type != "markdown" || !strings.Contains(first.Attributes.Value, "passwords, tokens") {
			t.Errorf("the form %q does not start with a warning about secrets", form)
		}
		required := map[string]bool{}
		for _, field := range parsed.Body[1:] {
			if _, twice := required[field.ID]; twice || field.ID == "" || field.Attributes.Label == "" && field.Type != "checkboxes" {
				t.Errorf("the form %q has a field without an id or a label, or the id %q twice", form, field.ID)
			}
			required[field.ID] = field.Validations.Required
		}
		for _, id := range []string{"provider", "cli", "mlflow", "server"} {
			if must, asked := required[id]; !asked || form == "bug" && !must {
				t.Errorf("the form %q asks for %q: %t, and requires it: %t", form, id, asked, must)
			}
		}
	}
	// What the form asks to run works as it is printed.
	bug := read(t, ".github/ISSUE_TEMPLATE/bug.yml")
	if strings.Contains(bug, "data.mlflow_server.this") && !strings.Contains(bug, `data "mlflow_server" "this" {}`) {
		t.Error("the form for a bug has an output of a data source that it does not declare")
	}
	const report = "https://github.com/jamalshahverdiev/terraform-provider-mlflow/security/advisories/new"
	for _, page := range []string{"SECURITY.md", ".github/ISSUE_TEMPLATE/config.yml"} {
		if !strings.Contains(read(t, page), report) {
			t.Errorf("%s does not lead to %s, where a vulnerability is reported privately", page, report)
		}
	}
}
