package rules

import (
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

// functionFacts are the source-order facts the index safety rules read from
// one top-level function body.
type functionFacts struct {
	info *types.Info
	// comparisons maps a variable to the positions of comparisons that
	// mention it directly or through len(variable).
	comparisons map[types.Object][]token.Pos
	// lengthComparisons maps a variable to the positions of comparisons that
	// mention len(variable).
	lengthComparisons map[types.Object][]token.Pos
	// rangeBodies maps a variable to the bodies of range loops over it.
	rangeBodies map[types.Object][]*ast.BlockStmt
	// assignments maps a variable to the values assigned to it, with the
	// position after each assignment; a nil value means an assignment the
	// rules do not interpret.
	assignments map[types.Object][]indexAssignedValue
	// body is the function body the facts were collected from.
	body *ast.BlockStmt
}

type indexAssignedValue struct {
	end token.Pos
	value ast.Expr
	operator token.Token
}

func collectFunctionFacts(info *types.Info, body *ast.BlockStmt) *functionFacts {
	facts := &functionFacts{
		info: info,
		comparisons: make(map[types.Object][]token.Pos),
		lengthComparisons: make(map[types.Object][]token.Pos),
		rangeBodies: make(map[types.Object][]*ast.BlockStmt),
		assignments: make(map[types.Object][]indexAssignedValue),
		body: body,
	}
	record := func(target ast.Expr, end token.Pos, value ast.Expr, operator token.Token) {
		identifier, _ := ast.Unparen(target).(*ast.Ident)
		if identifier == nil {
			return
		}
		if object := info.ObjectOf(identifier); object != nil {
			facts.assignments[object] = append(
				facts.assignments[object],
				indexAssignedValue{end: end, value: value, operator: operator},
			)
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.BinaryExpr:
				switch node.Op {
				case token.LSS,
					token.LEQ,
					token.GTR,
					token.GEQ,
					token.EQL,
					token.NEQ:
					// Comparing a string with "" checks its length too.
					for _, pair := range
						[][2]ast.Expr{{node.X, node.Y}, {node.Y, node.X}} {
						identifier, _ := ast.Unparen(pair[0]).(*ast.Ident)
						value := info.Types[ast.Unparen(pair[1])].Value
						if identifier != nil &&
							value != nil &&
							value.String() == `""` {
							if object := info.ObjectOf(identifier);
								object != nil {
								facts.lengthComparisons[object] = append(
									facts.lengthComparisons[object],
									node.Pos(),
								)
							}
						}
					}
					for _, operand := range []ast.Expr{node.X, node.Y} {
						if object := lengthOf(info, operand);
							object != nil {
							facts.lengthComparisons[object] = append(
								facts.lengthComparisons[object],
								node.Pos(),
							)
							facts.comparisons[object] = append(
								facts.comparisons[object],
								node.Pos(),
							)
						}
						if identifier, _ := ast.Unparen(
							operand,
						).(*ast.Ident);
							identifier != nil {
							if object := info.ObjectOf(identifier);
								object != nil {
								facts.comparisons[object] = append(
									facts.comparisons[object],
									node.Pos(),
								)
							}
						}
					}
				}
			case *ast.RangeStmt:
				if identifier, _ := ast.Unparen(node.X).(*ast.Ident);
					identifier != nil {
					if object := info.ObjectOf(identifier); object != nil {
						facts.rangeBodies[object] = append(
							facts.rangeBodies[object],
							node.Body,
						)
					}
				}
				// Only the key of a range over a slice, array, array
				// pointer, string or integer is a non-negative position;
				// other range variables are recorded as uninterpreted.
				if node.Key != nil {
					operator := token.ILLEGAL
					if positionalRange(info.TypeOf(node.X)) {
						operator = token.RANGE
					}
					record(node.Key, node.Body.Pos(), nil, operator)
				}
				if node.Value != nil {
					record(node.Value, node.Body.Pos(), nil, token.ILLEGAL)
				}
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					var value ast.Expr
					if len(node.Lhs) == len(node.Rhs) {
						value = node.Rhs[index]
					}
					record(target, node.End(), value, node.Tok)
				}
			case *ast.IncDecStmt:
				record(node.X, node.End(), nil, node.Tok)
			case *ast.ValueSpec:
				for index, name := range node.Names {
					var value ast.Expr
					if len(node.Values) == len(node.Names) {
						value = node.Values[index]
					}
					record(name, node.End(), value, token.DEFINE)
				}
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					record(node.X, node.Pos(), nil, token.AND)
				}
			}
			return true
		},
	)
	return facts
}

// positionalRange reports whether ranging over a value of type_ yields
// positions as keys: a slice, array, array pointer, string or integer.
func positionalRange(type_ types.Type) bool {
	core := unusedCoreType(type_)
	if pointer, isPointer := core.(*types.Pointer); isPointer {
		_, isArray := pointer.Elem().Underlying().(*types.Array)
		return isArray
	}
	switch core := core.(type) {
	case *types.Slice, *types.Array:
		return true
	case *types.Basic:
		return core.Info() & (types.IsString | types.IsInteger) != 0
	}
	return false
}

// lengthOf returns the variable x when expression is len(x).
func lengthOf(info *types.Info, expression ast.Expr) types.Object {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 1 {
		return nil
	}
	// A conversion of a length, such as int64(len(x)), still compares it.
	if conversion, found := info.Types[call.Fun]; found && conversion.IsType() {
		return lengthOf(info, call.Args[0])
	}
	if !isBuiltinNamed(info, call, "len") {
		return nil
	}
	identifier, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	return info.ObjectOf(identifier)
}

// comparedBefore reports whether a comparison mentioning object comes
// before position.
func (f *functionFacts) comparedBefore(positions []token.Pos, position token.Pos) bool {
	for _, candidate := range positions {
		if candidate < position {
			return true
		}
	}
	return false
}

// insideRangeOver reports whether position lies in the body of a range loop
// over object.
func (f *functionFacts) insideRangeOver(object types.Object, position token.Pos) bool {
	for _, body := range f.rangeBodies[object] {
		if position >= body.Pos() && position < body.End() {
			return true
		}
	}
	return false
}

// lastAssignment returns the last assignment to object that ends before
// position.
func (f *functionFacts) lastAssignment(
	object types.Object,
	position token.Pos,
) (indexAssignedValue, bool) {
	var last indexAssignedValue
	found := false
	for _, assignment := range f.assignments[object] {
		if assignment.end <= position && (!found || assignment.end > last.end) {
			last, found = assignment, true
		}
	}
	return last, found
}

// constantInteger returns the integer value of a constant expression.
func constantInteger(info *types.Info, expression ast.Expr) (int64, bool) {
	value := info.Types[ast.Unparen(expression)].Value
	if value == nil {
		return 0, false
	}
	integer, exact := constant.Int64Val(constant.ToInt(value))
	return integer, exact
}
