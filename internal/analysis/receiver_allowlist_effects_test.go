package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunControlFlowHandsOffReceiversUsedOffTheAllowlist covers receiver
// summaries. A use the summary does not follow, such as a method value, an
// interface copy or the receiver's address, may end the receiver under
// another name, so the summary is a hand-off; followed uses keep their
// summary.
func TestRunControlFlowHandsOffReceiversUsedOffTheAllowlist(t *testing.T) {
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
	"io"
	"sync"
)

type resource struct{ count int }

func (*resource) Close() error { return nil }
func (value *resource) read() int { return value.count }
func (value *resource) Shutdown() error { return value.Close() }
func (value *resource) ShutdownParenthesized() error { return (value).Close() }
func (value *resource) ShutdownDiscarding() error {
	_ = value
	return value.Close()
}
func (value *resource) Switched(other *resource) int {
	switch value {
	case other:
		return 1
	}
	switch other {
	case value:
		return 2
	}
	return 0
}
func (*resource) check() error { return nil }
func (value *resource) Checked() error { return run(value.check) }
func (value *resource) Observe(other *resource) int {
	if value == nil || value != other { return 0 }
	_ = value.count
	return value.read()
}
func (value *resource) Hand(keep func(*resource)) { keep(value) }
func (value *resource) Return() *resource { return value }
func (value *resource) ViaMethodValue() error {
	closeIt := value.Close
	return closeIt()
}
func (value *resource) ViaInterface() error {
	var closer io.Closer = value
	return closer.Close()
}
func (value *resource) ViaConversion() error { return io.Closer(value).Close() }
func (value *resource) ViaAlias() error {
	alias := value
	return alias.Close()
}
func (value *resource) ViaAddress() error {
	retain(&value)
	return value.Close()
}
func retain(**resource) {}
func (value *resource) CopyRead() int { copied := *value; return copied.read() }
func (value *resource) ViaCopiedMethodValue() error { c := *value; f := c.Close; return f() }
func (value *resource) CopyEscapes() *resource { copied := *value; return &copied }
func (value *resource) TupleCopy() int { a, b := *value, *value; f := a.Close; _ = f; return b.read() }
func (value *resource) CopyDeclared() int { var copied = *value; return copied.read() }
func (value *resource) ViaDereference() error {
	copied := *value
	return copied.Close()
}
func (value *resource) ViaParenthesizedMethodValue() error { return (value.Close)() }

func (value *resource) ViaLiteral() { defer func() { _ = value.Close() }() }
func (value *resource) ViaGoroutine() { go value.Close() }
func (value *resource) Replace(other *resource) error {
	value = other
	return value.Close()
}

func (value *resource) ViaMethodArgument() error { return run(value.Close) }
func run(operation func() error) error { return operation() }
func (value *resource) KeepReturned(keep bool) *resource {
	if keep { return value }
	_ = value.Close()
	return nil
}
func (value *resource) KeepSent(keep bool, sink chan<- *resource) {
	if keep {
		sink <- value
		return
	}
	_ = value.Close()
}
func (value *resource) KeepListed(keep bool) []*resource {
	if keep { return []*resource{value} }
	_ = value.Close()
	return nil
}

type holder struct{ inner *resource }

func (value *resource) KeepWrapped(keep bool) *holder {
	if keep { return &holder{inner: value} }
	_ = value.Close()
	return nil
}

type closers []io.Closer

func (list closers) CloseAll() { for _, closer := range list { _ = closer.Close() } }
func (list closers) CloseRanged() {
	for _, list = range []closers{} {}
	_ = list
}

type cancel func()

func (invoke cancel) Run() { invoke() }

type optioned struct{}

func (*optioned) Close(options ...int) error { return nil }
func (value *optioned) CloseSpread(options []int) error { return value.Close(options...) }
func (value *optioned) CopyClosedSpread(options []int) error {
	copied := *value
	return copied.Close(options...)
}
func (value *optioned) CopyClosedWithOption() error {
	copied := *value
	return copied.Close(1)
}
func (value *optioned) ViaVariadicMethodValue() error {
	closeIt := value.Close
	return closeIt()
}

type counter int

func (counter) Close() error { return nil }
// reset hands its receiver to a helper, so its own summary is a borrow.
func (number *counter) reset() { zero(number) }
func zero(number *counter) { *number = 0 }
func (number counter) ShutdownValue() error { return number.Close() }
func (number counter) ShutdownReset() error {
	number.reset()
	return number.Close()
}
func (number counter) ShutdownAliased() error {
	closeIt := number.Close
	_ = closeIt
	return number.Close()
}

type service struct{ stopOnce sync.Once }

func (*service) cancel() {}
func (*service) Close() error { return nil }

// Stop hands its cancel method on, but still closes itself on every path.
func (current *service) Stop() error {
	current.stopOnce.Do(current.cancel)
	return current.Close()
}

// StopRebound ranges into its receiver before closing it, so the value
// closed may be another.
func (current *service) StopRebound(others []*service) error {
	current.stopOnce.Do(current.cancel)
	for _, current = range others {}
	return current.Close()
}

func (number counter) ShutdownNext() error {
	number++
	return number.Close()
}
func (number counter) ShutdownAdded() error { return (number + 1).Close() }

func inspect(
	value *resource,
	number counter,
	list closers,
	invoke cancel,
	current *service,
	optional *optioned,
) {
	optional.ViaVariadicMethodValue()
	optional.CopyClosedWithOption()
	optional.CloseSpread(nil)
	optional.CopyClosedSpread(nil)
	number.ShutdownAliased()
	current.Stop()
	current.StopRebound(nil)
	value.ViaMethodArgument()
	value.KeepReturned(false)
	value.KeepSent(false, nil)
	value.KeepListed(false)
	value.KeepWrapped(false)
	value.ViaLiteral()
	value.ViaGoroutine()
	value.Replace(nil)
	list.CloseAll()
	list.CloseRanged()
	invoke.Run()
	value.Shutdown()
	value.ShutdownParenthesized()
	value.ShutdownDiscarding()
	number.ShutdownValue()
	value.Observe(nil)
	value.Switched(nil)
	value.Checked()
	value.Hand(nil)
	value.Return()
	value.ViaMethodValue()
	value.ViaInterface()
	value.ViaConversion()
	value.ViaAlias()
	value.ViaAddress()
	value.ViaDereference()
	value.CopyRead()
	value.ViaCopiedMethodValue()
	value.CopyEscapes()
	value.TupleCopy()
	value.CopyDeclared()
	value.ViaParenthesizedMethodValue()
	number.ShutdownReset()
	number.ShutdownNext()
	number.ShutdownAdded()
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
	metadata := controlFlowMetadata("receiver-allowlist-effects")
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
				name := call.Fun.(*ast.SelectorExpr).Sel.Name
				summaries[name] = ctx.ReceiverEffect(call)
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
	check := func(names []string, kind rules.ParameterEffectKind, want string) {
		t.Helper()
		for _, name := range names {
			summary := summaries[name]
			if !summary.GuaranteesAny(kind) || summary.Kinds != kind {
				t.Errorf("%s summary = %#v, want %s", name, summary, want)
			}
		}
	}
	check(
		[]string{
			"Shutdown",
			"CloseSpread",
			"ShutdownParenthesized",
			"ShutdownDiscarding",
			"ShutdownValue",
			"ShutdownAliased",
			"Stop",
			"ViaParenthesizedMethodValue",
			"CloseAll",
		},
		rules.ParameterEffectClose,
		"a close",
	)
	check(
		[]string{
			"Hand",
			"Return",
			"ViaMethodValue",
			"ViaInterface",
			"ViaConversion",
			"ViaAlias",
			"ViaAddress",
			"ViaDereference",
			"ViaCopiedMethodValue",
			"CopyEscapes",
			"TupleCopy",
			"ViaMethodArgument",
			"ViaVariadicMethodValue",
			"CopyClosedSpread",
			"ViaLiteral",
			"ViaGoroutine",
			"Replace",
			"CloseRanged",
			"ShutdownReset",
			"ShutdownNext",
			"ShutdownAdded",
			"StopRebound",
		},
		rules.ParameterEffectTransfer,
		"a hand-off",
	)
	check([]string{"Run"}, rules.ParameterEffectCancelInvoke, "an invocation")
	// A followed hand-off on one path keeps the close on the other.
	for _, name := range []string{"KeepReturned", "KeepSent", "KeepListed", "KeepWrapped"} {
		summary := summaries[name]
		if !summary.Known ||
			summary.Kinds !=
				rules.ParameterEffectClose | rules.ParameterEffectTransfer {
			t.Errorf("%s summary = %#v, want a close or a hand-off", name, summary)
		}
	}
	for _, name := range
		[]string{
			"Observe",
			"Switched",
			"Checked",
			"CopyClosedWithOption",
			"CopyRead",
			"CopyDeclared",
		} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
}
