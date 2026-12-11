package nilability

import (
	"strings"
	"testing"
)

// TestParamFieldDemands covers a field of a parameter's object that the
// function reads unchecked and unset: its callers must not leave it nil.
func TestParamFieldDemands(t *testing.T) {
	solved, pkg := solveTest(
		t,
		`
type leaf struct{ p *int }

type node struct {
	child *leaf
	next *node
}

func deref(n *node) *int { return n.child.p }

func deep(n *node) *int { return n.next.child.p }

func checked(n *node) *int {
	if n.child == nil {
		return nil
	}
	return n.child.p
}

func setFirst(n *node) *int {
	n.child = &leaf{}
	return n.child.p
}

func init_(n *node) { n.child = &leaf{} }

func afterCall(n *node) *int {
	init_(n)
	return n.child.p
}

func (n *node) method() *int { return n.child.p }

func forward(n *node) *int { return deref(n) }

func forwardField(n *node) *int { return deref(n.next) }

func reportedNilChild() *int { return deref(&node{}) }

func silentSetChild() *int { return deref(&node{child: &leaf{}}) }

func reportedNilNext() *int { return deep(&node{next: &node{}}) }

func silentChecked() *int { return checked(&node{}) }

func silentSetFirst() *int { return setFirst(&node{}) }

func silentAfterCall() *int { return afterCall(&node{}) }

func reportedReceiver() *int {
	n := &node{}
	return n.method()
}

func reportedForwarded() *int { return forward(&node{}) }

func reportedForwardedField() *int { return forwardField(&node{next: &node{}}) }

func silentUnknown(n *node) *int { return deref(n) }
`,
		Config{},
	)
	checkedProbes := 0
	for name := range pkg.Members {
		function := pkg.Func(name)
		if function == nil {
			continue
		}
		sinks := Analyze(function, solved).Sinks()
		switch {
		case strings.HasPrefix(name, "silent"):
			checkedProbes++
			if len(sinks) != 0 {
				t.Errorf("%s: %v", name, sinkLabels(sinks))
			}
		case strings.HasPrefix(name, "reported"):
			checkedProbes++
			if len(sinks) != 1 ||
				sinks[0].Kind != SinkDemandedParam ||
				sinks[0].Field.Len == 0 {
				t.Errorf("%s: %v, want one field demand", name, sinkLabels(sinks))
			}
		}
	}
	if checkedProbes != 10 {
		t.Errorf("checked %d probes, want 10", checkedProbes)
	}
	for _, name := range []string{"checked", "setFirst", "afterCall"} {
		if demands := summaryOf(t, solved, pkg, name).FieldDemands; len(demands) != 0 {
			t.Errorf("%s: field demands %+v", name, demands)
		}
	}
	if demands := summaryOf(t, solved, pkg, "silentUnknown").FieldDemands; len(demands) != 1 {
		t.Errorf("silentUnknown: field demands %+v, want its parameter's child", demands)
	}
}

// TestFieldDemandFacts covers the fact of an exported function with a
// field demand: it encodes and decodes with the demand kept.
func TestFieldDemandFacts(t *testing.T) {
	solved, _ := solveTest(
		t,
		`
type Leaf struct{ P *int }

type Node struct{ Child *Leaf }

func Deref(n *Node) *int { return n.Child.P }
`,
		Config{},
	)
	exports, err := solved.Export()
	if err != nil {
		t.Fatal(err)
	}
	for _, export := range exports {
		if export.Object.Name() != "Deref" {
			continue
		}
		encoded, err := export.Fact.MarshalBinary()
		if err != nil {
			t.Fatal(err)
		}
		var decoded FunctionNilability
		if err := decoded.UnmarshalBinary(encoded); err != nil {
			t.Fatal(err)
		}
		demands := decoded.Summary().FieldDemands
		if len(demands) != 1 ||
			demands[0].Param != 0 ||
			demands[0].Path.Len != 1 ||
			!demands[0].Demands.Has(SinkFieldAddr) {
			t.Errorf("Deref: decoded field demands %+v", demands)
		}
		return
	}
	t.Error("Deref was not exported")
}
