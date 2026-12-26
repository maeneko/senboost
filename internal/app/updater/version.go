package updater

import (
	"fmt"
	"strconv"
	"strings"
)

// Semver is a lenient three-part version: a missing minor or patch counts as
// zero. Prerelease and build suffixes are ignored when comparing.
type Semver struct {
	Major int
	Minor int
	Patch int
}

// ParseSemver accepts "1.2.3", "v1.2.3", "1.2" and "1"; a leading "v" (any
// case) and "-prerelease" / "+build" suffixes are tolerated. Garbage is
// rejected.
func ParseSemver(raw string) (Semver, error) {
	text := strings.TrimSpace(raw)
	if strings.HasPrefix(text, "v") || strings.HasPrefix(text, "V") {
		text = text[1:]
	}
	if text == "" {
		return Semver{}, fmt.Errorf("empty version %q", raw)
	}
	if i := strings.IndexAny(text, "-+"); i >= 0 {
		text = text[:i]
	}
	parts := strings.Split(text, ".")
	if len(parts) > 3 {
		return Semver{}, fmt.Errorf("version %q has too many parts", raw)
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" {
			return Semver{}, fmt.Errorf("version %q has an empty part", raw)
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return Semver{}, fmt.Errorf("version %q is not numeric", raw)
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil {
			return Semver{}, fmt.Errorf("version %q: %w", raw, err)
		}
		nums[i] = n
	}
	return Semver{Major: nums[0], Minor: nums[1], Patch: nums[2]}, nil
}

// Compare returns -1, 0 or 1 when a is lower, equal or higher than b.
func CompareSemver(a, b Semver) int {
	if c := cmpInt(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmpInt(a.Minor, b.Minor); c != 0 {
		return c
	}
	return cmpInt(a.Patch, b.Patch)
}

func cmpInt(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	default:
		return 0
	}
}

// String renders the canonical "major.minor.patch" form.
func (v Semver) String() string {
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}
