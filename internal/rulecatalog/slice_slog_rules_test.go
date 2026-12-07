package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

func TestAppendToNonzeroLengthMakeReportsUnfilledSlices(t *testing.T) {
	t.Parallel()

	input := `package sample

import "io"

type intSlice []int

const zero = 0

func single() []int {
	x := make([]int, 5)
	x = append(x, 1)
	return x
}

func named(n int) intSlice {
	x := make(intSlice, n)
	x = append(x, 1)
	return x
}

func multi() ([]int, []int) {
	a, b := make([]int, 10), make([]int, 0)
	a = append(a, 10)
	b = append(b, 10)
	return a, b
}

func declared(users []string) []string {
	var names = make([]string, len(users))
	for _, user := range users {
		names = append(names, user)
	}
	if len(names) == cap(names) {
		return names
	}
	other := names
	_ = append([]string{}, names...)
	return other
}

func assigned(n int) []int {
	var x []int
	x = make([]int, n)
	x = append((x), 1)
	return x
}

func indexed() []int {
	x := make([]int, 4)
	x[0] = 1
	return append(x, 2)
}

func sliced() []int {
	x := make([]int, 4)
	x = x[:0]
	return append(x, 2)
}

func filled(r io.Reader) []byte {
	buf := make([]byte, 4)
	_, _ = r.Read(buf)
	return append(buf, 1)
}

func copied(src []int) []int {
	x := make([]int, len(src))
	copy(x, src)
	return append(x, 1)
}

func addressed() []int {
	x := make([]int, 4)
	p := &x
	_ = p
	return append(x, 1)
}

func reassigned(other []int) []int {
	x := make([]int, 4)
	x = other
	return append(x, 1)
}

func zeroLength(n int) []int {
	x := make([]int, 0)
	y := make([]int, zero)
	z := make([]int, 0, n)
	x = append(x, 1)
	y = append(y, 1)
	z = append(z, 1)
	return append(append(x, y...), z...)
}

func notSlice() map[string]int {
	m := make(map[string]int, 5)
	return m
}

func generic[S ~[]int](n int) S {
	s := make(S, n)
	return append(s, 1)
}

func method(x intSlice) intSlice {
	y := make(intSlice, 2)
	y = append(y, x...)
	return y.self()
}

func (s intSlice) self() intSlice { return s }

func closure() []int {
	x := make([]int, 2)
	fill := func() { x[0] = 1 }
	fill()
	return append(x, 3)
}

var global = make([]int, 3)

func packageLevel() []int {
	global = make([]int, 2)
	return append(global, 1)
}

func pair() ([]int, error) { return nil, nil }

func tupled() ([]int, error) {
	x := make([]int, 2)
	var err error
	x, err = pair()
	return append(x, 1), err
}

func conversion() string {
	b := make([]byte, 2)
	b = append(b, 'a')
	return string(b)
}

func shortRedeclare() ([]int, error) {
	x := make([]int, 2)
	x, err := append(x, 1), error(nil)
	return x, err
}

func badRedeclare() ([]int, error) {
	x := make([]int, 2)
	x, err := []int{}, error(nil)
	return append(x, 1), err
}

func appendBeforeMake(n int, clear bool) []int {
	var x []int
	x = append(x, 1)
	if clear {
		x = make([]int, n)
	}
	return x
}

func parameterBeforeMake(x []int, n int, clear bool) []int {
	x = append(x, 1)
	if clear {
		x = make([]int, n)
	}
	return x
}

func loopMake(rounds int) []int {
	var x []int
	for range rounds {
		x = append(x, 7)
		x = make([]int, 2)
	}
	return x
}

func forMake(rounds int) []int {
	var x []int
	for index := 0; index < rounds; index++ {
		x = append(x, 8)
		x = make([]int, 2)
	}
	return x
}

func closureFill() []byte {
	var buf []byte
	put := func(i int, b byte) { buf[i] = b }
	buf = make([]byte, 4)
	put(0, 'a')
	return append(buf, 'z')
}

func readBeforeMake(x []int, n int) ([]int, []int) {
	previous := x
	x = make([]int, n)
	x = append(x, 9)
	return previous, x
}

func snapshotFirst() []int {
	var items []int
	snapshot := func() []int { return items }
	items = make([]int, 3)
	_ = snapshot()
	return append(items, 1)
}

func freshRange(rows [][]int) {
	for _, row := range rows {
		row = append(row, 1)
		row = make([]int, 2)
		_ = len(row)
	}
}

func freshVar(rounds int) {
	for range rounds {
		var x []int
		x = append(x, 1)
		x = make([]int, 2)
		_ = len(x)
	}
}

type options struct{ items []any }

func readFirst() (options, options) {
	items := make([]any, 128)
	exact := options{items: items}
	return exact, options{items: append(items, nil)}
}

func compound() []int {
	x := make([]int, 2)
	y := 0
	y += len(x)
	return append(x, y)
}
`
	result := runRulesOnSource(t, input, "append-to-nonzero-length-make")
	assertRuleRanges(
		t,
		input,
		result,
		"append-to-nonzero-length-make",
		"append-to-nonzero-length-make",
		[]string{
			"append(x, 1)",
			"append(x, 1)",
			"append(a, 10)",
			"append(names, user)",
			"append((x), 1)",
			"append(b, 'a')",
			"append(x, 1)",
			"append(x, 7)",
			"append(x, 8)",
			"append(x, 9)",
			"append(x, y)",
		},
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"append to x, which make created with a non-zero length, keeps that many zero values before the appended elements" ||
		diagnostic.Help !=
			"make the slice with length 0 and the size as its capacity, as in make([]T, 0, n)" ||
		len(diagnostic.Fixes) != 0 {
		t.Fatalf("append-to-nonzero-length-make diagnostic = %#v", diagnostic)
	}
}

func TestSlogMixedArgumentsReportsMixedCalls(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"context"
	"log/slog"
)

type key string

func calls(ctx context.Context, logger *slog.Logger, args ...any) {
	slog.Info("msg", args...)
	slog.Info("msg", "foo", 1, "bar", 2)
	slog.Info("msg", "foo", 1, slog.Int("bar", 2))
	slog.Info("msg", "foo", 1, slog.Group("group"))
	slog.Info("msg", slog.Int("foo", 1), slog.Int("baz", 2))
	slog.Log(ctx, slog.LevelInfo, "msg", "foo", 1, slog.Int("bar", 2))
	slog.Debug("msg", "foo", 1, slog.Int("bar", 2))
	slog.Warn("msg", "foo", 1, slog.Int("bar", 2))
	slog.Error("msg", "foo", 1, slog.Int("bar", 2))
	slog.DebugContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	slog.InfoContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	slog.WarnContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	slog.ErrorContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	slog.With("foo", 1, slog.Int("bar", 2))
	slog.Group("group", "foo", 1, slog.Int("bar", 2))
	logger.Log(ctx, slog.LevelInfo, "msg", "foo", 1, slog.Int("bar", 2))
	logger.Debug("msg", "foo", 1, slog.Int("bar", 2))
	logger.Info("msg", "foo", 1, slog.Int("bar", 2))
	logger.Warn("msg", "foo", 1, slog.Int("bar", 2))
	logger.Error("msg", "foo", 1, slog.Int("bar", 2))
	logger.DebugContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	logger.InfoContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	logger.WarnContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	logger.ErrorContext(ctx, "msg", "foo", 1, slog.Int("bar", 2))
	logger.With("foo", 1, slog.Int("bar", 2))
	slog.Info("msg", slog.Int("bar", 2), "foo", 1)
	slog.Info("msg", key("foo"), 1, slog.Int("qux", 2))
	slog.Info("msg", "foo", slog.Int("quux", 2))
	slog.Info("msg", "foo", 1, slog.Attr{Key: "bar"}, slog.Int("baz", 3))
	slog.Info("msg", "foo", 1, (slog.Group("group")), slog.Bool("ok", true))
	slog.LogAttrs(ctx, slog.LevelInfo, "msg", slog.Int("foo", 1))
	slog.Info("msg")
	slog.With()
	slog.NewJSONHandler(nil, nil)
	_ = slog.Int("a", 1)
	fn := slog.Info
	fn("msg", "foo", 1, slog.Int("bar", 2))
}
`
	result := runRulesOnSource(t, input, "slog-mixed-arguments")
	want := []string{"slog.Int(\"bar\", 2)"}
	for range 21 {
		want = append(want, "slog.Int(\"bar\", 2)")
	}
	want = append(want, "slog.Attr{Key: \"bar\"}", "slog.Bool(\"ok\", true)")
	assertRuleRanges(t, input, result, "slog-mixed-arguments", "slog-mixed-arguments", want)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message != "key-value pairs and attributes should not be mixed" ||
		diagnostic.Help !=
			"write every argument of the call as key-value pairs, or every one as a slog.Attr" ||
		len(diagnostic.Fixes) != 0 {
		t.Fatalf("slog-mixed-arguments diagnostic = %#v", diagnostic)
	}
}

func TestVariadicAnySliceNotSpreadReportsForwardedSlices(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"database/sql"
	"fmt"
	"log/slog"
)

type store struct {
	db     *sql.DB
	sink   func(...any)
	logger interface{ Infof(string, ...any) }
	runner interface{ Run(...any) }
	errs   interface{ Wrapf(error, string, ...any) error }
	keyed  interface{ Tagf(int, ...any) }
}

type named []any

func (s store) exec(query string, args ...any) error {
	_, err := s.db.Exec(query, args...)
	return err
}

func (s store) relay(args ...any) error { return s.exec("q", args...) }

func collect(items []any, args ...any) []any { return append(items, args...) }

func (s store) call(args ...any) { s.sink(args...) }

func (s store) run(args ...any) { s.runner.Run(args...) }

func (s store) infof(format string, args ...any) { s.logger.Infof(format, args...) }

func printed(args ...any) string { return fmt.Sprint(args...) }

func logged(args ...any) { slog.Info("msg", args...) }

func viaPrinted(args ...any) string { return printed(args...) }

func (s store) wrap(args ...any) error { return s.errs.Wrapf(nil, "x", args...) }

func (s store) tag(args ...any) { s.keyed.Tagf(1, args...) }

func (s store) notef(note string, args ...any) []any { return append([]any{note}, args...) }

func (s store) note(args ...any) []any { return s.notef("n", args...) }

func stored(args ...any) []any { return args }

func first(args ...any) any { return args[0] }

func unnamed(...any) {}

func loop(args ...any) { loop(args...) }

func generic[T any](value T, args ...any) []any { return append([]any{value}, args...) }

func mixed(args ...any) {
	_ = fmt.Sprint(args...)
	_ = append([]any{}, args...)
}

func notForwarded(args ...any) {
	other := []any{}
	_ = append(other, other...)
	_ = len(args)
}

func calls(s store, n named, single any) {
	_ = s.exec("q", xs)
	_ = s.relay(xs)
	_ = collect(nil, xs)
	s.call(xs)
	s.run(xs)
	_ = generic(1, xs)
	mixed(xs)
	logged(xs)
	s.tag(xs)
	_ = s.note(xs)
	_ = s.exec("q", xs...)
	_ = s.exec("q", xs, xs)
	_ = s.exec("q", n)
	_ = s.exec("q", single)
	_ = s.exec("q")
	s.infof("%v", xs)
	_ = printed(xs)
	_ = s.wrap(xs)
	_ = viaPrinted(xs)
	_ = stored(xs)
	_ = first(xs)
	unnamed(xs)
	loop(xs)
	notForwarded(xs)
	_ = fmt.Sprint(xs)
	_, _ = s.db.Exec("q", xs)
	fn := s.exec
	_ = fn("q", xs)
}

var xs []any
`
	result := runRulesOnSource(t, input, "variadic-any-slice-not-spread")
	assertRuleRanges(
		t,
		input,
		result,
		"variadic-any-slice-not-spread",
		"variadic-any-slice-not-spread",
		[]string{"xs", "xs", "xs", "xs", "xs", "xs", "xs", "xs", "xs", "xs"},
	)
	diagnostic := result.Files[0].Diagnostics[0]
	if diagnostic.Message !=
		"exec passes the []any xs as one value to its ...any parameter, which it forwards to another call" ||
		diagnostic.Help != "spread the slice with xs..." ||
		len(diagnostic.Fixes) != 0 {
		t.Fatalf("variadic-any-slice-not-spread diagnostic = %#v", diagnostic)
	}
}

func TestSliceSlogRulesRejectWrongNodesAndContexts(t *testing.T) {
	t.Parallel()

	appendRule := rules.NewAppendToNonzeroLengthMakeRule().(rules.TypesRule)
	slogRule := rules.NewSlogMixedArgumentsRule().(rules.TypesRule)
	variadicRule := rules.NewVariadicAnySliceNotSpreadRule().(rules.TypesRule)
	for name, rule := range
		map[string]rules.TypesRule{
			"append-to-nonzero-length-make": appendRule,
			"slog-mixed-arguments": slogRule,
			"variadic-any-slice-not-spread": variadicRule,
		} {
		if findings, err := rule.RunTypes(nil, &ast.CallExpr{});
			err == nil || findings != nil {
			t.Fatalf("%s RunTypes(nil) = %v, %v", name, findings, err)
		}
	}
}
