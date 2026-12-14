package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestRunControlFlowSummarizesRangedParameterElements(t *testing.T) {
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
	"context"
	"database/sql"
	"io"
)

func borrow(io.Closer) {}

func closeAll(closers ...io.Closer) {
	for _, closer := range closers { _ = closer.Close() }
}
func closeSlice(closers []io.Closer) {
	for _, closer := range closers { _ = closer.Close() }
}
func closeArray(closers [2]io.Closer) {
	for _, closer := range closers { _ = closer.Close() }
}
func closeVia(closers ...io.Closer) { closeSlice(closers) }
func cancelAll(cancels ...context.CancelFunc) {
	for _, cancel := range cancels { cancel() }
}
func rollbackAll(transactions ...*sql.Tx) {
	for _, transaction := range transactions { _ = transaction.Rollback() }
}
func readAll(closers ...io.Closer) {
	for _, closer := range closers { borrow(closer) }
}
func countAll(closers ...io.Closer) int {
	count := 0
	for range closers { count++ }
	for index, _ := range closers { count += index }
	var closer io.Closer
	for _, _ = range closers { borrow(closer) }
	return count
}
func maybeCloseAll(close bool, closers ...io.Closer) {
	for _, closer := range closers {
		if close { _ = closer.Close() }
	}
}
func closeUntilError(closers ...io.Closer) error {
	for _, closer := range closers {
		if err := closer.Close(); err != nil { return err }
	}
	return nil
}
func closeSkipping(skip bool, closers ...io.Closer) {
	for _, closer := range closers {
		_ = closer.Close()
		if skip { continue }
	}
}
func closeOther(other io.Closer, closers ...io.Closer) {
	for _, closer := range closers {
		closer = other
		_ = closer.Close()
	}
}
func closeAssigned(closers ...io.Closer) {
	var closer io.Closer
	for _, closer = range closers { _ = closer.Close() }
}
func closeIndexed(closers ...io.Closer) {
	for index := range closers { _ = closers[index].Close() }
}
func closeWithCallback(closers ...io.Closer) {
	for _, closer := range closers {
		_ = closer.Close()
		run(func() error { return nil })
	}
}
func run(func() error) {}
func closeOpaque(closers ...io.Closer) {
	for _, closer := range closers { opaque(closer) }
}
func closeMap(closers map[string]io.Closer) {
	for _, closer := range closers { _ = closer.Close() }
}
func closeUnlessSkip(skip bool, closers ...io.Closer) {
	if skip { closers = nil }
	for _, closer := range closers { _ = closer.Close() }
}
func closeRedeclared(closers ...io.Closer) {
	closers, picked := pick(closers)
	for _, closer := range closers { _ = closer.Close() }
	_ = picked
}
func pick([]io.Closer) ([]io.Closer, bool) { return nil, false }
func closeAddressed(closers ...io.Closer) {
	retain(&closers)
	for _, closer := range closers { _ = closer.Close() }
}
func retain(*[]io.Closer) {}
func closeRangedInto(closers ...io.Closer) {
	for _, closers = range [][]io.Closer{} {}
	for _, closer := range closers { _ = closer.Close() }
}
func closeAlias(closers ...io.Closer) {
	for _, closer := range closers {
		alias := closer
		_ = alias.Close()
	}
}
func closeCaptured(closers ...io.Closer) {
	for _, closer := range closers {
		defer func() { _ = closer.Close() }()
	}
}
func closeLabeled(closers ...io.Closer) {
outer:
	for _, closer := range closers {
		_ = closer.Close()
		for index := 0; index < 1; index++ { continue outer }
	}
}
func rangeInt(count int) {
	for range count {}
}
func rangeFunc(sequence func(func(io.Closer) bool)) {
	for closer := range sequence { _ = closer.Close() }
}
type closerList []io.Closer

// reset hands its receiver to a helper so that its own summary stays a
// borrow; only the range guard then sees that it may rebind the list.
func (list *closerList) reset() { clearList(list) }
func clearList(list *closerList) { *list = nil }
func closeReset(closers closerList) {
	closers.reset()
	for _, closer := range closers { _ = closer.Close() }
}
type naturalList []io.Closer

func (list *naturalList) reset() { *list = nil }
func closeNaturalReset(closers naturalList) {
	closers.reset()
	for _, closer := range closers { _ = closer.Close() }
}
func closeResetValue(closers closerList) {
	reset := closers.reset
	reset()
	for _, closer := range closers { _ = closer.Close() }
}
func closeOverwriting(other io.Closer, closers ...io.Closer) {
	for index, closer := range closers {
		_ = closer.Close()
		if index + 1 < len(closers) { closers[index + 1] = other }
	}
}
func closeArrayWriting(other io.Closer, closers [2]io.Closer) {
	for _, closer := range closers {
		_ = closer.Close()
		closers[1] = other
	}
}

type pipe struct{}

// closeLater hands on a variadic Close, callable with no arguments.
func (pipe) Close(...bool) error { return nil }
func closeLater(run func(func(...bool) error), value pipe) { run(value.Close) }

var opaque func(io.Closer)

func inspect() {
	closeAll(nil)
	closeSlice(nil)
	closeArray([2]io.Closer{})
	closeVia(nil)
	cancelAll(nil)
	rollbackAll(nil)
	readAll(nil)
	countAll(nil)
	maybeCloseAll(false, nil)
	closeUntilError(nil)
	closeSkipping(false, nil)
	closeOther(nil, nil)
	closeAssigned(nil)
	closeIndexed(nil)
	closeWithCallback(nil)
	closeOpaque(nil)
	closeMap(nil)
	closeUnlessSkip(true, nil)
	closeRedeclared(nil)
	closeAddressed(nil)
	closeRangedInto(nil)
	closeAlias(nil)
	closeCaptured(nil)
	closeLabeled(nil)
	rangeInt(1)
	rangeFunc(nil)
	closeReset(nil)
	closeResetValue(nil)
	closeNaturalReset(nil)
	closeOverwriting(nil, nil)
	closeArrayWriting(nil, [2]io.Closer{})
	closeLater(nil, pipe{})
}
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
	summaries := make(map[string]rules.ParameterEffectSummary)
	metadata := controlFlowMetadata("ranged-parameter-effects")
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
	for name, kind := range
		map[string]rules.ParameterEffectKind{
			"closeAll": rules.ParameterEffectClose,
			"closeSlice": rules.ParameterEffectClose,
			"closeArray": rules.ParameterEffectClose,
			"closeVia": rules.ParameterEffectClose,
			"closeWithCallback": rules.ParameterEffectClose,
			"closeCaptured": rules.ParameterEffectTransfer,
			"closeArrayWriting": rules.ParameterEffectClose,
			"cancelAll": rules.ParameterEffectCancelInvoke,
			"rollbackAll": rules.ParameterEffectTransactionComplete,
		} {
		summary := summaries[name]
		if !summary.GuaranteesAny(kind) || summary.Kinds != kind {
			t.Errorf("%s summary = %#v, want every element ended", name, summary)
		}
	}
	// A parameter the function may rebind, including through a reset that
	// writes through its receiver, is handed off before its range is
	// reached.
	for _, name := range
		[]string{
			"closeUnlessSkip",
			"closeRedeclared",
			"closeAddressed",
			"closeRangedInto",
			"closeReset",
			"closeResetValue",
			"closeNaturalReset",
			"closeLater",
		} {
		summary := summaries[name]
		if !summary.GuaranteesAny(rules.ParameterEffectTransfer) ||
			summary.Kinds != rules.ParameterEffectTransfer {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
	for _, name := range []string{"readAll", "countAll"} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range
		[]string{
			"maybeCloseAll",
			"closeUntilError",
			"closeSkipping",
			"closeOther",
			"closeAssigned",
			"closeIndexed",
			"closeOpaque",
			"closeMap",
			"closeAlias",
			"closeLabeled",
			"rangeInt",
			"rangeFunc",
			"closeOverwriting",
		} {
		if summary := summaries[name]; summary.Known {
			t.Errorf("%s summary = %#v, want an ambiguous summary", name, summary)
		}
	}
}
