package rulecatalog_test

import (
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
	"golang.org/x/tools/go/ssa"
	"golang.org/x/tools/go/ssa/ssautil"
)

func TestNarrowingIntegerConversionReportsUncheckedConversions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"math"
	"strconv"
)

type Cents int64

func narrow(n int64) int32 {
	return int32(n) //@ diag int64 to int32
}

func toUnsigned(n int) uint {
	return uint(n) //@ diag a negative int becomes a large uint
}

func fromUnsigned(n uint64) int64 {
	return int64(n) //@ diag a large uint64 becomes negative
}

func named(amount Cents) int32 {
	return int32(amount) //@ diag a named type is checked by its underlying type
}

func upperOnly(n int64) int32 {
	if n > math.MaxInt32 {
		return 0
	}
	return int32(n) //@ diag only the upper bound is checked
}

func otherValue(n, m int64) int32 {
	if m >= 0 && m <= math.MaxInt32 {
		return int32(n) //@ diag the check is on another value
	}
	return 0
}

func variableBound(n, limit int64) int32 {
	if n >= 0 && n <= limit {
		return int32(n) //@ diag the bound is not a constant
	}
	return 0
}

func joined(n int64, ok bool) int32 {
	if ok {
		if n < 0 || n > math.MaxInt32 {
			return 0
		}
	}
	return int32(n) //@ diag the check runs on only one path
}

func parsedWide(text string) (int32, error) {
	value, err := strconv.ParseInt(text, 10, 64)
	return int32(value), err //@ diag a 64-bit parse
}

func parsedUnsignedDefault(text string) (int, error) {
	value, err := strconv.ParseUint(text, 10, 0)
	return int(value), err //@ diag bit size 0 of ParseUint is the full uint range
}

func counter(n int) {
	for i := 0; i < n; i++ {
		_ = int16(i) //@ diag the counter is bounded only by a variable
	}
}

func wideMask(n int64) int8 {
	return int8(n & 0x1ff) //@ diag the mask is wider than the target
}

func clampedHigh(n int64) int32 {
	return int32(min(n, math.MaxInt32)) //@ diag min alone leaves the low end open
}

func shiftedSigned(n int64) int32 {
	return int32(n >> 32) //@ diag a signed shift keeps the sign
}

func remainderSigned(n int64) uint8 {
	return uint8(n % 200) //@ diag a negative remainder wraps
}

func wrappedOffset(n uint8) int8 {
	return int8(n - 128) //@ diag n - 128 wraps below zero in uint8
}

type counted struct{ n int64 }

func storedBetween(item *counted) int32 {
	if item.n < 0 || item.n > 9 {
		return 0
	}
	item.n *= 1000000000000
	return int32(item.n) //@ diag the field changes after the check
}

func toInt(n int64) int {
	return int(n) //@ diag int is 32 bits wide on some targets
}

func toUint(u uint64) uint {
	return uint(u) //@ diag uint is 32 bits wide on some targets
}

func mergedOffset(flag bool) uint8 {
	n := int8(0)
	if flag {
		n = 127
	}
	return uint8(n + 1) //@ diag n + 1 wraps when n is 127
}

func counterOffset() {
	for i := int8(0); i < 100; i++ {
		_ = uint8(i + 100) //@ diag i + 100 wraps in int8
	}
}

func unsignedCountdown() {
	for i := uint(3); i >= 0; i-- {
		_ = int8(i) //@ diag i >= 0 always holds, so i wraps past zero
	}
}

func largeStep() {
	for i := int64(0); ; i += 1 << 62 {
		_ = uint64(i) //@ diag a large step wraps
	}
}

type pair struct{ n int64 }

func wholeStore(p *pair) int32 {
	if p.n < 0 || p.n > 9 {
		return 0
	}
	*p = pair{n: 1 << 40}
	return int32(p.n) //@ diag the whole struct is replaced after the check
}

func otherPointer(p, q *pair) int32 {
	if p.n < 0 || p.n > 9 {
		return 0
	}
	q.n = 1 << 40
	return int32(p.n) //@ diag q may point to the same struct
}

func wrappedChain(n int64) int16 {
	y := int32(n) //@ diag int64 to int32
	return int16(y) //@ diag the inner conversion already wrapped
}

func dynamicRemainder(n, m uint64) uint8 {
	return uint8(n % m) //@ diag the divisor is not a constant
}

func dynamicShift(u uint64, s uint) uint8 {
	return uint8(u >> s) //@ diag the shift is not a constant
}

func called(next func() int64) int8 {
	return int8(next()) //@ diag a call result has its type's range
}

func atoi(text string) int8 {
	value, _ := strconv.Atoi(text)
	return int8(value) //@ diag Atoi has no bit size
}

func variableSize(text string, bits int) int8 {
	value, _ := strconv.ParseInt(text, 10, bits)
	return int8(value) //@ diag the bit size is not a constant
}

func variableOffset(n, m int64) int8 {
	return int8(n&0x7 + m) //@ diag the offset is not a constant
}

func copied(a, b []byte) int8 {
	return int8(copy(a, b)) //@ diag copy returns a full int
}

func pair64() (int64, error) { return 1, nil }

func otherTuple() int8 {
	value, _ := pair64()
	return int8(value) //@ diag only strconv parses are bounded
}

func oddSize(text string) int8 {
	value, _ := strconv.ParseInt(text, 10, 65)
	return int8(value) //@ diag a bit size past 64 bounds nothing
}

func pointerStore() int8 {
	var n int64
	p := &n
	*p = 1
	return int8(*p) //@ diag a load through a plain pointer is not followed
}

func mapped(values map[string]int64, key string) int {
	value, _ := values[key]
	return int(value) //@ diag a map value has its type's range
}

func tupleToInt() int {
	value, _ := pair64()
	return int(value) //@ diag only strconv parses can fit int
}

func unsignedToInt(text string) int {
	value, _ := strconv.ParseUint(text, 10, strconv.IntSize)
	return int(value) //@ diag a uint parse can exceed int
}

func variableSizeToInt(text string, bits int) int {
	value, _ := strconv.ParseInt(text, 10, bits)
	return int(value) //@ diag the bit size is a variable
}

func multiplied(n int64) int8 {
	return int8(n * 2) //@ diag multiplication has its type's range
}

func negated(n int64) int8 {
	if -n < 0 || -n > 9 {
		return 0
	}
	return int8(-n) //@ diag two negations are two values
}

func dereferenced(p *int64) int8 {
	if *p < 0 || *p > 9 {
		return 0
	}
	return int8(*p) //@ diag a load through a plain pointer is not followed
}

type twoFields struct{ a, b int64 }

func otherField(q *twoFields) int8 {
	if q.a < 0 || q.a > 9 {
		return 0
	}
	return int8(q.b) //@ diag the check is on another field
}

type callPoint struct{ x int64 }

func fieldOfCall(get func() callPoint) int8 {
	if get().x < 0 || get().x > 9 {
		return 0
	}
	return int8(get().x) //@ diag each call returns a new value
}

func sumBeforeGuard(n int8) {
	for i := int8(0); ; {
		t := i + 1
		_ = uint8(t) //@ diag t wraps when i reaches 127 before the guard runs
		if i >= n {
			break
		}
		i = t
	}
}

func startsAtLimit(start int8, n int8) {
	for i := start; ; {
		t := i + 1
		if t >= n {
			break
		}
		_ = uint8(t) //@ diag a start of 127 makes the first sum wrap
		i = t
	}
}

func mixedSteps(flag func() bool, n int8) {
	i := int8(0)
	for {
		_ = uint8(i) //@ diag a guarded step can carry i to 127, and the other step then wraps it
		if flag() {
			if i < n {
				i = i + 1
				continue
			}
			break
		}
		t := i + 1
		if t >= 50 {
			break
		}
		i = t
	}
}

func parts() (string, int, int) { return "1", 10, 32 }

func multiValue() int {
	value, _ := strconv.ParseInt(parts())
	return int(value) //@ diag the bit size is not visible in the call
}

func narrowedCheck(x int64) int32 {
	if n := int(x); n >= 0 && n <= 1000 { //@ diag int64 to int
		return int32(x) //@ diag int may be 32 bits wide, so the check on int(x) bounds nothing
	}
	return 0
}

func shrinkingToVariable(m int8) {
	for i := int8(10); i > m; i-- {
		_ = uint8(i) //@ diag m can be negative
	}
}

func closure(n int64) func() int32 {
	return func() int32 {
		return int32(n) //@ diag inside a function literal
	}
}
`
	got, want, messages := runAnnotatedRule(
		t,
		"narrowing-integer-conversion",
		map[string]string{"sample.go": input},
	)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf(
			"narrowing-integer-conversion lines = %v, want %v (%v)",
			got,
			want,
			messages,
		)
	}
	if message := messages["sample.go:11"];
		message !=
			"converting int64 to int32 can wrap because nothing proves the value fits | int32(n)" {
		t.Fatalf("narrowing-integer-conversion message = %q", message)
	}
	if message := messages["sample.go:23"];
		message !=
			"converting Cents to int32 can wrap because nothing proves the value fits | int32(amount)" {
		t.Fatalf("narrowing-integer-conversion named message = %q", message)
	}
}

func TestNarrowingIntegerConversionIgnoresProvenConversions(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"errors"
	"math"
	"strconv"
)

type Count int

func widening(n int32, u uint32, b byte) (int64, int64, int, uint16) {
	return int64(n), int64(u), int(b), uint16(b)
}

func platformWords(n int, u uint, p uintptr, small int32) (uint64, int64, uint, Count, int) {
	return uint64(u), int64(n), uint(p), Count(n), int(small)
}

func constants() (int8, uint8) {
	const small = 100
	value := int64(small)
	return int8(value), uint8(value)
}

func earlyReturn(n int64) (int32, error) {
	if n < math.MinInt32 || n > math.MaxInt32 {
		return 0, errors.New("out of range")
	}
	return int32(n), nil
}

func guarded(n int64) int32 {
	if n >= 0 && n <= math.MaxInt32 {
		return int32(n)
	}
	return 0
}

func reversed(n int) uint16 {
	if 0 <= n && math.MaxUint16 >= n {
		return uint16(n)
	}
	return 0
}

func nonNegative(n int64) uint64 {
	if n < 0 {
		return 0
	}
	return uint64(n)
}

func equal(n int64) int8 {
	if n == 7 {
		return int8(n)
	}
	return 0
}

func notEqualElse(n int64) int8 {
	if n != 7 {
		return 0
	}
	return int8(n)
}

func lengths(items []string, text string) (uint, uint64, uint32) {
	return uint(len(items)), uint64(cap(items)), uint32(len(text) % 1000)
}

func masks(n int64, u uint64) (uint8, int8, uint16, uint32) {
	return uint8(n & 0xff), int8(n & 0x7f), uint16(0xffff & n), uint32(u >> 32)
}

func remainders(u uint64, n int64) (uint8, int8) {
	return uint8(u % 256), int8(n % 100)
}

func clamped(n int64) int32 {
	return int32(max(min(n, math.MaxInt32), math.MinInt32))
}

func parsed(text string) (int32, uint8, error) {
	value, err := strconv.ParseInt(text, 10, 32)
	if err != nil {
		return 0, 0, err
	}
	small, err := strconv.ParseUint(text, 10, 8)
	return int32(value), uint8(small), err
}

func parsedPlatform(text string) (uint, int, error) {
	unsigned, err := strconv.ParseUint(text, 10, strconv.IntSize)
	if err != nil {
		return 0, 0, err
	}
	signed, err := strconv.ParseInt(text, 10, 0)
	return uint(unsigned), int(signed), err
}

func parsedOdd(text string) (int32, error) {
	value, err := strconv.ParseUint(text, 10, 31)
	return int32(value), err
}

func merged(flag bool) int8 {
	n := int64(3)
	if flag {
		n = 100
	}
	return int8(n)
}

func loops(items []int64) {
	for i := 0; i < 100; i++ {
		_ = int8(i)
	}
	for i := range items {
		_ = uint(i)
	}
	for i := 10; i > 0; i-- {
		_ = uint8(i)
	}
}

func offset(n uint64) uint8 {
	return uint8(n&7 + 1)
}

func shifted(n uint32) uint8 {
	return uint8(n >> 24)
}

type wire struct{ exponent int }

func fieldValue(items []wire) []uint8 {
	result := make([]uint8, 0, len(items))
	for _, item := range items {
		if item.exponent < 0 || item.exponent > 18 {
			return nil
		}
		result = append(result, uint8(item.exponent))
	}
	return result
}

func fieldPointer(item *wire) uint8 {
	if item.exponent < 0 || item.exponent > 18 {
		return 0
	}
	return uint8(item.exponent)
}

func increments(c []bool) uint16 {
	size := 0
	if c[0] {
		size += 4
	}
	if c[1] {
		size += 4
	}
	if c[2] {
		size += 4
	}
	if c[3] {
		size += 4
	}
	if c[4] {
		size += 4
	}
	if c[5] {
		size += 4
	}
	if c[6] {
		size += 4
	}
	if c[7] {
		size += 4
	}
	if c[8] {
		size += 4
	}
	if c[9] {
		size += 4
	}
	if c[10] {
		size += 4
	}
	if c[11] {
		size += 4
	}
	if c[12] {
		size += 4
	}
	if c[13] {
		size += 4
	}
	if c[14] {
		size += 4
	}
	if c[15] {
		size += 4
	}
	if c[16] {
		size += 4
	}
	if c[17] {
		size += 4
	}
	if c[18] {
		size += 4
	}
	if c[19] {
		size += 4
	}
	if c[20] {
		size += 4
	}
	if c[21] {
		size += 4
	}
	if c[22] {
		size += 4
	}
	if c[23] {
		size += 4
	}
	if c[24] {
		size += 4
	}
	if c[25] {
		size += 4
	}
	if c[26] {
		size += 4
	}
	if c[27] {
		size += 4
	}
	if c[28] {
		size += 4
	}
	if c[29] {
		size += 4
	}
	if c[30] {
		size += 4
	}
	if c[31] {
		size += 4
	}
	if c[32] {
		size += 4
	}
	if c[33] {
		size += 4
	}
	if c[34] {
		size += 4
	}
	if c[35] {
		size += 4
	}
	if c[36] {
		size += 4
	}
	if c[37] {
		size += 4
	}
	if c[38] {
		size += 4
	}
	if c[39] {
		size += 4
	}
	return uint16(size)
}

func widenedCheck(value uint, small int32) (int64, uint8) {
	if uint64(value) > math.MaxInt64 || int64(small) < 0 || int64(small) > 255 {
		return 0, 0
	}
	return int64(value), uint8(small)
}

func chains(small int8, b byte) (int8, uint8) {
	x := int32(small)
	return int8(x), uint8(int16(b))
}

func moreCounters() {
	for i := 0; i <= 100; i++ {
		_ = int8(i)
	}
	for i := 10; i >= 1; i-- {
		_ = uint8(i)
	}
	for i := 0; i < 50; i = 1 + i {
		_ = int8(i)
	}
}

func leadingOffset(n uint8) uint16 {
	return uint16(1 + int16(n))
}

func single(n int64) int8 {
	return int8(min(n&0x3f))
}

type point struct{ x int64 }

func structValue(p point) int16 {
	if p.x < 0 || p.x > 100 {
		return 0
	}
	return int16(p.x)
}

func jumped(n int64) int8 {
	if n < 0 || n > 9 {
		return 0
	}
	goto done
done:
	return int8(n)
}

func flagged(flag bool) {
	for i := 0; i < 10 && flag; i++ {
		_ = int8(i)
	}
}

func shiftCount(x int64, s int) int64 {
	return x << s
}

func set[P interface{ *int }](p P) {
	*p = 1
}

func nextIndex(n int8) {
	for i := int8(0); i < n; i++ {
		_ = uint8(i + 1)
	}
}

func floats(f float64) (int32, float32) {
	return int32(f), float32(f)
}

func typeParameter[T ~int64](value T) int64 {
	return int64(value)
}
`
	got, _, messages := runAnnotatedRule(
		t,
		"narrowing-integer-conversion",
		map[string]string{"sample.go": input},
	)
	if len(got) != 0 {
		t.Fatalf("narrowing-integer-conversion near misses = %v (%v)", got, messages)
	}
}

func TestNarrowingIntegerConversionMetadata(t *testing.T) {
	t.Parallel()

	if findings, err := rules.NewNarrowingIntegerConversionRule().(rules.SSARule).RunSSA(nil);
		err == nil || findings != nil {
		t.Fatalf("RunSSA(nil) = %#v, %v", findings, err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rule, found := registry.Lookup("narrowing-integer-conversion")
	if !found {
		t.Fatal("narrowing-integer-conversion is not registered")
	}
	metadata := rule.Metadata()
	if metadata.Requirement != rules.RequireSSA ||
		len(metadata.Presets) != 1 ||
		metadata.Presets[0] != rules.PresetRestriction ||
		len(metadata.Examples) != 1 {
		t.Fatalf("narrowing-integer-conversion metadata = %#v", metadata)
	}
}

func TestNarrowingRulesReportRangeFailures(t *testing.T) {
	t.Parallel()

	input := "package sample\n\nfunc run(n int64, f float64) (int32, int) {\n\treturn int32(n), int(f + 0.5)\n}\n"
	fileSet := token.NewFileSet()
	syntax, err := parser.ParseFile(fileSet, "sample.go", input, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	ssaPackage, info, err := ssautil.BuildPackage(
		&types.Config{Importer: importer.Default()},
		fileSet,
		types.NewPackage("example.com/sample", "sample"),
		[]*ast.File{syntax},
		ssa.SanityCheckFunctions,
	)
	if err != nil {
		t.Fatal(err)
	}
	// The source file has another path than the parsed positions, so no
	// node maps to it.
	foreign, err := source.Load("foreign.go", []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	typesContext := rules.NewTypesContext(
		foreign,
		syntax,
		fileSet,
		"example.com/sample",
		ssaPackage.Pkg,
		info,
		false,
		rules.OptionSet{},
		nil,
	)
	function := ssaPackage.Func("run")
	ssaContext := rules.NewSSAContext(
		typesContext,
		ssaPackage.Prog,
		ssaPackage,
		function,
		function.Syntax(),
		nil,
	)
	findings, err := rules.NewNarrowingIntegerConversionRule().(rules.SSARule).RunSSA(
		ssaContext,
	)
	if err == nil || findings != nil {
		t.Fatalf("narrowing-integer-conversion RunSSA = %#v, %v", findings, err)
	}
	failures := 0
	ast.Inspect(
		syntax,
		func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			found, runErr := rules.NewManualHalfRoundingRule().(rules.TypesRule).RunTypes(
				typesContext,
				call,
			)
			if runErr != nil {
				failures++
				if found != nil {
					t.Fatalf(
						"manual-half-rounding findings with error = %#v",
						found,
					)
				}
			}
			return true
		},
	)
	if failures != 1 {
		t.Fatalf("manual-half-rounding range failures = %d", failures)
	}
}
