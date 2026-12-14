package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestReceiverSummariesHandOffToOpaqueHelpers covers a receiver passed to
// a statically resolved helper. A helper whose parameter summary is
// unknown on its own, as one that calls a function variable, hands the
// receiver off, as calling the helper directly does, but only at that
// argument position. A helper that is unknown because it calls back into
// the method stays unknown, whichever is declared first (DEVELOP-7482).
func TestReceiverSummariesHandOffToOpaqueHelpers(t *testing.T) {
	t.Parallel()

	header := "package project\n\ntype conn struct{ count int }\n\n" +
		"func (*conn) Close() error { return nil }\n\nvar sink = func(*conn) {}\n\n"
	declarations := []string{
		"func keep(c *conn) { sink(c) }\n",
		"func look(c *conn) int { return c.count }\n",
		"func split(first, second *conn) {\n\tsink(first)\n\t_ = second.count\n}\n",
		"func (c *conn) Park() { keep(c) }\n",
		"func (c *conn) Peek() { _ = look(c) }\n",
		"func (c *conn) Give() { split(c, nil) }\n",
		"func (c *conn) Lend() { split(nil, c) }\n",
		"func (c *conn) Retry() { again(c) }\n",
		"func again(c *conn) {\n\tif c.count > 0 { c.Retry() }\n\tsink(c)\n}\n",
	}
	inspect := "func inspect(c *conn) {\n\tc.Park()\n\tc.Peek()\n\tc.Give()\n" +
		"\tc.Lend()\n\tc.Retry()\n}\n"
	handOff := rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectTransfer,
		GuaranteedKinds: rules.ParameterEffectTransfer,
	}
	borrow := rules.ParameterEffectSummary{Known: true}
	want := map[string]rules.ParameterEffectSummary{
		"Park": handOff,
		"Peek": borrow,
		"Give": handOff,
		"Lend": borrow,
		"Retry": {},
	}
	reversed := slices.Clone(declarations)
	slices.Reverse(reversed)
	for _, ordered := range [][]string{declarations, reversed} {
		source := header + strings.Join(ordered, "") + inspect
		summaries := receiverEffects(t, source)
		for name, expected := range want {
			if summary := summaries[name]; summary != expected {
				t.Errorf(
					"%s summary = %#v, want %#v in\n%s",
					name,
					summary,
					expected,
					source,
				)
			}
		}
	}
}

// TestParameterSummariesStayUnknownThroughOpaqueHelpers covers a plain
// parameter passed to a helper whose summary is unknown: only a receiver
// is handed off there, so the parameter stays unknown.
func TestParameterSummariesStayUnknownThroughOpaqueHelpers(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

type conn struct{}

var sink = func(*conn) {}

func keep(c *conn) { sink(c) }
func forward(c *conn) { keep(c) }
func inspect() { forward(nil) }
`,
	)
	loaded, err := analysis.LoadPackages(
		context.Background(),
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"."},
			Requirement: rules.RequireControlFlow,
			LoadEffectFacts: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	summary := rules.ParameterEffectSummary{Known: true}
	metadata := controlFlowMetadata("forwarded-parameter-effects")
	metadata.RequiresEffectFacts = true
	registry, err := rules.NewRegistry(
		controlFlowRule{
			metadata: metadata,
			run: func(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
				declaration, ok := ctx.Function().(*ast.FuncDecl)
				if ok && declaration.Name.Name == "inspect" {
					call := declaration.
						Body.
						List[0].(*ast.ExprStmt).X.(*ast.CallExpr)
					summary = ctx.ParameterEffect(call, 0)
				}
				return nil, nil
			},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	selection, err := registry.Resolve(rules.PresetCorrectness, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := analysis.RunControlFlow(context.Background(), loaded, registry, selection);
		err != nil {
		t.Fatal(err)
	}
	if summary.Known {
		t.Fatalf("forward summary = %#v, want unknown", summary)
	}
}
