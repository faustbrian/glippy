package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

type hiddenSumTypeRule struct{}

// NewHiddenSumTypeRule constructs the rule for structs whose discriminator
// field decides which of their other fields the module's code sets.
func NewHiddenSumTypeRule() Rule {
	return hiddenSumTypeRule{}
}

func (hiddenSumTypeRule) Metadata() Metadata {
	return Metadata{
		ID: "hidden-sum-type",
		Summary: "detects structs whose status field decides which of their optional fields are set",
		Documentation: "A payment that is pending, completed with a transaction ID or failed with an error is a sum type: in Rust it is an enum, so a completed payment with an error cannot exist. In Go it is often a struct with a status field and optional fields, and nothing stops a value with both. This restriction rule reads every write and guarded read of a module's structs. It reports a struct with a discriminator field, a string or a named string or integer type, when the code sets one field for one constant discriminator value but builds values with another without it, and sets a second field only for that other value. It suggests a sealed interface with one type per value, which missing-sum-type-case then checks, or separate types.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMaintainability},
		TargetMatrix: TargetMatrixMerge{Intersect: true},
		KnownLimitations: []string{
			"Evidence comes from non-test files of the struct's own module. A field counts as absent for a value only in a composite literal with that value, in a local variable built from a literal or zero declaration that never escapes by pointer, or where the code assigns the field its zero value; a value completed by another function, such as a constructor's caller, counts as built without the fields that function sets.",
			"Writes are ordered by position and branches by if, switch and select clauses and by branches that end in return, break, continue, goto or panic; loops and other control flow are not modeled. Only variables, not deeper selector paths, are followed.",
			"Loads that do not include every test variant, such as file= queries from editors, and modules with a type error in any package report nothing.",
			"A struct that deliberately keeps one flat shape, for example for a wire format or a database row, is reported; that is why this is a restriction rule.",
			"No fix is offered because splitting a type is a design decision.",
		},
		Examples: []Example{
			{
				Title: "Give each status its own type",
				Incorrect: "type Payment struct {\n\tStatus        string\n\tTransactionID *string\n\tError         *string\n}\n\nPayment{Status: \"completed\", TransactionID: &id}\nPayment{Status: \"failed\", Error: &message}",
				Correct: "//sumtype:decl\ntype Payment interface{ isPayment() }\n\ntype Completed struct{ TransactionID string }\ntype Failed struct{ Error string }",
			},
		},
	}
}

func (hiddenSumTypeRule) RunPackage(ctx *PackageContext) ([]PackageFinding, error) {
	if ctx == nil || ctx.Info() == nil || ctx.Package() == nil || ctx.FileSet() == nil {
		return nil, fmt.Errorf("hidden-sum-type requires type information")
	}
	module := packageModulePath(ctx)
	if module == "" || !ctx.Tests().Loaded {
		return []PackageFinding{}, nil
	}
	value, err := ctx.ProgramValue(
		"variant evidence " + module,
		func() (any, error) {
			views, _ := ctx.ProgramPackages()
			return collectVariantEvidence(views, module), nil
		},
	)
	if err != nil {
		return nil, err
	}
	evidence := value.(*variantEvidence)
	findings := make([]PackageFinding, 0)
	if evidence.incomplete {
		return findings, nil
	}
	for _, file := range ctx.Files() {
		if !file.Target() ||
			file.Syntax() == nil ||
			file.Source() == nil ||
			strings.HasSuffix(file.Source().Path(), "_test.go") {
			continue
		}
		for _, declaration := range file.Syntax().Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE {
				continue
			}
			for _, spec := range general.Specs {
				name := spec.(*ast.TypeSpec).Name
				object := ctx.Info().Defs[name]
				variants := evidence.structs[positionKey(
					ctx.FileSet(),
					object.Pos(),
				)]
				discriminator, parts := variants.hiddenSum(object)
				if discriminator == "" {
					continue
				}
				range_, err := file.Range(name)
				if err != nil {
					return nil, err
				}
				findings = append(
					findings,
					PackageFinding{
						File: file,
						Finding: Finding{
							MessageKey: "hidden-sum-type",
							Message: fmt.Sprintf(
								"%s's %s decides which fields are set: %s",
								name.Name,
								discriminator,
								strings.Join(parts, "; "),
							),
							Range: range_,
							Help: "make " +
								name.Name +
								" a sealed interface with one type per " +
								discriminator +
								" value, which missing-sum-type-case checks, or split it into separate types",
						},
					},
				)
			}
		}
	}
	return findings, nil
}

// variantEvidence records, for each struct type of one module by declaration
// position, which fields the module's code sets and leaves unset for each
// constant value of each discriminator field.
type variantEvidence struct {
	incomplete bool
	structs map[sourceKey]*structVariants
	discriminators map[*types.Var]bool
}

type structVariants struct {
	// display maps a discriminator and one of its exact constant values to
	// the name shown for the value, the constant's name when the code uses
	// one.
	display map[[2]string]string
	// tied maps discriminator, field and exact value to whether the code
	// sets or reads the field for that value; absent to whether it builds a
	// value without the field.
	tied map[[3]string]bool
	absent map[[3]string]bool
}

// collectVariantEvidence reads every non-test file of the module's packages
// and test variants once.
func collectVariantEvidence(views []PackageDependency, module string) *variantEvidence {
	evidence := &variantEvidence{
		structs: make(map[sourceKey]*structVariants),
		discriminators: make(map[*types.Var]bool),
	}
	seen := make(map[string]bool)
	for _, view := range views {
		if view.ModulePath() != module || view.Info() == nil || view.FileSet() == nil {
			continue
		}
		if view.IllTyped() {
			evidence.incomplete = true
		}
		collector := &variantCollector{
			info: view.Info(),
			fileSet: view.FileSet(),
			evidence: evidence,
		}
		for _, file := range view.Files() {
			syntax := file.Syntax()
			if syntax == nil {
				continue
			}
			path := view.FileSet().PositionFor(syntax.Pos(), false).Filename
			if seen[path] || strings.HasSuffix(path, "_test.go") {
				continue
			}
			seen[path] = true
			collector.file(syntax)
		}
	}
	return evidence
}

type variantCollector struct {
	info *types.Info
	fileSet *token.FileSet
	evidence *variantEvidence
}

// variantEvent is a write of one field of a variable, or a discriminator
// write when value holds a constant's exact value.
type variantEvent struct {
	node ast.Node
	field string
	value string
	display string
	set bool
}

type variantVariable struct {
	key sourceKey
	fields *types.Struct
	pointer bool
	// origin is set when the function builds the variable from a literal or
	// zero declaration, so a field it never sets is absent; open when the
	// variable may change out of sight.
	origin bool
	open bool
	events []variantEvent
}

type variantFunction struct {
	*variantCollector
	parents map[ast.Node]ast.Node
	variables map[*types.Var]*variantVariable
	order []*types.Var
	handled map[*ast.Ident]bool
	uses []*ast.Ident
}

func (c *variantCollector) file(file *ast.File) {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok {
			ast.Inspect(
				declaration,
				func(node ast.Node) bool {
					if literal, ok := node.(*ast.CompositeLit); ok {
						c.literal(literal)
					}
					return true
				},
			)
			continue
		}
		if function.Body != nil {
			c.function(function.Body)
		}
	}
}

// structOf returns the package-level named struct a type or a pointer to it
// names, with its declaration position.
func (c *variantCollector) structOf(type_ types.Type) (sourceKey, *types.Struct, bool) {
	if pointer, ok := types.Unalias(type_).(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	named, ok := types.Unalias(type_).(*types.Named)
	if !ok {
		return sourceKey{}, nil, false
	}
	object := named.Origin().Obj()
	fields, ok := named.Origin().Underlying().(*types.Struct)
	if !ok || object.Pkg() == nil || object.Parent() != object.Pkg().Scope() {
		return sourceKey{}, nil, false
	}
	return positionKey(c.fileSet, object.Pos()), fields, true
}

// literalFields returns the fields a struct literal names, by name.
func literalFields(literal *ast.CompositeLit, fields *types.Struct) map[string]ast.Expr {
	named := make(map[string]ast.Expr, len(literal.Elts))
	for index, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			if key, ok := pair.Key.(*ast.Ident); ok {
				named[key.Name] = pair.Value
			}
		} else if index < fields.NumFields() {
			named[fields.Field(index).Name()] = element
		}
	}
	return named
}

// literal records a struct literal that nothing completes as a context of
// its own for each discriminator it sets to a constant.
func (c *variantCollector) literal(literal *ast.CompositeLit) {
	key, fields, ok := c.structOf(c.info.TypeOf(literal))
	if !ok {
		return
	}
	named := literalFields(literal, fields)
	for discriminator, value := range named {
		exact, display, ok := c.constant(value)
		if !ok || !c.discriminatorField(fields, discriminator) {
			continue
		}
		set := make(map[string]bool)
		for field, value := range named {
			set[field] = c.nonzero(value)
		}
		c.record(key, fields, discriminator, exact, display, set, true)
	}
}

// record stores one context: the fields set for a discriminator value and,
// when complete, every other field as absent; otherwise only fields written
// with their zero value are.
func (c *variantCollector) record(
	key sourceKey,
	fields *types.Struct,
	discriminator, exact, display string,
	set map[string]bool,
	complete bool,
) {
	variants := c.evidence.variants(key)
	shown := [2]string{discriminator, exact}
	if current, found := variants.display[shown]; !found || current == exact {
		variants.display[shown] = display
	}
	for index := range fields.NumFields() {
		field := fields.Field(index).Name()
		written, found := set[field]
		switch {
		case field == discriminator || field == "_":
		case written:
			variants.tied[[3]string{discriminator, field, exact}] = true
		case found || complete:
			variants.absent[[3]string{discriminator, field, exact}] = true
		}
	}
}

func (e *variantEvidence) variants(key sourceKey) *structVariants {
	variants := e.structs[key]
	if variants == nil {
		variants = &structVariants{
			display: make(map[[2]string]string),
			tied: make(map[[3]string]bool),
			absent: make(map[[3]string]bool),
		}
		e.structs[key] = variants
	}
	return variants
}

// discriminatorWords are the names a plain string field has, alone or as
// the last word of its name, when it selects a variant rather than holding
// a name, identifier or message.
var discriminatorWords = []string{
	"kind",
	"mode",
	"op",
	"operation",
	"outcome",
	"phase",
	"state",
	"status",
	"typ",
	"type",
	"variant",
}

// discriminatorField reports whether the named field selects a variant: its
// type is a named enum, a string or integer type with at least two
// constants in its package, or it is a string named as a discriminator.
func (c *variantCollector) discriminatorField(fields *types.Struct, name string) bool {
	for index := range fields.NumFields() {
		if field := fields.Field(index); field.Name() == name {
			if known, found := c.evidence.discriminators[field]; found {
				return known
			}
			known := discriminator(field)
			c.evidence.discriminators[field] = known
			return known
		}
	}
	return false
}

func discriminator(field *types.Var) bool {
	basic, ok := field.Type().Underlying().(*types.Basic)
	if !ok || basic.Info() & (types.IsString | types.IsInteger) == 0 {
		return false
	}
	named, ok := types.Unalias(field.Type()).(*types.Named)
	if !ok {
		words := identifierWords(field.Name())
		return basic.Info() & types.IsString != 0 &&
			len(words) != 0 &&
			slices.Contains(discriminatorWords, words[len(words) - 1])
	}
	if named.Obj().Pkg() == nil {
		return false
	}
	scope := named.Obj().Pkg().Scope()
	constants := 0
	for _, name := range scope.Names() {
		if value, ok := scope.Lookup(name).(*types.Const);
			ok && types.Identical(value.Type(), named) {
			constants++
		}
	}
	return constants >= 2
}

// constant returns a constant expression's exact value and the name of the
// constant it refers to, or the value when it names none.
func (c *variantCollector) constant(expression ast.Expr) (string, string, bool) {
	value := c.info.Types[expression].Value
	if value == nil {
		return "", "", false
	}
	exact := value.ExactString()
	var identifier *ast.Ident
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		identifier = expression
	case *ast.SelectorExpr:
		identifier = expression.Sel
	}
	if _, named := c.info.Uses[identifier].(*types.Const); identifier != nil && named {
		return exact, identifier.Name, true
	}
	return exact, exact, true
}

// nonzero reports whether an expression may hold a value other than its
// type's zero value.
func (c *variantCollector) nonzero(expression ast.Expr) bool {
	value := c.info.Types[expression]
	if value.IsNil() {
		return false
	}
	if value.Value != nil {
		switch value.Value.Kind() {
		case constant.String:
			return constant.StringVal(value.Value) != ""
		case constant.Bool:
			return constant.BoolVal(value.Value)
		default:
			return constant.Sign(value.Value) != 0
		}
	}
	literal, ok := ast.Unparen(expression).(*ast.CompositeLit)
	if !ok || len(literal.Elts) != 0 {
		return true
	}
	switch value.Type.Underlying().(type) {
	case *types.Struct, *types.Array:
		return false
	}
	return true
}

// function collects the events of every variable of a struct type in a
// function body, including the function literals it contains, and records
// each discriminator write's context.
func (c *variantCollector) function(body *ast.BlockStmt) {
	function := &variantFunction{
		variantCollector: c,
		parents: make(map[ast.Node]ast.Node),
		variables: make(map[*types.Var]*variantVariable),
		handled: make(map[*ast.Ident]bool),
	}
	stack := []ast.Node{}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return false
			}
			if len(stack) != 0 {
				function.parents[node] = stack[len(stack) - 1]
			}
			stack = append(stack, node)
			return true
		},
	)
	ast.Inspect(body, function.visit)
	for _, identifier := range function.uses {
		if variable := function.variable(identifier);
			variable != nil && variable.pointer && !function.handled[identifier] {
			variable.open = true
		}
	}
	for _, object := range function.order {
		function.contexts(function.variables[object])
	}
}

// variable returns the tracked variable an identifier refers to, or nil
// when its type is not a package-level named struct or a pointer to one.
func (f *variantFunction) variable(identifier *ast.Ident) *variantVariable {
	object, ok := f.info.ObjectOf(identifier).(*types.Var)
	if !ok || object.IsField() {
		return nil
	}
	if variable, found := f.variables[object]; found {
		return variable
	}
	key, fields, ok := f.structOf(object.Type())
	if !ok {
		return nil
	}
	_, pointer := types.Unalias(object.Type()).(*types.Pointer)
	variable := &variantVariable{key: key, fields: fields, pointer: pointer}
	f.variables[object] = variable
	f.order = append(f.order, object)
	return variable
}

// fieldOf returns the variable and field of a field selection on a
// variable, also when the expression selects, indexes or dereferences
// further into that field; direct reports that it does not.
func (f *variantFunction) fieldOf(expression ast.Expr) (*variantVariable, string, bool) {
	direct := true
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.SelectorExpr:
			identifier, ok := current.X.(*ast.Ident)
			selection := f.info.Selections[current]
			if selection == nil || selection.Kind() != types.FieldVal {
				return nil, "", false
			}
			if !ok {
				expression, direct = current.X, false
				continue
			}
			variable := f.variable(identifier)
			if variable == nil || len(selection.Index()) != 1 {
				return nil, "", false
			}
			f.handled[identifier] = true
			return variable, current.Sel.Name, direct
		case *ast.IndexExpr:
			expression, direct = current.X, false
		case *ast.StarExpr:
			expression, direct = current.X, false
		default:
			return nil, "", false
		}
	}
}

func (f *variantFunction) write(target, value ast.Expr, node ast.Node) {
	variable, field, direct := f.fieldOf(target)
	if variable == nil {
		return
	}
	event := variantEvent{
		node: node,
		field: field,
		set: !direct || value == nil || f.nonzero(value),
	}
	if direct && value != nil && f.discriminatorField(variable.fields, field) {
		event.value, event.display, _ = f.constant(value)
	}
	variable.events = append(variable.events, event)
}

func (f *variantFunction) visit(node ast.Node) bool {
	switch node := node.(type) {
	case *ast.CompositeLit:
		f.compositeLiteral(node)
	case *ast.ValueSpec:
		for _, name := range node.Names {
			if variable := f.variable(name); variable != nil {
				f.handled[name] = true
				variable.origin = variable.origin ||
					len(node.Values) == 0 && !variable.pointer
			}
		}
	case *ast.AssignStmt:
		for index, target := range node.Lhs {
			var value ast.Expr
			if node.Tok == token.ASSIGN || node.Tok == token.DEFINE {
				if len(node.Rhs) == len(node.Lhs) {
					value = node.Rhs[index]
				}
			}
			if identifier, ok := target.(*ast.Ident); ok {
				if variable := f.variable(identifier);
					variable != nil && !f.handled[identifier] {
					f.handled[identifier] = true
					variable.open = variable.open ||
						node.Tok != token.DEFINE ||
						value == nil
				}
				continue
			}
			f.write(target, value, node)
		}
	case *ast.IncDecStmt:
		f.write(node.X, nil, node)
	case *ast.UnaryExpr:
		if node.Op != token.AND {
			break
		}
		if identifier, ok := ast.Unparen(node.X).(*ast.Ident); ok {
			if variable := f.variable(identifier); variable != nil {
				variable.open = true
			}
		}
		f.write(node.X, nil, node)
	case *ast.SelectorExpr:
		f.fieldOf(node)
		f.method(node)
	case *ast.SwitchStmt:
		variable, discriminator, _ := f.fieldOf(node.Tag)
		for _, clause := range node.Body.List {
			for _, value := range clause.(*ast.CaseClause).List {
				f.guarded(variable, discriminator, value, clause)
			}
		}
	case *ast.IfStmt:
		for _, condition := range conjuncts(node.Cond) {
			binary, ok := condition.(*ast.BinaryExpr)
			if !ok || binary.Op != token.EQL {
				continue
			}
			for _, sides := range
				[][2]ast.Expr{{binary.X, binary.Y}, {binary.Y, binary.X}} {
				variable, discriminator, _ := f.fieldOf(sides[0])
				f.guarded(variable, discriminator, sides[1], node.Body)
			}
		}
	case *ast.Ident:
		f.uses = append(f.uses, node)
	}
	return true
}

// method opens a variable whose method with a pointer receiver is selected,
// because the method may change any field.
func (f *variantFunction) method(selector *ast.SelectorExpr) {
	identifier, ok := selector.X.(*ast.Ident)
	selection := f.info.Selections[selector]
	if !ok || selection == nil || selection.Kind() == types.FieldVal {
		return
	}
	variable := f.variable(identifier)
	if variable == nil {
		return
	}
	f.handled[identifier] = true
	if _, pointer := selection.Obj().Type().(*types.Signature).Recv().Type().(*types.Pointer);
		pointer {
		variable.open = true
	}
}

// compositeLiteral makes a literal assigned to a new variable that
// variable's origin, and records any other literal as a context of its own.
func (f *variantFunction) compositeLiteral(literal *ast.CompositeLit) {
	key, fields, ok := f.structOf(f.info.TypeOf(literal))
	if !ok {
		return
	}
	var bound ast.Node = literal
	parent := f.parents[literal]
	if unary, ok := parent.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		bound, parent = unary, f.parents[unary]
	}
	var target *ast.Ident
	switch parent := parent.(type) {
	case *ast.AssignStmt:
		for index, value := range parent.Rhs {
			if value == bound && len(parent.Lhs) == len(parent.Rhs) {
				target, _ = parent.Lhs[index].(*ast.Ident)
			}
		}
	case *ast.ValueSpec:
		for index, value := range parent.Values {
			if value == bound && len(parent.Names) == len(parent.Values) {
				target = parent.Names[index]
			}
		}
	}
	variable := (*variantVariable)(nil)
	if target != nil {
		variable = f.variable(target)
	}
	if variable == nil || variable.key != key {
		f.literal(literal)
		return
	}
	if define, ok := parent.(*ast.AssignStmt); ok && define.Tok != token.DEFINE {
		return
	}
	f.handled[target] = true
	variable.origin = true
	for field, value := range literalFields(literal, fields) {
		event := variantEvent{node: literal, field: field, set: f.nonzero(value)}
		if f.discriminatorField(fields, field) {
			event.value, event.display, _ = f.constant(value)
		}
		variable.events = append(variable.events, event)
	}
}

// guarded ties every field of the variable read or written under a
// comparison of its discriminator with a constant to that value.
func (f *variantFunction) guarded(
	variable *variantVariable,
	discriminator string,
	value ast.Expr,
	body ast.Node,
) {
	exact, display, ok := f.constant(value)
	if variable == nil || !ok || !f.discriminatorField(variable.fields, discriminator) {
		return
	}
	set := make(map[string]bool)
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if expression, ok := node.(ast.Expr); ok {
				if read, field, _ := f.fieldOf(expression); read == variable {
					set[field] = true
				}
			}
			return true
		},
	)
	f.record(variable.key, variable.fields, discriminator, exact, display, set, false)
}

func conjuncts(condition ast.Expr) []ast.Expr {
	if binary, ok := ast.Unparen(condition).(*ast.BinaryExpr); ok && binary.Op == token.LAND {
		return append(conjuncts(binary.X), conjuncts(binary.Y)...)
	}
	return []ast.Expr{ast.Unparen(condition)}
}

// contexts records, for each constant discriminator write, the fields
// written on a path through it. Writes before it persist; writes after it
// count until another write of the same discriminator.
func (f *variantFunction) contexts(variable *variantVariable) {
	for _, write := range variable.events {
		if write.value == "" {
			continue
		}
		set := make(map[string]bool)
		for _, event := range variable.events {
			if event.field != write.field && f.reaches(variable, write, event) {
				set[event.field] = set[event.field] || event.set
			}
		}
		f.record(
			variable.key,
			variable.fields,
			write.field,
			write.value,
			write.display,
			set,
			variable.origin && !variable.open,
		)
	}
}

func (f *variantFunction) reaches(variable *variantVariable, write, event variantEvent) bool {
	if !f.compatible(write.node, event.node) {
		return false
	}
	if event.node.Pos() <= write.node.Pos() {
		return true
	}
	for _, other := range variable.events {
		if other.field == write.field &&
			other.node.Pos() > write.node.Pos() &&
			other.node.Pos() < event.node.Pos() &&
			f.compatible(other.node, write.node) &&
			f.compatible(other.node, event.node) {
			return false
		}
	}
	return true
}

// compatible reports whether one execution can pass through both nodes:
// they are not in different branches of one if or switch, and the earlier
// one is not in a branch that ends the function or leaves the enclosing
// statement before the later one.
func (f *variantFunction) compatible(first, second ast.Node) bool {
	if first.Pos() > second.Pos() {
		first, second = second, first
	}
	path := map[ast.Node]ast.Node{}
	for child, node := first, f.parents[first];
		node != nil;
		child, node = node, f.parents[node] {
		path[node] = child
	}
	var secondChild ast.Node
	common := second
	for common != nil && common != first {
		if _, found := path[common]; found {
			break
		}
		secondChild, common = common, f.parents[common]
	}
	if common == nil || common == first || secondChild == nil {
		return true
	}
	firstChild := path[common]
	switch common := common.(type) {
	case *ast.IfStmt:
		if firstChild != common.Cond &&
			secondChild != common.Cond &&
			firstChild != common.Init {
			return false
		}
	case *ast.BlockStmt:
		switch f.parents[common].(type) {
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			return false
		}
	}
	for node := f.parents[first]; node != common; node = f.parents[node] {
		var list []ast.Stmt
		switch node := node.(type) {
		case *ast.BlockStmt:
			list = node.List
		case *ast.CaseClause:
			list = node.Body
		case *ast.CommClause:
			list = node.Body
		}
		if terminates(&ast.BlockStmt{List: list}) {
			return false
		}
	}
	return true
}

// hiddenSum returns the first discriminator, in field order, for which two
// fields are each set for one value and absent for the other's, and never
// set for the same value, with a description of every field taking part.
func (s *structVariants) hiddenSum(object types.Object) (string, []string) {
	fields, ok := object.Type().Underlying().(*types.Struct)
	if s == nil || !ok {
		return "", nil
	}
	for index := range fields.NumFields() {
		discriminator := fields.Field(index).Name()
		values := make([]string, 0)
		for shown := range s.display {
			if shown[0] == discriminator {
				values = append(values, shown[1])
			}
		}
		if len(values) < 2 {
			continue
		}
		slices.SortFunc(
			values,
			func(a, b string) int {
				return strings.Compare(
					s.display[[2]string{discriminator, a}],
					s.display[[2]string{discriminator, b}],
				)
			},
		)
		set := make([][]string, fields.NumFields())
		unset := make([][]string, fields.NumFields())
		for field := range fields.NumFields() {
			name := fields.Field(field).Name()
			for _, value := range values {
				if s.tied[[3]string{discriminator, name, value}] {
					set[field] = append(set[field], value)
				} else if s.absent[[3]string{discriminator, name, value}] {
					unset[field] = append(unset[field], value)
				}
			}
		}
		taking := make([]bool, fields.NumFields())
		for first := range fields.NumFields() {
			for second := range fields.NumFields() {
				if crosses(set[first], unset[second]) &&
					crosses(set[second], unset[first]) &&
					!crosses(set[first], set[second]) {
					taking[first], taking[second] = true, true
				}
			}
		}
		parts := make([]string, 0)
		for field, takes := range taking {
			if !takes {
				continue
			}
			shown := func(values []string) string {
				names := make([]string, 0, 4)
				for _, value := range values[:min(len(values), 3)] {
					names = append(
						names,
						s.display[[2]string{discriminator, value}],
					)
				}
				if len(values) > 3 {
					names = append(
						names,
						fmt.Sprintf("%d more", len(values) - 3),
					)
				}
				return strings.Join(names, " or ")
			}
			parts = append(
				parts,
				fmt.Sprintf(
					"%s for %s but not %s",
					fields.Field(field).Name(),
					shown(set[field]),
					shown(unset[field]),
				),
			)
		}
		if len(parts) != 0 {
			return discriminator, parts
		}
	}
	return "", nil
}

// crosses reports whether two lists of values share one.
func crosses(set, unset []string) bool {
	for _, value := range set {
		if slices.Contains(unset, value) {
			return true
		}
	}
	return false
}
