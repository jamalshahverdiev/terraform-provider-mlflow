package main

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// stream builds the output of `go test -json` for tests with the given
// outcomes, in the form "pass TestAccA/plain".
func stream(outcomes ...string) string {
	var lines strings.Builder
	for _, outcome := range outcomes {
		action, test, _ := strings.Cut(outcome, " ")
		fmt.Fprintf(&lines, `{"Action":"run","Package":"example/provider","Test":%q}`+"\n", test)
		fmt.Fprintf(&lines, `{"Action":"output","Package":"example/provider","Test":%q,"Output":"--- %s: %s\n"}`+"\n",
			test, strings.ToUpper(action), test)
		fmt.Fprintf(&lines, `{"Action":%q,"Package":"example/provider","Test":%q,"Elapsed":0.1}`+"\n", action, test)
	}
	return lines.String()
}

const packagePassed = `{"Action":"output","Package":"example/provider","Output":"ok  \texample/provider\t1.2s\n"}
{"Action":"pass","Package":"example/provider","Elapsed":1.2}
`

func TestTally(t *testing.T) {
	t.Parallel()
	three := stream("pass TestAccServer", "pass TestAccServer/plain", "pass TestAccServer/auth") + packagePassed
	tests := []struct {
		name    string
		input   string
		checks  rules
		wantErr string // empty: the run is accepted
		wantOut []string
	}{
		{
			name: "the whole suite, as the repository says", input: three, checks: rules{passed: 3, noSkips: true},
			wantOut: []string{
				"--- PASS: TestAccServer/plain\n", "ok  \texample/provider\t1.2s\n",
				"acceptance tests, subtests included: 3 passed, 0 skipped, 0 failed\n",
			},
		},
		{name: "a part of the suite", input: three},
		{
			// What `go test` calls a success: every test skipped, because
			// the tests did not see that this is an acceptance run.
			name:    "every test skipped",
			input:   stream("skip TestAccServer", "skip TestAccLane") + packagePassed,
			wantErr: "no acceptance test passed, so the run proved nothing",
			wantOut: []string{"acceptance tests, subtests included: 0 passed, 2 skipped, 0 failed\n"},
		},
		{
			name: "every test skipped, in a run of the whole suite", checks: rules{passed: 3, noSkips: true},
			input:   stream("skip TestAccServer", "skip TestAccLane") + packagePassed,
			wantErr: "no acceptance test passed",
		},
		{name: "no test at all", input: packagePassed, wantErr: "no acceptance test passed"},
		{name: "no output at all", input: "", wantErr: "no acceptance test passed"},
		{
			// Only acceptance tests count: a unit test that slipped into the
			// selection proves nothing about the servers.
			name: "tests that are not acceptance tests", input: stream("pass TestUnit", "pass TestUnit/case"),
			wantErr: "no acceptance test passed",
		},
		{
			name: "a server was not there and its tests skipped", checks: rules{passed: 3, noSkips: true},
			input:   stream("pass TestAccServer", "pass TestAccServer/plain", "skip TestAccServer/auth", "pass TestAccOther"),
			wantErr: "1 acceptance tests were skipped in a run that has every server; a test must fail, not skip",
			wantOut: []string{"example/provider TestAccServer/auth"},
		},
		{
			name:  "a skip in a part of the suite is not judged",
			input: stream("pass TestAccServer", "skip TestAccServer/auth"),
		},
		{
			name: "fewer tests than the repository says", checks: rules{passed: 4, noSkips: true}, input: three,
			wantErr: "3 acceptance tests passed, and the repository says a full run has 4",
		},
		{
			name: "more tests than the repository says", checks: rules{passed: 2, noSkips: true}, input: three,
			wantErr: "set ACCEPTANCE_TESTS in hack/testacc.sh to 3",
		},
		{
			name: "a test failed", checks: rules{passed: 3, noSkips: true},
			input:   stream("pass TestAccServer", "pass TestAccServer/plain", "pass TestAccOther", "fail TestAccServer/auth"),
			wantErr: "1 failed:\n  example/provider TestAccServer/auth",
		},
		{
			name: "a package broke off without a failed test", checks: rules{passed: 3},
			input:   three + `{"Action":"fail","Package":"example/other","Elapsed":0.1}` + "\n",
			wantErr: "1 failed:\n  example/other",
		},
		{
			name:    "a package that does not build",
			input:   three + `{"ImportPath":"example/broken","Action":"build-fail"}` + "\n",
			wantErr: "1 failed",
		},
		{
			name:    "lines that are not events are shown and not counted",
			input:   "go: downloading example.com/module v1.0.0\n" + three + `{"some":"json"}` + "\nlast line without an end",
			wantOut: []string{"go: downloading example.com/module v1.0.0\n", `{"some":"json"}` + "\n", "last line without an end\n"},
		},
		{
			name:    "the same test name in two packages counts twice",
			checks:  rules{passed: 2},
			input:   stream("pass TestAccLane") + strings.ReplaceAll(stream("pass TestAccLane"), "example/provider", "example/acctest"),
			wantOut: []string{"2 passed"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			err := tally(strings.NewReader(tc.input), &out, tc.checks)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("tally() = %v, want the run accepted", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("tally() = %v, want an error with %q", err, tc.wantErr)
			}
			shown := out.String()
			if err != nil {
				shown += err.Error()
			}
			for _, want := range tc.wantOut {
				if !strings.Contains(shown, want) {
					t.Errorf("the output lacks %q:\n%s", want, shown)
				}
			}
		})
	}
}

// failingReader breaks off after its text, as a pipe from a killed process.
type failingReader struct {
	text string
	done bool
}

func (r *failingReader) Read(buffer []byte) (int, error) {
	if r.done {
		return 0, errors.New("broken pipe")
	}
	r.done = true
	return copy(buffer, r.text), nil
}

func TestTallyReportsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	err := tally(&failingReader{text: stream("pass TestAccServer")}, &out, rules{})
	if err == nil || !strings.Contains(err.Error(), "read the output of go test: broken pipe") {
		t.Errorf("tally() = %v, want the read error and not a verdict on half a run", err)
	}
}
