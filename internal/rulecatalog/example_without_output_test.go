package rulecatalog_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

func TestExampleWithoutOutputReportsCompileOnlyExamples(t *testing.T) {
	t.Parallel()

	input := `package sample_test

import "fmt"

func Example() {
	fmt.Println("hello")
}

func ExampleParse() {
	fmt.Println(1)
	// The value is printed above.
}

func ExampleClient_Send() {
	fmt.Println("sent")
}

func Example_second() {
	fmt.Println(2)
}
`
	result := runExampleWithoutOutput(t, "sample_test.go", input)
	want := []string{"Example", "ExampleParse", "ExampleClient_Send", "Example_second"}
	if got := diagnosticNames(input, result); !reflect.DeepEqual(got, want) {
		t.Fatalf("example-without-output ranges = %#v, want %#v", got, want)
	}
	first := result.Diagnostics[0]
	if first.Message !=
		"example has no Output comment, so go test compiles it but never runs it" ||
		first.Help !=
			"add an // Output: comment with the printed output, or keep the example compile-only on purpose" ||
		len(first.Fixes) != 0 {
		t.Fatalf("example-without-output diagnostic = %#v", first)
	}
}

func TestExampleWithoutOutputIgnoresRunExamplesAndOtherFunctions(t *testing.T) {
	t.Parallel()

	input := `package sample_test

import (
	"fmt"
	"testing"
)

func Example() {
	fmt.Println("hello")
	// Output: hello
}

func ExampleOrder() {
	fmt.Println(1)
	fmt.Println(2)
	// Unordered output:
	// 2
	// 1
}

func ExampleSilent() {
	// Output:
}

func ExampleLower() {
	fmt.Println("x")
	// output: x
}

func Examplelowercase() {
	fmt.Println("not an example")
}

func ExampleWithArgument(int) {}

func ExampleWithResult() int { return 0 }

type T struct{}

func (T) Example() {}

func TestSomething(t *testing.T) {}
`
	result := runExampleWithoutOutput(t, "sample_test.go", input)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("example-without-output diagnostics = %#v", result.Diagnostics)
	}
	plain := runExampleWithoutOutput(
		t,
		"sample.go",
		"package sample\n\nimport \"fmt\"\n\nfunc Example() { fmt.Println(1) }\n",
	)
	if len(plain.Diagnostics) != 0 {
		t.Fatalf("example-without-output in a non-test file = %#v", plain.Diagnostics)
	}
	rule := rules.NewExampleWithoutOutputRule().(rules.SyntaxRule)
	if findings, err := rule.RunSyntax(nil, nil); err == nil || findings != nil {
		t.Fatalf("RunSyntax(nil, nil) = %#v, %v", findings, err)
	}
}

func runExampleWithoutOutput(t testing.TB, path, input string) analysis.Result {
	t.Helper()
	file, err := source.Load(path, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"example-without-output": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
