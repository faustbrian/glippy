package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// TestRunControlFlowFollowsFieldAddressesAndReceiverCopies covers a
// composite literal that holds only the address of a field, which cannot
// end the value, and a copy of the value made with *value, which borrows
// it only when the copy itself is a borrow. A copy into a named result
// that a naked or explicit return hands back hands the value off.
func TestRunControlFlowFollowsFieldAddressesAndReceiverCopies(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n\nrequire github.com/jmoiron/sqlx v1.0.0\n\n" +
			"replace github.com/jmoiron/sqlx => ./sqlx\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "sqlx", "go.mod"),
		"module github.com/jmoiron/sqlx\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "sqlx", "sqlx.go"),
		"package sqlx\n\nimport \"database/sql\"\n\ntype Tx struct{ *sql.Tx }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

import (
	"database/sql"
	"io"
	"time"
	"unsafe"

	"github.com/jmoiron/sqlx"
)

type state struct{ conn io.Closer }
type limits struct {
	count int
	tags [2]string
}
type handle int

func (handle) Close() error { return nil }

type wrapped struct{ handle handle }
type embedded struct{}

func (*embedded) Close() error { return nil }

type client struct {
	embedded
	base string
	timeout time.Duration
	inner io.Closer
	state state
	reader io.Reader
	limits limits
	raw unsafe.Pointer
	wrapped wrapped
	address uintptr
}

type addresses struct {
	state *state
	reader *io.Reader
	limits *limits
	embedded *embedded
	raw *unsafe.Pointer
	wrapped *wrapped
	address *uintptr
}
type box struct{ client client }

var saved client

type options struct{ timeout *time.Duration }
type holder struct{ inner *io.Closer }
type owner struct{ client *client }

func (*client) Close() error { return nil }
func (current *client) send(budget options) error {
	_ = budget
	return nil
}
func (current *client) Options() options { return options{timeout: &current.timeout} }
func (current *client) Send() error {
	return current.send(options{timeout: &current.timeout})
}
func (current *client) Inner() holder { return holder{inner: &current.inner} }
func (current *client) Owner() owner { return owner{client: current} }
func (current *client) Request() error {
	peer := *current
	peer.base = "https://example.test"
	return peer.send(options{timeout: &peer.timeout})
}
func (current *client) CloseCopy() error {
	peer := *current
	return peer.Close()
}
func (current *client) EscapeCopy() *client {
	peer := *current
	return &peer
}
func (current *client) Indexed(table map[*client]*client) options {
	return options{timeout: &table[current].timeout}
}
func (current *client) State() addresses { return addresses{state: &current.state} }
func (current *client) Reader() addresses { return addresses{reader: &current.reader} }
func (current *client) Raw() addresses { return addresses{raw: &current.raw} }
func (current *client) Wrapped() addresses { return addresses{wrapped: &current.wrapped} }
func (current *client) Address() addresses { return addresses{address: &current.address} }
func (current *client) CopyAndClose() error {
	peer, err := *current, current.Close()
	_ = peer
	return err
}
func (current *client) CopyAndRebind(next *client) error {
	var old client
	old, current = *current, next
	_ = old
	return current.Close()
}
func (current *client) CopyTwice() error {
	first, second := *current, *current
	_ = second
	return first.Close()
}
func (current *client) Limits() addresses { return addresses{limits: &current.limits} }
func (current *client) Embedded() addresses {
	return addresses{embedded: &current.embedded}
}
func (current *client) CopyDeclared() error {
	var peer = *current
	return peer.send(options{})
}
func (current *client) CopyAssigned() error {
	var peer client
	peer = *current
	return peer.send(options{})
}
func (current *client) CopyDeclaredClose() error {
	var peer = *current
	return peer.Close()
}
func (current *client) CopyPairedClose() error {
	count, peer := 1, *current
	_ = count
	return peer.Close()
}

// adoptVia summarizes Adopt's source before Adopt's receiver, which must
// still see that Adopt rebinds its receiver.
func adoptVia(source **client) error {
	var other client
	return other.Adopt(source)
}
func (current *client) Adopt(source **client) error {
	current = *source
	return current.Close()
}
func (current *client) CopyPaired() error {
	count, peer := 1, *current
	_ = count
	return peer.send(options{})
}
func (current *client) MaybeCloseCopy(now bool) error {
	peer := *current
	if now { return peer.Close() }
	return nil
}
func (current *client) StoreCopy(target *box) {
	peer := *current
	target.client = peer
}
func (current *client) StoreDirect(target *box) { target.client = *current }
func (current *client) CaptureCopy() func() error {
	peer := *current
	return func() error { return peer.Close() }
}
func (current *client) Save() { saved = *current }
func (current *client) SnapNaked() (out client) {
	out = *current
	return
}
func (current *client) SnapExplicit() (out client, err error) {
	out = *current
	return out, nil
}
func (current *client) SnapSometimes(keep bool) (out client) {
	out = *current
	if keep { return }
	return client{}
}
func (current *client) SnapReplaced() (out client, err error) {
	out = *current
	err = out.send(options{})
	return client{}, err
}
func (current *client) SnapEarly(skip bool) (out client, count int) {
	if skip { return }
	out = *current
	count = len(out.base)
	return client{}, count
}
func (current *client) DeferredAlias() int {
	var peer client
	defer func() { peer.Close() }()
	peer = *current
	return len(peer.base)
}
func (current *client) PointerAlias() error {
	var peer client
	alias := &peer
	peer = *current
	return alias.Close()
}
func (current *client) ResultAlias() (out client, err error) {
	alias := &out
	out = *current
	err = alias.Close()
	return client{}, err
}
func deferredAlias(value *client) int {
	var peer client
	defer func() { peer.Close() }()
	peer = *value
	return len(peer.base)
}
func pointerAlias(value *client) error {
	var peer client
	alias := &peer
	peer = *value
	return alias.Close()
}
func resultAlias(value *client) (out client, err error) {
	alias := &out
	out = *value
	err = alias.Close()
	return client{}, err
}
func (current *client) SnapLoop(n int) (out client) {
	for i := range n {
		if i > 0 { return }
		out = *current
	}
	return
}
func (current *client) SnapBorrowed() (count int) {
	peer := *current
	count = len(peer.base)
	return
}
func (current *client) SnapIntoParameter(peer client) (err error) {
	peer = *current
	err = peer.send(options{})
	return
}
func copyRead(value *client) error {
	peer := *value
	return peer.send(options{})
}
func copyClose(value *client) error {
	peer := *value
	return peer.Close()
}
func configure(value *client) options { return options{timeout: &value.timeout} }

type transaction struct{ inner **sql.Tx }

func keep(value *sqlx.Tx) transaction { return transaction{inner: &value.Tx} }

func inspect(value *client) {
	value.Options()
	value.Send()
	value.Inner()
	value.Owner()
	value.Request()
	value.CloseCopy()
	value.EscapeCopy()
	value.Indexed(nil)
	value.State()
	value.Reader()
	value.Limits()
	value.Raw()
	value.Wrapped()
	value.Address()
	value.CopyAndClose()
	value.CopyAndRebind(nil)
	value.CopyTwice()
	value.Embedded()
	value.CopyDeclared()
	value.CopyAssigned()
	value.CopyPaired()
	value.CopyDeclaredClose()
	value.CopyPairedClose()
	value.Adopt(nil)
	value.MaybeCloseCopy(false)
	value.StoreCopy(nil)
	value.StoreDirect(nil)
	value.CaptureCopy()
	value.Save()
	value.SnapNaked()
	value.SnapExplicit()
	value.SnapSometimes(false)
	value.SnapReplaced()
	value.SnapEarly(false)
	value.SnapLoop(2)
	value.DeferredAlias()
	value.PointerAlias()
	value.ResultAlias()
	deferredAlias(value)
	pointerAlias(value)
	resultAlias(value)
	value.SnapBorrowed()
	value.SnapIntoParameter(client{})
	copyRead(value)
	copyClose(value)
	configure(value)
	keep(nil)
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
	metadata := controlFlowMetadata("field-address-effects")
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
				if method, ok := call.Fun.(*ast.SelectorExpr); ok {
					summaries[method.Sel.Name] = ctx.ReceiverEffect(call)
					continue
				}
				summaries[call.Fun.(*ast.Ident).Name] = ctx.ParameterEffect(call, 0)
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
	for _, name := range
		[]string{
			"Options",
			"Send",
			"Request",
			"configure",
			"Limits",
			"CopyDeclared",
			"CopyAssigned",
			"CopyPaired",
			"copyRead",
			"SnapReplaced",
			"SnapEarly",
			"SnapBorrowed",
			"SnapIntoParameter",
		} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range
		[]string{
			"Inner",
			"Owner",
			"CloseCopy",
			"EscapeCopy",
			"Indexed",
			"keep",
			"State",
			"Reader",
			"Raw",
			"Wrapped",
			"Address",
			"CopyAndClose",
			"CopyAndRebind",
			"CopyTwice",
			"Embedded",
			"CopyDeclaredClose",
			"CopyPairedClose",
			"MaybeCloseCopy",
			"StoreCopy",
			"StoreDirect",
			"CaptureCopy",
			"Save",
			"SnapNaked",
			"SnapExplicit",
			"SnapSometimes",
			"DeferredAlias",
			"PointerAlias",
			"ResultAlias",
			"deferredAlias",
			"pointerAlias",
			"resultAlias",
			"copyClose",
		} {
		summary := summaries[name]
		if !summary.GuaranteesAny(rules.ParameterEffectTransfer) ||
			summary.Kinds != rules.ParameterEffectTransfer {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
	// SnapLoop copies only when its loop runs, so it may hand the value
	// off without guaranteeing it.
	if summary := summaries["SnapLoop"];
		!summary.Known ||
			summary.Kinds != rules.ParameterEffectTransfer ||
			summary.GuaranteesAny(rules.ParameterEffectTransfer) {
		t.Errorf("SnapLoop summary = %#v, want a possible hand-off", summary)
	}
	for _, name := range []string{"Adopt", "CopyAndRebind"} {
		if summary := summaries[name]; summary.GuaranteesAny(rules.ParameterEffectClose) {
			t.Errorf("%s summary = %#v, want no guaranteed close", name, summary)
		}
	}
}
