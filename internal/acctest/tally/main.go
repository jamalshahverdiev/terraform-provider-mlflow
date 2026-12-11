// Command tally reads the output of `go test -json` for a run of the
// acceptance tests, prints it the way `go test -v` would have, and then
// decides whether the run proved anything. hack/testacc.sh pipes the tests
// through it.
//
// `go test` is as content with tests that were all skipped as with tests
// that passed. A run in which the tests could not find their servers, or in
// which a change made them skip, would be green. So the tests that passed
// are counted, and a run of the whole suite has to pass exactly the number
// the repository names and skip none.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
)

func main() {
	var checks rules
	flag.IntVar(&checks.passed, "passed", 0,
		"the number of acceptance tests, subtests included, that have to pass; 0 accepts any number above none")
	flag.BoolVar(&checks.noSkips, "no-skips", false, "fail when an acceptance test was skipped")
	flag.Parse()

	if err := tally(os.Stdin, os.Stdout, checks); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL:", err)
		os.Exit(1)
	}
}

// rules are what a run has to meet beyond having no failure.
type rules struct {
	// passed is the exact number of acceptance tests that have to pass.
	// Zero is for a run of a part of the suite: any number above none.
	passed int
	// noSkips is for a run that has every server: there, a skip means that
	// a test could not see what the run declared.
	noSkips bool
}

// event is one line of `go test -json`.
type event struct {
	Action  string
	Package string
	Test    string
	Output  string
}

// acceptancePrefix is what the name of every acceptance test starts with;
// it is what hack/testacc.sh selects the tests by.
const acceptancePrefix = "TestAcc"

// tally copies the output of the tests to out and returns an error when
// the run failed or did not meet the rules.
func tally(in io.Reader, out io.Writer, checks rules) error {
	var passed, skipped, failed []string
	reader := bufio.NewReader(in)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			var one event
			if err := json.Unmarshal(line, &one); err != nil || one.Action == "" {
				// Not an event: the tool chain speaking for itself. Shown as
				// it is, so that nothing the run said is lost.
				if _, err := out.Write(append(bytes.TrimRight(line, "\n"), '\n')); err != nil {
					return err
				}
			} else {
				if _, err := io.WriteString(out, one.Output); err != nil {
					return err
				}
				name := one.Package + " " + one.Test
				switch {
				case one.Action == "fail" || one.Action == "build-fail":
					// Also without a test name: a package that failed to build
					// or broke off.
					failed = append(failed, strings.TrimSpace(name))
				case !strings.HasPrefix(one.Test, acceptancePrefix):
				case one.Action == "pass":
					passed = append(passed, name)
				case one.Action == "skip":
					skipped = append(skipped, name)
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return fmt.Errorf("read the output of go test: %w", readErr)
		}
	}

	if _, err := fmt.Fprintf(out, "\nacceptance tests, subtests included: %d passed, %d skipped, %d failed\n",
		len(passed), len(skipped), len(failed)); err != nil {
		return err
	}
	switch {
	case len(failed) > 0:
		return fmt.Errorf("%d failed:\n%s", len(failed), list(failed))
	case len(passed) == 0:
		return errors.New("no acceptance test passed, so the run proved nothing; were the tests skipped, " +
			"or does the selection match none?")
	case checks.noSkips && len(skipped) > 0:
		return fmt.Errorf("%d acceptance tests were skipped in a run that has every server; a test must fail, "+
			"not skip, when it cannot see what the run declared:\n%s", len(skipped), list(skipped))
	case checks.passed > 0 && len(passed) != checks.passed:
		return fmt.Errorf("%d acceptance tests passed, and the repository says a full run has %d; if tests "+
			"were added or removed on purpose, set ACCEPTANCE_TESTS in hack/testacc.sh to %d",
			len(passed), checks.passed, len(passed))
	}
	return nil
}

// list prints names one to a line, in a stable order.
func list(names []string) string {
	sorted := slices.Sorted(slices.Values(names))
	return "  " + strings.Join(sorted, "\n  ")
}
