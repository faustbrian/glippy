package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"maps"
	"slices"

	"golang.org/x/tools/go/cfg"
)

type swallowedErrorRule struct{}

// NewSwallowedErrorRule constructs the rule for error branches that return a
// nil error.
func NewSwallowedErrorRule() Rule {
	return swallowedErrorRule{}
}

func (swallowedErrorRule) Metadata() Metadata {
	return Metadata{
		ID: "swallowed-error",
		Summary: "detects returns of a nil error from the branch that found an error",
		Documentation: "if err != nil { return nil } checks for a failure and then reports success: the caller never learns that the operation failed, and the error is gone; when that is a mistake, the branch meant to return err. The rule also reports the mirror image, return err in a branch where err == nil holds, which returns success while reading as if it returned the error. A path that mentions the error after the check, such as by logging it, comparing it or wrapping it, or a condition that examines it beside the nil check, as in err != nil && errors.Is(err, sql.ErrNoRows), is taken to have handled it and is not reported. Most branches that return nil do so on purpose: a parse failure that becomes a false result, a denied outcome or a context that ended. The rule is therefore opt-in, for code bases that want every such branch to say why with a suppression. The rule follows the shared control-flow graph, as golangci-lint's nilerr follows SSA: an error variable is known to be non-nil or nil on the edge where an if, for or untagged switch condition says so, also as one conjunct of &&, as in err != nil && retry, or, on an explicit else, one disjunct of ||, and stays so until the path mentions or writes it. A return of nil reached only while some error is known non-nil and unmentioned is reported, named after the latest such check; a return of the error itself where it is known nil is reported unless its address is taken or a function literal assigns it. Only the function's own variables are tracked.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"errors.Is checks and tagged switch statements do not establish that an error is non-nil.",
			"Only returns whose error result is written out are checked; a bare return of named results is not.",
			"A path counts as handling the error when it mentions the variable anywhere, even in a call that ignores it.",
		},
		Examples: []Example{
			{
				Title: "Return the error the branch found",
				Incorrect: "if err != nil {\n\treturn nil\n}",
				Correct: "if err != nil {\n\treturn err\n}",
			},
		},
	}
}

// errorFact is what one path knows about an error variable: that it is
// non-nil and not yet mentioned since check, or that it is nil.
type errorFact struct {
	nonNil bool
	check token.Pos
}

func (swallowedErrorRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Graph() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("swallowed-error requires a complete control-flow context")
	}
	info := ctx.Info()
	var signature *types.Signature
	switch function := ctx.Function().(type) {
	case *ast.FuncDecl:
		if object := info.Defs[function.Name]; object != nil {
			signature, _ = object.Type().(*types.Signature)
		}
	case *ast.FuncLit:
		signature, _ = info.TypeOf(function).(*types.Signature)
	}
	if signature == nil ||
		signature.Results().Len() == 0 ||
		!isBuiltinErrorType(signature.Results().At(signature.Results().Len() - 1).Type()) {
		return nil, nil
	}
	results := signature.Results().Len()
	escaped := swallowedEscapes(info, ctx.Body())
	facts := errorFactsAtEntry(info, ctx.Graph(), ctx.Function())
	var findings []Finding
	for _, block := range ctx.Graph().Blocks {
		if !block.Live {
			continue
		}
		state := maps.Clone(facts[block])
		for _, node := range block.Nodes {
			returned, ok := node.(*ast.ReturnStmt)
			if !ok || len(returned.Results) != results {
				applyErrorFacts(info, node, state)
				continue
			}
			message, help := swallowedReturn(
				info,
				returned.Results[results - 1],
				state,
				escaped,
			)
			if message == "" {
				continue
			}
			range_, err := ctx.Range(returned)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "swallowed-error",
					Message: message,
					Range: range_,
					Help: help,
				},
			)
		}
	}
	slices.SortFunc(
		findings,
		func(left, right Finding) int {
			return left.Range.Start - right.Range.Start
		},
	)
	return findings, nil
}

// swallowedReturn returns the message and help for a return whose error
// result is nil while an error is known non-nil, or is an error known nil.
func swallowedReturn(
	info *types.Info,
	result ast.Expr,
	state map[types.Object]errorFact,
	escaped map[types.Object]bool,
) (string, string) {
	if isNilLiteral(info, result) {
		var checked types.Object
		for object, fact := range state {
			if fact.nonNil && (checked == nil || fact.check > state[checked].check) {
				checked = object
			}
		}
		if checked == nil {
			return "", ""
		}
		return "returns a nil error from the branch where " +
			checked.Name() +
			" != nil", "return " +
			checked.Name() +
			", or handle it and say why it is dropped"
	}
	identifier, isIdent := ast.Unparen(result).(*ast.Ident)
	if !isIdent {
		return "", ""
	}
	variable := info.Uses[identifier]
	fact, known := state[variable]
	if !known || fact.nonNil || escaped[variable] {
		return "", ""
	}
	return "returns " +
		variable.Name() +
		" from the branch where it is nil", "return nil, or return the error this branch meant to report"
}

// applyErrorFacts updates state for one graph node: a mention of a non-nil
// error handles it, and a write forgets anything known about a variable.
func applyErrorFacts(info *types.Info, node ast.Node, state map[types.Object]errorFact) {
	for object, fact := range state {
		if (fact.nonNil && mentionsObject(info, node, object)) ||
			assignsObject(info, node, object) {
			delete(state, object)
		}
	}
	ast.Inspect(
		node,
		func(inner ast.Node) bool {
			if spec, ok := inner.(*ast.ValueSpec); ok {
				for _, name := range spec.Names {
					delete(state, info.Defs[name])
				}
			}
			return true
		},
	)
}

// errorFactsAtEntry computes, for each block, the facts that hold on every
// path into it.
func errorFactsAtEntry(
	info *types.Info,
	graph *cfg.CFG,
	function ast.Node,
) map[*cfg.Block]map[types.Object]errorFact {
	// The builder always creates the entry block, even for an empty body.
	taggedCases := make(map[ast.Expr]bool)
	ast.Inspect(
		function,
		func(node ast.Node) bool {
			if statement, ok := node.(*ast.SwitchStmt); ok && statement.Tag != nil {
				for _, clause := range statement.Body.List {
					for _, expression := range clause.(*ast.CaseClause).List {
						taggedCases[expression] = true
					}
				}
			}
			return true
		},
	)
	entry := map[*cfg.Block]map[types.Object]errorFact{graph.Blocks[0]: {}}
	work := []*cfg.Block{graph.Blocks[0]}
	for len(work) > 0 {
		block := work[len(work) - 1]
		work = work[:len(work) - 1]
		out := maps.Clone(entry[block])
		killRangeAssignments(info, block, out)
		for _, node := range block.Nodes {
			applyErrorFacts(info, node, out)
		}
		for index, successor := range block.Succs {
			edge := maps.Clone(out)
			for object, nonNil := range
				errorFactsOnEdge(info, block, index, taggedCases) {
				if object.Pos() >= function.Pos() && object.Pos() < function.End() {
					edge[object] = errorFact{
						nonNil: nonNil,
						check: block.Nodes[len(block.Nodes) - 1].Pos(),
					}
				}
			}
			current, seen := entry[successor]
			merged := edge
			if seen {
				merged = make(map[types.Object]errorFact)
				for object, fact := range current {
					other, both := edge[object]
					if both && other.nonNil == fact.nonNil {
						merged[object] = errorFact{
							nonNil: fact.nonNil,
							check: max(fact.check, other.check),
						}
					}
				}
				if maps.Equal(merged, current) {
					continue
				}
			}
			entry[successor] = merged
			work = append(work, successor)
		}
	}
	return entry
}

// killRangeAssignments forgets the key and value that a range loop assigns
// with = on entry to its body block, where the builder leaves no node.
func killRangeAssignments(info *types.Info, block *cfg.Block, state map[types.Object]errorFact) {
	loop, ok := block.Stmt.(*ast.RangeStmt)
	if !ok || block.Kind != cfg.KindRangeBody || loop.Tok != token.ASSIGN {
		return
	}
	for _, target := range []ast.Expr{loop.Key, loop.Value} {
		if identifier, isIdent := ast.Unparen(target).(*ast.Ident); isIdent {
			delete(state, info.Uses[identifier])
		}
	}
}

// errorFactsOnEdge returns what a branching block's condition establishes on
// one successor: on the true edge every conjunct of an && chain holds, and on
// an explicit else edge every disjunct of an || chain fails. Only the
// conditions of if, for and untagged switch statements count.
func errorFactsOnEdge(
	info *types.Info,
	block *cfg.Block,
	successor int,
	taggedCases map[ast.Expr]bool,
) map[types.Object]bool {
	if len(block.Succs) != 2 ||
		len(block.Nodes) == 0 ||
		!slices.Contains(
			[]cfg.BlockKind{cfg.KindIfThen, cfg.KindForBody, cfg.KindSwitchCaseBody},
			block.Succs[0].Kind,
		) {
		return nil
	}
	// The builder ends a branching block with its condition expression.
	condition, _ := block.Nodes[len(block.Nodes) - 1].(ast.Expr)
	if taggedCases[condition] {
		// A tagged switch compares the case with its tag, not with true.
		return nil
	}
	chain := token.LAND
	if successor == 1 {
		chain = token.LOR
	}
	facts := make(map[types.Object]bool)
	operands := chainOperands(condition, chain)
	for index, operand := range operands {
		comparison, ok := ast.Unparen(operand).(*ast.BinaryExpr)
		if !ok || (comparison.Op != token.NEQ && comparison.Op != token.EQL) {
			continue
		}
		compared := comparison.X
		if isNilLiteral(info, compared) {
			compared = comparison.Y
		} else if !isNilLiteral(info, comparison.Y) {
			continue
		}
		identifier, isIdent := ast.Unparen(compared).(*ast.Ident)
		if !isIdent {
			continue
		}
		variable, isVar := info.Uses[identifier].(*types.Var)
		if !isVar || !isBuiltinErrorType(variable.Type()) {
			continue
		}
		// Another operand that examines the error, as in
		// err != nil && errors.Is(err, sql.ErrNoRows), handles it.
		examined := false
		for other, sibling := range operands {
			examined = examined ||
				(other != index && mentionsObject(info, sibling, variable))
		}
		if examined {
			continue
		}
		// The comparison holds on the true edge and fails on the false one.
		// As in nilerr, the false edge counts only for an explicit else, so
		// code after if err != nil { ... } is not read as the nil branch.
		holds := successor == 0
		if !holds && block.Succs[1].Kind != cfg.KindIfElse {
			continue
		}
		facts[variable] = (comparison.Op == token.NEQ) == holds
	}
	return facts
}

// chainOperands flattens a chain of one logical operator.
func chainOperands(expression ast.Expr, operator token.Token) []ast.Expr {
	binary, ok := ast.Unparen(expression).(*ast.BinaryExpr)
	if !ok || binary.Op != operator {
		return []ast.Expr{expression}
	}
	return append(chainOperands(binary.X, operator), chainOperands(binary.Y, operator)...)
}

// swallowedEscapes lists the variables whose address is taken in body or
// that a function literal assigns; a pointer or a closure may make them
// non-nil after a nil check.
func swallowedEscapes(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	escaped := make(map[types.Object]bool)
	mark := func(target ast.Expr) {
		if identifier, isIdent := ast.Unparen(target).(*ast.Ident); isIdent {
			escaped[info.Uses[identifier]] = true
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.UnaryExpr:
				if node.Op == token.AND {
					mark(node.X)
				}
			case *ast.FuncLit:
				ast.Inspect(
					node.Body,
					func(inner ast.Node) bool {
						switch inner := inner.(type) {
						case *ast.AssignStmt:
							for _, target := range inner.Lhs {
								mark(target)
							}
						case *ast.RangeStmt:
							mark(inner.Key)
							mark(inner.Value)
						}
						return true
					},
				)
			}
			return true
		},
	)
	return escaped
}

func isNilLiteral(info *types.Info, expression ast.Expr) bool {
	return info.Types[ast.Unparen(expression)].IsNil()
}

func mentionsObject(info *types.Info, root ast.Node, object types.Object) bool {
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == object {
				found = true
			}
			return !found
		},
	)
	return found
}

func assignsObject(info *types.Info, root ast.Node, object types.Object) bool {
	refers := func(expression ast.Expr) bool {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		return ok && info.Uses[identifier] == object
	}
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					found = found || refers(target)
				}
			case *ast.RangeStmt:
				found = found ||
					(node.Key != nil && refers(node.Key)) ||
					(node.Value != nil && refers(node.Value))
			case *ast.UnaryExpr:
				found = found || (node.Op == token.AND && refers(node.X))
			}
			return !found
		},
	)
	return found
}
