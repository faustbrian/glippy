package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"slices"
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
		Documentation: "A table-driven test lists its cases as struct values. When a field, such as the expected result want or a per-case assert function, is set in the table but never read, the test never checks it and passes whatever the code does; the reader sees an expected value and assumes it is compared. The rule reports a field that a slice, array or map literal in a function in a _test.go file sets, when the table's struct type is anonymous or declared in a _test.go file and every use of the table and its cases is one it can follow, and none of them reads the field.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategorySuspicious},
		KnownLimitations: []string{
			"The rule follows only a table bound to a local variable with := or var, or ranged over directly, in the function that declares it. The table may be ranged over with :=, indexed, or passed to len or cap; a case may have its fields read, have them assigned, or be copied to another local variable of the case type, other than a closure's named result, that is used the same way, including inside closures such as t.Run bodies. Any other use, such as passing the table or a case to a helper, calling a method on a case, taking its address, comparing or converting it, or storing it in another value, means its fields may be read elsewhere, so the table is not reported.",
			"Tables declared at package level or returned by a helper are not checked.",
			"Embedded fields and blank fields are not reported, and neither are named struct types declared outside _test.go files, whose fields belong to the code under test; an alias of an anonymous struct counts as anonymous.",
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
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			unreadTestCaseFieldID,
		)
	}
	if declaration.Body == nil || !isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	info := ctx.Info()
	parents := make(map[ast.Node]ast.Node)
	uses := make(map[types.Object][]*ast.Ident)
	// A closure's named results leave it through a bare return, which names
	// no variable, so a case copied into one is not followed.
	results := make(map[types.Object]bool)
	var stack []ast.Node
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if len(stack) != 0 {
				parents[node] = stack[len(stack) - 1]
			}
			stack = append(stack, node)
			if literal, ok := node.(*ast.FuncLit); ok && literal.Type.Results != nil {
				for _, field := range literal.Type.Results.List {
					for _, name := range field.Names {
						results[info.Defs[name]] = true
					}
				}
			}
			if identifier, ok := node.(*ast.Ident); ok && info.Uses[identifier] != nil {
				uses[info.Uses[identifier]] = append(
					uses[info.Uses[identifier]],
					identifier,
				)
			}
			return true
		},
	)
	findings := make([]Finding, 0)
	var findingErr error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			literal, _ := node.(*ast.CompositeLit)
			if findingErr != nil || literal == nil {
				return findingErr == nil
			}
			caseType := tableCaseStruct(info.TypeOf(literal))
			if caseType == nil || !declaredInTestFile(ctx, caseType) {
				return true
			}
			tracker := caseTableTracker{
				info: info,
				body: declaration.Body,
				parents: parents,
				uses: uses,
				results: results,
				read: make(map[int]bool),
				seen: make(map[types.Object]bool),
			}
			tracker.table(literal)
			if tracker.escaped {
				return true
			}
			found, err := unreadFieldFindings(ctx, literal, caseType, tracker.read)
			findings = append(findings, found...)
			findingErr = err
			return true
		},
	)
	return findings, findingErr
}

func unreadFieldFindings(
	ctx *TypesContext,
	literal *ast.CompositeLit,
	caseType types.Type,
	read map[int]bool,
) ([]Finding, error) {
	structure := caseType.Underlying().(*types.Struct)
	findings := make([]Finding, 0)
	for index := range structure.NumFields() {
		field := structure.Field(index)
		if field.Embedded() || field.Name() == "_" || read[index] {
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

// caseTableTracker follows one case table through the test function that
// declares it. Only the uses it can see completely are allowed: anything
// else marks the table escaped, since its fields may then be read where the
// rule cannot look.
type caseTableTracker struct {
	info *types.Info
	body *ast.BlockStmt
	parents map[ast.Node]ast.Node
	uses map[types.Object][]*ast.Ident
	results map[types.Object]bool
	read map[int]bool
	seen map[types.Object]bool
	escaped bool
}

// table follows the table literal: ranged over directly, or bound to a
// local variable.
func (t *caseTableTracker) table(literal *ast.CompositeLit) {
	switch parent := t.parents[literal].(type) {
	case *ast.RangeStmt:
		t.rangeOver(parent)
	case *ast.AssignStmt:
		if len(parent.Lhs) != 1 || len(parent.Rhs) != 1 {
			t.escaped = true
			return
		}
		t.tableVariable(t.boundVariable(parent.Lhs[0]))
	case *ast.ValueSpec:
		if len(parent.Names) != 1 || len(parent.Values) != 1 {
			t.escaped = true
			return
		}
		t.tableVariable(t.info.Defs[parent.Names[0]])
	default:
		t.escaped = true
	}
}

// tableVariable follows a local variable that holds the table.
func (t *caseTableTracker) tableVariable(object types.Object) {
	if !t.local(object) {
		t.escaped = true
		return
	}
	for _, use := range t.uses[object] {
		switch parent := t.parents[use].(type) {
		case *ast.RangeStmt:
			if parent.X != use {
				t.escaped = true
			} else {
				t.rangeOver(parent)
			}
		case *ast.CallExpr:
			builtin, _ := t.info.Uses[calleeIdentifier(parent.Fun)].(*types.Builtin)
			t.escaped = t.escaped ||
				builtin == nil ||
				builtin.Name() != "len" && builtin.Name() != "cap"
		case *ast.IndexExpr:
			if parent.X != use {
				t.escaped = true
			} else {
				t.caseUse(parent)
			}
		default:
			t.escaped = true
		}
	}
}

// rangeOver follows the case variable of a range over the table.
func (t *caseTableTracker) rangeOver(statement *ast.RangeStmt) {
	if statement.Value == nil {
		return
	}
	if statement.Tok != token.DEFINE {
		t.escaped = true
		return
	}
	if object := t.info.Defs[statement.Value.(*ast.Ident)]; object != nil {
		t.caseVariable(object)
	}
}

// caseVariable follows every use of a local variable that holds a case.
func (t *caseTableTracker) caseVariable(object types.Object) {
	if t.seen[object] {
		return
	}
	t.seen[object] = true
	for _, use := range t.uses[object] {
		t.caseUse(use)
	}
}

// caseUse classifies one use of a case value: a field selector reads the
// field, a copy to another local of the case type is followed, and the
// target of an assignment receives a value without exposing one.
func (t *caseTableTracker) caseUse(expression ast.Expr) {
	switch parent := t.parents[expression].(type) {
	case *ast.SelectorExpr:
		selection := t.info.Selections[parent]
		if selection == nil || selection.Kind() != types.FieldVal {
			t.escaped = true
			return
		}
		assignment, _ := t.parents[parent].(*ast.AssignStmt)
		if assignment == nil ||
			assignment.Tok != token.ASSIGN ||
			!slices.Contains(assignment.Lhs, ast.Expr(parent)) {
			t.read[selection.Index()[0]] = true
		}
	case *ast.AssignStmt:
		if slices.Contains(parent.Lhs, expression) {
			return
		}
		if len(parent.Lhs) != 1 || len(parent.Rhs) != 1 {
			t.escaped = true
			return
		}
		t.caseCopy(t.boundVariable(parent.Lhs[0]), expression)
	case *ast.ValueSpec:
		if len(parent.Names) != 1 || len(parent.Values) != 1 {
			t.escaped = true
			return
		}
		t.caseCopy(t.info.Defs[parent.Names[0]], expression)
	default:
		t.escaped = true
	}
}

// caseCopy follows a local variable of the case type that a case is
// copied to; a copy to anything else escapes.
func (t *caseTableTracker) caseCopy(object types.Object, value ast.Expr) {
	if !t.local(object) || !types.Identical(object.Type(), t.info.TypeOf(value)) {
		t.escaped = true
		return
	}
	t.caseVariable(object)
}

// boundVariable returns the variable an assignment target names, or nil.
func (t *caseTableTracker) boundVariable(target ast.Expr) types.Object {
	identifier, ok := target.(*ast.Ident)
	if !ok {
		return nil
	}
	if object := t.info.Defs[identifier]; object != nil {
		return object
	}
	return t.info.Uses[identifier]
}

// local reports whether a variable is declared inside the function, so
// every use of it is in the walked body, and is not a closure's named
// result.
func (t *caseTableTracker) local(object types.Object) bool {
	_, variable := object.(*types.Var)
	return variable &&
		!t.results[object] &&
		object.Pos() >= t.body.Pos() &&
		object.Pos() < t.body.End()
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
