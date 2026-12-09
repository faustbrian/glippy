package rules

import (
	"fmt"
	"go/ast"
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
		Documentation: "A payment that is pending, completed with a transaction ID or failed with an error is a sum type: in Rust it is an enum, so a completed payment with an error cannot exist. In Go it is often a struct with a status field and optional fields, and nothing stops a value with both. This restriction rule reads every write and guarded read of a module's structs. A discriminator is a field of a named string or integer type with at least two constants in its package, or a string field whose name ends in kind, type, typ, status, state, op, operation, phase, mode, outcome or variant. The rule reports a struct when the code sets one field for one constant discriminator value but builds values with another without it, sets a second field the other way round, and never sets both for one value. It suggests a sealed interface with one type per value, which missing-sum-type-case then checks, or separate types.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		RequiresDependencySyntax: true,
		Categories: []Category{CategoryMaintainability},
		TargetMatrix: TargetMatrixMerge{Intersect: true},
		KnownLimitations: []string{
			"Evidence comes from non-test files of the struct's own module. A field counts as absent for a value only in a composite literal with that value, in a local variable built from a literal or zero declaration that never escapes by pointer, or where the code assigns the field its zero value; a value completed by another function, such as a constructor's caller, counts as built without the fields that function sets.",
			"Writes are ordered by position and branches by if, switch and select clauses and by branches that end in return, break, continue, goto or panic. A variable written in a loop it outlives counts as changing out of sight. Only variables, not deeper selector paths, are followed.",
			"Only the packages in the load count, so lint the whole module: a partial load can miss the writes and reads that keep a struct from being reported, or that report it. Loads that do not include every test variant, such as file= queries from editors, and modules with a type error in any package report nothing.",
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
		if !file.Target() || strings.HasSuffix(file.Source().Path(), "_test.go") {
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
				key := positionKey(ctx.FileSet(), object.Pos())
				finding, found := evidence.structs[key].hiddenSum(object)
				if !found {
					continue
				}
				if finding.Range, err = file.Range(name); err != nil {
					return nil, err
				}
				findings = append(
					findings,
					PackageFinding{File: file, Finding: finding},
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
	// display names each discriminator and exact value as the code does;
	// tied and absent hold discriminator, field and exact value triples.
	display map[[2]string]string
	tied map[[3]string]bool
	absent map[[3]string]bool
}

// collectVariantEvidence reads each non-test file of the module once.
func collectVariantEvidence(views []PackageDependency, module string) *variantEvidence {
	evidence := &variantEvidence{
		structs: make(map[sourceKey]*structVariants),
		discriminators: make(map[*types.Var]bool),
	}
	for _, view := range views {
		if view.ModulePath() == module && view.IllTyped() {
			return &variantEvidence{incomplete: true}
		}
	}
	seen := make(map[string]bool)
	for _, view := range views {
		if view.ModulePath() != module {
			continue
		}
		collector := &variantFunction{
			info: view.Info(),
			fileSet: view.FileSet(),
			evidence: evidence,
		}
		for _, file := range view.Files() {
			syntax := file.Syntax()
			path := view.FileSet().PositionFor(syntax.Pos(), false).Filename
			if seen[path] || strings.HasSuffix(path, "_test.go") {
				continue
			}
			seen[path] = true
			for _, declaration := range syntax.Decls {
				collector.function(declaration)
			}
		}
	}
	return evidence
}

// variantEvent is a field write; value holds a discriminator's constant.
type variantEvent struct {
	node ast.Node
	field string
	value string
	display string
	set bool
}

type tracked struct {
	key sourceKey
	fields *types.Struct
	pointer bool
	declared token.Pos
	// origin: built from a literal or zero declaration in the function;
	// open: may change out of sight.
	origin bool
	open bool
	events []variantEvent
}

// variantFunction follows the variables of one declaration at a time.
type variantFunction struct {
	info *types.Info
	fileSet *token.FileSet
	evidence *variantEvidence
	parents map[ast.Node]ast.Node
	variables map[*types.Var]*tracked
	order []*types.Var
	handled map[*ast.Ident]bool
	uses []*ast.Ident
}

// structOf returns the package-level named struct a type or a pointer to it
// names, with its declaration position.
func (c *variantFunction) structOf(type_ types.Type) (sourceKey, *types.Struct, bool) {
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

// record stores the fields set for a discriminator value, and those absent:
// every other one of a complete variable, or those written as zero.
func (f *variantFunction) record(variable *tracked, write variantEvent, set map[string]bool) {
	variants := f.evidence.structs[variable.key]
	if variants == nil {
		variants = &structVariants{
			display: map[[2]string]string{},
			tied: map[[3]string]bool{},
			absent: map[[3]string]bool{},
		}
		f.evidence.structs[variable.key] = variants
	}
	shown := [2]string{write.field, write.value}
	if current, found := variants.display[shown]; !found || current == write.value {
		variants.display[shown] = write.display
	}
	for index := range variable.fields.NumFields() {
		field := variable.fields.Field(index).Name()
		written, found := set[field]
		key := [3]string{write.field, field, write.value}
		switch {
		case field == write.field || field == "_":
		case written:
			variants.tied[key] = true
		case found || variable.origin && !variable.open:
			variants.absent[key] = true
		}
	}
}

// discriminatorWords end the name of a plain string field that selects a
// variant rather than holding a name, identifier or message.
var discriminatorWords = strings.Fields(
	"kind mode op operation outcome phase state status typ type variant",
)

// discriminatorField reports whether the named field selects a variant: its
// type is a named enum, a string or integer type with at least two
// constants in its package, or it is a string named as a discriminator.
func (c *variantFunction) discriminatorField(fields *types.Struct, name string) bool {
	for index := range fields.NumFields() {
		if field := fields.Field(index); field.Name() == name {
			if _, found := c.evidence.discriminators[field]; !found {
				c.evidence.discriminators[field] = discriminator(field)
			}
			return c.evidence.discriminators[field]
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
func (c *variantFunction) constant(expression ast.Expr) (string, string, bool) {
	value := c.info.Types[expression].Value
	if value == nil {
		return "", "", false
	}
	exact := value.ExactString()
	identifier, _ := ast.Unparen(expression).(*ast.Ident)
	if selector, ok := ast.Unparen(expression).(*ast.SelectorExpr); ok {
		identifier = selector.Sel
	}
	if _, named := c.info.Uses[identifier].(*types.Const); identifier != nil && named {
		return exact, identifier.Name, true
	}
	return exact, exact, true
}

// nonzero reports whether an expression may hold a value other than its
// type's zero value.
func (c *variantFunction) nonzero(expression ast.Expr) bool {
	value := c.info.Types[expression]
	if value.IsNil() {
		return false
	}
	if value.Value != nil {
		return !slices.Contains(
			[]string{`""`, "0", "false", "(0 + 0i)"},
			value.Value.ExactString(),
		)
	}
	literal, ok := ast.Unparen(expression).(*ast.CompositeLit)
	_, array := value.Type.Underlying().(*types.Array)
	_, structure := value.Type.Underlying().(*types.Struct)
	return !ok || len(literal.Elts) != 0 || !array && !structure
}

// function collects the events of every local variable of a struct type in
// a declaration, including the function literals it contains, and records
// each discriminator write's context.
func (c *variantFunction) function(body ast.Node) {
	function := &variantFunction{
		info: c.info,
		fileSet: c.fileSet,
		evidence: c.evidence,
		parents: make(map[ast.Node]ast.Node),
		variables: make(map[*types.Var]*tracked),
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
			return function.visit(node)
		},
	)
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
func (f *variantFunction) variable(identifier *ast.Ident) *tracked {
	object, ok := f.info.ObjectOf(identifier).(*types.Var)
	if !ok ||
		object.IsField() ||
		object.Pkg() == nil ||
		object.Parent() == object.Pkg().Scope() {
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
	variable := &tracked{key: key, fields: fields, pointer: pointer, declared: object.Pos()}
	f.variables[object] = variable
	f.order = append(f.order, object)
	return variable
}

// fieldOf returns the variable and field an expression selects, indexes or
// dereferences; direct reports that it is the field itself.
func (f *variantFunction) fieldOf(expression ast.Expr) (*tracked, string, bool) {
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
			if variable == nil {
				return nil, "", false
			}
			f.handled[identifier] = true
			if index := selection.Index(); len(index) > 1 {
				return variable, variable.fields.Field(index[0]).Name(), false
			}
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
	if !direct {
		value = nil
	}
	f.event(variable, node, field, value)
}

// event records a write of a field, with a nil value for one that sets it
// without naming the value.
func (f *variantFunction) event(variable *tracked, node ast.Node, field string, value ast.Expr) {
	event := variantEvent{node: node, field: field, set: value == nil || f.nonzero(value)}
	// A write in a loop the variable outlives may reach a later iteration.
	for parent := f.parents[node]; parent != nil; parent = f.parents[parent] {
		_, loop := parent.(*ast.ForStmt)
		_, each := parent.(*ast.RangeStmt)
		variable.open = variable.open || (loop || each) && parent.Pos() > variable.declared
	}
	if value != nil && f.discriminatorField(variable.fields, field) {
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
		selection := f.info.Selections[node]
		if selection == nil || selection.Kind() == types.FieldVal {
			break
		}
		identifier, _ := node.X.(*ast.Ident)
		variable := f.variable(identifier)
		if variable != nil {
			f.handled[identifier] = true
		}
		// A method with a pointer receiver may change the value it is called on.
		receiver := selection.Obj().Type().(*types.Signature).Recv().Type()
		if _, pointer := receiver.(*types.Pointer); pointer && variable != nil {
			variable.open = true
		} else if pointer {
			f.write(node.X, nil, node)
		}
	case *ast.SwitchStmt:
		variable, discriminator, _ := f.fieldOf(node.Tag)
		for _, clause := range node.Body.List {
			for _, value := range clause.(*ast.CaseClause).List {
				f.guarded(variable, discriminator, value, clause)
			}
		}
	case *ast.IfStmt:
		for _, condition := range conjuncts(node.Cond) {
			if binary, ok := condition.(*ast.BinaryExpr); ok && binary.Op == token.EQL {
				variable, discriminator, _ := f.fieldOf(binary.X)
				f.guarded(variable, discriminator, binary.Y, node.Body)
			}
		}
	case *ast.Ident:
		f.uses = append(f.uses, node)
	}
	return true
}

// compositeLiteral makes a literal assigned to a new variable that
// variable's origin, and records any other literal, which nothing completes,
// as a context of its own.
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
	variable := f.variable(target)
	standalone := variable == nil || variable.key != key
	if define, ok := parent.(*ast.AssignStmt); ok && define.Tok != token.DEFINE && !standalone {
		return
	}
	if standalone {
		variable = &tracked{key: key, fields: fields, declared: literal.Pos()}
	}
	variable.origin = true
	for field, value := range literalFields(literal, fields) {
		f.event(variable, literal, field, value)
	}
	if standalone {
		f.contexts(variable)
	}
}

// guarded ties the fields read or written under a discriminator test to its value.
func (f *variantFunction) guarded(variable *tracked, field string, value ast.Expr, body ast.Node) {
	write := variantEvent{field: field}
	ok := false
	write.value, write.display, ok = f.constant(value)
	if variable == nil || !ok || !f.discriminatorField(variable.fields, field) {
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
	f.record(&tracked{key: variable.key, fields: variable.fields}, write, set)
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
func (f *variantFunction) contexts(variable *tracked) {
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
		f.record(variable, write, set)
	}
}

func (f *variantFunction) reaches(variable *tracked, write, event variantEvent) bool {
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

// compatible reports whether one execution can pass through both nodes: not
// in two branches of one statement, nor first in a branch that leaves early.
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

// hiddenSum describes the first discriminator, in field order, for which
// two fields are each set for a value the other is absent for, and never set
// for the same value, naming every field taking part, and suggests the fix.
func (s *structVariants) hiddenSum(object types.Object) (Finding, bool) {
	fields, ok := object.Type().Underlying().(*types.Struct)
	if s == nil || !ok {
		return Finding{}, false
	}
	for index := range fields.NumFields() {
		discriminator := fields.Field(index).Name()
		values := make([]string, 0)
		for shown := range s.display {
			if shown[0] == discriminator {
				values = append(values, shown[1])
			}
		}
		slices.Sort(values)
		set := make([][]string, fields.NumFields())
		unset := make([][]string, fields.NumFields())
		for field := range fields.NumFields() {
			for _, value := range values {
				key := [3]string{discriminator, fields.Field(field).Name(), value}
				if s.tied[key] {
					set[field] = append(set[field], value)
				} else if s.absent[key] {
					unset[field] = append(unset[field], value)
				}
			}
		}
		shown := func(values []string) string {
			names := make([]string, 0, len(values))
			for _, value := range values {
				names = append(names, s.display[[2]string{discriminator, value}])
			}
			if len(names) > 3 {
				names = append(names[:3], fmt.Sprintf("%d more", len(values) - 3))
			}
			return strings.Join(names, " or ")
		}
		parts := make([]string, 0)
		for first := range fields.NumFields() {
			for second := range fields.NumFields() {
				if crosses(set[first], unset[second]) &&
					crosses(set[second], unset[first]) &&
					!crosses(set[first], set[second]) {
					parts = append(
						parts,
						fmt.Sprintf(
							"%s for %s but not %s",
							fields.Field(first).Name(),
							shown(set[first]),
							shown(unset[first]),
						),
					)
					break
				}
			}
		}
		if len(parts) != 0 {
			return Finding{
				MessageKey: "hidden-sum-type",
				Message: fmt.Sprintf(
					"%s's %s decides which fields are set: %s",
					object.Name(),
					discriminator,
					strings.Join(parts, "; "),
				),
				Help: fmt.Sprintf(
					"make %s a sealed interface with one type per %s value, which missing-sum-type-case checks, or split it into separate types",
					object.Name(),
					discriminator,
				),
			}, true
		}
	}
	return Finding{}, false
}

// crosses reports whether two lists of values share one.
func crosses(set, unset []string) bool {
	return slices.ContainsFunc(
		set,
		func(value string) bool {
			return slices.Contains(unset, value)
		},
	)
}
