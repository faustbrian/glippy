package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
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
	"sync/atomic.AndInt64": true,
	"sync/atomic.AndUint64": true,
	"sync/atomic.CompareAndSwapInt64": true,
	"sync/atomic.CompareAndSwapUint64": true,
	"sync/atomic.LoadInt64": true,
	"sync/atomic.LoadUint64": true,
	"sync/atomic.OrInt64": true,
	"sync/atomic.OrUint64": true,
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
		Documentation: "On 386, ARM and 32-bit MIPS, the 64-bit functions of sync/atomic, such as AddInt64, LoadUint64 and OrInt64, require their operand to be 64-bit aligned, and the caller must arrange it: only the first word of a variable or of an allocated struct, array or slice is guaranteed to be. A field whose offset from the start of that variable or allocation is not a multiple of 8 on such a target is never aligned, so the call panics at run time there. The rule adds up the offsets along the field path from the variable or the last pointer dereference, including embedded structs and constant array indexes, assuming that start is aligned, and reports the address of such a field passed to one of these functions, when the analysis target has 32-bit pointers, for example with --target linux/386. On 64-bit targets it reports nothing. The atomic.Int64 and atomic.Uint64 types are aligned on every target and avoid the problem. This is Staticcheck's SA1027.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Only the analysis targets with 32-bit pointers are checked, so a project analysed only for 64-bit targets gets no findings; add a 32-bit target to report these.",
			"The offset is counted from the variable or the last pointer dereference on the field path, which the rule assumes to be 8-byte aligned, as Staticcheck does; sync/atomic only guarantees this for the first word of a variable or allocation, so the address of a field reached through a pointer into the middle of an allocation, such as p := &arr[1] followed by &p.C, can be reported although it is aligned. An index that is not a constant into elements whose size is not a multiple of 8 makes the offset unknown, and the call is not reported, as does a field or element whose size depends on a type parameter.",
			"The address must be passed directly, as &v.f, or through a local variable assigned once from such an address and never reassigned, address-taken or assigned by a range clause; package-level variables are not followed, and only struct fields are checked, not bare array or slice elements.",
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
			case *ast.RangeStmt:
				for _, target := range []ast.Expr{value.Key, value.Value} {
					if name, isName := ast.Unparen(target).(*ast.Ident);
						isName && value.Tok == token.ASSIGN {
						record(name, nil)
					}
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
	for object := range candidates {
		if rejected[object] || object.Parent() == object.Pkg().Scope() {
			delete(candidates, object)
		}
	}
	return candidates
}

// misalignedAtomicField reports the field a selector names and whether its
// offset from the variable or the last pointer dereference it is reached
// through is known and not a multiple of 8.
func misalignedAtomicField(
	info *types.Info,
	sizes types.Sizes,
	selector *ast.SelectorExpr,
) (string, bool) {
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.FieldVal {
		return "", false
	}
	offset, known := atomicSelectionOffset(info, sizes, selector, selection)
	return selector.Sel.Name, known && offset % 8 != 0
}

// atomicSelectionOffset returns the offset of a selected field from the
// start of the value it is reached from, restarting at zero at every
// pointer dereference, explicit or implicit along an embedded path.
func atomicSelectionOffset(
	info *types.Info,
	sizes types.Sizes,
	selector *ast.SelectorExpr,
	selection *types.Selection,
) (int64, bool) {
	current := selection.Recv()
	offset := int64(0)
	if _, isPointer := current.Underlying().(*types.Pointer); !isPointer {
		base, known := atomicOperandOffset(info, sizes, selector.X)
		if !known {
			return 0, false
		}
		offset = base
	}
	// A field selection only passes through structs and pointers to them.
	for _, index := range selection.Index() {
		if pointer, isPointer := current.Underlying().(*types.Pointer); isPointer {
			current = pointer.Elem()
			offset = 0
		}
		structure := current.Underlying().(*types.Struct)
		fields := make([]*types.Var, 0, index + 1)
		for field := 0; field <= index; field++ {
			if atomicSizeDependsOnTypeParameter(structure.Field(field).Type()) {
				return 0, false
			}
			fields = append(fields, structure.Field(field))
		}
		offset += sizes.Offsetsof(fields)[index]
		current = structure.Field(index).Type()
	}
	return offset, true
}

// atomicOperandOffset returns the offset of an addressable value from the
// start of its variable or allocation. A variable, a dereference and a
// slice element's backing array start aligned, so they count as zero.
func atomicOperandOffset(info *types.Info, sizes types.Sizes, expression ast.Expr) (int64, bool) {
	switch value := ast.Unparen(expression).(type) {
	case *ast.SelectorExpr:
		selection := info.Selections[value]
		if selection == nil || selection.Kind() != types.FieldVal {
			return 0, true
		}
		return atomicSelectionOffset(info, sizes, value, selection)
	case *ast.IndexExpr:
		base := int64(0)
		var element types.Type
		switch container := info.TypeOf(value.X).Underlying().(type) {
		case *types.Array:
			offset, known := atomicOperandOffset(info, sizes, value.X)
			if !known {
				return 0, false
			}
			base = offset
			element = container.Elem()
		case *types.Pointer:
			element = container.Elem().Underlying().(*types.Array).Elem()
		case *types.Slice:
			element = container.Elem()
		default:
			return 0, false
		}
		if atomicSizeDependsOnTypeParameter(element) {
			return 0, false
		}
		size := sizes.Sizeof(element)
		if index := info.Types[value.Index].Value; index != nil {
			position, exact := constant.Int64Val(index)
			return base + position * size, exact
		}
		return base, size % 8 == 0
	default:
		return 0, true
	}
}

// atomicSizeDependsOnTypeParameter reports whether the size or alignment of
// a type depends on a type parameter, through the type itself, a struct
// field, an array element or the underlying type of a named type. The
// target's type sizes cannot measure such a type. Pointers, slices, maps,
// channels, functions and interfaces have fixed sizes whatever they refer
// to. The walk follows only types contained by value, which cannot
// contain themselves in a well-typed package, so it needs no visited set.
func atomicSizeDependsOnTypeParameter(type_ types.Type) bool {
	switch value := types.Unalias(type_).(type) {
	case *types.TypeParam:
		return true
	case *types.Named:
		return atomicSizeDependsOnTypeParameter(value.Underlying())
	case *types.Array:
		return atomicSizeDependsOnTypeParameter(value.Elem())
	case *types.Struct:
		for field := range value.Fields() {
			if atomicSizeDependsOnTypeParameter(field.Type()) {
				return true
			}
		}
	}
	return false
}
