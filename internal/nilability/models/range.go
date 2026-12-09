package models

import (
	"fmt"
	"go/version"
	"strings"

	"golang.org/x/mod/semver"
)

// Range is a conjunction of version bounds, written ">=1.8.0, <2.0.0".
type Range struct {
	text string
	goVersions bool
	bounds []bound
}

type bound struct {
	operator string
	version string
}

// String returns the range as written in its file.
func (r Range) String() string {
	return r.text
}

// ParseRange parses a comma-separated list of bounds, each one of >=, >,
// <=, < or = followed by a version. Go ranges use Go release versions such
// as 1.22 or 1.22.3; module ranges use semantic versions without the v.
func ParseRange(text string, goVersions bool) (Range, error) {
	result := Range{text: text, goVersions: goVersions}
	for part := range strings.SplitSeq(text, ",") {
		part = strings.TrimSpace(part)
		operator := ""
		for _, candidate := range []string{">=", "<=", ">", "<", "="} {
			if strings.HasPrefix(part, candidate) {
				operator = candidate
				break
			}
		}
		if operator == "" {
			return Range{}, fmt.Errorf("version bound %q has no operator", part)
		}
		value := strings.TrimSpace(strings.TrimPrefix(part, operator))
		canonical := canonicalVersion(value, goVersions)
		if canonical == "" {
			return Range{}, fmt.Errorf("version bound %q has an invalid version", part)
		}
		result.bounds = append(result.bounds, bound{operator: operator, version: canonical})
	}
	return result, nil
}

// Contains reports whether a version satisfies every bound. A version that
// cannot be read, such as the empty version of a module replaced by a
// directory, satisfies no range, so its entries fall back to the convention.
func (r Range) Contains(value string) bool {
	canonical := canonicalVersion(strings.TrimPrefix(value, r.prefix()), r.goVersions)
	if canonical == "" {
		return false
	}
	for _, bound := range r.bounds {
		order := r.compare(canonical, bound.version)
		var holds bool
		switch bound.operator {
		case ">=":
			holds = order >= 0
		case ">":
			holds = order > 0
		case "<=":
			holds = order <= 0
		case "<":
			holds = order < 0
		default:
			holds = order == 0
		}
		if !holds {
			return false
		}
	}
	return true
}

func (r Range) prefix() string {
	if r.goVersions {
		return "go"
	}
	return "v"
}

// compare orders a version against a bound. A Go bound without a patch
// release, such as 1.27, is a language version and compares against the
// version's language, so <=1.27 holds for go1.27.4.
func (r Range) compare(left, right string) int {
	if r.goVersions {
		if version.Lang(right) == right {
			return version.Compare(version.Lang(left), right)
		}
		return version.Compare(left, right)
	}
	return semver.Compare(left, right)
}

// canonicalVersion returns the version in the form its comparison function
// reads, "go1.22.3" or "v1.8.0", or "" when it is not one.
func canonicalVersion(value string, goVersions bool) string {
	if value == "" || strings.HasPrefix(value, "go") || strings.HasPrefix(value, "v") {
		return ""
	}
	if goVersions {
		if !version.IsValid("go" + value) {
			return ""
		}
		return "go" + value
	}
	if !semver.IsValid("v" + value) {
		return ""
	}
	return "v" + value
}
