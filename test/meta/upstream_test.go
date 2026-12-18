package meta

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// The watch on the releases of MLflow that are newer than the tested ones:
// hack/mlflow-routes.sh, hack/mlflow-upstream.sh and the workflow that runs
// them every day. The scripts are run here with stand-ins for curl, docker
// and go, so that what they decide is seen without a network.

// upstream is one run of a script of the watch, and what its stand-ins say.
type upstream struct {
	// index is what the package index answers; indexFails makes curl fail.
	index      string
	indexFails bool
	// images are the releases that have an image. For a release in
	// unanswered the registry does not say.
	images     []string
	unanswered []string
	// routes is what the image prints for its routes, and listingFails makes
	// the container fail.
	routes       string
	listingFails bool
	// goOutput and goStatus are what `go test` prints and returns when it
	// is asked for the test goTest, and for no other. Asked for another, it
	// finds none, as the real one does.
	goTest   string
	goOutput string
	goStatus int
}

const (
	upstreamScript = "hack/mlflow-upstream.sh"
	routesScript   = "hack/mlflow-routes.sh"
	clientRoutes   = "internal/client/routes_test.go"
	// fourRoutes are routes as an image prints them, after the line that
	// names its release.
	fourRoutes = "GET /api/2.0/mlflow/experiments/get\nGET /health\nGET /version\nPOST /api/2.0/mlflow/experiments/create\n"
	// someRoutes is the list of the release 3.19.0.
	someRoutes = "# MLflow 3.19.0\n" + fourRoutes
	// comparedFormat is what the test of the client says when it has
	// compared: the release, the number of its routes, and how many of the
	// requests of the client have no route among them.
	comparedFormat = "MLflow %s serves %d routes; %d of the %d requests the client sends have none among them"
)

// indexOf returns the answer of the package index for releases, each with
// one file. A name that ends in "!" is a release whose file was withdrawn,
// and one that ends in "?" a release without files.
func indexOf(t *testing.T, names ...string) string {
	t.Helper()
	type file struct {
		Yanked bool `json:"yanked"`
	}
	releases := map[string][]file{}
	for _, name := range names {
		switch {
		case strings.HasSuffix(name, "!"):
			releases[strings.TrimSuffix(name, "!")] = []file{{Yanked: true}}
		case strings.HasSuffix(name, "?"):
			releases[strings.TrimSuffix(name, "?")] = []file{}
		default:
			releases[name] = []file{{}}
		}
	}
	encoded, err := json.Marshal(map[string]any{"info": map[string]string{"version": "0.0.0"}, "releases": releases})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

// ran is what a run of a script of the watch left behind.
type ran struct {
	output string
	status int
	// calls are the calls of the stand-ins, one to a line.
	calls string
	// program is what the container was given on its standard input, and
	// compared the list of routes the test of the client was pointed at.
	program, compared string
}

// start runs a script of the watch.
func (u upstream) start(t *testing.T, script string, args ...string) ran {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	write := func(name, content string) string {
		path := filepath.Join(bin, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	index := write("index", u.index)
	routes := write("routes", u.routes)
	goOutput := write("go-output", u.goOutput)
	images := write("images", strings.Join(u.images, "\n")+"\n")
	unanswered := write("unanswered", strings.Join(u.unanswered, "\n")+"\n")
	program, compared := filepath.Join(bin, "program"), filepath.Join(bin, "compared")

	curl := `echo "curl $*" >> "` + log + `"; cat "` + index + `"`
	if u.indexFails {
		curl = `echo "curl $*" >> "` + log + `"; echo "curl: (6) Could not resolve host" >&2; exit 6`
	}
	fakeTool(t, bin, "curl", curl)
	listing := `cat "` + routes + `"`
	if u.listingFails {
		listing = `echo "docker: Error response from daemon" >&2; exit 125`
	}
	fakeTool(t, bin, "docker", `echo "docker $*" >> "`+log+`"
case "$1" in
manifest)
  tag="${3##*:}"
  if grep -qxF "$tag" "`+unanswered+`"; then echo "Get \"https://ghcr.io/v2/\": dial tcp: i/o timeout"; exit 1; fi
  if grep -qxF "$tag" "`+images+`"; then echo '{"schemaVersion": 2}'; exit 0; fi
  echo "manifest unknown"; exit 1
  ;;
run)
  cat > "`+program+`"
  `+listing+`
  ;;
*)
  echo "the script called docker $*" >&2
  exit 64
  ;;
esac`)
	fakeTool(t, bin, "go", `echo "UPSTREAM_RELEASE=${UPSTREAM_RELEASE:-} go $*" >> "`+log+`"
if [ -n "${UPSTREAM_ROUTES:-}" ]; then cp "${UPSTREAM_ROUTES}" "`+compared+`"; fi
case " $* " in
*' -run ^`+u.goTest+`$ '*)
  cat "`+goOutput+`"
  exit `+strconv.Itoa(u.goStatus)+`
  ;;
esac
echo "testing: warning: no tests to run"
echo "PASS"`)

	path, err := filepath.Abs(filepath.Join(root, script))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(path, args...)
	// Not the repository: the script has to find it by itself.
	command.Dir = t.TempDir()
	command.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}
	var result ran
	printed, err := command.CombinedOutput()
	if err != nil {
		exit, ok := errors.AsType[*exec.ExitError](err)
		if !ok {
			t.Fatalf("%s did not run: %v", script, err)
		}
		result.status = exit.ExitCode()
	}
	result.output = string(printed)
	for file, into := range map[string]*string{log: &result.calls, program: &result.program, compared: &result.compared} {
		content, err := os.ReadFile(file)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		*into = string(content)
	}
	return result
}

func imageOf(release string) string {
	return "v" + release + "-full"
}

// TestUpstreamFindsTheNewestFullReleaseWithAnImage: the release that the
// daily run looks at comes from a service outside. It is the newest full
// one that has the image of the test servers, and whatever else the index
// says goes nowhere.
func TestUpstreamFindsTheNewestFullReleaseWithAnImage(t *testing.T) {
	t.Parallel()
	const inspected = "docker manifest inspect ghcr.io/mlflow/mlflow:"
	tests := []struct {
		name string
		run  upstream
		// want is the release; empty for a failure, whose reason is wantErr.
		want, wantErr string
		// wantAsked are the images the registry is asked for, in order.
		wantAsked []string
	}{
		{
			// By number, not as text: 3.9.0 is older than 3.19.0.
			name: "the newest full release",
			run: upstream{
				index:  indexOf(t, "3.9.0", "3.18.1", "3.19.0", "3.19.1rc0", "3.20.0rc1", "3.20.0.dev0", "2.22.4"),
				images: []string{imageOf("3.19.0"), imageOf("3.18.1")},
			},
			want: "3.19.0", wantAsked: []string{imageOf("3.19.0")},
		},
		{
			name: "the newest release has no image yet",
			run: upstream{
				index:  indexOf(t, "3.18.1", "3.19.0", "3.19.1"),
				images: []string{imageOf("3.18.1")},
			},
			want: "3.18.1", wantAsked: []string{imageOf("3.19.1"), imageOf("3.19.0"), imageOf("3.18.1")},
		},
		{
			name: "a release that was withdrawn, and one without files",
			run: upstream{
				index:  indexOf(t, "3.18.1", "3.19.0!", "3.19.1?"),
				images: []string{imageOf("3.18.1"), imageOf("3.19.0"), imageOf("3.19.1")},
			},
			want: "3.18.1", wantAsked: []string{imageOf("3.18.1")},
		},
		{
			// Only three numbers with periods between them are a release.
			name: "names that are no release reach nothing",
			run: upstream{
				index: indexOf(t, "3.18.1", "3.19.0;id", "$(id)", "v3.20.0", "3.21", "3.22.0.1", "3.23.0-full",
					"../3.24.0", "3.25.0 ", " 3.26.0", "3.27.0\tx", "latest", ""),
				images: []string{imageOf("3.18.1")},
			},
			want: "3.18.1", wantAsked: []string{imageOf("3.18.1")},
		},
		{
			name:    "the index does not answer",
			run:     upstream{indexFails: true},
			wantErr: "the package index did not answer",
		},
		{
			name:    "the answer is no JSON",
			run:     upstream{index: "<html><body>502 Bad Gateway</body></html>"},
			wantErr: "the answer of the package index is not the list of releases it used to be",
		},
		{
			name:    "the answer has no releases",
			run:     upstream{index: `{"info": {"version": "3.19.0"}}`},
			wantErr: "the answer of the package index is not the list of releases it used to be",
		},
		{
			name:    "the answer is empty",
			run:     upstream{index: ""},
			wantErr: "the package index lists no full release of MLflow",
		},
		{
			name:    "no full release",
			run:     upstream{index: indexOf(t, "3.19.0rc0", "3.19.0!")},
			wantErr: "the package index lists no full release of MLflow",
		},
		{
			// An older release must not pass for the newest because the
			// registry was not there for a moment.
			name: "the registry does not say whether the newest has an image",
			run: upstream{
				index:  indexOf(t, "3.18.1", "3.19.0"),
				images: []string{imageOf("3.18.1")}, unanswered: []string{imageOf("3.19.0")},
			},
			wantErr: "the registry did not say whether ghcr.io/mlflow/mlflow:v3.19.0-full exists", wantAsked: []string{imageOf("3.19.0")},
		},
		{
			name:    "none of the newest releases has an image",
			run:     upstream{index: indexOf(t, "3.14.0", "3.15.0", "3.16.0", "3.17.0", "3.18.0", "3.19.0"), images: []string{imageOf("3.14.0")}},
			wantErr: "none of the newest releases of MLflow has an image",
			wantAsked: []string{
				imageOf("3.19.0"), imageOf("3.18.0"), imageOf("3.17.0"), imageOf("3.16.0"), imageOf("3.15.0"),
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.run.start(t, upstreamScript, "release")
			output, status := got.output, got.status
			var asked []string
			for call := range strings.SplitSeq(got.calls, "\n") {
				if _, image, found := strings.Cut(call, inspected); found {
					asked = append(asked, image)
				} else if strings.Contains(call, "docker") {
					t.Errorf("the script called %q, and it only has to ask for images", call)
				}
			}
			if !slices.Equal(asked, tc.wantAsked) {
				t.Errorf("the registry was asked for %q, want %q", asked, tc.wantAsked)
			}
			if tc.wantErr != "" {
				if status != 1 || !strings.Contains(output, tc.wantErr) {
					t.Errorf("exit status %d, want 1 and %q:\n%s", status, tc.wantErr, output)
				}
				return
			}
			lines := strings.Split(strings.TrimSpace(output), "\n")
			if status != 0 || lines[len(lines)-1] != tc.want {
				t.Errorf("exit status %d and %q, want the release %s as the last line", status, output, tc.want)
			}
		})
	}
}

// TestRoutesScriptAsksTheReleaseForItsRoutes: the list is read off the image
// of the release, and what is no list ends the script.
func TestRoutesScriptAsksTheReleaseForItsRoutes(t *testing.T) {
	t.Parallel()
	program := read(t, "hack/mlflow-routes.py")
	t.Run("a release", func(t *testing.T) {
		t.Parallel()
		got := upstream{routes: someRoutes}.start(t, routesScript, "3.19.0")
		if got.status != 0 || got.output != someRoutes {
			t.Fatalf("exit status %d and\n%s\nwant the routes as the image printed them:\n%s", got.status, got.output, someRoutes)
		}
		// No network and nothing mounted: the program goes in through the
		// standard input.
		want := "docker run --rm --interactive --network none ghcr.io/mlflow/mlflow:v3.19.0-full " +
			"sh -c cat > /tmp/routes.py && python /tmp/routes.py \"$1\" routes 3.19.0\n"
		if got.calls != want {
			t.Errorf("docker was called as\n%swant\n%s", got.calls, want)
		}
		if got.program != program {
			t.Error("the container was not given hack/mlflow-routes.py on its standard input")
		}
	})
	for _, release := range []string{"", "3.19", "latest", "v3.19.0", "3.19.0rc1", "3.19.0-full", "3.19.0;id", "3.19.0 x", "../3.19.0"} {
		t.Run("refuses "+strconv.Quote(release), func(t *testing.T) {
			t.Parallel()
			got := upstream{routes: someRoutes}.start(t, routesScript, release)
			if got.status != 2 || got.calls != "" {
				t.Errorf("exit status %d and the calls %q, want 2 and none:\n%s", got.status, got.calls, got.output)
			}
		})
	}
	t.Run("usage", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{{}, {"3.19.0", "3.19.1"}} {
			if got := (upstream{routes: someRoutes}).start(t, routesScript, args...); got.status != 2 || got.calls != "" {
				t.Errorf("with %q: exit status %d and the calls %q, want 2 and none:\n%s", args, got.status, got.calls, got.output)
			}
		}
	})
	failures := []struct {
		name    string
		run     upstream
		wantErr string
	}{
		{name: "the image does not list", run: upstream{routes: someRoutes, listingFails: true}, wantErr: "MLflow 3.19.0 did not list its routes"},
		{name: "nothing", run: upstream{routes: ""}, wantErr: "MLflow 3.19.0 listed no routes"},
		{name: "the release and no routes", run: upstream{routes: "# MLflow 3.19.0\n"}, wantErr: "MLflow 3.19.0 listed no routes"},
		{
			name: "no health route", run: upstream{routes: "# MLflow 3.19.0\nGET /version\nPOST /api/2.0/mlflow/experiments/create\n"},
			wantErr: "do not have GET /health, which every release has",
		},
		{
			// Not as a part of another route either.
			name: "no version route", run: upstream{routes: "# MLflow 3.19.0\nGET /health\nGET /version/of/something\n"},
			wantErr: "do not have GET /version, which every release has",
		},
		{
			// The tag of an image is a name: what is installed there says
			// which release the routes are of.
			name: "the routes of another release", run: upstream{routes: "# MLflow 3.18.1\n" + fourRoutes},
			wantErr: "did not say that its routes are those of MLflow 3.19.0: its list starts with \"# MLflow 3.18.1\"",
		},
		{
			name: "a release that only starts like it", run: upstream{routes: "# MLflow 3.19.01\n" + fourRoutes},
			wantErr: "did not say that its routes are those of MLflow 3.19.0",
		},
		{
			name: "routes that name no release", run: upstream{routes: fourRoutes},
			wantErr: "did not say that its routes are those of MLflow 3.19.0",
		},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.run.start(t, routesScript, "3.19.0")
			output, status := got.output, got.status
			if status != 1 || !strings.Contains(output, tc.wantErr) {
				t.Errorf("exit status %d, want 1 and %q:\n%s", status, tc.wantErr, output)
			}
			for line := range strings.SplitSeq(output, "\n") {
				if line != "" && slices.Contains(strings.Split(tc.run.routes, "\n"), line) {
					t.Errorf("a list that is none was printed all the same: the output has the line %q:\n%s", line, output)
				}
			}
		})
	}
	if !strings.Contains(program, "url_map") || !strings.Contains(program, "mlflow.server") {
		t.Error("hack/mlflow-routes.py no longer asks the application of MLflow for its routes")
	}
	// The stand-in for docker prints what it is told. In the image, the
	// program refuses to list for another release than the installed one.
	for _, line := range []string{
		"    from mlflow.version import VERSION\n", "    if VERSION != release:\n", `    print(f"# MLflow {release}")` + "\n",
	} {
		if !strings.Contains(program, line) {
			t.Errorf("hack/mlflow-routes.py has no line %q: it no longer holds the installed MLflow to the release "+
				"that was asked for, or no longer names it in the first line", strings.TrimSpace(line))
		}
	}
}

// routesTest returns the name of the test that the script runs to compare
// the routes.
func routesTest(t *testing.T) string {
	t.Helper()
	match := regexp.MustCompile(`(?m)^ROUTES_TEST=(Test\w+)$`).FindStringSubmatch(read(t, upstreamScript))
	if match == nil {
		t.Fatalf("%s has no `ROUTES_TEST=<name of a test>` line", upstreamScript)
	}
	return match[1]
}

// The variables in which the script hands the release and the file with its
// routes to the test of the client, by the constants of the client that hold
// their names.
var upstreamEnvironment = map[string]string{"envUpstreamRelease": "UPSTREAM_RELEASE", "envUpstreamRoutes": "UPSTREAM_ROUTES"}

// testsOfTheUpstreamList returns the tests of the client that read the list
// the script writes: the ones that read both variables of the environment,
// by the constants that hold their names. source is the text of the file.
func testsOfTheUpstreamList(source string) ([]string, error) {
	parsed, err := parser.ParseFile(token.NewFileSet(), clientRoutes, source, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	constants := map[string]string{}
	var tests []string
	for _, declaration := range parsed.Decls {
		switch declaration := declaration.(type) {
		case *ast.GenDecl:
			if declaration.Tok == token.CONST {
				textConstants(declaration, constants)
			}
		case *ast.FuncDecl:
			if declaration.Recv != nil || declaration.Body == nil || !strings.HasPrefix(declaration.Name.Name, "Test") {
				continue
			}
			if len(readFromTheEnvironment(declaration.Body)) == len(upstreamEnvironment) {
				tests = append(tests, declaration.Name.Name)
			}
		}
	}
	for _, constant := range slices.Sorted(mapKeys(upstreamEnvironment)) {
		if variable := upstreamEnvironment[constant]; constants[constant] != variable {
			return nil, fmt.Errorf("the constant %s is %q, and %s sets %s", constant, constants[constant], upstreamScript, variable)
		}
	}
	return tests, nil
}

// textConstants adds the constants of a declaration that are a text.
func textConstants(declaration *ast.GenDecl, into map[string]string) {
	for _, spec := range declaration.Specs {
		value, isValue := spec.(*ast.ValueSpec)
		if !isValue || len(value.Names) != len(value.Values) {
			continue
		}
		for at, name := range value.Names {
			literal, isLiteral := value.Values[at].(*ast.BasicLit)
			if !isLiteral || literal.Kind != token.STRING {
				continue
			}
			if text, err := strconv.Unquote(literal.Value); err == nil {
				into[name.Name] = text
			}
		}
	}
}

// readFromTheEnvironment returns the constants of upstreamEnvironment that
// the body of a function hands to os.Getenv.
func readFromTheEnvironment(body *ast.BlockStmt) map[string]bool {
	read := map[string]bool{}
	ast.Inspect(body, func(node ast.Node) bool {
		call, isCall := node.(*ast.CallExpr)
		if !isCall || len(call.Args) != 1 {
			return true
		}
		function, isSelector := call.Fun.(*ast.SelectorExpr)
		if !isSelector || function.Sel.Name != "Getenv" {
			return true
		}
		if from, isPackage := function.X.(*ast.Ident); !isPackage || from.Name != "os" {
			return true
		}
		if named, isIdent := call.Args[0].(*ast.Ident); isIdent && upstreamEnvironment[named.Name] != "" {
			read[named.Name] = true
		}
		return true
	})
	return read
}

func TestTestsOfTheUpstreamListAreFound(t *testing.T) {
	t.Parallel()
	const (
		constants = "package client\n\nconst (\n\tenvUpstreamRelease = \"UPSTREAM_RELEASE\"\n\tenvUpstreamRoutes  = \"UPSTREAM_ROUTES\"\n)\n\n"
		reads     = "func TestNewest(t *testing.T) {\n\tnamed, file := os.Getenv(envUpstreamRelease), os.Getenv(envUpstreamRoutes)\n\t_, _ = named, file\n}\n\n"
		// It has the name of a test of the routes and reads no list of the script.
		tested = "func TestTested(t *testing.T) {\n\tfor _, release := range capability.Tested() {\n\t\t_ = release\n\t}\n}\n\n"
		half   = "func TestHalf(t *testing.T) {\n\t_ = os.Getenv(envUpstreamRelease)\n\t_ = os.Getenv(\"UPSTREAM_ROUTES\")\n}\n\n"
		helper = "func upstreamList() string {\n\treturn os.Getenv(envUpstreamRelease) + os.Getenv(envUpstreamRoutes)\n}\n\n"
	)
	tests := []struct {
		name    string
		source  string
		want    []string
		wantErr string
	}{
		{name: "the test that reads both", source: constants + tested + reads + half + helper, want: []string{"TestNewest"}},
		{name: "no test reads them", source: constants + tested + half + helper},
		{name: "two tests read them", source: constants + reads + strings.Replace(reads, "TestNewest", "TestAgain", 1), want: []string{"TestNewest", "TestAgain"}},
		{
			name:    "the test reads another variable than the script sets",
			source:  strings.Replace(constants, `"UPSTREAM_ROUTES"`, `"UPSTREAM_LIST"`, 1) + reads,
			wantErr: `the constant envUpstreamRoutes is "UPSTREAM_LIST", and hack/mlflow-upstream.sh sets UPSTREAM_ROUTES`,
		},
		{
			name: "no constants", source: "package client\n\n" + reads,
			wantErr: `the constant envUpstreamRelease is "", and hack/mlflow-upstream.sh sets UPSTREAM_RELEASE`,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := testsOfTheUpstreamList(tc.source)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Errorf("testsOfTheUpstreamList() = %q, %v; want an error with %q", got, err, tc.wantErr)
				}
				return
			}
			if err != nil || !slices.Equal(got, tc.want) {
				t.Errorf("testsOfTheUpstreamList() = %q, %v; want %q", got, err, tc.want)
			}
		})
	}
}

// TestUpstreamRoutesCannotPassWithoutComparing: `make upstream-routes` is
// green only when the test of the client that reads the list of the script
// ran, for the release that was found, with the routes of that release,
// passed, and said so itself.
func TestUpstreamRoutesCannotPassWithoutComparing(t *testing.T) {
	t.Parallel()
	// The name comes from the code of the client and not from the script: a
	// script that ran another test, such as the one of the tested releases,
	// would be green whatever the newest release serves.
	source := read(t, clientRoutes)
	reading, err := testsOfTheUpstreamList(source)
	if err != nil {
		t.Fatal(err)
	}
	if len(reading) != 1 {
		t.Fatalf("%s has the tests %q that read the list of %s, want one", clientRoutes, reading, upstreamScript)
	}
	name := reading[0]
	if inScript := routesTest(t); inScript != name {
		t.Fatalf("%s runs the test %s, and the test of %s that reads its list is %s", upstreamScript, inScript, clientRoutes, name)
	}
	if !strings.Contains(source, strconv.Quote(comparedFormat)) {
		t.Fatalf("%s does not log %q, which %s waits for", clientRoutes, comparedFormat, upstreamScript)
	}
	found := upstream{
		index: indexOf(t, "3.18.1", "3.19.0"), images: []string{imageOf("3.19.0")}, routes: someRoutes, goTest: name,
	}
	said := func(release string, routes, without int) string {
		return "=== RUN   " + name + "\n=== PAUSE " + name + "\n=== CONT  " + name + "\n" +
			"    routes_test.go:680: " + fmt.Sprintf(comparedFormat, release, routes, without, 97) + "\n" +
			"--- PASS: " + name + " (0.21s)\nPASS\nok  \tinternal/client\t0.2s\n"
	}
	passed := said("3.19.0", 4, 0)
	tests := []struct {
		name string
		edit func(run *upstream)
		// wantErr is empty for a run that passes.
		wantErr string
		// wantCompared says that the comparison was reached.
		wantCompared bool
	}{
		{name: "the routes are there", edit: func(run *upstream) { run.goOutput = passed }, wantCompared: true},
		{
			// The test of the tested releases passes whatever the newest
			// release serves. The stand-in for go finds no such test here, as
			// it finds none of any other name.
			name:    "the script runs another test",
			edit:    func(run *upstream) { run.goOutput, run.goTest = passed, name+"Again" },
			wantErr: "the test " + name + " did not run", wantCompared: true,
		},
		{
			name: "the test passed and did not say what it compared",
			edit: func(run *upstream) {
				run.goOutput = "=== RUN   " + name + "\n--- PASS: " + name + " (0.21s)\nPASS\nok  \tinternal/client\t0.2s\n"
			},
			wantErr: "did not say that it compared the 4 routes of MLflow 3.19.0", wantCompared: true,
		},
		{
			name:    "the test compared the routes of another release",
			edit:    func(run *upstream) { run.goOutput = said("3.18.1", 4, 0) },
			wantErr: "did not say that it compared the 4 routes of MLflow 3.19.0", wantCompared: true,
		},
		{
			// A period of the release stands for itself.
			name:    "the test compared the routes of a release that only looks like it",
			edit:    func(run *upstream) { run.goOutput = said("3x19y0", 4, 0) },
			wantErr: "did not say that it compared the 4 routes of MLflow 3.19.0", wantCompared: true,
		},
		{
			name:    "the test compared another list",
			edit:    func(run *upstream) { run.goOutput = said("3.19.0", 604, 0) },
			wantErr: "did not say that it compared the 4 routes of MLflow 3.19.0", wantCompared: true,
		},
		{
			name:    "the test found a request without a route",
			edit:    func(run *upstream) { run.goOutput = said("3.19.0", 4, 2) },
			wantErr: "did not say that it compared the 4 routes of MLflow 3.19.0", wantCompared: true,
		},
		{
			name: "the client sent nothing",
			edit: func(run *upstream) {
				run.goOutput = strings.Replace(passed, "0 of the 97 requests", "0 of the 0 requests", 1)
			},
			wantErr: "did not say that it compared the 4 routes of MLflow 3.19.0", wantCompared: true,
		},
		{
			name: "a route is gone",
			edit: func(run *upstream) {
				run.goOutput = "--- FAIL: " + name + " (0.21s)\n    MLflow 3.19.0 has no route for GET /x\nFAIL\n"
				run.goStatus = 1
			},
			wantErr: "the client calls a route that MLflow 3.19.0 does not serve", wantCompared: true,
		},
		{
			name: "the test was skipped",
			edit: func(run *upstream) {
				run.goOutput = "=== RUN   " + name + "\n--- SKIP: " + name + " (0.00s)\nPASS\nok  \tinternal/client\t0.2s\n"
			},
			wantErr: "the test " + name + " did not run", wantCompared: true,
		},
		{
			name: "no test of that name",
			edit: func(run *upstream) {
				run.goOutput = "testing: warning: no tests to run\nPASS\nok  \tinternal/client\t0.2s\n"
			},
			wantErr: "the test " + name + " did not run", wantCompared: true,
		},
		{
			// A test whose name only starts like it.
			name:    "another test passed",
			edit:    func(run *upstream) { run.goOutput = "--- PASS: " + name + "Again (0.21s)\nPASS\n" },
			wantErr: "the test " + name + " did not run", wantCompared: true,
		},
		{
			name:    "the release does not list its routes",
			edit:    func(run *upstream) { run.goOutput, run.listingFails = passed, true },
			wantErr: "MLflow 3.19.0 did not list its routes",
		},
		{
			name:    "the list is no list",
			edit:    func(run *upstream) { run.goOutput, run.routes = passed, "# MLflow 3.19.0\nGET /nothing\n" },
			wantErr: "which every release has",
		},
		{
			name:    "no release is found",
			edit:    func(run *upstream) { run.goOutput, run.images = passed, nil },
			wantErr: "none of the newest releases of MLflow has an image",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			run := found
			tc.edit(&run)
			got := run.start(t, upstreamScript, "routes")
			output, status := got.output, got.status
			compared := "UPSTREAM_RELEASE=3.19.0 go test ./internal/client -run ^" + name + "$ -count=1 -v\n"
			if started := strings.Contains(got.calls, compared); started != tc.wantCompared {
				t.Errorf("the comparison was started: %t, want %t; the calls were\n%s", started, tc.wantCompared, got.calls)
			}
			if tc.wantCompared && got.compared != run.routes {
				t.Errorf("the test of the client was given the routes\n%s\nwant those of the release:\n%s", got.compared, run.routes)
			}
			if tc.wantErr != "" {
				if status != 1 || !strings.Contains(output, tc.wantErr) {
					t.Errorf("exit status %d, want 1 and %q:\n%s", status, tc.wantErr, output)
				}
				return
			}
			if status != 0 {
				t.Fatalf("exit status %d:\n%s", status, output)
			}
			// The log says which release was looked at.
			for _, said := range []string{
				"upstream: the newest release of MLflow with an image is 3.19.0",
				"upstream: MLflow 3.19.0 serves 4 routes",
				"upstream: MLflow 3.19.0 serves every route the client calls",
			} {
				if !strings.Contains(output, said) {
					t.Errorf("the output does not say %q:\n%s", said, output)
				}
			}
		})
	}
	t.Run("usage", func(t *testing.T) {
		t.Parallel()
		for _, args := range [][]string{{}, {"routes", "3.19.0"}, {"release", "x"}, {"testacc", "terraform"}} {
			if got := found.start(t, upstreamScript, args...); got.status != 2 || got.calls != "" {
				t.Errorf("with %q: exit status %d and the calls %q, want 2 and none:\n%s", args, got.status, got.calls, got.output)
			}
		}
	})
}

// TestUpstreamWorkflowLooksAtTheNewestRelease: the workflow runs every day
// and for every pull request, its job is the target of the Makefile and
// nothing else, and no part of it names a release: the script finds it.
func TestUpstreamWorkflowLooksAtTheNewestRelease(t *testing.T) {
	t.Parallel()
	const path = ".github/workflows/upstream.yml"
	content := read(t, path)
	parsed := parseWorkflow(t, path)

	if triggers := slices.Sorted(mapKeys(parsed.On)); !slices.Equal(triggers, []string{"pull_request", "schedule"}) {
		t.Errorf("%s starts for %q, want pull requests and a schedule", path, triggers)
	}
	var schedule []struct {
		Cron string `yaml:"cron"`
	}
	if node := parsed.On["schedule"]; node.Kind != 0 {
		if err := node.Decode(&schedule); err != nil {
			t.Fatalf("%s: schedule: %v", path, err)
		}
	}
	// A minute and an hour, and every day of every month and week.
	if len(schedule) != 1 || !regexp.MustCompile(`^\d{1,2} \d{1,2} \* \* \*$`).MatchString(schedule[0].Cron) {
		t.Errorf("%s runs on the schedule %+v, want once every day", path, schedule)
	}

	want := map[string][]string{"routes": {"make upstream-routes"}}
	for name, job := range parsed.Jobs {
		var commands []string
		for _, step := range job.Steps {
			if step.Run != "" {
				commands = append(commands, strings.TrimSpace(step.Run))
			}
			if step.If != "" || len(step.Env) != 0 {
				t.Errorf("%s, job %q: the step %q has a condition or variables of its own; the script decides",
					path, name, firstLine(step.Name, step.Uses, step.Run))
			}
		}
		if !slices.Equal(commands, want[name]) {
			t.Errorf("%s, job %q runs %q, want %q", path, name, commands, want[name])
		}
		if len(job.Env) != 0 || job.If != "" || len(job.Strategy.Matrix) != 0 {
			t.Errorf("%s, job %q has variables, a condition or a matrix; it runs once, for the release the script finds", path, name)
		}
	}
	if len(parsed.Jobs) != len(want) {
		t.Errorf("%s has the jobs %q, want %q", path, slices.Sorted(mapKeys(parsed.Jobs)), slices.Sorted(mapKeys(want)))
	}
	if len(parsed.Env) != 0 {
		t.Errorf("%s sets variables for the whole workflow: %v", path, parsed.Env)
	}
	// The release is the one that is newest on the day of the run. A
	// variable that chose it would be a pin nobody moves.
	if word := "MLFLOW_VERSION"; strings.Contains(content, word) {
		t.Errorf("%s:%d names %s; the release is not chosen there", path, lineOf(content, word), word)
	}
	if releases := mlflowReleases(content); len(releases) != 0 {
		t.Errorf("%s names the MLflow releases %v; it looks at the newest one, whichever that is", path, releases)
	}
}

func mapKeys[V any](values map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for key := range values {
			if !yield(key) {
				return
			}
		}
	}
}

// TestEveryTestedReleaseHasItsRoutes: the unit tests of the client hold its
// requests to the routes of each tested release, which were read off the
// release and recorded. A release that becomes a tested one gets its list
// in the same change, and the guide says so where the steps are.
func TestEveryTestedReleaseHasItsRoutes(t *testing.T) {
	t.Parallel()
	const dir = "internal/client/testdata"
	var want []string
	for _, release := range capability.Tested() {
		path := dir + "/routes-" + release.String() + ".txt"
		want = append(want, path)
		if !exists(path) {
			t.Errorf("there is no %s: write it with `hack/mlflow-routes.sh %s > %s`", path, release, path)
			continue
		}
		lines := strings.Split(strings.TrimSuffix(read(t, path), "\n"), "\n")
		// The MLflow that listed the routes named itself in the first line.
		if want := "# MLflow " + release.String(); lines[0] != want {
			t.Errorf("%s starts with %q, want %q: it is not the list of that release. Write it with "+
				"`hack/mlflow-routes.sh %s > %s`", path, lines[0], want, release, path)
		}
		lines = lines[1:]
		// A list of a real release has hundreds of routes.
		if len(lines) < 100 || !slices.Contains(lines, "GET /health") || !slices.Contains(lines, "GET /version") {
			t.Errorf("%s has %d lines and is not the list of a server: write it with `hack/mlflow-routes.sh %s > %s`",
				path, len(lines), release, path)
		}
		if !slices.IsSorted(lines) {
			t.Errorf("%s is not sorted, so it is not what hack/mlflow-routes.sh wrote", path)
		}
	}
	// A list of a release that is no longer tested proves nothing.
	recorded, err := filepath.Glob(filepath.Join(root, dir, "routes-*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range recorded {
		if relative := dir + "/" + filepath.Base(path); !slices.Contains(want, relative) {
			t.Errorf("%s is the list of a release that is not a tested one: %v", relative, testedReleases())
		}
	}

	guide := read(t, "AGENTS.md")
	_, steps, found := strings.Cut(guide, "\n## A new MLflow release\n")
	if !found {
		t.Fatal("AGENTS.md has no section `## A new MLflow release`")
	}
	steps, _, _ = strings.Cut(steps, "\n## ")
	for _, named := range []string{routesScript, dir + "/routes-<release>.txt"} {
		if !strings.Contains(steps, named) {
			t.Errorf("the steps of a new MLflow release in AGENTS.md do not name %s", named)
		}
	}
}
