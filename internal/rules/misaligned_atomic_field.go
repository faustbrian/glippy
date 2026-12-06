package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

const misalignedAtomicFieldID = "misaligned-atomic-field"

// misalignedAtomicFunctions are the sync/atomic functions that require
// their 64-bit operand to be 64-bit aligned.
var misalignedAtomicFunctions = map[string]bool{
	"sync/atomic.AddInt64": true,
	"sync/atomic.AddUint64": true,
	"sync/atomic.CompareAndSwapInt64": true,
	"sync/atomic.CompareAndSwapUint64": true,
	"sync/atomic.LoadInt64": true,
	"sync/atomic.LoadUint64": true,
	"sync/atomic.StoreInt64": true,
	"sync/atomic.StoreUint64": true,
	"sync/atomic.SwapInt64": true,
	"sync/atomic.SwapUint64": true,
}

type misalignedAtomicFieldRule struct{}

// NewMisalignedAtomicFieldRule constructs the rule for 64-bit atomic
// operations on struct fields that a 32-bit target does not align to 8
// bytes.
func NewMisalignedAtomicFieldRule() Rule {
	return misalignedAtomicFieldRule{}
}

func (misalignedAtomicFieldRule) Metadata() Metadata {
	return Metadata{
		ID: misalignedAtomicFieldID,
		Summary: "detects 64-bit sync/atomic calls on struct fields that a 32-bit target does not align to 8 bytes",
		Documentation: "On 386, ARM and 32-bit MIPS, the 64-bit functions of sync/atomic, such as AddInt64 and LoadUint64, require their operand to be 64-bit aligned, and the caller must arrange it: only the first word of a variable or of an allocated struct, array or slice is guaranteed to be. A field whose offset in its struct is not a multiple of 8 on such a target is never aligned, so the call panics at run time there. The rule reports the address of such a field passed to one of these functions, when the analysis target has 32-bit pointers, for example with --target linux/386. On 64-bit targets it reports nothing. The atomic.Int64 and atomic.Uint64 types are aligned on every target and avoid the problem. This is Staticcheck's SA1027.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only the analysis targets with 32-bit pointers are checked, so a project analysed only for 64-bit targets gets no findings; add a 32-bit target to report these.",
			"The field's offset is measured within the struct that declares it, as Staticcheck does, so a field that is aligned in its own struct but whose enclosing struct sits at a misaligned offset in another struct is not reported.",
			"The address must be passed directly, as &v.f, or through a local variable assigned once from such an address and never reassigned or address-taken; elements of arrays and slices are not checked.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Use an atomic type, or put the field first",
				Incorrect: "type counter struct {\n\tready bool\n\thits  int64\n}\n\natomic.AddInt64(&c.hits, 1)",
				Correct: "type counter struct {\n\tready bool\n\thits  atomic.Int64\n}\n\nc.hits.Add(1)",
			},
		},
	}
}

func (misalignedAtomicFieldRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Sizes() == nil {
		return nil, fmt.Errorf(
			"%s requires package types and sizes",
			misalignedAtomicFieldID,
		)
	}
	sizes := ctx.Sizes()
	if sizes.Sizeof(types.Typ[types.Uintptr]) != 4 {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() || file.Syntax() == nil {
			continue
		}
		addresses := atomicAddressVariables(info, file.Syntax())
		var failure error
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				call, isCall := node.(*ast.CallExpr)
				if failure != nil || !isCall || len(call.Args) == 0 {
					return failure == nil
				}
				function := typeutil.StaticCallee(info, call)
				if function == nil ||
					!misalignedAtomicFunctions[function.FullName()] {
					return true
				}
				selector := atomicAddressedField(info, call.Args[0], addresses)
				if selector == nil {
					return true
				}
				name, misaligned := misalignedAtomicField(info, sizes, selector)
				if !misaligned {
					return true
				}
				range_, err := file.Range(call)
				if err != nil {
					failure = err
					return false
				}
				findings = append(
					findings,
					PackageFinding{
						File: file,
						Finding: Finding{
							MessageKey: misalignedAtomicFieldID,
							Message: fmt.Sprintf(
								"address of non 64-bit aligned field %s passed to %s",
								name,
								function.FullName(),
							),
							Range: range_,
							Help: "use atomic.Int64 or atomic.Uint64, or move the field to the start of the struct",
						},
					},
				)
				return true
			},
		)
		if failure != nil {
			return nil, failure
		}
	}
	return findings, nil
}

// atomicAddressedField returns the field selector whose address an argument
// passes, directly or through a local variable that holds only that
// address.
func atomicAddressedField(
	info *types.Info,
	argument ast.Expr,
	addresses map[types.Object]*ast.SelectorExpr,
) *ast.SelectorExpr {
	argument = ast.Unparen(argument)
	if identifier, isIdentifier := argument.(*ast.Ident); isIdentifier {
		return addresses[info.Uses[identifier]]
	}
	return atomicFieldAddress(argument)
}

// atomicFieldAddress returns x.f for the expression &x.f.
func atomicFieldAddress(expression ast.Expr) *ast.SelectorExpr {
	unary, isUnary := ast.Unparen(expression).(*ast.UnaryExpr)
	if !isUnary || unary.Op != token.AND {
		return nil
	}
	selector, _ := ast.Unparen(unary.X).(*ast.SelectorExpr)
	return selector
}

// atomicAddressVariables maps each variable whose only assignment is its
// definition from &x.f to that selector. A variable assigned again or whose
// address is taken is left out, because it may hold another address.
func atomicAddressVariables(info *types.Info, file *ast.File) map[types.Object]*ast.SelectorExpr {
	candidates := make(map[types.Object]*ast.SelectorExpr)
	rejected := make(map[types.Object]bool)
	record := func(name *ast.Ident, value ast.Expr) {
		if object := info.Defs[name]; object != nil {
			if selector := atomicFieldAddress(value); selector != nil {
				candidates[object] = selector
				return
			}
			rejected[object] = true
			return
		}
		if object := info.Uses[name]; object != nil {
			rejected[object] = true
		}
	}
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.AssignStmt:
				for index, target := range value.Lhs {
					name, isName := ast.Unparen(target).(*ast.Ident)
					if !isName {
						continue
					}
					if len(value.Lhs) != len(value.Rhs) ||
						value.Tok != token.DEFINE &&
							value.Tok != token.ASSIGN {
						record(name, nil)
						continue
					}
					record(name, value.Rhs[index])
				}
			case *ast.ValueSpec:
				for index, name := range value.Names {
					if len(value.Values) != len(value.Names) {
						record(name, nil)
						continue
					}
					record(name, value.Values[index])
				}
			case *ast.UnaryExpr:
				if name, isName := ast.Unparen(value.X).(*ast.Ident);
					value.Op == token.AND && isName {
					if object := info.Uses[name]; object != nil {
						rejected[object] = true
					}
				}
			}
			return true
		},
	)
	for object := range rejected {
		delete(candidates, object)
	}
	return candidates
}

// misalignedAtomicField reports the field a selector names and whether its
// offset in the struct that declares it is not a multiple of 8.
func misalignedAtomicField(
	info *types.Info,
	sizes types.Sizes,
	selector *ast.SelectorExpr,
) (string, bool) {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return "", false
	}
	// A field selection only passes through structs and pointers to them.
	path := selection.Index()
	current := selection.Recv()
	for _, index := range path[:len(path) - 1] {
		current = atomicFieldStruct(current).Field(index).Type()
	}
	structure := atomicFieldStruct(current)
	last := path[len(path) - 1]
	fields := make([]*types.Var, 0, last + 1)
	for index := 0; index <= last; index++ {
		fields = append(fields, structure.Field(index))
	}
	return structure.Field(last).Name(), sizes.Offsetsof(fields)[last] % 8 != 0
}

// atomicFieldStruct returns the struct a field selection steps through,
// following a pointer to it.
func atomicFieldStruct(type_ types.Type) *types.Struct {
	if pointer, isPointer := type_.Underlying().(*types.Pointer); isPointer {
		type_ = pointer.Elem()
	}
	return type_.Underlying().(*types.Struct)
}
