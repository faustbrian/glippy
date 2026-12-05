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
		Documentation: "append writes into the base slice's backing array when it has spare capacity and only allocates when it does not. After first := append(base, x), second := append(base, y) can therefore write y into the element first already holds, so first silently changes when second is built, and only for inputs that leave base with spare capacity. The rule reports the second append when both results go to different variables, base is not written or has its address taken in between, the first result is still used after the second append and before it is written again, and base was not last set to a value whose capacity equals its length: slices.Clip, a full slice expression, a slice literal, make without a capacity, or nil, with no later write in an enclosing loop body that could grow it again before the next iteration. Copy base first, or clip it with slices.Clip or base[:len(base):len(base)], so each append allocates.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a base that is a local variable, parameter or package variable named directly is followed; a field, an index expression or a call result is not.",
			"The appends must sit in the same top-level function, assign their results directly to plain variables, and append at least one value; a single append repeated by a loop is not reported.",
			"The first append's block must enclose the second append, so appends on exclusive branches are not reported, and neither is a first append nested deeper than the second.",
			"A base whose capacity equals its length is recognized only from its last write in the function, and not when a later write in an enclosing loop body can give it spare capacity on the next iteration; a base that is a parameter, a package variable or a call result is still reported, because the rule cannot see its capacity or the writes made elsewhere.",
			"An assignment to the first result counts as replacing it only when it is in the same function or function literal as the second append and in a block enclosing it, so a reset on one branch does not hide a later use.",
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
	function ast.Node
	// block is the innermost block, case or communication clause holding
	// the statement.
	block ast.Node
}

// appendKill is a plain assignment to a variable, with the innermost
// function and block holding it.
type appendKill struct {
	end token.Pos
	function ast.Node
	block ast.Node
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
		targets := make(map[*ast.Ident]bool)
		// kills maps a variable to the ends of plain assignments to it, after
		// which its earlier value can no longer be read.
		kills := make(map[types.Object][]appendKill)
		var loopBodies []*ast.BlockStmt
		var stack []ast.Node
		innermost := func(match func(ast.Node) bool) ast.Node {
			for index := len(stack) - 1; index >= 0; index-- {
				if match(stack[index]) {
					return stack[index]
				}
			}
			return function
		}
		innermostFunction := func() ast.Node {
			return innermost(
				func(node ast.Node) bool {
					_, isLiteral := node.(*ast.FuncLit)
					return isLiteral
				},
			)
		}
		innermostBlock := func() ast.Node {
			return innermost(
				func(node ast.Node) bool {
					switch node.(type) {
					case *ast.BlockStmt, *ast.CaseClause, *ast.CommClause:
						return true
					}
					return false
				},
			)
		}
		write := func(expression ast.Expr, position token.Pos) {
			identifier, _ := ast.Unparen(expression).(*ast.Ident)
			if identifier == nil {
				return
			}
			targets[identifier] = true
			if object := info.ObjectOf(identifier); object != nil {
				writes[object] = append(writes[object], position)
			}
		}
		ast.Inspect(
			function.Body,
			func(node ast.Node) bool {
				if node == nil {
					stack = stack[:len(stack) - 1]
					return true
				}
				defer func() {
					stack = append(stack, node)
				}()
				switch node := node.(type) {
				case *ast.ForStmt:
					loopBodies = append(loopBodies, node.Body)
				case *ast.AssignStmt:
					plain := node.Tok == token.ASSIGN ||
						node.Tok == token.DEFINE
					for targetIndex, target := range node.Lhs {
						write(target, node.Pos())
						if identifier, _ := ast.Unparen(
							target,
						).(*ast.Ident);
							identifier != nil {
							if !plain {
								delete(targets, identifier)
							} else if object := info.ObjectOf(
								identifier,
							);
								object != nil {
								kills[object] = append(
									kills[object],
									appendKill{
										end: node.End(),
										function: innermostFunction(),
										block: innermostBlock(),
									},
								)
							}
						}
						identifier, _ := ast.Unparen(target).(*ast.Ident)
						if identifier != nil &&
							len(node.Lhs) == len(node.Rhs) &&
							clipsCapacity(info, node.Rhs[targetIndex]) {
							if object := info.ObjectOf(identifier);
								object != nil {
								clips[object] = append(
									clips[object],
									node.Pos(),
								)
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
								function: innermostFunction(),
								block: innermostBlock(),
							},
						)
					}
				case *ast.IncDecStmt:
					write(node.X, node.Pos())
				case *ast.RangeStmt:
					loopBodies = append(loopBodies, node.Body)
					if node.Tok == token.ASSIGN {
						for _, target := range
							[]ast.Expr{node.Key, node.Value} {
							if target != nil {
								write(target, node.Pos())
							}
						}
					}
				case *ast.ValueSpec:
					for index, name := range node.Names {
						object := info.Defs[name]
						if object == nil {
							continue
						}
						writes[object] = append(writes[object], node.Pos())
						if len(node.Values) == 0 ||
							len(node.Values) == len(node.Names) &&
								clipsCapacity(
									info,
									node.Values[index],
								) {
							clips[object] = append(
								clips[object],
								node.Pos(),
							)
						}
					}
				case *ast.UnaryExpr:
					if node.Op == token.AND {
						if identifier := addressRoot(info, node.X);
							identifier != nil {
							if object := info.ObjectOf(identifier);
								object != nil {
								writes[object] = append(
									writes[object],
									node.Pos(),
								)
							}
						}
					}
				case *ast.SelectorExpr:
					if object := pointerReceiverVariable(info, node);
						object != nil {
						writes[object] = append(writes[object], node.Pos())
					}
				case *ast.Ident:
					if object := info.Uses[node];
						object != nil && !targets[node] {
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
					first.block.Pos() > second.statement.Pos() ||
					first.block.End() < second.statement.End() ||
					reported[second.call] ||
					lastWriteIsClip(
						writes[first.base],
						clips[first.base],
						first.statement.Pos(),
					) &&
						!loopWriteAfter(
							loopBodies,
							writes[first.base],
							clips[first.base],
							first.statement,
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
						nextPosition(
							enclosingKills(kills[first.result], second),
							second.statement.End(),
							function.Body.End(),
						),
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

// loopWriteAfter reports whether a for or range body enclosing statement
// writes the base after statement with something other than a clip, which
// can give the base spare capacity on the next iteration.
func loopWriteAfter(bodies []*ast.BlockStmt, writes, clips []token.Pos, statement ast.Stmt) bool {
	for _, body := range bodies {
		if body.Pos() > statement.Pos() || body.End() < statement.End() {
			continue
		}
		for _, write := range writes {
			if write >= statement.End() &&
				write < body.End() &&
				!slices.Contains(clips, write) {
				return true
			}
		}
	}
	return false
}

// enclosingKills returns the ends of the kills that replace a variable for
// the code after second: those in the same innermost function whose block
// encloses the second append.
func enclosingKills(kills []appendKill, second appendAssignment) []token.Pos {
	var ends []token.Pos
	for _, kill := range kills {
		if kill.function == second.function &&
			kill.block.Pos() <= second.statement.Pos() &&
			kill.block.End() >= second.statement.End() {
			ends = append(ends, kill.end)
		}
	}
	return ends
}

// clipsCapacity reports whether expression yields a slice whose capacity
// equals its length: slices.Clip, a full slice expression, a slice
// composite literal, make with a length and no capacity, or nil.
func clipsCapacity(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if value, found := info.Types[expression]; found && value.IsNil() {
		return true
	}
	switch expression := expression.(type) {
	case *ast.SliceExpr:
		return expression.Slice3
	case *ast.CompositeLit:
		_, isSlice := info.TypeOf(expression).Underlying().(*types.Slice)
		return isSlice
	case *ast.CallExpr:
		if isBuiltinNamed(info, expression, "make") {
			_, isSlice := info.TypeOf(expression).Underlying().(*types.Slice)
			return isSlice && len(expression.Args) == 2
		}
		return exactPackageFunction(
			restrictionCallObject(info, expression),
			"slices",
			"Clip",
		)
	}
	return false
}

// nextPosition returns the first position at or after from, or limit when
// none comes before it.
func nextPosition(positions []token.Pos, from, limit token.Pos) token.Pos {
	next := limit
	for _, position := range positions {
		if position >= from && position < next {
			next = position
		}
	}
	return next
}

// pointerReceiverVariable returns the variable whose address a method value
// or call such as v.Grow() or v.Stats.Add() takes implicitly: a selection of
// a method with a pointer receiver on an addressable variable of non-pointer
// type, or on a field or element of one, or nil.
func pointerReceiverVariable(info *types.Info, selector *ast.SelectorExpr) types.Object {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return nil
	}
	identifier := addressRoot(info, selector.X)
	if identifier == nil {
		return nil
	}
	variable, _ := info.ObjectOf(identifier).(*types.Var)
	if variable == nil {
		return nil
	}
	if _, isPointer := variable.Type().Underlying().(*types.Pointer); isPointer {
		return nil
	}
	signature, _ := selection.Obj().Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return nil
	}
	if _, pointerReceiver := signature.Recv().Type().(*types.Pointer); !pointerReceiver {
		return nil
	}
	return variable
}

// addressRoot returns the variable identifier whose storage taking the
// address of expression reaches, through field selections, index
// expressions and parentheses, such as value in &value.Stats or
// value.Items[0], or nil.
func addressRoot(info *types.Info, expression ast.Expr) *ast.Ident {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.SelectorExpr:
			selection := info.Selections[current]
			if selection == nil || selection.Kind() != types.FieldVal {
				return nil
			}
			expression = current.X
		case *ast.IndexExpr:
			expression = current.X
		case *ast.Ident:
			return current
		default:
			return nil
		}
	}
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
