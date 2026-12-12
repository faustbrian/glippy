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
			"The name must be a field of the case value, or of a local copy made with :=, passed unchanged as the first argument of a Run call that is a statement of the loop body itself, on a *testing.T or *testing.B declared outside the loop. Computed names, such as fmt.Sprintf results or concatenations, are not checked.",
			"A loop body that can continue, break, return or jump before the Run call, or that assigns to the case, takes its address, or uses it in a closure before the call, is not checked, since the repeated case may then run under another name or not at all.",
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
	var findingErr error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			statement, _ := node.(*ast.RangeStmt)
			if findingErr != nil || statement == nil {
				return findingErr == nil
			}
			table, field := walker.namedTable(statement)
			if table == nil {
				return true
			}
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
	field *types.Var,
) ([]Finding, error) {
	info := ctx.Info()
	structure := tableCaseStruct(info.TypeOf(table)).Underlying().(*types.Struct)
	index := -1
	for position := range structure.NumFields() {
		if structure.Field(position) == field {
			index = position
		}
	}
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
					"subtest name %q is already used by an earlier case in this table, so go test runs both as the same subtest",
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
		if keyed && info.Uses[pair.Key.(*ast.Ident)] == structure.Field(index) {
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

// namedTable returns the table literal a range iterates and the case field
// its body passes to Run, or nil when the range does not have that shape.
func (w subtestNameWalker) namedTable(statement *ast.RangeStmt) (*ast.CompositeLit, *types.Var) {
	caseValue, _ := statement.Value.(*ast.Ident)
	if caseValue == nil || statement.Tok != token.DEFINE {
		return nil, nil
	}
	table := w.tableLiteral(statement)
	if table == nil {
		return nil, nil
	}
	if _, ok := types.Unalias(w.info.TypeOf(table)).Underlying().(*types.Map); ok {
		return nil, nil
	}
	cases := []types.Object{w.info.Defs[caseValue]}
	for _, item := range statement.Body.List {
		if field := w.runField(statement, item, cases); field != nil {
			return table, field
		}
		if copied := w.caseCopy(item, cases); copied != nil {
			cases = append(cases, copied)
			continue
		}
		if !w.inertBefore(item, cases) {
			return nil, nil
		}
	}
	return nil, nil
}

// tableLiteral returns the slice or array literal a range iterates
// directly, or through a local variable bound to it and used only as a
// range operand or with len and cap.
func (w subtestNameWalker) tableLiteral(statement *ast.RangeStmt) *ast.CompositeLit {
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
	for _, use := range w.uses[object] {
		switch parent := w.parents[use].(type) {
		case *ast.RangeStmt:
			if parent.X != use {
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

// casesLiteral returns the literal when its elements are struct cases.
func casesLiteral(info *types.Info, literal *ast.CompositeLit) *ast.CompositeLit {
	if tableCaseStruct(info.TypeOf(literal)) == nil {
		return nil
	}
	return literal
}

// runField returns the case field passed unchanged as the name of a Run
// call that the statement makes on a test declared outside the loop.
func (w subtestNameWalker) runField(
	loop *ast.RangeStmt,
	statement ast.Stmt,
	cases []types.Object,
) *types.Var {
	expression, _ := statement.(*ast.ExprStmt)
	if expression == nil {
		return nil
	}
	call, _ := ast.Unparen(expression.X).(*ast.CallExpr)
	if call == nil || len(call.Args) != 2 {
		return nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Run" {
		return nil
	}
	method, _ := w.info.Uses[selector.Sel].(*types.Func)
	if method == nil || method.Pkg() == nil || method.Pkg().Path() != "testing" {
		return nil
	}
	receiver, _ := ast.Unparen(selector.X).(*ast.Ident)
	if receiver == nil {
		return nil
	}
	parent := w.info.Uses[receiver]
	if parent == nil || parent.Pos() >= loop.Pos() && parent.Pos() < loop.End() {
		return nil
	}
	name, _ := ast.Unparen(call.Args[0]).(*ast.SelectorExpr)
	if name == nil {
		return nil
	}
	base, _ := ast.Unparen(name.X).(*ast.Ident)
	selection := w.info.Selections[name]
	if base == nil ||
		!containsObject(cases, w.info.Uses[base]) ||
		selection == nil ||
		selection.Kind() != types.FieldVal ||
		len(selection.Index()) != 1 {
		return nil
	}
	field, _ := selection.Obj().(*types.Var)
	return field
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
// it has no branch or return outside closures, and it uses a case only by
// reading a field outside closures.
func (w subtestNameWalker) inertBefore(statement ast.Stmt, cases []types.Object) bool {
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
