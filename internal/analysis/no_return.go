package analysis

import (
	"context"
	"go/ast"
	"go/types"
	"slices"

	"golang.org/x/tools/go/cfg"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/types/typeutil"
)

type noReturnDefinition struct {
	body *ast.BlockStmt
	info *types.Info
	graph *cfg.CFG
	noReturn bool
	testingSkip bool
	testingFailure bool
	// processExit marks a function whose every path ends the process.
	processExit bool
	// variant marks a definition of a build-variant file, whose facts
	// are not exported.
	variant bool
	// callers holds the definitions whose graphs asked about this one.
	callers []*noReturnDefinition
}

// noReturnAnalysis decides which loaded functions never return, and which
// of those only skip or fail a test or only exit the process. Each answer
// is the least fixed point over every loaded definition: a function never
// returns only when that follows without assuming it of any function in a
// cycle with it. So the answer does not depend on which function is asked
// about first or on the order of declarations; it still depends on which
// packages are loaded with their syntax.
type noReturnAnalysis struct {
	ctx context.Context
	definitions map[*types.Func]*noReturnDefinition
	ordered []*noReturnDefinition
	panicObject types.Object
	effects *nativeEffectFacts
	resolved bool
	// current is the definition whose graph is being built, which records
	// itself as a caller of every definition it asks about.
	current *noReturnDefinition
}

func newNoReturnAnalysis(
	ctx context.Context,
	packages_ []*packages.Package,
	effects *nativeEffectFacts,
) *noReturnAnalysis {
	analysis := &noReturnAnalysis{
		ctx: ctx,
		definitions: make(map[*types.Func]*noReturnDefinition),
		ordered: make([]*noReturnDefinition, 0),
		panicObject: types.Universe.Lookup("panic"),
		effects: effects,
	}
	// A build variant's sibling may return on another target.
	variants := effects.variantUses(packages_)
	for _, pkg := range packages_ {
		if ctx.Err() != nil {
			break
		}
		if pkg == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		for _, file := range pkg.Syntax {
			if ctx.Err() != nil {
				break
			}
			for _, declaration := range file.Decls {
				if ctx.Err() != nil {
					break
				}
				function, ok := declaration.(*ast.FuncDecl)
				if !ok || function.Body == nil {
					continue
				}
				object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func)
				if object == nil || variants[object] == variantWithheld {
					continue
				}
				definition := &noReturnDefinition{
					body: function.Body,
					info: pkg.TypesInfo,
					variant: variants[object] == variantLocal,
				}
				analysis.definitions[object] = definition
				analysis.ordered = append(analysis.ordered, definition)
			}
		}
	}
	return analysis
}

func (a *noReturnAnalysis) buildAll() {
	a.resolve()
}

// resolve computes every definition's answers. Each starts out returning;
// a definition is rebuilt whenever a function it calls turns out never to
// return, until nothing changes. Answers only ever change from returning
// to never returning, so the result is the same in any order.
func (a *noReturnAnalysis) resolve() {
	if a.resolved {
		return
	}
	a.resolved = true
	a.fixpoint(
		a.ordered,
		func(definition *noReturnDefinition) bool {
			definition.graph = cfg.New(definition.body, a.mayReturn(definition.info))
			return definition.graph.NoReturn()
		},
		func(definition *noReturnDefinition) *bool {
			return &definition.noReturn
		},
	)
	// Only a function that never returns can be one that skips or fails a
	// test, and its graph is final now.
	terminating := make([]*noReturnDefinition, 0)
	for _, definition := range a.ordered {
		definition.callers = nil
		if definition.noReturn {
			terminating = append(terminating, definition)
		}
	}
	a.fixpoint(
		terminating,
		func(definition *noReturnDefinition) bool {
			return a.terminalCallsAll(definition, a.testingSkip)
		},
		func(definition *noReturnDefinition) *bool {
			return &definition.testingSkip
		},
	)
	for _, definition := range a.ordered {
		definition.callers = nil
	}
	a.fixpoint(
		terminating,
		func(definition *noReturnDefinition) bool {
			return a.terminalCallsAll(definition, a.testingFailure)
		},
		func(definition *noReturnDefinition) *bool {
			return &definition.testingFailure
		},
	)
	for _, definition := range a.ordered {
		definition.callers = nil
	}
	// A function that may serve forever on some path leaves the value to
	// code that still runs, so a process exit must end every path.
	a.fixpoint(
		terminating,
		func(definition *noReturnDefinition) bool {
			return everyPathEnds(definition.graph) &&
				a.terminalCallsAll(definition, a.processExit)
		},
		func(definition *noReturnDefinition) *bool {
			return &definition.processExit
		},
	)
	for _, definition := range a.ordered {
		definition.callers = nil
	}
}

// everyPathEnds reports whether every live block of graph reaches a block
// without successors, so no path loops forever.
func everyPathEnds(graph *cfg.CFG) bool {
	predecessors := make(map[*cfg.Block][]*cfg.Block)
	reached := make(map[*cfg.Block]bool)
	pending := make([]*cfg.Block, 0)
	live := 0
	for _, block := range graph.Blocks {
		if !block.Live {
			continue
		}
		live++
		for _, successor := range block.Succs {
			predecessors[successor] = append(predecessors[successor], block)
		}
		if len(block.Succs) == 0 {
			reached[block] = true
			pending = append(pending, block)
		}
	}
	for len(pending) != 0 {
		block := pending[len(pending) - 1]
		pending = pending[:len(pending) - 1]
		for _, predecessor := range predecessors[block] {
			if !reached[predecessor] {
				reached[predecessor] = true
				pending = append(pending, predecessor)
			}
		}
	}
	return len(reached) == live
}

// fixpoint computes a monotone property of the given definitions: each is
// evaluated once, and again whenever a definition it asked about gains the
// property.
func (a *noReturnAnalysis) fixpoint(
	definitions []*noReturnDefinition,
	evaluate func(*noReturnDefinition) bool,
	property func(*noReturnDefinition) *bool,
) {
	queue := slices.Clone(definitions)
	queued := make(map[*noReturnDefinition]bool, len(queue))
	for _, definition := range queue {
		queued[definition] = true
	}
	for len(queue) > 0 && a.ctx.Err() == nil {
		definition := queue[0]
		queue = queue[1:]
		queued[definition] = false
		a.current = definition
		holds := evaluate(definition)
		a.current = nil
		if !holds || *property(definition) {
			continue
		}
		*property(definition) = true
		for _, caller := range definition.callers {
			if !queued[caller] {
				queued[caller] = true
				queue = append(queue, caller)
			}
		}
	}
}

// terminalCallsAll reports whether every live block that ends the
// definition's graph ends in a call the predicate accepts.
func (a *noReturnAnalysis) terminalCallsAll(
	definition *noReturnDefinition,
	accepts func(*types.Func) bool,
) bool {
	saw := false
	for _, block := range definition.graph.Blocks {
		if !block.Live || len(block.Succs) != 0 {
			continue
		}
		callee := staticCallee(definition.info, terminalCall(block))
		if callee == nil || !accepts(callee) {
			return false
		}
		saw = true
	}
	return saw
}

// lookup returns a loaded function's definition, resolving every answer
// first, or, while answers are being resolved, records the definition
// being built as its caller.
func (a *noReturnAnalysis) lookup(function *types.Func) *noReturnDefinition {
	definition := a.definitions[function]
	if definition == nil {
		return nil
	}
	if a.current != nil {
		// Every call recorded during one evaluation comes from the same
		// definition, so it is the last caller when it is already listed.
		last := len(definition.callers) - 1
		if last < 0 || definition.callers[last] != a.current {
			definition.callers = append(definition.callers, a.current)
		}
		return definition
	}
	a.resolve()
	return definition
}

func (a *noReturnAnalysis) graphFor(
	function ast.Node,
	body *ast.BlockStmt,
	info *types.Info,
) *cfg.CFG {
	if declaration, ok := function.(*ast.FuncDecl); ok && info != nil {
		object, _ := info.Defs[declaration.Name].(*types.Func)
		if definition := a.definitions[object]; definition != nil {
			a.resolve()
			if definition.graph != nil {
				return definition.graph
			}
		}
	}
	return cfg.New(body, a.mayReturn(info))
}

func (a *noReturnAnalysis) noReturn(function *types.Func) bool {
	if isAuthoritativeNoReturn(function) {
		return true
	}
	if a.effects.noReturn(function) {
		return true
	}
	definition := a.lookup(function)
	return definition != nil && definition.noReturn
}

func (a *noReturnAnalysis) predicate() func(*types.Func) bool {
	a.resolve()
	noReturns := make(map[*types.Func]bool)
	for function, definition := range a.definitions {
		if definition.noReturn {
			noReturns[function] = true
		}
	}
	return func(function *types.Func) bool {
		return noReturns[function] ||
			isAuthoritativeNoReturn(function) ||
			a.effects.noReturn(function)
	}
}

func isAuthoritativeNoReturn(function *types.Func) bool {
	if function == nil || function.Pkg() == nil {
		return false
	}
	if isAuthoritativeTestingSkip(function) || isAuthoritativeTestingFailure(function) {
		return true
	}
	signature, _ := function.Type().(*types.Signature)
	receiver := signature != nil && signature.Recv() != nil
	switch function.Pkg().Path() {
	case "os":
		return !receiver && function.Name() == "Exit"
	case "runtime":
		return !receiver && function.Name() == "Goexit"
	case "syscall":
		return !receiver && function.Name() == "Exit"
	case "log":
		switch function.Name() {
		case "Fatal", "Fatalf", "Fatalln", "Panic", "Panicf", "Panicln":
			return true
		}
	}
	return false
}

// isAuthoritativeProcessExit reports whether function ends the process:
// os.Exit, syscall.Exit, or a log.Fatal function or *log.Logger method.
// runtime.Goexit, the testing stops and log.Panic leave code running.
func isAuthoritativeProcessExit(function *types.Func) bool {
	if function == nil || function.Pkg() == nil {
		return false
	}
	receiver := function.Signature().Recv() != nil
	switch function.Pkg().Path() {
	case "os", "syscall":
		return !receiver && function.Name() == "Exit"
	case "log":
		switch function.Name() {
		case "Fatal", "Fatalf", "Fatalln":
			return true
		}
	}
	return false
}

func isAuthoritativeTestingFailure(function *types.Func) bool {
	if function == nil || function.Pkg() == nil {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "testing":
		if signature.Recv() == nil {
			return false
		}
		switch function.Name() {
		case "FailNow", "Fatal", "Fatalf":
			return true
		}
	case "github.com/onsi/ginkgo", "github.com/onsi/ginkgo/v2":
		return function.Name() == "Fail" && exactGinkgoTerminationSignature(signature)
	}
	return false
}

func isAuthoritativeTestingSkip(function *types.Func) bool {
	if function == nil || function.Pkg() == nil {
		return false
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil {
		return false
	}
	switch function.Pkg().Path() {
	case "testing":
		if signature.Recv() == nil {
			return false
		}
		switch function.Name() {
		case "SkipNow", "Skip", "Skipf":
			return true
		}
	case "github.com/onsi/ginkgo", "github.com/onsi/ginkgo/v2":
		return function.Name() == "Skip" && exactGinkgoTerminationSignature(signature)
	}
	return false
}

func exactGinkgoTerminationSignature(signature *types.Signature) bool {
	if signature == nil ||
		signature.Recv() != nil ||
		!signature.Variadic() ||
		signature.Params() == nil ||
		signature.Params().Len() != 2 ||
		(signature.Results() != nil && signature.Results().Len() != 0) {
		return false
	}
	return types.Identical(signature.Params().At(0).Type(), types.Typ[types.String]) &&
		types.Identical(
			signature.Params().At(1).Type(),
			types.NewSlice(types.Typ[types.Int]),
		)
}

func (a *noReturnAnalysis) testingSkip(function *types.Func) bool {
	if isAuthoritativeTestingSkip(function) {
		return true
	}
	if a.effects.testingSkip(function) {
		return true
	}
	definition := a.lookup(function)
	return definition != nil && definition.testingSkip
}

func (a *noReturnAnalysis) testingFailure(function *types.Func) bool {
	if isAuthoritativeTestingFailure(function) {
		return true
	}
	if a.effects.testingFailure(function) {
		return true
	}
	definition := a.lookup(function)
	return definition != nil && definition.testingFailure
}

// processExit reports whether every path through function ends the
// process, directly or through another such function.
func (a *noReturnAnalysis) processExit(function *types.Func) bool {
	if isAuthoritativeProcessExit(function) {
		return true
	}
	if a.effects.processExit(function) {
		return true
	}
	definition := a.lookup(function)
	return definition != nil && definition.processExit
}

func terminalCall(block *cfg.Block) *ast.CallExpr {
	if block == nil || len(block.Nodes) == 0 {
		return nil
	}
	expression, _ := block.Nodes[len(block.Nodes) - 1].(*ast.ExprStmt)
	if expression == nil {
		return nil
	}
	call, _ := expression.X.(*ast.CallExpr)
	return call
}

func (a *noReturnAnalysis) mayReturn(info *types.Info) func(*ast.CallExpr) bool {
	return func(call *ast.CallExpr) bool {
		if isBuiltinPanicCall(info, call, a.panicObject) {
			return false
		}
		callee := staticCallee(info, call)
		if callee == nil {
			return true
		}
		return !a.noReturn(callee)
	}
}

func (a *noReturnAnalysis) isTestingSkipCall(info *types.Info) func(*ast.CallExpr) bool {
	return func(call *ast.CallExpr) bool {
		callee := staticCallee(info, call)
		return callee != nil && a.testingSkip(callee)
	}
}

func (a *noReturnAnalysis) isTestingFailureCall(info *types.Info) func(*ast.CallExpr) bool {
	return func(call *ast.CallExpr) bool {
		callee := staticCallee(info, call)
		return callee != nil && a.testingFailure(callee)
	}
}

func staticCallee(info *types.Info, call *ast.CallExpr) *types.Func {
	if info == nil || info.Types == nil || info.Uses == nil || call == nil {
		return nil
	}
	return typeutil.StaticCallee(info, call)
}

func isBuiltinPanicCall(info *types.Info, call *ast.CallExpr, panicObject types.Object) bool {
	if info == nil || call == nil || panicObject == nil {
		return false
	}
	function := call.Fun
	for {
		parenthesized, ok := function.(*ast.ParenExpr)
		if !ok {
			break
		}
		function = parenthesized.X
	}
	identifier, ok := function.(*ast.Ident)
	return ok && info.Uses[identifier] == panicObject
}
