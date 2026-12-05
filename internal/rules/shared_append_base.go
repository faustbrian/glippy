package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
)

type sharedAppendBaseRule struct{}

// NewSharedAppendBaseRule constructs the rule for two appends to one base
// slice whose results are both kept.
func NewSharedAppendBaseRule() Rule {
	return sharedAppendBaseRule{}
}

func (sharedAppendBaseRule) Metadata() Metadata {
	return Metadata{
		ID: "shared-append-base",
		Summary: "detects two appends to the same base slice whose results are kept in different variables",
		Documentation: "append writes into the base slice's backing array when it has spare capacity and only allocates when it does not. After first := append(base, x), second := append(base, y) can therefore write y into the element first already holds, so first silently changes when second is built, and only for inputs that leave base with spare capacity. The rule reports the second append when both results go to different variables, base is not reassigned in between, and the first result is still used after the second append. Copy base first, or clip it with slices.Clip or base[:len(base):len(base)], so each append allocates.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a base that is a local variable, parameter or package variable named directly is followed; a field, an index expression or a call result is not.",
			"The appends must sit in the same top-level function, assign their results directly to plain variables, and append at least one value; a single append repeated by a loop is not reported.",
			"Source order stands in for control flow, so two appends on exclusive branches whose first result is used after both are still reported.",
			"A base whose capacity is known to equal its length, for example one built by a full slice expression, is still reported when it is a plain variable, because the rule does not track capacity.",
			"No fix is offered, because whether the results should share elements is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Clip the base before appending twice",
				Incorrect: "left := append(prefix, \"left\")\nright := append(prefix, \"right\")\nuse(left, right)",
				Correct: "prefix = slices.Clip(prefix)\nleft := append(prefix, \"left\")\nright := append(prefix, \"right\")\nuse(left, right)",
			},
		},
	}
}

type appendAssignment struct {
	result types.Object
	base types.Object
	call *ast.CallExpr
	statement ast.Stmt
}

func (sharedAppendBaseRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("shared-append-base requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("shared-append-base requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		var appends []appendAssignment
		writes := make(map[types.Object][]token.Pos)
		uses := make(map[types.Object][]token.Pos)
		clips := make(map[types.Object][]token.Pos)
		ast.Inspect(
			function.Body,
			func(node ast.Node) bool {
				switch node := node.(type) {
				case *ast.AssignStmt:
					for targetIndex, target := range node.Lhs {
						if identifier, _ := ast.Unparen(
							target,
						).(*ast.Ident);
							identifier != nil {
							if object := info.ObjectOf(identifier);
								object != nil {
								writes[object] = append(
									writes[object],
									node.Pos(),
								)
								if len(node.Lhs) == len(node.Rhs) &&
									clipsCapacity(info, node.Rhs[targetIndex]) {
									clips[object] = append(clips[object], node.Pos())
								}
							}
						}
					}
					if len(node.Lhs) != len(node.Rhs) {
						return true
					}
					for index, value := range node.Rhs {
						call, _ := ast.Unparen(value).(*ast.CallExpr)
						if call == nil ||
							!isBuiltinNamed(info, call, "append") ||
							len(call.Args) < 2 ||
							call.Ellipsis.IsValid() &&
								len(call.Args) == 2 &&
								emptyAppendSpread(
									info,
									call.Args[1],
								) {
							continue
						}
						result, _ := ast.Unparen(
							node.Lhs[index],
						).(*ast.Ident)
						base, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
						if result == nil ||
							base == nil ||
							result.Name == "_" {
							continue
						}
						resultObject := info.ObjectOf(result)
						baseObject, _ := info.ObjectOf(base).(*types.Var)
						if resultObject == nil ||
							baseObject == nil ||
							resultObject == types.Object(baseObject) {
							continue
						}
						appends = append(
							appends,
							appendAssignment{
								result: resultObject,
								base: baseObject,
								call: call,
								statement: node,
							},
						)
					}
				case *ast.IncDecStmt:
					if identifier, _ := ast.Unparen(node.X).(*ast.Ident);
						identifier != nil {
						if object := info.ObjectOf(identifier);
							object != nil {
							writes[object] = append(
								writes[object],
								node.Pos(),
							)
						}
					}
				case *ast.Ident:
					if object := info.Uses[node]; object != nil {
						uses[object] = append(uses[object], node.Pos())
					}
				}
				return true
			},
		)
		reported := make(map[*ast.CallExpr]bool)
		for firstIndex, first := range appends {
			for _, second := range appends[firstIndex + 1:] {
				if second.base != first.base ||
					second.result == first.result ||
					reported[second.call] ||
					lastWriteIsClip(
						writes[first.base],
						clips[first.base],
						first.statement.Pos(),
					) ||
					anyPosition(
						writes[first.base],
						first.statement.End(),
						second.statement.Pos(),
					) ||
					anyPosition(
						writes[first.result],
						first.statement.End(),
						second.statement.End(),
					) ||
					!anyPosition(
						uses[first.result],
						second.statement.End(),
						function.Body.End(),
					) {
					continue
				}
				reported[second.call] = true
				range_, err := ctx.Range(second.call)
				if err != nil {
					return nil, err
				}
				findings = append(
					findings,
					Finding{
						MessageKey: "shared-append-base",
						Message: fmt.Sprintf(
							"append to %s can overwrite the element %s already holds, because both share %s's backing array when it has spare capacity",
							first.base.Name(),
							first.result.Name(),
							first.base.Name(),
						),
						Range: range_,
						Help: fmt.Sprintf(
							"clip %s with slices.Clip, or copy it, before appending to it twice",
							first.base.Name(),
						),
					},
				)
			}
		}
	}
	return findings, nil
}

// lastWriteIsClip reports whether the last write before position is one that
// clips capacity to length.
func lastWriteIsClip(writes, clips []token.Pos, position token.Pos) bool {
	last := token.NoPos
	for _, write := range writes {
		if write < position && write > last {
			last = write
		}
	}
	return last.IsValid() && slices.Contains(clips, last)
}

// clipsCapacity reports whether expression yields a slice whose capacity
// equals its length: slices.Clip, or a full slice expression.
func clipsCapacity(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if slice, _ := expression.(*ast.SliceExpr); slice != nil {
		return slice.Slice3
	}
	call, _ := expression.(*ast.CallExpr)
	return call != nil &&
		exactPackageFunction(restrictionCallObject(info, call), "slices", "Clip")
}

// anyPosition reports whether a position lies in [from, to).
func anyPosition(positions []token.Pos, from, to token.Pos) bool {
	for _, position := range positions {
		if position >= from && position < to {
			return true
		}
	}
	return false
}

// emptyAppendSpread reports whether a spread append argument is a nil or
// empty literal, which appends nothing.
func emptyAppendSpread(info *types.Info, expression ast.Expr) bool {
	if literal, _ := ast.Unparen(expression).(*ast.CompositeLit); literal != nil {
		return len(literal.Elts) == 0
	}
	value, found := info.Types[ast.Unparen(expression)]
	return found && value.IsNil()
}
