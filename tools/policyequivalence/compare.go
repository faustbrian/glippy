package main

import (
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

// Finding is one diagnostic reduced to the fields both tools report exactly.
// Line and column are 1-based; the column counts bytes, as go/token does.
type Finding struct {
	Rule string
	Package string
	Path string
	Line int
	Column int
	Message string
}

func (f Finding) String() string {
	return fmt.Sprintf(
		"%s\t%s\t%s:%d:%d\t%s",
		f.Rule,
		f.Package,
		f.Path,
		f.Line,
		f.Column,
		f.Message,
	)
}

type goAnalysisReport struct {
	Diagnostics *[]struct {
		Rule string `json:"rule"`
		Package string `json:"package"`
		Filename string `json:"filename"`
		Line int `json:"line"`
		Column int `json:"column"`
		Message string `json:"message"`
	} `json:"diagnostics"`
}

type glippyReport struct {
	Command string `json:"command"`
	Outcome struct {
		Category string `json:"category"`
	} `json:"outcome"`
	Summary struct {
		Complete bool `json:"complete"`
	} `json:"summary"`
	Errors []json.RawMessage `json:"errors"`
	PackageDiagnostics []json.RawMessage `json:"package_diagnostics"`
	SourceProblems []json.RawMessage `json:"source_problems"`
	Diagnostics []struct {
		RuleID string `json:"rule_id"`
		Severity string `json:"severity"`
		Message string `json:"message"`
		Path string `json:"path"`
		SourceDigest string `json:"source_digest"`
		Range struct {
			Start int `json:"start"`
		} `json:"range"`
	} `json:"diagnostics"`
}

// GoAnalysisFindings reads a go-analysis JSON report, whose filenames are
// already relative to the analyzed module root.
func GoAnalysisFindings(report []byte) ([]Finding, error) {
	var decoded goAnalysisReport
	if err := json.Unmarshal(report, &decoded); err != nil {
		return nil, fmt.Errorf("decode go-analysis report: %w", err)
	}
	if decoded.Diagnostics == nil {
		return nil, errors.New("go-analysis report has no diagnostics list")
	}
	findings := make([]Finding, 0, len(*decoded.Diagnostics))
	for _, diagnostic := range *decoded.Diagnostics {
		findings = append(
			findings,
			Finding{
				Rule: diagnostic.Rule,
				Package: diagnostic.Package,
				Path: filepath.ToSlash(diagnostic.Filename),
				Line: diagnostic.Line,
				Column: diagnostic.Column,
				Message: diagnostic.Message,
			},
		)
	}
	sortFindings(findings)
	return findings, nil
}

// GlippyFindings reads a complete Glippy lint JSON report whose only selected
// rules are policy rules, and keeps the named rules. It requires the severity
// go-analysis status implies (error exactly for blocking rules) and an outcome
// that agrees with it. It derives each line and column from the byte offset in
// the exact analyzed source, verified by digest for every record, and the
// package from the module path and directory, which is exact because policy
// rules never report in test packages.
func GlippyFindings(
	report []byte,
	root, modulePath string,
	ruleIDs []string,
	blocking map[string]bool,
) ([]Finding, error) {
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
	findings := make([]Finding, 0, len(decoded.Diagnostics))
	wantCategory := "success"
	for _, diagnostic := range decoded.Diagnostics {
		if diagnostic.Severity == "error" {
			wantCategory = "findings"
		}
		if !slices.Contains(ruleIDs, diagnostic.RuleID) {
			continue
		}
		wantSeverity := "warn"
		if blocking[diagnostic.RuleID] {
			wantSeverity = "error"
		}
		if diagnostic.Severity != wantSeverity {
			return nil, fmt.Errorf(
				"%s reported at %s; go-analysis status implies %s",
				diagnostic.RuleID,
				diagnostic.Severity,
				wantSeverity,
			)
		}
		source, cached := sources[diagnostic.Path]
		if !cached {
			read, err := os.ReadFile(diagnostic.Path)
			if err != nil {
				return nil, fmt.Errorf("read analyzed source: %w", err)
			}
			sources[diagnostic.Path] = read
			source = read
		}
		digest := sha256.Sum256(source)
		if hex.EncodeToString(digest[:]) != diagnostic.SourceDigest {
			return nil, fmt.Errorf("%s changed after analysis", diagnostic.Path)
		}
		relative, err := filepath.Rel(root, diagnostic.Path)
		if err != nil || relative == ".." || strings.HasPrefix(relative, "../") {
			return nil, fmt.Errorf(
				"%s is outside the module root %s",
				diagnostic.Path,
				root,
			)
		}
		line, column, err := lineColumn(source, diagnostic.Range.Start)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", diagnostic.Path, err)
		}
		packagePath := modulePath
		if directory := filepath.ToSlash(filepath.Dir(relative)); directory != "." {
			packagePath += "/" + directory
		}
		findings = append(
			findings,
			Finding{
				Rule: diagnostic.RuleID,
				Package: packagePath,
				Path: filepath.ToSlash(relative),
				Line: line,
				Column: column,
				Message: diagnostic.Message,
			},
		)
	}
	if decoded.Outcome.Category != wantCategory {
		return nil, fmt.Errorf(
			"glippy outcome %q does not match its diagnostics (want %q)",
			decoded.Outcome.Category,
			wantCategory,
		)
	}
	sortFindings(findings)
	return findings, nil
}

func lineColumn(source []byte, offset int) (int, int, error) {
	if offset < 0 || offset > len(source) {
		return 0, 0, fmt.Errorf("offset %d is outside the source", offset)
	}
	line := 1 + bytes.Count(source[:offset], []byte("\n"))
	lineStart := bytes.LastIndexByte(source[:offset], '\n') + 1
	return line, offset - lineStart + 1, nil
}

func sortFindings(findings []Finding) {
	slices.SortFunc(
		findings,
		func(left, right Finding) int {
			return strings.Compare(left.String(), right.String())
		},
	)
}

// Difference lists findings present in only one report, in sorted order.
func Difference(goAnalysis, glippy []Finding) (onlyGoAnalysis, onlyGlippy []Finding) {
	counts := make(map[Finding]int)
	for _, finding := range goAnalysis {
		counts[finding]++
	}
	for _, finding := range glippy {
		counts[finding]--
	}
	for _, finding := range goAnalysis {
		if counts[finding] > 0 {
			onlyGoAnalysis = append(onlyGoAnalysis, finding)
			counts[finding]--
		}
	}
	for _, finding := range glippy {
		if counts[finding] < 0 {
			onlyGlippy = append(onlyGlippy, finding)
			counts[finding]++
		}
	}
	return onlyGoAnalysis, onlyGlippy
}
