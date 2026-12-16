package nilability

import "testing"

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
		"len <= 3 proves nothing": {
			`func f() { ` + maybe + `if len(m) <= 3 { m["k"] = 1 } }`,
			[]string{"map-update:may-nil"},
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
