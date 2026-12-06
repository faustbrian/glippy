// Package deniedmodule reports imports of packages that belong to a denied
// module.
package deniedmodule

import (
	"errors"
	"fmt"
	"go/ast"
	"strings"

	"golang.org/x/mod/modfile"
	modulepath "golang.org/x/mod/module"
	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
	"github.com/faustbrian/glippy/internal/policy/importgraph"
	"github.com/faustbrian/glippy/internal/policy/modulefile"
	shared "github.com/faustbrian/glippy/internal/policy/upstream/analysis"
)

const (
	ruleID = "architecture/module-dependency-deny"
	requireDenyRuleID = "architecture/module-require-deny"
)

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

// RequireDenyRule is the stable metadata for go.mod requirements of denied
// modules.
var RequireDenyRule = shared.Rule{
	ID: requireDenyRuleID,
	Category: shared.CategoryArchitecture,
	Severity: shared.SeverityError,
	DefaultStatus: shared.StatusAdvisory,
	Rationale: "A go.mod requirement of a denied module keeps the module one import away from returning to the build.",
	Remediation: "Remove the requirement and run go mod tidy, or replace the code that needs the module.",
	IntroducedVersion: "1.5.0",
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

// compile validates the denied-modules policy.
func compile(entries []policy.DeniedModulePolicy) ([]deniedModule, error) {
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
	return denied, nil
}

// NewRequireCheck validates the denied-modules policy as New does and
// constructs a check that reports each direct go.mod requirement of a module
// that belongs to a denied module. An indirect requirement is left to the
// transitive import check, because only removing the dependency that needs it
// removes it.
func NewRequireCheck(entries []policy.DeniedModulePolicy) (modulefile.Check, error) {
	denied, err := compile(entries)
	if err != nil {
		return nil, err
	}
	return func(file *modfile.File) ([]modulefile.Finding, error) {
		var findings []modulefile.Finding
		for _, requirement := range file.Require {
			if requirement.Indirect {
				continue
			}
			required := requirement.Mod.Path
			// Denied modules never overlap, so the requirement belongs to at
			// most one.
			for _, module := range denied {
				if !module.contains(required) {
					continue
				}
				message := fmt.Sprintf(
					"%s: go.mod requires denied module %s: %s",
					requireDenyRuleID,
					required,
					module.reason,
				)
				if required != module.path {
					message = fmt.Sprintf(
						"%s: go.mod requires %s, which belongs to denied module %s: %s",
						requireDenyRuleID,
						required,
						module.path,
						module.reason,
					)
				}
				findings = append(
					findings,
					modulefile.Finding{
						Start: requirement.Syntax.Start.Byte,
						End: requirement.Syntax.End.Byte,
						Key: required,
						Message: message,
					},
				)
			}
		}
		return findings, nil
	}, nil
}

// New validates the denied-modules policy and constructs an analyzer.
func New(entries []policy.DeniedModulePolicy) (*analysis.Analyzer, error) {
	denied, err := compile(entries)
	if err != nil {
		return nil, err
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
