package nilability

import (
	"strings"
	"testing"
)

// lazyMapProbes are lazy initializations of a map entry followed by a read
// of it (divergence N31).
const lazyMapProbes = `
func silentCommaOkLazy(m map[string]map[string]*int) {
	if _, ok := m["a"]; !ok {
		m["a"] = map[string]*int{}
	}
	m["a"]["b"] = new(int)
}

func silentNilCheckLazy(m map[string]*int) {
	if m["a"] == nil {
		x := 1
		m["a"] = &x
	}
	_ = *m["a"]
}

func silentNestedLazy(m map[string]map[string]map[string]*int) {
	if m["a"] == nil {
		m["a"] = make(map[string]map[string]*int)
	}
	if _, ok := m["a"]["b"]; !ok {
		m["a"]["b"] = make(map[string]*int)
	}
	m["a"]["b"]["c"] = new(int)
}

func silentLoopKeyLazy(m map[string]map[string]*int, keys []string) {
	for _, key := range keys {
		if _, ok := m[key]; !ok {
			m[key] = map[string]*int{}
		}
		m[key]["b"] = new(int)
	}
}

func silentNestedLoopLazy(m map[string]map[string]map[string]*int, keys []string) {
	for _, s := range keys {
		if m[s] == nil {
			m[s] = make(map[string]map[string]*int)
		}
		for _, t := range keys {
			if _, ok := m[s][t]; !ok {
				m[s][t] = make(map[string]*int)
			}
			m[s][t]["c"] = new(int)
		}
	}
}

func silentValueOkLazy(m map[string]*int) {
	v, ok := m["a"]
	if !ok {
		m["a"] = new(int)
	}
	_ = v
	_ = *m["a"]
}

func reportedNoStore(m map[string]map[string]*int) {
	if _, ok := m["a"]; !ok {
	}
	m["a"]["b"] = new(int)
}

func reportedStoreOnFoundPath(m map[string]*int) {
	if _, ok := m["a"]; ok {
		m["a"] = new(int)
	}
	_ = *m["a"]
}

func reportedKeyChanged(m map[string]map[string]*int, a, b string) {
	key := a
	if _, ok := m[key]; !ok {
		m[key] = map[string]*int{}
	}
	key = b
	m[key]["b"] = new(int)
}

func reportedStoredMaybeNil(m map[string]*int, cond bool) {
	var v *int
	if cond {
		v = new(int)
	}
	if _, ok := m["a"]; !ok {
		m["a"] = v
	}
	_ = *m["a"]
}

func reportedStoredNil(m map[string]*int) {
	if m["a"] == nil {
		m["a"] = nil
	}
	_ = *m["a"]
}

func reportedOtherKeyStoredBetween(m map[string]*int, k string) {
	if _, ok := m["a"]; !ok {
		m["a"] = new(int)
	}
	m[k] = nil
	_ = *m["a"]
}

func reportedCallBetween(m map[string]*int, change func()) {
	if _, ok := m["a"]; !ok {
		m["a"] = new(int)
	}
	change()
	_ = *m["a"]
}

func reportedOtherMapStore(m, other map[string]*int) {
	if _, ok := m["a"]; !ok {
		other["a"] = new(int)
	}
	_ = *m["a"]
}

func reportedInnerOuterUninitialized(m map[string]map[string]map[string]*int) {
	if _, ok := m["a"]["b"]; !ok {
		m["a"]["b"] = make(map[string]*int)
	}
}
`

func TestLazyMapInitialization(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + lazyMapProbes)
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
				t.Errorf("%s: no finding", name)
			}
		}
	}
	const probes = 15
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}
