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

func reportedReadAfterMiss(m map[string]*int) {
	if _, ok := m["a"]; !ok {
		_ = *m["a"]
	}
}

func reportedReadOtherKey(m map[string]*int) {
	if _, ok := m["a"]; ok {
		_ = *m["b"]
	}
}

func reportedReadAfterStoredNil() {
	m := map[string]*int{}
	m["a"] = nil
	if _, ok := m["a"]; ok {
		_ = *m["a"]
	}
}

func reportedReadAfterWrite(m map[string]*int, change func()) {
	if _, ok := m["a"]; ok {
		delete(m, "a")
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
			if len(sinks) == 0 {
				t.Errorf("%s reports nothing", name)
			}
		}
	}
	const probes = 6
	if checked != probes {
		t.Errorf("checked %d probes, want %d", checked, probes)
	}
}
