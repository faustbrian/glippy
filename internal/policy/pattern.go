package policy

import (
	"errors"
	"path"
	"strings"
	"unicode"
)

// PackagePlaceholder is the one-segment wildcard that a structural policy
// package pattern may name once to capture a package segment.
const PackagePlaceholder = "{package}"

// PackagePattern matches import paths for the structural policy rules. A
// pattern is an import path whose segments are literal, "*" (any one segment),
// or PackagePlaceholder (any one segment, captured), optionally followed by
// "/..." to match the package and every package below it.
type PackagePattern struct {
	raw string
	segments []string
	tree bool
	capture int
}

// ParsePackagePattern validates one structural policy package pattern.
func ParsePackagePattern(pattern string) (PackagePattern, error) {
	if pattern == "" ||
		path.Clean(pattern) != pattern ||
		strings.HasPrefix(pattern, "/") ||
		strings.ContainsFunc(
			pattern,
			func(character rune) bool {
				return unicode.IsSpace(character) || character == '\\'
			},
		) {
		return PackagePattern{}, errors.New("package pattern must be a clean import path")
	}
	parsed := PackagePattern{raw: pattern, capture: -1}
	base := pattern
	if trimmed, tree := strings.CutSuffix(pattern, "/..."); tree {
		base, parsed.tree = trimmed, true
	}
	for index, segment := range strings.Split(base, "/") {
		switch {
		case segment == "*":
		case segment == PackagePlaceholder:
			if parsed.capture >= 0 {
				return PackagePattern{}, errors.New(
					"package pattern may name {package} at most once",
				)
			}
			parsed.capture = index
		case segment == "." ||
			segment == ".." ||
			strings.Contains(segment, "...") ||
			strings.ContainsAny(segment, "*{}"):
			return PackagePattern{}, errors.New(
				"package pattern segments must be literal, *, or {package}, with /... only at the end",
			)
		}
		parsed.segments = append(parsed.segments, segment)
	}
	return parsed, nil
}

// String returns the pattern as configured.
func (p PackagePattern) String() string {
	return p.raw
}

// Tree reports whether the pattern ends in "/..." and so also matches every
// package below its base.
func (p PackagePattern) Tree() bool {
	return p.tree
}

// Captures reports whether the pattern names PackagePlaceholder.
func (p PackagePattern) Captures() bool {
	return p.capture >= 0
}

// Match reports whether importPath matches the pattern and returns the segment
// captured by PackagePlaceholder, or "" when the pattern names none.
func (p PackagePattern) Match(importPath string) (string, bool) {
	segments := strings.Split(importPath, "/")
	if len(segments) < len(p.segments) || (!p.tree && len(segments) != len(p.segments)) {
		return "", false
	}
	for index, want := range p.segments {
		if want != "*" && want != PackagePlaceholder && want != segments[index] {
			return "", false
		}
	}
	if p.capture < 0 {
		return "", true
	}
	return segments[p.capture], true
}
