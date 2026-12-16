package nilability

import (
	"go/constant"
	"testing"

	"golang.org/x/tools/go/ssa"
)

// TestFlowPositiveLengthProvesNonNil covers comparisons of len with a
// constant: a branch where the length must be above zero proves the
// operand is not nil, since a nil map or channel has length zero, and a
// branch where it may be zero proves nothing (DEVELOP-7794).
func TestFlowPositiveLengthProvesNonNil(t *testing.T) {
	const maybe = `var m map[string]int; if c { m = map[string]int{} }; `
	cases := map[string]struct {
		body string
		want []string
	}{
		"len == 0 returns": {
			`func f() { ` + maybe + `if len(m) == 0 { return }; m["k"] = 1 }`,
			nil,
		},
		"len > 0 guards": {`func f() { ` + maybe + `if len(m) > 0 { m["k"] = 1 } }`, nil},
		"len != 0 guards": {`func f() { ` + maybe + `if len(m) != 0 { m["k"] = 1 } }`, nil},
		"0 < len guards": {`func f() { ` + maybe + `if 0 < len(m) { m["k"] = 1 } }`, nil},
		"len >= 1 guards": {`func f() { ` + maybe + `if len(m) >= 1 { m["k"] = 1 } }`, nil},
		"len < 1 returns": {
			`func f() { ` + maybe + `if len(m) < 1 { return }; m["k"] = 1 }`,
			nil,
		},
		"len == 2 guards": {`func f() { ` + maybe + `if len(m) == 2 { m["k"] = 1 } }`, nil},
		"len == 0 branch": {
			`func f() { ` + maybe + `if len(m) == 0 { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"len >= 0 proves nothing": {
			`func f() { ` + maybe + `if len(m) >= 0 { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"interface comparison proves nothing": {
			`func f() { ` + maybe + `if any(int64(0)) != any(len(m)) { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"len <= 3 proves nothing": {
			`func f() { ` + maybe + `if len(m) <= 3 { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"1 <= len guards": {`func f() { ` + maybe + `if 1 <= len(m) { m["k"] = 1 } }`, nil},
		"len <= 0 returns": {
			`func f() { ` + maybe + `if len(m) <= 0 { return }; m["k"] = 1 }`,
			nil,
		},
		"channel len > 0 guards": {
			`func f() { var ch chan int; if c { ch = make(chan int, 1) }; if len(ch) > 0 { close(ch) } }`,
			nil,
		},
		"len != 1 proves nothing": {
			`func f() { ` + maybe + `if len(m) != 1 { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"len > -1 proves nothing": {
			`func f() { ` + maybe + `if len(m) > -1 { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"3 >= len proves nothing": {
			`func f() { ` + maybe + `if 3 >= len(m) { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"0 > len proves nothing": {
			`func f() { ` + maybe + `if 0 > len(m) { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
		},
		"past len > 0 returning": {
			`func f() { ` + maybe + `if len(m) > 0 { return }; m["k"] = 1 }`,
			[]string{"map-update:may-nil"},
		},
		"past len != 0 returning": {
			`func f() { ` + maybe + `if len(m) != 0 { return }; m["k"] = 1 }`,
			[]string{"map-update:may-nil"},
		},
		"channel len == 0 branch": {
			`func f() { var ch chan int; if c { ch = make(chan int, 1) }; if len(ch) == 0 { close(ch) } }`,
			[]string{"close:may-nil"},
		},
		"unguarded": {
			`func f() { ` + maybe + `m["k"] = 1 }`,
			[]string{"map-update:may-nil"},
		},
	}
	for name, test := range cases {
		t.Run(
			name,
			func(t *testing.T) {
				sinks, _ := analyzeTest(t, test.body)
				expectSinks(t, sinks, test.want...)
			},
		)
	}
}

// TestSummaryLengthHelperConditions checks that a helper returning a
// positive-length comparison infers that its operand is not nil, so its
// callers stay silent behind it (DEVELOP-7794).
func TestSummaryLengthHelperConditions(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`func has(m map[string]int) bool { return len(m) > 0 }
func empty(m map[string]int) bool { return len(m) == 0 }
func f() {
	var m map[string]int
	if c { m = map[string]int{} }
	if has(m) { m["has"] = 1 }
	if !empty(m) { m["empty"] = 1 }
	if empty(m) { m["unguarded"] = 1 }
}`,
		Config{},
	)
	sinks := solved.Function(pkg.Func("f")).Sinks()
	if len(sinks) != 1 || sinks[0].Kind != SinkMapUpdate || sinks[0].Value.State != MayNil {
		t.Fatalf("sinks = %+v, want only the write behind empty(m)", sinks)
	}
	update, isUpdate := sinks[0].Instr.(*ssa.MapUpdate)
	key, isConst := update.Key.(*ssa.Const)
	if !isUpdate || !isConst || constant.StringVal(key.Value) != "unguarded" {
		t.Errorf("sink = %v, want the write behind empty(m)", sinks[0].Instr)
	}
}
