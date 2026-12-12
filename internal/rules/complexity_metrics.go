package rules

import (
	"fmt"
	"go/ast"
	"go/token"
)

type cyclomaticComplexityRule struct{}

type cognitiveComplexityRule struct{}

// NewCyclomaticComplexityRule constructs the configurable cyclomatic
// complexity rule.
func NewCyclomaticComplexityRule() Rule {
	return cyclomaticComplexityRule{}
}

// NewCognitiveComplexityRule constructs the configurable cognitive
// complexity rule.
func NewCognitiveComplexityRule() Rule {
	return cognitiveComplexityRule{}
}

func (cyclomaticComplexityRule) Metadata() Metadata {
	return Metadata{
		ID: "cyclomatic-complexity",
		Summary: "detects functions with too many independent paths",
		Documentation: "A function's cyclomatic complexity counts its independent paths: one, plus one for each if, for and range loop, each non-default case and select clause, and each && and ||. A high count means many paths to test and to keep in mind when changing the function. The rule is adapted from golangci-lint's gocyclo and cyclop, and reports a function declaration or literal whose complexity exceeds the maximum, 30 by default as in golangci-lint's gocyclo default.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetComplexity},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryComplexity, CategoryMaintainability},
		Options: complexityOptions(30, 1000, "maximum permitted cyclomatic complexity"),
		KnownLimitations: []string{
			"Closures are measured on their own and do not add to their enclosing function, unlike gocyclo, which counts them in the enclosing function.",
			"cyclop's package-average limit is not ported; like gocyclo, the rule does not count default clauses, which cyclop counts, and cyclop defaults to a maximum of 10.",
		},
		Examples: []Example{
			{
				Title: "Split a function with many paths",
				Incorrect: "func route(r Request) Response { if ... { } else if ... { } /* dozens of branches */ }",
				Correct: "func route(r Request) Response { return handlers[r.Kind](r) }",
			},
		},
	}
}

func (cognitiveComplexityRule) Metadata() Metadata {
	return Metadata{
		ID: "cognitive-complexity",
		Summary: "detects functions that are hard to follow",
		Documentation: "Cognitive complexity, as Sonar defines it, measures how hard a function is to follow rather than how many paths it has: each if, else if, else, switch, select, for and range loop, goto and labeled break or continue adds one, nested control flow adds one more per level of nesting, each run of like boolean operators adds one, and a direct recursive call adds one. The rule is adapted from golangci-lint's gocognit, and reports a function declaration or literal whose cognitive complexity exceeds the maximum, 30 by default as in golangci-lint's gocognit default.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetComplexity},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryComplexity, CategoryMaintainability},
		Options: complexityOptions(30, 1000, "maximum permitted cognitive complexity"),
		KnownLimitations: []string{
			"Closures are measured on their own and do not add to their enclosing function, unlike gocognit, which counts them with an extra level of nesting.",
			"Recursion adds one per function, however many self-calls it makes, and is recognized syntactically, as gocognit does: a function's call of its own bare name, or a method's call of its own name on one of its receiver names. Indirect or mutual recursion is not recognized.",
		},
		Examples: []Example{
			{
				Title: "Flatten nested conditions",
				Incorrect: "for _, item := range items { if item.Valid { if item.Ready { process(item) } } }",
				Correct: "for _, item := range items { if !item.Valid || !item.Ready { continue }; process(item) }",
			},
		},
	}
}

func (cyclomaticComplexityRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	return reportComplexityMetric(
		ctx,
		node,
		"cyclomatic-complexity",
		"function has too high a cyclomatic complexity (%d/%d)",
		"split the function, or replace branches with a table or polymorphism",
		func(body *ast.BlockStmt, _ *ast.FuncDecl) int {
			return cyclomaticComplexity(body)
		},
	)
}

func (cognitiveComplexityRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	return reportComplexityMetric(
		ctx,
		node,
		"cognitive-complexity",
		"function has too high a cognitive complexity (%d/%d)",
		"flatten nested conditions with early returns, or extract nested work into functions",
		cognitiveComplexity,
	)
}

// reportComplexityMetric reports a function whose metric exceeds the
// maximum option.
func reportComplexityMetric(
	ctx *Context,
	node ast.Node,
	ruleID string,
	message string,
	help string,
	measure func(*ast.BlockStmt, *ast.FuncDecl) int,
) ([]Finding, error) {
	eligible, err := complexityFileEligible(ctx)
	if err != nil || !eligible {
		return nil, err
	}
	body, namePosition, nameEnd, err := complexityFunction(node)
	if err != nil || body == nil {
		return nil, err
	}
	maximum, found := ctx.IntegerOption(complexityMaximumOption)
	if !found {
		return nil, fmt.Errorf("%s requires the maximum option", ruleID)
	}
	declaration, _ := node.(*ast.FuncDecl)
	value := measure(body, declaration)
	if int64(value) <= maximum {
		return nil, nil
	}
	range_, err := ctx.PositionRange(namePosition, nameEnd)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: ruleID,
			Message: fmt.Sprintf(message, value, maximum),
			Range: range_,
			Help: help,
		},
	}, nil
}

// cyclomaticComplexity counts one plus each decision point in a body,
// outside nested function literals.
func cyclomaticComplexity(body *ast.BlockStmt) int {
	complexity := 1
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.IfStmt, *ast.ForStmt, *ast.RangeStmt:
				complexity++
			case *ast.CaseClause:
				if value.List != nil {
					complexity++
				}
			case *ast.CommClause:
				if value.Comm != nil {
					complexity++
				}
			case *ast.BinaryExpr:
				if value.Op == token.LAND || value.Op == token.LOR {
					complexity++
				}
			}
			return true
		},
	)
	return complexity
}

// cognitiveComplexity computes Sonar's cognitive complexity of a body,
// outside nested function literals; declaration is the declared function,
// for recursion, or nil for a literal.
func cognitiveComplexity(body *ast.BlockStmt, declaration *ast.FuncDecl) int {
	visitor := &cognitiveVisitor{declaration: declaration, counted: make(map[ast.Expr]bool)}
	visitor.statements(body.List, 0)
	if visitor.recursive {
		// Sonar and gocognit count recursion once per function.
		visitor.complexity++
	}
	return visitor.complexity
}

type cognitiveVisitor struct {
	declaration *ast.FuncDecl
	complexity int
	// recursive records whether the function calls itself.
	recursive bool
	counted map[ast.Expr]bool
}

func (v *cognitiveVisitor) statements(statements []ast.Stmt, nesting int) {
	for _, statement := range statements {
		v.statement(statement, nesting)
	}
}

func (v *cognitiveVisitor) statement(statement ast.Stmt, nesting int) {
	switch value := statement.(type) {
	case *ast.IfStmt:
		v.complexity += 1 + nesting
		v.ifChain(value, nesting)
	case *ast.ForStmt:
		v.complexity += 1 + nesting
		v.expressions(nesting, value.Init, value.Cond, value.Post)
		v.statements(value.Body.List, nesting + 1)
	case *ast.RangeStmt:
		v.complexity += 1 + nesting
		v.expressions(nesting, value.Key, value.Value, value.X)
		v.statements(value.Body.List, nesting + 1)
	case *ast.SwitchStmt:
		v.complexity += 1 + nesting
		v.expressions(nesting, value.Init, value.Tag)
		v.clauses(value.Body, nesting + 1)
	case *ast.TypeSwitchStmt:
		v.complexity += 1 + nesting
		v.expressions(nesting, value.Init, value.Assign)
		v.clauses(value.Body, nesting + 1)
	case *ast.SelectStmt:
		v.complexity += 1 + nesting
		v.clauses(value.Body, nesting + 1)
	case *ast.BranchStmt:
		if value.Tok == token.GOTO || value.Label != nil {
			v.complexity++
		}
	case *ast.BlockStmt:
		v.statements(value.List, nesting)
	case *ast.LabeledStmt:
		v.statement(value.Stmt, nesting)
	default:
		v.expressions(nesting, statement)
	}
}

// ifChain walks an if statement and its else-if and else branches, which
// add one each without a nesting increment.
func (v *cognitiveVisitor) ifChain(statement *ast.IfStmt, nesting int) {
	v.expressions(nesting, statement.Init, statement.Cond)
	v.statements(statement.Body.List, nesting + 1)
	switch next := statement.Else.(type) {
	case *ast.IfStmt:
		v.complexity++
		v.ifChain(next, nesting)
	case *ast.BlockStmt:
		v.complexity++
		v.statements(next.List, nesting + 1)
	}
}

func (v *cognitiveVisitor) clauses(body *ast.BlockStmt, nesting int) {
	for _, clause := range body.List {
		switch value := clause.(type) {
		case *ast.CaseClause:
			for _, expression := range value.List {
				v.expressions(nesting, expression)
			}
			v.statements(value.Body, nesting)
		case *ast.CommClause:
			v.expressions(nesting, value.Comm)
			v.statements(value.Body, nesting)
		}
	}
}

// expressions counts boolean operator runs and recursive calls in the
// given nodes, outside nested function literals.
func (v *cognitiveVisitor) expressions(_ int, nodes ...ast.Node) {
	for _, node := range nodes {
		if node == nil {
			continue
		}
		ast.Inspect(
			node,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.BinaryExpr:
					if (value.Op == token.LAND || value.Op == token.LOR) &&
						!v.counted[value] {
						v.complexity += booleanOperatorRuns(
							value,
							v.counted,
						)
					}
				case *ast.CallExpr:
					if recursiveCall(v.declaration, value) {
						v.recursive = true
					}
				}
				return true
			},
		)
	}
}

// booleanOperatorRuns counts the runs of like operators in a flattened
// chain of && and ||, marking every chained expression as counted.
func booleanOperatorRuns(expression *ast.BinaryExpr, counted map[ast.Expr]bool) int {
	operators := make([]token.Token, 0)
	var flatten func(ast.Expr)
	flatten = func(node ast.Expr) {
		binary, _ := ast.Unparen(node).(*ast.BinaryExpr)
		if binary == nil || binary.Op != token.LAND && binary.Op != token.LOR {
			return
		}
		counted[binary] = true
		flatten(binary.X)
		operators = append(operators, binary.Op)
		flatten(binary.Y)
	}
	flatten(expression)
	runs := 0
	for index, operator := range operators {
		if index == 0 || operator != operators[index - 1] {
			runs++
		}
	}
	return runs
}

// recursiveCall reports whether a call calls the declared function itself,
// as gocognit recognizes it without types: a function by its bare name, or
// a method by its name on one of its own receiver names.
func recursiveCall(declaration *ast.FuncDecl, call *ast.CallExpr) bool {
	if declaration == nil {
		return false
	}
	function := ast.Unparen(call.Fun)
	switch value := function.(type) {
	case *ast.IndexExpr:
		function = ast.Unparen(value.X)
	case *ast.IndexListExpr:
		function = ast.Unparen(value.X)
	}
	switch value := function.(type) {
	case *ast.Ident:
		return declaration.Recv == nil && value.Name == declaration.Name.Name
	case *ast.SelectorExpr:
		receiver, _ := ast.Unparen(value.X).(*ast.Ident)
		if declaration.Recv == nil ||
			receiver == nil ||
			value.Sel.Name != declaration.Name.Name {
			return false
		}
		for _, field := range declaration.Recv.List {
			for _, name := range field.Names {
				if name.Name == receiver.Name {
					return true
				}
			}
		}
	}
	return false
}
