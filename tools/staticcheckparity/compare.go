package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Finding is one report normalized to what both tools share: the
// module-relative path, the line, and the Staticcheck check ID. A Glippy
// finding carries every check its rule covers.
type Finding struct {
	Path string
	Line int
	Checks []string
	Source string
}

func (f Finding) String() string {
	return fmt.Sprintf("%s:%d %s (%s)", f.Path, f.Line, strings.Join(f.Checks, ","), f.Source)
}

type staticcheckDiagnostic struct {
	Code string `json:"code"`
	Location struct {
		File string `json:"file"`
		Line int `json:"line"`
	} `json:"location"`
	Message string `json:"message"`
}

// StaticcheckFindings reads staticcheck's -f json output, one object per
// line, keeping the checks in selected. A compile error fails the run,
// because Staticcheck then skips the package.
func StaticcheckFindings(report []byte, root string, selected []string) ([]Finding, error) {
	var findings []Finding
	scanner := bufio.NewScanner(bytes.NewReader(report))
	scanner.Buffer(make([]byte, 0, 64 << 10), 16 << 20)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var diagnostic staticcheckDiagnostic
		if err := json.Unmarshal(line, &diagnostic); err != nil {
			return nil, fmt.Errorf("decode staticcheck report: %w", err)
		}
		if diagnostic.Code == "compile" || diagnostic.Code == "config" {
			return nil, fmt.Errorf(
				"staticcheck could not analyze: %s",
				diagnostic.Message,
			)
		}
		if !slices.Contains(selected, diagnostic.Code) {
			continue
		}
		relative, err := relativePath(root, diagnostic.Location.File)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				Path: relative,
				Line: diagnostic.Location.Line,
				Checks: []string{diagnostic.Code},
				Source: diagnostic.Message,
			},
		)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read staticcheck report: %w", err)
	}
	sortFindings(findings)
	return findings, nil
}

type glippyReport struct {
	Command string `json:"command"`
	Summary struct {
		Complete bool `json:"complete"`
	} `json:"summary"`
	Errors []json.RawMessage `json:"errors"`
	PackageDiagnostics []json.RawMessage `json:"package_diagnostics"`
	SourceProblems []json.RawMessage `json:"source_problems"`
	Diagnostics []struct {
		RuleID string `json:"rule_id"`
		Message string `json:"message"`
		Path string `json:"path"`
		SourceDigest string `json:"source_digest"`
		Range struct {
			Start int `json:"start"`
		} `json:"range"`
	} `json:"diagnostics"`
}

// GlippyFindings reads a Glippy JSON lint report, keeping the rules that
// covers maps to checks. Lines come from the byte offsets in the
// digest-verified sources.
func GlippyFindings(report []byte, root string, covers map[string][]string) ([]Finding, error) {
	var decoded glippyReport
	if err := json.Unmarshal(report, &decoded); err != nil {
		return nil, fmt.Errorf("decode glippy report: %w", err)
	}
	if decoded.Command != "lint" || !decoded.Summary.Complete {
		return nil, errors.New("glippy report is not a complete lint report")
	}
	if len(decoded.Errors) != 0 ||
		len(decoded.PackageDiagnostics) != 0 ||
		len(decoded.SourceProblems) != 0 {
		return nil, errors.New(
			"glippy report has errors, package diagnostics, or source problems",
		)
	}
	sources := make(map[string][]byte)
	var findings []Finding
	for _, diagnostic := range decoded.Diagnostics {
		checks, mapped := covers[diagnostic.RuleID]
		if !mapped {
			continue
		}
		source, cached := sources[diagnostic.Path]
		if !cached {
			read, err := os.ReadFile(diagnostic.Path)
			if err != nil {
				return nil, fmt.Errorf("read analyzed source: %w", err)
			}
			source = read
			sources[diagnostic.Path] = read
		}
		digest := sha256.Sum256(source)
		if hex.EncodeToString(digest[:]) != diagnostic.SourceDigest {
			return nil, fmt.Errorf("%s changed after analysis", diagnostic.Path)
		}
		if diagnostic.Range.Start < 0 || diagnostic.Range.Start > len(source) {
			return nil, fmt.Errorf(
				"%s: offset %d is outside the source",
				diagnostic.Path,
				diagnostic.Range.Start,
			)
		}
		relative, err := relativePath(root, diagnostic.Path)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				Path: relative,
				Line: 1 +
					bytes.Count(source[:diagnostic.Range.Start], []byte("\n")),
				Checks: slices.Clone(checks),
				Source: diagnostic.RuleID,
			},
		)
	}
	sortFindings(findings)
	return findings, nil
}

// Difference returns the Staticcheck findings no Glippy finding on the same
// line covers, and the Glippy findings that match no Staticcheck finding on
// their line. Matching is by line, not count: one Glippy finding matches
// every Staticcheck finding of its checks on its line.
func Difference(staticcheck, glippy []Finding) ([]Finding, []Finding) {
	covered := func(want Finding, have Finding) bool {
		return want.Path == have.Path &&
			want.Line == have.Line &&
			slices.Contains(have.Checks, want.Checks[0])
	}
	var onlyStaticcheck, onlyGlippy []Finding
	for _, want := range staticcheck {
		if !slices.ContainsFunc(
			glippy,
			func(have Finding) bool {
				return covered(want, have)
			},
		) {
			onlyStaticcheck = append(onlyStaticcheck, want)
		}
	}
	for _, have := range glippy {
		if !slices.ContainsFunc(
			staticcheck,
			func(want Finding) bool {
				return covered(want, have)
			},
		) {
			onlyGlippy = append(onlyGlippy, have)
		}
	}
	return onlyStaticcheck, onlyGlippy
}

func relativePath(root, path string) (string, error) {
	relative, err := filepath.Rel(root, path)
	if err != nil ||
		relative == ".." ||
		strings.HasPrefix(relative, ".." + string(filepath.Separator)) {
		return "", fmt.Errorf("%s is outside the module root %s", path, root)
	}
	return filepath.ToSlash(relative), nil
}

func sortFindings(findings []Finding) {
	slices.SortFunc(
		findings,
		func(left, right Finding) int {
			return strings.Compare(left.String(), right.String())
		},
	)
}

// withoutPartialMatches drops the Glippy findings on a line where
// Staticcheck reports a partial check of the same rule, because those
// findings belong to that check, which is not compared.
func withoutPartialMatches(onlyGlippy, reported []Finding, partial map[string][]string) []Finding {
	return slices.DeleteFunc(
		onlyGlippy,
		func(have Finding) bool {
			return slices.ContainsFunc(
				reported,
				func(want Finding) bool {
					return want.Path == have.Path &&
						want.Line == have.Line &&
						slices.Contains(
							partial[have.Source],
							want.Checks[0],
						)
				},
			)
		},
	)
}
