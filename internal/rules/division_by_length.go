package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
)

const divisionByLengthID = "division-by-length"

type divisionByLengthRule struct{}

// NewDivisionByLengthRule constructs the rule for integer division and
// modulo by a length that may be zero.
func NewDivisionByLengthRule() Rule {
	return divisionByLengthRule{}
}

func (divisionByLengthRule) Metadata() Metadata {
	return Metadata{
		ID: divisionByLengthID,
		Summary: "detects integer division or modulo by len(s) with no earlier length check",
		Documentation: "Integer division and modulo by zero panic, and len(s) is zero for an empty slice, map, or string, so total / len(values) and n % len(slots) panic on empty input. The rule reports /, %, /= and %= whose divisor is len(s) of a variable or field selection with a slice, map, or string type, when the function mentions len(s) nowhere before the division, the division is not inside a range loop over s whose body neither assigns s nor passes it to delete or clear, and s is not a local slice variable defined from a composite literal with at least one element and never assigned or addressed again. A map literal is not exempt, because delete and clear can empty it. It is a restriction rule: a ring buffer or a value whose length a constructor fixes is never empty, which the rule cannot see, and the strict rules survey found mostly such code.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryCorrectness, CategorySafety},
		KnownLimitations: []string{
			"Any earlier len(s) of the same variable in the function, or comparison of a string s with \"\", counts as a check, whether or not it guards the division, including an assignment such as n := len(s); a check in a caller or a constructor is not seen.",
			"A range loop over s whose body empties s through a method or function call, rather than delete, clear, or an assignment, keeps the range exemption.",
			"Only a divisor that is exactly len(s), possibly parenthesized, is reported; len(s) - 1, a variable holding the length, and float divisions are not.",
			"Arrays, pointers to arrays, and channels are not reported, and neither is len of a call or of an expression that is not a variable or field selection.",
			"Function literals at package level are not checked; literals inside a function are checked with that function.",
			"No fix is offered: what an empty input should produce is a program decision.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Check for empty input first",
				Incorrect: "return total / len(values)",
				Correct: "if len(values) == 0 {\n\treturn 0\n}\nreturn total / len(values)",
			},
		},
	}
}

type lengthDivision struct {
	node ast.Node
	key string
	// variable is set when the operand is a plain identifier.
	variable *types.Var
}

func (divisionByLengthRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	function, ok := node.(*ast.FuncDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			divisionByLengthID,
		)
	}
	info := ctx.Info()
	divisions, divisors := collectLengthDivisions(info, function)
	if len(divisions) == 0 {
		return nil, nil
	}
	checks := make(map[string][]token.Pos)
	var ranges []*ast.RangeStmt
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.RangeStmt:
				ranges = append(ranges, typed)
			case *ast.BinaryExpr:
				if operand := emptyStringTest(info, typed); operand != nil {
					key := types.ExprString(operand)
					checks[key] = append(checks[key], typed.Pos())
				}
			case *ast.CallExpr:
				if divisors[typed] {
					return true
				}
				if operand, isLength := builtinLengthOperand(info, typed);
					isLength {
					key := types.ExprString(operand)
					checks[key] = append(checks[key], typed.Pos())
				}
			}
			return true
		},
	)
	filled := filledLiteralVariables(info, function)
	text := ctx.File().Bytes()
	var findings []Finding
	for _, division := range divisions {
		if lengthCheckedBefore(checks[division.key], division.node.Pos()) ||
			insideRangeOver(info, ranges, division) ||
			filled[division.variable] {
			continue
		}
		range_, err := ctx.Range(division.node)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: divisionByLengthID,
				Message: fmt.Sprintf(
					"%s panics with a division by zero when %s is empty",
					text[range_.Start:range_.End],
					division.key,
				),
				Range: range_,
				Help: fmt.Sprintf(
					"check len(%s) before dividing by it",
					division.key,
				),
			},
		)
	}
	return findings, nil
}

// collectLengthDivisions returns every integer division or modulo by len of
// a slice, map, or string variable, and the len calls used as divisors.
func collectLengthDivisions(
	info *types.Info,
	function *ast.FuncDecl,
) ([]lengthDivision, map[*ast.CallExpr]bool) {
	var divisions []lengthDivision
	divisors := make(map[*ast.CallExpr]bool)
	add := func(node ast.Node, divisor ast.Expr) {
		operand, ok := builtinLengthOperand(info, divisor)
		if !ok ||
			info.Types[divisor].Value != nil ||
			!lengthMayBeZero(info.TypeOf(operand)) {
			return
		}
		divisors[ast.Unparen(divisor).(*ast.CallExpr)] = true
		divisions = append(
			divisions,
			lengthDivision{
				node: node,
				key: types.ExprString(operand),
				variable: identifierVariable(info, operand),
			},
		)
	}
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.BinaryExpr:
				if typed.Op == token.QUO || typed.Op == token.REM {
					add(typed, typed.Y)
				}
			case *ast.AssignStmt:
				if (typed.Tok == token.QUO_ASSIGN ||
					typed.Tok == token.REM_ASSIGN) &&
					len(typed.Rhs) == 1 {
					add(typed, typed.Rhs[0])
				}
			}
			return true
		},
	)
	return divisions, divisors
}

func lengthMayBeZero(type_ types.Type) bool {
	switch underlying := type_.Underlying().(type) {
	case *types.Slice, *types.Map:
		return true
	case *types.Basic:
		return underlying.Info() & types.IsString != 0
	}
	return false
}

func lengthCheckedBefore(checks []token.Pos, position token.Pos) bool {
	for _, check := range checks {
		if check < position {
			return true
		}
	}
	return false
}

// insideRangeOver reports whether a division is in the body of a range loop
// over its operand that cannot empty the operand: the body neither assigns
// it nor passes it to delete or clear.
func insideRangeOver(info *types.Info, ranges []*ast.RangeStmt, division lengthDivision) bool {
	for _, loop := range ranges {
		if loop.Body.Pos() <= division.node.Pos() &&
			division.node.End() <= loop.Body.End() &&
			types.ExprString(ast.Unparen(loop.X)) == division.key &&
			!mayEmpty(info, loop.Body, division.key) {
			return true
		}
	}
	return false
}

// mayEmpty reports whether a body assigns the expression or passes it to the
// delete or clear builtin.
func mayEmpty(info *types.Info, body *ast.BlockStmt, key string) bool {
	matches := func(expression ast.Expr) bool {
		return types.ExprString(ast.Unparen(expression)) == key
	}
	empties := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.AssignStmt:
				for _, target := range typed.Lhs {
					empties = empties || matches(target)
				}
			case *ast.CallExpr:
				name, ok := ast.Unparen(typed.Fun).(*ast.Ident)
				_, builtin := info.Uses[name].(*types.Builtin)
				empties = empties ||
					ok &&
						builtin &&
						(name.Name == "delete" || name.Name == "clear") &&
						len(typed.Args) > 0 &&
						matches(typed.Args[0])
			}
			return !empties
		},
	)
	return empties
}

func identifierVariable(info *types.Info, expression ast.Expr) *types.Var {
	name, ok := expression.(*ast.Ident)
	if !ok {
		return nil
	}
	variable, _ := info.Uses[name].(*types.Var)
	return variable
}

// filledLiteralVariables returns the local slice variables a function
// defines from a composite literal with at least one element and never assigns or
// takes the address of again, so their length is never zero.
func filledLiteralVariables(info *types.Info, function *ast.FuncDecl) map[*types.Var]bool {
	filled := make(map[*types.Var]bool)
	written := make(map[*types.Var]int)
	define := func(name *ast.Ident, value ast.Expr) {
		variable, _ := info.Defs[name].(*types.Var)
		literal, ok := ast.Unparen(value).(*ast.CompositeLit)
		if variable != nil && ok && len(literal.Elts) > 0 && isSliceType(variable.Type()) {
			filled[variable] = true
			written[variable]--
		}
	}
	write := func(expression ast.Expr) {
		if name, ok := ast.Unparen(expression).(*ast.Ident); ok {
			if variable, _ := info.ObjectOf(name).(*types.Var); variable != nil {
				written[variable]++
			}
		}
	}
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			switch typed := node.(type) {
			case *ast.AssignStmt:
				for index, target := range typed.Lhs {
					write(target)
					if name, ok := target.(*ast.Ident);
						ok && len(typed.Lhs) == len(typed.Rhs) {
						define(name, typed.Rhs[index])
					}
				}
			case *ast.ValueSpec:
				for index, name := range typed.Names {
					write(name)
					if len(typed.Names) == len(typed.Values) {
						define(name, typed.Values[index])
					}
				}
			case *ast.UnaryExpr:
				if typed.Op == token.AND {
					write(typed.X)
				}
			case *ast.RangeStmt:
				if typed.Tok == token.ASSIGN {
					write(typed.Key)
					write(typed.Value)
				}
			}
			return true
		},
	)
	for variable := range filled {
		filled[variable] = written[variable] == 0
	}
	return filled
}

func isSliceType(type_ types.Type) bool {
	_, ok := type_.Underlying().(*types.Slice)
	return ok
}

// emptyStringTest returns s from s == "" or s != "", in either order, when s
// is a variable or field selection, because that test checks len(s) too.
func emptyStringTest(info *types.Info, comparison *ast.BinaryExpr) ast.Expr {
	if comparison.Op != token.EQL && comparison.Op != token.NEQ {
		return nil
	}
	for _, pair := range
		[][2]ast.Expr{{comparison.X, comparison.Y}, {comparison.Y, comparison.X}} {
		value := info.Types[pair[1]].Value
		operand := ast.Unparen(pair[0])
		if value != nil &&
			value.Kind() == constant.String &&
			constant.StringVal(value) == "" &&
			info.Types[operand].Value == nil &&
			plainVariableRoot(info, operand) != nil {
			return operand
		}
	}
	return nil
}
