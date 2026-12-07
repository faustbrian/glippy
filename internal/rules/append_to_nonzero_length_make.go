package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

const appendToNonzeroLengthMakeID = "append-to-nonzero-length-make"

type appendToNonzeroLengthMakeRule struct{}

// NewAppendToNonzeroLengthMakeRule constructs the rule for appends to a
// slice that make created with a non-zero length and that is never filled
// by index.
func NewAppendToNonzeroLengthMakeRule() Rule {
	return appendToNonzeroLengthMakeRule{}
}

func (appendToNonzeroLengthMakeRule) Metadata() Metadata {
	return Metadata{
		ID: appendToNonzeroLengthMakeID,
		Summary: "detects appends to slices made with a non-zero length that are never filled by index",
		Documentation: "make([]T, n) creates a slice that already holds n zero values, so appending to it adds elements after them. When the slice is only ever appended to, the result starts with n zero values the code never meant to keep: make([]T, 0, n), which reserves capacity, was intended. This rule reports an append to a local slice variable whose value comes from a two-argument make with a length that is not the constant zero, when the function never indexes, slices or takes the address of the variable, never passes it to a call other than append, len or cap, any of which could fill the zero values, and never reads it before the first append, which would use the zero values on purpose. This is makezero's append check, restricted to slices that are never filled.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only local variables assigned with := , = or var from make([]T, n) are followed, in function declarations; slices held in fields, package variables, or created in package-level function literals are not.",
			"A variable that is indexed, sliced, has its address taken, is passed to any call other than append, len or cap, or is reassigned from anything other than make or an append to itself, is skipped, because the zero values may be filled before the append.",
			"Only uses that can see the made slice are considered: those after the make in the source, or in a for or range loop that contains it and was entered with the variable already declared; an append to an earlier value, before a make that replaces it, is not reported.",
			"The loop rule is positional, not flow-sensitive: an append earlier in a loop that keeps the variable and later assigns the make is reported even when the loop always exits after the make, for example with break.",
			"A read inside a function literal counts as following every make, because the literal can run after it.",
			"A slice read before its first append, for example stored in a struct or returned, is skipped, because its zero values were used as they are, for example for its length.",
			"A length that is a constant zero, whether a literal or a named constant, is accepted; makezero accepts only the literal 0.",
			"make with a capacity argument, and make of a type parameter, are not followed, as in makezero for the former.",
			"No fix is offered, because changing the length changes what the slice holds.",
		},
		Examples: []Example{
			{
				Title: "Reserve capacity instead of length",
				Incorrect: "ids := make([]int, len(users))\nfor _, user := range users {\n\tids = append(ids, user.ID)\n}",
				Correct: "ids := make([]int, 0, len(users))\nfor _, user := range users {\n\tids = append(ids, user.ID)\n}",
			},
		},
	}
}

func (appendToNonzeroLengthMakeRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", appendToNonzeroLengthMakeID)
	}
	declaration, ok := node.(*ast.FuncDecl)
	if !ok {
		return nil, fmt.Errorf(
			"%s requires a function declaration",
			appendToNonzeroLengthMakeID,
		)
	}
	if declaration.Body == nil {
		return nil, nil
	}
	info := ctx.Info()
	candidates := nonzeroLengthMakeVariables(info, declaration.Body)
	if len(candidates) == 0 {
		return nil, nil
	}
	appends := make(map[*types.Var][]*ast.CallExpr)
	rejected := make(map[*types.Var]bool)
	firstRead := make(map[*types.Var]token.Pos)
	ast.PreorderStack(
		declaration.Body,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			identifier, isIdentifier := current.(*ast.Ident)
			if !isIdentifier {
				return true
			}
			variable, _ := info.Uses[identifier].(*types.Var)
			sites := candidates[variable]
			if len(sites) == 0 || rejected[variable] {
				return true
			}
			call, kept, read := classifyNonzeroSliceUse(
				info,
				identifier,
				variable,
				stack,
			)
			// A fill rejects the slice wherever it is written, because a
			// closure defined before the make can run after it.
			if !kept {
				rejected[variable] = true
				return true
			}
			follows := followsNonzeroLengthMake(sites, identifier.Pos())
			switch {
			case call != nil && follows:
				appends[variable] = append(appends[variable], call)
			case read &&
				!firstRead[variable].IsValid() &&
				(follows || insideFunctionLiteral(stack)):
				// A read inside a function literal can run after any
				// make, so it counts as following every one.
				firstRead[variable] = identifier.Pos()
			}
			return true
		},
	)
	for variable, calls := range appends {
		// A slice read before its first append was used with its zero
		// values on purpose, for example for its length.
		if read := firstRead[variable]; read.IsValid() && read < calls[0].Pos() {
			rejected[variable] = true
		}
	}
	reported := make(map[*ast.CallExpr]*types.Var)
	for variable, calls := range appends {
		if rejected[variable] {
			continue
		}
		for _, call := range calls {
			reported[call] = variable
		}
	}
	var findings []Finding
	var rangeErr error
	ast.Inspect(
		declaration.Body,
		func(current ast.Node) bool {
			call, isCall := current.(*ast.CallExpr)
			variable := reported[call]
			if !isCall || variable == nil || rangeErr != nil {
				return rangeErr == nil
			}
			range_, err := ctx.Range(call)
			if err != nil {
				rangeErr = err
				return false
			}
			findings = append(
				findings,
				Finding{
					MessageKey: appendToNonzeroLengthMakeID,
					Message: fmt.Sprintf(
						"append to %s, which make created with a non-zero length, keeps that many zero values before the appended elements",
						variable.Name(),
					),
					Range: range_,
					Help: "make the slice with length 0 and the size as its capacity, as in make([]T, 0, n)",
				},
			)
			return true
		},
	)
	if rangeErr != nil {
		return nil, rangeErr
	}
	return findings, nil
}

// nonzeroLengthMake is one make([]T, n) that sets a candidate variable,
// with the bodies of the for and range loops that enclose it.
type nonzeroLengthMake struct {
	position token.Pos
	loops []ast.Stmt
}

// follows reports whether a use at position can see the slice this make
// created: it comes after the make, or sits in a loop that encloses the
// make and keeps the variable across iterations, so it runs after the make
// in a later iteration.
func (site nonzeroLengthMake) follows(position token.Pos) bool {
	if site.position < position {
		return true
	}
	for _, loop := range site.loops {
		if loop.Pos() <= position && position < loop.End() {
			return true
		}
	}
	return false
}

// nonzeroLengthMakeVariables returns the local variables that some
// assignment or declaration in body sets from make([]T, n) with a length
// that is not the constant zero, with each such make.
func nonzeroLengthMakeVariables(
	info *types.Info,
	body *ast.BlockStmt,
) map[*types.Var][]nonzeroLengthMake {
	candidates := make(map[*types.Var][]nonzeroLengthMake)
	record := func(name ast.Expr, value ast.Expr, stack []ast.Node) {
		identifier, _ := ast.Unparen(name).(*ast.Ident)
		if identifier == nil || !nonzeroLengthSliceMake(info, value) {
			return
		}
		variable, _ := info.ObjectOf(identifier).(*types.Var)
		if variable == nil ||
			variable.Parent() == nil ||
			variable.Parent() == variable.Pkg().Scope() {
			return
		}
		site := nonzeroLengthMake{position: value.Pos()}
		for _, ancestor := range stack {
			switch ancestor.(type) {
			case *ast.ForStmt, *ast.RangeStmt:
				// A variable declared in the loop is fresh in each
				// iteration, so an earlier use never sees this make.
				if variable.Pos() < ancestor.Pos() {
					site.loops = append(site.loops, ancestor.(ast.Stmt))
				}
			}
		}
		candidates[variable] = append(candidates[variable], site)
	}
	ast.PreorderStack(
		body,
		nil,
		func(current ast.Node, stack []ast.Node) bool {
			switch statement := current.(type) {
			case *ast.AssignStmt:
				if len(statement.Lhs) == len(statement.Rhs) {
					for index, value := range statement.Rhs {
						record(statement.Lhs[index], value, stack)
					}
				}
			case *ast.ValueSpec:
				if len(statement.Names) == len(statement.Values) {
					for index, value := range statement.Values {
						record(statement.Names[index], value, stack)
					}
				}
			}
			return true
		},
	)
	return candidates
}

// insideFunctionLiteral reports whether a node with this ancestor stack sits
// inside a function literal.
func insideFunctionLiteral(stack []ast.Node) bool {
	for _, ancestor := range stack {
		if _, literal := ancestor.(*ast.FuncLit); literal {
			return true
		}
	}
	return false
}

// followsNonzeroLengthMake reports whether a use at position can see a
// slice that one of sites created; uses that only see an earlier value of
// the variable are ignored.
func followsNonzeroLengthMake(sites []nonzeroLengthMake, position token.Pos) bool {
	for _, site := range sites {
		if site.follows(position) {
			return true
		}
	}
	return false
}

// nonzeroLengthSliceMake reports whether expression is a call of the make
// builtin with exactly a slice type and a length that is not the constant
// zero.
func nonzeroLengthSliceMake(info *types.Info, expression ast.Expr) bool {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 2 || !builtinCall(info, call, "make") {
		return false
	}
	if _, isSlice := info.TypeOf(call.Args[0]).Underlying().(*types.Slice); !isSlice {
		return false
	}
	length := info.Types[call.Args[1]].Value
	return length == nil || length.Kind() != constant.Int || constant.Sign(length) != 0
}

// builtinCall reports whether call calls the named predeclared builtin.
func builtinCall(info *types.Info, call *ast.CallExpr, name string) bool {
	identifier, _ := ast.Unparen(call.Fun).(*ast.Ident)
	if identifier == nil {
		return false
	}
	builtin, _ := info.Uses[identifier].(*types.Builtin)
	return builtin != nil && builtin.Name() == name
}

// classifyNonzeroSliceUse classifies one use of a candidate slice variable.
// It returns the append call when the use is that call's first argument,
// kept false when the use could fill the slice's zero values or replace its
// value with something other than make or an append to itself, and read
// true when the use reads the slice's elements as they are.
func classifyNonzeroSliceUse(
	info *types.Info,
	identifier *ast.Ident,
	variable *types.Var,
	stack []ast.Node,
) (*ast.CallExpr, bool, bool) {
	var child ast.Node = identifier
	index := len(stack) - 1
	for index > 0 {
		paren, isParen := stack[index].(*ast.ParenExpr)
		if !isParen {
			break
		}
		child = paren
		index--
	}
	switch parent := stack[index].(type) {
	case *ast.CallExpr:
		return classifyNonzeroSliceCallUse(info, parent, child)
	case *ast.AssignStmt:
		kept, read := nonzeroSliceAssignmentUse(info, parent, child, variable)
		return nil, kept, read
	case *ast.IndexExpr, *ast.IndexListExpr, *ast.SliceExpr, *ast.SelectorExpr:
		return nil, false, false
	case *ast.UnaryExpr:
		return nil, parent.Op != token.AND, true
	}
	return nil, true, true
}

// classifyNonzeroSliceCallUse classifies a use that is an argument of call.
func classifyNonzeroSliceCallUse(
	info *types.Info,
	call *ast.CallExpr,
	child ast.Node,
) (*ast.CallExpr, bool, bool) {
	if value, found := info.Types[call.Fun]; found && value.IsType() {
		return nil, true, true
	}
	switch {
	case builtinCall(info, call, "append"):
		if len(call.Args) > 0 && call.Args[0] == child {
			return call, true, false
		}
		return nil, true, true
	case builtinCall(info, call, "len"), builtinCall(info, call, "cap"):
		return nil, true, false
	}
	return nil, false, false
}

// nonzeroSliceAssignmentUse classifies a use inside an assignment. On the
// left it keeps the candidate only when the value is make or an append to
// itself; on the right it is a read.
func nonzeroSliceAssignmentUse(
	info *types.Info,
	assignment *ast.AssignStmt,
	child ast.Node,
	variable *types.Var,
) (bool, bool) {
	for index, target := range assignment.Lhs {
		if target != child {
			continue
		}
		if assignment.Tok != token.ASSIGN && assignment.Tok != token.DEFINE ||
			len(assignment.Lhs) != len(assignment.Rhs) {
			return false, false
		}
		value := assignment.Rhs[index]
		if nonzeroLengthSliceMake(info, value) {
			return true, false
		}
		call, _ := ast.Unparen(value).(*ast.CallExpr)
		if call == nil || !builtinCall(info, call, "append") || len(call.Args) == 0 {
			return false, false
		}
		first, _ := ast.Unparen(call.Args[0]).(*ast.Ident)
		return first != nil && info.Uses[first] == variable, false
	}
	return true, true
}
