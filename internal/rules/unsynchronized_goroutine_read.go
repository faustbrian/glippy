package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
)

const unsynchronizedGoroutineReadID = "unsynchronized-goroutine-read"

type unsynchronizedGoroutineReadRule struct{}

// NewUnsynchronizedGoroutineReadRule constructs the rule for variables the
// spawning function reads before anything could wait for the goroutine that
// writes them.
func NewUnsynchronizedGoroutineReadRule() Rule {
	return unsynchronizedGoroutineReadRule{}
}

func (unsynchronizedGoroutineReadRule) Metadata() Metadata {
	return Metadata{
		ID: unsynchronizedGoroutineReadID,
		Summary: "detects variables read right after starting a goroutine that writes them, with nothing in between that could wait for it",
		Documentation: "A go statement returns at once, so a variable the new goroutine writes and the spawning function reads straight afterwards is a data race: the read may see the old value, the new one, or for multi-word values a torn mix, and the race detector reports it. The rule reports a read of a local variable that a function literal started by a go statement assigns, when the read is in the statements that follow the go statement in the same block and comes before anything that could synchronize with the goroutine: a channel send or receive, a select, a go or defer statement, a block, or a call other than a conversion or the builtins len, cap, min, max, real, imag, complex, append, make, new, copy, delete and clear. A read in the arguments of such a call still races, because arguments are evaluated before the call. Only writes the goroutine makes directly, before its first channel operation, select, or Lock, RLock, Wait, Do, Acquire or atomic Load or CompareAndSwap call, count, and taking a variable's address is not a read. Wait for the goroutine first, with a sync.WaitGroup, a channel, or errgroup, or pass the result back over a channel.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only plain assignments and increments of a variable of the spawning function inside the literal count as writes; writes through pointers, fields and elements do not.",
			"A write that comes after a channel operation, a select, or a Lock, RLock, Wait, Do, Acquire or atomic Load or CompareAndSwap call in the literal, or that sits in a nested function literal, does not count, because it may be ordered after the read.",
			"Taking a variable's address, as in wait(&err), is not a read.",
			"Only the header of an if, for, range, switch or type switch statement that follows the go statement is checked, and the scan stops after it, so reads inside its body are not reported.",
			"A read whose order against a call in the same statement is unspecified by the language, as in compute() + result, is not reported.",
			"No fix is offered because the right way to wait for the goroutine is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Wait for the goroutine before reading",
				Incorrect: "result := 0\ngo func() { result = compute() }()\nreturn result",
				Correct: "result := 0\nvar wait sync.WaitGroup\nwait.Go(func() { result = compute() })\nwait.Wait()\nreturn result",
			},
		},
	}
}

func (unsynchronizedGoroutineReadRule) RunTypes(
	ctx *TypesContext,
	node ast.Node,
) ([]Finding, error) {
	body, err := goroutineFunctionBody(ctx, node, unsynchronizedGoroutineReadID)
	if body == nil {
		return nil, err
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	ast.Inspect(
		body,
		func(current ast.Node) bool {
			var list []ast.Stmt
			switch current := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.BlockStmt:
				list = current.List
			case *ast.CaseClause:
				list = current.Body
			case *ast.CommClause:
				list = current.Body
			}
			for index, statement := range list {
				spawn, ok := statement.(*ast.GoStmt)
				if !ok || failure != nil {
					continue
				}
				literal, ok := ast.Unparen(spawn.Call.Fun).(*ast.FuncLit)
				if !ok {
					continue
				}
				writes := goroutineWrites(info, node, literal)
				if len(writes) == 0 {
					continue
				}
				found, err := racingReads(ctx, writes, list[index + 1:])
				if err != nil {
					failure = err
				}
				findings = append(findings, found...)
			}
			return true
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// goroutineWrites maps each variable of the spawning function that a
// goroutine literal assigns to its first write.
func goroutineWrites(
	info *types.Info,
	function ast.Node,
	literal *ast.FuncLit,
) map[*types.Var]ast.Node {
	writes := make(map[*types.Var]ast.Node)
	record := func(expression ast.Expr, statement ast.Node) {
		identifier, ok := ast.Unparen(expression).(*ast.Ident)
		if !ok {
			return
		}
		variable, ok := info.Uses[identifier].(*types.Var)
		if !ok ||
			variable.Pos() < function.Pos() ||
			variable.Pos() >= function.End() ||
			variable.Pos() >= literal.Pos() && variable.Pos() < literal.End() {
			return
		}
		if _, seen := writes[variable]; !seen {
			writes[variable] = statement
		}
	}
	// A write after a channel operation, a select, or a Lock, RLock, Wait,
	// Do, Acquire or atomic Load or CompareAndSwap call may be ordered by
	// it, so only writes before the first one count. Writes in nested
	// function literals may run at any time and do not count.
	synchronized := false
	ast.Inspect(
		literal.Body,
		func(current ast.Node) bool {
			if synchronized {
				return false
			}
			switch statement := current.(type) {
			case *ast.FuncLit:
				return false
			case *ast.AssignStmt:
				for _, right := range statement.Rhs {
					synchronized = synchronized ||
						containsSynchronization(right)
				}
				if synchronized {
					return false
				}
				for _, left := range statement.Lhs {
					record(left, statement)
				}
			case *ast.IncDecStmt:
				record(statement.X, statement)
			default:
				synchronized = synchronizes(current)
			}
			return !synchronized
		},
	)
	return writes
}

// synchronizes reports whether a node is a channel operation, a select, or
// a call of a Lock, RLock, Wait, Do or Acquire method or of an atomic Load or
// CompareAndSwap function or method.
func synchronizes(node ast.Node) bool {
	switch node := node.(type) {
	case *ast.UnaryExpr:
		return node.Op == token.ARROW
	case *ast.SelectStmt, *ast.SendStmt:
		return true
	case *ast.CallExpr:
		selector, ok := ast.Unparen(node.Fun).(*ast.SelectorExpr)
		if !ok {
			return false
		}
		name := selector.Sel.Name
		switch {
		case name == "Lock",
			name == "RLock",
			name == "Wait",
			name == "Do",
			name == "Acquire":
			return true
		case strings.HasPrefix(name, "Load"), strings.HasPrefix(name, "CompareAndSwap"):
			return true
		}
	}
	return false
}

func containsSynchronization(root ast.Node) bool {
	found := false
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			found = found || synchronizes(node)
			return !found
		},
	)
	return found
}

// racingReads reports reads of written variables in the statements after a
// go statement until one of them could synchronize with the goroutine.
func racingReads(
	ctx *TypesContext,
	writes map[*types.Var]ast.Node,
	following []ast.Stmt,
) ([]Finding, error) {
	info := ctx.Info()
	findings := make([]Finding, 0)
	reported := make(map[*types.Var]bool)
	for _, statement := range following {
		header, last := statementHeader(statement)
		operations := make([]ast.Node, 0)
		reads := make([]*ast.Ident, 0)
		assigned := make(map[*ast.Ident]bool)
		if assignment, ok := statement.(*ast.AssignStmt);
			ok && (assignment.Tok == token.ASSIGN || assignment.Tok == token.DEFINE) {
			for _, left := range assignment.Lhs {
				if identifier, ok := left.(*ast.Ident); ok {
					assigned[identifier] = true
				}
			}
		}
		if send, ok := statement.(*ast.SendStmt); ok {
			operations = append(operations, send)
		}
		for _, part := range header {
			if part == nil {
				continue
			}
			ast.Inspect(
				part,
				func(current ast.Node) bool {
					switch current := current.(type) {
					case *ast.FuncLit:
						return false
					case *ast.CallExpr:
						if !info.Types[current.Fun].IsType() &&
							!quietBuiltinCall(info, current) {
							operations = append(operations, current)
						}
					case *ast.UnaryExpr:
						if current.Op == token.ARROW {
							operations = append(operations, current)
						}
						if identifier, ok := ast.Unparen(
							current.X,
						).(*ast.Ident);
							ok && current.Op == token.AND {
							assigned[identifier] = true
						}
					case *ast.Ident:
						if variable, ok := info.Uses[current].(*types.Var);
							ok &&
								!assigned[current] &&
								writes[variable] != nil {
							reads = append(reads, current)
						}
					}
					return true
				},
			)
		}
		for _, read := range reads {
			variable := info.Uses[read].(*types.Var)
			if reported[variable] || !unorderedBeforeOperations(read, operations) {
				continue
			}
			reported[variable] = true
			range_, err := ctx.Range(read)
			if err != nil {
				return nil, err
			}
			writeRange, err := ctx.Range(writes[variable])
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: unsynchronizedGoroutineReadID,
					Message: fmt.Sprintf(
						"%s is read while the goroutine that writes it may still be running",
						variable.Name(),
					),
					Range: range_,
					Label: "read here without waiting",
					Related: []Related{
						{
							Range: writeRange,
							Message: "goroutine writes it here",
							Label: "goroutine writes it here",
						},
					},
					Help: "wait for the goroutine with a sync.WaitGroup or a channel before reading, or send the result over a channel",
				},
			)
		}
		if last || len(operations) > 0 {
			break
		}
	}
	return findings, nil
}

// unorderedBeforeOperations reports whether a read happens before every
// synchronizing operation of its statement: either the statement has none,
// or the innermost operation around the read contains no other one and no
// operation ends before the read.
func unorderedBeforeOperations(read *ast.Ident, operations []ast.Node) bool {
	var innermost ast.Node
	for _, operation := range operations {
		if operation.End() <= read.Pos() {
			return false
		}
		if operation.Pos() <= read.Pos() &&
			read.End() <= operation.End() &&
			(innermost == nil ||
				innermost.Pos() <= operation.Pos() &&
					operation.End() <= innermost.End()) {
			innermost = operation
		}
	}
	if len(operations) == 0 {
		return true
	}
	if innermost == nil {
		return false
	}
	for _, operation := range operations {
		if operation != innermost &&
			innermost.Pos() <= operation.Pos() &&
			operation.End() <= innermost.End() {
			return false
		}
	}
	return true
}

// statementHeader returns the parts of a statement evaluated before its body,
// and whether the scan must stop after it.
func statementHeader(statement ast.Stmt) ([]ast.Node, bool) {
	switch statement := statement.(type) {
	case *ast.AssignStmt, *ast.ExprStmt, *ast.IncDecStmt, *ast.DeclStmt, *ast.SendStmt:
		return []ast.Node{statement}, false
	case *ast.ReturnStmt:
		return []ast.Node{statement}, true
	case *ast.IfStmt:
		return []ast.Node{statement.Init, statement.Cond}, true
	case *ast.SwitchStmt:
		return []ast.Node{statement.Init, statement.Tag}, true
	case *ast.TypeSwitchStmt:
		return []ast.Node{statement.Init, statement.Assign}, true
	case *ast.ForStmt:
		return []ast.Node{statement.Init, statement.Cond}, true
	case *ast.RangeStmt:
		return []ast.Node{statement.X}, true
	}
	return nil, true
}

// quietBuiltinCall reports whether a call is of a builtin that cannot
// synchronize with another goroutine.
func quietBuiltinCall(info *types.Info, call *ast.CallExpr) bool {
	switch builtinName(info, call) {
	case "len",
		"cap",
		"min",
		"max",
		"real",
		"imag",
		"complex",
		"append",
		"make",
		"new",
		"copy",
		"delete",
		"clear":
		return true
	}
	return false
}
