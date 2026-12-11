package rules

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

const structFieldPaddingID = "struct-field-padding"

// structFieldPaddingMinimumSaving is the default number of bytes a better
// field order must save before the rule reports a struct.
const structFieldPaddingMinimumSaving = 8

type structFieldPaddingRule struct{}

// NewStructFieldPaddingRule constructs the rule that reports struct types
// whose field order wastes padding that another order would remove.
func NewStructFieldPaddingRule() Rule {
	return structFieldPaddingRule{}
}

func (structFieldPaddingRule) Metadata() Metadata {
	minimumSaving := IntegerOption(structFieldPaddingMinimumSaving)
	one := int64(1)
	allStructs := BooleanOption(false)
	return Metadata{
		ID: structFieldPaddingID,
		Summary: "detects struct types whose field order wastes padding in values stored many at a time",
		Documentation: "The compiler lays struct fields out in the order they are declared and pads each field to its alignment, so a bool between two int64 fields costs eight bytes instead of one. Ordering the fields from the largest alignment to the smallest removes that padding. The rule computes the size of each struct type declared in the package for the analysis target, with types.Sizes, and the size of the same fields ordered by alignment and then size, with zero-size fields first, and reports the type when the difference is at least minimum-saving bytes. By default it reports only struct types whose values the package stores many at a time, where the padding is multiplied: a type used as the element of a slice or array or as the key or value of a map, also inside nested slices, arrays and maps such as [][]T, anywhere in the package, or allocated with &T{} or new(T) inside a loop. Set all-structs to report every struct type. The help lists the field order that gives the smallest size. Field order is also documentation, and it decides the order of encoding/json output, of positional struct literals and of binary encodings, so the rule offers no fix.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryPerformance},
		Options: []OptionMetadata{
			{
				Name: "minimum-saving",
				Summary: "the least number of bytes a better field order must save for a report",
				Kind: OptionInteger,
				Default: &minimumSaving,
				Minimum: &one,
			},
			{
				Name: "all-structs",
				Summary: "report every struct type, not only those stored many at a time",
				Kind: OptionBoolean,
				Default: &allStructs,
			},
		},
		KnownLimitations: []string{
			"Only uses inside the package are seen: an exported struct type that other packages store in slices or maps is not reported unless all-structs is set.",
			"A slice of pointers, such as []*T, does not count as storing T many at a time, although each element is still allocated with its padding.",
			"Sizes are those of the analysis target, the host by default; a struct that packs well on 64-bit targets can still waste padding on 32-bit ones, and the reverse.",
			"The order only minimizes size; it does not keep fields that are used together next to each other, which can matter more for cache behavior.",
			"Struct types with a field whose size depends on a type parameter and struct types with a structs.HostLayout field, whose layout is fixed on purpose, are skipped, as are defined types whose fields come from another type, test files, generated files and packages with type errors.",
			"The order can move a 64-bit field that sync/atomic functions use off the first word on 32-bit targets, where only the first word of an allocation is 64-bit aligned; use atomic.Int64 or atomic.Uint64 for such fields, and see misaligned-atomic-field.",
			"A struct value made with T{} in a loop and kept on the stack does not count; only &T{}, new(T) and slice, array and map element types do.",
		},
		Examples: []Example{
			{
				Title: "Order fields from the largest alignment to the smallest",
				Incorrect: "type entry struct {\n\tactive bool\n\tid     int64\n\tseen   bool\n\tcount  int64\n}\n\nvar entries []entry",
				Correct: "type entry struct {\n\tid     int64\n\tcount  int64\n\tactive bool\n\tseen   bool\n}\n\nvar entries []entry",
			},
		},
	}
}

func (structFieldPaddingRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Sizes() == nil {
		return nil, fmt.Errorf("%s requires package types and sizes", structFieldPaddingID)
	}
	minimumSaving, found := ctx.IntegerOption("minimum-saving")
	if !found {
		return nil, fmt.Errorf(
			"%s requires the minimum-saving option",
			structFieldPaddingID,
		)
	}
	allStructs, found := ctx.BooleanOption("all-structs")
	if !found {
		return nil, fmt.Errorf("%s requires the all-structs option", structFieldPaddingID)
	}
	if !slices.ContainsFunc(
		ctx.Files(),
		func(file PackageFile) bool {
			return file.Target() &&
				file.Syntax() != nil &&
				!isTestFilePath(file.Source().Path())
		},
	) {
		return nil, nil
	}
	info := ctx.Info()
	var stored map[*types.TypeName]bool
	if !allStructs {
		stored = structsStoredManyAtATime(ctx)
	}
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() || file.Syntax() == nil || isTestFilePath(file.Source().Path()) {
			continue
		}
		var failure error
		ast.Inspect(
			file.Syntax(),
			func(node ast.Node) bool {
				typeSpec, isType := node.(*ast.TypeSpec)
				if failure != nil || !isType {
					return failure == nil
				}
				// Only a struct written in this declaration can be reordered
				// here; a defined type such as type b a reuses a's fields.
				if _, written := ast.Unparen(typeSpec.Type).(*ast.StructType);
					!written || typeSpec.Assign.IsValid() {
					return true
				}
				name, _ := info.Defs[typeSpec.Name].(*types.TypeName)
				if name == nil || !allStructs && !stored[name] {
					return true
				}
				structure, isStruct := name.Type().Underlying().(*types.Struct)
				if !isStruct {
					return true
				}
				padding, padded := structPadding(
					ctx.Sizes(),
					ctx.Package(),
					structure,
				)
				if !padded || padding.current - padding.optimal < minimumSaving {
					return true
				}
				range_, err := file.Range(typeSpec.Name)
				if err != nil {
					failure = err
					return false
				}
				findings = append(
					findings,
					PackageFinding{
						File: file,
						Finding: Finding{
							MessageKey: structFieldPaddingID,
							Message: fmt.Sprintf(
								"struct %s is %d bytes, but ordering its fields by alignment makes it %d",
								name.Name(),
								padding.current,
								padding.optimal,
							),
							Range: range_,
							Help: "order the fields as " +
								strings.Join(padding.order, ", "),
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

// structLayout is a struct's size in declaration order and in the order that
// minimizes it.
type structLayout struct {
	current int64
	optimal int64
	// order names the fields in the order that minimizes the size, with _
	// and the type for blank fields and the type name for embedded ones.
	order []string
}

// structPadding returns the struct's size and smallest size. It reports
// false for a struct whose size depends on a type parameter or whose layout
// a structs.HostLayout field fixes.
func structPadding(
	sizes types.Sizes,
	package_ *types.Package,
	structure *types.Struct,
) (structLayout, bool) {
	fields := make([]*types.Var, structure.NumFields())
	for index := range fields {
		field := structure.Field(index)
		if atomicSizeDependsOnTypeParameter(field.Type()) || isHostLayout(field.Type()) {
			return structLayout{}, false
		}
		fields[index] = field
	}
	ordered := slices.Clone(fields)
	slices.SortStableFunc(
		ordered,
		func(left, right *types.Var) int {
			leftSize, rightSize := sizes.Sizeof(left.Type()), sizes.Sizeof(right.Type())
			if (leftSize == 0) != (rightSize == 0) {
				if leftSize == 0 {
					return -1
				}
				return 1
			}
			leftAlignment, rightAlignment := sizes.Alignof(
				left.Type(),
			), sizes.Alignof(right.Type())
			if leftAlignment != rightAlignment {
				return cmp.Compare(rightAlignment, leftAlignment)
			}
			return cmp.Compare(rightSize, leftSize)
		},
	)
	layout := structLayout{
		current: sizes.Sizeof(structure),
		optimal: sizes.Sizeof(types.NewStruct(ordered, nil)),
	}
	if layout.optimal >= layout.current {
		return layout, true
	}
	for _, field := range ordered {
		name := field.Name()
		if name == "_" {
			name += " " +
				types.TypeString(
					field.Type(),
					func(other *types.Package) string {
						if other == package_ {
							return ""
						}
						return other.Name()
					},
				)
		}
		layout.order = append(layout.order, name)
	}
	return layout, true
}

// isHostLayout reports whether a field type is structs.HostLayout, which
// marks a struct whose layout must follow the host platform's.
func isHostLayout(type_ types.Type) bool {
	named, isNamed := types.Unalias(type_).(*types.Named)
	return isNamed &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "structs" &&
		named.Obj().Name() == "HostLayout"
}

// structsStoredManyAtATime returns the struct types declared in the package
// that it uses as the element of a slice or array, the key or value of a
// map, at any depth of nested containers, or allocates with &T{} or new(T)
// inside a loop.
func structsStoredManyAtATime(ctx *PackageContext) map[*types.TypeName]bool {
	info := ctx.Info()
	stored := make(map[*types.TypeName]bool)
	declared := func(type_ types.Type) *types.TypeName {
		named, isNamed := types.Unalias(type_).(*types.Named)
		if !isNamed || named.Obj().Pkg() != ctx.Package() {
			return nil
		}
		return named.Origin().Obj()
	}
	mark := func(type_ types.Type) {
		if name := declared(type_); name != nil {
			stored[name] = true
		}
	}
	var collect func(types.Type)
	collect = func(type_ types.Type) {
		var elements []types.Type
		switch container := types.Unalias(type_).(type) {
		case *types.Slice:
			elements = []types.Type{container.Elem()}
		case *types.Array:
			elements = []types.Type{container.Elem()}
		case *types.Map:
			elements = []types.Type{container.Key(), container.Elem()}
		}
		for _, element := range elements {
			mark(element)
			collect(element)
		}
	}
	for _, value := range info.Types {
		collect(value.Type)
	}
	for _, object := range info.Defs {
		if variable, isVariable := object.(*types.Var); isVariable {
			collect(variable.Type())
		}
	}
	allocation := func(inner ast.Node) bool {
		switch inner := inner.(type) {
		case *ast.UnaryExpr:
			if literal, isLiteral := ast.Unparen(inner.X).(*ast.CompositeLit);
				isLiteral && inner.Op == token.AND {
				mark(info.TypeOf(literal))
			}
		case *ast.CallExpr:
			if builtin, isBuiltin := typeutil.Callee(info, inner).(*types.Builtin);
				isBuiltin && builtin.Name() == "new" && len(inner.Args) == 1 {
				mark(info.TypeOf(inner.Args[0]))
			}
		}
		return true
	}
	for _, file := range ctx.Files() {
		if file.Syntax() == nil {
			continue
		}
		var outer func(ast.Node) bool
		outer = func(node ast.Node) bool {
			var body *ast.BlockStmt
			var header []ast.Node
			switch loop := node.(type) {
			case *ast.ForStmt:
				body = loop.Body
				header = []ast.Node{loop.Init, loop.Cond, loop.Post}
			case *ast.RangeStmt:
				body = loop.Body
				header = []ast.Node{loop.Key, loop.Value, loop.X}
			default:
				return true
			}
			ast.Inspect(body, allocation)
			// The body walk already covered nested loops; the header runs
			// once per loop and can hold function literals with loops.
			for _, part := range header {
				if part != nil {
					ast.Inspect(part, outer)
				}
			}
			return false
		}
		ast.Inspect(file.Syntax(), outer)
	}
	return stored
}
