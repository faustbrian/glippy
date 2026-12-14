package models

import (
	"slices"
	"go/types"
	"sort"
	"strings"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/contracts"
)

// Package is one loaded package that model entries may resolve against.
type Package struct {
	Types *types.Package
	// Standard reports whether the package is part of the standard library.
	Standard bool
	// Module and Version are the module path and the version whose code is
	// loaded, as ModuleVersion derives them. Both are empty for the
	// standard library.
	Module string
	Version string
}

// ModuleVersion returns the module path and the version whose code a
// package is loaded from: the replacement's version when the module is
// replaced, which is empty for a replacement by a directory, so such a
// module satisfies no range and its file is skipped.
func ModuleVersion(module *packages.Module) (string, string) {
	if module == nil {
		return "", ""
	}
	if module.Replace != nil {
		return module.Path, module.Replace.Version
	}
	return module.Path, module.Version
}

// Environment is what selects and resolves model files for one run.
type Environment struct {
	// GoVersion is the Go version the standard-library file is checked
	// against, such as go1.27.4.
	GoVersion string
	Packages []Package
}

// Statistics counts the model data a run could not use. None of these
// fails a run: a skipped entry falls back to the convention and Unknown.
type Statistics struct {
	// SkippedFiles counts files whose range excludes the version in use.
	SkippedFiles int
	// SkippedEntries counts entries whose symbol is missing from its
	// loaded package or whose indexes do not fit the loaded signature.
	SkippedEntries int
	// Deferred counts entries of an applying file whose package is not
	// loaded. A file whose module has no loaded package counts nothing.
	Deferred int
}

// Resolved binds model entries to loaded objects.
// Entries are keyed by symbol, so an object from another load of the same
// package finds them too.
type Resolved struct {
	functions map[string]contracts.Function
	globals map[string]Global
	// noReturns holds the loaded functions an entry marks noreturn.
	noReturns []*types.Func
	// standardNilErrors holds the loaded functions a standard-library
	// entry gives a nil-error relation.
	standardNilErrors []*types.Func
	statistics Statistics
}

// Function returns the model entry of one function or method.
func (r Resolved) Function(function *types.Func) (contracts.Function, bool) {
	if function == nil {
		return contracts.Function{}, false
	}
	model, found := r.functions[FunctionSymbol(function)]
	return model, found
}

// Global returns the model entry of one package-level variable.
func (r Resolved) Global(variable *types.Var) (Global, bool) {
	if variable == nil ||
		variable.Pkg() == nil ||
		variable.IsField() ||
		variable.Parent() != variable.Pkg().Scope() {
		return Global{}, false
	}
	model, found := r.globals[variable.Pkg().Path() + "." + variable.Name()]
	return model, found
}

// NoReturnFunctions returns the loaded functions and methods an entry
// marks as never returning, so a no-return predicate built without
// nilability facts can honor them (DEVELOP-7069).
func (r Resolved) NoReturnFunctions() []*types.Func {
	return r.noReturns
}

// StandardNilErrorFunctions returns the loaded functions and methods a
// standard-library entry gives a nil-error relation, so return-state facts
// can read the relation without nilability facts (DEVELOP-7501).
func (r Resolved) StandardNilErrorFunctions() []*types.Func {
	return r.standardNilErrors
}

// Merge returns the entries of r and other together, as resolved against
// two loads of overlapping package graphs. Entries are keyed by symbol, so
// one in both is the same model entry and r's is kept; r's statistics
// stay (DEVELOP-7388).
func (r Resolved) Merge(other Resolved) Resolved {
	merged := Resolved{
		functions: make(
			map[string]contracts.Function,
			len(r.functions) + len(other.functions),
		),
		globals: make(map[string]Global, len(r.globals) + len(other.globals)),
		statistics: r.statistics,
	}
	for _, source := range []Resolved{other, r} {
		for symbol, function := range source.functions {
			merged.functions[symbol] = function
		}
		for symbol, global := range source.globals {
			merged.globals[symbol] = global
		}
	}
	merged.noReturns = mergeFunctions(r.noReturns, other.noReturns)
	merged.standardNilErrors = mergeFunctions(r.standardNilErrors, other.standardNilErrors)
	return merged
}

// mergeFunctions returns the functions of first and then second, keeping
// the first function of each symbol.
func mergeFunctions(first []*types.Func, second []*types.Func) []*types.Func {
	var merged []*types.Func
	seen := make(map[string]bool, len(first) + len(second))
	for _, function := range slices.Concat(first, second) {
		if symbol := FunctionSymbol(function); !seen[symbol] {
			seen[symbol] = true
			merged = append(merged, function)
		}
	}
	return merged
}

// Len returns the number of resolved function and global entries.
func (r Resolved) Len() int {
	return len(r.functions) + len(r.globals)
}

// Statistics returns the counts of files and entries the run could not use.
func (r Resolved) Statistics() Statistics {
	return r.statistics
}

// Resolve selects the files whose range covers the version in use and binds
// their entries to the loaded packages. A file applies to the standard
// library when GoVersion is in its go range, and to a module's packages when
// that module's version is in its versions range. A file whose module is
// loaded at a version outside its range is skipped once.
func (l *Library) Resolve(environment Environment) Resolved {
	resolved := Resolved{
		functions: make(map[string]contracts.Function),
		globals: make(map[string]Global),
	}
	for _, file := range l.files {
		packages := make(map[string]*types.Package)
		applies := false
		excluded := false
		for _, package_ := range environment.Packages {
			if package_.Types == nil {
				continue
			}
			var version string
			switch {
			case file.Module == StandardLibrary && package_.Standard:
				version = environment.GoVersion
			case file.Module != StandardLibrary && package_.Module == file.Module:
				version = package_.Version
			default:
				continue
			}
			if !file.Range.Contains(version) {
				excluded = true
				continue
			}
			applies = true
			packages[package_.Types.Path()] = package_.Types
		}
		if excluded {
			resolved.statistics.SkippedFiles++
		}
		if !applies {
			continue
		}
		for _, model := range file.Functions {
			function, status := lookupFunction(packages, model.Symbol)
			if status == lookupFound &&
				contracts.ValidateNilability(model, function) != nil {
				status = lookupMissing
			}
			switch status {
			case lookupFound:
				resolved.functions[model.Symbol] = model
				if model.NoReturn {
					resolved.noReturns = append(resolved.noReturns, function)
				}
				if file.Module == StandardLibrary && len(model.NilError) != 0 {
					resolved.standardNilErrors = append(
						resolved.standardNilErrors,
						function,
					)
				}
			case lookupMissing:
				resolved.statistics.SkippedEntries++
			default:
				resolved.statistics.Deferred++
			}
		}
		for _, model := range file.Globals {
			status := lookupGlobal(packages, model.Symbol)
			switch status {
			case lookupFound:
				resolved.globals[model.Symbol] = model
			case lookupMissing:
				resolved.statistics.SkippedEntries++
			default:
				resolved.statistics.Deferred++
			}
		}
	}
	return resolved
}

type lookupStatus uint8

const (
	lookupDeferred lookupStatus = iota
	lookupMissing
	lookupFound
)

// splitSymbol returns every way to read a symbol as a loaded package path
// followed by one or two names, longest package path first.
func splitSymbol(packages map[string]*types.Package, symbol string) (*types.Package, []string) {
	paths := make([]string, 0, len(packages))
	for path := range packages {
		if strings.HasPrefix(symbol, path + ".") {
			paths = append(paths, path)
		}
	}
	if len(paths) == 0 {
		return nil, nil
	}
	sort.Slice(
		paths,
		func(left, right int) bool {
			return len(paths[left]) > len(paths[right])
		},
	)
	return packages[paths[0]], strings.Split(symbol[len(paths[0]) + 1:], ".")
}

func lookupFunction(packages map[string]*types.Package, symbol string) (*types.Func, lookupStatus) {
	package_, names := splitSymbol(packages, symbol)
	if package_ == nil {
		return nil, lookupDeferred
	}
	switch len(names) {
	case 1:
		function, _ := package_.Scope().Lookup(names[0]).(*types.Func)
		if function != nil {
			return function, lookupFound
		}
	case 2:
		typeName, _ := package_.Scope().Lookup(names[0]).(*types.TypeName)
		if typeName == nil {
			break
		}
		named, _ := typeName.Type().(*types.Named)
		if named == nil {
			break
		}
		for index := range named.NumMethods() {
			if method := named.Method(index); method.Name() == names[1] {
				return method, lookupFound
			}
		}
		if declared, isInterface := named.Underlying().(*types.Interface); isInterface {
			for index := range declared.NumExplicitMethods() {
				if method := declared.ExplicitMethod(index);
					method.Name() == names[1] {
					return method, lookupFound
				}
			}
		}
	}
	return nil, lookupMissing
}

func lookupGlobal(packages map[string]*types.Package, symbol string) lookupStatus {
	package_, names := splitSymbol(packages, symbol)
	if package_ == nil {
		return lookupDeferred
	}
	if len(names) == 1 {
		variable, _ := package_.Scope().Lookup(names[0]).(*types.Var)
		if variable != nil && contracts.NilabilityCapable(variable.Type()) {
			return lookupFound
		}
	}
	return lookupMissing
}

// FunctionSymbol spells a function or method the way model entries and
// project contracts do: package/path.Function or package/path.Type.Method,
// the same for pointer and value receivers. It returns "" for a function
// without a package, such as an interface method of an unnamed type.
func FunctionSymbol(function *types.Func) string {
	function = function.Origin()
	if function.Pkg() == nil {
		return ""
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || signature.Recv() == nil {
		return function.Pkg().Path() + "." + function.Name()
	}
	receiver := signature.Recv().Type()
	if pointer, isPointer := receiver.(*types.Pointer); isPointer {
		receiver = pointer.Elem()
	}
	named, _ := types.Unalias(receiver).(*types.Named)
	if named == nil {
		return ""
	}
	return function.Pkg().Path() + "." + named.Obj().Name() + "." + function.Name()
}
