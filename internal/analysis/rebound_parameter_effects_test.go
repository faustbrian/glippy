package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunControlFlowLeavesReboundParametersUnknown covers a parameter that
// the function may rebind before it ends the value: the value ended may
// then be another than the caller passed, so the summary is unknown.
func TestRunControlFlowLeavesReboundParametersUnknown(t *testing.T) {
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

import (
	"database/sql"
	"io"
)

type counter int

func (counter) Close() error { return nil }

type resettable struct{ count int }

func (r *resettable) reset() { r.count = 0 }
func (resettable) Close() error { return nil }

func closeOwn(closer io.Closer) { _ = closer.Close() }
func closeValue(closer resettable) { _ = closer.Close() }
func closePointer(closer *resettable) {
	closer.reset()
	_ = closer.Close()
}
func closeShadowed(other io.Closer, closer io.Closer) {
	{
		closer := other
		_ = closer
	}
	_ = closer.Close()
}
func closeSelfAssigned(other io.Closer, closer io.Closer) {
	var kept io.Closer
	closer, kept = (closer), other
	_ = kept
	_ = closer.Close()
}
func closeSwapped(other io.Closer, closer io.Closer) {
	closer, other = other, closer
	_ = closer.Close()
}
func closeOther(other io.Closer, closer io.Closer) {
	closer = other
	_ = closer.Close()
}
func closeRedeclared(closer io.Closer) {
	closer, picked := pick()
	_ = picked
	_ = closer.Close()
}
func pick() (io.Closer, bool) { return nil, false }
func closeIncremented(closer counter) {
	closer++
	_ = closer.Close()
}
func closeAddressed(closer io.Closer) {
	retain(&closer)
	_ = closer.Close()
}
func retain(*io.Closer) {}
func closeReset(closer resettable) {
	closer.reset()
	_ = closer.Close()
}
func closeResetValue(closer resettable) {
	reset := closer.reset
	reset()
	_ = closer.Close()
}
func closeRangedValue(closer io.Closer) {
	for _, closer = range []io.Closer{} {}
	_ = closer.Close()
}
func closeRangedKey(closer io.Closer) {
	for closer = range map[io.Closer]bool{} {}
	_ = closer.Close()
}
func closeInLiteral(other io.Closer, closer io.Closer) {
	swap := func() { closer = other }
	_ = closer.Close()
	swap()
}
func rollbackOther(other *sql.Tx, transaction *sql.Tx) {
	transaction = other
	_ = transaction.Rollback()
}
func closeBodyOther(other io.ReadCloser, body io.ReadCloser) {
	body = other
	_ = body.Close()
}

func inspect() {
	closeOwn(nil)
	closeValue(resettable{})
	closePointer(nil)
	closeShadowed(nil, nil)
	closeSelfAssigned(nil, nil)
	closeSwapped(nil, nil)
	closeOther(nil, nil)
	closeRedeclared(nil)
	closeIncremented(0)
	closeAddressed(nil)
	closeReset(resettable{})
	closeResetValue(resettable{})
	closeRangedValue(nil)
	closeRangedKey(nil)
	closeInLiteral(nil, nil)
	rollbackOther(nil, nil)
	closeBodyOther(nil, nil)
}
`,
	)
	summaries := inspectedParameterEffects(t, root, "rebound-parameter-effects")
	for _, name := range
		[]string{
			"closeOwn",
			"closeValue",
			"closePointer",
			"closeShadowed",
			"closeSelfAssigned",
		} {
		summary := summaries[name]
		if !summary.GuaranteesAny(rules.ParameterEffectClose) ||
			summary.Kinds != rules.ParameterEffectClose {
			t.Errorf("%s summary = %#v, want a close", name, summary)
		}
	}
	for _, name := range
		[]string{
			"closeSwapped",
			"closeOther",
			"closeRedeclared",
			"closeIncremented",
			"closeAddressed",
			"closeReset",
			"closeResetValue",
			"closeRangedValue",
			"closeRangedKey",
			"closeInLiteral",
			"rollbackOther",
			"closeBodyOther",
		} {
		if summary := summaries[name]; summary.Known {
			t.Errorf("%s summary = %#v, want an ambiguous summary", name, summary)
		}
	}
}

// inspectedParameterEffects returns, for each call statement in the
// fixture's inspect function, the summary of its last argument.
func inspectedParameterEffects(
	t *testing.T,
	root string,
	ruleID string,
) map[string]rules.ParameterEffectSummary {
	t.Helper()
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
	summaries := make(map[string]rules.ParameterEffectSummary)
	metadata := controlFlowMetadata(ruleID)
	metadata.RequiresEffectFacts = true
	rule := controlFlowRule{
		metadata: metadata,
		run: func(ctx *rules.ControlFlowContext) ([]rules.Finding, error) {
			declaration, ok := ctx.Function().(*ast.FuncDecl)
			if !ok || declaration.Name.Name != "inspect" {
				return nil, nil
			}
			for _, statement := range declaration.Body.List {
				call := statement.(*ast.ExprStmt).X.(*ast.CallExpr)
				name := call.Fun.(*ast.Ident).Name
				summaries[name] = ctx.ParameterEffect(call, len(call.Args) - 1)
			}
			return nil, nil
		},
	}
	registry, err := rules.NewRegistry(rule)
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
	return summaries
}
