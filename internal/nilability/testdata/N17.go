// N17: a map read that repeats an earlier read of, or write to, the same map
// with an equal key takes its state, when nothing that could change the map
// runs between them.
package p

type T struct{ f int }

var key = "global"

func silentCheckedConstant(m map[string]*T) int {
	if m["a"] == nil {
		return 0
	}
	return m["a"].f
}

func silentCheckedVariable(m map[string]*T, k string) int {
	if m[k] != nil {
		return m[k].f
	}
	return 0
}

func silentCheckedGlobal(m map[string]*T) int {
	if m[key] == nil {
		return 0
	}
	return m[key].f
}

func silentWritten(m map[string]*T) int {
	m["b"] = &T{}
	return m["b"].f
}

func reportedWrittenNil(m map[string]*T) int {
	m["c"] = nil
	return m["c"].f
}

func reportedOtherKey(m map[string]*T) int {
	if m["d"] == nil {
		return 0
	}
	return m["e"].f
}

func reportedCallBetween(m map[string]*T, change func()) int {
	if m["f"] == nil {
		return 0
	}
	change()
	return m["f"].f
}

func reportedFloatVariable(m map[float64]*T, k float64) int {
	if m[k] == nil {
		return 0
	}
	return m[k].f
}

func reportedInLoop(m map[string]*T, keys []string) int {
	total := 0
	if m["g"] == nil {
		return 0
	}
	for range keys {
		total += m["g"].f
		m["g"] = nil
	}
	return total
}

func reportedGlobalChangedBeforeCheck(m map[string]*T) int {
	k := key
	key = "other"
	if m[k] == nil {
		return 0
	}
	return m[key].f
}

func reportedGlobalLoadedEarlierForRead(m map[string]*T) int {
	k := key
	key = "other"
	if m[key] == nil {
		return 0
	}
	return m[k].f
}

func reportedGlobalChangedAfterLoad(m map[string]*T) int {
	k := key
	if m[key] == nil {
		return 0
	}
	key = k + "x"
	return m[key].f
}

func silentLoopGuard(m map[string]*T, keys []string) int {
	total := 0
	for _, k := range keys {
		if m[k] == nil {
			continue
		}
		println(m[k].f)
	}
	return total
}
