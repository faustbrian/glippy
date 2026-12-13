package rulecatalog_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

const mapOrderHashElsewhereOther = `package other

import "bytes"

var Buf bytes.Buffer

type Holder struct{ Log bytes.Buffer }

func Normalize() { Buf.Reset() }
`

const mapOrderHashElsewhereInput = `package sample

import (
	"bytes"
	"crypto/sha256"

	"example.com/maporderelsewhere/other"
)

func imported(m map[string]string) {
	for k := range m {
		other.Buf.WriteString(k)
	}
	_ = sha256.Sum256(other.Buf.Bytes())
	var held other.Holder
	for k := range m {
		held.Log.WriteString(k)
	}
	_ = sha256.Sum256(held.Log.Bytes())
}

func literals(m map[string]string) {
	var buf bytes.Buffer
	normalize := func() { buf.Reset() }
	for k := range m {
		buf.WriteString(k)
	}
	normalize()
	_ = sha256.Sum256(buf.Bytes())
	var tags []byte
	for k := range m {
		tags = append(tags, k...)
	}
	func() { tags = nil }()
	_ = sha256.Sum256(tags)
	var kept bytes.Buffer
	unused := func() { kept.Reset() }
	for k := range m {
		kept.WriteString(k)
	}
	_ = sha256.Sum256(kept.Bytes())
	_ = unused
	var twice bytes.Buffer
	swap := func() { twice.Reset() }
	swap = func() {}
	for k := range m {
		twice.WriteString(k)
	}
	swap()
	_ = sha256.Sum256(twice.Bytes())
	var other bytes.Buffer
	touch := func() { _ = other.Len() }
	for k := range m {
		other.WriteString(k)
	}
	touch()
	_ = sha256.Sum256(other.Bytes())
	var pair, unpaired bytes.Buffer
	first, second := func() {}, 1
	var declared, undeclared = func() { pair.Reset() }, 2
	for k := range m {
		unpaired.WriteString(k)
	}
	first()
	declared()
	_, _ = second, undeclared
	_ = sha256.Sum256(unpaired.Bytes())
	var declaredBuf bytes.Buffer
	var reset = func() { declaredBuf.Reset() }
	for k := range m {
		declaredBuf.WriteString(k)
	}
	reset()
	_ = sha256.Sum256(declaredBuf.Bytes())
	var deferredBuf bytes.Buffer
	later := func() { deferredBuf.Reset() }
	for k := range m {
		deferredBuf.WriteString(k)
	}
	defer later()
	_ = sha256.Sum256(deferredBuf.Bytes())
	var late bytes.Buffer
	for k := range m {
		late.WriteString(k)
	}
	cleanup := func() { late.Reset() }
	_ = cleanup
	_ = sha256.Sum256(late.Bytes())
	var pointed bytes.Buffer
	reassigned := func() { pointed.Reset() }
	through := &reassigned
	*through = func() {}
	for k := range m {
		pointed.WriteString(k)
	}
	reassigned()
	_ = sha256.Sum256(pointed.Bytes())
	var repeated bytes.Buffer
	look := func() { _ = repeated.Len() }
	for k := range m {
		repeated.WriteString(k)
	}
	look()
	look()
	_ = sha256.Sum256(repeated.Bytes())
}

func run(f func()) { f() }

func calledDigests(m map[string]string) {
	var inPlace bytes.Buffer
	for k := range m {
		inPlace.WriteString(k)
	}
	func() { _ = sha256.Sum256(inPlace.Bytes()) }()
	var held bytes.Buffer
	digest := func() { _ = sha256.Sum256(held.Bytes()) }
	for k := range m {
		held.WriteString(k)
	}
	digest()
	var passed bytes.Buffer
	for k := range m {
		passed.WriteString(k)
	}
	run(func() { passed.Reset() })
	_ = sha256.Sum256(passed.Bytes())
}

func digestInGotoSpan(m map[string]string) {
	var looped bytes.Buffer
	hash := func() { _ = sha256.Sum256(looped.Bytes()) }
	for k := range m {
		looped.WriteString(k)
	}
again:
	hash()
	if looped.Len() > 3 {
		looped.Reset()
		goto again
	}
}

func blankLiteral(m map[string]string) {
	var blank bytes.Buffer
	_ = func() { blank.Reset() }
	for k := range m {
		blank.WriteString(k)
	}
	_ = sha256.Sum256([]byte(blank.String()))
}

func recursive(m map[string]string, again func()) {
	var buf bytes.Buffer
	again = func() { again() }
	for k := range m {
		buf.WriteString(k)
	}
	again()
	_ = sha256.Sum256(buf.Bytes())
}

func walker(m map[string]string) (walk func(int)) {
	var buf bytes.Buffer
	walk = func(n int) {
		if n > 0 {
			walk(n - 1)
		}
	}
	for k := range m {
		buf.WriteString(k)
	}
	walk(3)
	_ = sha256.Sum256(buf.Bytes())
	return walk
}
`

func TestMapOrderHashFollowsLiteralsAndOtherPackages(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/maporderelsewhere\n\ngo 1.25.0\n",
	)
	if err := os.MkdirAll(filepath.Join(root, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(root, "other", "other.go"), mapOrderHashElsewhereOther)
	writeFixture(t, filepath.Join(root, "sample.go"), mapOrderHashElsewhereInput)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixturePackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{"map-order-hash": rules.SeverityWarn},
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
	if len(result.LoadDiagnostics) != 0 || len(result.SourceProblems) != 0 {
		t.Fatalf("package load = %#v, %#v", result.LoadDiagnostics, result.SourceProblems)
	}
	built := func(name string) string {
		return "this map range builds " +
			name +
			" in iteration order, and sha256.Sum256 then digests it, so the result differs between runs"
	}
	want := []string{
		built("held.Log"),
		built("kept"),
		built("twice"),
		built("other"),
		built("unpaired"),
		built("late"),
		built("pointed"),
		built("repeated"),
		built("inPlace"),
		built("held"),
		built("blank"),
		built("buf"),
		built("buf"),
	}
	var got []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			got = append(got, diagnostic.Message)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("map-order-hash diagnostics = %q, want %q", got, want)
	}
}
