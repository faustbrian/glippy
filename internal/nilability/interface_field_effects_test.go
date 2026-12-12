package nilability

import "testing"

// TestInterfaceFieldEffects checks that a field effect of a method called
// through an interface the resolver devirtualizes names the method in its
// origin (DEVELOP-7337).
func TestInterfaceFieldEffects(t *testing.T) {
	body := `
type leaf struct{ p *int }

type node struct{ child *leaf }

type clearer interface{ clear(n *node) }

type wiper struct{}

func (wiper) clear(n *node) { n.child = nil }

func reportedNamedMethodEffect() *int {
	var c clearer = wiper{}
	n := &node{child: &leaf{}}
	c.clear(n)
	return n.child.p
}
`
	solved, pkg := solveTest(t, body, Config{})
	for name, method := range map[string]string{"reportedNamedMethodEffect": "clear"} {
		function := pkg.Func(name)
		if function == nil {
			t.Fatalf("no function %s", name)
		}
		sinks := solved.Function(function).Sinks()
		if len(sinks) == 0 {
			t.Errorf("%s reports nothing", name)
			continue
		}
		if method == "" {
			continue
		}
		named := false
		for _, origin := range sinks[0].Value.Origins {
			if origin.Callee != nil && origin.Callee.Name() == method {
				named = true
			}
		}
		if !named {
			t.Errorf(
				"%s origins %v do not name %s",
				name,
				sinks[0].Value.Origins,
				method,
			)
		}
	}
}

// TestWithoutReceiverEffectResults checks that a devirtualized call's
// field effect whose value comes from the receiver is unknown, as such a
// result is: the caller's receiver is the interface, not the method's.
func TestWithoutReceiverEffectResults(t *testing.T) {
	receiver, _ := paramBit(-1)
	first, _ := paramBit(0)
	summary := Summary{
		Results: []Result{{State: ResultFromParams, Params: receiver}},
		FieldEffects: []FieldEffect{
			{Param: 0, Result: Result{State: ResultFromParams, Params: receiver}},
			{
				Param: 0,
				Path: FieldPath{Len: 1},
				Result: Result{State: ResultFromParams, Params: first},
			},
		},
	}
	got := withoutReceiver(summary)
	if got.Results[0].State != ResultUnknown {
		t.Errorf("result = %+v, want unknown", got.Results[0])
	}
	if got.FieldEffects[0].Result.State != ResultUnknown {
		t.Errorf("receiver-sourced effect = %+v, want unknown", got.FieldEffects[0].Result)
	}
	if got.FieldEffects[1].Result != summary.FieldEffects[1].Result {
		t.Errorf("parameter-sourced effect = %+v, want it kept", got.FieldEffects[1].Result)
	}
	if summary.FieldEffects[0].Result.State != ResultFromParams {
		t.Error("withoutReceiver changed the summary it was given")
	}
}
