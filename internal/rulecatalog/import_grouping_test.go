package rulecatalog_test

import (
	"go/ast"
	"testing"

	"github.com/faustbrian/glippy/internal/rules"
)

const importGroupingInput = `package sample

import (
	"fmt"
	"example.com/project/sub"
	"strings"
)

var _ = fmt.Sprint(sub.Value, strings.ToUpper(""))
`

const importGroupingOrderInput = `package sample

import (
	"example.com/project/sub"

	// The formatting package.
	"fmt"
)

import "strings"

var _ = fmt.Sprint(sub.Value, strings.ToUpper(""))
`

const importGroupingCleanInput = `package sample

import (
	"fmt"
	// Upper-casing.
	str "strings"

	_ "example.com/project/local"
	"example.com/project/sub"
)

var _ = fmt.Sprint(sub.Value, str.ToUpper(""))
`

const importGroupingLocalInput = `package sample

import (
	"fmt"

	"example.com/project/local"

	"example.com/project/sub"
)

import (
	"example.com/project/local/inner"
	"example.com/project/sub/deeper"
)

var _ = fmt.Sprint(local.Value, sub.Value, inner.Value, deeper.Value)
`

const importGroupingEmptyInput = `package sample

import ()

import "example.com/project/sub"

import ()

import "fmt"

var _ = fmt.Sprint(sub.Value)
`

func TestImportGroupingReportsMixedAndMisorderedGroups(t *testing.T) {
	t.Parallel()

	for _, test := range
		[]struct {
			input string
			want []string
			keys []string
		}{
			{
				importGroupingInput,
				[]string{`"example.com/project/sub"`},
				[]string{"import-group-mixed"},
			},
			{
				importGroupingOrderInput,
				[]string{`"fmt"`, `"strings"`},
				[]string{"import-group-order", "import-group-order"},
			},
			{importGroupingCleanInput, nil, nil},
			{
				importGroupingEmptyInput,
				[]string{`"fmt"`},
				[]string{"import-group-order"},
			},
		} {
		result := runSyntaxFixtureWithOptions(
			t,
			"import-grouping",
			"sample.go",
			test.input,
			nil,
		)
		assertResultTexts(t, test.input, result, test.want...)
		for index, diagnostic := range result.Diagnostics {
			if diagnostic.MessageKey != test.keys[index] {
				t.Fatalf("import-grouping diagnostic = %#v", diagnostic)
			}
		}
	}
	mixed := runSyntaxFixtureWithOptions(
		t,
		"import-grouping",
		"sample.go",
		importGroupingInput,
		nil,
	).Diagnostics[0]
	if mixed.Message !=
		`import "example.com/project/sub" is in the same group as the standard-library import "fmt"` ||
		len(mixed.Related) != 1 ||
		mixed.Related[0].Label != "group starts here" {
		t.Fatalf("import-grouping mixed diagnostic = %#v", mixed)
	}
	order := runSyntaxFixtureWithOptions(
		t,
		"import-grouping",
		"sample.go",
		importGroupingOrderInput,
		nil,
	).Diagnostics[0]
	if order.Message != `standard-library import "fmt" comes after a group of other imports` ||
		len(order.Related) != 1 ||
		order.Related[0].Label != "earlier group" {
		t.Fatalf("import-grouping order diagnostic = %#v", order)
	}
}

func TestImportGroupingSeparatesLocalPrefixes(t *testing.T) {
	t.Parallel()

	options := map[string]rules.OptionValue{
		"local-prefixes": rules.StringsOption([]string{"example.com/project/local/"}),
	}
	result := runSyntaxFixtureWithOptions(
		t,
		"import-grouping",
		"sample.go",
		importGroupingLocalInput,
		options,
	)
	assertResultTexts(
		t,
		importGroupingLocalInput,
		result,
		`"example.com/project/sub"`,
		`"example.com/project/sub/deeper"`,
	)
	diagnostics := result.Diagnostics
	if diagnostics[0].MessageKey != "import-group-order" ||
		diagnostics[0].Message !=
			`third-party import "example.com/project/sub" comes after a group of local imports` ||
		diagnostics[1].MessageKey != "import-group-mixed" ||
		diagnostics[1].Message !=
			`import "example.com/project/sub/deeper" is in the same group as the local import "example.com/project/local/inner"` {
		t.Fatalf("import-grouping diagnostics = %#v", diagnostics)
	}
}

func TestImportGroupingRejectsUnexpectedInput(t *testing.T) {
	t.Parallel()

	rule := rules.NewImportGroupingRule().(rules.SyntaxRule)
	if _, err := rule.RunSyntax(nil, &ast.File{}); err == nil {
		t.Fatal("import-grouping accepted a missing context")
	}
}
