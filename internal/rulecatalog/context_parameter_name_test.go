package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const contextParameterNameInput = `package sample

import "context"

type key struct{}

func load(context context.Context, id int) any {
	return context.Value(key{})
}

var handler = func(context context.Context) error {
	return context.Err()
}

func clash(context context.Context) any {
	ctx := 1
	return []any{context, ctx}
}

func named(ctx context.Context, parent context.Context) any {
	return []any{ctx, parent}
}

type other int

func notContext(context other) other {
	return context
}

type service interface {
	Run(context context.Context) error
}
`

const contextParameterNameFixed = `package sample

import "context"

type key struct{}

func load(ctx context.Context, id int) any {
	return ctx.Value(key{})
}

var handler = func(ctx context.Context) error {
	return ctx.Err()
}

func clash(context context.Context) any {
	ctx := 1
	return []any{context, ctx}
}

func named(ctx context.Context, parent context.Context) any {
	return []any{ctx, parent}
}

type other int

func notContext(context other) other {
	return context
}

type service interface {
	Run(context context.Context) error
}
`

func TestContextParameterNameReportsParametersNamedContext(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "context-parameter-name", contextParameterNameInput)
	assertDiagnosticTexts(
		t,
		contextParameterNameInput,
		result,
		"context-parameter-name",
		"context",
		"context",
		"context",
	)
	diagnostics := result.Files[0].Diagnostics
	if diagnostics[0].MessageKey != "context-parameter-name" ||
		diagnostics[0].Message !=
			"parameter named context hides the context package; name it ctx" ||
		len(diagnostics[0].Fixes) != 1 ||
		diagnostics[0].Fixes[0].Name != "rename-to-ctx" ||
		diagnostics[0].Fixes[0].Safety != rules.FixSafe ||
		len(diagnostics[2].Fixes) != 0 {
		t.Fatalf("context-parameter-name diagnostics = %#v", diagnostics)
	}
	if fixed := applyAllSafeFixes(t, result); fixed != contextParameterNameFixed {
		t.Fatalf("fixed source =\n%s", fixed)
	}
}

func TestContextParameterNameWithholdsFixWhenCtxIsDeclared(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nimport \"context\"\n\nvar ctx = 1\n\n" +
		"func load(context context.Context) error { return context.Err() }\n"
	result := runOnePedanticRule(t, "context-parameter-name", input)
	assertDiagnosticTexts(t, input, result, "context-parameter-name", "context")
	if fixes := result.Files[0].Diagnostics[0].Fixes; len(fixes) != 0 {
		t.Fatalf("context-parameter-name fixes = %#v", fixes)
	}
}

func TestContextParameterNameSkipsFunctionsWithoutBody(t *testing.T) {
	t.Parallel()

	result := runRuleWithOptions(
		t,
		"context-parameter-name",
		map[string]string{
			"sample.go": "package sample\n\nimport \"context\"\n\nfunc external(context context.Context)\n",
			"stub.s": "",
		},
		nil,
	)
	if len(result.LoadDiagnostics) != 0 || len(diagnosticsOf(result)) != 0 {
		t.Fatalf("context-parameter-name result = %#v", result)
	}
}

func TestContextParameterNameRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewContextParameterNameRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.FuncDecl{}); err == nil {
		t.Fatal("context-parameter-name accepted a missing context")
	}
}
