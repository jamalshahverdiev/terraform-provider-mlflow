// Package meta holds the tests of the repository itself. They read the real
// files (workflows, Makefile, scripts, docs, examples) and fail when two of
// them that have to say the same thing no longer do. AGENTS.md lists which
// test holds which pair.
package meta

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// root is the repository, seen from the directory `go test` runs this
// package in.
const root = "../.."

func read(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(root, path))
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func exists(path string) bool {
	_, err := os.Stat(filepath.Join(root, path))
	return err == nil
}

// glob returns the files matching the pattern, relative to the repository,
// and fails when there are none: a test over no files proves nothing.
func glob(t *testing.T, pattern string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(root, pattern))
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) == 0 {
		t.Fatalf("no file matches %s", pattern)
	}
	for i, match := range matches {
		relative, err := filepath.Rel(root, match)
		if err != nil {
			t.Fatal(err)
		}
		matches[i] = filepath.ToSlash(relative)
	}
	return matches
}

// walk returns every file under the directory, relative to the repository.
func walk(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, path)
		files = append(files, filepath.ToSlash(relative))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatalf("no files under %s", dir)
	}
	return files
}

func workflows(t *testing.T) []string {
	t.Helper()
	return glob(t, ".github/workflows/*.yml")
}

var makeTarget = regexp.MustCompile(`(?m)^([a-zA-Z][a-zA-Z0-9_-]*):`)

// makeTargets returns the targets the Makefile defines.
func makeTargets(t *testing.T) map[string]bool {
	t.Helper()
	targets := map[string]bool{}
	for _, match := range makeTarget.FindAllStringSubmatch(read(t, "Makefile"), -1) {
		targets[match[1]] = true
	}
	if len(targets) == 0 {
		t.Fatal("no targets found in the Makefile")
	}
	return targets
}

// lineOf returns the 1-based line of the first occurrence, for messages.
func lineOf(content, fragment string) int {
	before, _, found := strings.Cut(content, fragment)
	if !found {
		return 0
	}
	return strings.Count(before, "\n") + 1
}
