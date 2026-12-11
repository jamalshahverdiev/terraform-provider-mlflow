package meta

import (
	"os"
	"path/filepath"
)

// isExecutable reports whether the file exists with an execute bit, as git
// records it.
func isExecutable(path string) bool {
	info, err := os.Stat(filepath.Join(root, path))
	return err == nil && !info.IsDir() && info.Mode().Perm()&0o111 != 0
}
