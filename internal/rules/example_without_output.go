package rules

import (
	"fmt"
	"go/ast"
	"go/doc"
)

const exampleWithoutOutputID = "example-without-output"

type exampleWithoutOutputRule struct{}

// NewExampleWithoutOutputRule constructs the rule for examples that go test
// compiles but never runs.
func NewExampleWithoutOutputRule() Rule {
	return exampleWithoutOutputRule{}
}

func (exampleWithoutOutputRule) Metadata() Metadata {
	return Metadata{
		ID: exampleWithoutOutputID,
		Summary: "detects examples without an Output comment, which go test never runs",
		Documentation: "go test runs an Example function only when it ends with an // Output: or // Unordered output: comment, and then fails it when the printed output differs. An example without one is compiled and shown in documentation but never run, so it can break without any test failing. That is a documented choice for examples that need a live service, so the rule is in the restriction preset for projects that want every example run. It reports, in a _test.go file, each function go/doc recognizes as an example that has no output comment. golangci-lint reports the same as testableexamples.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Examples are recognized as go/doc recognizes them: a function named Example, or Example followed by a character that is not a lower-case letter, with no receiver, parameters or results, in a _test.go file. Generated files are skipped, although go test runs their examples.",
			"An empty // Output: comment counts as output, since go test then runs the example and checks that it prints nothing.",
			"No fix is offered, because the expected output and whether the example should run are author decisions.",
		},
		Examples: []Example{
			{
				Title: "State the expected output",
				Incorrect: "func ExampleParse() {\n\tfmt.Println(Parse(\"1\"))\n}",
				Correct: "func ExampleParse() {\n\tfmt.Println(Parse(\"1\"))\n\t// Output: 1\n}",
			},
		},
	}
}

func (exampleWithoutOutputRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a file and source context",
			exampleWithoutOutputID,
		)
	}
	if !isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	silent := make(map[string]bool)
	for _, example := range doc.Examples(file) {
		if example.Output == "" && !example.EmptyOutput {
			silent["Example" + example.Name] = true
		}
	}
	findings := make([]Finding, 0)
	for _, declaration := range file.Decls {
		function, _ := declaration.(*ast.FuncDecl)
		if function == nil || function.Recv != nil || !silent[function.Name.Name] {
			continue
		}
		range_, err := ctx.Range(function.Name)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: exampleWithoutOutputID,
				Message: "example has no Output comment, so go test compiles it but never runs it",
				Range: range_,
				Help: "add an // Output: comment with the printed output, or keep the example compile-only on purpose",
			},
		)
	}
	return findings, nil
}
