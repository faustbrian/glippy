package rulecatalog_test

import (
	"reflect"
	"testing"
)

func TestConstantOrUnreadParameterReportsMethodsAndExportedFunctions(t *testing.T) {
	t.Parallel()

	input := `package sample

type store struct{ prefix string }

type Box[T any] struct{ value T }

func (s *store) key(name string, unused int) string { return s.prefix + name }

func (s store) format(name string, pretty bool) string {
	if pretty {
		return s.prefix + name
	}
	return name
}

func (s *store) lookup(name string) (string, bool) { return name, name != "" }

func (b Box[T]) get(fallback T) T { return b.value }

func Render(name string, unused int) string { return name }

func Scale(value int, factor int) int { return value * factor }

func Stub(value int) int { panic("not implemented") }

type embedder struct{ *store }

var sink []any

func run(s *store, e embedder) {
	sink = append(sink, s.key("a", 1), (*store).key)
	sink = append(sink, s.format("a", true), s.format("b", true), store{}.format("c", true), e.format("d", true))
	first, _ := s.lookup("a")
	second, _ := e.lookup("b")
	sink = append(sink, first, second, Box[int]{}.get(1))
	sink = append(sink, Scale(1, 2), Scale(2, 2), Scale(3, 2), Scale(4, 2))
}
`
	got := constantOrUnreadParameterMessages(t, map[string]string{"sample.go": input}, false)
	want := []string{
		"sample.go: parameter fallback of get is never read",
		"sample.go: parameter pretty of format always receives true",
		"sample.go: parameter unused of Render is never read",
		"sample.go: result 1 of lookup is never used by its callers",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("constant-or-unread-parameter method diagnostics = %q, want %q", got, want)
	}
}

func TestConstantOrUnreadParameterIgnoresInterfaceMethodsAndFixedSignatures(t *testing.T) {
	t.Parallel()

	input := `package sample

import "fmt"

type closer interface{ close(force bool) error }

type named interface{ fmt.Stringer; label(width int) string }

type file struct{}

func (file) close(force bool) error { return nil }

func (file) label(width int) string { return "" }

func (file) size(unit int) int { return 0 }

func (file) String() string { return "" }

func (file) Export(unused int) {}

func (file) callback(unused int) {}

func (file) expression(unused int) {}

func measure[T interface{ size(int) int }](value T) int { return value.size(1) }

func Pair() (int, bool) { return 1, true }

func Handler(unused string) {}

var handlers = []func(string){Handler}

func run(f file) {
	_ = f.close(true)
	_ = f.size(1)
	first, _ := Pair()
	second, _ := Pair()
	_, _ = first, second
	_ = f.label(1)
	f.Export(1)
	callback := f.callback
	callback(1)
	file.expression(f, 1)
	_ = measure(f)
}
`
	got := constantOrUnreadParameterMessages(
		t,
		map[string]string{
			"sample.go": input,
			"sample_test.go": "package sample\n\nimport \"testing\"\n\nfunc TestRun(t *testing.T) { run(file{}) }\n\nfunc BenchmarkRun(b *testing.B) {}\n",
		},
		true,
	)
	if len(got) != 0 {
		t.Fatalf("constant-or-unread-parameter interface diagnostics = %q", got)
	}
}

func TestConstantOrUnreadParameterChecksExportedFunctionsOfMainInFull(t *testing.T) {
	t.Parallel()

	input := `package main

func Render(name string, pretty bool) string {
	if pretty {
		return name + "!"
	}
	return name
}

func main() {
	println(Render("a", true), Render("b", true), Render("c", true), Render("d", true))
}
`
	got := constantOrUnreadParameterMessages(t, map[string]string{"main.go": input}, false)
	want := []string{"main.go: parameter pretty of Render always receives true"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("constant-or-unread-parameter main diagnostics = %q, want %q", got, want)
	}
}
