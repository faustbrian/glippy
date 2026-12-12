package rulecatalog_test

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestPooledValueEscapeReportsAliasesOfPooledValues(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"sync"
)

var bufferPool = sync.Pool{New: func() any { return new(bytes.Buffer) }}

var slicePool sync.Pool

func stack() []byte {
	buf := bufferPool.Get().(*bytes.Buffer)
	defer bufferPool.Put(buf)
	buf.Reset()
	buf.WriteString("trace")
	return buf.Bytes()
}

func prefix(n int) ([]byte, error) {
	buf := bufferPool.Get().(*bytes.Buffer)
	defer func() {
		bufferPool.Put(buf)
	}()
	if n > 0 {
		return (buf.Bytes()[:n]), nil
	}
	return buf.AvailableBuffer(), nil
}

func pointer() *bytes.Buffer {
	buf := bufferPool.Get().(*bytes.Buffer)
	defer bufferPool.Put(buf)
	return buf
}

func viaSlicePointer(n int) []byte {
	bufp := slicePool.Get().(*[]byte)
	defer slicePool.Put(bufp)
	data := *bufp
	return data[:n]
}

func viaAlias() []byte {
	buf := bufferPool.Get().(*bytes.Buffer)
	defer bufferPool.Put(buf)
	view := buf.Bytes()
	return view
}

func afterPut() int {
	buf := bufferPool.Get().(*bytes.Buffer)
	buf.WriteString("x")
	bufferPool.Put(buf)
	return buf.Len()
}

func aliasAfterPut() byte {
	bufp := slicePool.Get().(*[]byte)
	data := *bufp
	slicePool.Put(bufp)
	if len(data) > 0 {
		return data[0]
	}
	return 0
}

func aliasOfAlias(n int) ([]byte, []byte) {
	buf := bufferPool.Get().(*bytes.Buffer)
	defer bufferPool.Put(buf)
	view := buf.Bytes()
	out := view[:n]
	if n > 1 {
		return out, nil
	}
	again := buf
	trimmed := again.Bytes()
	trimmed = trimmed[:n]
	if n > 2 {
		return again.AvailableBuffer(), nil
	}
	return nil, trimmed
}

func clauses(done chan struct{}, mode int) []byte {
	buf := bufferPool.Get().(*bytes.Buffer)
	select {
	case <-done:
		defer bufferPool.Put(buf)
		return buf.Bytes()
	default:
	}
	switch mode {
	default:
		defer bufferPool.Put(buf)
		return buf.AvailableBuffer()
	}
}

func declared() []byte {
	buf := bufferPool.Get().(*bytes.Buffer)
	defer func() {
		buf.Reset()
		bufferPool.Put(buf)
	}()
	var held = buf.Bytes()
	return held
}
`
	result := runOnePedanticRule(t, "pooled-value-escape", input)
	want := [][2]string{
		{"return buf.Bytes()", "buf.Bytes()"},
		{"return (buf.Bytes()[:n])", "(buf.Bytes()[:n])"},
		{"return buf.AvailableBuffer()", "buf.AvailableBuffer()"},
		{"return buf\n", "buf"},
		{"return data[:n]", "data[:n]"},
		{"return view", "view"},
		{"return buf.Len()", "buf"},
		{"return data[0]", "data"},
		{"return out", "out"},
		{"return again.AvailableBuffer()", "again.AvailableBuffer()"},
		{"return nil, trimmed", "trimmed"},
		{"\n\t\treturn buf.Bytes()\n", "buf.Bytes()"},
		{"\n\t\treturn buf.AvailableBuffer()\n", "buf.AvailableBuffer()"},
		{"return held", "held"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("pooled-value-escape result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		context := strings.Index(input, want[index][0])
		if context < 0 {
			t.Fatalf("missing diagnostic context %q", want[index][0])
		}
		start := context + strings.Index(want[index][0], want[index][1])
		if diagnostic.RuleID != "pooled-value-escape" ||
			diagnostic.MessageKey != "pooled-value-escape" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index][1]) {
			t.Fatalf("pooled-value-escape diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestPooledValueEscapeReportsMessagesAndRelatedPut(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"sync"
)

var pool sync.Pool

func deferred() []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return buf.Bytes()
}

func immediate() int {
	buf := pool.Get().(*bytes.Buffer)
	pool.Put(buf)
	return buf.Len()
}
`
	result := runOnePedanticRule(t, "pooled-value-escape", input)
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != 2 {
		t.Fatalf("pooled-value-escape result = %#v", result)
	}
	deferPut := strings.Index(input, "defer pool.Put(buf)")
	immediatePut := strings.Index(input, "pool.Put(buf)\n\treturn buf.Len()")
	want := []struct {
		message string
		help string
		relatedStart int
		relatedEnd int
	}{
		{
			message: "returned value aliases buf, which a deferred sync.Pool.Put gives back to the pool before the caller can use it",
			help: "copy the data before returning, for example with bytes.Clone or String, or keep the value out of the pool",
			relatedStart: deferPut + len("defer "),
			relatedEnd: deferPut + len("defer pool.Put(buf)"),
		},
		{
			message: "buf is used after it was put back into a sync.Pool",
			help: "move the Put after the last use of the value",
			relatedStart: immediatePut,
			relatedEnd: immediatePut + len("pool.Put(buf)"),
		},
	}
	for index, diagnostic := range diagnostics {
		if diagnostic.Message != want[index].message ||
			diagnostic.Help != want[index].help ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Message != "value returned to the pool here" ||
			diagnostic.Related[0].Label != "returned to the pool here" ||
			diagnostic.Label != "used after it went back to the pool" ||
			diagnostic.Related[0].Range.Start != want[index].relatedStart ||
			diagnostic.Related[0].Range.End != want[index].relatedEnd ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("pooled-value-escape diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestPooledValueEscapeIgnoresCopiesAndSafeShapes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"sync"
)

var pool sync.Pool

var global *bytes.Buffer

type holder struct{ buf *bytes.Buffer }

type fakePool struct{}

func (fakePool) Put(any) {}

func copied() []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return bytes.Clone(buf.Bytes())
}

func text() (string, int) {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return buf.String(), buf.Len()
}

func converted() string {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return string(buf.Bytes())
}

func replaced() *bytes.Buffer {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	buf = new(bytes.Buffer)
	return buf
}

func conditional(keep bool) *bytes.Buffer {
	buf := pool.Get().(*bytes.Buffer)
	defer func() {
		if !keep {
			pool.Put(buf)
		}
	}()
	return buf
}

func otherBranch(early bool) *bytes.Buffer {
	buf := pool.Get().(*bytes.Buffer)
	if early {
		defer pool.Put(buf)
		return nil
	}
	return buf
}

func beforeDefer() *bytes.Buffer {
	buf := pool.Get().(*bytes.Buffer)
	if buf.Len() > 0 {
		return buf
	}
	defer pool.Put(buf)
	return nil
}

func nested() func() []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return func() []byte {
		other := new(bytes.Buffer)
		return other.Bytes()
	}
}

func notPool(fake fakePool) *bytes.Buffer {
	buf := new(bytes.Buffer)
	defer fake.Put(buf)
	return buf
}

func fieldAndGlobal(h holder) (*bytes.Buffer, *bytes.Buffer) {
	defer pool.Put(h.buf)
	defer pool.Put(global)
	return h.buf, global
}

func valueType() [4]byte {
	var array [4]byte
	defer pool.Put(array)
	return array
}

func putLast() int {
	buf := pool.Get().(*bytes.Buffer)
	n := buf.Len()
	pool.Put(buf)
	return n
}

func reacquired() int {
	buf := pool.Get().(*bytes.Buffer)
	pool.Put(buf)
	buf = pool.Get().(*bytes.Buffer)
	return buf.Len()
}

func loop(items []string) {
	for _, item := range items {
		buf := pool.Get().(*bytes.Buffer)
		buf.WriteString(item)
		pool.Put(buf)
	}
}

func mixedAlias(other []byte) []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	view := buf.Bytes()
	view = other
	return view
}

func handOff() *bytes.Buffer {
	buf := pool.Get().(*bytes.Buffer)
	handedOff := false
	defer func() {
		if handedOff {
			return
		}
		pool.Put(buf)
	}()
	handedOff = true
	return buf
}

func reacquiredInLoop(items []string) {
	buf := pool.Get().(*bytes.Buffer)
	buf.WriteString("header")
	pool.Put(buf)
	for _, item := range items {
		buf = pool.Get().(*bytes.Buffer)
		buf.WriteString(item)
		pool.Put(buf)
	}
}

func reacquiredInIf(retry bool) {
	buf := pool.Get().(*bytes.Buffer)
	pool.Put(buf)
	if retry {
		buf = pool.Get().(*bytes.Buffer)
		buf.Reset()
	}
}

func closureAssigned() []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	view := buf.Bytes()
	func() { view = make([]byte, 8) }()
	return view
}

func parameter(view []byte) []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	if len(view) > 0 {
		return view
	}
	view = buf.Bytes()
	return nil
}

func aliasBeforeAcquire() []byte {
	buf := new(bytes.Buffer)
	view := buf.Bytes()
	buf = pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return view
}

func lengthAfterPut() int {
	data := pool.Get().([]byte)
	pool.Put(data)
	return len(data) + cap(data)
}

func rangedAlias(views [][]byte) []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	for _, view := range views {
		return view
	}
	return nil
}

func returnThenLabel() int {
	buf := pool.Get().(*bytes.Buffer)
	if buf.Len() > 0 {
		goto done
	}
	pool.Put(buf)
	return 0
done:
	return buf.Len()
}

func pooledString() string {
	text := pool.Get().(*string)
	defer pool.Put(text)
	return (*text)[:1]
}
`
	result := runOnePedanticRule(t, "pooled-value-escape", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("pooled-value-escape negative result = %#v", result)
	}
}

func TestPooledValueEscapeHonorsSuppressionsGeneratedFilesAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(t, filepath.Join(root, "go.mod"), "module example.com/pooled\n\ngo 1.25.0\n")
	writeFixture(
		t,
		filepath.Join(root, "suppressed.go"),
		`package sample

import (
	"bytes"
	"sync"
)

var pool sync.Pool

func suppressed() []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	//glippy:ignore pooled-value-escape -- the pool is private to this goroutine
	return buf.Bytes()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

import "bytes"

func generated() []byte {
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return buf.Bytes()
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import (
	"bytes"
	"sync"
)

var pool sync.Pool

func invalid() []byte {
	var broken string = 1
	_ = broken
	buf := pool.Get().(*bytes.Buffer)
	defer pool.Put(buf)
	return buf.Bytes()
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"pooled-value-escape": rules.SeverityError,
			},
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
	if len(result.Files) != 3 || len(result.LoadDiagnostics) == 0 {
		t.Fatalf("pooled-value-escape policy result = %#v", result)
	}
	for _, file := range result.Files {
		switch filepath.Base(file.Path) {
		case "suppressed.go":
			if len(file.Diagnostics) != 0 ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "pooled-value-escape" ||
				file.Suppressed[0].Diagnostic.Severity != rules.SeverityError {
				t.Fatalf("suppressed pooled-value-escape result = %#v", file)
			}
		case "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded pooled-value-escape result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
}

func TestPooledValueEscapeMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"pooled-value-escape": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 pooled-value-escape selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("pooled-value-escape")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(
			metadata.Presets,
			[]rules.Preset{rules.PresetCorrectness, rules.PresetSuspicious},
		) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{rules.NodeFuncDecl, rules.NodeFuncLit},
		) ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("pooled-value-escape metadata = %#v, found = %v", metadata, found)
	}
}

func TestPooledValueEscapeRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewPooledValueEscapeRule().(rules.TypesRule)
	if findings, err := rule.RunTypes(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunTypes(nil, nil) = %#v, %v", findings, err)
	}
}

func BenchmarkPooledValueEscapePackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"pooled-value-escape",
		"package sample\nimport (\n\t\"bytes\"\n\t\"sync\"\n)\nvar pool sync.Pool\nfunc run() []byte {\n\tbuf := pool.Get().(*bytes.Buffer)\n\tdefer pool.Put(buf)\n\treturn buf.Bytes()\n}\n",
	)
}
