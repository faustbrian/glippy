package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const shadowedVariableInput = `package sample

import "strconv"

var global = 1

func use(...any) {}

func blockShadow(items []int) int {
	total := 0
	for _, item := range items {
		total := item * 2
		use(total)
	}
	return total
}

func ifShadow(value string) int {
	count := len(value)
	if value != "" {
		count, ok := strconv.Atoi(value)
		use(count, ok)
	}
	return count
}

func parameterShadow(limit int) int {
	func() {
		limit := 3
		use(limit)
	}()
	return limit
}

func rangeShadow(index int, items []int) int {
	for index := range items {
		use(index)
	}
	return index
}

func varShadow(name string) string {
	{
		var name = "inner"
		use(name)
	}
	return name
}

func notUsedAfter(items []int) {
	total := 0
	use(total)
	for _, item := range items {
		total := item
		use(total)
	}
}

func differentType(value int) int {
	if value > 0 {
		value := "positive"
		use(value)
	}
	return value
}

func selfCopy(value int) int {
	func() {
		value := value
		use(value)
	}()
	return value
}

func packageShadow() int {
	global := 2
	return global
}

func errorShadow() error {
	var err error
	if true {
		err := error(nil)
		use(err)
	}
	return err
}

func closureParameter(count int) int {
	apply := func(count int) int { return count }
	use(apply)
	return count
}

func blank(value int) int {
	if value > 0 {
		_ = value
	}
	return value
}

func redeclared(value int) (int, error) {
	value, err := 1, error(nil)
	return value, err
}
`

func TestShadowedVariableReportsShadowingDeclarations(t *testing.T) {
	t.Parallel()

	result := runOnePedanticRule(t, "shadowed-variable", shadowedVariableInput)
	assertDiagnosticTexts(
		t,
		shadowedVariableInput,
		result,
		"shadowed-variable",
		"total",
		"count",
		"limit",
		"index",
		"name",
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.MessageKey != "shadowed-variable" ||
			len(diagnostic.Related) != 1 ||
			diagnostic.Related[0].Label != "shadowed declaration" {
			t.Fatalf("shadowed-variable diagnostic = %#v", diagnostic)
		}
	}
	first := result.Files[0].Diagnostics[0]
	if first.Message != `declaration of "total" shadows the declaration at line 10` ||
		shadowedVariableInput[first.Related[0].Range.Start:first.Related[0].Range.End] !=
			"total" ||
		first.Related[0].Range.Start >= first.Range.Start {
		t.Fatalf("shadowed-variable first diagnostic = %#v", first)
	}
}

func TestShadowedVariableRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewShadowedVariableRule().(rules.TypesRule)
	if _, err := rule.RunTypes(nil, &ast.File{}); err == nil {
		t.Fatal("shadowed-variable accepted a missing context")
	}
}
