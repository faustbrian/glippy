package analysis

import (
	"context"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

// reboundHelpers are the declarations every rebound fixture body may call.
const reboundHelpers = `package sample

type resource struct {
	next *resource
	list []int
}

type plain struct{}

func (*resource) Close() error { return nil }
func (*resource) Ping() {}
func (value *resource) Forget() {
	value = nil
	_ = value.Close()
}
func (plain) Read() {}
func (*plain) Write() {}

var (
	others []*resource
	other *resource
	kept *resource
	dynamic func(*resource)
)

func keep(value *resource) { kept = value }
func lend(*resource) {}
func forget(value *resource) {
	value = nil
	_ = value.Close()
}
func replace(value **resource) { *value = nil }
func release(value **resource) { _ = (*value).Close() }
func peek(value **resource) { _ = *value == nil }
func lendThrough(value **resource) { lend(*value) }
func pingThrough(value **resource) { (*value).Ping() }
func keepThrough(value **resource) { keep(*value) }
func keepWith(value *resource, _ func()) { kept = value }
`

func TestReboundBeforeUseFollowsEveryPathToAnEnd(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		body string
		want bool
	}{
		"replacement": {body: "value = nil", want: true},
		"redeclaration": {body: "value, other := nil, 1; _ = other", want: true},
		"conditional replacement": {body: "if now { value = nil }", want: true},
		"replacement after a borrow": {body: "lend(value); value = other", want: true},
		"later address": {body: "value.Ping(); replace(&value)", want: true},
		"range target": {body: "for _, value = range others {}", want: true},
		"range elsewhere": {body: "for range others {}; value = nil", want: true},
		"unrelated literal": {body: "func() {}(); value = nil", want: true},
		"delegated receiver": {body: "value.Forget()", want: true},
		"delegated argument": {body: "forget(value)", want: true},
		"compared with another": {body: "if value == other { value = nil }", want: true},
		"no use": {body: "replace(nil)", want: false},
		"loop": {body: "for range 2 { value.Ping() }; _ = value.Close()", want: false},
		"unreachable": {body: "return; value = nil", want: false},
		"kept first": {body: "keep(value); value = nil", want: false},
		"closed first": {body: "_ = value.Close(); value = nil", want: false},
		"read-only address": {body: "release(&value); value = nil", want: false},
		"read-only peek": {
			body: "peek(&value); value = other; _ = value.Close()",
			want: true,
		},
		"lent through an address": {
			body: "lendThrough(&value); value = other; _ = value.Close()",
			want: true,
		},
		"pinged through an address": {
			body: "pingThrough(&value); value = other; _ = value.Close()",
			want: true,
		},
		"peek then close": {
			body: "peek(&value); _ = value.Close(); value = nil",
			want: false,
		},
		"kept through an address": {body: "keepThrough(&value); value = nil", want: false},
		"stored address": {body: "p := &value; _ = p; value = nil", want: false},
		"stored while replaced": {body: "value, kept = nil, value", want: false},
		"assigned elsewhere": {body: "alias := value; _ = alias; value = nil", want: false},
		"field": {body: "_ = value.next; value = nil", want: false},
		"method value": {body: "ping := value.Ping; ping(); value = nil", want: false},
		"dynamic call": {body: "dynamic(value); value = nil", want: false},
		"returned": {body: "if now { return }; _ = value; value = nil", want: false},
		"ranged over": {body: "for range value.list {}; value = nil", want: false},
		"captured": {body: "func() { _ = value }(); value = nil", want: false},
		"nil default": {body: "if value == nil { value = other }", want: false},
		"nested nil default": {
			body: "if nil == value { if now { value = kept } }",
			want: false,
		},
		"non-nil guard": {body: "if value != nil { return }; value = other", want: false},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				analysis, definition, variable := reboundFixture(
					t,
					"func target(value *resource, now bool) {\n" +
						test.body +
						"\n}\n",
					"value",
				)
				if got := analysis.reboundBeforeUse(definition, variable);
					got != test.want {
					t.Fatalf(
						"reboundBeforeUse(%q) = %v, want %v",
						test.body,
						got,
						test.want,
					)
				}
			},
		)
	}
}

func TestReboundBeforeUseReadsOnlyEqualityOfOtherValues(t *testing.T) {
	t.Parallel()

	analysis, definition, variable := reboundFixture(
		t,
		"func target(count int) {\n_ = count + 1; count = 0\n}\n",
		"count",
	)
	if analysis.reboundBeforeUse(definition, variable) {
		t.Fatal("an arithmetic use counts as a read")
	}
	analysis, definition, variable = reboundFixture(
		t,
		"func target(value plain) {\nvalue.Write(); value = plain{}\n}\n",
		"value",
	)
	if analysis.reboundBeforeUse(definition, variable) {
		t.Fatal("a method that takes the value's address counts as a read")
	}
}

func TestParameterSummariesMarkPointersOnlyReadThrough(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		declaration string
		want bool
	}{
		"value": {
			declaration: "func target(value resource) { _ = value.Close() }",
			want: false,
		},
		"unused": {declaration: "func target(*resource) {}", want: true},
		"closed": {
			declaration: "func target(value **resource) { _ = (*value).Close() }",
			want: true,
		},
		"passed on": {
			declaration: "func target(value **resource) { keep(*value) }",
			want: true,
		},
		"compared": {
			declaration: "func target(value **resource) { _ = *value == nil }",
			want: true,
		},
		"value method": {
			declaration: "func target(value *plain) { (*value).Read() }",
			want: true,
		},
		"written": {
			declaration: "func target(value **resource) { *value = nil }",
			want: false,
		},
		"copied": {
			declaration: "func target(value **resource) { copied := *value; keep(copied) }",
			want: true,
		},
		"declared": {
			declaration: "func target(value **resource) { var copied = *value; keep(copied) }",
			want: true,
		},
		"stored": {
			declaration: "func target(value **resource) { kept = *value }",
			want: true,
		},
		"returned": {
			declaration: "func target(value **resource) *resource { return *value }",
			want: true,
		},
		"sent": {
			declaration: "func target(value **resource, sink chan *resource) { sink <- *value }",
			want: true,
		},
		"element": {
			declaration: "func target(value **resource) { _ = []*resource{*value} }",
			want: true,
		},
		"keyed element": {
			declaration: "func target(value **resource) { _ = map[int]*resource{0: *value} }",
			want: true,
		},
		"field": {
			declaration: "func target(value **resource) { _ = (*value).next }",
			want: true,
		},
		"field of a value": {
			declaration: "func target(value *resource) { _ = (*value).next }",
			want: false,
		},
		"incremented": {declaration: "func target(value *int) { *value++ }", want: false},
		"address": {
			declaration: "func target(value **resource) { _ = &*value }",
			want: false,
		},
		"range target": {
			declaration: "func target(value **resource) { for _, *value = range others {} }",
			want: false,
		},
		"send channel": {
			declaration: "func target(value *chan *resource) { *value <- nil }",
			want: false,
		},
		"key": {
			declaration: "func target(value **resource) { _ = map[*resource]int{*value: 0} }",
			want: false,
		},
		"address method": {
			declaration: "func target(value *plain) { (*value).Write() }",
			want: false,
		},
		"pointer handed on": {
			declaration: "func target(value **resource) { replace(value) }",
			want: false,
		},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				analysis, definition, _ := reboundFixture(
					t,
					test.declaration + "\n",
					"",
				)
				target := definition.signature
				for function, candidate := range analysis.definitions {
					if candidate.signature == target {
						if got := analysis.
							summary(function, 0).
							OnlyReadsThrough;
							got != test.want {
							t.Fatalf(
								"%s OnlyReadsThrough = %v, want %v",
								test.declaration,
								got,
								test.want,
							)
						}
						return
					}
				}
				t.Fatal("target not found")
			},
		)
	}
}

// TestParameterSummariesMarkPointeesOnlyBorrowedThrough covers pointer
// parameters that only compare the value they point to or lend it to
// calls that borrow it, apart from those that may end it.
func TestParameterSummariesMarkPointeesOnlyBorrowedThrough(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		declaration string
		want bool
	}{
		"unused": {declaration: "func target(*resource) {}", want: true},
		"compared": {
			declaration: "func target(value **resource) { _ = *value == nil }",
			want: true,
		},
		"lent": {declaration: "func target(value **resource) { lend(*value) }", want: true},
		"pinged": {
			declaration: "func target(value **resource) { (*value).Ping() }",
			want: true,
		},
		"value method": {
			declaration: "func target(value *plain) { (*value).Read() }",
			want: true,
		},
		"value": {declaration: "func target(value resource) {}", want: false},
		"closed": {
			declaration: "func target(value **resource) { _ = (*value).Close() }",
			want: false,
		},
		"kept": {
			declaration: "func target(value **resource) { keep(*value) }",
			want: false,
		},
		"forgotten": {
			declaration: "func target(value **resource) { forget(*value) }",
			want: false,
		},
		"dynamic": {
			declaration: "func target(value **resource) { dynamic(*value) }",
			want: false,
		},
		"copied": {
			declaration: "func target(value **resource) { copied := *value; lend(copied) }",
			want: false,
		},
		"field": {
			declaration: "func target(value **resource) { _ = (*value).next }",
			want: false,
		},
		"method value": {
			declaration: "func target(value **resource) { ping := (*value).Ping; ping() }",
			want: false,
		},
		"returned": {
			declaration: "func target(value **resource) *resource { return *value }",
			want: false,
		},
		"captured": {
			declaration: "func target(value **resource) { func() { _ = *value == nil }() }",
			want: false,
		},
		"written": {
			declaration: "func target(value **resource) { _ = *value == nil; *value = nil }",
			want: false,
		},
		"kept then compared": {
			declaration: "func target(value **resource) { keep(*value); _ = *value == nil }",
			want: false,
		},
		"captured then compared": {
			declaration: "func target(value **resource) { func() { lend(*value) }(); _ = *value == nil }",
			want: false,
		},
		"kept beside a literal": {
			declaration: "func target(value **resource) { keepWith(*value, func() {}) }",
			want: false,
		},
		"kept then literal": {
			declaration: "func target(value **resource) { keep(*value); func() {}() }",
			want: false,
		},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				t.Parallel()

				analysis, definition, _ := reboundFixture(
					t,
					test.declaration + "\n",
					"",
				)
				target := definition.signature
				for function, candidate := range analysis.definitions {
					if candidate.signature == target {
						if got := analysis.
							summary(function, 0).
							OnlyBorrowsThrough;
							got != test.want {
							t.Fatalf(
								"%s OnlyBorrowsThrough = %v, want %v",
								test.declaration,
								got,
								test.want,
							)
						}
						return
					}
				}
				t.Fatal("target not found")
			},
		)
	}
}

// TestParameterSummariesMarkReboundOnlyWhenTheyEnd covers summaries the
// rebound walk sees: a receiver or parameter that delegates to a
// method that loses the value is rebound, through a chain declared
// before the method that loses it too, while one that may return
// without an end is not, even when it may lose the value first.
func TestParameterSummariesMarkReboundOnlyWhenTheyEnd(t *testing.T) {
	t.Parallel()

	analysis, _, _ := reboundFixture(
		t,
		"func (value *resource) Outer() { value.Inner() }\n" +
			"func (value *resource) Inner() { value.Lose() }\n" +
			"func (value *resource) Lose() {\n\tvalue = nil\n\t_ = value.Close()\n}\n" +
			"func (value *resource) Delegate() { value.Forget() }\n" +
			"func delegate(value *resource) { value.Forget() }\n" +
			"func maybe(value *resource, now bool) {\n" +
			"\tif now { forget(value) }\n}\n",
		"",
	)
	summaries := make(map[string]bool)
	for function := range analysis.definitions {
		switch function.Name() {
		case "Delegate", "Outer":
			summaries[function.Name()] = analysis.receiverSummary(function).Rebound
		case "delegate", "maybe":
			summaries[function.Name()] = analysis.summary(function, 0).Rebound
		}
	}
	want := map[string]bool{"Delegate": true, "Outer": true, "delegate": true, "maybe": false}
	for name, rebound := range want {
		if summaries[name] != rebound {
			t.Errorf("%s Rebound = %v, want %v", name, summaries[name], rebound)
		}
	}
}

// TestParameterSummariesKeepMutuallyRecursiveRebindsKnown covers a
// receiver whose call reaches a rebound parameter that calls it back.
// Marking the parameter rebound reads the receiver's summary, which must
// not close a cycle that leaves the receiver unknown.
func TestParameterSummariesKeepMutuallyRecursiveRebindsKnown(t *testing.T) {
	t.Parallel()

	analysis, _, _ := reboundFixture(
		t,
		"func (value *resource) Stop() { stop(value, false) }\n" +
			"func stop(value *resource, again bool) {\n" +
			"\tif again { value.Ping() } else { value.Stop() }\n\tvalue = nil\n}\n",
		"",
	)
	for function := range analysis.definitions {
		if function.Name() == "Stop" && !analysis.receiverSummary(function).Known {
			t.Fatalf(
				"Stop receiver = %#v, want a known summary",
				analysis.receiverSummary(function),
			)
		}
	}
}

// reboundFixture type-checks declarations after the shared helpers and
// returns the parameter analysis, the definition of the last declared
// function, and the object of its named parameter, if any.
func reboundFixture(
	t *testing.T,
	declarations string,
	name string,
) (*parameterEffectAnalysis, *parameterEffectDefinition, types.Object) {
	t.Helper()
	files := token.NewFileSet()
	file, err := parser.ParseFile(files, "sample.go", reboundHelpers + declarations, 0)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{
		Types: make(map[ast.Expr]types.TypeAndValue),
		Defs: make(map[*ast.Ident]types.Object),
		Uses: make(map[*ast.Ident]types.Object),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
		Implicits: make(map[ast.Node]types.Object),
		Scopes: make(map[ast.Node]*types.Scope),
	}
	config := types.Config{
		Importer: importer.Default(),
		Error: func(err error) {
			if !strings.Contains(err.Error(), "declared and not used") {
				t.Fatal(err)
			}
		},
	}
	checked, _ := config.Check("example.com/sample", files, []*ast.File{file}, info)
	package_ := &packages.Package{
		ID: "example.com/sample",
		PkgPath: "example.com/sample",
		Fset: files,
		Types: checked,
		TypesInfo: info,
		Syntax: []*ast.File{file},
	}
	packages_ := []*packages.Package{package_}
	analysis := newParameterEffectAnalysis(
		context.Background(),
		packages_,
		newNativeEffectFacts(),
		newNoReturnAnalysis(context.Background(), packages_, nil),
	)
	analysis.buildAll()
	function := file.Decls[len(file.Decls) - 1].(*ast.FuncDecl)
	definition := analysis.definitions[info.Defs[function.Name].(*types.Func)]
	for _, field := range function.Type.Params.List {
		for _, identifier := range field.Names {
			if identifier.Name == name {
				return analysis, definition, info.Defs[identifier]
			}
		}
	}
	return analysis, definition, nil
}
