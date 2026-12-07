package rulecatalog_test

import (
	"go/ast"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

// branchesSharingCodeInput adapts clippy's branches_sharing_code fixtures to
// Go if/else statements and adds the cases where moving the shared code out
// would change what the program does.
const branchesSharingCodeInput = `package sample

type state struct{ ready bool }

func log(string) {}

func a() {}

func b() {}

func use(int) {}

func load() int { return 0 }

func ready() bool { return true }

func leading(ok bool) {
	if ok {
		log("start")
		a()
	} else {
		log("start")
		b()
	}
}

func leadingRun(ok bool, n int) {
	if ok && n > 0 {
		log("start")
		use(n)
		a()
	} else {
		log("start")
		use(n)
		b()
	}
}

func trailing(ok bool, total int) int {
	if ok {
		a()
		total++
	} else {
		b()
		total++
	}
	return total
}

func trailingReturn(ok bool, n int) int {
	if v := load(); v > n {
		a()
		return n
	} else {
		b()
		return n
	}
}

func trailingAfterCall() {
	if ready() {
		a()
		log("done")
	} else {
		b()
		log("done")
	}
}

func both(ok bool) {
	if ok {
		log("start")
		a()
		log("done")
	} else {
		log("start")
		b()
		log("done")
	}
}

func wholeElse(ok bool) {
	if ok {
		a()
		log("done")
	} else {
		log("done")
	}
}

func identical(ok bool) {
	if ok {
		a()
	} else {
		a()
	}
}

func chain(ok, other bool) {
	if ok {
		log("x")
		a()
	} else if other {
		log("x")
		b()
	}
}

func noElse(ok bool) {
	if ok {
		log("x")
	}
}

func writesCondition(n int) {
	if n > 0 {
		n--
		a()
	} else {
		n--
		b()
	}
}

func callInCondition() {
	if ready() {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

func fieldCondition(s *state) {
	if s.ready {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

func initStatement() {
	if v := load(); v > 0 {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

func declaration(ok bool) {
	if ok {
		v := load()
		use(v)
	} else {
		v := load()
		use(v + 1)
	}
}

func branchLocal(ok bool) {
	if ok {
		v := 1
		use(v)
	} else {
		v := 2
		use(v)
	}
}

func branchLocalFirst(ok bool, n int) {
	if ok {
		v := 1
		use(v + n)
	} else {
		v := 2
		use(v + n)
	}
}

func commented(ok bool) {
	if ok {
		a()
		log("done") // first
	} else {
		b()
		log("done")
	}
}

func leadingReturn(ok bool) int {
	if ok {
		return 1
		a()
	} else {
		return 1
		b()
	}
	return 0
}

func notCondition(ok bool) {
	if !ok {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

const limit = 1.5

func constantCondition(n int, name string) {
	if float64(n) > limit && len(name) > 0 && true {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

func leadingWrites(ok bool, items []int, s *state) int {
	total := 0
	if ok {
		total = 1
		for index, item := range items {
			use(index + item)
		}
		s.ready = true
		a()
	} else {
		total = 1
		for index, item := range items {
			use(index + item)
		}
		s.ready = true
		b()
	}
	return total
}

func pointerCondition(p *int) {
	if p != nil {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

var enabled bool

func packageCondition() {
	if enabled {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

func functionCondition() {
	if ready != nil {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

func addressCondition(n int) {
	p := &n
	use(*p)
	if n > 0 {
		log("x")
		a()
	} else {
		log("x")
		b()
	}
}

type counter int

func (c *counter) inc() {
	*c++
}

func methodCondition(c counter) {
	if c > 0 {
		c.inc()
		a()
	} else {
		c.inc()
		b()
	}
}

func trailingDeclaration(ok bool) {
	if ok {
		a()
		var _ = load()
	} else {
		b()
		var _ = load()
	}
}
`

func TestBranchesSharingCodeReportsSharedStatements(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "branches-sharing-code", branchesSharingCodeInput)
	type expectation struct {
		key, primary string
	}
	want := []expectation{
		{"branches-share-leading-code", "log(\"start\")"},
		{"branches-share-leading-code", "log(\"start\")\n\t\tuse(n)"},
		{"branches-share-trailing-code", "total++"},
		{"branches-share-trailing-code", "return n"},
		{"branches-share-trailing-code", "log(\"done\")"},
		{"branches-share-leading-code", "log(\"start\")"},
		{"branches-share-trailing-code", "log(\"done\")"},
		{"branches-share-trailing-code", "log(\"done\")"},
		{"branches-share-leading-code", "log(\"x\")"},
		{"branches-share-leading-code", "log(\"x\")"},
		{
			"branches-share-leading-code",
			"total = 1\n\t\tfor index, item := range items {\n\t\t\tuse(index + item)\n\t\t}\n\t\ts.ready = true",
		},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("branches-sharing-code diagnostics = %#v", diagnostics)
	}
	searchFrom := 0
	for index, diagnostic := range diagnostics {
		reported := branchesSharingCodeInput[diagnostic.Range.Start:diagnostic.Range.End]
		if diagnostic.Range.Start < searchFrom ||
			diagnostic.RuleID != "branches-sharing-code" ||
			diagnostic.MessageKey != want[index].key ||
			reported != want[index].primary ||
			len(diagnostic.Related) != 1 ||
			len(diagnostic.Fixes) != 0 {
			t.Fatalf(
				"branches-sharing-code diagnostic[%d] = %q %#v",
				index,
				reported,
				diagnostic,
			)
		}
		related := diagnostic.Related[0]
		if branchesSharingCodeInput[related.Range.Start:related.Range.End] != reported ||
			related.Range.Start <= diagnostic.Range.End ||
			related.Label != "same code in the else branch" {
			t.Fatalf("branches-sharing-code related[%d] = %#v", index, related)
		}
		place := "start"
		if strings.HasSuffix(diagnostic.MessageKey, "trailing-code") {
			place = "end"
		}
		if diagnostic.Message !=
			"both branches of this if " + place + " with the same code" ||
			diagnostic.Label != "also at the " + place + " of the else branch" {
			t.Fatalf("branches-sharing-code message[%d] = %#v", index, diagnostic)
		}
		searchFrom = diagnostic.Range.Start
	}
}

func TestBranchesSharingCodeRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewBranchesSharingCodeRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.IfStmt{}); err == nil {
		t.Fatal("branches-sharing-code accepted a missing context")
	}
}
