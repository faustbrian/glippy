package analysis_test

import (
	"context"
	"go/ast"
	"path/filepath"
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

type registry map[string]*os.File

func (r registry) Close() error { return nil }
func (r registry) Drop(key string) { delete(r, key) }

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

func inspect(p pool, r registry, s stream, b *buffer, raw bytes) {
	raw.At(0)
	p.Len()
	p.Cap()
	p.First()
	r.Drop("")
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
	// delete may drop the last reference to a resource the map holds.
	expectSummaries(
		t,
		summaries,
		map[string]rules.ParameterEffectSummary{"Drop": handOffSummary},
	)
}

// TestPooledReleaseMethodValuesDoNotEndTheReceiver covers a method value
// of a pooled connection's Release or Hijack on a type that also has a
// Close callable without arguments: as with a direct call, it does not end
// the value, so the receiver is not handed off, also from a copy, even
// though pgxpool's Release here hands its receiver on, as an unknown
// summary would without pgxpool's source. An interface Release with an
// unknown summary still hands the receiver off, and a Close that needs an
// argument does not keep Release from ending the value. A Release without
// the pgxpool shape is judged by its summary alone.
func TestPooledReleaseMethodValuesDoNotEndTheReceiver(t *testing.T) {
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
		filepath.Join(root, "pgx", "pgx.go"),
		"package pgx\n\ntype Conn struct{}\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "pgx", "pgxpool", "pgxpool.go"),
		"package pgxpool\n\nimport \"github.com/jackc/pgx/v5\"\n\ntype Conn struct{}\n\n" +
			"var Keep func(*Conn)\n\n" +
			"func (conn *Conn) Release() { Keep(conn) }\n" +
			"func (conn *Conn) Hijack() *pgx.Conn { Keep(conn); return nil }\n",
	)
	writeTypesFixture(
		t,
		filepath.Join(root, "project.go"),
		`package project

import (
	"context"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type pooled struct{ *pgxpool.Conn }

func (*pooled) Close() error { return nil }
func (value *pooled) ReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }
func (value *pooled) Done() { value.Release() }
func (value *pooled) DoneLater(ctx context.Context) { context.AfterFunc(ctx, value.Done) }
func (value *pooled) HijackLater() func() *pgx.Conn { return value.Hijack }

type bare struct{ *pgxpool.Conn }

func (value *bare) BareReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }
func (value *bare) Done() { value.Release() }
func (value *bare) BareDoneLater(ctx context.Context) { context.AfterFunc(ctx, value.Done) }
func (value *bare) BareHijackLater() func() *pgx.Conn { return value.Hijack }

type lease interface {
	Release()
	Close() error
}

type leased struct{ lease }

func (value *leased) LeasedReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }

type valved struct{ *pgxpool.Conn }

func (*valved) Close(int) error { return nil }
func (value *valved) ValvedReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }
func (value *valved) ValvedDone() { value.Release() }

type streamed struct{ *pgxpool.Conn }

func (*streamed) Close(...bool) error { return nil }
func (value *streamed) StreamedReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }
func (value *streamed) StreamedDone() { value.Release() }

type pooledValue struct{ *pgxpool.Conn }

func (pooledValue) Close() error { return nil }
func (value *pooledValue) CopyRelease(ctx context.Context) {
	copy := *value
	context.AfterFunc(ctx, copy.Release)
}

type cycled struct{}

func keep(func() error) {}
func (value *cycled) Close() error { value.CloseLater(); return nil }
func (value *cycled) CloseLater() { keep(value.Close) }

type plain struct{}

func (*plain) Release() {}
func (value *plain) PlainReleaseLater(ctx context.Context) { context.AfterFunc(ctx, value.Release) }

func inspect(
	value *pooled,
	other *bare,
	leased *leased,
	valved *valved,
	streamed *streamed,
	plain *plain,
	copyValue *pooledValue,
	cycled *cycled,
) {
	value.ReleaseLater(nil)
	value.DoneLater(nil)
	other.BareReleaseLater(nil)
	other.BareDoneLater(nil)
	value.HijackLater()
	other.BareHijackLater()
	leased.LeasedReleaseLater(nil)
	valved.ValvedReleaseLater(nil)
	valved.ValvedDone()
	streamed.StreamedReleaseLater(nil)
	streamed.StreamedDone()
	plain.PlainReleaseLater(nil)
	copyValue.CopyRelease(nil)
	cycled.CloseLater()
}
`,
	)
	summaries := loadedReceiverEffects(t, root)
	for _, name := range
		[]string{
			"ReleaseLater",
			"DoneLater",
			"StreamedReleaseLater",
			"PlainReleaseLater",
			"CopyRelease",
		} {
		if summary := summaries[name]; !summary.Known || summary.Kinds != 0 {
			t.Errorf("%s summary = %#v, want a borrow", name, summary)
		}
	}
	for _, name := range
		[]string{
			"BareReleaseLater",
			"BareDoneLater",
			"LeasedReleaseLater",
			"ValvedReleaseLater",
		} {
		if summary := summaries[name];
			!summary.GuaranteesAny(rules.ParameterEffectTransfer) {
			t.Errorf("%s summary = %#v, want a hand-off", name, summary)
		}
	}
	if summary := summaries["ValvedDone"];
		!summary.GuaranteesAny(rules.ParameterEffectRelease) {
		t.Errorf("ValvedDone summary = %#v, want a release", summary)
	}
	if summary := summaries["StreamedDone"];
		summary.GuaranteesAny(rules.ParameterEffectRelease) {
		t.Errorf("StreamedDone summary = %#v, want no guaranteed release", summary)
	}
	expectSummaries(
		t,
		summaries,
		map[string]rules.ParameterEffectSummary{
			"HijackLater": borrowSummary,
			"BareHijackLater": handOffSummary,
			// The Close method value ends the receiver by name, so its
			// summary is never read and the cycle through Close does not
			// leave CloseLater unknown.
			"CloseLater": handOffSummary,
		},
	)
}

var (
	borrowSummary = rules.ParameterEffectSummary{Known: true}
	handOffSummary = rules.ParameterEffectSummary{
		Known: true,
		Always: true,
		Kinds: rules.ParameterEffectTransfer,
		GuaranteedKinds: rules.ParameterEffectTransfer,
	}
)

// expectSummaries checks each named method's exact receiver summary.
func expectSummaries(
	t *testing.T,
	summaries map[string]rules.ParameterEffectSummary,
	want map[string]rules.ParameterEffectSummary,
) {
	t.Helper()
	for name, expected := range want {
		if summary, found := summaries[name]; !found || summary != expected {
			t.Errorf("%s summary = %#v, want %#v", name, summary, expected)
		}
	}
}

// TestReceiverSummariesJudgeElementsAndSelfRewritesExactly pins the
// summary of reads whose element type decides the outcome and of
// assignments through the receiver that are not self-rewrites. A map value
// or element that may hold a resource, and any rewrite not built only from
// the receiver itself, hands the receiver off; ranging out a map's keys is
// not followed, so its summary stays unknown.
func TestReceiverSummariesJudgeElementsAndSelfRewritesExactly(t *testing.T) {
	t.Parallel()

	summaries := receiverEffects(
		t,
		`package project

import "os"

type registry map[string]*os.File

func (r registry) Close() error { return nil }
func (r registry) Get(key string) *os.File { return r[key] }
func (r registry) Keys() []string {
	var keys []string
	for key := range r {
		keys = append(keys, key)
	}
	return keys
}

type counts map[*os.File]int

func (c counts) Close() error { return nil }
func (c counts) Count(file *os.File) int { return c[file] }

type list[T any] []T

func (l list[T]) Close() error { return nil }
func (l list[T]) Element(index int) T { return l[index] }

type values []any

func (v values) Close() error { return nil }
func (v values) Value(index int) any { return v[index] }

type buffer []byte

func (*buffer) Close() error { return nil }
func (b *buffer) Capacity() int { return cap(*b) }
func (b *buffer) AppendOther(other buffer) { *b = append(other, 1) }
func (b *buffer) Truncate() { *b = append((*b)[:0], 1) }
func (b *buffer) Double() { *b = append(*b, *b...) }

func inspect(r registry, c counts, l list[int], v values, b *buffer) {
	r.Get("")
	r.Keys()
	c.Count(nil)
	l.Element(0)
	v.Value(0)
	b.Capacity()
	b.AppendOther(nil)
	b.Truncate()
	b.Double()
}
`,
	)
	expectSummaries(
		t,
		summaries,
		map[string]rules.ParameterEffectSummary{
			"Get": handOffSummary,
			"Keys": {},
			"Count": borrowSummary,
			"Element": handOffSummary,
			"Value": handOffSummary,
			"Capacity": borrowSummary,
			"AppendOther": handOffSummary,
			"Truncate": handOffSummary,
			"Double": handOffSummary,
		},
	)
}
