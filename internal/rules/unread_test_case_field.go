package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
	"strings"

	"golang.org/x/tools/go/types/typeutil"
)

const unreadTestCaseFieldID = "unread-test-case-field"

type unreadTestCaseFieldRule struct{}

// NewUnreadTestCaseFieldRule constructs the rule for case-table fields that
// a test sets and never reads.
func NewUnreadTestCaseFieldRule() Rule {
	return unreadTestCaseFieldRule{}
}

func (unreadTestCaseFieldRule) Metadata() Metadata {
	return Metadata{
		ID: unreadTestCaseFieldID,
		Summary: "detects case-table fields that a test sets and never reads",
		Documentation: "A table-driven test lists its cases as struct values. When a field, such as the expected result want or a per-case assert function, is set in the table but never read, the test never checks it and passes whatever the code does; the reader sees an expected value and assumes it is compared. The rule reports a field of a struct type declared in a _test.go file, anonymous or named, that a slice, array or map literal in a test file sets, when no selector anywhere in the package reads the field and no value that can reach the struct leaves the selectors' view, such as by being passed to a function from another package, converted to an interface, compared whole, or carried out inside another struct, a function or a generic type.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCompositeLit},
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"A read is any selector of the field anywhere in the package, other than as the target of a plain assignment, so a read in a helper, a method or a closure counts, including a field used only to name a subtest.",
			"The struct is left alone when any value whose type can reach it, such as a pointer, slice, array, map or channel of it, a struct with a field of it, a function that takes or returns it, a tuple, or a generic type instantiated with it, is used anywhere other than to select a field or method, to index, to range with the same key and element types, to dereference or take its address, to assign or return it as the same type, to place it in a literal element or field of the same type, or to pass it to len, cap, append, copy or delete or to an in-package function or method expression whose parameter has the same type. A map key or an == comparison reads every field, and code that receives it otherwise, such as cmp.Diff, fmt or a generic helper, may read every field. A struct reachable from an exported package-level name is left alone too, since the external test package may read it.",
			"Reads and escapes in any instantiation of a generic case type count for all of them. Embedded fields and blank fields are not reported, and neither are struct types declared outside _test.go files, whose fields belong to the code under test.",
			"No fix is offered, because whether to check the field or delete it is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Compare the expected value",
				Incorrect: "tests := []struct {\n\tin   string\n\twant int\n}{{\"a\", 1}}\nfor _, tt := range tests {\n\tif _, err := Parse(tt.in); err != nil {\n\t\tt.Fatal(err)\n\t}\n}",
				Correct: "tests := []struct {\n\tin   string\n\twant int\n}{{\"a\", 1}}\nfor _, tt := range tests {\n\tgot, err := Parse(tt.in)\n\tif err != nil || got != tt.want {\n\t\tt.Fatalf(\"Parse(%q) = %d, %v, want %d\", tt.in, got, err, tt.want)\n\t}\n}",
			},
		},
	}
}

func (unreadTestCaseFieldRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	literal, _ := node.(*ast.CompositeLit)
	if literal == nil ||
		ctx == nil ||
		ctx.Info() == nil ||
		ctx.File() == nil ||
		ctx.PackageSyntax() == nil {
		return nil, fmt.Errorf(
			"%s requires a composite literal, type information and package syntax",
			unreadTestCaseFieldID,
		)
	}
	if !isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	caseType := tableCaseStruct(ctx.Info().TypeOf(literal))
	if caseType == nil || !declaredInTestFile(ctx, caseType) {
		return nil, nil
	}
	usage := packageCaseFieldUsage(ctx)
	if usage.escaped.At(caseKey(caseType)) != nil {
		return nil, nil
	}
	structure := caseType.Underlying().(*types.Struct)
	findings := make([]Finding, 0)
	for index := range structure.NumFields() {
		field := structure.Field(index)
		if field.Embedded() || field.Name() == "_" || usage.fieldRead(caseType, index) {
			continue
		}
		at := firstFieldWrite(ctx.Info(), literal, structure, index)
		if at == nil {
			continue
		}
		range_, err := ctx.Range(at)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: unreadTestCaseFieldID,
				Message: fmt.Sprintf(
					"field %s is set in this case table but never read, so the test never checks it",
					field.Name(),
				),
				Range: range_,
				Help: "compare or use the field in the test, or delete it from the case struct",
			},
		)
	}
	return findings, nil
}

// tableCaseStruct returns the struct type of a slice, array or map literal's
// elements, values or pointers to values, or nil.
func tableCaseStruct(type_ types.Type) types.Type {
	var element types.Type
	switch value := types.Unalias(type_).Underlying().(type) {
	case *types.Slice:
		element = value.Elem()
	case *types.Array:
		element = value.Elem()
	case *types.Map:
		element = value.Elem()
	default:
		return nil
	}
	if pointer, ok := types.Unalias(element).(*types.Pointer); ok {
		element = pointer.Elem()
	}
	element = types.Unalias(element)
	if _, ok := element.Underlying().(*types.Struct); !ok {
		return nil
	}
	return element
}

// declaredInTestFile reports whether a struct type is anonymous, and so
// written in the test file that holds the table, or named in a _test.go
// file.
func declaredInTestFile(ctx *TypesContext, caseType types.Type) bool {
	named, ok := caseType.(*types.Named)
	if !ok {
		return true
	}
	return isTestFilePath(ctx.fileSet.PositionFor(named.Obj().Pos(), false).Filename)
}

// firstFieldWrite returns the first key or value of the table's elements
// that sets the field, or nil.
func firstFieldWrite(
	info *types.Info,
	table *ast.CompositeLit,
	structure *types.Struct,
	index int,
) ast.Node {
	for _, element := range table.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			element = pair.Value
		}
		if unary, ok := ast.Unparen(element).(*ast.UnaryExpr); ok && unary.Op == token.AND {
			element = unary.X
		}
		value, _ := ast.Unparen(element).(*ast.CompositeLit)
		if value == nil {
			continue
		}
		for position, item := range value.Elts {
			pair, keyed := item.(*ast.KeyValueExpr)
			if !keyed && len(value.Elts) == structure.NumFields() && position == index {
				return item
			}
			if keyed && info.Uses[pair.Key.(*ast.Ident)] == structure.Field(index) {
				return pair.Key
			}
		}
	}
	return nil
}

// caseFieldUsage records, for one package, the struct fields some selector
// reads, as a set of field indexes by struct type, and the struct types whose
// values code may read without a selector. Struct types are matched by
// identity, so a helper whose parameter repeats an anonymous case struct
// reads the table's fields.
type caseFieldUsage struct {
	read *typeutil.Map
	escaped *typeutil.Map
	// mentions caches, by type, the struct types a value of it can reach.
	mentions *typeutil.Map
}

func (u caseFieldUsage) fieldRead(caseType types.Type, index int) bool {
	fields, _ := u.read.At(caseKey(caseType)).(map[int]bool)
	return fields[index]
}

func packageCaseFieldUsage(ctx *TypesContext) caseFieldUsage {
	return ctx.PackageSyntax().memoized(
		unreadTestCaseFieldID,
		func() any {
			usage := caseFieldUsage{
				read: new(typeutil.Map),
				escaped: new(typeutil.Map),
				mentions: new(typeutil.Map),
			}
			syntax := ctx.PackageSyntax()
			for index := range syntax.Len() {
				usage.scan(ctx.Info(), ctx.Package(), syntax.At(index))
			}
			usage.escapeExported(ctx.Package())
			return usage
		},
	).(caseFieldUsage)
}

func (u caseFieldUsage) scan(info *types.Info, package_ *types.Package, file *ast.File) {
	var stack []ast.Node
	ast.Inspect(
		file,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			expression, ok := node.(ast.Expr)
			if !ok {
				return true
			}
			if selector, ok := expression.(*ast.SelectorExpr);
				ok && !assignmentTarget(stack) {
				u.markRead(info.Selections[selector])
			}
			value, typed := info.Types[expression]
			if !typed || !value.IsValue() {
				return true
			}
			mentioned := u.structsIn(value.Type, package_)
			if len(mentioned) != 0 &&
				!caseValueStaysVisible(info, package_, stack, value.Type) {
				for _, structure := range mentioned {
					u.escaped.Set(caseKey(structure), true)
				}
			}
			return true
		},
	)
}

// escapeExported marks every struct an exported package-level object can
// reach as escaped, since an external test package, which is analyzed on
// its own, may read its fields, as with a case table exported from
// export_test.go.
func (u caseFieldUsage) escapeExported(package_ *types.Package) {
	if strings.HasSuffix(package_.Name(), "_test") {
		return
	}
	scope := package_.Scope()
	for _, name := range scope.Names() {
		object := scope.Lookup(name)
		if !object.Exported() {
			continue
		}
		for _, structure := range u.structsIn(object.Type(), package_) {
			u.escaped.Set(caseKey(structure), true)
		}
		named, ok := object.Type().(*types.Named)
		if !ok {
			continue
		}
		for method := range named.Methods() {
			if method.Exported() {
				for _, structure := range u.structsIn(method.Type(), package_) {
					u.escaped.Set(caseKey(structure), true)
				}
			}
		}
	}
}

// structsIn returns the struct types a value of the type can reach: the
// type itself, its elements, fields, function parameters and results, and
// the type arguments of a generic type, so a case that goes out inside a
// function, an options struct or a generic container counts as leaving.
// Types from other packages are followed only through their type arguments.
func (u caseFieldUsage) structsIn(type_ types.Type, package_ *types.Package) []types.Type {
	if cached, found := u.mentions.At(type_).([]types.Type); found {
		return cached
	}
	var found []types.Type
	visited := new(typeutil.Map)
	var walk func(types.Type)
	walk = func(type_ types.Type) {
		if visited.At(type_) != nil {
			return
		}
		visited.Set(type_, true)
		switch value := types.Unalias(type_).(type) {
		case *types.Named:
			for argument := range value.TypeArgs().Types() {
				walk(argument)
			}
			if value.Obj().Pkg() == package_ {
				if _, ok := value.Underlying().(*types.Struct); ok {
					found = append(found, value)
				}
				walk(value.Underlying())
			}
		case *types.Struct:
			found = append(found, value)
			for field := range value.Fields() {
				walk(field.Type())
			}
		case *types.Pointer:
			walk(value.Elem())
		case *types.Slice:
			walk(value.Elem())
		case *types.Array:
			walk(value.Elem())
		case *types.Chan:
			walk(value.Elem())
		case *types.Map:
			walk(value.Key())
			walk(value.Elem())
		case *types.Signature:
			walk(value.Params())
			walk(value.Results())
		case *types.Tuple:
			for variable := range value.Variables() {
				walk(variable.Type())
			}
		}
	}
	walk(type_)
	u.mentions.Set(type_, found)
	return found
}

// markRead records the field a selection reads under the struct type that
// declares it, following embedded fields for a promoted field.
func (u caseFieldUsage) markRead(selection *types.Selection) {
	if selection == nil || selection.Kind() != types.FieldVal {
		return
	}
	container := selection.Recv()
	path := selection.Index()
	for _, step := range path[:len(path) - 1] {
		container = dereferenced(container).Underlying().(*types.Struct).Field(step).Type()
	}
	container = caseKey(dereferenced(container))
	fields, _ := u.read.At(container).(map[int]bool)
	if fields == nil {
		fields = make(map[int]bool)
		u.read.Set(container, fields)
	}
	fields[path[len(path) - 1]] = true
}

// caseKey returns the generic origin of a named type, so a read or escape
// in any instantiation, such as inside a method of the generic type, counts
// for all of them.
func caseKey(type_ types.Type) types.Type {
	if named, ok := type_.(*types.Named); ok {
		return named.Origin()
	}
	return type_
}

func dereferenced(type_ types.Type) types.Type {
	if pointer, ok := types.Unalias(type_).Underlying().(*types.Pointer); ok {
		return types.Unalias(pointer.Elem())
	}
	return types.Unalias(type_)
}

// assignmentTarget reports whether the expression at the top of the stack
// is a target of a plain assignment, which writes the field without reading
// it.
func assignmentTarget(stack []ast.Node) bool {
	assignment, ok := stack[len(stack) - 2].(*ast.AssignStmt)
	if !ok || assignment.Tok != token.ASSIGN {
		return false
	}
	for _, target := range assignment.Lhs {
		if target == stack[len(stack) - 1] {
			return true
		}
	}
	return false
}

// caseValueStaysVisible reports whether a value of a case type, or of a
// type holding one, goes only where its field reads stay selectors.
func caseValueStaysVisible(
	info *types.Info,
	package_ *types.Package,
	stack []ast.Node,
	type_ types.Type,
) bool {
	value := stack[len(stack) - 1].(ast.Expr)
	switch parent := stack[len(stack) - 2].(type) {
	case *ast.SelectorExpr, *ast.StarExpr, *ast.ParenExpr:
		return true
	case *ast.IndexExpr:
		// A map key is hashed and compared whole, which reads every field.
		return value == parent.X
	case *ast.RangeStmt:
		return rangeKeepsTypes(info, parent)
	case *ast.KeyValueExpr:
		return keyedSameType(info, stack, parent, value, type_)
	case *ast.UnaryExpr:
		return parent.Op == token.AND
	case *ast.CompositeLit:
		element := tableElement(info.TypeOf(parent))
		return value == parent.Type || element != nil && types.Identical(element, type_)
	case *ast.AssignStmt:
		return sameTypedSlot(info, parent.Lhs, parent.Rhs, value, type_)
	case *ast.ValueSpec:
		return parent.Type == nil || types.Identical(info.TypeOf(parent.Type), type_)
	case *ast.ReturnStmt:
		return returnsSameType(info, stack, parent, value, type_)
	case *ast.CallExpr:
		return passedAsSameType(info, package_, parent, value, type_)
	}
	return false
}

// keyedSameType reports whether a keyed value goes into a field or element
// of the same type. A map key is hashed and compared whole, so it leaves.
func keyedSameType(
	info *types.Info,
	stack []ast.Node,
	pair *ast.KeyValueExpr,
	value ast.Expr,
	type_ types.Type,
) bool {
	literal := info.TypeOf(stack[len(stack) - 3].(*ast.CompositeLit))
	if value == pair.Key {
		return false
	}
	if element := tableElement(literal); element != nil {
		return types.Identical(element, type_)
	}
	key, _ := pair.Key.(*ast.Ident)
	field, _ := info.Uses[key].(*types.Var)
	return field != nil && types.Identical(field.Type(), type_)
}

// holds reports whether an assignment target keeps a value's type: it is
// absent, the blank identifier, or of the identical type.
func holds(info *types.Info, target ast.Expr, type_ types.Type) bool {
	if identifier, ok := target.(*ast.Ident); target == nil || ok && identifier.Name == "_" {
		return true
	}
	return types.Identical(info.TypeOf(target), type_)
}

// rangeKeepsTypes reports whether a range statement that assigns to
// existing variables keeps the key and element types, so a case is not
// converted to an interface on the way.
func rangeKeepsTypes(info *types.Info, statement *ast.RangeStmt) bool {
	if statement.Tok != token.ASSIGN {
		return true
	}
	var key, element types.Type
	switch value := types.Unalias(info.TypeOf(statement.X)).Underlying().(type) {
	case *types.Map:
		key, element = value.Key(), value.Elem()
	case *types.Slice:
		key, element = types.Typ[types.Int], value.Elem()
	case *types.Array:
		key, element = types.Typ[types.Int], value.Elem()
	default:
		return false
	}
	return holds(info, statement.Key, key) && holds(info, statement.Value, element)
}

// tableElement returns the element or value type of a slice, array or map
// type, or nil.
func tableElement(type_ types.Type) types.Type {
	switch value := types.Unalias(type_).Underlying().(type) {
	case *types.Slice:
		return value.Elem()
	case *types.Array:
		return value.Elem()
	case *types.Map:
		return value.Elem()
	}
	return nil
}

// sameTypedSlot reports whether the value is assigned to a target of the
// same type, or is itself a target.
func sameTypedSlot(
	info *types.Info,
	targets []ast.Expr,
	values []ast.Expr,
	value ast.Expr,
	type_ types.Type,
) bool {
	if slices.Contains(targets, value) {
		return true
	}
	if tuple, ok := type_.(*types.Tuple); ok {
		// A multi-result call fills every target in order.
		for index, target := range targets {
			if !holds(info, target, tuple.At(index).Type()) {
				return false
			}
		}
		return true
	}
	return holds(info, targets[slices.Index(values, value)], type_)
}

// returnsSameType reports whether a returned value is returned as a result
// of the same type.
func returnsSameType(
	info *types.Info,
	stack []ast.Node,
	statement *ast.ReturnStmt,
	value ast.Expr,
	type_ types.Type,
) bool {
	var signature types.Type
	for index := len(stack) - 3; signature == nil; index-- {
		switch enclosing := stack[index].(type) {
		case *ast.FuncDecl:
			signature = info.Defs[enclosing.Name].Type()
		case *ast.FuncLit:
			signature = info.TypeOf(enclosing)
		}
	}
	results := signature.(*types.Signature).Results()
	if _, ok := type_.(*types.Tuple); ok {
		return types.Identical(results, type_)
	}
	return types.Identical(results.At(slices.Index(statement.Results, value)).Type(), type_)
}

// passedAsSameType reports whether a call argument goes to a builtin that
// only moves values, or to an in-package function parameter of the same
// type.
func passedAsSameType(
	info *types.Info,
	package_ *types.Package,
	call *ast.CallExpr,
	value ast.Expr,
	type_ types.Type,
) bool {
	if value == call.Fun {
		// Calling a function whose signature mentions the case passes
		// nothing by itself; the arguments are checked on their own.
		return true
	}
	if builtin, ok := info.Uses[calleeIdentifier(call.Fun)].(*types.Builtin); ok {
		switch builtin.Name() {
		case "append", "cap", "copy", "delete", "len":
			return true
		}
		return false
	}
	function, _ := restrictionCallObject(info, call).(*types.Func)
	if _, tuple := type_.(*types.Tuple);
		tuple || function == nil || function.Pkg() != package_ {
		return false
	}
	// A method expression, such as T.M(x, y), passes its receiver first.
	signature := function.Type().(*types.Signature)
	var parameters []types.Type
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selection := info.Selections[selector];
		selection != nil && selection.Kind() == types.MethodExpr {
		parameters = append(parameters, signature.Recv().Type())
	}
	for variable := range signature.Params().Variables() {
		parameters = append(parameters, variable.Type())
	}
	// A variadic parameter's type is a slice, so a value passed to it
	// counts as leaving.
	index := min(slices.Index(call.Args, value), len(parameters) - 1)
	return types.Identical(parameters[index], type_)
}
