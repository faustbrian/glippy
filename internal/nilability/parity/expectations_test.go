package parity

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/scanner"
)

// Expectation is one diagnostic that a fixture's want comment asks for.
type Expectation struct {
	// File is the fixture's path below the fixture root, with forward slashes.
	File string
	// Line is the line the diagnostic must be reported on.
	Line int
	// Index is the expectation's 1-based place among the patterns of its want
	// comment, which tells apart several expectations on one line.
	Index int
	// Pattern is the regular expression NilAway's message has to match.
	Pattern string
}

// Key identifies the expectation in the class override and divergence files.
func (e Expectation) Key() string {
	return fmt.Sprintf("%s:%d#%d", e.File, e.Line, e.Index)
}

// ReadExpectations parses every want comment in the Go files below root, the
// way golang.org/x/tools/go/analysis/analysistest reads them: a // comment
// whose text starts with want, or holds "// want" after other text, is
// followed by quoted regular expressions, one per expected diagnostic.
func ReadExpectations(root string) ([]Expectation, error) {
	var expectations []Expectation
	err := filepath.WalkDir(
		root,
		func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() || filepath.Ext(path) != ".go" {
				return nil
			}
			relative, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			found, err := readFileExpectations(path, filepath.ToSlash(relative))
			if err != nil {
				return err
			}
			expectations = append(expectations, found...)
			return nil
		},
	)
	if err != nil {
		return nil, err
	}
	return expectations, nil
}

func readFileExpectations(path, relative string) ([]Expectation, error) {
	files := token.NewFileSet()
	file, err := parser.ParseFile(
		files,
		path,
		nil,
		parser.ParseComments | parser.SkipObjectResolution,
	)
	if err != nil {
		return nil, fmt.Errorf("parse fixture: %w", err)
	}
	var expectations []Expectation
	for _, group := range file.Comments {
		for _, comment := range group.List {
			patterns, ok, err := wantPatterns(comment)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", files.Position(comment.Pos()), err)
			}
			if !ok {
				continue
			}
			line := files.Position(comment.Pos()).Line
			for index, pattern := range patterns {
				expectations = append(
					expectations,
					Expectation{
						File: relative,
						Line: line,
						Index: index + 1,
						Pattern: pattern,
					},
				)
			}
		}
	}
	return expectations, nil
}

// wantPatterns returns the patterns of a want comment, and false for any
// other comment.
func wantPatterns(comment *ast.Comment) ([]string, bool, error) {
	text, isLine := strings.CutPrefix(comment.Text, "//")
	if !isLine {
		text = strings.TrimSuffix(strings.TrimPrefix(text, "/*"), "*/")
	}
	if index := strings.Index(text, "// want"); index >= 0 {
		text = text[index + len("// "):]
	}
	rest, ok := strings.CutPrefix(strings.TrimSpace(text), "want")
	if !ok {
		return nil, false, nil
	}
	patterns, err := parsePatterns(rest)
	if err != nil {
		return nil, false, fmt.Errorf("in want comment: %w", err)
	}
	return patterns, true, nil
}

// parsePatterns reads the quoted regular expressions after want. NilAway's
// fixtures use neither line offsets nor fact expectations, so both are
// rejected rather than silently skipped.
func parsePatterns(text string) ([]string, error) {
	var scanError string
	var tokens scanner.Scanner
	tokens.Init(strings.NewReader(text))
	tokens.Error = func(_ *scanner.Scanner, message string) {
		scanError = message
	}
	tokens.Mode = scanner.ScanIdents |
		scanner.ScanStrings |
		scanner.ScanRawStrings |
		scanner.ScanInts
	var patterns []string
	for {
		token := tokens.Scan()
		switch token {
		case scanner.String, scanner.RawString:
			pattern, err := strconv.Unquote(tokens.TokenText())
			if err != nil {
				return nil, err
			}
			if _, err := regexp.Compile(pattern); err != nil {
				return nil, err
			}
			patterns = append(patterns, pattern)
		case scanner.EOF:
			if scanError != "" {
				return nil, fmt.Errorf("%s", scanError)
			}
			return patterns, nil
		default:
			return nil, fmt.Errorf(
				"unexpected %s, want a quoted regular expression",
				scanner.TokenString(token),
			)
		}
	}
}

// Category returns the scoreboard category of a fixture path: the package
// directory below go.uber.org for NilAway's main suite, and the top directory
// for its other suites.
func Category(file string) string {
	parts := strings.Split(file, "/")
	if parts[0] == "go.uber.org" && len(parts) > 2 {
		return parts[1]
	}
	return parts[0]
}

func sortExpectations(expectations []Expectation) {
	slices.SortFunc(
		expectations,
		func(left, right Expectation) int {
			if order := strings.Compare(left.File, right.File); order != 0 {
				return order
			}
			if left.Line != right.Line {
				return left.Line - right.Line
			}
			return left.Index - right.Index
		},
	)
}
