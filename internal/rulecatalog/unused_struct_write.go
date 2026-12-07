package rulecatalog

import (
	"strings"
	"go/ast"
	"go/types"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/unusedwrite"

	"github.com/faustbrian/glippy/internal/rules"
)

func unusedStructWriteRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		withoutCopyWritesOwnedElsewhere(unusedwrite.Analyzer),
		rules.Metadata{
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
			KnownLimitations: []string{
				"A write through a value receiver or a range value variable is not reported here, because ineffective-value-receiver-assignment and suspicious-range own those cases; their narrower scopes decide what is reported.",
				"The analysis follows simple control flow only, as upstream: a variable assigned on more than one path is not tracked.",
				"A package that imports unsafe is skipped, as upstream, because pointer conversions can read a copy the analysis does not see.",
				"For an array, a read of any element counts as reading the written one, as upstream.",
				"Test files are not checked: tests often change a returned copy on purpose to prove that the original is unaffected.",
			},
			Examples: []rules.Example{
				{
					Title: "Update the element, not a copy",
					Incorrect: "item := items[0]\nitem.Count = 0",
					Correct: "items[0].Count = 0",
				},
			},
		},
		nil,
	)
}

// withoutCopyWritesOwnedElsewhere runs analyzer unchanged but drops reports
// of writes whose base variable is a value receiver or a range value
// variable, which other rules own.
func withoutCopyWritesOwnedElsewhere(analyzer *goanalysis.Analyzer) *goanalysis.Analyzer {
	wrapped := *analyzer
	wrapped.Run = func(pass *goanalysis.Pass) (any, error) {
		owned := ownedCopyBases(pass)
		filtered := *pass
		filtered.Report = func(diagnostic goanalysis.Diagnostic) {
			if strings.HasSuffix(
				pass.Fset.PositionFor(diagnostic.Pos, false).Filename,
				"_test.go",
			) {
				return
			}
			for _, assignment := range owned {
				if assignment.Pos() <= diagnostic.Pos &&
					diagnostic.Pos < assignment.End() {
					return
				}
			}
			pass.Report(diagnostic)
		}
		return analyzer.Run(&filtered)
	}
	return &wrapped
}

// ownedCopyBases returns the assignments whose target is a field or element
// of a value receiver or a range value variable. The upstream report lies
// inside the assignment.
func ownedCopyBases(pass *goanalysis.Pass) []*ast.AssignStmt {
	owned := make([]*ast.AssignStmt, 0)
	for _, file := range pass.Files {
		ast.Inspect(
			file,
			func(node ast.Node) bool {
				function, ok := node.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					return true
				}
				bases := make(map[types.Object]bool)
				if function.Recv != nil {
					for _, field := range function.Recv.List {
						if _, pointer := ast.Unparen(
							field.Type,
						).(*ast.StarExpr);
							pointer {
							continue
						}
						for _, name := range field.Names {
							bases[pass.TypesInfo.Defs[name]] = true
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
								bases[pass.TypesInfo.ObjectOf(
									name,
								)] = true
							}
						case *ast.AssignStmt:
							for _, target := range inner.Lhs {
								if base := writtenBase(target);
									base != nil &&
										bases[pass.
											TypesInfo.
											ObjectOf(
												base,
											)] {
									owned = append(owned, inner)
								}
							}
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
