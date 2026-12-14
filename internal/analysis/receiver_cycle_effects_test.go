package analysis_test

import (
	"context"
	"fmt"
	"go/ast"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rules"
)

// receiverEffects returns the receiver summary of each method that the
// fixture's inspect function calls.
func receiverEffects(t *testing.T, source string) map[string]rules.ParameterEffectSummary {
	t.Helper()
	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n",
	)
	writeTypesFixture(t, filepath.Join(root, "project.go"), source)
	return loadedReceiverEffects(t, root)
}

// loadedReceiverEffects returns the receiver summary of each method that
// the fixture's inspect function calls.
func loadedReceiverEffects(t *testing.T, root string) map[string]rules.ParameterEffectSummary {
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
	metadata := controlFlowMetadata("receiver-effects")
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
				summaries[call.Fun.(*ast.SelectorExpr).Sel.Name] = ctx.ReceiverEffect(
					call,
				)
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

// TestReceiverSummariesLeaveCyclesUnknown covers methods that reach each
// other through calls, method values or parameters, or call themselves.
// Every member of such a cycle is unknown, whichever method is declared,
// and so summarized, first.
func TestReceiverSummariesLeaveCyclesUnknown(t *testing.T) {
	t.Parallel()

	header := "package project\n\nimport \"time\"\n\ntype conn struct{ count int }\n\n" +
		"func (*conn) Close() error { return nil }\nvar _ = time.Second\n"
	ring := make([]string, 8)
	for index := range ring {
		ring[index] = fmt.Sprintf(
			"func (c *conn) d%d() { c.d%d() }\n",
			index,
			(index + 1) % len(ring),
		)
	}
	for _, cycle := range
		[]struct {
			methods []string
			declarations []string
		}{
			{
				[]string{"skip"},
				[]string{
					"func (c *conn) skip() {\n\tif c.count > 0 { c.skip() }\n}\n",
				},
			},
			{
				[]string{"ping", "pong"},
				[]string{
					"func (c *conn) ping() {\n\tif c.count > 0 { c.pong() }\n}\n",
					"func (c *conn) pong() { c.ping() }\n",
				},
			},
			{
				[]string{"reconnect"},
				[]string{
					"func (c *conn) reconnect() { retry(c) }\n",
					"func retry(c *conn) {\n\tif c.count < 3 { c.reconnect() }\n}\n",
				},
			},
			{
				[]string{"reconnect", "schedule"},
				[]string{
					"func (c *conn) reconnect() {\n\tc.count++\n\tc.schedule()\n}\n",
					"func (c *conn) schedule() { time.AfterFunc(time.Second, c.reconnect) }\n",
				},
			},
			{[]string{"d0", "d3", "d7"}, ring},
			{
				[]string{"a", "b"},
				[]string{
					"func (c *conn) a() { time.AfterFunc(time.Second, c.b) }\n",
					"func (c *conn) b() { helper(c) }\n",
					"func helper(c *conn) { c.a() }\n",
				},
			},
		} {
		inspect := "func inspect(c *conn) {\n"
		for _, name := range cycle.methods {
			inspect += "\tc." + name + "()\n"
		}
		inspect += "}\n"
		reversed := slices.Clone(cycle.declarations)
		slices.Reverse(reversed)
		for _, declarations := range [][]string{cycle.declarations, reversed} {
			source := header + strings.Join(declarations, "") + inspect
			summaries := receiverEffects(t, source)
			for _, name := range cycle.methods {
				if summary := summaries[name]; summary.Known {
					t.Errorf(
						"%s summary = %#v, want unknown in\n%s",
						name,
						summary,
						source,
					)
				}
			}
		}
	}
}

// TestReceiverSummariesFollowLengthIndexReceiveAndSelfAppend covers uses
// that read a receiver or rewrite it from itself, which only borrow it. An
// element that may be a resource, a receiver replaced by another value or
// one copied elsewhere still hands the receiver off.
func TestReceiverSummariesFollowLengthIndexReceiveAndSelfAppend(t *testing.T) {
	t.Parallel()

	summaries := receiverEffects(
		t,
		`package project

import "os"

type pool []*os.File

func (p pool) Close() error { return nil }
func (p pool) Len() int { return len(p) }
func (p pool) Cap() int { return cap(p) }
func (p pool) First() *os.File { return p[0] }
func (p pool) Drop() { delete(map[*os.File]bool{}, p[0]) }

type bytes []byte

func (b bytes) Close() error { return nil }
func (b bytes) At(index int) byte { return b[index] }

type stream chan int

func (s stream) Close() error { return nil }
func (s stream) Next() int { return <-s }

type buffer []byte

func (*buffer) Close() error { return nil }
func (b *buffer) Write(data []byte) (int, error) {
	*b = append(*b, data...)
	return len(data), nil
}
func (b *buffer) Reset() { *b = buffer{} }
func (b *buffer) Size() int { return len(*b) }
func (b *buffer) Byte(index int) byte { return (*b)[index] }
func (s *stream) Receive() int { return <-*s }
type walker []byte

func (walker) Close() error { return nil }
func (w walker) step() {
	if len(w) > 0 { w.step() }
}
func (w *walker) CopyStep() {
	copied := *w
	copied.step()
}
func defaultBuffer() buffer { return nil }
func (b *buffer) Restore() { *b = defaultBuffer() }
func (b *buffer) Replace(other buffer) { *b = other }
func (b *buffer) Swap(other *buffer) { *b, *other = *other, *b }

func inspect(p pool, s stream, b *buffer, raw bytes, w *walker) {
	w.CopyStep()
	raw.At(0)
	p.Len()
	p.Cap()
	p.First()
	p.Drop()
	s.Next()
	b.Write(nil)
	b.Reset()
	b.Restore()
	b.Size()
	b.Byte(0)
	(&s).Receive()
	b.Replace(nil)
	b.Swap(nil)
}
`,
	)
	for _, name := range
		[]string{"Len", "Cap", "At", "Next", "Write", "Reset", "Size", "Byte", "Receive"} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range []string{"First", "Drop", "Replace", "Swap", "Restore", "CopyStep"} {
		if summary := summaries[name];
			!summary.GuaranteesAny(rules.ParameterEffectTransfer) {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
}

// TestReceiverSummariesKeepPooledReleaseMethodValuesPartial covers a method
// value of a pooled connection's Release on a type that also has Close: as
// with a direct Release call, it does not end the value, so the receiver
// is not handed off.
func TestReceiverSummariesKeepPooledReleaseMethodValuesPartial(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeTypesFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/project\n\ngo 1.26.0\n\nrequire github.com/jackc/pgx/v5 v5.0.0\n\n" +
			"replace github.com/jackc/pgx/v5 => ./pgx\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "pgx", "go.mod"),
		"module github.com/jackc/pgx/v5\n\ngo 1.26.0\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "pgx", "pgxpool", "pgxpool.go"),
		"package pgxpool\n\ntype Conn struct{}\n\nfunc (*Conn) Release() {}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"
)

type pooled struct{ *pgxpool.Conn }

func (*pooled) Close() error { return nil }
func (value *pooled) ReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }
func (value *pooled) Done() { value.Release() }
func (value *pooled) DoneLater(ctx context.Context) { context.AfterFunc(ctx, value.Done) }

type bare struct{ *pgxpool.Conn }

func (value *bare) BareReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }
func (value *bare) Done() { value.Release() }
func (value *bare) BareDoneLater(ctx context.Context) { context.AfterFunc(ctx, value.Done) }

func inspect(value *pooled, other *bare) {
	value.ReleaseLater(nil)
	value.DoneLater(nil)
	other.BareReleaseLater(nil)
	other.BareDoneLater(nil)
}
`,
	)
	summaries := loadedReceiverEffects(t, root)
	for _, name := range []string{"ReleaseLater", "DoneLater"} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range []string{"BareReleaseLater", "BareDoneLater"} {
		if summary := summaries[name];
			!summary.GuaranteesAny(rules.ParameterEffectTransfer) {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
}

// TestReceiverSummariesSolveDenseCyclesOnce covers twelve methods that all
// dispatch to each other: each summary is computed once, so the component
// is solved quickly, and every member is unknown.
func TestReceiverSummariesSolveDenseCyclesOnce(t *testing.T) {
	t.Parallel()

	var source strings.Builder
	source.WriteString(
		"package project\n\ntype conn struct{}\n\nfunc (*conn) Close() error { return nil }\n",
	)
	for method := range 12 {
		fmt.Fprintf(&source, "func (c *conn) m%d(n int) {\n\tswitch n {\n", method)
		for target := range 12 {
			fmt.Fprintf(&source, "\tcase %d:\n\t\tc.m%d(n - 1)\n", target, target)
		}
		source.WriteString("\t}\n}\n")
	}
	source.WriteString("func inspect(c *conn) {\n\tc.m0(1)\n\tc.m11(1)\n}\n")
	started := time.Now()
	summaries := receiverEffects(t, source.String())
	if elapsed := time.Since(started); elapsed > 30 * time.Second {
		t.Errorf("dense cycle took %s", elapsed)
	}
	for _, name := range []string{"m0", "m11"} {
		if summary := summaries[name]; summary.Known {
			t.Errorf("%s summary = %#v, want unknown", name, summary)
		}
	}
}
