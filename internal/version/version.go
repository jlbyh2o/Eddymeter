// Package version reports the Flowalyzer build version and compares
// release versions.
package version

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
)

// Version is the release version. Release builds set it with
// -ldflags "-X github.com/jlbyh2o/Flowalyzer/internal/version.Version=v1.2.3".
var Version = "dev"

// Semver is a parsed semantic version, such as 1.2.3 or 1.3.0-rc.1.
type Semver struct {
	Major, Minor, Patch int
	// Prerelease is the part after "-", such as "rc.1", or empty for a
	// release.
	Prerelease string
}

// String formats v without a leading "v", such as "1.2.3".
func (v Semver) String() string {
	s := strconv.Itoa(v.Major) + "." + strconv.Itoa(v.Minor) + "." + strconv.Itoa(v.Patch)
	if v.Prerelease != "" {
		s += "-" + v.Prerelease
	}
	return s
}

// semverPattern matches MAJOR.MINOR.PATCH with an optional prerelease and
// build metadata, as in https://semver.org.
var semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)` +
	`(?:-((?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*)(?:\.(?:0|[1-9]\d*|\d*[a-zA-Z-][0-9a-zA-Z-]*))*))?` +
	`(?:\+[0-9a-zA-Z-]+(?:\.[0-9a-zA-Z-]+)*)?$`)

// Parse parses a semantic version, with or without a leading "v", such as
// "v1.2.3" or "1.3.0-rc.1". Build metadata ("+...") is accepted and
// dropped.
func Parse(s string) (Semver, bool) {
	m := semverPattern.FindStringSubmatch(strings.TrimPrefix(s, "v"))
	if m == nil {
		return Semver{}, false
	}
	var v Semver
	var err error
	for i, p := range []*int{&v.Major, &v.Minor, &v.Patch} {
		if *p, err = strconv.Atoi(m[i+1]); err != nil {
			return Semver{}, false // Too large.
		}
	}
	v.Prerelease = m[4]
	return v, true
}

// gitDescribe matches the suffix git describe adds to a tag for a build
// from a later commit ("-4-gabc1234") or with local changes ("-dirty").
var gitDescribe = regexp.MustCompile(`(^|-)(\d+-g[0-9a-f]+|dirty)(-|$)`)

// ParseRelease parses the version of a published build: a semantic
// version, as Parse, that is not a development build. Development builds,
// such as "dev", or a git describe version like "1.2.3-4-gabc1234" or
// "1.2.3-dirty", report false.
func ParseRelease(s string) (Semver, bool) {
	v, ok := Parse(s)
	if !ok || gitDescribe.MatchString(v.Prerelease) {
		return Semver{}, false
	}
	return v, true
}

// Compare returns -1, 0, or +1 as a is older than, the same as, or newer
// than b, by semantic version precedence. A prerelease is older than its
// release.
func Compare(a, b Semver) int {
	if c := cmp.Compare(a.Major, b.Major); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Minor, b.Minor); c != 0 {
		return c
	}
	if c := cmp.Compare(a.Patch, b.Patch); c != 0 {
		return c
	}
	switch {
	case a.Prerelease == b.Prerelease:
		return 0
	case a.Prerelease == "":
		return 1
	case b.Prerelease == "":
		return -1
	}
	return comparePrerelease(a.Prerelease, b.Prerelease)
}

// comparePrerelease compares dot-separated prerelease identifiers:
// numeric ones numerically and below alphanumeric ones, which compare as
// text; a shorter list that matches a longer one's start is older.
func comparePrerelease(a, b string) int {
	as, bs := strings.Split(a, "."), strings.Split(b, ".")
	for i := range min(len(as), len(bs)) {
		an, aErr := strconv.ParseUint(as[i], 10, 64)
		bn, bErr := strconv.ParseUint(bs[i], 10, 64)
		var c int
		switch {
		case aErr == nil && bErr == nil:
			c = cmp.Compare(an, bn)
		case aErr == nil:
			c = -1
		case bErr == nil:
			c = 1
		default:
			c = strings.Compare(as[i], bs[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(as), len(bs))
}
