package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strconv"
	"strings"
	"unicode"
)

const duplicateSubtestNameID = "duplicate-subtest-name"

type duplicateSubtestNameRule struct{}

// NewDuplicateSubtestNameRule constructs the rule for case tables whose
// subtest names repeat.
func NewDuplicateSubtestNameRule() Rule {
	return duplicateSubtestNameRule{}
}

func (duplicateSubtestNameRule) Metadata() Metadata {
	return Metadata{
		ID: duplicateSubtestNameID,
		Summary: "detects case tables in which two cases pass the same name to t.Run",
		Documentation: "A table-driven test that names each subtest after a case field relies on the names being distinct. When two cases set that field to the same constant, go test gives the second one the same name with a #01 suffix: a failure no longer says which case failed, and go test -run selects both. The rule reports a case whose constant name, after go test's rewrite of spaces to underscores and of unprintable characters to escapes, equals an earlier case's, when a range over a slice or array literal passes the case field itself to t.Run or b.Run on a test declared outside the loop.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"Only a range with := over a slice or array literal, or over a local variable bound to one that is used only as a range operand or with len and cap, is checked. Map tables cannot repeat a key, and tables passed to helpers or changed before the loop are not checked.",
			"The name must be a field of the case value, or of a local copy made with :=, passed unchanged as the first argument of a Run call that is a statement of the loop body itself, directly on a *testing.T or *testing.B variable declared outside the loop, not through a struct that embeds one. Computed names, such as fmt.Sprintf results or concatenations, are not checked.",
			"A loop body that can continue, break, return, jump, skip or fail the test, panic or exit before the Run call, that passes the test to a function, calls a local function value or a function literal in place before the call or in the Run arguments, in a function that assigns the test anywhere, that assigns to the case or the test, also in a range clause, takes the case's address or uses it in a closure before the call, or whose Run call passes the case to a function, is not checked, since the repeated case may then run under another name or not at all.",
			"A loop body that can leave the loop after the Run call, or make a call there that the rule treats as one that may stop the test (the calls listed above, a call passed the test, a local function value, or a function literal called in place, including in defer and go), is not checked, and neither is a Run call on a package-level test variable or on one whose address the function takes. A function that stops the test without being passed it, such as a method of a value that holds the test or a third-party logger's Fatal, is not recognized, and neither is a subtest body that stops the parent test.",
			"A table of pointers ranged over by more than one loop is not checked, since an earlier loop can change a case through its pointer.",
			"Cases whose name is not a constant, or is empty, are not compared; go test numbers empty names instead of repeating them.",
			"No fix is offered, because which case to rename is a test decision.",
		},
		Examples: []Example{
			{
				Title: "Name each case distinctly",
				Incorrect: "tests := []struct {\n\tname string\n\tin   string\n}{\n\t{name: \"empty\", in: \"\"},\n\t{name: \"empty\", in: \" \"},\n}\nfor _, tt := range tests {\n\tt.Run(tt.name, func(t *testing.T) { check(t, tt.in) })\n}",
				Correct: "tests := []struct {\n\tname string\n\tin   string\n}{\n\t{name: \"empty\", in: \"\"},\n\t{name: \"blank\", in: \" \"},\n}\nfor _, tt := range tests {\n\tt.Run(tt.name, func(t *testing.T) { check(t, tt.in) })\n}",
			},
		},
	}
}

func (duplicateSubtestNameRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			duplicateSubtestNameID,
		)
	}
	if declaration.Body == nil || !isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	walker := subtestNameWalker{
		info: ctx.Info(),
		body: declaration.Body,
		parents: make(map[ast.Node]ast.Node),
		uses: make(map[types.Object][]*ast.Ident),
	}
	walker.index()
	findings := make([]Finding, 0)
	// Two loops over one table would otherwise report each case twice.
	type checkedTable struct {
		table *ast.CompositeLit
		field int
	}
	checked := make(map[checkedTable]bool)
	var findingErr error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			statement, _ := node.(*ast.RangeStmt)
			if findingErr != nil || statement == nil {
				return findingErr == nil
			}
			table, field := walker.namedTable(statement)
			if table == nil || checked[checkedTable{table, field}] {
				return true
			}
			checked[checkedTable{table, field}] = true
			found, err := duplicateNameFindings(ctx, table, field)
			findings = append(findings, found...)
			findingErr = err
			return true
		},
	)
	return findings, findingErr
}

// duplicateNameFindings reports each element of the table whose constant
// name, as go test rewrites it, repeats an earlier element's.
func duplicateNameFindings(
	ctx *TypesContext,
	table *ast.CompositeLit,
	index int,
) ([]Finding, error) {
	info := ctx.Info()
	// The case type and the table's element type are identical, so the
	// field index is valid for both.
	structure := tableCaseStruct(info.TypeOf(table)).Underlying().(*types.Struct)
	first := make(map[string]ast.Expr)
	findings := make([]Finding, 0)
	for _, element := range table.Elts {
		value := caseFieldValue(info, element, structure, index)
		if value == nil {
			continue
		}
		name := info.Types[value].Value
		if name == nil || name.Kind() != constant.String || constant.StringVal(name) == "" {
			continue
		}
		rewritten := rewriteSubtestName(constant.StringVal(name))
		earlier, repeated := first[rewritten]
		if !repeated {
			first[rewritten] = value
			continue
		}
		at, err := ctx.Range(value)
		if err != nil {
			return nil, err
		}
		earlierAt, err := ctx.Range(earlier)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: duplicateSubtestNameID,
				Message: fmt.Sprintf(
					"subtest name %q is already used by an earlier case in this table, so go test tells them apart only by a numbered suffix such as #01",
					rewritten,
				),
				Range: at,
				Label: "repeated name",
				Related: []Related{
					{
						Range: earlierAt,
						Message: "the earlier case with this name",
						Label: "first used here",
					},
				},
				Help: "give each case a distinct name",
			},
		)
	}
	return findings, nil
}

// caseFieldValue returns the expression a table element sets the field
// to, or nil when the element is not a struct literal or omits the field.
func caseFieldValue(
	info *types.Info,
	element ast.Expr,
	structure *types.Struct,
	index int,
) ast.Expr {
	if unary, ok := ast.Unparen(element).(*ast.UnaryExpr); ok && unary.Op == token.AND {
		element = unary.X
	}
	value, _ := ast.Unparen(element).(*ast.CompositeLit)
	if value == nil {
		return nil
	}
	for position, item := range value.Elts {
		pair, keyed := item.(*ast.KeyValueExpr)
		if !keyed && position == index {
			return item
		}
		if keyed && pair.Key.(*ast.Ident).Name == structure.Field(index).Name() {
			return pair.Value
		}
	}
	return nil
}

// rewriteSubtestName applies go test's rewrite of a subtest name: spaces
// become underscores and unprintable characters become quoted escapes.
func rewriteSubtestName(name string) string {
	var builder strings.Builder
	for _, character := range name {
		switch {
		case unicode.IsSpace(character):
			builder.WriteByte('_')
		case !strconv.IsPrint(character):
			quoted := strconv.QuoteRune(character)
			builder.WriteString(quoted[1:len(quoted) - 1])
		default:
			builder.WriteRune(character)
		}
	}
	return builder.String()
}

// subtestNameWalker finds ranges over case tables whose loop body names a
// subtest after a case field.
type subtestNameWalker struct {
	info *types.Info
	body *ast.BlockStmt
	parents map[ast.Node]ast.Node
	uses map[types.Object][]*ast.Ident
}

// index records each node's parent and each object's uses in the body.
func (w subtestNameWalker) index() {
	var stack []ast.Node
	ast.Inspect(
		w.body,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if len(stack) != 0 {
				w.parents[node] = stack[len(stack) - 1]
			}
			stack = append(stack, node)
			if identifier, ok := node.(*ast.Ident);
				ok && w.info.Uses[identifier] != nil {
				w.uses[w.info.Uses[identifier]] = append(
					w.uses[w.info.Uses[identifier]],
					identifier,
				)
			}
			return true
		},
	)
}

// namedTable returns the table literal a range iterates and the index of
// the case field its body passes to Run, or nil when the range does not
// have that shape.
func (w subtestNameWalker) namedTable(statement *ast.RangeStmt) (*ast.CompositeLit, int) {
	caseValue, _ := statement.Value.(*ast.Ident)
	if caseValue == nil || statement.Tok != token.DEFINE {
		return nil, 0
	}
	table := w.tableLiteral(statement, false)
	if table == nil {
		return nil, 0
	}
	if _, ok := types.Unalias(w.info.TypeOf(table)).Underlying().(*types.Map); ok {
		return nil, 0
	}
	cases := []types.Object{w.info.Defs[caseValue]}
	for position, item := range statement.Body.List {
		call, receiver, field, found := w.runField(statement, item, cases)
		if found {
			for _, before := range statement.Body.List[:position] {
				if !w.inertBefore(before, cases, receiver) {
					return nil, 0
				}
			}
			if !w.inertArgument(call.Args[1], cases, receiver) ||
				w.assignsAnywhere(w.body, receiver) ||
				!w.reachesNextIteration(
					statement.Body.List[position + 1:],
					receiver,
				) {
				return nil, 0
			}
			return table, field
		}
		if copied := w.caseCopy(item, cases); copied != nil {
			cases = append(cases, copied)
		}
	}
	return nil, 0
}

// tableLiteral returns the slice, array or map literal of struct cases a
// range iterates directly, or through a local variable bound to it and used
// only as a range operand or with len and cap. Unless anyRanges is set, a
// table of pointers ranged by more than one loop is not returned, since an
// earlier loop can change a case through its pointer.
func (w subtestNameWalker) tableLiteral(
	statement *ast.RangeStmt,
	anyRanges bool,
) *ast.CompositeLit {
	if literal, ok := ast.Unparen(statement.X).(*ast.CompositeLit); ok {
		return casesLiteral(w.info, literal)
	}
	identifier, _ := ast.Unparen(statement.X).(*ast.Ident)
	if identifier == nil {
		return nil
	}
	object, _ := w.info.Uses[identifier].(*types.Var)
	if object == nil || object.Pos() < w.body.Pos() || object.Pos() >= w.body.End() {
		return nil
	}
	var literal *ast.CompositeLit
	switch definition := w.parents[w.definition(object)].(type) {
	case *ast.AssignStmt:
		if definition.Tok == token.DEFINE &&
			len(definition.Lhs) == 1 &&
			len(definition.Rhs) == 1 {
			literal, _ = ast.Unparen(definition.Rhs[0]).(*ast.CompositeLit)
		}
	case *ast.ValueSpec:
		if len(definition.Names) == 1 && len(definition.Values) == 1 {
			literal, _ = ast.Unparen(definition.Values[0]).(*ast.CompositeLit)
		}
	}
	if literal == nil {
		return nil
	}
	_, pointers := types.Unalias(tableCaseElement(w.info.TypeOf(literal))).(*types.Pointer)
	for _, use := range w.uses[object] {
		switch parent := w.parents[use].(type) {
		case *ast.RangeStmt:
			// Another range over a table of pointers can change a case
			// before this loop reads it.
			if parent.X != use || pointers && !anyRanges && parent != statement {
				return nil
			}
		case *ast.CallExpr:
			builtin, _ := w.info.Uses[calleeIdentifier(parent.Fun)].(*types.Builtin)
			if builtin == nil || builtin.Name() != "len" && builtin.Name() != "cap" {
				return nil
			}
		default:
			return nil
		}
	}
	return casesLiteral(w.info, literal)
}

// definition returns the identifier that declares the object in the body.
func (w subtestNameWalker) definition(object types.Object) ast.Node {
	var found ast.Node
	ast.Inspect(
		w.body,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && w.info.Defs[identifier] == object {
				found = identifier
			}
			return found == nil
		},
	)
	return found
}

// tableCaseElement returns the element type of a slice or array type.
func tableCaseElement(type_ types.Type) types.Type {
	switch value := types.Unalias(type_).Underlying().(type) {
	case *types.Slice:
		return value.Elem()
	case *types.Array:
		return value.Elem()
	}
	return nil
}

// casesLiteral returns the literal when its elements are struct cases.
func casesLiteral(info *types.Info, literal *ast.CompositeLit) *ast.CompositeLit {
	if tableCaseStruct(info.TypeOf(literal)) == nil {
		return nil
	}
	return literal
}

// runField returns a Run call that the statement makes on a test declared
// outside the loop, its receiver and the index of the case field passed
// unchanged as its name.
func (w subtestNameWalker) runField(
	loop *ast.RangeStmt,
	statement ast.Stmt,
	cases []types.Object,
) (*ast.CallExpr, types.Object, int, bool) {
	expression, _ := statement.(*ast.ExprStmt)
	if expression == nil {
		return nil, nil, 0, false
	}
	call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
	if call == nil || len(call.Args) != 2 {
		return nil, nil, 0, false
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Run" {
		return nil, nil, 0, false
	}
	method, _ := w.info.Uses[selector.Sel].(*types.Func)
	if method == nil ||
		method.Pkg() == nil ||
		method.Pkg().Path() != "testing" ||
		testingContextType(w.info.TypeOf(selector.X)) == "" ||
		len(w.info.Selections[selector].Index()) != 1 {
		// A Run promoted from an embedded test runs on a field the rule
		// does not track.
		return nil, nil, 0, false
	}
	receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
	if receiver == nil {
		return nil, nil, 0, false
	}
	parent := w.info.Uses[receiver]
	if parent == nil ||
		parent.Pos() >= loop.Pos() && parent.Pos() < loop.End() ||
		parent.Pkg() != nil && parent.Parent() == parent.Pkg().Scope() ||
		w.addressTaken(parent) {
		// A package variable, or one whose address is taken, may be
		// reassigned where the rule cannot see.
		return nil, nil, 0, false
	}
	name, _ := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
	if name == nil {
		return nil, nil, 0, false
	}
	base, _ := ast.Unparen(name.X).(*ast.Ident)
	selection := w.info.Selections[name]
	if base == nil ||
		!containsObject(cases, w.info.Uses[base]) ||
		selection == nil ||
		selection.Kind() != types.FieldVal ||
		len(selection.Index()) != 1 {
		return nil, nil, 0, false
	}
	return call, parent, selection.Index()[0], true
}

// caseCopy returns the variable a statement such as tc := tc copies a case
// into, or nil.
func (w subtestNameWalker) caseCopy(statement ast.Stmt, cases []types.Object) types.Object {
	assignment, _ := statement.(*ast.AssignStmt)
	if assignment == nil ||
		assignment.Tok != token.DEFINE ||
		len(assignment.Lhs) != 1 ||
		len(assignment.Rhs) != 1 {
		return nil
	}
	source, _ := ast.Unparen(assignment.Rhs[0]).(*ast.Ident)
	target, _ := assignment.Lhs[0].(*ast.Ident)
	if source == nil || target == nil || !containsObject(cases, w.info.Uses[source]) {
		return nil
	}
	return w.info.Defs[target]
}

// inertBefore reports whether a statement before the Run call always lets
// the loop reach it and leaves every case variable's fields unchanged:
// outside closures it has no branch, return or call that may end the test,
// and uses a case only by reading a field. Assignments to the test are
// rejected for the whole function by assignsAnywhere.
func (w subtestNameWalker) inertBefore(
	statement ast.Stmt,
	cases []types.Object,
	receiver types.Object,
) bool {
	if w.caseCopyOf(statement, cases) {
		return true
	}
	inert := true
	var closures int
	var stack []ast.Node
	ast.Inspect(
		statement,
		func(node ast.Node) bool {
			if node == nil {
				if _, ok := stack[len(stack) - 1].(*ast.FuncLit); ok {
					closures--
				}
				stack = stack[:len(stack) - 1]
				return true
			}
			stack = append(stack, node)
			switch value := node.(type) {
			case *ast.FuncLit:
				closures++
			case *ast.BranchStmt, *ast.ReturnStmt:
				inert = inert && closures != 0
			case *ast.CallExpr:
				inert = inert && (closures != 0 || !w.mayEndTest(value, receiver))
			case *ast.RangeStmt:
				if value.Tok == token.ASSIGN {
					for _, target := range []ast.Expr{value.Key, value.Value} {
						inert = inert &&
							!w.namesAny(target, cases, receiver)
					}
				}
			case *ast.Ident:
				if containsObject(cases, w.info.Uses[value]) {
					inert = inert && closures == 0 && w.fieldRead(value)
				}
			}
			return inert
		},
	)
	return inert
}

// caseCopyOf reports whether the statement is a copy such as tc := tc of
// one of the case variables.
func (w subtestNameWalker) caseCopyOf(statement ast.Stmt, cases []types.Object) bool {
	return w.caseCopy(statement, cases) != nil
}

// inertArgument reports whether the Run call's function argument uses a
// case only by reading its fields, outside the function literals it passes,
// since Go leaves the order of evaluating the name and that argument open.
func (w subtestNameWalker) inertArgument(
	argument ast.Expr,
	cases []types.Object,
	receiver types.Object,
) bool {
	inert := true
	called := make(map[*ast.FuncLit]bool)
	ast.Inspect(
		argument,
		func(node ast.Node) bool {
			if call, ok := node.(*ast.CallExpr); ok {
				if literal, ok := ast.Unparen(call.Fun).(*ast.FuncLit); ok {
					called[literal] = true
				}
			}
			switch value := node.(type) {
			case *ast.FuncLit:
				// A literal that is only passed runs after the name is read;
				// one called here runs before Run.
				return called[value]
			case *ast.CallExpr:
				inert = inert && !w.mayEndTest(value, receiver)
			case *ast.Ident:
				if containsObject(cases, w.info.Uses[value]) {
					inert = inert && w.fieldRead(value)
				}
			}
			return inert
		},
	)
	return inert
}

// mayEndTest reports whether a call may stop the test before the Run call:
// one that endsTest names, one that is passed the test, which a helper
// such as skipOnWindows(t) may skip, and a call of a local function value,
// whose body the rule does not follow.
func (w subtestNameWalker) mayEndTest(call *ast.CallExpr, receiver types.Object) bool {
	if w.endsTest(call) {
		return true
	}
	for _, argument := range call.Args {
		if w.mentions(argument, receiver) {
			return true
		}
	}
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.FuncLit:
		// A function literal called in place may stop the test itself.
		return true
	case *ast.Ident:
		_, variable := w.info.Uses[function].(*types.Var)
		return variable
	}
	return false
}

// reachesNextIteration reports whether the statements after the Run call
// always let the loop go on to the next case on the same test: outside
// closures they have no break, goto or return and no call that may end
// the test.
func (w subtestNameWalker) reachesNextIteration(statements []ast.Stmt, receiver types.Object) bool {
	reaches := true
	for _, statement := range statements {
		ast.Inspect(
			statement,
			func(node ast.Node) bool {
				switch value := node.(type) {
				case *ast.FuncLit:
					return false
				case *ast.BranchStmt:
					reaches = reaches &&
						value.Tok == token.CONTINUE &&
						value.Label == nil
				case *ast.ReturnStmt:
					reaches = false
				case *ast.CallExpr:
					reaches = reaches && !w.mayEndTest(value, receiver)
				}
				return reaches
			},
		)
	}
	return reaches
}

// addressTaken reports whether the function takes the variable's address
// anywhere, so that it may be changed through a pointer.
func (w subtestNameWalker) addressTaken(object types.Object) bool {
	for _, use := range w.uses[object] {
		var node ast.Node = use
		for {
			parent, ok := w.parents[node].(*ast.ParenExpr)
			if !ok {
				break
			}
			node = parent
		}
		if unary, ok := w.parents[node].(*ast.UnaryExpr); ok && unary.Op == token.AND {
			return true
		}
	}
	return false
}

// mentions reports whether an expression refers to the object.
func (w subtestNameWalker) mentions(expression ast.Expr, object types.Object) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident);
				ok && w.info.Uses[identifier] == object {
				found = true
			}
			return !found
		},
	)
	return found
}

// assignsAnywhere reports whether the function assigns the test variable
// anywhere, including in a closure a subtest may call, so that a later
// iteration may run on another parent.
func (w subtestNameWalker) assignsAnywhere(body *ast.BlockStmt, receiver types.Object) bool {
	assigns := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			var targets []ast.Expr
			switch value := node.(type) {
			case *ast.AssignStmt:
				targets = value.Lhs
			case *ast.RangeStmt:
				if value.Tok == token.ASSIGN {
					targets = []ast.Expr{value.Key, value.Value}
				}
			}
			for _, target := range targets {
				identifier, _ := ast.Unparen(target).(*ast.Ident)
				assigns = assigns ||
					identifier != nil && w.info.Uses[identifier] == receiver
			}
			return !assigns
		},
	)
	return assigns
}

// namesAny reports whether a range target is a case variable, a field of
// one, or the test.
func (w subtestNameWalker) namesAny(
	target ast.Expr,
	cases []types.Object,
	receiver types.Object,
) bool {
	found := false
	ast.Inspect(
		target,
		func(node ast.Node) bool {
			if identifier, ok := node.(*ast.Ident); ok {
				object := w.info.Uses[identifier]
				found = found || object == receiver || containsObject(cases, object)
			}
			return !found
		},
	)
	return found
}

// endsTest reports whether a call stops the test or the process, so that
// the Run call after it is not reached: panic, runtime.Goexit, os.Exit, the
// log package's Fatal and Panic functions and methods, and the testing
// package's Skip and Fatal methods and FailNow.
func (w subtestNameWalker) endsTest(call *ast.CallExpr) bool {
	var identifier *ast.Ident
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.Ident:
		identifier = function
	case *ast.SelectorExpr:
		identifier = function.Sel
	}
	switch callee := w.info.Uses[identifier].(type) {
	case *types.Builtin:
		return callee.Name() == "panic"
	case *types.Func:
		if callee.Pkg() == nil {
			return false
		}
		name := callee.Name()
		switch callee.Pkg().Path() {
		case "runtime":
			return name == "Goexit"
		case "os":
			return name == "Exit"
		case "log":
			return strings.HasPrefix(name, "Fatal") || strings.HasPrefix(name, "Panic")
		case "testing":
			return strings.HasPrefix(name, "Skip") ||
				strings.HasPrefix(name, "Fatal") ||
				name == "FailNow"
		}
	}
	return false
}

// fieldRead reports whether a case identifier is the base of a field
// selection that is only read: not assigned, incremented or addressed.
func (w subtestNameWalker) fieldRead(identifier *ast.Ident) bool {
	selector, _ := w.parents[identifier].(*ast.SelectorExpr)
	selection := w.info.Selections[selector]
	if selector == nil || selection == nil || selection.Kind() != types.FieldVal {
		return false
	}
	var expression ast.Node = selector
	for {
		switch parent := w.parents[expression].(type) {
		case *ast.SelectorExpr:
			// A method may change the value it is called on.
			if selection := w.info.Selections[parent];
				selection == nil || selection.Kind() != types.FieldVal {
				return false
			}
			expression = parent
			continue
		case *ast.IndexExpr, *ast.ParenExpr:
			expression = parent
			continue
		case *ast.AssignStmt:
			for _, target := range parent.Lhs {
				if target == expression {
					return false
				}
			}
		case *ast.IncDecStmt:
			return false
		case *ast.UnaryExpr:
			return parent.Op != token.AND
		}
		return true
	}
}

func containsObject(objects []types.Object, object types.Object) bool {
	if object == nil {
		return false
	}
	for _, candidate := range objects {
		if candidate == object {
			return true
		}
	}
	return false
}
