package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"

	"github.com/faustbrian/glippy/internal/source"
)

const largeValueCopyID = "large-value-copy"

// largeValueCopyParameterSize and largeValueCopyRangeSize are the default
// sizes, in bytes, from which a parameter or receiver and a range value are
// reported. They are gocritic's hugeParam and rangeValCopy defaults.
const (
	largeValueCopyParameterSize = 80
	largeValueCopyRangeSize = 128
)

type largeValueCopyRule struct{}

// NewLargeValueCopyRule constructs the rule that reports parameters,
// receivers and range values that copy a large value the code only reads.
func NewLargeValueCopyRule() Rule {
	return largeValueCopyRule{}
}

func (largeValueCopyRule) Metadata() Metadata {
	parameterSize := IntegerOption(largeValueCopyParameterSize)
	rangeSize := IntegerOption(largeValueCopyRangeSize)
	one := int64(1)
	return Metadata{
		ID: largeValueCopyID,
		Summary: "detects large values copied into parameters, receivers and range variables that are only read",
		Documentation: "Go passes arguments and receivers by value and copies each element into the value variable of a range loop, so a large struct or array is copied on every call or iteration. When the function or loop only reads the value, a pointer, or an index into the slice, does the same work without the copy. The rule reports a named parameter or receiver of a function declaration or method with a body whose type is at least parameter-size bytes, 80 by default, and the value variable that a range over a slice, an array or a pointer to an array declares when its type is at least range-size bytes, 128 by default, using types.Sizes for the analysis target. The defaults are gocritic's hugeParam and rangeValCopy thresholds. A value that the function or loop body changes, by assigning to it or to a part of it, taking its address or the address of a part, slicing an array in it, calling a pointer-receiver method on it, or using it in a function literal, is copied on purpose and not reported. So is a range value when the loop body changes the ranged slice or array, or reassigns the variable it comes from, since reading the element in place would then see the change. Interface values, values whose size depends on a type parameter, receivers of String, Error and the other methods that formatting, errors, logging, encoding and database drivers look up on values, function literal parameters, blank or unnamed parameters and receivers, and range values over maps, channels, strings, integers and functions, which a pointer cannot avoid copying, are not reported either.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryPerformance},
		Options: []OptionMetadata{
			{
				Name: "parameter-size",
				Summary: "the size in bytes from which a parameter or receiver is reported",
				Kind: OptionInteger,
				Default: &parameterSize,
				Minimum: &one,
			},
			{
				Name: "range-size",
				Summary: "the size in bytes from which a range value variable is reported",
				Kind: OptionInteger,
				Default: &rangeSize,
				Minimum: &one,
			},
		},
		KnownLimitations: []string{
			"Changing a parameter or receiver to a pointer changes the function's signature: an exported function's callers, a method that must keep a value receiver so that values of its type satisfy an interface, and a function that must match a function type all need the value, and the rule cannot tell them apart; only receivers of methods named String, GoString, Format, Error, Unwrap, Is, As, LogValue, Value and the Marshal and Append encoding methods are left alone, whatever their signatures.",
			"Function literal parameters are not checked, since the function a literal is passed to usually fixes their types, and go and defer copy their arguments on purpose.",
			"The compiler may avoid some copies, for example when it inlines a small function, so a report is about the code as written, not a measured cost.",
			"Only changes made in the body itself are seen: a call that changes the ranged slice, or the original value behind a parameter, while the body reads the copy is not followed.",
			"A range over a value whose type is a type parameter, such as S ~[]T, is not checked.",
			"Sizes are those of the analysis target, the host by default, and the message names the size, so a run over several targets with different sizes reports the same copy once per size.",
			"Test files, generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Range over the index and read the element in place",
				Incorrect: "for _, order := range orders {\n\ttotal += order.Amount\n}",
				Correct: "for index := range orders {\n\ttotal += orders[index].Amount\n}",
			},
			{
				Title: "Pass a large struct by pointer",
				Incorrect: "func render(page Page) string {\n\treturn page.Title\n}",
				Correct: "func render(page *Page) string {\n\treturn page.Title\n}",
			},
		},
	}
}

func (largeValueCopyRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Sizes() == nil {
		return nil, fmt.Errorf("%s requires package types and sizes", largeValueCopyID)
	}
	parameterSize, found := ctx.IntegerOption("parameter-size")
	if !found {
		return nil, fmt.Errorf("%s requires the parameter-size option", largeValueCopyID)
	}
	rangeSize, found := ctx.IntegerOption("range-size")
	if !found {
		return nil, fmt.Errorf("%s requires the range-size option", largeValueCopyID)
	}
	check := largeValueCheck{
		info: ctx.Info(),
		sizes: ctx.Sizes(),
		parameterSize: parameterSize,
		rangeSize: rangeSize,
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
				if failure != nil {
					return false
				}
				for _, copy_ := range check.copies(node) {
					range_, err := file.Range(copy_.name)
					if err != nil {
						failure = err
						return false
					}
					findings = append(
						findings,
						PackageFinding{
							File: file,
							Finding: copy_.finding(range_),
						},
					)
				}
				return true
			},
		)
		if failure != nil {
			return nil, failure
		}
	}
	return findings, nil
}

// largeValueCheck finds the large copies of one package.
type largeValueCheck struct {
	info *types.Info
	sizes types.Sizes
	parameterSize int64
	rangeSize int64
}

// largeCopyKind says which variable a large copy fills.
type largeCopyKind int

const (
	largeCopyParameter largeCopyKind = iota
	largeCopyReceiver
	largeCopyRangeValue
)

// largeCopy is one variable that receives a large copy.
type largeCopy struct {
	kind largeCopyKind
	name *ast.Ident
	type_ types.Type
	size int64
}

// copies returns the large copies a function declaration or range statement
// makes into variables its body only reads. Function literal parameters are
// left alone: their types are usually fixed by the function they are passed
// to, and a literal run by go or defer copies its arguments on purpose.
func (c largeValueCheck) copies(node ast.Node) []largeCopy {
	var copies []largeCopy
	switch node := node.(type) {
	case *ast.FuncDecl:
		if node.Body == nil {
			return nil
		}
		if node.Recv != nil && !valueMethodNames[node.Name.Name] {
			copies = c.appendFields(copies, node.Recv, node.Body, largeCopyReceiver)
		}
		copies = c.appendFields(copies, node.Type.Params, node.Body, largeCopyParameter)
	case *ast.RangeStmt:
		name, _ := node.Value.(*ast.Ident)
		if name == nil ||
			node.Tok != token.DEFINE ||
			!rangeCopiesElements(c.info.TypeOf(node.X)) {
			return nil
		}
		// A body that writes the ranged elements, or reassigns the ranged
		// expression or a part of the path to it, would make reading the
		// element in place see the change, so the copy is kept on purpose.
		// A range over a call, a literal or a conversion ranges over a
		// temporary the body cannot write.
		sourceChanged := func() bool {
			source := accessPath(c.info, node.X)
			if source == nil {
				return false
			}
			root, _ := source[0].(*types.Var)
			return root == nil ||
				changedInBody(
					c.info,
					root,
					node.Body,
					func(expression ast.Expr) bool {
						return accessPathsOverlap(
							accessPath(c.info, expression),
							source,
						)
					},
				)
		}
		copies = c.appendVariable(
			copies,
			name,
			node.Body,
			largeCopyRangeValue,
			c.rangeSize,
			sourceChanged,
		)
	}
	return copies
}

// appendFields appends the named parameters or receiver of a field list
// whose values are large and only read in body.
func (c largeValueCheck) appendFields(
	copies []largeCopy,
	fields *ast.FieldList,
	body *ast.BlockStmt,
	kind largeCopyKind,
) []largeCopy {
	if fields == nil {
		return copies
	}
	for _, field := range fields.List {
		for _, name := range field.Names {
			copies = c.appendVariable(copies, name, body, kind, c.parameterSize, nil)
		}
	}
	return copies
}

// appendVariable appends the variable a name declares when its value is at
// least limit bytes, body only reads it, and alsoChanged, when set, reports
// no other reason to keep the copy.
func (c largeValueCheck) appendVariable(
	copies []largeCopy,
	name *ast.Ident,
	body *ast.BlockStmt,
	kind largeCopyKind,
	limit int64,
	alsoChanged func() bool,
) []largeCopy {
	if name.Name == "_" {
		return copies
	}
	variable, _ := c.info.Defs[name].(*types.Var)
	if variable == nil {
		return copies
	}
	type_ := variable.Type()
	if types.IsInterface(type_) || atomicSizeDependsOnTypeParameter(type_) {
		return copies
	}
	switch type_.Underlying().(type) {
	case *types.Struct, *types.Array:
	default:
		return copies
	}
	size := c.sizes.Sizeof(type_)
	if size < limit ||
		alsoChanged != nil && alsoChanged() ||
		changedInBody(
			c.info,
			variable,
			body,
			func(expression ast.Expr) bool {
				return copyRoot(c.info, expression) == variable
			},
		) {
		return copies
	}
	return append(copies, largeCopy{kind: kind, name: name, type_: type_, size: size})
}

// rangeCopiesElements reports whether a range over a value of the type
// copies elements that an index could reach without a copy.
func rangeCopiesElements(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	switch type_ := type_.Underlying().(type) {
	case *types.Slice, *types.Array:
		return true
	case *types.Pointer:
		_, isArray := type_.Elem().Underlying().(*types.Array)
		return isArray
	}
	return false
}

// changedInBody reports whether body may change the variable or a part of
// it, which rooted recognizes: by assigning to it, incrementing it, taking
// its address, slicing an array in it, calling a pointer-receiver method on
// it, or using it in a function literal, where a pointer would change what
// the literal sees.
func changedInBody(
	info *types.Info,
	variable *types.Var,
	body *ast.BlockStmt,
	rooted func(ast.Expr) bool,
) bool {
	changed := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if changed {
				return false
			}
			switch node := node.(type) {
			case *ast.AssignStmt:
				for _, target := range node.Lhs {
					changed = changed || rooted(target)
				}
			case *ast.IncDecStmt:
				changed = rooted(node.X)
			case *ast.RangeStmt:
				if node.Tok == token.ASSIGN {
					changed = node.Key != nil && rooted(node.Key) ||
						node.Value != nil && rooted(node.Value)
				}
			case *ast.UnaryExpr:
				changed = node.Op == token.AND && rooted(node.X)
			case *ast.SliceExpr:
				_, isArray := info.TypeOf(node.X).Underlying().(*types.Array)
				changed = isArray && rooted(node.X)
			case *ast.SelectorExpr:
				selection := info.Selections[node]
				if selection != nil &&
					selection.Kind() != types.FieldVal &&
					rooted(node.X) {
					signature, _ := selection.Obj().Type().(*types.Signature)
					if signature != nil && signature.Recv() != nil {
						_, pointer := signature.Recv().Type().Underlying().(*types.Pointer)
						_, through := info.TypeOf(node.X).Underlying().(*types.Pointer)
						changed = pointer &&
							!through &&
							!selection.Indirect()
					}
				}
			case *ast.FuncLit:
				changed = usesObject(info, node, variable)
				return false
			}
			return !changed
		},
	)
	return changed
}

// copyRoot returns the variable at the root of an expression that names a
// part of a value: a variable, or a field or array element of one, without
// passing through a pointer, slice or map, whose parts live elsewhere.
func copyRoot(info *types.Info, expression ast.Expr) *types.Var {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			variable, _ := info.Uses[current].(*types.Var)
			return variable
		case *ast.SelectorExpr:
			selection := info.Selections[current]
			if selection == nil ||
				selection.Kind() != types.FieldVal ||
				selection.Indirect() {
				return nil
			}
			if _, pointer := info.TypeOf(current.X).Underlying().(*types.Pointer);
				pointer {
				return nil
			}
			expression = current.X
		case *ast.IndexExpr:
			if _, isArray := info.TypeOf(current.X).Underlying().(*types.Array);
				!isArray {
				return nil
			}
			expression = current.X
		default:
			return nil
		}
	}
}

func (c largeCopy) finding(range_ source.Range) Finding {
	finding := Finding{MessageKey: largeValueCopyID, Range: range_}
	typeName := types.TypeString(c.type_, (*types.Package).Name)
	switch c.kind {
	case largeCopyReceiver:
		finding.Message = fmt.Sprintf(
			"receiver %s copies %d bytes of %s on every call",
			c.name.Name,
			c.size,
			typeName,
		)
		finding.Help = "use a pointer receiver"
	case largeCopyParameter:
		finding.Message = fmt.Sprintf(
			"parameter %s copies %d bytes of %s on every call",
			c.name.Name,
			c.size,
			typeName,
		)
		finding.Help = "pass a pointer instead"
	default:
		finding.Message = fmt.Sprintf(
			"range value %s copies %d bytes of %s on every iteration",
			c.name.Name,
			c.size,
			typeName,
		)
		finding.Help = "range over the index and read the element in place"
	}
	return finding
}

// valueMethodNames are the methods that formatting and encoding packages
// find on values: a pointer receiver would hide them from a value of the
// type, so the copy is kept on purpose.
var valueMethodNames = map[string]bool{
	"AppendBinary": true,
	"As": true,
	"AppendText": true,
	"Error": true,
	"Format": true,
	"GoString": true,
	"Is": true,
	"LogValue": true,
	"MarshalBinary": true,
	"MarshalJSON": true,
	"MarshalText": true,
	"MarshalXML": true,
	"MarshalYAML": true,
	"String": true,
	"Unwrap": true,
	"Value": true,
}

// elementsStep marks an index into a slice, array or map in an access path.
type elementsStep struct{}

// accessPath returns the steps from a variable to the storage an expression
// names: the variable, then each field object, elementsStep for an index,
// and nothing for a slice expression, which names the same elements. It
// returns nil for a call or another expression it cannot follow.
func accessPath(info *types.Info, expression ast.Expr) []any {
	switch current := ast.Unparen(expression).(type) {
	case *ast.Ident:
		variable, _ := info.Uses[current].(*types.Var)
		if variable == nil {
			return nil
		}
		return []any{variable}
	case *ast.SelectorExpr:
		selection := info.Selections[current]
		if selection == nil {
			variable, _ := info.Uses[current.Sel].(*types.Var)
			if variable == nil {
				return nil
			}
			return []any{variable}
		}
		if selection.Kind() != types.FieldVal {
			return nil
		}
		base := accessPath(info, current.X)
		if base == nil {
			return nil
		}
		// A promoted field adds one step per embedded field, so c.items
		// and c.inner.items name the same path.
		path := slices.Clip(base)
		type_ := info.TypeOf(current.X)
		for _, index := range selection.Index() {
			if pointer, isPointer := type_.Underlying().(*types.Pointer); isPointer {
				type_ = pointer.Elem()
			}
			structure, isStruct := type_.Underlying().(*types.Struct)
			if !isStruct {
				return nil
			}
			field := structure.Field(index)
			path = append(path, field)
			type_ = field.Type()
		}
		return path
	case *ast.IndexExpr:
		base := accessPath(info, current.X)
		if base == nil {
			return nil
		}
		return append(slices.Clip(base), elementsStep{})
	case *ast.SliceExpr:
		return accessPath(info, current.X)
	case *ast.StarExpr:
		return accessPath(info, current.X)
	}
	return nil
}

// accessPathsOverlap reports whether one access path is a prefix of the other, so
// a write through one can change what the other names.
func accessPathsOverlap(left, right []any) bool {
	if left == nil || right == nil {
		return false
	}
	for index := range min(len(left), len(right)) {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}
