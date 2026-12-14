package analysis

import (
	"go/ast"
	"go/types"

	"github.com/faustbrian/glippy/internal/rules"
	"golang.org/x/tools/go/packages"
)

// NewExecCommandResult implements rules.EffectFacts.
func (f *nativeEffectFacts) NewExecCommandResult(function *types.Func) bool {
	if f == nil || function == nil {
		return false
	}
	_, found := f.execCommands[stableFunctionIdentity(function.Origin())]
	return found
}

// addExecCommandResults exports the functions of well-typed packages that
// always return a new command, as rules.ExecNewCommandHelper decides,
// keeping one only when every package variant of every layer defines it
// so. A function
// defined in a build-variant or cgo file exports nothing, since a sibling
// file of another build may define it differently.
func (f *nativeEffectFacts) addExecCommandResults(packages_ []*packages.Package) {
	aggregated := make(map[string]bool)
	for _, pkg := range packages_ {
		if pkg == nil || pkg.TypesInfo == nil || pkg.IllTyped {
			continue
		}
		for _, file := range pkg.Syntax {
			invariant := sourceIsBuildInvariant(pkg, file)
			for _, declaration := range file.Decls {
				function, _ := declaration.(*ast.FuncDecl)
				if function == nil {
					continue
				}
				object, _ := pkg.TypesInfo.Defs[function.Name].(*types.Func)
				if object == nil || !returnsOnlyExecCommand(object.Signature()) {
					continue
				}
				identity := stableFunctionIdentity(object)
				fresh := invariant &&
					rules.ExecNewCommandHelper(pkg.TypesInfo, function)
				if existing, seen := aggregated[identity]; seen {
					fresh = fresh && existing
				}
				aggregated[identity] = fresh
			}
		}
	}
	for identity, fresh := range aggregated {
		_, disproved := f.staleExecCommands[identity]
		if fresh && !disproved {
			f.execCommands[identity] = struct{}{}
			continue
		}
		// A layer that shows a function not fresh rules it out for the
		// rest of the load, so a later layer cannot add it back.
		delete(f.execCommands, identity)
		f.staleExecCommands[identity] = struct{}{}
	}
}

// returnsOnlyExecCommand reports whether signature has exactly one result,
// of type *os/exec.Cmd.
func returnsOnlyExecCommand(signature *types.Signature) bool {
	if signature.Results().Len() != 1 {
		return false
	}
	pointer, _ := types.Unalias(signature.Results().At(0).Type()).(*types.Pointer)
	if pointer == nil {
		return false
	}
	named, _ := types.Unalias(pointer.Elem()).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "os/exec" &&
		named.Obj().Name() == "Cmd"
}
