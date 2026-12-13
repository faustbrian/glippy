package analysis

import (
	"context"
	"fmt"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"golang.org/x/tools/go/packages"

	"github.com/faustbrian/glippy/internal/contracts"
	"github.com/faustbrian/glippy/internal/nilability"
	"github.com/faustbrian/glippy/internal/nilability/models"
)

// resolveNilabilityModels binds the embedded library models to the loaded
// packages: the standard-library file against the go command's version,
// and each third-party file against the version of its module that is
// loaded. A file whose range does not cover that version is skipped, so its
// entries fall back to the convention and Unknown.
func resolveNilabilityModels(
	ctx context.Context,
	options PackageLoadOptions,
	roots []*packages.Package,
) (models.Resolved, error) {
	goVersion, err := goCommandVersion(ctx, options)
	if err != nil {
		return models.Resolved{}, err
	}
	return resolveNilabilityModelsFor(goVersion, roots)
}

// resolveNilabilityModelsFor binds the embedded library models to the
// packages reachable from roots, with goVersion as the go command's version.
func resolveNilabilityModelsFor(
	goVersion string,
	roots []*packages.Package,
) (models.Resolved, error) {
	library, err := models.Embedded()
	if err != nil {
		return models.Resolved{}, fmt.Errorf("load nilability models: %w", err)
	}
	environment := models.Environment{GoVersion: goVersion}
	seen := make(map[*packages.Package]bool)
	var visit func(*packages.Package)
	visit = func(pkg *packages.Package) {
		if pkg == nil || seen[pkg] {
			return
		}
		seen[pkg] = true
		if pkg.Types != nil {
			module, version := models.ModuleVersion(pkg.Module)
			environment.Packages = append(
				environment.Packages,
				models.Package{
					Types: pkg.Types,
					Standard: pkg.Module == nil &&
						standardImportPath(pkg.PkgPath),
					Module: module,
					Version: version,
				},
			)
		}
		for _, path := range sortedImportPaths(pkg) {
			visit(pkg.Imports[path])
		}
	}
	for _, root := range roots {
		visit(root)
	}
	return library.Resolve(environment), nil
}

// goCommandVersion returns the version of the go command whose standard
// library the load type-checks, such as go1.27.4, asked under the load's
// own environment so it names the same toolchain. A suffix such as
// " X:boringcrypto" is dropped. A process asks once per go binary,
// directory and environment; a failed ask is not kept, so the next load
// asks again.
func goCommandVersion(ctx context.Context, options PackageLoadOptions) (string, error) {
	directory, err := filepath.Abs(options.Dir)
	if err != nil {
		return "", fmt.Errorf("resolve go command directory: %w", err)
	}
	binary, identity, err := goBinaryIdentity()
	if err != nil {
		return "", err
	}
	key := identity +
		"\x00" +
		directory +
		"\x00" +
		strings.Join(packageLoadEnvironment(options), "\x00")
	goVersions.mutex.Lock()
	entry := goVersions.entries[key]
	if entry == nil {
		entry = &goVersionEntry{}
		goVersions.entries[key] = entry
	}
	goVersions.mutex.Unlock()
	entry.mutex.Lock()
	defer entry.mutex.Unlock()
	if entry.version != "" {
		return entry.version, nil
	}
	values, err := goEnvironmentValues(ctx, options, binary, "GOVERSION")
	if err != nil {
		return "", err
	}
	fields := strings.Fields(values[0])
	if len(fields) == 0 {
		return "", fmt.Errorf("the go command reported no version")
	}
	entry.version = fields[0]
	return entry.version, nil
}

// goBinaryIdentity resolves the go command as exec.Command does, from the
// process PATH, and identifies the file by its path, size, modification
// time and inode, so a binary replaced in place gets a fresh ask.
func goBinaryIdentity() (string, string, error) {
	binary, err := exec.LookPath("go")
	if err != nil {
		return "", "", fmt.Errorf("find the go command: %w", err)
	}
	info, err := os.Stat(binary)
	if err != nil {
		return "", "", fmt.Errorf("inspect the go command: %w", err)
	}
	identity := fmt.Sprintf(
		"%s\x00%d\x00%d\x00%d",
		binary,
		info.Size(),
		info.ModTime().UnixNano(),
		fileInode(info),
	)
	return binary, identity, nil
}

// goVersions holds the go command's version for each directory and
// environment this process has asked under, keyed with the binary.
var goVersions = struct {
	mutex sync.Mutex
	entries map[string]*goVersionEntry
}{entries: make(map[string]*goVersionEntry)}

// goVersionEntry is one asked version. Its mutex makes concurrent loads
// under the same key wait for one ask instead of each running the go
// command.
type goVersionEntry struct {
	mutex sync.Mutex
	version string
}

// standardImportPath reports whether an import path belongs to the
// standard library: its first element has no dot.
func standardImportPath(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return path != "" && !strings.Contains(first, ".") && path != "command-line-arguments"
}

// declaredNilability converts what the project contracts and library models
// declare about one function into the engine's form.
func declaredNilability(source models.Declared) (nilability.Declared, bool) {
	if source.Empty() {
		return nilability.Declared{}, false
	}
	declared := nilability.Declared{
		NoReturn: source.NoReturn,
		WritesNothing: source.WritesNothing,
		Results: make(map[int]nilability.Result, len(source.Results)),
		Params: make(map[int]nilability.Param, len(source.Params)),
	}
	for index, result := range source.Results {
		declared.Results[index] = declaredResult(result)
	}
	for _, relation := range source.Besides {
		declared.Besides = append(
			declared.Besides,
			nilability.Beside{
				Result: relation.Result,
				Error: relation.Error,
				Sentinel: relation.Sentinel,
			},
		)
	}
	for index, param := range source.Params {
		if param.RequiresNonNil {
			declared.Params[index] = nilability.Param{
				Demands: nilability.Demands(0).With(nilability.SinkDemandedParam),
			}
		}
		for _, entry := range
			[]struct {
				conditions []contracts.ParamCondition
				into *[]nilability.Condition
			}{
				{param.ReturnsOnlyIf, &declared.ReturnsOnlyIf},
				{param.TrueOnlyIf, &declared.TrueOnlyIf},
				{param.NilErrorOnlyIf, &declared.NilErrorOnlyIf},
				{param.AssumesOnlyIf, &declared.AssumesOnlyIf},
			} {
			for _, source := range entry.conditions {
				condition := nilability.Condition{
					Param: index,
					Holds: conditionState(source.State),
					When: source.When,
				}
				if source.Other != nil {
					condition.Other = *source.Other
				}
				if source.WhenNonNil != nil {
					condition.Conditional, condition.WhenNonNil = true, *source.WhenNonNil
				}
				*entry.into = append(*entry.into, condition)
			}
		}
	}
	return declared, true
}

// declaredResult converts one declared result. A nil-error relation makes
// the result nil only when its error fails, unless it is declared non-nil
// whatever the error, or nil when the error is nil; several relations
// join.
func declaredResult(source models.Result) nilability.Result {
	if source.State != nil {
		switch source.State.State {
		case contracts.ResultNonNil:
			return nilability.Result{State: nilability.ResultNonNil}
		case contracts.ResultMayNil:
			return nilability.Result{State: nilability.ResultMayNil}
		case contracts.ResultFromParams, contracts.ResultFromAllParams:
			var params uint64
			for _, param := range source.State.Params {
				bit, fits := nilability.ParamBit(param)
				if !fits {
					// The fact format has no bit for it.
					return nilability.Result{State: nilability.ResultUnknown}
				}
				params |= bit
			}
			return nilability.Result{
				State: nilability.ResultFromParams,
				Params: params,
				Floor: nilability.NonNil,
				AllParams: source.State.State == contracts.ResultFromAllParams,
			}
		}
		return nilability.Result{State: nilability.ResultUnknown}
	}
	result := nilability.Result{}
	for _, relation := range source.NilError {
		next := nilability.Result{
			State: nilability.ResultNilWithError,
			Guards: 1 << relation.Error,
		}
		switch {
		case relation.WhenErrorNil == contracts.NilStateNil:
			next = nilability.Result{State: nilability.ResultMayNil}
		case relation.WhenErrorNonNil == contracts.NilStateNonNil &&
			relation.WhenErrorNil == contracts.NilStateNonNil:
			next = nilability.Result{State: nilability.ResultNonNil}
		case relation.WhenErrorNonNil == contracts.NilStateNonNil:
			next = nilability.Result{State: nilability.ResultUnknown}
		}
		if next.State == nilability.ResultNilWithError && relation.Error > 62 {
			// Past the last guard bit the guard cannot be named, so the
			// value may be nil.
			next = nilability.Result{State: nilability.ResultMayNil}
		}
		result = nilability.JoinResult(result, next)
	}
	return result
}

func conditionState(condition contracts.Condition) nilability.ConditionState {
	switch condition {
	case contracts.ConditionNil:
		return nilability.ConditionNil
	case contracts.ConditionNonNil:
		return nilability.ConditionNonNil
	case contracts.ConditionTrue:
		return nilability.ConditionTrue
	case contracts.ConditionFalse:
		return nilability.ConditionFalse
	case contracts.ConditionPointeeNonNil:
		return nilability.ConditionPointeeNonNil
	case contracts.ConditionEqual:
		return nilability.ConditionEqual
	case contracts.ConditionNotEqual:
		return nilability.ConditionNotEqual
	case contracts.ConditionGreater:
		return nilability.ConditionGreater
	case contracts.ConditionAtLeast:
		return nilability.ConditionAtLeast
	case contracts.ConditionLength:
		return nilability.ConditionLength
	case contracts.ConditionNonEmpty:
		return nilability.ConditionNonEmpty
	case contracts.ConditionPasses:
		return nilability.ConditionPasses
	}
	// Contracts and models are validated when they are parsed.
	panic(fmt.Sprintf("nilability condition %d is not valid", condition))
}

// NilabilityDeclared implements rules.EffectFacts: what the project
// contracts and library models declare about a function, which takes
// precedence over its inferred summary.
func (f *nativeEffectFacts) NilabilityDeclared(function *types.Func) (nilability.Declared, bool) {
	if f == nil || function == nil || (f.contracts.Len() == 0 && f.models.Len() == 0) {
		return nilability.Declared{}, false
	}
	// The lookup formats symbols and allocates, and the rule tier asks for
	// the same callees many times, so results are memoized.
	function = function.Origin()
	f.nilabilityMutex.Lock()
	defer f.nilabilityMutex.Unlock()
	if entry, found := f.nilabilityDeclared[function]; found {
		return entry.declared, entry.found
	}
	declared, found := declaredNilability(models.Lookup(f.contracts, f.models, function))
	f.nilabilityDeclared[function] = declaredEntry{declared: declared, found: found}
	return declared, found
}

// NilabilityField returns the state a project contract declares for a
// struct field: MayNil for nilable and NonNil for non-nil (DEVELOP-7093).
// It reads the field owners through the facts' per-run index.
func (f *nativeEffectFacts) NilabilityField(field *types.Var) (nilability.State, bool) {
	if f == nil {
		return nilability.Unknown, false
	}
	return f.declaredField(f.fieldOwners, field)
}

// declaredField is NilabilityField through the given field owner index.
func (f *nativeEffectFacts) declaredField(
	owners *contracts.FieldOwners,
	field *types.Var,
) (nilability.State, bool) {
	switch state, declared := f.contracts.Field(owners, field); {
	case !declared:
		return nilability.Unknown, false
	case state == contracts.FieldNilable:
		return nilability.MayNil, true
	default:
		return nilability.NonNil, true
	}
}

type declaredEntry struct {
	declared nilability.Declared
	found bool
}
