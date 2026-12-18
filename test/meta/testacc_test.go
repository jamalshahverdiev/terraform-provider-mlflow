package meta

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// writeToRun writes a file that a test may go on to run: a stand-in for a
// command, or the copy of a script.
//
// No process is started while the file is open for writing. The tests of
// this package start processes side by side, a process that is forked
// inherits every open file until it runs its own program, and Linux runs no
// file that anybody has open for writing: the run would now and then end
// with "Text file busy", on a busy machine more often. So the write holds
// the lock that os/exec takes for a fork.
func writeToRun(path string, content []byte, mode os.FileMode) error {
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	return os.WriteFile(path, content, mode)
}

// fakeTool writes an executable that stands in for a command on the PATH.
func fakeTool(t *testing.T, dir, name, script string) {
	t.Helper()
	if err := writeToRun(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// run is one run of hack/testacc.sh with stand-ins for the CLI and for
// `go`, so that nothing is really tested and everything the script decides
// is visible.
type run struct {
	// banner is the first line the CLI prints for `version`.
	banner string
	env    []string
	args   []string
	// tests is what the stand-in for `go test -json` prints as the output
	// of the tests, after its own arguments and environment.
	tests string
	// testStatus is the exit status of the stand-in for `go test`.
	testStatus int
	// realTally pipes the tests into the tally of this repository, built
	// for the test. Without it the stand-in for `go run` prints its
	// arguments, passes the output of the tests on and exits with
	// tallyStatus.
	realTally   bool
	tallyStatus int
}

var (
	tallyOnce   sync.Once
	tallyBinary string
	tallyErr    error
)

// builtTally builds internal/acctest/tally once for all tests.
func builtTally(t *testing.T) string {
	t.Helper()
	tallyOnce.Do(func() {
		dir, err := os.MkdirTemp("", "tally")
		if err != nil {
			tallyErr = err
			return
		}
		tallyBinary = filepath.Join(dir, "tally")
		build := exec.Command("go", "build", "-o", tallyBinary, "./internal/acctest/tally")
		build.Dir = root
		if output, err := build.CombinedOutput(); err != nil {
			tallyErr = fmt.Errorf("build the tally: %w\n%s", err, output)
		}
	})
	if tallyErr != nil {
		t.Fatal(tallyErr)
	}
	return tallyBinary
}

func TestMain(m *testing.M) {
	status := m.Run()
	if tallyBinary != "" {
		_ = os.RemoveAll(filepath.Dir(tallyBinary))
	}
	os.Exit(status)
}

// start runs the script and returns its output and its exit status.
func (r run) start(t *testing.T) (string, int) {
	t.Helper()
	bin := t.TempDir()
	for _, cli := range []string{"terraform", "tofu"} {
		fakeTool(t, bin, cli, `echo "`+r.banner+`"; echo "on linux_amd64"`)
	}
	tests := filepath.Join(bin, "tests.json")
	if err := os.WriteFile(tests, []byte(r.tests), 0o600); err != nil {
		t.Fatal(err)
	}
	tally := `echo "go $*"; cat; exit ` + strconv.Itoa(r.tallyStatus)
	if r.realTally {
		tally = `shift 2; exec "` + builtTally(t) + `" "$@"`
	}
	fakeTool(t, bin, "go", `case "$1" in
test)
  echo "go $*"
  echo "directory=$(pwd)"
  env | grep -E '^(TF_|MLFLOW_)' | sort
  cat "`+tests+`"
  exit `+strconv.Itoa(r.testStatus)+`
  ;;
run)
  `+tally+`
  ;;
*)
  echo "the script called go $*" >&2
  exit 64
  ;;
esac`)

	script, err := filepath.Abs(filepath.Join(root, "hack/testacc.sh"))
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command(script, r.args...)
	// Not the repository: the script has to find it by itself.
	command.Dir = t.TempDir()
	command.Env = append([]string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}, r.env...)
	output, err := command.CombinedOutput()
	if err == nil {
		return string(output), 0
	}
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		t.Fatalf("hack/testacc.sh did not run: %v", err)
	}
	return string(output), exit.ExitCode()
}

// started is what the stand-in for `go` prints when the script reaches the
// tests.
const started = "go test ./..."

// oneBelow returns the release just under a floor such as 1.17.1.
func oneBelow(t *testing.T, floor string) string {
	t.Helper()
	version, err := capability.ParseVersion(floor)
	if err != nil {
		t.Fatal(err)
	}
	if version.Patch == 0 {
		t.Fatalf("the floor %s has no lower patch release; extend this helper", floor)
	}
	version.Patch--
	return version.String()
}

func TestTestaccRefusesACLIBelowTheFloor(t *testing.T) {
	t.Parallel()
	lane := []string{"MLFLOW_VERSION=" + capability.Newest().String()}
	tests := []struct {
		name, cli, banner, floor string
	}{
		{name: "Terraform", cli: "terraform", banner: "Terraform v", floor: capability.OldestTerraform},
		{name: "OpenTofu", cli: "tofu", banner: "OpenTofu v", floor: capability.OldestOpenTofu},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			// 1.9.0 is older than both floors and sorts after them as text;
			// 1.100.0 is newer and sorts before them. Releases are numbers.
			for _, refused := range []string{oneBelow(t, tc.floor), "1.9.0", "0.15.5"} {
				output, status := run{banner: tc.banner + refused, env: lane, args: []string{tc.cli}}.start(t)
				want := tc.cli + " " + refused + " is older than " + tc.floor + ", the oldest release the provider supports"
				if status == 0 || !strings.Contains(output, want) {
					t.Errorf("%s %s: status %d, output %q; want a refusal with %q", tc.name, refused, status, output, want)
				}
				if strings.Contains(output, started) {
					t.Errorf("the tests were started with %s %s, which the script must refuse:\n%s", tc.name, refused, output)
				}
			}
			for _, accepted := range []string{tc.floor, "9.0.0", "1.99.0", "1.100.0"} {
				output, status := run{banner: tc.banner + accepted, env: lane, args: []string{tc.cli}}.start(t)
				if status != 0 || !strings.Contains(output, started) {
					t.Errorf("%s %s: status %d, the tests were not started:\n%s", tc.name, accepted, status, output)
				}
			}
		})
	}
}

// TestTestaccRunsTheDeclaredCLIRelease: a lane of the workflow matrix says
// which release it tests. With another one on the PATH the lane would
// carry a name that is not true.
func TestTestaccRunsTheDeclaredCLIRelease(t *testing.T) {
	t.Parallel()
	lane := []string{"MLFLOW_VERSION=" + capability.Newest().String()}
	tests := []struct {
		name, banner, declared string
		wantErr                string
	}{
		{name: "the declared release", banner: "Terraform v1.17.3", declared: "1.17.3"},
		{name: "nothing declared", banner: "Terraform v1.17.3"},
		{
			name: "a newer release than declared", banner: "Terraform v1.17.3", declared: "1.17.1",
			wantErr: "is terraform 1.17.3, and this run is declared as terraform 1.17.1",
		},
		{
			name: "an older release than declared", banner: "Terraform v1.17.1", declared: "1.17.3",
			wantErr: "is terraform 1.17.1, and this run is declared as terraform 1.17.3",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := lane
			if tc.declared != "" {
				env = append([]string{"TF_CLI_VERSION=" + tc.declared}, lane...)
			}
			output, status := run{banner: tc.banner, env: env, args: []string{"terraform"}}.start(t)
			if tc.wantErr == "" {
				if status != 0 || !strings.Contains(output, started) {
					t.Errorf("status %d, the tests were not started:\n%s", status, output)
				}
				return
			}
			if status == 0 || !strings.Contains(output, tc.wantErr) || strings.Contains(output, started) {
				t.Errorf("status %d, output %q; want a refusal with %q before the tests", status, output, tc.wantErr)
			}
		})
	}
}

// expectedTests returns the number of acceptance tests hack/testacc.sh
// expects of a run of the whole suite.
func expectedTests(t *testing.T) int {
	t.Helper()
	match := regexp.MustCompile(`(?m)^ACCEPTANCE_TESTS=(\d+)$`).FindStringSubmatch(read(t, "hack/testacc.sh"))
	if match == nil {
		t.Fatal("hack/testacc.sh has no `ACCEPTANCE_TESTS=<number>` line")
	}
	number, err := strconv.Atoi(match[1])
	if err != nil || number < 1 {
		t.Fatalf("hack/testacc.sh expects %q acceptance tests; that is no number of tests", match[1])
	}
	return number
}

func TestTestaccSetsUpTheRun(t *testing.T) {
	t.Parallel()
	repository, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	wholeSuite := fmt.Sprintf("go run ./internal/acctest/tally -passed %d -no-skips\n", expectedTests(t))
	shell := []string{
		"MLFLOW_VERSION=3.15.2",
		// What a developer's shell may hold for another server.
		"MLFLOW_TRACKING_URI=https://production.example", "MLFLOW_TRACKING_USERNAME=me",
		"MLFLOW_TRACKING_PASSWORD=mine", "MLFLOW_TRACKING_TOKEN=tok", "MLFLOW_WORKSPACE=prod",
		"MLFLOW_TRACKING_SERVER_CERT_PATH=/ca", "MLFLOW_TRACKING_CLIENT_CERT_PATH=/cert",
		"MLFLOW_TRACKING_INSECURE_TLS=true",
	}
	tests := []struct {
		name    string
		cli     string
		banner  string
		env     []string
		args    []string
		want    []string
		wantNot []string
	}{
		{
			name: "terraform with the defaults", cli: "terraform", banner: "Terraform v" + capability.OldestTerraform,
			want: []string{
				"go test ./... -run ^TestAcc -count=1 -timeout 30m -json\n",
				// From the repository, wherever the script was called from.
				"directory=" + repository + "\n",
				"TF_ACC=1\n", "TF_ACC_TERRAFORM_PATH=", "/terraform\n",
				"MLFLOW_VERSION=3.15.2\n", "MLFLOW_ACC_SERVERS=plain,auth,authws,authws-pg\n",
				"MLFLOW_ACC_PLAIN_URL=http://127.0.0.1:5001\n", "MLFLOW_ACC_AUTH_URL=http://127.0.0.1:5002\n",
				"MLFLOW_ACC_AUTHWS_URL=http://127.0.0.1:5003/mlflow\n", "MLFLOW_ACC_AUTHWS_PG_URL=http://127.0.0.1:5004\n",
				"MLFLOW_ACC_RECEIVER_URL=http://127.0.0.1:5005\n",
				wholeSuite,
			},
			wantNot: []string{"TF_ACC_PROVIDER_HOST", "MLFLOW_TRACKING_", "MLFLOW_WORKSPACE", "a part of the suite"},
		},
		{
			name: "tofu, other ports, fewer servers, more arguments", cli: "tofu", banner: "OpenTofu v" + capability.OldestOpenTofu,
			env: []string{
				"MLFLOW_ACC_SERVERS=plain,auth", "PLAIN_PORT=6001", "AUTH_PORT=6002", "AUTHWS_PORT=6003", "AUTHWS_PG_PORT=6004",
				"RECEIVER_PORT=6005",
			},
			args: []string{"-run", "TestAccServerDataSource", "-v"},
			want: []string{
				"go test ./... -run ^TestAcc -count=1 -timeout 30m -json -run TestAccServerDataSource -v\n",
				"TF_ACC=1\n", "TF_ACC_TERRAFORM_PATH=", "/tofu\n", "TF_ACC_PROVIDER_HOST=registry.opentofu.org\n",
				"MLFLOW_ACC_SERVERS=plain,auth\n",
				"MLFLOW_ACC_PLAIN_URL=http://127.0.0.1:6001\n", "MLFLOW_ACC_AUTH_URL=http://127.0.0.1:6002\n",
				"MLFLOW_ACC_AUTHWS_URL=http://127.0.0.1:6003/mlflow\n", "MLFLOW_ACC_AUTHWS_PG_URL=http://127.0.0.1:6004\n",
				"MLFLOW_ACC_RECEIVER_URL=http://127.0.0.1:6005\n",
				"a run of a part of the suite: the number of tests is not checked\n",
				"go run ./internal/acctest/tally\n",
			},
			wantNot: []string{"MLFLOW_TRACKING_", "MLFLOW_WORKSPACE", "-passed", "-no-skips"},
		},
		{
			// Every server, and still a part: the arguments select tests.
			name: "every server and a selection of tests", cli: "terraform", banner: "Terraform v" + capability.OldestTerraform,
			args:    []string{"-run=TestAccProvider"},
			want:    []string{"a run of a part of the suite", "go run ./internal/acctest/tally\n"},
			wantNot: []string{"-passed", "-no-skips"},
		},
		{
			// The three servers a full run had before there were four.
			name: "all servers but one", cli: "terraform", banner: "Terraform v" + capability.OldestTerraform,
			env:     []string{"MLFLOW_ACC_SERVERS=plain,auth,authws"},
			want:    []string{"a run of a part of the suite", "go run ./internal/acctest/tally\n"},
			wantNot: []string{"-passed", "-no-skips"},
		},
		{
			name: "fewer servers and no arguments", cli: "terraform", banner: "Terraform v" + capability.OldestTerraform,
			env:     []string{"MLFLOW_ACC_SERVERS=plain"},
			want:    []string{"a run of a part of the suite", "go run ./internal/acctest/tally\n"},
			wantNot: []string{"-passed", "-no-skips"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, status := run{banner: tc.banner, env: append(shell, tc.env...), args: append([]string{tc.cli}, tc.args...)}.start(t)
			if status != 0 {
				t.Fatalf("status %d:\n%s", status, output)
			}
			for _, want := range tc.want {
				if !strings.Contains(output, want) {
					t.Errorf("the run lacks %q:\n%s", want, output)
				}
			}
			for _, unwanted := range tc.wantNot {
				if strings.Contains(output, unwanted) {
					t.Errorf("the run must not have %q:\n%s", unwanted, output)
				}
			}
		})
	}
}

// TestTestaccFailsWhenEitherSideOfThePipeFails: the tests are piped into
// the tally, and a pipe reports the status of its last command unless told
// otherwise.
func TestTestaccFailsWhenEitherSideOfThePipeFails(t *testing.T) {
	t.Parallel()
	lane := []string{"MLFLOW_VERSION=" + capability.Newest().String()}
	banner := "Terraform v" + capability.OldestTerraform
	tests := []struct {
		name                    string
		testStatus, tallyStatus int
		wantStatus              int
	}{
		{name: "both succeed", wantStatus: 0},
		{name: "go test fails", testStatus: 1, wantStatus: 1},
		{name: "go test does not build", testStatus: 2, wantStatus: 2},
		{name: "the tally refuses the run", tallyStatus: 1, wantStatus: 1},
		{name: "both fail", testStatus: 1, tallyStatus: 3, wantStatus: 3},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, status := run{
				banner: banner, env: lane, args: []string{"terraform"},
				testStatus: tc.testStatus, tallyStatus: tc.tallyStatus,
			}.start(t)
			if status != tc.wantStatus {
				t.Errorf("status %d, want %d:\n%s", status, tc.wantStatus, output)
			}
			if !strings.Contains(output, started) {
				t.Errorf("the tests were not started:\n%s", output)
			}
		})
	}
}

// events is the output of `go test -json` for acceptance tests with the
// given outcomes.
func events(passed, skipped, failed int) string {
	var lines strings.Builder
	number := 0
	for action, count := range map[string]int{"pass": passed, "skip": skipped, "fail": failed} {
		for range count {
			number++
			fmt.Fprintf(&lines, `{"Action":%q,"Package":"example/provider","Test":"TestAccStandIn/%d"}`+"\n", action, number)
		}
	}
	return lines.String()
}

// TestTestaccCountsWhatTheTestsDid runs the script with the real tally and
// made-up test output. `go test` exits 0 in every case but the last two:
// what `go test` calls a success is not enough for a lane.
func TestTestaccCountsWhatTheTestsDid(t *testing.T) {
	t.Parallel()
	expected := expectedTests(t)
	lane := []string{"MLFLOW_VERSION=" + capability.Newest().String()}
	banner := "Terraform v" + capability.OldestTerraform
	tests := []struct {
		name       string
		env        []string
		args       []string
		tests      string
		testStatus int
		wantStatus int
		want       string
	}{
		{
			name: "the whole suite passed", tests: events(expected, 0, 0),
			want: fmt.Sprintf("acceptance tests, subtests included: %d passed, 0 skipped, 0 failed", expected),
		},
		{
			// The tests did not see that this is an acceptance run.
			name: "every test was skipped", tests: events(0, expected, 0), wantStatus: 1,
			want: "FAIL: no acceptance test passed, so the run proved nothing",
		},
		{
			name: "no test ran at all", tests: "", wantStatus: 1,
			want: "FAIL: no acceptance test passed",
		},
		{
			// A server did not start, and its tests skipped instead of failing.
			name: "some tests were skipped", tests: events(expected-4, 4, 0), wantStatus: 1,
			want: "FAIL: 4 acceptance tests were skipped in a run that has every server",
		},
		{
			name: "a test is gone", tests: events(expected-1, 0, 0), wantStatus: 1,
			want: fmt.Sprintf("FAIL: %d acceptance tests passed, and the repository says a full run has %d", expected-1, expected),
		},
		{
			name: "a test was added and the number was not", tests: events(expected+1, 0, 0), wantStatus: 1,
			want: fmt.Sprintf("set ACCEPTANCE_TESTS in hack/testacc.sh to %d", expected+1),
		},
		{
			name: "a selection of tests may be any number", args: []string{"-run=TestAccStandIn"},
			tests: events(2, 1, 0),
			want:  "acceptance tests, subtests included: 2 passed, 1 skipped, 0 failed",
		},
		{
			name: "a selection of tests that all skip proves nothing either", args: []string{"-run=TestAccStandIn"},
			tests: events(0, 3, 0), wantStatus: 1,
			want: "FAIL: no acceptance test passed",
		},
		{
			name: "fewer servers may skip the tests of the others", env: []string{"MLFLOW_ACC_SERVERS=plain"},
			tests: events(5, 20, 0),
			want:  "acceptance tests, subtests included: 5 passed, 20 skipped, 0 failed",
		},
		{
			name: "a test failed", tests: events(expected-1, 0, 1), testStatus: 1, wantStatus: 1,
			want: "FAIL: 1 failed",
		},
		{
			// go test says it failed and no event says why.
			name: "go test failed without a failed test", tests: events(expected, 0, 0), testStatus: 1, wantStatus: 1,
			want: fmt.Sprintf("%d passed", expected),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, status := run{
				banner: banner, env: append(lane, tc.env...), args: append([]string{"terraform"}, tc.args...),
				tests: tc.tests, testStatus: tc.testStatus, realTally: true,
			}.start(t)
			if status != tc.wantStatus || !strings.Contains(output, tc.want) {
				t.Errorf("status %d, want %d and an output with %q:\n%s", status, tc.wantStatus, tc.want, output)
			}
		})
	}
}

func TestTestaccUsageErrors(t *testing.T) {
	t.Parallel()
	lane := []string{"MLFLOW_VERSION=3.18.1"}
	tests := []struct {
		name   string
		banner string
		env    []string
		args   []string
		want   string
	}{
		{name: "no CLI named", banner: "Terraform v9.0.0", env: lane, want: "usage:"},
		{name: "another CLI", banner: "Terraform v9.0.0", env: lane, args: []string{"terragrunt"}, want: "usage:"},
		{
			name: "no MLflow release declared", banner: "Terraform v9.0.0", args: []string{"terraform"},
			want: "set MLFLOW_VERSION to the release of the running test servers",
		},
		{
			name: "a CLI whose version cannot be read", banner: "something else", env: lane, args: []string{"terraform"},
			want: "cannot read the version of",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			output, status := run{banner: tc.banner, env: tc.env, args: tc.args}.start(t)
			if status == 0 || !strings.Contains(output, tc.want) {
				t.Errorf("status %d, output %q; want a failure with %q", status, output, tc.want)
			}
			if strings.Contains(output, started) {
				t.Errorf("the tests were started:\n%s", output)
			}
		})
	}
}
