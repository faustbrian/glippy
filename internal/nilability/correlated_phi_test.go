package nilability

import "testing"

// TestCorrelatedPhiEdges checks Phis whose every edge is checked once the
// bools observed where they are used are carried back onto their edges,
// and values that may still be nil on some edge.
func TestCorrelatedPhiEdges(t *testing.T) {
	cases := []struct {
		name, body string
		want []string
	}{
		{
			// v is the first read, checked by ok1, or the second, already
			// checked by ok2 (NilAway's testCheckOnlyInRightThenLeftSeries).
			"a read checked before a merge and one checked after it",
			`var dummy, dummy2 bool
func f(m map[int]*T) int {
	v := &T{}
	var ok1, ok2 bool
	if dummy {
		v, ok1 = m[0]
	}
	if dummy2 {
		v, ok2 = m[0]
		if !ok2 {
			return 0
		}
	}
	if !ok1 {
		return 0
	}
	return v.f
}`,
			nil,
		},
		{
			"the second read is not checked",
			`var dummy, dummy2 bool
func f(m map[int]*T) int {
	v := &T{}
	var ok1, ok2 bool
	if dummy {
		v, ok1 = m[0]
	}
	if dummy2 {
		v, ok2 = m[0]
	}
	println(ok2)
	if !ok1 {
		return 0
	}
	return v.f
}`,
			[]string{field + ":may-nil"},
		},
		{
			"the first read is never checked",
			`var dummy, dummy2 bool
func f(m map[int]*T) int {
	v := &T{}
	var ok1, ok2 bool
	if dummy {
		v, ok1 = m[0]
	}
	if dummy2 {
		v, ok2 = m[0]
		if !ok2 {
			return 0
		}
	}
	println(ok1)
	return v.f
}`,
			[]string{field + ":may-nil"},
		},
		{
			"checking one read's ok leaves another read merged in",
			`func f(m map[int]*T) int { v, ok1 := m[0]; w, ok2 := m[1]; x := v; if c { x = w }; println(ok2); if ok1 { return x.f }; return 0 }`,
			[]string{field + ":nil-with-error"},
		},
		{
			"a flag that starts true brings nil on its first iteration",
			`func f(m map[int]*T, n int) int { var p *T; ok := true; s := 0; for i := 0; i < n; i++ { if ok { s += p.f }; p, ok = m[i] }; return s }`,
			[]string{field + ":may-nil"},
		},
		{
			"an ok not reassigned with its value in a loop",
			`func f(m map[int]*T, n int) int { v, ok := m[0]; s := 0; for i := 0; i < n; i++ { if ok { s += v.f }; v = m[i] }; return s }`,
			[]string{field + ":may-nil"},
		},
		{
			// The merge after the switch has more edges than the correlated
			// join takes, so the plain join answers and reports although
			// every case checked its read and the first read is checked.
			"a Phi of more edges than the correlated join takes",
			`var d1 bool
func f(m map[int]*T, k int) int {
	v := &T{}
	var ok1, ok bool
	if d1 {
		v, ok1 = m[100]
	}
	switch k {
	case 0:
		v, ok = m[0]
		if !ok {
			return 0
		}
	case 1:
		v, ok = m[1]
		if !ok {
			return 0
		}
	case 2:
		v, ok = m[2]
		if !ok {
			return 0
		}
	case 3:
		v, ok = m[3]
		if !ok {
			return 0
		}
	case 4:
		v, ok = m[4]
		if !ok {
			return 0
		}
	case 5:
		v, ok = m[5]
		if !ok {
			return 0
		}
	case 6:
		v, ok = m[6]
		if !ok {
			return 0
		}
	case 7:
		v, ok = m[7]
		if !ok {
			return 0
		}
	case 8:
		v, ok = m[8]
		if !ok {
			return 0
		}
	case 9:
		v, ok = m[9]
		if !ok {
			return 0
		}
	case 10:
		v, ok = m[10]
		if !ok {
			return 0
		}
	case 11:
		v, ok = m[11]
		if !ok {
			return 0
		}
	case 12:
		v, ok = m[12]
		if !ok {
			return 0
		}
	case 13:
		v, ok = m[13]
		if !ok {
			return 0
		}
	case 14:
		v, ok = m[14]
		if !ok {
			return 0
		}
	case 15:
		v, ok = m[15]
		if !ok {
			return 0
		}
	case 16:
		v, ok = m[16]
		if !ok {
			return 0
		}
	}
	if !ok1 {
		return 0
	}
	return v.f
}`,
			[]string{field + ":may-nil"},
		},
		{
			// The first read is four merges behind the check of its ok, past
			// the depth the correlated join looks through, so the plain
			// join answers and reports although the value is checked.
			"merges deeper than the correlated join looks",
			`var d1, d2, d3, d4, d5 bool
func f(m map[int]*T) int {
	v := &T{}
	var ok1, ok bool
	if d1 {
		v, ok1 = m[1]
	}
	if d2 {
		v, ok = m[2]
		if !ok {
			return 0
		}
	}
	if d3 {
		v, ok = m[3]
		if !ok {
			return 0
		}
	}
	if d4 {
		v, ok = m[4]
		if !ok {
			return 0
		}
	}
	if d5 {
		v, ok = m[5]
		if !ok {
			return 0
		}
	}
	if !ok1 {
		return 0
	}
	return v.f
}`,
			[]string{field + ":may-nil"},
		},
		{
			"a flag set true beside a nil",
			`func f(m map[int]*T) int { var v *T; ok := true; if c { v, ok = m[0] }; if ok { return v.f }; return 0 }`,
			[]string{field + ":may-nil"},
		},
	}
	for _, test := range cases {
		t.Run(
			test.name,
			func(t *testing.T) {
				sinks, _ := analyzeTest(t, test.body)
				expectSinks(t, sinks, test.want...)
			},
		)
	}
}
