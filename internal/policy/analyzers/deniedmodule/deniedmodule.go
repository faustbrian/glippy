// Package deniedmodule reports imports of packages that belong to a denied
// module.
package deniedmodule

import (
	"errors"
	"fmt"
	"go/ast"
	"strings"

	modulepath "golang.org/x/mod/module"
	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/importgraph"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

const ruleID = "architecture/module-dependency-deny"

// maxEntries bounds the configured denied modules.
const maxEntries = 1024

// Rule is the stable metadata for denied module dependencies.
var Rule = shared.Rule{
	ID: ruleID,
	Category: shared.CategoryArchitecture,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "Importing a package from a denied module brings back code the project decided not to depend on.",
	Remediation: "Replace the import with the alternative the reason names.",
	IntroducedVersion: "1.2.0",
}

type deniedModule struct {
	path string
	reason string
	transitive bool
}

// contains reports whether packagePath belongs to the module. A path that
// continues the module path with a major-version element, such as
// example.com/m/v2 under example.com/m, belongs to another module.
func (m deniedModule) contains(packagePath string) bool {
	if packagePath == m.path {
		return true
	}
	rest, found := strings.CutPrefix(packagePath, m.path + "/")
	if !found {
		return false
	}
	first, _, _ := strings.Cut(rest, "/")
	return !majorVersion(first)
}

// majorVersion reports whether a path element is a Go module major-version
// suffix, v2 or later.
func majorVersion(element string) bool {
	digits, ok := strings.CutPrefix(element, "v")
	if !ok || digits == "" || digits[0] == '0' || digits == "1" {
		return false
	}
	return !strings.ContainsFunc(
		digits,
		func(digit rune) bool {
			return digit < '0' || digit > '9'
		},
	)
}

// New validates the denied-modules policy and constructs an analyzer.
func New(entries []policy.DeniedModulePolicy) (*analysis.Analyzer, error) {
	if len(entries) > maxEntries {
		return nil, fmt.Errorf("denied-modules accepts at most %d entries", maxEntries)
	}
	denied := make([]deniedModule, 0, len(entries))
	for index, entry := range entries {
		module, err := compileEntry(entry, denied)
		if err != nil {
			return nil, fmt.Errorf("denied-modules entry %d: %w", index, err)
		}
		denied = append(denied, module)
	}
	graph := importgraph.New()
	return &analysis.Analyzer{
		Name: "deniedmodule",
		Doc: Rule.Rationale,
		Requires: []*analysis.Analyzer{graph},
		Run: func(pass *analysis.Pass) (any, error) {
			imports := pass.ResultOf[graph].(*importgraph.Graph)
			for _, file := range pass.Files {
				// An augmented test variant stands in for a package whose
				// ordinary variant was not loaded; policy rules never report
				// in its test files, and the import graph leaves out
				// test-only dependencies.
				if strings.HasSuffix(
					pass.Fset.File(file.Pos()).Name(),
					"_test.go",
				) {
					continue
				}
				for _, spec := range file.Imports {
					if err := reportImport(pass, denied, imports, spec);
						err != nil {
						return nil, err
					}
				}
			}
			return nil, nil
		},
	}, nil
}

func compileEntry(entry policy.DeniedModulePolicy, earlier []deniedModule) (deniedModule, error) {
	module := entry.Module
	if err := modulepath.CheckImportPath(module); err != nil {
		return deniedModule{}, fmt.Errorf(
			"module %q must be a module path: %w",
			module,
			err,
		)
	}
	reason := strings.TrimSpace(entry.Reason)
	if reason == "" {
		return deniedModule{}, errors.New("reason is required")
	}
	for _, other := range earlier {
		if other.contains(module) || (deniedModule{path: module}).contains(other.path) {
			return deniedModule{}, fmt.Errorf(
				"module %q overlaps denied module %q",
				module,
				other.path,
			)
		}
	}
	return deniedModule{path: module, reason: reason, transitive: entry.Transitive}, nil
}

// reportImport reports an import of a package in a denied module, and, for
// each other transitive denied module the imported package's dependencies
// reach, the shortest import chain from it into that module.
func reportImport(
	pass *analysis.Pass,
	denied []deniedModule,
	graph *importgraph.Graph,
	spec *ast.ImportSpec,
) error {
	// cgo's import "C" names no package.
	name := pass.TypesInfo.PkgNameOf(spec)
	if name == nil {
		return nil
	}
	importPath := name.Imported().Path()
	report := func(format string, arguments ...any) {
		pass.Report(
			analysis.Diagnostic{
				Pos: spec.Path.Pos(),
				End: spec.Path.End(),
				Message: ruleID + ": " + fmt.Sprintf(format, arguments...),
			},
		)
	}
	// Denied modules never overlap, so the import belongs to at most one.
	for _, module := range denied {
		if module.contains(importPath) {
			report(
				"%s belongs to denied module %s: %s",
				importPath,
				module.path,
				module.reason,
			)
			continue
		}
		if !module.transitive {
			continue
		}
		chain, err := graph.Chain(importPath, module.path, module.contains)
		if err != nil {
			return fmt.Errorf("trace imports of %s: %w", importPath, err)
		}
		if chain == nil {
			continue
		}
		report(
			"%s brings in denied module %s through %s: %s",
			importPath,
			module.path,
			strings.Join(chain, " -> "),
			module.reason,
		)
	}
	return nil
}
