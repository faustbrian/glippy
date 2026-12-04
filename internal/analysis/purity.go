package analysis

import (
	"context"
	"go/token"
	"go/types"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
)

// purityAnalysis derives staticcheck's purity fact for the declared functions
// of one package set. A pure function has at least one result, takes only
// basic or basic-field struct parameters, touches no memory outside its own
// stack frame, performs no channel, goroutine or panic operation, and calls
// only len, cap, itself, or other pure functions. Calls outside the analyzed
// set use previously exported facts; anything unknown is impure.
type purityAnalysis struct {
	ctx context.Context
	facts *nativeEffectFacts
	local map[*ssa.Package]struct{}
	functions []*ssa.Function
	results map[*ssa.Function]bool
	started map[*ssa.Function]struct{}
}

func newPurityAnalysis(
	ctx context.Context,
	packages_ []*packages.Package,
	facts *nativeEffectFacts,
) *purityAnalysis {
	analysis := &purityAnalysis{
		ctx: ctx,
		facts: facts,
		local: make(map[*ssa.Package]struct{}),
		functions: make([]*ssa.Function, 0),
		results: make(map[*ssa.Function]bool),
		started: make(map[*ssa.Function]struct{}),
	}
	selected := make([]*packages.Package, 0, len(packages_))
	for _, pkg := range packages_ {
		if pkg != nil && pkg.Types != nil && pkg.TypesInfo != nil && !pkg.IllTyped {
			selected = append(selected, pkg)
		}
	}
	if ctx.Err() != nil || len(selected) == 0 {
		return analysis
	}
	program := ssa.NewProgram(selected[0].Fset, ssa.BuilderMode(0))
	created := make(map[*types.Package]struct{})
	built := make([]*ssa.Package, 0, len(selected))
	for _, pkg := range selected {
		if _, duplicate := created[pkg.Types]; duplicate {
			continue
		}
		created[pkg.Types] = struct{}{}
		ssaPackage := program.CreatePackage(pkg.Types, pkg.Syntax, pkg.TypesInfo, true)
		analysis.local[ssaPackage] = struct{}{}
		built = append(built, ssaPackage)
	}
	visited := make(map[*packages.Package]struct{})
	var createImports func(*packages.Package)
	createImports = func(pkg *packages.Package) {
		if _, seen := visited[pkg]; seen {
			return
		}
		visited[pkg] = struct{}{}
		paths := make([]string, 0, len(pkg.Imports))
		for path := range pkg.Imports {
			paths = append(paths, path)
		}
		sort.Strings(paths)
		for _, path := range paths {
			imported := pkg.Imports[path]
			if imported == nil || imported.Types == nil {
				continue
			}
			if _, found := created[imported.Types]; !found {
				created[imported.Types] = struct{}{}
				program.CreatePackage(imported.Types, nil, nil, true)
			}
			createImports(imported)
		}
	}
	for _, pkg := range selected {
		createImports(pkg)
	}
	for _, ssaPackage := range built {
		ssaPackage.Build()
		names := make([]string, 0, len(ssaPackage.Members))
		for name := range ssaPackage.Members {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			switch member := ssaPackage.Members[name].(type) {
			case *ssa.Function:
				if member.Object() != nil {
					analysis.functions = append(analysis.functions, member)
				}
			case *ssa.Type:
				if !member.Object().(*types.TypeName).IsAlias() {
					analysis.functions = append(
						analysis.functions,
						declaredMethods(
							program,
							member.Type().(*types.Named),
						)...,
					)
				}
			}
		}
	}
	return analysis
}

func declaredMethods(program *ssa.Program, named *types.Named) []*ssa.Function {
	methods := make([]*ssa.Function, 0, named.NumMethods())
	for method := range named.Methods() {
		methods = append(methods, program.FuncValue(method))
	}
	return methods
}

func (a *purityAnalysis) buildAll() {
	for _, function := range a.functions {
		if a.ctx.Err() != nil {
			return
		}
		a.pure(function)
	}
}

func (a *purityAnalysis) pure(function *ssa.Function) bool {
	object, _ := function.Object().(*types.Func)
	if object == nil {
		return false
	}
	if _, local := a.local[function.Pkg]; !local || function.Blocks == nil {
		return a.facts.Pure(object)
	}
	if result, found := a.results[function]; found {
		return result
	}
	if _, recursive := a.started[function]; recursive {
		return false
	}
	a.started[function] = struct{}{}
	result := a.summarize(function)
	a.results[function] = result
	return result
}

func (a *purityAnalysis) summarize(function *ssa.Function) bool {
	if ssaFunctionIsStub(function) || function.Signature.Results().Len() == 0 {
		return false
	}
	for _, parameter := range function.Params {
		if !purityBasicType(parameter.Type()) {
			return false
		}
	}
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			switch instruction := instruction.(type) {
			case *ssa.Call:
				if !a.pureCall(function, instruction.Common()) {
					return false
				}
			case *ssa.Defer:
				if !a.pureCall(function, instruction.Common()) {
					return false
				}
			case *ssa.Select, *ssa.Send, *ssa.Go, *ssa.Panic:
				return false
			case *ssa.Store:
				if !ssaStackAddress(instruction.Addr) {
					return false
				}
			case *ssa.FieldAddr:
				if !ssaStackAddress(instruction.X) {
					return false
				}
			case *ssa.Alloc:
				if instruction.Heap {
					return false
				}
			case *ssa.UnOp:
				if instruction.Op == token.MUL && !ssaStackAddress(instruction.X) {
					return false
				}
			}
		}
	}
	return true
}

func (a *purityAnalysis) pureCall(caller *ssa.Function, call *ssa.CallCommon) bool {
	if call.IsInvoke() {
		return false
	}
	if builtin, ok := call.Value.(*ssa.Builtin); ok {
		return builtin.Name() == "len" || builtin.Name() == "cap"
	}
	callee := call.StaticCallee()
	if callee == caller {
		return true
	}
	return callee != nil && a.pure(callee)
}

func purityBasicType(type_ types.Type) bool {
	switch underlying := type_.Underlying().(type) {
	case *types.Basic:
		return true
	case *types.Struct:
		for field := range underlying.Fields() {
			if !purityBasicType(field.Type()) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func ssaStackAddress(value ssa.Value) bool {
	switch value := value.(type) {
	case *ssa.Alloc:
		return !value.Heap
	case *ssa.FieldAddr:
		return ssaStackAddress(value.X)
	case *ssa.IndexAddr:
		// x/tools SSA builds an array literal through constant-index element
		// addresses; staticcheck's IR builds the same value without them.
		allocation, _ := value.X.(*ssa.Alloc)
		_, constant := value.Index.(*ssa.Const)
		return constant &&
			allocation != nil &&
			!allocation.Heap &&
			allocation.Comment == "complit"
	default:
		return false
	}
}

// ssaFunctionIsStub mirrors staticcheck's stub test: a body that only returns
// or panics with fixed values does no visible work, so its purity says nothing.
func ssaFunctionIsStub(function *ssa.Function) bool {
	for _, block := range function.Blocks {
		for _, instruction := range block.Instrs {
			switch instruction.(type) {
			case *ssa.Panic, *ssa.Return, *ssa.Jump, *ssa.MakeInterface, *ssa.Alloc:
			default:
				return false
			}
		}
	}
	return true
}

func pureStandardLibraryFunction(function *types.Func) bool {
	if function.Pkg() == nil {
		return false
	}
	first, _, _ := strings.Cut(function.Pkg().Path(), "/")
	if strings.Contains(first, ".") {
		return false
	}
	_, found := pureStandardLibraryFunctions[function.FullName()]
	return found
}
