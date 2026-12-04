// Package deniedmodule reports imports of packages that belong to a denied
// module.
package deniedmodule

import (
	"errors"
	"fmt"
	"go/ast"
	"path"
	"strings"
	"unicode"

	"golang.org/x/tools/go/analysis"

	"github.com/faustbrian/glippy/internal/policy"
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
	Rationale: "Denied modules entering the dependency graph bring in code the project decided not to depend on.",
	Remediation: "Use the alternative the reason names, or depend on a package that does not pull in the denied module.",
	IntroducedVersion: "1.2.0",
}

type deniedModule struct {
	path string
	reason string
}

func (m deniedModule) contains(packagePath string) bool {
	return packagePath == m.path || strings.HasPrefix(packagePath, m.path + "/")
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
	return &analysis.Analyzer{
		Name: "deniedmodule",
		Doc: Rule.Rationale,
		Run: func(pass *analysis.Pass) (any, error) {
			if len(denied) != 0 {
				for _, file := range pass.Files {
					for _, spec := range file.Imports {
						reportImport(pass, denied, spec)
					}
				}
			}
			return nil, nil
		},
	}, nil
}

func compileEntry(entry policy.DeniedModulePolicy, earlier []deniedModule) (deniedModule, error) {
	module := entry.Module
	if module == "" ||
		path.Clean(module) != module ||
		strings.HasPrefix(module, "/") ||
		strings.Contains(module, "...") ||
		strings.ContainsFunc(
			module,
			func(character rune) bool {
				return unicode.IsSpace(character) ||
					strings.ContainsRune(`\*{}`, character)
			},
		) {
		return deniedModule{}, fmt.Errorf("module %q must be a clean module path", module)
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
	return deniedModule{path: module, reason: reason}, nil
}

func reportImport(pass *analysis.Pass, denied []deniedModule, spec *ast.ImportSpec) {
	// cgo's import "C" names no package.
	name := pass.TypesInfo.PkgNameOf(spec)
	if name == nil {
		return
	}
	importPath := name.Imported().Path()
	for _, module := range denied {
		if module.contains(importPath) {
			pass.Report(
				analysis.Diagnostic{
					Pos: spec.Path.Pos(),
					End: spec.Path.End(),
					Message: fmt.Sprintf(
						"%s: %s belongs to denied module %s: %s",
						ruleID,
						importPath,
						module.path,
						module.reason,
					),
				},
			)
			return
		}
	}
}
