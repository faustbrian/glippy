package rulecatalog_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const typestateOrders = `package orders

import (
	"context"
	"errors"
)

var _ = context.Background

type Pending struct{}
type Paid struct{}
type Shipped struct{}

type Order[S any] struct{ id string }

func New(id string) Order[Pending] { return Order[Pending]{id: id} }

func Pay(o Order[Pending], amount int) (Order[Paid], error) {
	if amount <= 0 {
		return Order[Paid]{}, errors.New("no payment")
	}
	return Order[Paid]{id: o.id}, nil
}

func Ship(o Order[Paid]) Order[Shipped] { return Order[Shipped]{id: o.id} }

func (o Order[S]) ID() string { return o.id }

func (o Order[S]) Cancel() Order[Shipped] { return Order[Shipped]{id: o.id} }

func (o *Order[S]) Rename(id string) { o.id = id }

// Box holds a value; its parameter is not a phantom state.
type Box[T any] struct{ value T }

func Map[A, B any](box Box[A], convert func(A) B) Box[B] { return Box[B]{value: convert(box.value)} }

type Draft struct{ text string }
type Published struct{ text string }

// Publish moves a draft to its published state.
//
//glippy:transition
func Publish(d Draft) Published { return Published{text: d.text} }
`

func TestTypestateReportsReuseAndDiscardedResults(t *testing.T) {
	t.Parallel()

	input := typestateOrders +
		`
func reuse() (string, error) {
	order := New("a")
	paid, err := Pay(order, 1)
	if err != nil { return "", err }
	return order.ID() + paid.ID(), nil
}

func twice(order Order[Pending]) {
	_, _ = Pay(order, 1)
	_, _ = Pay(order, 2)
}

func discarded(paid Order[Paid]) {
	Ship(paid)
}

func methodReuse(order Order[Paid]) string {
	_ = order.Cancel()
	return order.ID()
}

func stray() Order[Shipped] {
	var log []string
	_ = log
	return Order[Shipped]{}
}

type holder struct{ order *Order[Paid] }

func pointers(order Order[Paid], into *holder, shared *Order[Pending]) {
	into.order = &order
	_ = holder{order: new(Order[Paid])}
	var other *Order[Paid]
	_ = other
	_ = shared
}

func perState(draft Draft) Published {
	published := Publish(draft)
	_ = draft.text
	return published
}

func NewDraft() Draft { return Draft{} }

func strayPublished() Published { return Published{text: "x"} }

func deferredAndAsync(first, second Order[Paid]) {
	defer Ship(first)
	go Ship(second)
}

type Review struct{ note string }
type Approved struct{ note string }

// Approve finishes a review.
//
//glippy:transition
func (r *Review) Approve() Approved { return Approved{note: r.note} }

func approve(review Review) Approved {
	approved := review.Approve()
	_ = review.note
	return approved
}

type Workflow struct{}
type Request struct{ id string }
type Granted struct{ id string }

//glippy:transition
func (*Workflow) Grant(ctx context.Context, request Request) Granted { return Granted{id: request.id} }

func grant(flow *Workflow, request Request) Granted {
	granted := flow.Grant(context.Background(), request)
	_ = request.id
	return granted
}

func nonDominating(order Order[Pending], retry bool) error {
	paid, err := Pay(order, 1)
	if retry {
		err = errors.New("retry")
	}
	if err != nil {
		return errors.New(order.ID() + paid.ID())
	}
	return nil
}

func reusedError(order Order[Pending]) error {
	paid, err := Pay(order, 1)
	if err != nil {
		return err
	}
	_, err = Pay(New("b"), 1)
	if err != nil {
		return errors.New(order.ID() + paid.ID())
	}
	return nil
}
`
	result := runTypestate(t, input)
	want := []string{
		`"order" is used after a transition consumed it @ order`,
		"the new state this transition returns is discarded @ Pay(order, 1)",
		"the new state this transition returns is discarded @ Pay(order, 2)",
		`"order" is used after a transition consumed it @ order`,
		"the new state this transition returns is discarded @ Ship(paid)",
		"the new state this transition returns is discarded @ order.Cancel()",
		`"order" is used after a transition consumed it @ order`,
		"a typestate value is built without its transition @ Order[Shipped]{}",
		"a typestate value is passed by pointer @ *Order[Pending]",
		"a pointer to a typestate value is stored @ into.order",
		"a typestate value is taken by pointer @ &order",
		"a pointer to a typestate value is stored @ new(Order[Paid])",
		"a typestate value is taken by pointer @ new(Order[Paid])",
		"a typestate value is held by pointer @ *Order[Paid]",
		`"draft" is used after a transition consumed it @ draft`,
		`a typestate value is built without its transition @ Published{text: "x"}`,
		"the new state this transition returns is discarded @ Ship(first)",
		"the new state this transition returns is discarded @ Ship(second)",
		`"review" is used after a transition consumed it @ review`,
		`"request" is used after a transition consumed it @ request`,
		`"order" is used after a transition consumed it @ order`,
		`the new state this transition returns is discarded @ Pay(New("b"), 1)`,
		`"order" is used after a transition consumed it @ order`,
	}
	got := make([]string, 0, len(want))
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.RuleID != "typestate" {
			t.Fatalf("diagnostic = %#v", diagnostic)
		}
		got = append(
			got,
			diagnostic.Message +
				" @ " +
				input[diagnostic.Range.Start:diagnostic.Range.End],
		)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf(
			"typestate diagnostics =\n%s\nwant:\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
	related := result.Files[0].Diagnostics[0].Related
	if len(related) != 1 || related[0].Message != "transition here" {
		t.Fatalf("typestate related = %#v", related)
	}
}

func TestTypestateAcceptsCorrectUses(t *testing.T) {
	t.Parallel()

	input := typestateOrders +
		`
func straight(id string) (Order[Shipped], error) {
	order := New(id)
	paid, err := Pay(order, 1)
	if err != nil { return Order[Shipped]{}, err }
	return Ship(paid), nil
}

func keepOnError(order Order[Pending]) (Order[Pending], error) {
	paid, err := Pay(order, 1)
	if err != nil {
		return order, err
	}
	shipped := Ship(paid)
	return Order[Pending]{}, errors.New(shipped.ID())
}

func keepUnlessPaid(order Order[Pending]) (Order[Pending], bool) {
	if paid, err := Pay(order, 1); err == nil {
		return Order[Pending]{}, paid.ID() != ""
	}
	return order, false
}

func branches(order Order[Pending], pay bool) string {
	if pay {
		paid, _ := Pay(order, 1)
		return paid.ID()
	}
	return order.ID()
}

func notState(box Box[int]) Box[string] {
	converted := Map(box, func(int) string { return "" })
	_ = box.value
	_ = &box
	return converted
}

func renamed(order Order[Paid]) Order[Paid] {
	order.Rename("b")
	return order
}

func declaredError(order Order[Pending]) (Order[Pending], error) {
	var paid, err = Pay(order, 1)
	if err != nil {
		return order, err
	}
	shipped := Ship(paid)
	return Order[Pending]{}, errors.New(shipped.ID())
}

type Cache[T any] struct{ source interface{ Load() (T, error) } }

func Convert[A, B any](cache Cache[A]) Cache[B] { return Cache[B]{} }

func convertCache(cache Cache[int]) Cache[string] {
	converted := Convert[int, string](cache)
	_ = cache.source
	return converted
}

func NewMany(ids []string) []Order[Pending] {
	result := make([]Order[Pending], 0, len(ids))
	build := func(id string) Order[Pending] { return Order[Pending]{id: id} }
	for _, id := range ids {
		result = append(result, build(id))
	}
	return result
}

type Lot[S, T any] struct{ item T }

func Sell[T any](lot Lot[Pending, T]) Lot[Paid, T] { return Lot[Paid, T]{item: lot.item} }

func NewLot[T any](item T) Lot[Pending, T] { return Lot[Pending, T]{item: item} }

type Note[T any] struct{ text T }
type Sent[T any] struct{ text T }

//glippy:transition
func Send(note Note[string]) Sent[string] { return Sent[string]{text: note.text} }

func NewNote() Note[string] { return Note[string]{} }
`
	result := runTypestate(t, input)
	for _, diagnostic := range result.Files[0].Diagnostics {
		t.Errorf(
			"unexpected %s @ %s",
			diagnostic.Message,
			input[diagnostic.Range.Start:diagnostic.Range.End],
		)
	}
}

func TestTypestateMetadata(t *testing.T) {
	t.Parallel()

	rule := rules.NewTypestateRule()
	metadata := rule.Metadata()
	if metadata.ID != "typestate" ||
		len(metadata.Presets) != 1 ||
		metadata.Presets[0] != rules.PresetRestriction ||
		metadata.Requirement != rules.RequireControlFlow ||
		!strings.Contains(metadata.Documentation, "//glippy:transition") {
		t.Fatalf("typestate metadata = %#v", metadata)
	}
	runner, _ := rule.(interface {
		RunControlFlow(*rules.ControlFlowContext) ([]rules.Finding, error)
	})
	if _, err := runner.RunControlFlow(nil); err == nil {
		t.Fatal("RunControlFlow(nil) succeeded")
	}
}

func TestTypestateInfersTransitionsAcrossPackages(t *testing.T) {
	t.Parallel()

	client := `package client

import "example.com/orders"

func checkout(order orders.Order[orders.Pending]) orders.Order[orders.Shipped] {
	paid, err := orders.Pay(order, 1)
	if err != nil {
		return orders.Order[orders.Shipped]{}
	}
	_ = order.ID()
	_ = orders.Order[orders.Paid]{}
	return orders.Ship(paid)
}
`
	result := runTypestateFiles(
		t,
		map[string]string{"orders.go": typestateOrders, "client/client.go": client},
	)
	got := make([]string, 0)
	for _, file := range result.Files {
		if filepath.Base(file.Path) != "client.go" {
			continue
		}
		for _, diagnostic := range file.Diagnostics {
			got = append(
				got,
				diagnostic.Message +
					" @ " +
					client[diagnostic.Range.Start:diagnostic.Range.End],
			)
		}
	}
	want := []string{
		"a typestate value is built without its transition @ orders.Order[orders.Shipped]{}",
		`"order" is used after a transition consumed it @ order`,
		"a typestate value is built without its transition @ orders.Order[orders.Paid]{}",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf(
			"typestate diagnostics =\n%s\nwant:\n%s",
			strings.Join(got, "\n"),
			strings.Join(want, "\n"),
		)
	}
}

// TestTypestateTreatsReplacingLiteralsAsReplacement covers the shared
// consumed-use walk: an immediately invoked literal that assigns the
// consumed value before reading it reads only the new state, while one
// that reads it first is still a use.
func TestTypestateTreatsReplacingLiteralsAsReplacement(t *testing.T) {
	t.Parallel()

	input := typestateOrders +
		`
func replacedByLiteral(order Order[Pending]) string {
	paid, _ := Pay(order, 1)
	return func() Order[Pending] { order = New("b"); return order }().ID() + paid.ID()
}

func readByLiteral(order Order[Pending]) string {
	paid, _ := Pay(order, 1)
	return func() string { id := order.ID(); order = New("b"); return id }() + paid.ID()
}
`
	result := runTypestate(t, input)
	diagnostics := result.Files[0].Diagnostics
	want := strings.Index(input, "order.ID(); order")
	if len(diagnostics) != 1 ||
		diagnostics[0].Message != `"order" is used after a transition consumed it` ||
		diagnostics[0].Range.Start != want {
		t.Fatalf("typestate diagnostics = %#v, want one at %d", diagnostics, want)
	}
}

func runTypestate(t testing.TB, input string) analysis.PackageResult {
	t.Helper()
	result := runTypestateFiles(t, map[string]string{"orders.go": input})
	if len(result.Files) != 1 {
		t.Fatalf("typestate result = %#v", result)
	}
	return result
}

func runTypestateFiles(t testing.TB, files map[string]string) analysis.PackageResult {
	t.Helper()
	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/orders\n\ngo 1.25.0\n")
	for name, content := range files {
		writeFixture(t, filepath.Join(root, name), content)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"typestate": rules.SeverityWarn},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
