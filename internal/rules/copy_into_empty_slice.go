package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

type copyIntoEmptySliceRule struct{}

// NewCopyIntoEmptySliceRule constructs the rule for copy calls whose
// destination has length zero.
func NewCopyIntoEmptySliceRule() Rule {
	return copyIntoEmptySliceRule{}
}

func (copyIntoEmptySliceRule) Metadata() Metadata {
	return Metadata{
		ID: "copy-into-empty-slice",
		Summary: "detects copy into a slice made with length zero, which copies nothing",
		Documentation: "copy copies min(len(dst), len(src)) elements and ignores capacity. After dst := make([]T, 0, len(src)), copy(dst, src) copies nothing and dst stays empty, so the caller silently gets no data. The rule reports a copy whose destination is a local variable last set, before the copy and with nothing writing it in between, to make with a zero length, an empty composite literal or nil, when that write is in the same function or function literal as the copy and in a block that encloses it. Make the slice with the source's length, or append instead: dst = append(dst, src...).",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a destination that is a plain local variable is followed, within one top-level function, in source order; an empty write on one branch, or outside the function literal holding the copy, is not reported, and neither is a copy in a loop that does not hold the empty write but writes the destination in its body, post statement or range assignment, as a sliding window does.",
			"Any assignment, range assignment, increment, address-of or pointer-receiver method call on the variable between the zero-length value and the copy counts as a possible resize, as does passing it to a function by pointer.",
			"No fix is offered, because whether to size the slice or to append is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Size the destination",
				Incorrect: "dst := make([]byte, 0, len(src))\ncopy(dst, src)",
				Correct: "dst := make([]byte, len(src))\ncopy(dst, src)",
			},
		},
	}
}

func (copyIntoEmptySliceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("copy-into-empty-slice requires type information")
	}
	file, _ := node.(*ast.File)
	if file == nil {
		return nil, fmt.Errorf("copy-into-empty-slice requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Body == nil {
			continue
		}
		// empty maps a variable to the end of the statement that last set it
		// to a zero-length slice; any other write clears it.
		// Each write and copy remembers its innermost function and the
		// innermost block, case or communication clause holding it.
		type copyCall struct {
			call *ast.CallExpr
			function ast.Node
			// loops are the for and range statements enclosing the copy
			// within its innermost function.
			loops []ast.Node
		}
		writes := make(map[types.Object][]sliceWrite)
		var copies []copyCall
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
		recordObject := func(object types.Object, end token.Pos, empty bool) {
			if object != nil {
				writes[object] = append(
					writes[object],
					sliceWrite{
						end: end,
						empty: empty,
						function: innermostFunction(),
						block: innermost(
							func(node ast.Node) bool {
								switch node.(type) {
								case *ast.BlockStmt,
									*ast.CaseClause,
									*ast.CommClause:
									return true
								}
								return false
							},
						),
					},
				)
			}
		}
		record := func(identifier *ast.Ident, end token.Pos, empty bool) {
			recordObject(info.ObjectOf(identifier), end, empty)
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
				case *ast.AssignStmt:
					for index, target := range node.Lhs {
						identifier, _ := ast.Unparen(target).(*ast.Ident)
						if identifier == nil {
							continue
						}
						empty := len(node.Lhs) == len(node.Rhs) &&
							node.Tok != token.ADD_ASSIGN &&
							zeroLengthSlice(info, node.Rhs[index])
						record(identifier, node.End(), empty)
					}
				case *ast.ValueSpec:
					for index, name := range node.Names {
						empty := len(node.Values) == 0 ||
							len(node.Values) == len(node.Names) &&
								zeroLengthSlice(
									info,
									node.Values[index],
								)
						record(name, node.End(), empty)
					}
				case *ast.IncDecStmt:
					if identifier, _ := ast.Unparen(node.X).(*ast.Ident);
						identifier != nil {
						record(identifier, node.End(), false)
					}
				case *ast.UnaryExpr:
					if identifier := addressRoot(info, node.X);
						node.Op == token.AND && identifier != nil {
						record(identifier, node.Pos(), false)
					}
				case *ast.SelectorExpr:
					recordObject(
						pointerReceiverVariable(info, node),
						node.Pos(),
						false,
					)
				case *ast.RangeStmt:
					if node.Tok == token.ASSIGN {
						for _, target := range
							[]ast.Expr{node.Key, node.Value} {
							if identifier, _ := ast.Unparen(
								target,
							).(*ast.Ident);
								target != nil && identifier != nil {
								record(
									identifier,
									node.Pos(),
									false,
								)
							}
						}
					}
				case *ast.CallExpr:
					if isBuiltinNamed(info, node, "copy") &&
						len(node.Args) == 2 {
						copies = append(
							copies,
							copyCall{
								call: node,
								function: innermostFunction(),
								loops: enclosingLoops(stack),
							},
						)
					}
				}
				return true
			},
		)
		for _, copied := range copies {
			call := copied.call
			destination, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
			if destination == nil {
				continue
			}
			variable, _ := info.ObjectOf(destination).(*types.Var)
			if variable == nil {
				continue
			}
			if _, isSlice := variable.Type().Underlying().(*types.Slice); !isSlice {
				continue
			}
			var last *sliceWrite
			for index := range writes[variable] {
				candidate := writes[variable][index]
				if candidate.end <= call.Pos() &&
					(last == nil || candidate.end > last.end) {
					last = &writes[variable][index]
				}
			}
			if last == nil ||
				!last.empty ||
				last.function != copied.function ||
				last.block.Pos() > call.Pos() ||
				last.block.End() < call.End() ||
				loopRewrites(copied.loops, writes[variable], last.end) {
				continue
			}
			range_, err := ctx.Range(call)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "copy-into-empty-slice",
					Message: fmt.Sprintf(
						"copy into %s copies nothing, because %s has length zero",
						destination.Name,
						destination.Name,
					),
					Range: range_,
					Help: "make the slice with the length to fill, or append the elements instead",
				},
			)
		}
	}
	return findings, nil
}

// sliceWrite is a write to a slice variable: where its statement ends,
// whether it sets a zero-length slice, and its innermost function and
// block, case or communication clause.
type sliceWrite struct {
	end token.Pos
	empty bool
	function ast.Node
	block ast.Node
}

// enclosingLoops returns the for and range statements in stack that lie
// inside its innermost function literal, if any.
func enclosingLoops(stack []ast.Node) []ast.Node {
	var loops []ast.Node
	for index := len(stack) - 1; index >= 0; index-- {
		switch stack[index].(type) {
		case *ast.FuncLit:
			return loops
		case *ast.ForStmt, *ast.RangeStmt:
			loops = append(loops, stack[index])
		}
	}
	return loops
}

// loopRewrites reports whether one of loops, which do not hold the empty
// write ending at emptyEnd, writes the variable in its body, post statement
// or range assignment, so a later iteration copies into a resized slice.
func loopRewrites(loops []ast.Node, writes []sliceWrite, emptyEnd token.Pos) bool {
	for _, loop := range loops {
		if loop.Pos() <= emptyEnd && emptyEnd <= loop.End() {
			continue
		}
		var body *ast.BlockStmt
		var post ast.Stmt
		switch loop := loop.(type) {
		case *ast.ForStmt:
			body, post = loop.Body, loop.Post
		case *ast.RangeStmt:
			body = loop.Body
		}
		for _, written := range writes {
			if written.end == loop.Pos() ||
				body.Pos() <= written.end && written.end <= body.End() ||
				post != nil &&
					post.Pos() <= written.end &&
					written.end <= post.End() {
				return true
			}
		}
	}
	return false
}

// zeroLengthSlice reports whether expression is a slice of length zero: nil,
// an empty composite literal, or make with a constant zero length.
func zeroLengthSlice(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if value, found := info.Types[expression]; found && value.IsNil() {
		return true
	}
	if literal, _ := expression.(*ast.CompositeLit); literal != nil {
		_, isSlice := info.TypeOf(literal).Underlying().(*types.Slice)
		return isSlice && len(literal.Elts) == 0
	}
	call, _ := expression.(*ast.CallExpr)
	if call == nil || !isBuiltinNamed(info, call, "make") || len(call.Args) < 2 {
		return false
	}
	if _, isSlice := info.TypeOf(call).Underlying().(*types.Slice); !isSlice {
		return false
	}
	length := info.Types[call.Args[1]].Value
	return length != nil && constant.Sign(length) == 0
}
