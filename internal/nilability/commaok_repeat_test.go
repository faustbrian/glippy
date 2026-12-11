package nilability

import (
	"strings"
	"testing"
)

const commaOkRepeatProbes = `
func silentReadAfterOk(m map[string]*int) {
	if _, ok := m["a"]; ok {
		_ = *m["a"]
	}
}

func silentReadAfterOkValue(m map[string]*int) {
	v, ok := m["a"]
	if !ok {
		return
	}
	_ = v
	_ = *m["a"]
}

func silentCheckedBeforeOk(m map[string]*int) bool {
	if m["a"] == nil {
		return false
	}
	_, ok := m["a"]
	_ = *m["a"]
	return ok
}

func silentWrittenBeforeOk(m map[string]*int) bool {
	x := 1
	m["a"] = &x
	_, ok := m["a"]
	_ = *m["a"]
	return ok
}

func silentValueChecked(m map[string]*int) bool {
	v, ok := m["a"]
	if v == nil {
		return ok
	}
	_ = *m["a"]
	return true
}

func reportedReadAfterMiss(m map[string]*int) {
	if _, ok := m["a"]; !ok {
		_ = *m["a"]
	}
}

func reportedReadUncheckedOk(m map[string]*int) bool {
	_, ok := m["a"]
	_ = *m["a"]
	return ok
}

func reportedReadAfterStoredNil() {
	m := map[string]*int{}
	m["a"] = nil
	if _, ok := m["a"]; ok {
		_ = *m["a"]
	}
}

func mapReadOtherKey(m map[string]*int) {
	if _, ok := m["a"]; ok {
		_ = *m["b"]
	}
}

func mapReadAfterDelete(m map[string]*int) {
	if _, ok := m["a"]; ok {
		delete(m, "a")
		_ = *m["a"]
	}
}

func mapReadAfterCall(m map[string]*int, change func()) {
	_, ok := m["a"]
	change()
	if ok {
		_ = *m["a"]
	}
}

func mapReadDiscardedOk(m map[string]*int) {
	v, _ := m["a"]
	_ = v
	_ = *m["a"]
}

func deepKeepsDemand(m map[string]*int, v *int) {
	m["a"] = v
	if _, ok := m["a"]; ok {
		_ = *m["a"]
	}
}
`

func TestPlainReadAfterCommaOk(t *testing.T) {
	pkg := buildTestPackage(t, testPrelude + commaOkRepeatProbes)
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
			if len(sinks) != 1 || sinks[0].Value.OnlyMapRead() {
				t.Errorf(
					"%s: %v, want one finding that is not only a map read",
					name,
					sinkLabels(sinks),
				)
			}
		case strings.HasPrefix(name, "mapRead"):
			// Still a plain map read, which the map-reads option governs.
			checked++
			if len(sinks) != 1 || !sinks[0].Value.OnlyMapRead() {
				t.Errorf("%s: %v, want one plain map read", name, sinkLabels(sinks))
			}
		}
	}
	const probes = 12
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
	// A parameter stored under the key keeps its demand.
	if demands := analyze(pkg.Func("deepKeepsDemand"), testResolver{}).demands[1];
		demands == 0 {
		t.Error("the stored parameter lost its demand")
	}
}
