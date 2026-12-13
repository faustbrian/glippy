package rulecatalog

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/unusedwrite"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

func unusedStructWriteRule() (rules.Rule, error) {
	includeTests := rules.BooleanOption(false)
	analyzer := withoutCopyWritesOwnedElsewhere(unusedwrite.Analyzer, false)
	return analysis.AdaptAnalyzer(
		analyzer,
		analysis.AnalyzerAdapterOptions{
			Metadata: rules.Metadata{
				ID: "unused-struct-write",
				Summary: "detects writes to a field or element of a local struct or array copy that nothing reads",
				Documentation: "Assigning a field of a struct value, or an element of an array value, changes only that copy. When nothing reads the copy afterwards, the write has no effect, which usually means the code meant to update a pointer, a slice element or a map entry instead. Glippy adapts the upstream golang.org/x/tools unusedwrite analyzer, which golangci-lint's govet runs with enable-all, and leaves writes through a value receiver or a range value variable to ineffective-value-receiver-assignment and suspicious-range.",
				DefaultSeverity: rules.SeverityWarn,
				Presets: []rules.Preset{rules.PresetSuspicious},
				MinimumGoVersion: "1.25",
				Requirement: rules.RequireTypes,
				NodeInterests: []rules.NodeKind{rules.NodeFile},
				Categories: []rules.Category{
					rules.CategoryCorrectness,
					rules.CategorySuspicious,
				},
				Options: []rules.OptionMetadata{
					{
						Name: unusedStructWriteIncludeTestsOption,
						Summary: "also check _test.go files, where a write to a returned copy is often deliberate",
						Kind: rules.OptionBoolean,
						Default: &includeTests,
					},
				},
				KnownLimitations: []string{
					"A write through a value receiver or a range value variable is not reported here, because ineffective-value-receiver-assignment and suspicious-range own those cases; their narrower scopes decide what is reported.",
					"The analysis follows simple control flow only, as upstream: a variable assigned on more than one path is not tracked.",
					"A package that imports unsafe is skipped, as upstream, because pointer conversions can read a copy the analysis does not see.",
					"For an array, a read of any element counts as reading the written one, as upstream.",
					"Test files are not checked unless include-tests is set: tests often change a returned copy on purpose to prove that the original is unaffected.",
					"A write to a range value variable inside the loop body is left to suspicious-range, in both the := and the = form.",
					"As upstream, any other read or write of the same field anywhere in the function counts as a use, so two dead writes to one field hide each other.",
					"A dependency that a test recompiles and that is built with cgo is analyzed against the non-test package, so whether one of its functions never returns can differ from go vet's when an internal test file adds a method that shadows a promoted one.",
				},
				Examples: []rules.Example{
					{
						Title: "Update the element, not a copy",
						Incorrect: "item := items[0]\nitem.Count = 0",
						Correct: "items[0].Count = 0",
					},
				},
			},
			ReadOnlyAudited: true,
			RunBinding: &analysis.AnalyzerRunBinding{
				Options: []string{unusedStructWriteIncludeTestsOption},
				Build: unusedStructWriteRun,
			},
		},
	)
}

const unusedStructWriteIncludeTestsOption = "include-tests"

// unusedStructWriteRun builds the rule's Run from the include-tests option.
func unusedStructWriteRun(options rules.OptionSet) (func(*goanalysis.Pass) (any, error), error) {
	include, found := options.Boolean(unusedStructWriteIncludeTestsOption)
	if !found {
		return nil, fmt.Errorf(
			"unused-struct-write requires the %s option",
			unusedStructWriteIncludeTestsOption,
		)
	}
	return withoutCopyWritesOwnedElsewhere(unusedwrite.Analyzer, include).Run, nil
}

// withoutCopyWritesOwnedElsewhere runs analyzer unchanged but drops reports
// of writes whose base variable is a value receiver or a range value
// variable, which other rules own, and, unless includeTests, reports in test
// files.
func withoutCopyWritesOwnedElsewhere(
	analyzer *goanalysis.Analyzer,
	includeTests bool,
) *goanalysis.Analyzer {
	wrapped := *analyzer
	wrapped.Run = func(pass *goanalysis.Pass) (any, error) {
		owned := ownedCopyWrites(pass)
		filtered := *pass
		filtered.Report = func(diagnostic goanalysis.Diagnostic) {
			if !includeTests &&
				strings.HasSuffix(
					pass.Fset.PositionFor(diagnostic.Pos, false).Filename,
					"_test.go",
				) {
				return
			}
			for _, target := range owned {
				if target.Pos() <= diagnostic.Pos && diagnostic.Pos < target.End() {
					return
				}
			}
			pass.Report(diagnostic)
		}
		return analyzer.Run(&filtered)
	}
	return &wrapped
}

// ownedCopyWrites returns the written expressions, in assignments and
// increments, whose base is a value receiver, or a range value variable
// written inside the body of a loop that assigns it.
// The upstream report lies inside the written expression.
func ownedCopyWrites(pass *goanalysis.Pass) []ast.Expr {
	owned := make([]ast.Expr, 0)
	for _, file := range pass.Files {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				function, ok := node.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					return true
				}
				bases := valueReceivers(pass, function)
				// rangeBodies maps a range value variable to the bodies of
				// the loops that assign it; suspicious-range owns writes to
				// it inside those bodies, in both the := and = forms.
				rangeBodies := make(map[types.Object][]*ast.BlockStmt)
				ownedTarget := func(target ast.Expr) {
					base := writtenBase(target)
					if base == nil {
						return
					}
					object := pass.TypesInfo.ObjectOf(base)
					if bases[object] {
						owned = append(owned, target)
						return
					}
					for _, body := range rangeBodies[object] {
						if body.Pos() <= target.Pos() &&
							target.End() <= body.End() {
							owned = append(owned, target)
							return
						}
					}
				}
				ast.Inspect(
					function.Body,
					func(inner ast.Node) bool {
						switch inner := inner.(type) {
						case *ast.RangeStmt:
							if name, ok := inner.Value.(*ast.Ident);
								ok {
								object := pass.TypesInfo.ObjectOf(
									name,
								)
								rangeBodies[object] = append(
									rangeBodies[object],
									inner.Body,
								)
							}
						case *ast.AssignStmt:
							for _, target := range inner.Lhs {
								ownedTarget(target)
							}
						case *ast.IncDecStmt:
							ownedTarget(inner.X)
						}
						return true
					},
				)
				return false
			},
		)
	}
	return owned
}

// valueReceivers returns the named non-pointer receivers of a method.
func valueReceivers(pass *goanalysis.Pass, function *ast.FuncDecl) map[types.Object]bool {
	bases := make(map[types.Object]bool)
	if function.Recv == nil {
		return bases
	}
	for _, field := range function.Recv.List {
		if _, pointer := ast.Unparen(field.Type).(*ast.StarExpr); pointer {
			continue
		}
		for _, name := range field.Names {
			bases[pass.TypesInfo.Defs[name]] = true
		}
	}
	return bases
}

// writtenBase returns the variable at the root of a field or index write,
// such as item in item.Count or item.values[0], or nil.
func writtenBase(target ast.Expr) *ast.Ident {
	for {
		switch current := ast.Unparen(target).(type) {
		case *ast.SelectorExpr:
			target = current.X
		case *ast.IndexExpr:
			target = current.X
		case *ast.Ident:
			return current
		default:
			return nil
		}
	}
}
