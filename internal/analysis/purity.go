package analysis

import (
	"context"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
	"golang.org/x/tools/go/ssa"
)

// purityAnalysis derives staticcheck's purity fact for the declared functions
// of one bounded package wave. A pure function has at least one result, takes
// only basic or basic-field struct parameters, touches no memory outside its
// own stack frame, performs no channel, goroutine or panic operation, and calls
// only len, cap, itself, or other pure functions without passing a function
// value. Calls outside the wave use previously exported facts; anything
// unknown is impure.
type purityAnalysis struct {
	ctx context.Context
	facts *nativeEffectFacts
	local map[*ssa.Package]struct{}
	variants map[*types.Func]struct{}
	functions []*ssa.Function
	results map[*ssa.Function]bool
	started map[*ssa.Function]struct{}
}

// addPurityFacts analyzes packages_ in dependency order through SSA programs
// bounded like the SSA rule tier, exporting each wave's purity facts, and its
// interface-result typedness facts when typedness is set, before the next.
func addPurityFacts(
	ctx context.Context,
	packages_ []*packages.Package,
	facts *nativeEffectFacts,
	typedness bool,
) error {
	impure := make(map[string]struct{})
	typed := make(map[string]rules.TypednessSummary)
	for _, wave := range purityWaves(packages_) {
		analysis := newPurityAnalysis(ctx, wave, facts)
		analysis.buildAll()
		var typednessAnalysis *typednessAnalysis
		if typedness {
			typednessAnalysis = newTypednessAnalysis(analysis, wave)
			typednessAnalysis.buildAll()
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		for _, identity := range facts.addPurity(analysis) {
			impure[identity] = struct{}{}
		}
		if typednessAnalysis != nil {
			typednessAnalysis.export(typed)
		}
	}
	// Package variants can land in different waves, so a fact survives only
	// when every variant in the whole call agrees.
	for identity := range impure {
		delete(facts.pure, identity)
	}
	return nil
}

// purityWaves orders the well-typed packages so that every package follows
// the selected packages it imports, then splits them into bounded waves.
func purityWaves(packages_ []*packages.Package) [][]*packages.Package {
	selected := make(map[*types.Package]*packages.Package, len(packages_))
	for _, pkg := range packages_ {
		if pkg == nil || pkg.Types == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		if _, duplicate := selected[pkg.Types]; !duplicate {
			selected[pkg.Types] = pkg
		}
	}
	ordered := make([]*packages.Package, 0, len(selected))
	visited := make(map[*packages.Package]struct{}, len(selected))
	var visit func(*packages.Package)
	visit = func(pkg *packages.Package) {
		if _, seen := visited[pkg]; seen {
			return
		}
		visited[pkg] = struct{}{}
		for _, path := range sortedImportPaths(pkg) {
			if imported := pkg.Imports[path];
				imported != nil && selected[imported.Types] != nil {
				visit(selected[imported.Types])
			}
		}
		ordered = append(ordered, pkg)
	}
	for _, pkg := range packages_ {
		if pkg != nil && selected[pkg.Types] == pkg {
			visit(pkg)
		}
	}
	waves := make([][]*packages.Package, 0)
	wave := make([]*packages.Package, 0)
	var waveBytes int64
	for _, pkg := range ordered {
		var packageBytes int64
		for _, file := range pkg.Syntax {
			packageBytes += int64(pkg.Fset.File(file.Pos()).Size())
		}
		if len(wave) > 0 &&
			(len(wave) >= maximumSSAPackagesPerProgram ||
				waveBytes > maximumSSAPackageWaveSourceBytes - packageBytes) {
			waves = append(waves, wave)
			wave = make([]*packages.Package, 0)
			waveBytes = 0
		}
		wave = append(wave, pkg)
		waveBytes += packageBytes
	}
	if len(wave) > 0 {
		waves = append(waves, wave)
	}
	return waves
}

func sortedImportPaths(pkg *packages.Package) []string {
	paths := make([]string, 0, len(pkg.Imports))
	for path := range pkg.Imports {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func newPurityAnalysis(
	ctx context.Context,
	wave []*packages.Package,
	facts *nativeEffectFacts,
) *purityAnalysis {
	analysis := &purityAnalysis{
		ctx: ctx,
		facts: facts,
		local: make(map[*ssa.Package]struct{}),
		variants: make(map[*types.Func]struct{}),
		functions: make([]*ssa.Function, 0),
		results: make(map[*ssa.Function]bool),
		started: make(map[*ssa.Function]struct{}),
	}
	if ctx.Err() != nil || len(wave) == 0 {
		return analysis
	}
	program := ssa.NewProgram(wave[0].Fset, ssa.BuilderMode(0))
	created := make(map[*types.Package]struct{})
	built := make([]*ssa.Package, 0, len(wave))
	for _, pkg := range wave {
		created[pkg.Types] = struct{}{}
		ssaPackage := program.CreatePackage(pkg.Types, pkg.Syntax, pkg.TypesInfo, true)
		analysis.local[ssaPackage] = struct{}{}
		built = append(built, ssaPackage)
		for _, file := range pkg.Syntax {
			// Purity, and typedness through it, stay withheld for
			// configured targets too.
			if sourceIsBuildInvariant(pkg, file) {
				continue
			}
			for _, declaration := range file.Decls {
				if function, ok := declaration.(*ast.FuncDecl); ok {
					object := pkg.TypesInfo.Defs[function.Name].(*types.Func)
					analysis.variants[object] = struct{}{}
				}
			}
		}
	}
	visited := make(map[*packages.Package]struct{})
	var createImports func(*packages.Package)
	createImports = func(pkg *packages.Package) {
		if _, seen := visited[pkg]; seen {
			return
		}
		visited[pkg] = struct{}{}
		for _, path := range sortedImportPaths(pkg) {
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
	for _, pkg := range wave {
		createImports(pkg)
	}
	for _, ssaPackage := range built {
		if ctx.Err() != nil {
			return analysis
		}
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
	if _, variant := a.variants[object]; variant {
		return false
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
				if instruction.Op == token.ARROW ||
					instruction.Op == token.MUL &&
						!ssaStackAddress(instruction.X) {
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
	if callee == nil || ssaPassesFunction(call.Args) {
		return false
	}
	return callee == caller || a.pure(callee)
}

// ssaPassesFunction reports whether a call hands over a function value, whose
// side effects the callee's own purity cannot account for.
func ssaPassesFunction(arguments []ssa.Value) bool {
	for _, argument := range arguments {
		if _, function := argument.Type().Underlying().(*types.Signature); function {
			return true
		}
	}
	return false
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
