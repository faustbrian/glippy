package rulecatalog

import (
	"strings"

	goanalysis "golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/analysis/passes/deepequalerrors"
	"golang.org/x/tools/go/analysis/passes/httpmux"
	"golang.org/x/tools/go/analysis/passes/reflectvaluecompare"

	"github.com/faustbrian/glippy/internal/rules"
)

func deepEqualErrorsRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		withoutTestFileDiagnostics(deepequalerrors.Analyzer),
		rules.Metadata{
			ID: "deep-equal-errors",
			Summary: "detects reflect.DeepEqual comparisons of error values",
			Documentation: "reflect.DeepEqual compares two errors by their dynamic type and every unexported field, so two errors that mean the same failure, such as a wrapped and an unwrapped one or two values carrying different context, compare unequal, and the result changes whenever the error's implementation does. Compare errors with errors.Is or errors.As instead. Glippy adapts the standard deepequalerrors analyzer, which golangci-lint's govet runs with enable-all.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			KnownLimitations: []string{
				"Test files are not checked: a test that compares a whole expected value, error fields included, with reflect.DeepEqual does so on purpose and fails loudly when the error changes.",
				"Both arguments must contain an error, directly or inside a pointer, slice, array, map, or struct field, as upstream; a comparison of an error with a value that cannot hold one is not reported.",
				"A concrete type that implements error but has no error-typed field, such as type myError int, does not count as containing an error, as upstream.",
			},
			Examples: []rules.Example{
				{
					Title: "Compare errors with errors.Is",
					Incorrect: "if reflect.DeepEqual(err, io.EOF) {\n\treturn nil\n}",
					Correct: "if errors.Is(err, io.EOF) {\n\treturn nil\n}",
				},
			},
		},
		nil,
	)
}

func reflectValueCompareRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		reflectvaluecompare.Analyzer,
		rules.Metadata{
			ID: "reflect-value-compare",
			Summary: "detects == and reflect.DeepEqual comparisons of reflect.Value",
			Documentation: "A reflect.Value holds a type, a pointer to the data and internal flags, so comparing two of them with ==, != or reflect.DeepEqual compares those internals rather than the values they hold: two Values of the same number can compare unequal. Compare the underlying values with Value.Equal or Value.Interface instead. Glippy adapts the standard reflectvaluecompare analyzer, which golangci-lint's govet runs with enable-all.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetCorrectness},
			MinimumGoVersion: "1.25",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			KnownLimitations: []string{
				"A comparison with the zero reflect.Value{} is allowed, as upstream, because it checks whether a Value is valid.",
				"Only a reflect.Value compared directly is reported; a struct or array that contains one and is compared with == is not, as upstream.",
			},
			Examples: []rules.Example{
				{
					Title: "Compare the held values",
					Incorrect: "if reflect.ValueOf(a) == reflect.ValueOf(b) {\n\treturn true\n}",
					Correct: "if reflect.ValueOf(a).Equal(reflect.ValueOf(b)) {\n\treturn true\n}",
				},
			},
		},
		nil,
	)
}

func invalidMuxPatternRule() (rules.Rule, error) {
	return adaptStandardAnalyzer(
		httpmux.Analyzer,
		rules.Metadata{
			ID: "invalid-mux-pattern",
			Summary: "detects Go 1.22 ServeMux patterns in modules that target an earlier Go version",
			Documentation: "Go 1.22 added HTTP methods, host names and wildcards such as {id} and {path...} to net/http.ServeMux patterns. A module whose go directive is older still compiles such a pattern, but the mux matches it literally, so GET /orders/{id} only matches a path that contains those exact characters and the route never serves its requests. Raise the module's go directive to 1.22 or later, or write the pattern in the old syntax. Glippy adapts the standard httpmux analyzer, which golangci-lint's govet runs with enable-all.",
			DefaultSeverity: rules.SeverityWarn,
			Presets: []rules.Preset{rules.PresetSuspicious},
			MinimumGoVersion: "1.18",
			MaximumGoVersion: "1.22",
			Requirement: rules.RequireTypes,
			NodeInterests: []rules.NodeKind{rules.NodeFile},
			Categories: []rules.Category{rules.CategoryCorrectness},
			KnownLimitations: []string{
				"The rule runs only for modules whose go directive is older than 1.22, where enhanced patterns are matched literally; it reports nothing for newer modules, as upstream.",
				"Only constant patterns passed to http.Handle, http.HandleFunc and the Handle and HandleFunc methods of *http.ServeMux are checked, as upstream.",
				"A pattern that is invalid in Go 1.22 syntax, such as /{1}, is not reported, as upstream.",
			},
			Examples: []rules.Example{
				{
					Title: "Raise the go directive for enhanced patterns",
					Incorrect: "// go.mod: go 1.21\nmux.HandleFunc(\"GET /orders/{id}\", show)",
					Correct: "// go.mod: go 1.22\nmux.HandleFunc(\"GET /orders/{id}\", show)",
				},
			},
		},
		nil,
	)
}

// withoutTestFileDiagnostics runs analyzer unchanged but drops diagnostics
// whose position is in a _test.go file.
func withoutTestFileDiagnostics(analyzer *goanalysis.Analyzer) *goanalysis.Analyzer {
	wrapped := *analyzer
	wrapped.Run = func(pass *goanalysis.Pass) (any, error) {
		report := pass.Report
		filtered := *pass
		filtered.Report = func(diagnostic goanalysis.Diagnostic) {
			if !strings.HasSuffix(
				pass.Fset.Position(diagnostic.Pos).Filename,
				"_test.go",
			) {
				report(diagnostic)
			}
		}
		return analyzer.Run(&filtered)
	}
	return &wrapped
}
