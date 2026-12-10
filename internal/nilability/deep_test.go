package nilability

import (
	"strings"
	"testing"
)

const deepProbes = `
func reportedIndexWrite(a []*int) {
	a[1] = nil
	_ = *a[0]
}

func reportedSameIndex(a []*int) {
	a[0] = nil
	_ = *a[0]
}

func reportedRange(a []*int) {
	a[1] = nil
	for _, v := range a {
		_ = *v
	}
}

func reportedMapWrite(m map[int]*int) {
	m[1] = nil
	for _, v := range m {
		_ = *v
	}
}

func reportedSend(c chan *int) {
	c <- nil
	_ = *<-c
}

func reportedCommaOkReceive(c chan *int) {
	c <- nil
	v, ok := <-c
	if ok {
		_ = *v
	}
}

type deepHolder struct {
	f []*int
}

func reportedField(s *deepHolder) {
	s.f[1] = nil
	x := 1
	s.f[2] = &x
	_ = *s.f[0]
}

func reportedAppend() {
	a := []*int{new(int)}
	a = append(a, nil)
	_ = *a[1]
}

func reportedLoopCarried(a []*int, n int) {
	for i := range n {
		_ = *a[0]
		if i == 3 {
			a[1] = nil
		}
	}
}

func reportedArrayIndex(a [2]*int) {
	a[1] = nil
	_ = *a[0]
}

func silentNoWrite(a []*int) {
	_ = *a[0]
}

func silentWriteAfter(a []*int) {
	_ = *a[0]
	a[1] = nil
}

func silentClearing(a []*int) {
	item := a[len(a)-1]
	a[len(a)-1] = nil
	_ = *item
	_ = *a[0]
}

func silentClearingIndex(a []*int, n int) {
	item := a[n-1]
	a[n-1] = nil
	_ = *item
	_ = *a[0]
}

func reportedNotClearing(a []*int, n int) {
	_ = a[n]
	a[n-1] = nil
	_ = *a[0]
}

func silentCheckedElement(a []*int) {
	a[1] = nil
	if a[0] != nil {
		_ = *a[0]
	}
}

func silentCheckedAcrossCall(a []*int, f func()) {
	a[1] = nil
	if a[0] != nil {
		f()
		_ = *a[0]
	}
}

func silentOverwritten(a []*int) {
	a[0] = nil
	x := 1
	a[0] = &x
	_ = *a[0]
}

func silentOtherCollection(a, b []*int) {
	a[1] = nil
	_ = *b[0]
}

func silentOtherField(s *deepHolder, t *deepHolder) {
	s.f[1] = nil
	_ = *t.f[0]
}

func silentParameterValue(a []*int, p *int) {
	a[1] = p
	_ = *a[0]
}
`

func TestDeepNilability(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + deepProbes)
	checked := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, testResolver{}).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checked++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checked++
			if len(sinks) == 0 {
				t.Errorf("%s reports nothing", name)
			}
		}
	}
	const probes = 21
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}

// A parameter stored into an element does not make reads of other
// elements demand it non-nil.
func TestDeepNilabilityParameterValue(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + deepProbes)
	if demands := analyze(pkg.Func("silentParameterValue"), testResolver{}).demands[1];
		demands != 0 {
		t.Errorf("parameter p demands %v", demands)
	}
}
