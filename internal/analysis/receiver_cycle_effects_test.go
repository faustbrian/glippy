package analysis_test

import (
	"context"
	"go/ast"
	"go/types"
	"path/filepath"
	"strings"
	"testing"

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
	summaries := loadedReceiverEffects(t, root)
	plain := make(map[string]rules.ParameterEffectSummary, len(summaries))
	for name, summary := range summaries {
		plain[name[strings.Index(name, ".") + 1:]] = summary
	}
	return plain
}

// loadedReceiverEffects returns the receiver summary of each method that
// the fixture's inspect function calls, keyed by receiver type and name.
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
				selector := call.Fun.(*ast.SelectorExpr)
				receiver := types.TypeString(
					ctx.Info().TypeOf(selector.X),
					func(*types.Package) string {
						return ""
					},
				)
				summaries[strings.TrimPrefix(receiver, "*") +
					"." +
					selector.Sel.Name] = ctx.ReceiverEffect(call)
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

// TestReceiverSummariesIgnoreDeclarationOrderInCycles covers methods that
// reach each other through a method value, a parameter or direct calls,
// or call themselves. Each summary is solved over the whole cycle, so it
// is the same whichever method is declared, and so summarized, first, and
// a cycle that proves nothing stays unknown.
func TestReceiverSummariesIgnoreDeclarationOrderInCycles(t *testing.T) {
	t.Parallel()

	header := "package project\n\nimport \"time\"\n\ntype conn struct{ count int }\n\n" +
		"func (*conn) Close() error { return nil }\nvar _ = time.Second\n"
	handOff := rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectTransfer,
		GuaranteedKinds: rules.ParameterEffectTransfer,
	}
	for _, cycle := range
		[]struct {
			first, second string
			want map[string]rules.ParameterEffectSummary
		}{
			{
				"func (c *conn) reconnect() {\n\tc.count++\n\tc.schedule()\n}\n",
				"func (c *conn) schedule() { time.AfterFunc(time.Second, c.reconnect) }\n",
				map[string]rules.ParameterEffectSummary{
					"reconnect": handOff,
					"schedule": handOff,
				},
			},
			{
				"func (c *conn) reconnect() { retry(c) }\n",
				"func retry(c *conn) {\n\tif c.count < 3 { c.reconnect() }\n}\n",
				map[string]rules.ParameterEffectSummary{"reconnect": {Known: true}},
			},
			{
				"func (c *conn) a() { time.AfterFunc(time.Second, c.b) }\n",
				"func (c *conn) b() { helper(c) }\nfunc helper(c *conn) { c.a() }\n",
				map[string]rules.ParameterEffectSummary{"a": handOff, "b": handOff},
			},
			{
				"func (c *conn) skip(n int) {\n\tif n > 0 { c.skip(n - 1) }\n}\n",
				"",
				map[string]rules.ParameterEffectSummary{"skip": {}},
			},
			{
				"func (c *conn) ping(n int) {\n\tif n > 0 { c.pong(n - 1) }\n}\n",
				"func (c *conn) pong(n int) { c.ping(n) }\n",
				map[string]rules.ParameterEffectSummary{"ping": {}, "pong": {}},
			},
		} {
		inspect := "func inspect(c *conn) {\n"
		for name := range cycle.want {
			inspect += "\tc." +
				name +
				"(" +
				map[bool]string{
					true: "0",
				}[strings.HasPrefix(name, "p") || name == "skip"] +
				")\n"
		}
		inspect += "}\n"
		for _, source := range
			[]string{
				header + cycle.first + cycle.second + inspect,
				header + cycle.second + cycle.first + inspect,
			} {
			summaries := receiverEffects(t, source)
			for name, want := range cycle.want {
				if summaries[name] != want {
					t.Errorf(
						"%s summary = %#v, want %#v in\n%s",
						name,
						summaries[name],
						want,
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
func defaultBuffer() buffer { return nil }
func (b *buffer) Restore() { *b = defaultBuffer() }
func (b *buffer) Replace(other buffer) { *b = other }
func (b *buffer) Swap(other *buffer) { *b, *other = *other, *b }

func inspect(p pool, s stream, b *buffer, raw bytes) {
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
	for _, name := range []string{"First", "Drop", "Replace", "Swap", "Restore"} {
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

func (value *bare) ReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }
func (value *bare) Done() { value.Release() }
func (value *bare) DoneLater(ctx context.Context) { context.AfterFunc(ctx, value.Done) }

func inspect(value *pooled, other *bare) {
	value.ReleaseLater(nil)
	value.DoneLater(nil)
	other.ReleaseLater(nil)
	other.DoneLater(nil)
}
`,
	)
	summaries := loadedReceiverEffects(t, root)
	for _, name := range []string{"pooled.ReleaseLater", "pooled.DoneLater"} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range []string{"bare.ReleaseLater", "bare.DoneLater"} {
		if summary := summaries[name];
			!summary.GuaranteesAny(rules.ParameterEffectTransfer) {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
}
