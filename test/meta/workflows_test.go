package meta

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/acctest"
	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// workflow is a GitHub Actions workflow. Its types have every key that the
// workflows of this repository use, and no other may be used: see
// decodeWorkflow.
type workflow struct {
	Name        string               `yaml:"name"`
	On          map[string]yaml.Node `yaml:"on"`
	Permissions yaml.Node            `yaml:"permissions"`
	Concurrency struct {
		Group            string    `yaml:"group"`
		CancelInProgress yaml.Node `yaml:"cancel-in-progress"`
	} `yaml:"concurrency"`
	Env  map[string]string `yaml:"env"`
	Jobs map[string]job    `yaml:"jobs"`
}

type job struct {
	Name   string `yaml:"name"`
	RunsOn string `yaml:"runs-on"`
	// Needs and Environment are kept as nodes: each has more than one form.
	Needs           yaml.Node         `yaml:"needs"`
	Environment     yaml.Node         `yaml:"environment"`
	Outputs         map[string]string `yaml:"outputs"`
	TimeoutMinutes  int               `yaml:"timeout-minutes"`
	Permissions     map[string]string `yaml:"permissions"`
	If              string            `yaml:"if"`
	ContinueOnError yaml.Node         `yaml:"continue-on-error"`
	Strategy        struct {
		FailFast bool `yaml:"fail-fast"`
		// Matrix is kept as nodes: a matrix may hold lists under any key,
		// and the tests have to see every key there is.
		Matrix map[string]yaml.Node `yaml:"matrix"`
	} `yaml:"strategy"`
	Env   map[string]string `yaml:"env"`
	Steps []step            `yaml:"steps"`
}

type step struct {
	ID              string            `yaml:"id"`
	Name            string            `yaml:"name"`
	If              string            `yaml:"if"`
	Uses            string            `yaml:"uses"`
	Run             string            `yaml:"run"`
	With            map[string]string `yaml:"with"`
	Env             map[string]string `yaml:"env"`
	ContinueOnError yaml.Node         `yaml:"continue-on-error"`
}

// decodeWorkflow reads a workflow and refuses a key the types above do not
// have. Most of those keys change what a step does behind the back of these
// tests: a `shell` that ignores its script, set for a step or as a default,
// leaves every check green. A key that is needed gets a field, and a test of
// what it may say.
func decodeWorkflow(text string) (workflow, error) {
	var parsed workflow
	decoder := yaml.NewDecoder(strings.NewReader(text))
	decoder.KnownFields(true)
	err := decoder.Decode(&parsed)
	return parsed, err
}

func TestUnknownKeysOfAWorkflowAreRefused(t *testing.T) {
	t.Parallel()
	const good = "name: x\non: {push: {}}\njobs:\n  a:\n    runs-on: y\n    steps:\n      - run: make test\n"
	if _, err := decodeWorkflow(good); err != nil {
		t.Fatal(err)
	}
	for key, text := range map[string]string{
		"shell":     good + "        shell: \"true {0}\"\n",
		"container": strings.Replace(good, "    steps:", "    container: z\n    steps:", 1),
		"secrets":   strings.Replace(good, "    steps:", "    secrets: inherit\n    steps:", 1),
		"defaults":  good + "defaults: {run: {shell: \"true {0}\"}}\n",
	} {
		if _, err := decodeWorkflow(text); err == nil || !strings.Contains(err.Error(), "field "+key+" not found") {
			t.Errorf("a workflow with %q is read with the error %v, want it refused", key, err)
		}
	}
}

func parseWorkflow(t *testing.T, path string) workflow {
	t.Helper()
	parsed, err := decodeWorkflow(read(t, path))
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if len(parsed.Jobs) == 0 {
		t.Fatalf("%s: no jobs", path)
	}
	return parsed
}

var (
	// A `uses` written the one way the tests accept: block style, the key
	// unquoted, the action at a full commit hash, followed by the release
	// the hash belongs to. The hash is what runs; the comment is what a
	// person and the dependency updater read.
	usesLine     = regexp.MustCompile(`^\s*(?:-\s+)?uses:\s*(.*)$`)
	pinnedAction = regexp.MustCompile(`^[\w.-]+/[\w./-]+@[0-9a-f]{40} # v\d+(\.\d+){0,2}$`)
	pinnedValue  = regexp.MustCompile(`^[\w.-]+/[\w./-]+@[0-9a-f]{40}$`)
)

// usesOf returns the value of every `uses` key in a YAML document, at any
// depth and in any YAML style: of a step, and of a job that calls a
// reusable workflow.
func usesOf(node *yaml.Node) []string {
	var found []string
	if node.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value == "uses" {
				found = append(found, node.Content[i+1].Value)
			}
		}
	}
	for _, child := range node.Content {
		found = append(found, usesOf(child)...)
	}
	return found
}

// TestActionsArePinnedByCommit: a tag can be moved to other code after it
// was reviewed; a commit hash cannot. The workflows are read twice. YAML
// says what runs, in whatever style it is written; the lines say whether
// each of them carries its release as a comment. Both have to find the
// same number, so that no `uses` hides from the lines in another style.
func TestActionsArePinnedByCommit(t *testing.T) {
	t.Parallel()
	total := 0
	for _, path := range workflows(t) {
		content := read(t, path)
		var document yaml.Node
		if err := yaml.Unmarshal([]byte(content), &document); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		used := usesOf(&document)
		for _, value := range used {
			if !pinnedValue.MatchString(value) {
				t.Errorf("%s: `uses: %s` is not an action at a full commit hash", path, value)
			}
		}
		lines := 0
		for number, line := range strings.Split(content, "\n") {
			match := usesLine.FindStringSubmatch(line)
			if match == nil {
				continue
			}
			lines++
			if !pinnedAction.MatchString(strings.TrimSpace(match[1])) {
				t.Errorf("%s:%d: %q must be an action at a full commit hash with its release as a comment, "+
					"like actions/checkout@<40 hex digits> # v1.2.3", path, number+1, strings.TrimSpace(match[1]))
			}
		}
		if lines != len(used) {
			t.Errorf("%s runs %d actions and has %d lines of the form `uses: owner/action@<hash> # vX.Y.Z`; "+
				"write every `uses` that way, on a line of its own", path, len(used), lines)
		}
		total += len(used)
	}
	if total == 0 {
		t.Fatal("no `uses` found in any workflow; the test reads the wrong files")
	}
}

func TestUsesOf(t *testing.T) {
	t.Parallel()
	const text = `
jobs:
  call:
    uses: owner/repo/.github/workflows/reusable.yml@main
  build:
    steps:
      - uses: actions/checkout@v7
      - {uses: actions/setup-go@v7, with: {go-version: stable}}
      - "uses": actions/cache@v5
      - name: not an action
        run: |
          echo "uses: nothing"
`
	var document yaml.Node
	if err := yaml.Unmarshal([]byte(text), &document); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"owner/repo/.github/workflows/reusable.yml@main", "actions/checkout@v7", "actions/setup-go@v7", "actions/cache@v5",
	}
	if got := usesOf(&document); !slices.Equal(got, want) {
		t.Errorf("usesOf() = %v, want %v", got, want)
	}
}

// allowedConditions are the `if` expressions a checking workflow may use.
// Any other one could switch a check off, as `if: false` does, so a new
// condition is added here by a person who read it.
var allowedConditions = []string{
	"",
	"matrix.cli == 'terraform'",
	"matrix.cli == 'tofu'",
	"failure()",
	"always()",
}

// A command whose failure is thrown away.
var ignoredFailure = regexp.MustCompile(`\|\|\s*(?:true\b|:(?:\s|$)|exit 0\b)|;\s*true\s*$|\bset \+e\b`)

// releaseWorkflow is the one workflow that publishes. It never runs the code
// of a pull request, and what it may do beyond the others is held by
// TestReleaseWorkflowPublishesOnlyWhatWasChecked.
const releaseWorkflow = ".github/workflows/release.yml"

// TestWorkflowsAreLeastPrivilegeAndBounded: the checking workflows run
// code from pull requests, so they get a read-only token and no secret,
// cannot hang, and start only for pull requests, the main branch and
// schedules. The release workflow starts only for a tag, and one job of it
// may write and read secrets.
func TestWorkflowsAreLeastPrivilegeAndBounded(t *testing.T) {
	t.Parallel()
	for _, path := range workflows(t) {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			parsed := parseWorkflow(t, path)

			var permissions map[string]string
			if err := parsed.Permissions.Decode(&permissions); err != nil || len(permissions) != 1 ||
				permissions["contents"] != "read" {
				t.Errorf("top-level permissions must be exactly `contents: read`, got %v (error %v)", permissions, err)
			}
			for name, job := range parsed.Jobs {
				if job.TimeoutMinutes <= 0 {
					t.Errorf("job %q has no timeout-minutes; a hung job would run for six hours", name)
				}
				// The secrets of the repository belong to an environment.
				if path != releaseWorkflow && !job.Environment.IsZero() {
					t.Errorf("job %q enters an environment, whose secrets it could read", name)
				}
				if path == releaseWorkflow && name == publishJob {
					continue
				}
				for scope, level := range job.Permissions {
					if level != "read" && level != "none" {
						t.Errorf("job %q asks for %s: %s; everything but the job that publishes only reads", name, scope, level)
					}
				}
			}
			if path == releaseWorkflow {
				checkReleaseTrigger(t, parsed)
				return
			}
			checkTriggers(t, parsed)
		})
	}
}

// TestWorkflowsCannotPassWithoutChecking: every way to keep a job green
// while its check fails or does not run.
func TestWorkflowsCannotPassWithoutChecking(t *testing.T) {
	t.Parallel()
	steps := 0
	for _, path := range workflows(t) {
		for name, job := range parseWorkflow(t, path).Jobs {
			if !job.ContinueOnError.IsZero() {
				t.Errorf("%s, job %q: continue-on-error lets the workflow pass when the job fails", path, name)
			}
			if !slices.Contains(allowedConditions, job.If) {
				t.Errorf("%s, job %q: `if: %s` is not one of the conditions a check may depend on: %q",
					path, name, job.If, allowedConditions[1:])
			}
			for number, step := range job.Steps {
				steps++
				label := fmt.Sprintf("%s, job %q, step %d (%s)", path, name, number+1, firstLine(step.Name, step.Uses, step.Run))
				if !step.ContinueOnError.IsZero() {
					t.Errorf("%s: continue-on-error lets the job pass when the step fails", label)
				}
				if !slices.Contains(allowedConditions, step.If) {
					t.Errorf("%s: `if: %s` is not one of the conditions a step may depend on: %q",
						label, step.If, allowedConditions[1:])
				}
				if match := ignoredFailure.FindString(step.Run); match != "" {
					t.Errorf("%s: %q throws the failure of a command away", label, match)
				}
				// What the tests run and against which servers is decided by
				// the Makefile and the scripts, where tests hold it.
				for _, variable := range []string{"TESTARGS", "MLFLOW_ACC_SERVERS"} {
					if _, inEnv := step.Env[variable]; inEnv || strings.Contains(step.Run, variable) {
						t.Errorf("%s sets %s; CI runs every acceptance test against every server", label, variable)
					}
				}
			}
			for _, variable := range []string{"TESTARGS", "MLFLOW_ACC_SERVERS"} {
				if _, inEnv := job.Env[variable]; inEnv {
					t.Errorf("%s, job %q sets %s; CI runs every acceptance test against every server", path, name, variable)
				}
			}
		}
		// Whatever the structure above does not read: a variable set for
		// the whole workflow, or in a form the fields do not have.
		content := read(t, path)
		for _, variable := range []string{"TESTARGS", "MLFLOW_ACC_SERVERS"} {
			if strings.Contains(content, variable) {
				t.Errorf("%s:%d names %s; CI runs every acceptance test against every server",
					path, lineOf(content, variable), variable)
			}
		}
	}
	if steps == 0 {
		t.Fatal("no step was read from any workflow")
	}
}

// firstLine returns the first line of the first text that is not empty.
func firstLine(texts ...string) string {
	for _, text := range texts {
		if line, _, _ := strings.Cut(strings.TrimSpace(text), "\n"); line != "" {
			return line
		}
	}
	return ""
}

func TestIgnoredFailureIsRecognised(t *testing.T) {
	t.Parallel()
	for command, want := range map[string]bool{
		"make testacc TF_CLI=tofu || true":      true,
		"make test ||true":                      true,
		"make test || :":                        true,
		"make test || exit 0":                   true,
		"make test; true":                       true,
		"set +e\nmake test":                     true,
		"make test":                             false,
		"make server-up":                        false,
		"go mod tidy -diff\ncd tools && go mod": false,
		"if [ -n \"$(git status --porcelain)\" ]; then\n  exit 1\nfi": false,
	} {
		if got := ignoredFailure.MatchString(command); got != want {
			t.Errorf("ignoredFailure matches %q: %t, want %t", command, got, want)
		}
	}
}

func checkTriggers(t *testing.T, parsed workflow) {
	t.Helper()
	if len(parsed.On) == 0 {
		t.Fatal("the workflow has no triggers the test can read; write `on:` as a mapping")
	}
	for trigger, node := range parsed.On {
		switch trigger {
		case "pull_request":
			if node.Kind == yaml.MappingNode && len(node.Content) > 0 {
				t.Errorf("pull_request must have no filters, so that every pull request is checked")
			}
		case "schedule":
		case "push":
			var push struct {
				Branches []string `yaml:"branches"`
				Tags     []string `yaml:"tags"`
			}
			if err := node.Decode(&push); err != nil || !slices.Equal(push.Branches, []string{"main"}) || len(push.Tags) != 0 {
				t.Errorf("push must be limited to `branches: [main]`, got branches %v, tags %v (error %v)",
					push.Branches, push.Tags, err)
			}
		default:
			t.Errorf("trigger %q: the checking workflows run only on pull requests, on main and on schedules", trigger)
		}
	}
}

// TestNoExpressionOfTheEventReachesAShell: GitHub writes the value of an
// expression into the script before the shell reads it, so the name of a
// branch or a tag could carry a command. Only the values of the matrix, which
// the workflow itself spells out, may stand in a script; everything else goes
// through a variable.
func TestNoExpressionOfTheEventReachesAShell(t *testing.T) {
	t.Parallel()
	for _, path := range workflows(t) {
		for name, job := range parseWorkflow(t, path).Jobs {
			for _, step := range job.Steps {
				for _, found := range expression.FindAllString(step.Run, -1) {
					if !matrixValue.MatchString(found) {
						t.Errorf("%s, job %q, step %q writes %s into a shell script; pass it in `env`",
							path, name, firstLine(step.Name, step.Run), found)
					}
				}
			}
		}
	}
}

var matrixValue = regexp.MustCompile(`^\$\{\{ matrix\.[a-z-]+ \}\}$`)

var expression = regexp.MustCompile(`(?s)\$\{\{.*?\}\}`)

// harmlessExpression is an expression any workflow may have, in the one way
// it is written.
var harmlessExpression = regexp.MustCompile(`^\$\{\{ (matrix\.[a-z-]+|github\.(workflow|ref|ref_name)) \}\}$`)

// releaseExpressions are the others: each is in the release workflow, once,
// and checkSecrets says where.
var releaseExpressions = []string{
	"${{ steps.archives.outputs.sums }}",
	"${{ secrets.GPG_PRIVATE_KEY }}", "${{ secrets.PASSPHRASE }}", "${{ github.token }}", "${{ needs.check.outputs.sums }}",
}

// otherExpressions returns the expressions of a workflow that not every
// workflow may have.
func otherExpressions(text string) []string {
	return slices.DeleteFunc(expression.FindAllString(text, -1), harmlessExpression.MatchString)
}

// TestWorkflowsReadNoSecret: a secret and a token have many spellings, such
// as a whole context in one expression or an index in brackets. So the
// expressions that may be used are listed, and not the ones that may not.
func TestWorkflowsReadNoSecret(t *testing.T) {
	t.Parallel()
	for _, path := range workflows(t) {
		var want []string
		if path == releaseWorkflow {
			want = releaseExpressions
		}
		if got := otherExpressions(read(t, path)); !slices.Equal(got, want) {
			t.Errorf("%s has the expressions %q besides the harmless ones, want %q", path, got, want)
		}
	}
	for text, harmless := range map[string]bool{
		"${{ matrix.cli-version }}": true, "${{ github.ref_name }}": true,
		"${{ toJSON(secrets) }}": false, "${{ SECRETS.KEY }}": false, "${{\n  secrets.KEY }}": false,
		"${{ github['token'] }}": false, "${{ toJSON(github) }}": false, "${{ github.event.pull_request.title }}": false,
	} {
		if got := len(otherExpressions(text)) == 0; got != harmless {
			t.Errorf("%q counts as harmless: %t, want %t", text, got, harmless)
		}
	}
}

var makeCall = regexp.MustCompile(`\bmake\s+((?:[A-Za-z0-9_-]+(?:=\S+)?\s*)+)`)

// TestWorkflowsCallMakeTargetsThatExist: CI runs what a developer runs,
// through the Makefile, and a renamed target must not leave a workflow
// calling nothing.
func TestWorkflowsCallMakeTargetsThatExist(t *testing.T) {
	t.Parallel()
	targets := makeTargets(t)
	called := map[string]bool{}
	for _, path := range workflows(t) {
		for name, job := range parseWorkflow(t, path).Jobs {
			for _, step := range job.Steps {
				// An expression such as ${{ matrix.cli }} is a value, not a
				// word of the command line.
				command := expression.ReplaceAllString(step.Run, "value")
				for _, call := range makeCall.FindAllStringSubmatch(command, -1) {
					for word := range strings.FieldsSeq(call[1]) {
						if strings.Contains(word, "=") {
							continue // a variable for make, such as TF_CLI=tofu
						}
						called[word] = true
						if !targets[word] {
							t.Errorf("%s, job %q: `make %s` is not a target of the Makefile", path, name, word)
						}
					}
				}
				for _, script := range scriptCall.FindAllString(step.Run, -1) {
					if !exists(script) {
						t.Errorf("%s, job %q: %s does not exist", path, name, script)
					}
				}
			}
		}
	}
	// The targets the workflows are known to need. If the test stops seeing
	// them, it stopped reading the workflows properly.
	for _, target := range []string{
		"lint", "lint-config", "build", "test", "docs", "govulncheck", "server-up", "testacc", "server-down",
		"release-config", "release-snapshot", "release-try", "release-build", "goreleaser",
		"upstream-routes",
	} {
		if !called[target] {
			t.Errorf("no workflow calls `make %s` any more; if that is intended, update this list", target)
		}
	}
}

var scriptCall = regexp.MustCompile(`hack/[A-Za-z0-9_.-]+\.sh`)

// TestScriptsExistAndAreExecutable covers the scripts that the Makefile, the
// workflows and other scripts call by their path.
func TestScriptsExistAndAreExecutable(t *testing.T) {
	t.Parallel()
	called := map[string]string{}
	for _, path := range slices.Concat([]string{"Makefile"}, workflows(t), walk(t, "hack")) {
		for _, script := range scriptCall.FindAllString(read(t, path), -1) {
			called[script] = path
		}
	}
	if len(called) == 0 {
		t.Fatal("nothing calls a script under hack/; the test reads the wrong files")
	}
	for script, path := range called {
		if !isExecutable(script) {
			t.Errorf("%s calls %s, which does not exist or is not executable", path, script)
		}
	}
}

// recipe returns the command lines of a Makefile target.
func recipe(t *testing.T, target string) []string {
	t.Helper()
	pattern := regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(target) + `:.*\n((?:\t.*\n)+)`)
	match := pattern.FindStringSubmatch(read(t, "Makefile"))
	if match == nil {
		t.Fatalf("the Makefile has no target %q with a recipe", target)
	}
	var lines []string
	for line := range strings.SplitSeq(strings.TrimRight(match[1], "\n"), "\n") {
		lines = append(lines, strings.TrimPrefix(line, "\t"))
	}
	return lines
}

// assignments returns the lines of the Makefile that assign the variable,
// in a recipe or outside one.
func assignments(t *testing.T, variable string) []string {
	t.Helper()
	pattern := regexp.MustCompile(`\b` + regexp.QuoteMeta(variable) + `\s*[:+?!]?=`)
	var found []string
	for line := range strings.SplitSeq(read(t, "Makefile"), "\n") {
		// Comments and the help texts of targets name variables too.
		code, _, _ := strings.Cut(line, "#")
		if pattern.MatchString(code) {
			found = append(found, strings.TrimRight(code, " \t"))
		}
	}
	return found
}

// TestMakefileRunsTheWholeSuite: the workflows call `make test` and `make
// testacc` and trust them. A recipe that tested less, or for another
// release or fewer servers than the lane declared, would leave every
// workflow green.
func TestMakefileRunsTheWholeSuite(t *testing.T) {
	t.Parallel()
	for target, want := range map[string][]string{
		// Every package, with the race detector, never from the cache.
		"test":        {"go test ./... -race -count=1 -coverprofile cover.out"},
		"testacc":     {`hack/testacc.sh "$(TF_CLI)" $(TESTARGS)`},
		"server-up":   {"hack/server.sh up $(subst $(comma), ,$(MLFLOW_ACC_SERVERS))"},
		"server-down": {"hack/server.sh down"},
		// The release is the one the script finds: no variable of make
		// chooses it.
		"upstream-routes": {"hack/mlflow-upstream.sh routes"},
		// Nothing but the workflow publishes: what a person can call by hand
		// leaves GitHub alone.
		"release-prepare":  {`hack/release.sh prepare "$(VERSION)"`},
		"release-check":    {`hack/release.sh check "$(TAG)"`},
		"release-notes":    {`@hack/release.sh notes "$(TAG)"`},
		"release-config":   {`"$(GORELEASER)" check`},
		"release-snapshot": {`"$(GORELEASER)" release --snapshot --clean --skip=sign`},
		// The tag is the one that is asked for, also when the commit has another.
		"release-build": {
			`GORELEASER_CURRENT_TAG="$(TAG)" "$(GORELEASER)" release --clean --skip=publish,sign`,
			`hack/archives.sh check "$(TAG:v%=%)"`,
		},
		"release-try": {`hack/archives.sh try "$(TF_CLI)"`},
	} {
		if got := recipe(t, target); !slices.Equal(got, want) {
			t.Errorf("the recipe of `make %s` is\n  %q\nwant\n  %q", target, got, want)
		}
	}
	// A default that the environment and the command line override, and
	// nothing after it that overrides them.
	for variable, want := range map[string]string{
		"MLFLOW_VERSION":     "MLFLOW_VERSION ?= " + newestTested(),
		"MLFLOW_ACC_SERVERS": "MLFLOW_ACC_SERVERS ?= " + allServers(),
		"TF_CLI":             "TF_CLI ?= terraform",
		"TF_CLI_VERSION":     "TF_CLI_VERSION ?=",
		"TESTARGS":           "",
	} {
		var wantLines []string
		if want != "" {
			wantLines = []string{want}
		}
		if got := assignments(t, variable); !slices.Equal(got, wantLines) {
			t.Errorf("the Makefile assigns %s in %q; want only %q", variable, got, wantLines)
		}
	}
	makefile := read(t, "Makefile")
	for _, exported := range []string{"MLFLOW_VERSION", "MLFLOW_ACC_SERVERS", "TF_CLI_VERSION"} {
		if !regexp.MustCompile(`(?m)^export ` + exported + `$`).MatchString(makefile) {
			t.Errorf("the Makefile does not export %s to the scripts", exported)
		}
	}
}

// acceptanceJob returns the one job of the acceptance workflow.
func acceptanceJob(t *testing.T) job {
	t.Helper()
	const path = ".github/workflows/acceptance.yml"
	jobs := parseWorkflow(t, path).Jobs
	if len(jobs) != 1 {
		t.Fatalf("%s has %d jobs; the tests of the matrix expect the one that runs the lanes", path, len(jobs))
	}
	return slices.Collect(maps.Values(jobs))[0]
}

// matrix returns the rows of the acceptance workflow's matrix.
func matrix(t *testing.T) []map[string]string {
	t.Helper()
	const path = ".github/workflows/acceptance.yml"
	lanes := acceptanceJob(t).Strategy.Matrix
	// Only `include`: with value lists GitHub builds a cross product, and
	// with `exclude` rows that are written down do not run.
	for key := range lanes {
		if key != "include" {
			t.Errorf("%s: the matrix has the key %q; every lane is one row under `include`, and nothing else", path, key)
		}
	}
	var rows []map[string]string
	if include, ok := lanes["include"]; ok {
		if err := include.Decode(&rows); err != nil {
			t.Fatalf("%s: strategy.matrix.include: %v", path, err)
		}
	}
	if len(rows) == 0 {
		t.Fatalf("%s has no matrix rows under strategy.matrix.include", path)
	}
	for _, row := range rows {
		for _, key := range []string{"mlflow", "cli", "cli-version"} {
			if row[key] == "" {
				t.Fatalf("%s: the matrix row %v has no %q", path, row, key)
			}
		}
		if len(row) != 3 {
			t.Errorf("%s: the matrix row %v has other keys than mlflow, cli and cli-version", path, row)
		}
	}
	return rows
}

// TestLanesRunWhatTheyDeclare: the matrix says which MLflow release and
// which CLI release each lane tests. This test follows each of the three
// values from the matrix to the step that uses it. Without it every lane
// could run the default release with whatever CLI the runner has, under a
// name that says otherwise.
func TestLanesRunWhatTheyDeclare(t *testing.T) {
	t.Parallel()
	lanes := acceptanceJob(t)
	matrix(t)

	// The MLflow release: for the whole job, so that the servers are
	// started with it and the tests are told about it.
	if got, want := lanes.Env["MLFLOW_VERSION"], "${{ matrix.mlflow }}"; got != want {
		t.Errorf("the acceptance job sets MLFLOW_VERSION to %q, want %q", got, want)
	}

	// The CLI release: installed by the step of that CLI and no other.
	installs := map[string]struct{ action, input string }{
		"terraform": {"hashicorp/setup-terraform@", "terraform_version"},
		"tofu":      {"opentofu/setup-opentofu@", "tofu_version"},
	}
	for cli, install := range installs {
		found := 0
		for _, step := range lanes.Steps {
			if !strings.HasPrefix(step.Uses, install.action) {
				continue
			}
			found++
			if want := "matrix.cli == '" + cli + "'"; step.If != want {
				t.Errorf("the step that installs %s runs `if: %s`, want `if: %s`", cli, step.If, want)
			}
			if got, want := step.With[install.input], "${{ matrix.cli-version }}"; got != want {
				t.Errorf("the step that installs %s takes %s: %q, want %q", cli, install.input, got, want)
			}
			// The wrapper script of the action swallows the exit status the
			// tests read.
			if wrapper := step.With[strings.TrimSuffix(install.input, "version")+"wrapper"]; wrapper != "false" {
				t.Errorf("the step that installs %s must switch the wrapper off, got %q", cli, wrapper)
			}
		}
		if found != 1 {
			t.Errorf("%d steps install %s, want one", found, cli)
		}
	}

	// The servers and the tests: through the Makefile, with the CLI of the
	// lane and the release it has to be.
	var commands []string
	for _, step := range lanes.Steps {
		if step.Run != "" {
			commands = append(commands, strings.TrimSpace(step.Run))
			for variable := range step.Env {
				if strings.HasPrefix(variable, "MLFLOW_") || strings.HasPrefix(variable, "TF_") {
					t.Errorf("the step %q sets %s for itself; the lane's values come from the matrix alone", step.Name, variable)
				}
			}
		}
	}
	want := []string{
		"make server-up",
		"make testacc TF_CLI=${{ matrix.cli }} TF_CLI_VERSION=${{ matrix.cli-version }}",
		"hack/server.sh logs",
		"make server-down",
	}
	if !slices.Equal(commands, want) {
		t.Errorf("the acceptance job runs\n  %q\nwant\n  %q", commands, want)
	}
}

// allServers is the list of every test server as a lane declares it.
func allServers() string {
	names := make([]string, 0, len(acctest.Servers()))
	for _, server := range acctest.Servers() {
		names = append(names, string(server))
	}
	return strings.Join(names, ",")
}

// TestLanesDeclareAllServers: a lane that declared fewer servers would skip
// the tests of the others and stay green. The servers are named in five
// places, which have to agree: the acceptance helpers, the script that
// runs the tests, the script that starts the servers, the Makefile (held
// by TestMakefileRunsTheWholeSuite) and the compose file.
func TestLanesDeclareAllServers(t *testing.T) {
	t.Parallel()
	all := allServers()
	if !strings.Contains(read(t, "hack/testacc.sh"), "\nALL_SERVERS="+all+"\n") {
		t.Errorf("hack/testacc.sh must name every server in ALL_SERVERS=%s", all)
	}
	// What `hack/server.sh up` starts when it is not told which.
	if want := "      services=(" + strings.ReplaceAll(all, ",", " ") + ")\n"; !strings.Contains(read(t, "hack/server.sh"), want) {
		t.Errorf("hack/server.sh must start every server by default: %s", strings.TrimSpace(want))
	}
	services := composeServices(t)
	for _, server := range acctest.Servers() {
		if !slices.Contains(services, string(server)) {
			t.Errorf("test/server/compose.yaml has no service %q, which the acceptance tests use", server)
		}
		// The address of each server reaches the tests in a variable.
		variable := "MLFLOW_ACC_" + strings.ToUpper(strings.ReplaceAll(string(server), "-", "_")) + "_URL"
		if !strings.Contains(read(t, "hack/testacc.sh"), "\nexport "+variable+"=") {
			t.Errorf("hack/testacc.sh does not export %s, the address of the server %q", variable, server)
		}
	}
	// And the other way round: a service that is a test server is one the
	// lanes know. What is left serves the servers: the database of one, and
	// the receiver of their webhooks.
	helpers := []string{"postgres", "receiver"}
	for _, service := range services {
		if !slices.Contains(acctest.Servers(), acctest.Server(service)) && !slices.Contains(helpers, service) {
			t.Errorf("test/server/compose.yaml has the service %q, which is no test server of internal/acctest "+
				"and none of %v", service, helpers)
		}
	}
}

func composeServices(t *testing.T) []string {
	t.Helper()
	var compose struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(read(t, "test/server/compose.yaml")), &compose); err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(compose.Services))
	for name := range compose.Services {
		names = append(names, name)
	}
	return names
}

// generatedFilesCheck is the step that compares the generated files with what
// was committed, with the error it ends with. It is spelt out, because a
// step that finds a difference and goes on looks almost the same.
func generatedFilesCheck(message string) string {
	return `if [ -n "$(git status --porcelain)" ]; then
  git status --short
  git diff
  echo "::error::` + message + `"
  exit 1
fi
`
}

// TestChecksWorkflowKeepsItsChecks holds the checks of ci.yml that are
// commands of their own and not Makefile targets.
func TestChecksWorkflowKeepsItsChecks(t *testing.T) {
	t.Parallel()
	const path = ".github/workflows/ci.yml"
	jobs := parseWorkflow(t, path).Jobs
	var commands []string
	for _, job := range jobs {
		for _, step := range job.Steps {
			commands = append(commands, step.Run)
		}
	}
	for _, check := range []string{
		// Both modules: the tools module pins the documentation generator.
		"go mod tidy -diff\ncd tools && go mod tidy -diff\n",
		generatedFilesCheck("generated files are out of date; run 'make docs' and commit the result"),
	} {
		if !slices.Contains(commands, check) {
			t.Errorf("%s no longer runs %q", path, check)
		}
	}

	// What a release would publish is built and installed for every change.
	var archives []string
	for _, step := range jobs["archives"].Steps {
		if step.Run != "" {
			archives = append(archives, step.Run)
		}
	}
	if want := []string{
		"make release-config", "make release-snapshot", "make release-try TF_CLI=terraform", "make release-try TF_CLI=tofu",
	}; !slices.Equal(archives, want) {
		t.Errorf("%s, job \"archives\" runs %q, want %q", path, archives, want)
	}
}

// newestLane returns the newest release of the CLI in the acceptance matrix.
func newestLane(t *testing.T, cli string) string {
	t.Helper()
	var newest capability.Version
	for _, row := range matrix(t) {
		if row["cli"] != cli {
			continue
		}
		version, err := capability.ParseVersion(row["cli-version"])
		if err != nil {
			t.Fatal(err)
		}
		if newest.Less(version) {
			newest = version
		}
	}
	return newest.String()
}

// TestWorkflowsInstallTheNewestCLIOfTheMatrix: outside the matrix a workflow
// uses the newest Terraform and OpenTofu the acceptance tests run, so that
// the docs are rendered, the archives are tried and a release is installed
// with a CLI the provider is tested with.
func TestWorkflowsInstallTheNewestCLIOfTheMatrix(t *testing.T) {
	t.Parallel()
	installs := map[string]string{"hashicorp/setup-terraform": "terraform", "opentofu/setup-opentofu": "tofu"}
	found := map[string]int{}
	for _, path := range workflows(t) {
		if path == ".github/workflows/acceptance.yml" {
			continue
		}
		for name, job := range parseWorkflow(t, path).Jobs {
			for _, step := range job.Steps {
				action, _, _ := strings.Cut(step.Uses, "@")
				cli, installed := installs[action]
				if !installed {
					continue
				}
				found[cli]++
				if got, want := step.With[cli+"_version"], newestLane(t, cli); got != want {
					t.Errorf("%s, job %q installs %s %q; the newest lane runs %s", path, name, cli, got, want)
				}
				if step.With[cli+"_wrapper"] != "false" {
					t.Errorf("%s, job %q installs %s with its wrapper, which changes what a script reads", path, name, cli)
				}
			}
		}
	}
	for _, cli := range installs {
		if found[cli] == 0 {
			t.Errorf("no workflow installs %s outside the matrix; the test reads the wrong steps", cli)
		}
	}
}

func describe(rows []map[string]string) string {
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = fmt.Sprintf("MLflow %s with %s %s", row["mlflow"], row["cli"], row["cli-version"])
	}
	return strings.Join(lines, "; ")
}
