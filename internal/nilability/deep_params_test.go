package nilability

import (
	"go/types"
	"strings"
	"testing"

	"golang.org/x/tools/go/ssa"
)

const deepParamProbes = `
func deepUseAll(s []*int) {
	for _, v := range s {
		_ = *v
	}
}

func deepUseChecked(s []*int) {
	for _, v := range s {
		if v != nil {
			_ = *v
		}
	}
}

func deepUseVariadic(s ...*int) {
	for _, v := range s {
		_ = *v
	}
}

func deepPassOn(s []*int) {
	deepUseAll(s)
}

func deepMapGet(m map[int]*int) {
	if v, ok := m[0]; ok {
		_ = *v
	}
}

func deepMapRepeat(m map[int]*int) {
	if _, ok := m[0]; ok {
		_ = *m[0]
	}
}

func deepMapGetChecked(m map[int]*int) {
	if v, ok := m[0]; ok && v != nil {
		_ = *v
	}
}

func deepMapWrittenFirst(m map[int]*int) {
	m[1] = new(int)
	if v, ok := m[0]; ok {
		_ = *v
	}
}

func deepMapValidated(m map[int]*int) {
	if v, ok := m[1]; ok && v == nil {
		return
	}
	if v, ok := m[0]; ok {
		_ = *v
	}
}

func deepMapValidatedPlain(m map[int]*int) {
	if m[1] == nil {
		return
	}
	if v, ok := m[0]; ok {
		_ = *v
	}
}

func copyElement(i int, o []*int) []*int {
	s := make([]*int, 1)
	s[i] = o[i]
	return s
}

func copiedNilElementDereferenced() int {
	o := make([]*int, 1)
	o[0] = nil
	return *copyElement(0, o)[0]
}

func copiedElementSafe() int {
	o := make([]*int, 1)
	o[0] = new(int)
	return *copyElement(0, o)[0]
}

func wrapCopy(o []*int) []*int {
	return copyElement(0, o)
}

func wrappedNilElementDereferenced() int {
	o := make([]*int, 1)
	o[0] = nil
	return *wrapCopy(o)[0]
}

func useCopy(o []*int) int {
	return *copyElement(0, o)[0]
}

func copyDefault(i int, o []*int) []*int {
	s := make([]*int, 1)
	s[i] = o[i]
	if s[i] == nil {
		s[i] = new(int)
	}
	return s
}

func defaultedNilElement() int {
	o := make([]*int, 1)
	o[0] = nil
	return *copyDefault(0, o)[0]
}

func checkedCopy(o []*int) int {
	r := copyElement(0, o)
	for _, v := range r {
		if v == nil {
			return 0
		}
	}
	return *r[0]
}

func copyChecked(i int, o []*int) []*int {
	s := make([]*int, 1)
	if o[i] != nil {
		s[i] = o[i]
	}
	return s
}

func reportedElementsPassed() {
	s := make([]*int, 1)
	s[0] = nil
	deepUseAll(s)
}

func reportedElementsPassedOn() {
	s := make([]*int, 1)
	s[0] = nil
	deepPassOn(s)
}

func reportedVariadicNil() {
	deepUseVariadic(nil)
}

func silentElementsSet(x *int) {
	s := make([]*int, 1)
	s[0] = x
	deepUseAll(s)
}

func silentElementsChecked() {
	s := make([]*int, 1)
	s[0] = nil
	deepUseChecked(s)
}

func silentElementsUnknown(s []*int) {
	deepUseAll(s)
}

func reportedMapCommaOk() {
	m := map[int]*int{}
	m[0] = nil
	deepMapGet(m)
}

type deepErr struct{}

func (deepErr) Error() string { return "" }

var deepCond bool

func deepLoad() (*int, error) {
	if deepCond {
		return nil, deepErr{}
	}
	x := 1
	return &x, nil
}

func deepFirstError(errs []error) (*int, error) {
	if len(errs) > 0 {
		return nil, errs[0]
	}
	x := 1
	return &x, nil
}

func silentFirstErrorChecked(errs []error) {
	v, err := deepFirstError(errs)
	if err != nil {
		return
	}
	_ = *v
}

func silentPhiElementOrResult(s []*int) error {
	var v *int
	var err error
	if len(s) > 0 {
		v = s[0]
	} else {
		v, err = deepLoad()
	}
	if err != nil {
		return err
	}
	_ = *v
	return nil
}

func deepCompact(items []*int) {
	n := 0
	for _, it := range items {
		if it != nil {
			items[n] = it
			n++
		}
	}
	for _, it := range items[:n] {
		_ = *it
	}
}

func deepStorePassed(p *int) {
	s := make([]*int, 1)
	s[0] = p
	deepUseAll(s)
}

type deepBox struct{}

func (b deepBox) use(s []*int) {
	_ = *s[0]
}

func (b deepBoxes) first() {
	_ = *b[0]
}

type deepBoxes []*int

func deepRangeMap(m map[int]*int) {
	for _, v := range m {
		_ = *v
	}
}

func deepReceive(c chan *int) {
	_ = *<-c
}

func deepRegister(hs ...*int) bool {
	for _, h := range hs {
		if h == nil {
			return false
		}
	}
	for _, h := range hs {
		_ = *h
	}
	return true
}

func deepContains(items []*int) {
	for _, it := range items {
		if it == nil {
			return
		}
	}
	_ = *items[0]
}

func silentValidatedVariadic() {
	x := 1
	deepRegister(&x, nil)
}

func silentValidatedSlice() {
	s := make([]*int, 1)
	s[0] = nil
	deepContains(s)
}
`

func TestDeepParameterElements(t *testing.T) {
	solved, pkg := solveTest(t, deepParamProbes, Config{})
	demands := func(name string) Demands {
		summary, _ := solved.Summary(pkg.Func(name).Object().(*types.Func))
		return summary.Param(0).Demands
	}
	for _, name := range []string{"deepUseAll", "deepUseVariadic", "deepPassOn"} {
		if !demands(name).Has(SinkElements) {
			t.Errorf("%s does not demand its parameter's elements", name)
		}
	}
	for _, name := range []string{"deepRangeMap", "deepReceive"} {
		if !demands(name).Has(SinkElements) {
			t.Errorf("%s does not demand its parameter's elements", name)
		}
	}
	boxes := pkg.Pkg.Scope().Lookup("deepBoxes").Type().(*types.Named)
	for index := range boxes.NumMethods() {
		method := boxes.Method(index)
		if method.Name() != "first" {
			continue
		}
		summary, _ := solved.Summary(method)
		if !summary.Receiver.Demands.Has(SinkElements) {
			t.Errorf(
				"a method does not demand its receiver's elements: %v",
				summary.Receiver.Demands,
			)
		}
	}
	// A pointer stored into a passed collection never gets an element
	// demand of its own.
	stored := demands("deepStorePassed")
	if stored.Has(SinkElements) {
		t.Errorf("a pointer stored into a passed collection demands %v", stored)
	}
	first, _ := solved.Summary(pkg.Func("deepFirstError").Object().(*types.Func))
	if first.Results[0].State != ResultNilWithError {
		t.Errorf("an element error does not guard the result: %+v", first.Results[0])
	}
	fact, err := NewFact(solvedSummary(t, solved, pkg, "deepUseAll"))
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := fact.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var decoded FunctionNilability
	if err := decoded.UnmarshalBinary(encoded); err != nil {
		t.Fatal(err)
	}
	// Writing into the map demands the map itself, not its elements.
	if demands("deepMapWrittenFirst").Has(SinkElements) {
		t.Error("deepMapWrittenFirst: an element demand after its own write")
	}
	// A comma-ok read's value still holds what the caller's map held.
	for _, name := range []string{"deepMapGet", "deepMapRepeat"} {
		if !demands(name).Has(SinkElements) {
			t.Errorf(
				"%s: a comma-ok read of a parameter map gives no element demand",
				name,
			)
		}
	}
	if !decoded.Summary().Param(0).Demands.Has(SinkElements) {
		t.Error("an element demand does not survive a fact's encoding")
	}
	for _, name := range
		[]string{
			"deepUseChecked",
			"deepCompact",
			"deepContains",
			"deepMapGetChecked",
			"deepMapValidated",
			"deepMapValidatedPlain",
		} {
		if demands(name) != 0 {
			t.Errorf("%s demands %v", name, demands(name))
		}
	}
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := solved.Function(function).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) != 1 || sinks[0].Kind != SinkElements {
				t.Errorf(
					"%s: %v, want one passed-elements finding",
					name,
					sinkLabels(sinks),
				)
			}
		}
	}
	const probes = 11
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
	// A result's elements copied from a parameter's elements are nil where
	// the caller's are.
	if sinks := solved.Function(pkg.Func("copiedNilElementDereferenced")).Sinks();
		len(sinks) != 1 || sinks[0].Kind != SinkLoad {
		t.Errorf(
			"copiedNilElementDereferenced: %v, want one dereference",
			sinkLabels(sinks),
		)
	}
	for _, name := range []string{"copiedElementSafe", "defaultedNilElement"} {
		if sinks := solved.Function(pkg.Func(name)).Sinks(); len(sinks) != 0 {
			t.Errorf("%s: %v", name, sinkLabels(sinks))
		}
	}
	// Through a function that passes its parameter on, too.
	if sinks := solved.Function(pkg.Func("wrappedNilElementDereferenced")).Sinks();
		len(sinks) != 1 || sinks[0].Kind != SinkLoad {
		t.Errorf(
			"wrappedNilElementDereferenced: %v, want one dereference",
			sinkLabels(sinks),
		)
	}
	if demands("checkedCopy").Has(SinkElements) {
		t.Error("checkedCopy: a demand although it checks the result's elements")
	}
	if !demands("useCopy").Has(SinkElements) {
		t.Error("useCopy: a parameter whose elements a result carries gets no demand")
	}
	elementEntry := func(name string) (Result, bool) {
		summary := summaryOf(t, solved, pkg, name)
		if len(summary.Shapes) == 0 {
			return Result{}, false
		}
		return summary.Shapes[0].entry(elementPath)
	}
	if entry, found := elementEntry("copyElement");
		!found || entry.State != ResultFromParams || entry.ElementParams != 0b100 {
		t.Errorf("copyElement element entry = %+v, %v", entry, found)
	}
	for _, name := range []string{"copyChecked", "copyDefault"} {
		if entry, found := elementEntry(name); found {
			t.Errorf("%s element entry = %+v, want none", name, entry)
		}
	}
}

func solvedSummary(t *testing.T, solved *Package, pkg *ssa.Package, name string) Summary {
	t.Helper()
	summary, found := solved.Summary(pkg.Func(name).Object().(*types.Func))
	if !found {
		t.Fatalf("%s has no summary", name)
	}
	return summary
}

// A model or contract that declares a parameter non-nil keeps the
// parameter's inferred element demand.
func TestDeclaredParameterKeepsElementDemand(t *testing.T) {
	declared := func(function *types.Func) (Declared, bool) {
		if function.Name() != "deepUseAll" {
			return Declared{}, false
		}
		return Declared{
			Params: map[int]Param{0: {Demands: Demands(0).With(SinkDemandedParam)}},
		}, true
	}
	solved, pkg := solveTest(t, deepParamProbes, Config{Declared: declared})
	demands := solvedSummary(t, solved, pkg, "deepUseAll").Param(0).Demands
	if !demands.Has(SinkElements) || !demands.Has(SinkDemandedParam) {
		t.Errorf("a declared parameter demands %v", demands)
	}
}
