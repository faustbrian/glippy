package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"sort"
	"strings"

	"github.com/faustbrian/glippy/internal/typeset"
)

type unusedIdentifierRule struct{}

// NewUnusedIdentifierRule constructs the rule for unexported package
// identifiers, methods, fields, and local constants and types that nothing
// uses.
func NewUnusedIdentifierRule() Rule {
	return unusedIdentifierRule{}
}

func (unusedIdentifierRule) Metadata() Metadata {
	reportTypeParametersDefault := BooleanOption(false)
	return Metadata{
		ID: "unused-identifier",
		Summary: "detects unexported functions, methods, types, fields, constants, and variables that nothing uses",
		Documentation: "An unexported function, method, type, struct field, constant, or package variable that nothing in its package or the package's tests uses is dead code. It still has to be read, compiled, and maintained, and it often hides a missing call or an unfinished refactor. The rule follows Staticcheck's U1000 semantics: exported identifiers are used, methods that implement an interface seen in the package are used by their type, reading or writing a field uses it, one used constant keeps its whole constant group, and code in generated files counts as used.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		Categories: []Category{CategoryMaintainability, CategorySuspicious},
		TargetMatrix: TargetMatrixMerge{Intersect: true},
		Options: []OptionMetadata{
			{
				Name: "report-type-parameters",
				Summary: "also report type parameters of functions and types that nothing in their declaration uses",
				Kind: OptionBoolean,
				Default: &reportTypeParametersDefault,
			},
		},
		KnownLimitations: []string{
			"Only uses inside the package and its in-package and external tests count; code reached only through reflection, assembly, or a go:linkname directive in another package is reported.",
			"Uses in files the build selection excludes, such as integration tests behind a tag, are not seen, so code used only there is reported unless analysis.targets adds a target that compiles them; a target matrix reports only what every target compiling the file reports.",
			"Package variables are used only when read, or when written while declared in a test file; a variable that is only ever assigned, such as a non-test benchmark sink, is reported.",
			"Type parameters are treated as used by default, as Staticcheck does, because a generic declaration may need a parameter only to constrain its callers, as in a phantom type. With report-type-parameters, a type parameter of a function, or of a type and its methods, is reported when nothing names it: not the signature, the body, another constraint, the type definition, or the matching receiver type parameter of any method. Uses in loaded in-package test files count. Receiver type parameters themselves, parameters named _, and parameters of a declaration already reported unused are never reported.",
			"A method whose signature, or the interface method's, mentions a type parameter counts as implementing that interface method by name, so some unused methods of generic types or behind generic interfaces are not reported.",
			"Functions whose doc comment has a cgo //export directive count as used even outside cgo files, which Staticcheck does not do; this only removes reports.",
			"Any function or method named init, or named main in a main package, counts as used, as in Staticcheck.",
			"No fix is offered because removing a declaration can change behavior through initializers and may be only part of the intended cleanup.",
		},
		Examples: []Example{
			{
				Title: "Remove an unused helper",
				Incorrect: "func parse(raw string) int { return len(raw) }\nfunc legacyParse(raw string) int { return 0 }\n\nfunc Run(raw string) int { return parse(raw) }",
				Correct: "func parse(raw string) int { return len(raw) }\n\nfunc Run(raw string) int { return parse(raw) }",
			},
		},
	}
}

func (unusedIdentifierRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("unused-identifier requires type information")
	}
	reportTypeParameters, found := ctx.BooleanOption("report-type-parameters")
	if !found {
		return nil, fmt.Errorf(
			"unused-identifier requires the report-type-parameters option",
		)
	}
	input := unusedInput{
		fileSet: ctx.FileSet(),
		package_: ctx.Package(),
		info: ctx.Info(),
		files: ctx.Files(),
	}
	// The in-package test variant type-checks every package file together with
	// the internal tests, so its uses are a superset of the plain package's.
	if variant, found := ctx.TestVariant(); found {
		if variant.IllTyped() || variant.Info() == nil || variant.Package() == nil {
			return []PackageFinding{}, nil
		}
		input = unusedInput{
			fileSet: variant.FileSet(),
			package_: variant.Package(),
			info: variant.Info(),
			files: variant.Files(),
		}
	}
	targets := make(map[string]PackageFile)
	for _, file := range ctx.Files() {
		if file.Target() && file.Source() != nil {
			targets[file.Source().Path()] = file
		}
	}
	findings := make([]PackageFinding, 0)
	unused := newUnusedGraph(input).unusedObjects()
	if reportTypeParameters {
		parameters, err := unusedTypeParameters(ctx, input, unused)
		if err != nil {
			return nil, err
		}
		findings = append(findings, parameters...)
	}
	for _, object := range unused {
		position := input.fileSet.PositionFor(object.Pos(), false)
		file, found := targets[position.Filename]
		if !found {
			continue
		}
		tokenFile := ctx.FileSet().File(file.Syntax().Pos())
		if tokenFile == nil {
			return nil, fmt.Errorf(
				"unused-identifier target file has no position mapping",
			)
		}
		start := tokenFile.Pos(position.Offset)
		range_, err := file.PositionRange(start, start + token.Pos(len(object.Name())))
		if err != nil {
			return nil, err
		}
		kind, name := unusedObjectDescription(object)
		findings = append(
			findings,
			PackageFinding{
				File: file,
				Finding: Finding{
					MessageKey: "unused-identifier",
					Message: fmt.Sprintf("%s %s is unused", kind, name),
					Range: range_,
					Help: "remove the unused " + kind + " or use it",
				},
			},
		)
	}
	return findings, nil
}

type unusedInput struct {
	fileSet *token.FileSet
	package_ *types.Package
	info *types.Info
	files []PackageFile
}

// unusedGraph records which package objects use which others. The nil object
// is the root: everything it reaches is used. Owned objects, such as the
// fields of a type or the local declarations of a function, are not reported
// when their owner is itself unused.
type unusedGraph struct {
	input unusedInput
	nodes map[types.Object]struct{}
	order []types.Object
	uses map[types.Object][]types.Object
	owns map[types.Object][]types.Object
	namedTypes []*types.TypeName
	interfaces []*types.Interface
}

func newUnusedGraph(input unusedInput) *unusedGraph {
	graph := &unusedGraph{
		input: input,
		nodes: make(map[types.Object]struct{}),
		uses: make(map[types.Object][]types.Object),
		owns: make(map[types.Object][]types.Object),
	}
	graph.build()
	return graph
}

func (g *unusedGraph) local(object types.Object) bool {
	return object != nil && object.Pkg() != nil && object.Pkg() == g.input.package_
}

func (g *unusedGraph) node(object types.Object) types.Object {
	if object == nil {
		return nil
	}
	switch value := object.(type) {
	case *types.Var:
		object = value.Origin()
	case *types.Func:
		object = value.Origin()
	}
	if _, found := g.nodes[object]; !found {
		g.nodes[object] = struct{}{}
		g.order = append(g.order, object)
	}
	return object
}

func (g *unusedGraph) see(object, owner types.Object) {
	if !g.local(object) {
		return
	}
	object = g.node(object)
	if owner != nil {
		owner = g.node(owner)
		g.owns[owner] = append(g.owns[owner], object)
	}
}

func (g *unusedGraph) use(used, by types.Object) {
	if used == nil || !g.local(used) || (by != nil && !g.local(by)) {
		return
	}
	if _, irrelevant := used.(*types.PkgName); irrelevant {
		return
	}
	used = g.node(used)
	by = g.node(by)
	g.uses[by] = append(g.uses[by], used)
}

func (g *unusedGraph) build() {
	generated := make(map[string]bool)
	for _, file := range g.input.files {
		syntax := file.Syntax()
		if syntax == nil {
			continue
		}
		if file.Source() != nil && file.Source().Metadata().Generated {
			generated[g.input.fileSet.PositionFor(syntax.Pos(), false).Filename] = true
		}
		for _, group := range syntax.Comments {
			for _, comment := range group.List {
				// Packages use symbols linked with go:linkname.
				fields := strings.Fields(comment.Text)
				if len(fields) == 3 && fields[0] == "//go:linkname" {
					g.use(g.input.package_.Scope().Lookup(fields[1]), nil)
				}
			}
		}
	}
	for _, file := range g.input.files {
		if syntax := file.Syntax(); syntax != nil {
			for _, declaration := range syntax.Decls {
				g.decl(declaration, nil)
			}
		}
	}
	// Objects declared in generated files are used.
	for _, object := range g.order {
		if generated[g.input.fileSet.PositionFor(object.Pos(), false).Filename] {
			g.use(object, nil)
		}
	}
	interfaces := make(map[*types.Interface]struct{}, len(g.interfaces))
	for _, interface_ := range g.interfaces {
		interfaces[interface_] = struct{}{}
	}
	for _, instance := range g.input.info.Instances {
		if named, ok := instance.Type.(*types.Named); ok && g.local(named.Obj()) {
			if interface_, ok := named.Underlying().(*types.Interface); ok {
				interfaces[interface_] = struct{}{}
			}
		}
	}
	ordered := make([]*types.Interface, 0, len(interfaces))
	for interface_ := range interfaces {
		ordered = append(ordered, interface_)
	}
	for _, named := range g.namedTypes {
		g.methodSetUses(named, types.NewMethodSet(named.Type()), ordered)
		g.methodSetUses(named, types.NewMethodSet(types.NewPointer(named.Type())), ordered)
	}
}

// methodSetUses records that a named type uses its exported methods and the
// methods that implement any interface seen in the package.
func (g *unusedGraph) methodSetUses(
	named *types.TypeName,
	methods *types.MethodSet,
	interfaces []*types.Interface,
) {
	for selection := range methods.Methods() {
		if token.IsExported(selection.Obj().Name()) {
			g.readSelection(selection, named)
		}
	}
	if _, isInterface := named.Type().Underlying().(*types.Interface); isInterface {
		return
	}
	for _, interface_ := range interfaces {
		for _, selection := range unusedImplementingMethods(methods, interface_) {
			g.readSelection(selection, named)
		}
	}
}

// unusedImplementingMethods returns the method selections through which a
// method set implements the interface, or nil when it does not implement it.
func unusedImplementingMethods(
	methods *types.MethodSet,
	interface_ *types.Interface,
) []*types.Selection {
	selections := make([]*types.Selection, 0, interface_.NumMethods())
	for method := range interface_.Methods() {
		selection := methods.Lookup(method.Pkg(), method.Name())
		if selection == nil {
			return nil
		}
		function, _ := selection.Obj().(*types.Func)
		if function == nil {
			return nil
		}
		// A type parameter on either side may be instantiated to match, so
		// such signatures count as implementing by name.
		if !types.Identical(function.Type(), method.Type()) &&
			!unusedMentionsTypeParameter(method.Type(), 0) &&
			!unusedMentionsTypeParameter(function.Type(), 0) {
			return nil
		}
		selections = append(selections, selection)
	}
	return selections
}

func unusedMentionsTypeParameter(type_ types.Type, depth int) bool {
	if depth > 8 {
		return true
	}
	switch value := types.Unalias(type_).(type) {
	case *types.TypeParam:
		return true
	case *types.Pointer:
		return unusedMentionsTypeParameter(value.Elem(), depth + 1)
	case *types.Slice:
		return unusedMentionsTypeParameter(value.Elem(), depth + 1)
	case *types.Array:
		return unusedMentionsTypeParameter(value.Elem(), depth + 1)
	case *types.Chan:
		return unusedMentionsTypeParameter(value.Elem(), depth + 1)
	case *types.Map:
		return unusedMentionsTypeParameter(value.Key(), depth + 1) ||
			unusedMentionsTypeParameter(value.Elem(), depth + 1)
	case *types.Named:
		for argument := range value.TypeArgs().Types() {
			if unusedMentionsTypeParameter(argument, depth + 1) {
				return true
			}
		}
		return false
	case *types.Tuple:
		for variable := range value.Variables() {
			if unusedMentionsTypeParameter(variable.Type(), depth + 1) {
				return true
			}
		}
		return false
	case *types.Signature:
		return unusedMentionsTypeParameter(value.Params(), depth + 1) ||
			unusedMentionsTypeParameter(value.Results(), depth + 1)
	case *types.Struct:
		for field := range value.Fields() {
			if unusedMentionsTypeParameter(field.Type(), depth + 1) {
				return true
			}
		}
		return false
	default:
		return false
	}
}

// unusedObjects returns the objects the root does not reach and no unused
// owner silences, in source order.
func (g *unusedGraph) unusedObjects() []types.Object {
	seen := make(map[types.Object]bool)
	stack := []types.Object{nil}
	for len(stack) != 0 {
		current := stack[len(stack) - 1]
		stack = stack[:len(stack) - 1]
		for _, used := range g.uses[current] {
			if !seen[used] {
				seen[used] = true
				stack = append(stack, used)
			}
		}
	}
	quiet := make(map[types.Object]bool)
	var silence func(types.Object)
	silence = func(object types.Object) {
		if quiet[object] {
			return
		}
		quiet[object] = true
		for _, owned := range g.owns[object] {
			silence(owned)
		}
	}
	for _, object := range g.order {
		if !seen[object] {
			for _, owned := range g.owns[object] {
				silence(owned)
			}
		}
	}
	result := make([]types.Object, 0)
	for _, object := range g.order {
		if seen[object] || quiet[object] || !object.Pos().IsValid() {
			continue
		}
		result = append(result, object)
	}
	sort.SliceStable(
		result,
		func(left, right int) bool {
			return result[left].Pos() < result[right].Pos()
		},
	)
	return result
}

func unusedObjectDescription(object types.Object) (string, string) {
	switch value := object.(type) {
	case *types.Func:
		signature, _ := value.Type().(*types.Signature)
		if signature != nil && signature.Recv() != nil {
			receiver := types.TypeString(
				signature.Recv().Type(),
				func(*types.Package) string {
					return ""
				},
			)
			if strings.HasPrefix(receiver, "*") {
				return "method", "(" + receiver + ")." + value.Name()
			}
			return "method", receiver + "." + value.Name()
		}
		return "function", value.Name()
	case *types.Var:
		if value.IsField() {
			return "field", value.Name()
		}
		return "variable", value.Name()
	case *types.Const:
		return "constant", value.Name()
	case *types.TypeName:
		if _, ok := value.Type().(*types.TypeParam); ok {
			return "type parameter", value.Name()
		}
		return "type", value.Name()
	default:
		return "identifier", object.Name()
	}
}

func (g *unusedGraph) isGlobal(object types.Object) bool {
	return object.Parent() == object.Pkg().Scope()
}

func (g *unusedGraph) inTestFile(object types.Object) bool {
	return strings.HasSuffix(
		g.input.fileSet.PositionFor(object.Pos(), false).Filename,
		"_test.go",
	)
}

func (g *unusedGraph) read(node ast.Node, by types.Object) {
	info := g.input.info
	switch value := node.(type) {
	case nil:
	case *ast.Ident:
		if object := info.ObjectOf(value); object != nil {
			g.use(object, by)
		}
	case *ast.BasicLit, *ast.BadExpr:
	case *ast.SliceExpr:
		g.read(value.X, by)
		g.readOptional(value.Low, by)
		g.readOptional(value.High, by)
		g.readOptional(value.Max, by)
	case *ast.UnaryExpr:
		g.read(value.X, by)
	case *ast.ParenExpr:
		g.read(value.X, by)
	case *ast.ArrayType:
		g.readOptional(value.Len, by)
		g.read(value.Elt, by)
	case *ast.SelectorExpr:
		g.readSelectorExpr(value, by)
	case *ast.IndexExpr:
		g.read(value.X, by)
		g.read(value.Index, by)
	case *ast.IndexListExpr:
		g.read(value.X, by)
		for _, index := range value.Indices {
			g.read(index, by)
		}
	case *ast.BinaryExpr:
		g.read(value.X, by)
		g.read(value.Y, by)
	case *ast.CompositeLit:
		g.readCompositeLit(value, by)
	case *ast.KeyValueExpr:
		g.read(value.Key, by)
		g.read(value.Value, by)
	case *ast.StarExpr:
		g.read(value.X, by)
	case *ast.MapType:
		g.read(value.Key, by)
		g.read(value.Value, by)
	case *ast.FuncLit:
		g.read(value.Type, by)
		if signature, ok := info.TypeOf(value).(*types.Signature); ok {
			g.seeParameters(signature, by)
		}
		g.block(value.Body, by)
	case *ast.FuncType:
		// Functions use their parameters, results, and type parameters, and
		// type parameters use their constraints.
		g.seeScope(value, by)
		g.readFieldList(value.TypeParams, by)
		g.readFieldList(value.Params, by)
		g.readFieldList(value.Results, by)
	case *ast.ChanType:
		g.read(value.Value, by)
	case *ast.StructType:
		// Anonymous struct types use all their fields.
		for _, field := range value.Fields.List {
			if len(field.Names) == 0 {
				g.use(g.embeddedField(field.Type, by), by)
				continue
			}
			for _, name := range field.Names {
				object := info.ObjectOf(name)
				g.see(object, by)
				g.use(object, by)
				g.read(field.Type, object)
			}
		}
	case *ast.TypeAssertExpr:
		g.read(value.X, by)
		g.readOptional(value.Type, by)
	case *ast.InterfaceType:
		if len(value.Methods.List) != 0 {
			if interface_, ok := info.TypeOf(value).(*types.Interface); ok {
				g.interfaces = append(g.interfaces, interface_)
			}
		}
		// Interface methods and embedded interfaces are always used, so
		// unexported methods of sum-type interfaces are not reported.
		for _, method := range value.Methods.List {
			if len(method.Names) == 0 {
				g.read(method.Type, by)
				continue
			}
			for _, name := range method.Names {
				object := info.ObjectOf(name)
				g.see(object, by)
				g.use(object, by)
				g.read(method.Type, object)
			}
		}
	case *ast.Ellipsis:
		g.readOptional(value.Elt, by)
	case *ast.CallExpr:
		g.read(value.Fun, by)
		for _, argument := range value.Args {
			g.read(argument, by)
		}
		g.readConversion(value, by)
	default:
	}
}

func (g *unusedGraph) readOptional(expression ast.Expr, by types.Object) {
	if expression != nil {
		g.read(expression, by)
	}
}

func (g *unusedGraph) readFieldList(list *ast.FieldList, by types.Object) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		if len(field.Names) == 0 {
			g.read(field.Type, by)
			continue
		}
		for _, name := range field.Names {
			object := g.input.info.ObjectOf(name)
			g.use(object, by)
			g.read(field.Type, object)
		}
	}
}

func (g *unusedGraph) seeParameters(signature *types.Signature, by types.Object) {
	for parameter := range signature.Params().Variables() {
		g.see(parameter, by)
		if parameter.Name() == "" {
			g.use(parameter, by)
		}
	}
}

func (g *unusedGraph) readCompositeLit(literal *ast.CompositeLit, by types.Object) {
	g.readOptional(literal.Type, by)
	structure, isStruct := unusedCoreType(g.input.info.TypeOf(literal)).(*types.Struct)
	if !isStruct {
		for _, element := range literal.Elts {
			g.read(element, by)
		}
		return
	}
	unkeyed := len(literal.Elts) != 0
	if unkeyed {
		_, keyed := literal.Elts[0].(*ast.KeyValueExpr)
		unkeyed = !keyed
	}
	if unkeyed {
		// An unkeyed literal writes every field without naming it.
		for field := range structure.Fields() {
			g.use(field, by)
		}
	}
	for _, element := range literal.Elts {
		g.read(element, by)
	}
	if unkeyed {
		return
	}
	for _, element := range literal.Elts {
		pair, _ := element.(*ast.KeyValueExpr)
		key, _ := pair.Key.(*ast.Ident)
		if pair == nil || key == nil {
			continue
		}
		_, index, _ := types.LookupFieldOrMethod(
			structure,
			true,
			g.input.package_,
			key.Name,
		)
		current := structure
		for step := 0; step < len(index) - 1 && current != nil; step++ {
			field := current.Field(index[step])
			g.use(field, by)
			current, _ = unusedCoreType(field.Type()).(*types.Struct)
		}
	}
}

func (g *unusedGraph) readConversion(call *ast.CallExpr, by types.Object) {
	if len(call.Args) != 1 || call.Ellipsis.IsValid() {
		return
	}
	if conversion, ok := g.input.info.Types[call.Fun]; !ok || !conversion.IsType() {
		return
	}
	destination := unusedCoreType(unusedDereference(g.input.info.TypeOf(call.Fun)))
	source := unusedCoreType(unusedDereference(g.input.info.TypeOf(call.Args[0])))
	sourceStruct, sourceIsStruct := source.(*types.Struct)
	destinationStruct, destinationIsStruct := destination.(*types.Struct)
	switch {
	case sourceIsStruct &&
		destinationIsStruct &&
		sourceStruct.NumFields() == destinationStruct.NumFields():
		// Fields of two converted structs use each other: they matter only when
		// one of them is used outside the conversion.
		for index := range destinationStruct.NumFields() {
			g.use(destinationStruct.Field(index), sourceStruct.Field(index))
			g.use(sourceStruct.Field(index), destinationStruct.Field(index))
		}
	case sourceIsStruct && destination == types.Typ[types.UnsafePointer]:
		g.useAllFields(sourceStruct, by, 0)
	case destinationIsStruct && source == types.Typ[types.UnsafePointer]:
		g.useAllFields(destinationStruct, by, 0)
	}
}

func (g *unusedGraph) useAllFields(type_ types.Type, by types.Object, depth int) {
	if type_ == nil || depth > 32 {
		return
	}
	switch value := type_.Underlying().(type) {
	case *types.Struct:
		for field := range value.Fields() {
			g.use(field, by)
			g.useAllFields(field.Type(), by, depth + 1)
		}
	case *types.Array:
		g.useAllFields(value.Elem(), by, depth + 1)
	}
}

func (g *unusedGraph) write(node ast.Expr, by types.Object) {
	switch value := node.(type) {
	case nil:
	case *ast.Ident:
		object := g.input.info.ObjectOf(value)
		// Variable writes are not uses, except writes to package variables
		// declared in a test file, which are benchmark sinks.
		if object != nil && g.local(object) && g.isGlobal(object) && g.inTestFile(object) {
			g.use(object, by)
		}
	case *ast.IndexExpr:
		g.read(value.X, by)
		g.read(value.Index, by)
	case *ast.IndexListExpr:
		g.read(value, by)
	case *ast.SelectorExpr:
		// Writing a field uses it.
		g.readSelectorExpr(value, by)
	case *ast.StarExpr:
		g.read(value.X, by)
	case *ast.ParenExpr:
		g.write(value.X, by)
	default:
		g.read(value, by)
	}
}

func (g *unusedGraph) readSelectorExpr(selector *ast.SelectorExpr, by types.Object) {
	g.read(selector.X, by)
	g.read(selector.Sel, by)
	if selection, ok := g.input.info.Selections[selector]; ok {
		g.readSelection(selection, by)
	}
}

// readSelection uses a selected field or method and every embedded field on
// its implicit path.
func (g *unusedGraph) readSelection(selection *types.Selection, by types.Object) {
	indices := selection.Index()
	base := selection.Recv()
	for _, index := range indices[:len(indices) - 1] {
		structure, _ := unusedDereference(base.Underlying()).Underlying().(*types.Struct)
		if structure == nil || index >= structure.NumFields() {
			break
		}
		field := structure.Field(index)
		g.use(field, by)
		base = field.Type()
	}
	g.use(selection.Obj(), by)
}

func (g *unusedGraph) block(block *ast.BlockStmt, by types.Object) {
	if block == nil {
		return
	}
	g.seeScope(block, by)
	for _, statement := range block.List {
		g.stmt(statement, by)
	}
}

// seeScope records the objects declared in a scope as owned by the enclosing
// declaration; local variables are always used.
func (g *unusedGraph) seeScope(node ast.Node, by types.Object) {
	scope := g.input.info.Scopes[node]
	if scope == nil {
		return
	}
	for _, name := range scope.Names() {
		object := scope.Lookup(name)
		g.see(object, by)
		if variable, ok := object.(*types.Var); ok && !variable.IsField() {
			g.use(variable, by)
		}
	}
}

func (g *unusedGraph) stmt(statement ast.Stmt, by types.Object) {
	for {
		labeled, ok := statement.(*ast.LabeledStmt)
		if !ok {
			break
		}
		statement = labeled.Stmt
	}
	switch value := statement.(type) {
	case nil:
	case *ast.AssignStmt:
		for _, target := range value.Lhs {
			g.write(target, by)
		}
		for _, assigned := range value.Rhs {
			g.read(assigned, by)
		}
	case *ast.BlockStmt:
		g.block(value, by)
	case *ast.DeclStmt:
		g.decl(value.Decl, by)
	case *ast.DeferStmt:
		g.read(value.Call, by)
	case *ast.ExprStmt:
		g.read(value.X, by)
	case *ast.ForStmt:
		g.seeScope(value, by)
		g.stmt(value.Init, by)
		g.readOptional(value.Cond, by)
		g.stmt(value.Post, by)
		g.block(value.Body, by)
	case *ast.GoStmt:
		g.read(value.Call, by)
	case *ast.IfStmt:
		g.seeScope(value, by)
		g.stmt(value.Init, by)
		g.read(value.Cond, by)
		g.block(value.Body, by)
		g.stmt(value.Else, by)
	case *ast.IncDecStmt:
		g.write(value.X, by)
	case *ast.RangeStmt:
		g.seeScope(value, by)
		g.write(value.Key, by)
		g.write(value.Value, by)
		g.read(value.X, by)
		g.block(value.Body, by)
	case *ast.ReturnStmt:
		for _, result := range value.Results {
			g.read(result, by)
		}
	case *ast.SelectStmt:
		for _, item := range value.Body.List {
			clause, _ := item.(*ast.CommClause)
			if clause == nil {
				continue
			}
			g.seeScope(clause, by)
			g.stmt(clause.Comm, by)
			for _, body := range clause.Body {
				g.stmt(body, by)
			}
		}
	case *ast.SendStmt:
		g.read(value.Chan, by)
		g.read(value.Value, by)
	case *ast.SwitchStmt:
		g.seeScope(value, by)
		g.stmt(value.Init, by)
		g.readOptional(value.Tag, by)
		g.caseClauses(value.Body, by)
	case *ast.TypeSwitchStmt:
		g.seeScope(value, by)
		g.stmt(value.Init, by)
		g.stmt(value.Assign, by)
		g.caseClauses(value.Body, by)
	default:
	}
}

func (g *unusedGraph) caseClauses(body *ast.BlockStmt, by types.Object) {
	for _, item := range body.List {
		clause, _ := item.(*ast.CaseClause)
		if clause == nil {
			continue
		}
		g.seeScope(clause, by)
		for _, expression := range clause.List {
			g.read(expression, by)
		}
		for _, statement := range clause.Body {
			g.stmt(statement, by)
		}
	}
}

func (g *unusedGraph) decl(declaration ast.Decl, by types.Object) {
	info := g.input.info
	switch value := declaration.(type) {
	case *ast.GenDecl:
		switch value.Tok {
		case token.CONST:
			g.constDecl(value, by)
		case token.TYPE:
			for _, spec := range value.Specs {
				typeSpec, _ := spec.(*ast.TypeSpec)
				if typeSpec == nil {
					continue
				}
				object, _ := info.ObjectOf(typeSpec.Name).(*types.TypeName)
				if object == nil {
					continue
				}
				g.see(object, by)
				g.seeScope(typeSpec, object)
				if !typeSpec.Assign.IsValid() {
					g.namedTypes = append(g.namedTypes, object)
				}
				if token.IsExported(typeSpec.Name.Name) && g.isGlobal(object) {
					g.use(object, nil)
				}
				// Named types use their type parameters.
				g.readFieldList(typeSpec.TypeParams, object)
				g.namedType(object, typeSpec.Type)
				if typeSpec.Name.Name == "_" {
					g.use(object, by)
				}
			}
		case token.VAR:
			for _, spec := range value.Specs {
				valueSpec, _ := spec.(*ast.ValueSpec)
				if valueSpec == nil {
					continue
				}
				for index, name := range valueSpec.Names {
					object := info.ObjectOf(name)
					if object == nil {
						continue
					}
					g.see(object, by)
					g.readOptional(valueSpec.Type, object)
					switch {
					case len(valueSpec.Names) == len(valueSpec.Values):
						g.read(valueSpec.Values[index], object)
					case len(valueSpec.Values) == 1:
						g.read(valueSpec.Values[0], object)
					}
					if token.IsExported(name.Name) && g.isGlobal(object) {
						g.use(object, nil)
					}
					if name.Name == "_" {
						g.use(object, by)
					}
				}
			}
		}
	case *ast.FuncDecl:
		g.funcDecl(value)
	}
}

func (g *unusedGraph) funcDecl(declaration *ast.FuncDecl) {
	function, _ := g.input.info.ObjectOf(declaration.Name).(*types.Func)
	if function == nil {
		return
	}
	object := function.Origin()
	g.see(object, nil)
	name := declaration.Name.Name
	switch {
	case token.IsExported(name) && declaration.Recv == nil:
		g.use(object, nil)
	case name == "init":
		g.use(object, nil)
	case name == "main" && g.input.package_.Name() == "main":
		g.use(object, nil)
	case name == "_":
		g.use(object, nil)
	}
	if declaration.Doc != nil {
		for _, comment := range declaration.Doc.List {
			if strings.HasPrefix(comment.Text, "//go:cgo_export_") ||
				strings.HasPrefix(comment.Text, "//export ") {
				g.use(object, nil)
			}
		}
	}
	// Functions use their receivers, parameters, and results.
	g.readFieldList(declaration.Recv, object)
	g.read(declaration.Type, object)
	g.block(declaration.Body, object)
	if signature, ok := function.Type().(*types.Signature); ok {
		g.seeParameters(signature, object)
	}
}

func (g *unusedGraph) constDecl(declaration *ast.GenDecl, by types.Object) {
	info := g.input.info
	for _, spec := range declaration.Specs {
		valueSpec, _ := spec.(*ast.ValueSpec)
		if valueSpec == nil {
			continue
		}
		for index, name := range valueSpec.Names {
			object := info.ObjectOf(name)
			if object == nil {
				continue
			}
			g.see(object, by)
			g.readOptional(valueSpec.Type, object)
			if index < len(valueSpec.Values) {
				g.read(valueSpec.Values[index], object)
			}
			if name.Name == "_" {
				g.use(object, by)
			} else if token.IsExported(name.Name) && g.isGlobal(object) {
				g.use(object, nil)
			}
		}
	}
	// One used constant keeps every constant of its group, a run of specs not
	// separated by a blank line, through a ring of uses.
	for _, group := range unusedConstantGroups(g.input.fileSet, declaration.Specs) {
		var first, previous types.Object
		for _, name := range group {
			if name.Name == "_" {
				continue
			}
			object := info.ObjectOf(name)
			if object == nil {
				continue
			}
			if first == nil {
				first = object
			} else {
				g.use(object, previous)
			}
			previous = object
		}
		if first != nil && first != previous {
			g.use(first, previous)
		}
	}
}

// unusedConstantGroups splits specs into runs whose consecutive specs start on
// adjacent lines, the grouping Staticcheck applies to constant blocks.
func unusedConstantGroups(fileSet *token.FileSet, specs []ast.Spec) [][]*ast.Ident {
	groups := make([][]*ast.Ident, 0)
	var current []*ast.Ident
	lastLine := -1
	for _, spec := range specs {
		valueSpec, _ := spec.(*ast.ValueSpec)
		if valueSpec == nil {
			continue
		}
		startLine := fileSet.PositionFor(valueSpec.Pos(), false).Line
		if lastLine >= 0 && startLine - lastLine > 1 {
			groups = append(groups, current)
			current = nil
		}
		current = append(current, valueSpec.Names...)
		lastLine = fileSet.PositionFor(valueSpec.End(), false).Line
	}
	if len(current) != 0 {
		groups = append(groups, current)
	}
	return groups
}

// embeddedField records the field an embedded field declares and the type it
// uses, and returns the field.
func (g *unusedGraph) embeddedField(node ast.Expr, by types.Object) types.Object {
	info := g.input.info
	pending := make([]ast.Expr, 0, 2)
	for {
		switch value := node.(type) {
		case *ast.Ident:
			field, _ := info.ObjectOf(value).(*types.Var)
			if field == nil {
				return nil
			}
			g.see(field, by)
			for _, expression := range pending {
				g.read(expression, field)
			}
			if name, ok := info.Uses[value].(*types.TypeName); ok && name.IsAlias() {
				g.use(name, field)
			} else if named, ok := types.Unalias(
				unusedDereference(info.TypeOf(value)),
			).(*types.Named);
				ok {
				g.use(named.Obj(), field)
			}
			return field
		case *ast.StarExpr:
			node = value.X
		case *ast.SelectorExpr:
			pending = append(pending, value.X)
			node = value.Sel
		case *ast.IndexExpr:
			pending = append(pending, value.Index)
			node = value.X
		case *ast.IndexListExpr:
			pending = append(pending, value.Indices...)
			node = value.X
		case *ast.ParenExpr:
			node = value.X
		default:
			return nil
		}
	}
}

func (g *unusedGraph) namedType(object *types.TypeName, spec ast.Expr) {
	structure, ok := spec.(*ast.StructType)
	if !ok {
		// Named types use the type they are based on.
		g.read(spec, object)
		return
	}
	info := g.input.info
	self, _ := info.TypeOf(structure).(*types.Struct)
	hostLayout := false
	// Unexported fields of named structs are used only when accessed, so the
	// named type does not use them.
	for _, field := range structure.Fields.List {
		if len(field.Names) == 0 {
			variable, _ := g.embeddedField(field.Type, object).(*types.Var)
			if variable != nil &&
				(variable.Exported() ||
					unusedHasExportedField(
						variable.Type(),
						map[*types.Struct]bool{self: true},
					)) {
				g.use(variable, object)
			}
		} else {
			for _, name := range field.Names {
				variable := info.ObjectOf(name)
				if variable == nil {
					continue
				}
				g.see(variable, object)
				g.read(field.Type, variable)
				if name.Name == "_" ||
					token.IsExported(name.Name) ||
					unusedIsNoCopyType(variable.Type()) {
					g.use(variable, object)
				}
			}
		}
		if named, ok := types.Unalias(info.TypeOf(field.Type)).(*types.Named);
			ok &&
				named.Obj().Name() == "HostLayout" &&
				named.Obj().Pkg() != nil &&
				named.Obj().Pkg().Path() == "structs" {
			hostLayout = true
		}
	}
	// A structs.HostLayout field makes every field part of an external layout.
	if hostLayout {
		g.useAllFields(object.Type(), object, 0)
	}
}

func unusedHasExportedField(type_ types.Type, seen map[*types.Struct]bool) bool {
	structure, ok := unusedDereference(type_).Underlying().(*types.Struct)
	if !ok || seen[structure] {
		return false
	}
	seen[structure] = true
	for field := range structure.Fields() {
		if field.Exported() ||
			(field.Embedded() && unusedHasExportedField(field.Type(), seen)) {
			return true
		}
	}
	return false
}

// unusedIsNoCopyType reports whether a type is a fieldless struct whose only
// methods are Lock and Unlock without parameters or results, the sentinel go
// vet's copylocks check recognizes.
func unusedIsNoCopyType(type_ types.Type) bool {
	structure, ok := type_.Underlying().(*types.Struct)
	if !ok || structure.NumFields() != 0 {
		return false
	}
	named, ok := types.Unalias(type_).(*types.Named)
	if !ok || named.NumMethods() == 0 || named.NumMethods() > 2 {
		return false
	}
	for method := range named.Methods() {
		signature, _ := method.Type().(*types.Signature)
		if (method.Name() != "Lock" && method.Name() != "Unlock") ||
			signature == nil ||
			signature.Params().Len() != 0 ||
			signature.Results().Len() != 0 {
			return false
		}
	}
	return true
}

func unusedDereference(type_ types.Type) types.Type {
	if type_ == nil {
		return types.Typ[types.Invalid]
	}
	if pointer, ok := type_.Underlying().(*types.Pointer); ok {
		return pointer.Elem()
	}
	return type_
}

// unusedCoreType returns a type's underlying type, or for a type parameter
// the core type of its constraint's type set, following embedded constraints,
// unions and intersections as the type checker does.
func unusedCoreType(type_ types.Type) types.Type {
	if type_ == nil {
		return nil
	}
	if _, ok := types.Unalias(type_).(*types.TypeParam); !ok {
		return type_.Underlying()
	}
	return typeset.CoreType(type_)
}

// declarationKey identifies a declaration by file and byte offset, so the
// plain package and its test variant, which type-check the same files into
// different objects, agree on it.
type declarationKey struct {
	file string
	offset int
}

func keyAt(fileSet *token.FileSet, position token.Pos) declarationKey {
	resolved := fileSet.PositionFor(position, false)
	return declarationKey{file: resolved.Filename, offset: resolved.Offset}
}

// unusedTypeParameters reports the type parameters of functions and types in
// target files that nothing names. Uses come from input, the test variant when
// tests are loaded, so a method declared in a test file counts. A type's
// parameter also counts as used when the receiver type parameter at the same
// index of any of its methods is used, since methods redeclare the type's
// parameters. Parameters of a declaration already reported unused are skipped.
func unusedTypeParameters(
	ctx *PackageContext,
	input unusedInput,
	unused []types.Object,
) ([]PackageFinding, error) {
	used := make(map[declarationKey]bool)
	for identifier, object := range input.info.Uses {
		// go/types records a method's receiver type parameters as uses at
		// their own declaration, which says nothing about the method using
		// them.
		if identifier.Pos() == object.Pos() {
			continue
		}
		if name, ok := object.(*types.TypeName); ok {
			if _, parameter := name.Type().(*types.TypeParam); parameter {
				used[keyAt(input.fileSet, name.Pos())] = true
			}
		}
	}
	// receiverUses records, per generic type's declaration, which parameter
	// indexes a method receiver uses.
	receiverUses := make(map[declarationKey]map[int]bool)
	for _, file := range input.files {
		for _, declaration := range file.Syntax().Decls {
			function, ok := declaration.(*ast.FuncDecl)
			if !ok || function.Recv == nil || len(function.Recv.List) != 1 {
				continue
			}
			base, arguments := receiverTypeParameters(function.Recv.List[0].Type)
			owner, ok := input.info.Uses[base].(*types.TypeName)
			if !ok {
				continue
			}
			ownerKey := keyAt(input.fileSet, owner.Pos())
			for index, argument := range arguments {
				if argument != nil && used[keyAt(input.fileSet, argument.Pos())] {
					if receiverUses[ownerKey] == nil {
						receiverUses[ownerKey] = make(map[int]bool)
					}
					receiverUses[ownerKey][index] = true
				}
			}
		}
	}
	reported := make(map[declarationKey]bool)
	for _, object := range unused {
		reported[keyAt(input.fileSet, object.Pos())] = true
	}
	fileSet := ctx.FileSet()
	findings := make([]PackageFinding, 0)
	for _, file := range ctx.Files() {
		if !file.Target() {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			switch declaration := declaration.(type) {
			case *ast.FuncDecl:
				if declaration.Recv != nil ||
					declaration.Type.TypeParams == nil ||
					reported[keyAt(fileSet, declaration.Name.Pos())] {
					continue
				}
				for _, parameter := range
					typeParameterNames(declaration.Type.TypeParams) {
					if parameter != nil &&
						!used[keyAt(fileSet, parameter.Pos())] {
						finding, err := unusedTypeParameterFinding(
							file,
							parameter,
							declaration.Name.Name,
						)
						if err != nil {
							return nil, err
						}
						findings = append(findings, finding)
					}
				}
			case *ast.GenDecl:
				for _, spec := range declaration.Specs {
					typeSpec, ok := spec.(*ast.TypeSpec)
					if !ok || typeSpec.TypeParams == nil {
						continue
					}
					ownerKey := keyAt(fileSet, typeSpec.Name.Pos())
					if reported[ownerKey] {
						continue
					}
					for index, parameter := range
						typeParameterNames(typeSpec.TypeParams) {
						if parameter == nil ||
							used[keyAt(fileSet, parameter.Pos())] ||
							receiverUses[ownerKey][index] {
							continue
						}
						finding, err := unusedTypeParameterFinding(
							file,
							parameter,
							typeSpec.Name.Name,
						)
						if err != nil {
							return nil, err
						}
						findings = append(findings, finding)
					}
				}
			}
		}
	}
	return findings, nil
}

// typeParameterNames returns a type parameter list's names in order, with a
// nil entry for each parameter named _ so indexes stay aligned.
func typeParameterNames(list *ast.FieldList) []*ast.Ident {
	var names []*ast.Ident
	for _, field := range list.List {
		for _, name := range field.Names {
			if name.Name == "_" {
				name = nil
			}
			names = append(names, name)
		}
	}
	return names
}

// receiverTypeParameters splits a method receiver such as *Box[K, V] into
// the type's name and the receiver's type parameter names.
func receiverTypeParameters(receiver ast.Expr) (*ast.Ident, []*ast.Ident) {
	receiver = ast.Unparen(receiver)
	if star, ok := receiver.(*ast.StarExpr); ok {
		receiver = ast.Unparen(star.X)
	}
	var base ast.Expr
	var arguments []ast.Expr
	switch current := receiver.(type) {
	case *ast.IndexExpr:
		base, arguments = current.X, []ast.Expr{current.Index}
	case *ast.IndexListExpr:
		base, arguments = current.X, current.Indices
	default:
		return nil, nil
	}
	name, _ := base.(*ast.Ident)
	names := make([]*ast.Ident, len(arguments))
	for index, argument := range arguments {
		names[index], _ = argument.(*ast.Ident)
	}
	return name, names
}

func unusedTypeParameterFinding(
	file PackageFile,
	parameter *ast.Ident,
	owner string,
) (PackageFinding, error) {
	range_, err := file.PositionRange(parameter.Pos(), parameter.End())
	if err != nil {
		return PackageFinding{}, err
	}
	return PackageFinding{
		File: file,
		Finding: Finding{
			MessageKey: "unused-identifier",
			Message: fmt.Sprintf(
				"type parameter %s of %s is unused",
				parameter.Name,
				owner,
			),
			Range: range_,
			Help: "remove the unused type parameter, or name it _ when callers must still supply it",
		},
	}, nil
}
