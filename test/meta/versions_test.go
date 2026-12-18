package meta

import (
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/provider"
)

// mention is a release that a text names, and where.
type mention struct {
	release string
	line    int
}

var (
	// An MLflow release named in prose, in a variable or in an image tag:
	// the word, at most sixty characters that are not digits, then the
	// number, of three parts or of two. The characters between may include
	// the end of a line, because prose is wrapped, and may not include the
	// bar of a table, because the cells of a row are about different
	// things. Releases that follow in a list ("3.14.0, 3.15.2 and 3.18.1")
	// are part of the same mention.
	mlflowMention = regexp.MustCompile(
		`(?i)mlflow[^0-9|]{0,60}?\bv?(\d+\.\d+(?:\.\d+)?)((?:(?:,| and| or| to)+\s+v?\d+\.\d+(?:\.\d+)?)*)`)
	// The number first: "release 3.14.0 of MLflow".
	mlflowMentionAfter = regexp.MustCompile(`(?i)\bv?(\d+\.\d+(?:\.\d+)?)\s+(?:release\s+)?of\s+mlflow`)
	releaseNumber      = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?`)
)

// constraintLine is how the version constraint of a provider starts. In a
// required_providers block it follows the name "mlflow" and is about the
// provider.
var constraintLine = regexp.MustCompile(`\n *version *= *"[^"\n]*$`)

// mlflowMentions returns every MLflow release a text names. Numbers that
// go on as a fourth are an IP address, the number in "api/2.0" is the
// version of the API, and a version constraint names a release of the
// provider.
func mlflowMentions(text string) []mention {
	var found []mention
	lineAt := func(offset int) int { return strings.Count(text[:offset], "\n") + 1 }
	for _, match := range mlflowMention.FindAllStringSubmatchIndex(text, -1) {
		start, end := match[2], match[3]
		if rest := text[end:]; len(rest) > 1 && rest[0] == '.' && rest[1] >= '0' && rest[1] <= '9' {
			continue
		}
		if strings.HasSuffix(text[:start], "api/") || constraintLine.MatchString(text[:start]) {
			continue
		}
		found = append(found, mention{release: text[start:end], line: lineAt(start)})
		for _, next := range releaseNumber.FindAllStringIndex(text[match[4]:match[5]], -1) {
			found = append(found, mention{release: text[match[4]+next[0] : match[4]+next[1]], line: lineAt(match[4] + next[0])})
		}
	}
	for _, match := range mlflowMentionAfter.FindAllStringSubmatchIndex(text, -1) {
		found = append(found, mention{release: text[match[2]:match[3]], line: lineAt(match[2])})
	}
	return found
}

// mlflowReleases returns the releases of mlflowMentions alone.
func mlflowReleases(text string) []string {
	return releasesOf(mlflowMentions(text))
}

func releasesOf(mentions []mention) []string {
	releases := make([]string, 0, len(mentions))
	for _, found := range mentions {
		releases = append(releases, found.release)
	}
	return releases
}

func TestMlflowReleasesAreFound(t *testing.T) {
	t.Parallel()
	tests := []struct {
		text string
		want []string
	}{
		{"MLFLOW_VERSION ?= 3.18.1", []string{"3.18.1"}},
		{"image: ghcr.io/mlflow/mlflow:v3.14.0-full", []string{"3.14.0"}},
		{"          - mlflow: 3.15.2", []string{"3.15.2"}},
		{"          - mlflow: 3.15.2\n            cli: tofu\n            cli-version: 1.13.11", []string{"3.15.2"}},
		{"set MLFLOW_VERSION, for example 3.18.1}-full", []string{"3.18.1"}},
		{"tested against MLflow 3.14.0, 3.15.2 and 3.18.1 on every change", []string{"3.14.0", "3.15.2", "3.18.1"}},
		{"tested against MLflow 3.14.0,\n3.15.2 and\n3.18.1 on every change", []string{"3.14.0", "3.15.2", "3.18.1"}},
		{"needs MLflow 3.14.0 or newer and Terraform 1.17.1", []string{"3.14.0"}},
		{"MLflow release of the server, such as `3.18.1`;", []string{"3.18.1"}},
		{"make testacc MLFLOW_VERSION=3.15.2 TF_CLI=tofu", []string{"3.15.2"}},
		{"# MLFLOW_VERSION selects the release (for example 3.18.1). COMPOSE_PROJECT_NAME", []string{"3.18.1"}},
		// A release without its patch number is a release all the same.
		{"The provider needs MLflow 3.13 or newer", []string{"3.13"}},
		// Prose is wrapped where the line is full.
		{"Every change is tested against real servers of MLflow\n3.13.0 and newer", []string{"3.13.0"}},
		{"MLflow\n3.3.0", []string{"3.3.0"}},
		{"supports release 3.13.0 of MLflow and newer", []string{"3.13.0"}},
		{"the 3.13 release of MLflow", []string{"3.13"}},
		{"Terraform 1.17.1 and OpenTofu 1.13.9", nil},
		{"| Webhooks | 3.3.0 | a database |", nil},
		{"| Objects | In MLflow since | The server also needs |\n|---|---|---|\n| Webhooks | 3.3.0 | a database |", nil},
		{`export MLFLOW_ACC_PLAIN_URL="http://127.0.0.1:${PLAIN_PORT:-5001}"`, nil},
		{"      - mlflow\n      - server\n      - --host=0.0.0.0", nil},
		{"    mlflow = {\n      source  = \"a/mlflow\"\n      version = \"~> 0.1.0\"\n    }", nil},
		{"MLflow serves it under `/api/3.0/mlflow/server-info`", nil},
	}
	for _, tc := range tests {
		if got := mlflowReleases(tc.text); !slices.Equal(got, tc.want) {
			t.Errorf("mlflowReleases(%q) = %v, want %v", tc.text, got, tc.want)
		}
	}
}

// testedReleases returns the tested MLflow releases as text.
func testedReleases() []string {
	versions := capability.Tested()
	releases := make([]string, len(versions))
	for i, version := range versions {
		releases[i] = version.String()
	}
	return releases
}

// pinningFiles are the files that may name an MLflow release: everything
// that configures or documents what the provider is tested against. Go
// files are left out; the list of tested releases itself is one of them.
func pinningFiles(t *testing.T) []string {
	t.Helper()
	return slices.Concat(
		[]string{"Makefile", "README.md", "AGENTS.md", "CHANGELOG.md", "CONTRIBUTING.md", "SECURITY.md"},
		walk(t, ".github/ISSUE_TEMPLATE"),
		workflows(t),
		walk(t, "test/server"), walk(t, "hack"), walk(t, "docs"), walk(t, "templates"), walk(t, "examples"),
	)
}

// boundaries returns the releases between the tested ones at which the
// table of capabilities says that MLflow changed. The docs name them to say
// from which release on something works.
func boundaries() []string {
	var releases []string
	for _, row := range capability.Table() {
		if capability.Oldest().Less(row.Since) {
			releases = append(releases, row.Since.String())
		}
	}
	return releases
}

// TestNothingPinsAnotherMLflowRelease: the tested releases are named in
// one Go table. Every other place that names an MLflow release has to name
// one of them, or a new release would be tested in one place and documented
// in another. A text may also name a release at which the same table says
// that something changed; what is run may not.
func TestNothingPinsAnotherMLflowRelease(t *testing.T) {
	t.Parallel()
	tested := testedReleases()
	mentions := 0
	for _, path := range pinningFiles(t) {
		allowed := tested
		if filepath.Ext(path) == ".md" || strings.HasSuffix(path, ".md.tmpl") {
			allowed = slices.Concat(tested, boundaries())
		}
		for _, found := range mlflowMentions(read(t, path)) {
			mentions++
			if !slices.Contains(allowed, found.release) {
				t.Errorf("%s:%d names MLflow %s, which is not one of the releases %v",
					path, found.line, found.release, allowed)
			}
		}
	}
	if mentions < 10 {
		t.Errorf("only %d mentions of an MLflow release were found; the test no longer reads what it should", mentions)
	}
}

// newestTested returns the newest tested MLflow release as text.
func newestTested() string {
	return capability.Newest().String()
}

func TestMakefileDefaultsToTheNewestTestedRelease(t *testing.T) {
	t.Parallel()
	match := regexp.MustCompile(`(?m)^MLFLOW_VERSION \?= (\S+)$`).FindStringSubmatch(read(t, "Makefile"))
	if match == nil {
		t.Fatal("the Makefile has no `MLFLOW_VERSION ?= <release>` line")
	}
	if newest := capability.Newest().String(); match[1] != newest {
		t.Errorf("the Makefile defaults to MLflow %s; the newest tested release is %s", match[1], newest)
	}
}

// TestEveryTestedReleaseHasALane: the acceptance matrix runs exactly the
// releases the docs call tested.
func TestEveryTestedReleaseHasALane(t *testing.T) {
	t.Parallel()
	var lanes []string
	for _, row := range matrix(t) {
		if !slices.Contains(lanes, row["mlflow"]) {
			lanes = append(lanes, row["mlflow"])
		}
	}
	tested := testedReleases()
	slices.Sort(lanes)
	slices.Sort(tested)
	if !slices.Equal(lanes, tested) {
		t.Errorf("the acceptance matrix runs MLflow %v; the tested releases are %v", lanes, tested)
	}
}

func scriptFloor(t *testing.T, variable string) string {
	t.Helper()
	match := regexp.MustCompile(`(?m)^` + variable + `=(\d+\.\d+\.\d+)$`).FindStringSubmatch(read(t, "hack/testacc.sh"))
	if match == nil {
		t.Fatalf("hack/testacc.sh has no `%s=<release>` line", variable)
	}
	return match[1]
}

// TestCLIFloorsAgree: the oldest supported Terraform and OpenTofu are
// stated in the code the docs are rendered from, enforced by the script
// that runs the acceptance tests and proven by a lane of the matrix. The
// three have to name the same releases.
func TestCLIFloorsAgree(t *testing.T) {
	t.Parallel()
	tests := []struct {
		cli, name, variable, floor string
	}{
		{cli: "terraform", name: "Terraform", variable: "TERRAFORM_FLOOR", floor: capability.OldestTerraform},
		{cli: "tofu", name: "OpenTofu", variable: "TOFU_FLOOR", floor: capability.OldestOpenTofu},
	}
	rows := matrix(t)
	for _, tc := range tests {
		t.Run(tc.cli, func(t *testing.T) {
			t.Parallel()
			if got := scriptFloor(t, tc.variable); got != tc.floor {
				t.Errorf("hack/testacc.sh refuses %s below %s; the supported floor is %s", tc.name, got, tc.floor)
			}
			floor, err := capability.ParseVersion(tc.floor)
			if err != nil {
				t.Fatal(err)
			}
			tested, newer := false, false
			for _, row := range rows {
				if row["cli"] != tc.cli {
					continue
				}
				version, err := capability.ParseVersion(row["cli-version"])
				if err != nil {
					t.Fatalf("matrix row %v: %v", row, err)
				}
				switch order := version.Compare(floor); {
				case order < 0:
					t.Errorf("the matrix runs %s %s, older than the floor %s; the script would refuse it",
						tc.name, version, tc.floor)
				case order == 0:
					tested = true
				default:
					newer = true
				}
			}
			if !tested {
				t.Errorf("no lane runs %s %s, the oldest supported release: %s", tc.name, tc.floor, describe(rows))
			}
			if !newer {
				t.Errorf("no lane runs a %s newer than the floor %s: %s", tc.name, tc.floor, describe(rows))
			}
			row := "| " + tc.name + " | " + tc.floor + " |"
			for _, path := range []string{"docs/guides/compatibility.md", "README.md"} {
				if !strings.Contains(read(t, path), row) {
					t.Errorf("%s lacks the table row %q", path, row)
				}
			}
		})
	}
}

var cliRelease = regexp.MustCompile(`^\s[^0-9]{0,40}?\bv?(\d+\.\d+(?:\.\d+)?)`)

// cliMentions returns the releases a text names for a CLI: the name as a
// word of prose or of a table, then a number, within forty characters and
// before one of the others is named, whose number it would be.
func cliMentions(text, name string, others ...string) []mention {
	var found []mention
	for offset := 0; ; {
		index := strings.Index(text[offset:], name)
		if index < 0 {
			return found
		}
		offset += index + len(name)
		match := cliRelease.FindStringSubmatchIndex(text[offset:])
		if match == nil {
			continue
		}
		between := text[offset : offset+match[2]]
		if slices.ContainsFunc(others, func(other string) bool { return strings.Contains(between, other) }) {
			continue
		}
		found = append(found, mention{
			release: text[offset+match[2] : offset+match[3]],
			line:    strings.Count(text[:offset+match[2]], "\n") + 1,
		})
	}
}

func TestCLIMentionsAreFound(t *testing.T) {
	t.Parallel()
	const terraform, tofu = "Terraform", "OpenTofu"
	tests := []struct {
		text          string
		wantTerraform []string
		wantTofu      []string
	}{
		{"Supported CLIs: Terraform 1.17.1 and newer, OpenTofu 1.13.9 and newer.", []string{"1.17.1"}, []string{"1.13.9"}},
		{"| Terraform | 1.17.1 |\n| OpenTofu | 1.13.9 |", []string{"1.17.1"}, []string{"1.13.9"}},
		{"needs Terraform\n1.11 or OpenTofu v1.11.0", []string{"1.11"}, []string{"1.11.0"}},
		{"Terraform or OpenTofu 1.13.9", nil, []string{"1.13.9"}},
		{"A Terraform and OpenTofu provider for MLflow 3.14.0", nil, nil},
		{"terraform-plugin-framework v1.19.0 and terraform_version: 1.17.3", nil, nil},
	}
	for _, tc := range tests {
		got := releasesOf(cliMentions(tc.text, terraform, tofu, "MLflow"))
		if !slices.Equal(got, tc.wantTerraform) {
			t.Errorf("Terraform releases in %q = %v, want %v", tc.text, got, tc.wantTerraform)
		}
		got = releasesOf(cliMentions(tc.text, tofu, terraform, "MLflow"))
		if !slices.Equal(got, tc.wantTofu) {
			t.Errorf("OpenTofu releases in %q = %v, want %v", tc.text, got, tc.wantTofu)
		}
	}
}

// writeOnlyNote is what the documentation generator puts on the page of
// every resource with a write-only attribute. The release in it is not the
// repository's to choose, and both supported CLIs are newer.
const writeOnlyNote = "are supported in Terraform 1.11 and later."

// TestNothingNamesAnotherCLIRelease: what the README, the changelog and the
// docs say about Terraform and OpenTofu releases has to be a release the
// acceptance tests run: the oldest supported one or another lane of the
// matrix.
func TestNothingNamesAnotherCLIRelease(t *testing.T) {
	t.Parallel()
	rows := matrix(t)
	clis := []struct {
		cli, name, other, floor string
	}{
		{"terraform", "Terraform", "OpenTofu", capability.OldestTerraform},
		{"tofu", "OpenTofu", "Terraform", capability.OldestOpenTofu},
	}
	files := slices.Concat(
		[]string{"README.md", "CHANGELOG.md", "AGENTS.md"}, walk(t, "docs"), walk(t, "templates"), walk(t, "examples"),
	)
	mentions := 0
	for _, tc := range clis {
		known := []string{tc.floor}
		for _, row := range rows {
			if row["cli"] == tc.cli {
				known = append(known, row["cli-version"])
			}
		}
		for _, path := range files {
			content := read(t, path)
			if strings.HasPrefix(path, "docs/") {
				content = strings.ReplaceAll(content, writeOnlyNote, "")
			}
			for _, found := range cliMentions(content, tc.name, tc.other, "MLflow") {
				mentions++
				if !slices.Contains(known, found.release) {
					t.Errorf("%s:%d names %s %s; the oldest supported release is %s and the acceptance tests run %v",
						path, found.line, tc.name, found.release, tc.floor, known)
				}
			}
		}
	}
	if mentions < 6 {
		t.Errorf("only %d mentions of a CLI release were found; the test no longer reads what it should", mentions)
	}
}

var mlflowVariable = regexp.MustCompile(`\bMLFLOW_[A-Z0-9_]+\b`)

// TestDocsNameOnlyVariablesTheProviderReads: a variable the provider does
// not read, such as a misspelt one, would send a user looking for a setting
// that does nothing. The README and the development guide also name the
// variables of the test servers. Some variables are settings of the MLflow
// server itself, which an error of the provider or the page of a resource
// tells the user to change.
func TestDocsNameOnlyVariablesTheProviderReads(t *testing.T) {
	t.Parallel()
	provided := slices.Collect(maps.Values(provider.EnvironmentVariables()))
	const hosts = "MLFLOW_SERVER_ALLOWED_HOSTS"
	// What a server needs before it can call a webhook, and keep its
	// secret. The test servers are started with each of them, which is what
	// shows that MLflow reads it under this name.
	webhooks := []string{
		"MLFLOW_WEBHOOK_ALLOWED_SCHEMES", "MLFLOW_WEBHOOK_ALLOW_PRIVATE_IPS", "MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY",
	}
	// What `mlflow gc` needs on a server with workspaces, which the guide to
	// soft delete says.
	const workspaces = "MLFLOW_ENABLE_WORKSPACES"
	// What a server keeps the values of gateway secrets under, which the
	// test servers are started with; and the switch of the AI Gateway, which
	// they are not: a server that was started with it switched off names the
	// variable itself, in the answer that was recorded from it.
	const passphrase, gatewaySwitch = "MLFLOW_CRYPTO_KEK_PASSPHRASE", capability.GatewaySwitch
	// What a server needs before a gateway secret may name an address of a
	// private network, as the one of a model that is hosted there. The test
	// servers are started with both, for the receiver that stands in for
	// such a model.
	addresses := []string{"MLFLOW_GATEWAY_API_BASE_ALLOWED_SCHEMES", "MLFLOW_GATEWAY_API_BASE_ALLOW_PRIVATE_IPS"}
	ofTheServer := slices.Concat([]string{hosts, workspaces, passphrase, gatewaySwitch}, webhooks, addresses)
	development := []string{"MLFLOW_VERSION", "MLFLOW_ACC_SERVERS"}
	files := map[string][]string{"README.md": development, "AGENTS.md": development, "CHANGELOG.md": nil}
	for _, path := range slices.Concat(walk(t, "docs"), walk(t, "templates"), walk(t, "examples")) {
		files[path] = nil
	}
	named := map[string]bool{}
	for path, also := range files {
		content := read(t, path)
		for _, match := range mlflowVariable.FindAllStringIndex(content, -1) {
			variable := content[match[0]:match[1]]
			named[variable] = true
			if slices.Contains(ofTheServer, variable) {
				continue
			}
			if !slices.Contains(provided, variable) && !slices.Contains(also, variable) {
				t.Errorf("%s:%d names %s, which the provider does not read; it reads %v",
					path, strings.Count(content[:match[0]], "\n")+1, variable, slices.Sorted(slices.Values(provided)))
			}
		}
	}
	// The pages must go on naming what the errors name, and the reverse.
	if key := "MLFLOW_WEBHOOK_SECRET_ENCRYPTION_KEY"; !strings.Contains(read(t, "internal/provider/webhook.go"), key) {
		t.Errorf("the error about a secret the server cannot decrypt does not name %s", key)
	}
	for _, path := range []string{"internal/client/server.go", "templates/guides/authentication.md.tmpl"} {
		if !strings.Contains(read(t, path), hosts) {
			t.Errorf("%s does not name %s", path, hosts)
		}
	}
	page, compose := read(t, "templates/resources/webhook.md.tmpl"), readCompose(t)
	for _, variable := range webhooks {
		if !strings.Contains(page, "`"+variable+"`") {
			t.Errorf("the page of mlflow_webhook does not name %s", variable)
		}
		for _, server := range acctest.Servers() {
			if compose.Services[string(server)].Environment[variable] == "" {
				t.Errorf("the test server %q runs without %s, which the page of mlflow_webhook tells users to set",
					server, variable)
			}
		}
	}
	gatewayGuide := read(t, "templates/guides/ai-gateway.md.tmpl")
	for _, variable := range addresses {
		if !strings.Contains(gatewayGuide, "`"+variable+"`") {
			t.Errorf("the guide to the AI Gateway does not name %s", variable)
		}
		for _, server := range acctest.Servers() {
			if compose.Services[string(server)].Environment[variable] == "" {
				t.Errorf("the test server %q runs without %s, which the guide to the AI Gateway tells users to set",
					server, variable)
			}
		}
	}
	secretPage := read(t, "templates/resources/gateway_secret.md.tmpl")
	if !strings.Contains(secretPage, "`"+passphrase+"`") {
		t.Errorf("the page of mlflow_gateway_secret does not name %s", passphrase)
	}
	for _, server := range acctest.Servers() {
		if compose.Services[string(server)].Environment[passphrase] == "" {
			t.Errorf("the test server %q runs without %s, which the page of mlflow_gateway_secret tells users to set",
				server, passphrase)
		}
	}
	if answer := read(t, "internal/client/testdata/gateway-disabled.json"); !strings.Contains(answer, gatewaySwitch+"=true") {
		t.Errorf("the recorded answer of a server whose gateway is switched off does not name %s, which the errors of "+
			"the provider and the compatibility guide give as the setting", gatewaySwitch)
	}
	if guide := capability.Guide(); !strings.Contains(guide, "`"+gatewaySwitch+"=false`") {
		t.Errorf("the compatibility guide does not name %s", gatewaySwitch)
	}
	// And every variable the provider reads is told to the user somewhere.
	for _, variable := range provided {
		if !named[variable] {
			t.Errorf("no page names %s, which the provider reads", variable)
		}
	}
}

// TestCompatibilityGuideMatchesTheTable: the guide in templates/ is the
// rendering of the capability table, and the published page is the guide.
func TestCompatibilityGuideMatchesTheTable(t *testing.T) {
	t.Parallel()
	want := capability.Guide()
	for _, path := range []string{"templates/guides/compatibility.md.tmpl", "docs/guides/compatibility.md"} {
		if got := read(t, path); strings.TrimSpace(got) != strings.TrimSpace(want) {
			t.Errorf("%s is not what the capability table renders; run `make docs`", path)
		}
	}
}

// TestReadmeNamesEveryTestedRelease keeps the compatibility section of the
// README, which is written by hand, in step with the table.
func TestReadmeNamesEveryTestedRelease(t *testing.T) {
	t.Parallel()
	_, section, found := strings.Cut(read(t, "README.md"), "\n## Compatibility\n")
	if !found {
		t.Fatal("README.md has no `## Compatibility` section")
	}
	section, _, _ = strings.Cut(section, "\n## ")
	named := mlflowReleases(section)
	for _, version := range capability.Tested() {
		if !slices.Contains(named, version.String()) {
			t.Errorf("the Compatibility section of README.md does not name the tested MLflow release %s", version)
		}
	}
}
