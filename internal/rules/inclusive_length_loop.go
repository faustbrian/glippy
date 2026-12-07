package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

const inclusiveLengthLoopID = "inclusive-length-loop"

type inclusiveLengthLoopRule struct{}

// NewInclusiveLengthLoopRule constructs the rule for counting loops that run
// up to and including a length and index with the counter.
func NewInclusiveLengthLoopRule() Rule {
	return inclusiveLengthLoopRule{}
}

func (inclusiveLengthLoopRule) Metadata() Metadata {
	return Metadata{
		ID: inclusiveLengthLoopID,
		Summary: "detects loops up to i <= len(s) that index s[i] on every iteration",
		Documentation: "A loop for i := 0; i <= len(s); i++ runs one more time than s has elements: on the last iteration i equals len(s), and s[i] is out of range and panics. It is an off-by-one for i < len(s). The rule reports the first index s[i] in the body that runs on every iteration, before any statement that can leave the iteration early, when the loop counts up by one from any start with a condition i <= len(s) or len(s) >= i, and neither the counter nor the variable s is assigned in the body. s is a variable or a chain of field selections whose type is a slice, a string, or an array. The surveys found such loops only in correct retry and sentinel code, which leaves the loop before the index; this rule reports only the shape that cannot.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeForStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"An index after any break, continue, goto, return, panic call, or call of a function named Exit, Fatal, Fatalf, Fatalln, Panic, Panicf, Panicln, FailNow, SkipNow, Skip, Skipf, or Goexit is not reported, even when that statement cannot run on the last iteration.",
			"Only the exact index s[i] is reported; s[i+1], slicing such as s[i:], and indexes inside function literals, conditional branches, or the right operand of && and || are not.",
			"A loop whose body assigns to the counter, or to s or the variable at the root of its field selections, is not reported.",
			"No fix is offered: whether the intent is i < len(s) or a sentinel iteration is a program decision.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Stop before the length",
				Incorrect: "for i := 0; i <= len(values); i++ {\n\ttotal += values[i]\n}",
				Correct: "for i := 0; i < len(values); i++ {\n\ttotal += values[i]\n}",
			},
		},
	}
}

func (inclusiveLengthLoopRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	loop, ok := node.(*ast.ForStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a for statement and type information",
			inclusiveLengthLoopID,
		)
	}
	info := ctx.Info()
	counter := inclusiveLoopCounter(info, loop)
	if counter == nil {
		return nil, nil
	}
	sequence := inclusiveLoopSequence(info, loop.Cond, counter)
	if sequence == nil ||
		inclusiveLoopBodyAssigns(
			info,
			loop.Body,
			counter,
			plainVariableRoot(info, sequence),
		) {
		return nil, nil
	}
	key := types.ExprString(sequence)
	var index *ast.IndexExpr
	for _, statement := range loop.Body.List {
		if index = unconditionalCounterIndex(info, statement, key, counter); index != nil {
			break
		}
		if statementMayLeaveIteration(info, statement) {
			return nil, nil
		}
	}
	if index == nil {
		return nil, nil
	}
	indexRange, err := ctx.Range(index)
	if err != nil {
		return nil, err
	}
	conditionRange, err := ctx.Range(loop.Cond)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: inclusiveLengthLoopID,
			Message: fmt.Sprintf(
				"%s[%s] is out of range on the last iteration, when %s == len(%s)",
				key,
				counter.Name(),
				counter.Name(),
				key,
			),
			Range: indexRange,
			Related: []Related{
				{
					Range: conditionRange,
					Message: "loop condition includes the length",
					Label: fmt.Sprintf(
						"the loop runs while %s equals the length",
						counter.Name(),
					),
				},
			},
			Help: fmt.Sprintf(
				"loop while %s < len(%s), or leave the iteration before indexing when %s == len(%s)",
				counter.Name(),
				key,
				counter.Name(),
				key,
			),
		},
	}, nil
}

// inclusiveLoopCounter returns the integer variable a loop initializes with
// a single assignment and increments by exactly one in its post statement.
func inclusiveLoopCounter(info *types.Info, loop *ast.ForStmt) *types.Var {
	initialize, ok := loop.Init.(*ast.AssignStmt)
	if !ok || len(initialize.Lhs) != 1 || len(initialize.Rhs) != 1 {
		return nil
	}
	name, ok := initialize.Lhs[0].(*ast.Ident)
	if !ok {
		return nil
	}
	counter, _ := info.ObjectOf(name).(*types.Var)
	if counter == nil {
		return nil
	}
	if basic, integer := counter.Type().Underlying().(*types.Basic);
		!integer || basic.Info() & types.IsInteger == 0 {
		return nil
	}
	switch post := loop.Post.(type) {
	case *ast.IncDecStmt:
		if post.Tok == token.INC && identifierRefersTo(info, post.X, counter) {
			return counter
		}
	case *ast.AssignStmt:
		if post.Tok == token.ADD_ASSIGN &&
			len(post.Lhs) == 1 &&
			identifierRefersTo(info, post.Lhs[0], counter) {
			if value := info.Types[post.Rhs[0]].Value;
				value != nil &&
					constant.Compare(value, token.EQL, constant.MakeInt64(1)) {
				return counter
			}
		}
	}
	return nil
}

// inclusiveLoopSequence returns s from a condition counter <= len(s) or
// len(s) >= counter when s is a slice, string, or array.
func inclusiveLoopSequence(info *types.Info, condition ast.Expr, counter *types.Var) ast.Expr {
	comparison, ok := ast.Unparen(condition).(*ast.BinaryExpr)
	if !ok {
		return nil
	}
	var bound ast.Expr
	switch {
	case comparison.Op == token.LEQ && identifierRefersTo(info, comparison.X, counter):
		bound = comparison.Y
	case comparison.Op == token.GEQ && identifierRefersTo(info, comparison.Y, counter):
		bound = comparison.X
	default:
		return nil
	}
	sequence, ok := builtinLengthOperand(info, bound)
	if !ok {
		return nil
	}
	switch underlying := info.TypeOf(sequence).Underlying().(type) {
	case *types.Slice, *types.Array:
		return sequence
	case *types.Basic:
		if underlying.Info() & types.IsString != 0 {
			return sequence
		}
	}
	return nil
}

func identifierRefersTo(info *types.Info, expression ast.Expr, object types.Object) bool {
	name, ok := ast.Unparen(expression).(*ast.Ident)
	return ok && info.ObjectOf(name) == object
}

// inclusiveLoopBodyAssigns reports whether the body assigns to the counter or
// to the variable at the root of the indexed sequence, or takes the address
// of either.
func inclusiveLoopBodyAssigns(
	info *types.Info,
	body *ast.BlockStmt,
	counter *types.Var,
	root *types.Var,
) bool {
	targets := func(expression ast.Expr) bool {
		variable := plainVariableRoot(info, expression)
		return variable != nil && (variable == counter || variable == root)
	}
	assigns := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.AssignStmt:
				for _, target := range typed.Lhs {
					assigns = assigns || targets(target)
				}
			case *ast.IncDecStmt:
				assigns = assigns || targets(typed.X)
			case *ast.UnaryExpr:
				assigns = assigns || typed.Op == token.AND && targets(typed.X)
			case *ast.RangeStmt:
				assigns = assigns ||
					typed.Key != nil && targets(typed.Key) ||
					typed.Value != nil && targets(typed.Value)
			}
			return !assigns
		},
	)
	return assigns
}

// unconditionalCounterIndex returns the first index key[counter] that a
// statement evaluates whenever it runs.
func unconditionalCounterIndex(
	info *types.Info,
	statement ast.Node,
	key string,
	counter *types.Var,
) *ast.IndexExpr {
	var found *ast.IndexExpr
	var visit func(ast.Node)
	visit = func(node ast.Node) {
		if node == nil || found != nil {
			return
		}
		switch typed := node.(type) {
		case *ast.IfStmt:
			visit(typed.Init)
			visit(typed.Cond)
			return
		case *ast.ForStmt:
			visit(typed.Init)
			visit(typed.Cond)
			return
		case *ast.RangeStmt:
			visit(typed.X)
			return
		case *ast.SwitchStmt:
			visit(typed.Init)
			visit(typed.Tag)
			return
		case *ast.TypeSwitchStmt:
			visit(typed.Init)
			visit(typed.Assign)
			return
		case *ast.LabeledStmt:
			visit(typed.Stmt)
			return
		case *ast.SelectStmt, *ast.BlockStmt, *ast.FuncLit:
			return
		case *ast.BinaryExpr:
			if typed.Op == token.LAND || typed.Op == token.LOR {
				visit(typed.X)
				return
			}
		case *ast.IndexExpr:
			visit(typed.X)
			visit(typed.Index)
			if found == nil &&
				identifierRefersTo(info, typed.Index, counter) &&
				types.ExprString(ast.Unparen(typed.X)) == key {
				found = typed
			}
			return
		}
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				if child == node {
					return true
				}
				if child != nil {
					visit(child)
				}
				return false
			},
		)
	}
	visit(statement)
	return found
}

// statementMayLeaveIteration reports whether a statement contains a jump,
// a return, or a call that may end the iteration before the next statement.
func statementMayLeaveIteration(info *types.Info, statement ast.Stmt) bool {
	leaves := false
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BranchStmt, *ast.ReturnStmt:
				leaves = true
			case *ast.CallExpr:
				leaves = leaves || callMayEndIteration(info, typed)
			}
			return !leaves
		},
	)
	return leaves
}

func callMayEndIteration(info *types.Info, call *ast.CallExpr) bool {
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		_, builtin := info.Uses[function].(*types.Builtin)
		return builtin && function.Name == "panic"
	case *ast.SelectorExpr:
		switch function.Sel.Name {
		case "Exit",
			"Fatal",
			"Fatalf",
			"Fatalln",
			"Panic",
			"Panicf",
			"Panicln",
			"FailNow",
			"SkipNow",
			"Skip",
			"Skipf",
			"Goexit":
			return true
		}
	}
	return false
}
