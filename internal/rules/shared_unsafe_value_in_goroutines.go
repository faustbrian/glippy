package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
)

const sharedUnsafeValueID = "shared-unsafe-value-in-goroutines"

type sharedUnsafeValueRule struct{}

// NewSharedUnsafeValueInGoroutinesRule constructs the rule for values that
// are not safe for concurrent use and that goroutines able to run at the
// same time change without a lock.
func NewSharedUnsafeValueInGoroutinesRule() Rule {
	return sharedUnsafeValueRule{}
}

func (sharedUnsafeValueRule) Metadata() Metadata {
	return Metadata{
		ID: sharedUnsafeValueID,
		Summary: "detects maps, builders, buffers and random sources that concurrent goroutines change without a lock",
		Documentation: "strings.Builder, bytes.Buffer, math/rand.Rand and Go maps are not safe for concurrent use: two goroutines that change one at the same time corrupt it, and a map write that races with any other access can crash the program with a fatal error. The rule reports a change to such a variable inside a function literal started by a go statement when that goroutine can run more than once at a time, because the go statement is inside a loop and the variable is declared outside it, or when another go statement's literal in the same function also uses the variable, and the literal calls no Lock or RLock method. A change is a map assignment, increment, delete or clear, a call of any method of a random source, a call of a builder or buffer method other than String, Bytes, Len, Cap, Available and AvailableBuffer, or passing a builder, buffer or random source, or its address, to a function; passing a map to a function does not count, because most callees only read it. Named map types count as maps. The fix is a mutex, a value per goroutine, or a channel that collects results. Code that synchronizes the goroutines another way, such as a channel handoff that runs them one at a time, is correct and is why this is a restriction rule.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl, NodeFuncLit},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only local variables and parameters of the function that contains the go statement are tracked; package variables and fields are not.",
			"Only a go statement that starts a function literal is checked; go f(buffer) and go buffer.WriteString(s) are not.",
			"A Lock or RLock call anywhere in the literal, on any value, counts as protection.",
			"Two go statements in different branches of an if or switch count as two goroutines even when only one of them can run.",
			"Uses by the spawning function itself, outside any goroutine, are not checked.",
			"No fix is offered because the right synchronization is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Lock the shared builder",
				Incorrect: "var builder strings.Builder\nfor _, item := range items {\n\tgo func() { builder.WriteString(item) }()\n}",
				Correct: "var builder strings.Builder\nvar mutex sync.Mutex\nfor _, item := range items {\n\tgo func() {\n\t\tmutex.Lock()\n\t\tdefer mutex.Unlock()\n\t\tbuilder.WriteString(item)\n\t}()\n}",
			},
		},
	}
}

// goroutineSite is one go statement that starts a function literal, with the
// innermost loop of the spawning function around it.
type goroutineSite struct {
	statement *ast.GoStmt
	literal *ast.FuncLit
	loop ast.Node
}

// spawnedLiterals lists the go statements of a function body that start a
// function literal, without entering nested function literals.
func spawnedLiterals(body *ast.BlockStmt) []goroutineSite {
	sites := make([]goroutineSite, 0)
	var walk func(node ast.Node, loop ast.Node)
	walk = func(node ast.Node, loop ast.Node) {
		ast.Inspect(
			node,
			func(child ast.Node) bool {
				switch child := child.(type) {
				case *ast.FuncLit:
					return false
				case *ast.GoStmt:
					if literal, ok := ast.Unparen(
						child.Call.Fun,
					).(*ast.FuncLit);
						ok {
						sites = append(
							sites,
							goroutineSite{
								statement: child,
								literal: literal,
								loop: loop,
							},
						)
					}
					for _, argument := range child.Call.Args {
						walk(argument, loop)
					}
					return false
				case *ast.ForStmt:
					if child != node {
						walk(child.Body, child)
						return false
					}
				case *ast.RangeStmt:
					if child != node {
						walk(child.Body, child)
						return false
					}
				}
				return true
			},
		)
	}
	walk(body, nil)
	return sites
}

type unsafeValueUse struct {
	site int
	node ast.Node
	changes bool
}

func (sharedUnsafeValueRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	body, err := goroutineFunctionBody(ctx, node, sharedUnsafeValueID)
	if body == nil {
		return nil, err
	}
	info := ctx.Info()
	sites := spawnedLiterals(body)
	uses := make(map[*types.Var][]unsafeValueUse)
	order := make([]*types.Var, 0)
	for index, site := range sites {
		if literalCallsLock(site.literal) {
			continue
		}
		seen := make(map[*types.Var]bool)
		inspectWithStack(
			site.literal.Body,
			func(current ast.Node, stack []ast.Node) {
				identifier, ok := current.(*ast.Ident)
				if !ok {
					return
				}
				variable, ok := info.Uses[identifier].(*types.Var)
				if !ok ||
					variable.Pos() < node.Pos() ||
					variable.Pos() >= node.End() ||
					variable.Pos() >= site.literal.Pos() &&
						variable.Pos() < site.literal.End() {
					return
				}
				kind := unsafeValueKind(variable.Type())
				if kind == "" {
					return
				}
				use, changes := unsafeValueChange(info, kind, identifier, stack)
				if !changes && seen[variable] {
					return
				}
				if _, tracked := uses[variable]; !tracked {
					order = append(order, variable)
				}
				uses[variable] = append(
					uses[variable],
					unsafeValueUse{site: index, node: use, changes: changes},
				)
				seen[variable] = true
			},
		)
	}
	findings := make([]Finding, 0)
	for _, variable := range order {
		reported := make(map[int]bool)
		for _, use := range uses[variable] {
			if !use.changes || reported[use.site] {
				continue
			}
			site := sites[use.site]
			var related ast.Node
			label := ""
			if site.loop != nil &&
				(variable.Pos() < site.loop.Pos() ||
					variable.Pos() >= site.loop.End()) {
				related, label = site.statement, "goroutine started in a loop"
			} else {
				for _, other := range uses[variable] {
					if other.site != use.site {
						related, label = other.node, "another goroutine uses it"
						break
					}
				}
			}
			if related == nil {
				continue
			}
			reported[use.site] = true
			finding, err := sharedUnsafeValueFinding(
				ctx,
				variable,
				use.node,
				related,
				label,
			)
			if err != nil {
				return nil, err
			}
			findings = append(findings, finding)
		}
	}
	sort.SliceStable(
		findings,
		func(left, right int) bool {
			return findings[left].Range.Start < findings[right].Range.Start
		},
	)
	return findings, nil
}

func sharedUnsafeValueFinding(
	ctx *TypesContext,
	variable *types.Var,
	use ast.Node,
	related ast.Node,
	label string,
) (Finding, error) {
	range_, err := ctx.Range(use)
	if err != nil {
		return Finding{}, err
	}
	relatedStart, relatedEnd := related.Pos(), related.End()
	if statement, ok := related.(*ast.GoStmt); ok {
		relatedEnd = statement.Go + token.Pos(len("go"))
	}
	relatedRange, err := ctx.PositionRange(relatedStart, relatedEnd)
	if err != nil {
		return Finding{}, err
	}
	name := "map"
	if _, isMap := variable.Type().Underlying().(*types.Map); !isMap {
		name = types.TypeString(
			dereference(variable.Type()),
			func(pkg *types.Package) string {
				return pkg.Name()
			},
		)
	}
	return Finding{
		MessageKey: sharedUnsafeValueID,
		Message: fmt.Sprintf(
			"%s %s is used by goroutines that can run at the same time, with no lock",
			name,
			variable.Name(),
		),
		Range: range_,
		Label: "changed here without a lock",
		Related: []Related{{Range: relatedRange, Message: label, Label: label}},
		Help: "guard it with a mutex, give each goroutine its own value, or collect results over a channel",
	}, nil
}

func dereference(typ types.Type) types.Type {
	if pointer, ok := typ.(*types.Pointer); ok {
		return pointer.Elem()
	}
	return typ
}

// unsafeValueKind classifies a type that is not safe for concurrent use:
// "map", "random" or "builder", or "" for any other type.
func unsafeValueKind(typ types.Type) string {
	if _, ok := typ.Underlying().(*types.Map); ok {
		return "map"
	}
	named, ok := dereference(typ).(*types.Named)
	if !ok || named.Obj().Pkg() == nil {
		return ""
	}
	switch named.Obj().Pkg().Path() + "." + named.Obj().Name() {
	case "math/rand.Rand", "math/rand/v2.Rand":
		return "random"
	case "strings.Builder", "bytes.Buffer":
		return "builder"
	}
	return ""
}

// unsafeValueChange reports the node to report and whether one use of a
// tracked variable changes it.
func unsafeValueChange(
	info *types.Info,
	kind string,
	identifier *ast.Ident,
	stack []ast.Node,
) (ast.Node, bool) {
	// An identifier is never a direct child of the literal's body, so it
	// always has at least two ancestors.
	parent := func(depth int) ast.Node {
		return stack[len(stack) - 1 - depth]
	}
	child := ast.Node(identifier)
	if unary, ok := parent(0).(*ast.UnaryExpr); ok && unary.Op == token.AND {
		child = unary
	}
	if kind == "map" {
		switch first := parent(0).(type) {
		case *ast.IndexExpr:
			switch statement := parent(1).(type) {
			case *ast.AssignStmt:
				for _, left := range statement.Lhs {
					if left == first {
						return statement, true
					}
				}
			case *ast.IncDecStmt:
				return statement, true
			}
		case *ast.CallExpr:
			if name := builtinName(info, first);
				(name == "delete" || name == "clear") &&
					len(first.Args) > 0 &&
					first.Args[0] == identifier {
				return first, true
			}
		}
		return identifier, false
	}
	if selector, ok := parent(0).(*ast.SelectorExpr); ok && selector.X == identifier {
		call, ok := parent(1).(*ast.CallExpr)
		if !ok || call.Fun != selector {
			return identifier, false
		}
		switch selector.Sel.Name {
		case "String", "Bytes", "Len", "Cap", "Available", "AvailableBuffer":
			return call, kind == "random"
		}
		return call, true
	}
	depth := 0
	if child != identifier {
		depth = 1
	}
	if call, ok := parent(depth).(*ast.CallExpr); ok && builtinName(info, call) == "" {
		for _, argument := range call.Args {
			if argument == child {
				return call, true
			}
		}
	}
	return identifier, false
}

func builtinName(info *types.Info, call *ast.CallExpr) string {
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	if !ok {
		return ""
	}
	if builtin, ok := info.Uses[identifier].(*types.Builtin); ok {
		return builtin.Name()
	}
	return ""
}

// literalCallsLock reports whether a function literal calls a Lock or RLock
// method on any value.
func literalCallsLock(literal *ast.FuncLit) bool {
	found := false
	ast.Inspect(
		literal.Body,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr);
					ok &&
						(selector.Sel.Name == "Lock" ||
							selector.Sel.Name == "RLock") {
					found = true
				}
			}
			return !found
		},
	)
	return found
}

// inspectWithStack visits every node under root with the stack of its
// ancestors below root, outermost first.
func inspectWithStack(root ast.Node, visit func(node ast.Node, stack []ast.Node)) {
	stack := make([]ast.Node, 0, 16)
	ast.Inspect(
		root,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			visit(node, stack)
			stack = append(stack, node)
			return true
		},
	)
}

// goroutineFunctionBody returns the body of the function a goroutine rule
// visits, nil with no error for a declaration without a body, and an error
// for a missing context or another node.
func goroutineFunctionBody(ctx *TypesContext, node ast.Node, id string) (*ast.BlockStmt, error) {
	body, _ := functionBody(node)
	_, declaration := node.(*ast.FuncDecl)
	if ctx == nil || ctx.Info() == nil || body == nil && !declaration {
		return nil, fmt.Errorf("%s requires a function and type information", id)
	}
	return body, nil
}
