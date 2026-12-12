package meta

import (
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jamalshahverdiev/terraform-provider-mlflow/internal/capability"
)

// A row of the table of recorded answers: the file, in backticks, first.
var recordedRow = regexp.MustCompile("(?m)^\\| `([^`]+)` \\|")

// TestEveryRecordedAnswerIsListed: internal/client/testdata holds answers
// of real servers, and its README says for each which request to which
// release it answers. A file without a row is an answer nobody can
// reproduce or judge; a row without a file describes a test that does not
// exist.
func TestEveryRecordedAnswerIsListed(t *testing.T) {
	t.Parallel()
	const dir = "internal/client/testdata"
	listed := map[string]bool{}
	for _, row := range recordedRow.FindAllStringSubmatch(read(t, dir+"/README.md"), -1) {
		name := row[1]
		if !strings.Contains(name, "<release>") {
			listed[name] = true
			continue
		}
		// One row for an answer that was recorded from every tested release.
		for _, release := range capability.Tested() {
			listed[strings.ReplaceAll(name, "<release>", release.String())] = true
		}
	}
	if len(listed) == 0 {
		t.Fatalf("%s/README.md lists no file; the test reads the table wrong", dir)
	}
	var recorded []string
	for _, path := range glob(t, dir+"/*") {
		if name := filepath.Base(path); name != "README.md" {
			recorded = append(recorded, name)
		}
	}
	for _, name := range recorded {
		if !listed[name] {
			t.Errorf("%s/%s has no row in the README of the directory: say which request it answers, with which "+
				"status, and on which release", dir, name)
		}
	}
	for name := range listed {
		if !slices.Contains(recorded, name) {
			t.Errorf("the README of %s lists %s, and there is no such file", dir, name)
		}
	}
}
