package capability

import (
	"cmp"
	"fmt"
	"regexp"
	"strconv"
)

// Version is an MLflow release number. The zero value means "not known":
// a server may refuse to tell its version to the provider's user.
type Version struct {
	Major, Minor, Patch int
}

// versionPattern takes the three leading numbers and tolerates what MLflow
// appends to them between releases: "3.19.0.dev0", "3.19.0rc1".
var versionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:[.+\-a-zA-Z][0-9A-Za-z.+\-]*)?$`)

// ParseVersion reads a release number as MLflow prints it. A development or
// release-candidate suffix is dropped, because features are compared by the
// release they belong to.
func ParseVersion(text string) (Version, error) {
	match := versionPattern.FindStringSubmatch(text)
	if match == nil {
		return Version{}, fmt.Errorf("%q is not an MLflow version such as 3.18.1", text)
	}
	var numbers [3]int
	for i := range numbers {
		number, err := strconv.Atoi(match[i+1])
		if err != nil {
			return Version{}, fmt.Errorf("%q is not an MLflow version: %w", text, err)
		}
		numbers[i] = number
	}
	return Version{Major: numbers[0], Minor: numbers[1], Patch: numbers[2]}, nil
}

// IsZero reports whether the version is not known.
func (v Version) IsZero() bool {
	return v == Version{}
}

// Compare returns a negative number when v is older than other, zero when
// they are the same release and a positive number when v is newer.
func (v Version) Compare(other Version) int {
	return cmp.Or(
		cmp.Compare(v.Major, other.Major),
		cmp.Compare(v.Minor, other.Minor),
		cmp.Compare(v.Patch, other.Patch),
	)
}

// Less reports whether v is an older release than other.
func (v Version) Less(other Version) bool {
	return v.Compare(other) < 0
}

// String prints the version as MLflow does, and nothing for an unknown one.
func (v Version) String() string {
	if v.IsZero() {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}
