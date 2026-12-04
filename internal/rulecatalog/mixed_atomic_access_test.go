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

func TestMixedAtomicAccessReportsPlainAccesses(t *testing.T) {
	t.Parallel()

	input := `package sample

import "sync/atomic"

type stats struct {
	hits int64
	misses int64
	state uint32
}

var requests int64

func (s *stats) hit() {
	atomic.AddInt64(&s.hits, 1)
	atomic.AddInt64(&requests, 1)
	if atomic.CompareAndSwapUint32(&(s.state), 0, 1) {
		s.misses++
	}
}

func (s *stats) snapshot() (int64, int64, uint32) {
	return s.hits, requests, s.state
}

func (s *stats) reset() {
	s.hits = 0
	requests = 0
}

func copyHits(other *stats, s stats) {
	other.hits += s.hits
}

type snapshot struct{ hits int64 }

func (s *stats) view(values []int) (*snapshot, *int) {
	return &snapshot{hits: s.hits}, &values[s.misses+s.hits]
}

type outer struct {
	stats
}

func (o *outer) promoted() int64 {
	atomic.AddInt64(&o.hits, 1)
	return o.stats.hits
}

type box[T any] struct {
	count int64
	value T
}

func generic(b *box[string]) int64 {
	atomic.AddInt64(&b.count, 1)
	return b.count
}

func newStats(hits int64) stats { return stats{hits: hits} }

func (s *stats) self() *stats { return s }

func (s *stats) rebuilt(byCount map[int64]stats, byName map[string]*stats) int64 {
	return newStats(s.hits).hits + s.self().hits + byName["a"].hits + byCount[requests].hits
}
`
	result := runOnePedanticRule(t, "mixed-atomic-access", input)
	want := [][2]string{
		{"return s.hits, requests, s.state", "s.hits"},
		{"return s.hits, requests, s.state", "requests"},
		{"return s.hits, requests, s.state", "s.state"},
		{"s.hits = 0", "s.hits"},
		{"requests = 0", "requests"},
		{"other.hits += s.hits", "other.hits"},
		{"&snapshot{hits: s.hits}", "s.hits"},
		{"&values[s.misses+s.hits]", "s.hits"},
		{"return o.stats.hits", "o.stats.hits"},
		{"return b.count", "b.count"},
		{"newStats(s.hits).hits", "s.hits"},
		{"s.self().hits", "s.self().hits"},
		{"byName[\"a\"].hits", "byName[\"a\"].hits"},
		{"byCount[requests]", "requests"},
	}
	names := []string{
		"hits",
		"requests",
		"state",
		"hits",
		"requests",
		"hits",
		"hits",
		"hits",
		"hits",
		"count",
		"hits",
		"hits",
		"hits",
		"requests",
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("mixed-atomic-access result = %#v", result)
	}
	for index, diagnostic := range diagnostics {
		context := strings.Index(input, want[index][0])
		if context < 0 {
			t.Fatalf("missing diagnostic context %q", want[index][0])
		}
		start := context + strings.Index(want[index][0], want[index][1])
		if diagnostic.RuleID != "mixed-atomic-access" ||
			diagnostic.MessageKey != "mixed-atomic-access" ||
			diagnostic.Range.Start != start ||
			diagnostic.Range.End != start + len(want[index][1]) ||
			diagnostic.Message !=
				names[index] +
					" is updated with sync/atomic elsewhere but accessed directly here" ||
			diagnostic.Help !=
				"use sync/atomic for every access, or change the field to a sync/atomic type such as atomic.Int64" ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf("mixed-atomic-access diagnostic[%d] = %#v", index, diagnostic)
		}
	}
}

func TestMixedAtomicAccessIgnoresConsistentAndUnrelatedAccess(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"sync/atomic"
	"unsafe"
)

type stats struct {
	hits int64
	total int64
	typed atomic.Int64
}

type other struct{ hits int64 }

var plain int64

func (s *stats) hit(o *other) int64 {
	atomic.AddInt64(&s.hits, 1)
	s.typed.Add(1)
	s.total++
	o.hits++
	plain++
	return atomic.LoadInt64(&s.hits) + s.typed.Load() + s.total
}

func newStats() stats {
	return stats{hits: 1}
}

func pointer(s *stats) *int64 {
	return &s.hits
}

func layout() uintptr {
	var s stats
	return unsafe.Offsetof(s.hits) + unsafe.Sizeof(s.hits)
}

func (s stats) valueReceiver() int64 { return s.hits }

func localSnapshot(shared *stats) stats {
	var out stats
	out.hits = atomic.LoadInt64(&shared.hits)
	keyed := stats{hits: 2}
	_ = keyed
	return out
}

func alignment() uintptr {
	var s stats
	return unsafe.Alignof(s.hits)
}

func local() int64 {
	var count int64
	atomic.AddInt64(&count, 1)
	return count
}

func (s *stats) snapshot() stats {
	return stats{hits: atomic.LoadInt64(&s.hits)}
}

func copies(s *stats, byName map[string]stats) int64 {
	return s.snapshot().hits + (stats{}).hits + byName["a"].hits
}

// sharedLocal pins a known limitation: the local's address reaches another
// goroutine, but the plain read rooted at the local is not reported.
func sharedLocal() int64 {
	var s stats
	go func(p *stats) { atomic.AddInt64(&p.hits, 1) }(&s)
	return s.hits
}
`
	result := runOnePedanticRule(t, "mixed-atomic-access", input)
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != 0 {
		t.Fatalf("mixed-atomic-access negative result = %#v", result)
	}
}

func TestMixedAtomicAccessAcrossFilesSuppressionsGeneratedAndTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFixture(
		t,
		filepath.Join(root, "go.mod"),
		"module example.com/atomicmix\n\ngo 1.25.0\n",
	)
	writeFixture(
		t,
		filepath.Join(root, "atomic.go"),
		`package sample

import "sync/atomic"

type counter struct{ value int64 }

func (c *counter) inc() { atomic.AddInt64(&c.value, 1) }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "read.go"),
		`package sample

func (c *counter) read() int64 { return c.value }

func (c *counter) init() {
	//glippy:ignore mixed-atomic-access -- runs before the counter is shared
	c.value = 10
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "generated.go"),
		`// Code generated by fixture. DO NOT EDIT.
package sample

func (c *counter) generated() int64 { return c.value }
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "counter_test.go"),
		`package sample

import "testing"

func TestCounter(t *testing.T) {
	c := &counter{}
	c.inc()
	if c.value != 1 {
		t.Fatal(c.value)
	}
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "dot", "dot.go"),
		`package dot

import . "sync/atomic"

var total int64

func add() int64 {
	AddInt64(&total, 1)
	return total
}
`,
	)
	writeFixture(
		t,
		filepath.Join(root, "invalid", "invalid.go"),
		`package invalid

import "sync/atomic"

type counter struct{ value int64 }

func (c *counter) inc() int64 {
	var broken string = 1
	_ = broken
	atomic.AddInt64(&c.value, 1)
	return c.value
}
`,
	)
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := analysis.RunPackages(
		context.Background(),
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"mixed-atomic-access": rules.SeverityError,
			},
			SourceGoVersion: "go1.25",
		},
		analysis.PackageLoadOptions{
			Dir: root,
			Patterns: []string{"./..."},
			ModuleMode: analysis.ModuleReadonly,
			Tests: true,
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.LoadDiagnostics) == 0 {
		t.Fatalf("mixed-atomic-access policy result = %#v", result)
	}
	seen := map[string]int{}
	for _, file := range result.Files {
		seen[filepath.Base(file.Path)]++
		switch filepath.Base(file.Path) {
		case "counter_test.go":
			if len(file.Diagnostics) != 2 {
				t.Fatalf("test-file mixed-atomic-access result = %#v", file)
			}
		case "dot.go":
			if len(file.Diagnostics) != 1 {
				t.Fatalf("dot-import mixed-atomic-access result = %#v", file)
			}
		case "read.go":
			if len(file.Diagnostics) != 1 ||
				file.Diagnostics[0].Severity != rules.SeverityError ||
				len(file.Suppressed) != 1 ||
				file.Suppressed[0].Diagnostic.RuleID != "mixed-atomic-access" {
				t.Fatalf("cross-file mixed-atomic-access result = %#v", file)
			}
		case "atomic.go", "generated.go", "invalid.go":
			if len(file.Diagnostics) != 0 || len(file.Suppressed) != 0 {
				t.Fatalf("excluded mixed-atomic-access result = %#v", file)
			}
		default:
			t.Fatalf("unexpected policy file %q", file.Path)
		}
	}
	if seen["read.go"] != 1 || seen["counter_test.go"] != 1 || seen["dot.go"] != 1 {
		t.Fatalf("mixed-atomic-access files = %#v", seen)
	}
}

func TestMixedAtomicAccessMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	older, err := registry.ResolveOptions(
		rules.ResolveOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"mixed-atomic-access": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.24",
		},
	)
	if err != nil || len(older) != 0 {
		t.Fatalf("go1.24 mixed-atomic-access selection = %#v, %v", older, err)
	}
	metadata, found := registry.Metadata("mixed-atomic-access")
	if !found ||
		metadata.DefaultSeverity != rules.SeverityWarn ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetSuspicious}) ||
		metadata.MinimumGoVersion != "1.25" ||
		metadata.Requirement != rules.RequireTypes ||
		len(metadata.NodeInterests) != 0 ||
		!reflect.DeepEqual(
			metadata.Categories,
			[]rules.Category{rules.CategoryCorrectness, rules.CategorySuspicious},
		) ||
		metadata.RunOnGenerated ||
		metadata.RunDespiteTypeErrors ||
		len(metadata.Fixes) != 0 {
		t.Fatalf("mixed-atomic-access metadata = %#v, found = %v", metadata, found)
	}
}

func TestMixedAtomicAccessRejectsMissingTypeInformation(t *testing.T) {
	t.Parallel()

	rule := rules.NewMixedAtomicAccessRule().(rules.PackageRule)
	if findings, err := rule.RunPackage(nil); err == nil || findings != nil {
		t.Fatalf("RunPackage(nil) = %#v, %v", findings, err)
	}
}

func BenchmarkMixedAtomicAccessPackageAnalysis(b *testing.B) {
	benchmarkPedanticExpressionRule(
		b,
		"mixed-atomic-access",
		"package sample\nimport \"sync/atomic\"\ntype s struct{ n int64 }\nfunc (v *s) run() int64 {\n\tatomic.AddInt64(&v.n, 1)\n\treturn v.n\n}\n",
	)
}
