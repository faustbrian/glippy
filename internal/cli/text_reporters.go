package cli

import (
	"fmt"

	"github.com/faustbrian/glippy/internal/analysis"
	glippyreport "github.com/faustbrian/glippy/internal/report"
)

// humanReporterOptions maps the text or short reporter to text options.
func humanReporterOptions(
	reporter glippyreport.Format,
	color bool,
) (glippyreport.TextOptions, error) {
	switch reporter {
	case "", glippyreport.Text:
		return glippyreport.TextOptions{Color: color}, nil
	case glippyreport.Short:
		return glippyreport.TextOptions{Short: true, Color: color}, nil
	default:
		return glippyreport.TextOptions{}, fmt.Errorf(
			"unsupported human reporter %q",
			reporter,
		)
	}
}

// renderLintText renders lint diagnostics. fixCommand names the command
// that applies fixes when the rendering command cannot.
func renderLintText(
	reporter glippyreport.Format,
	color bool,
	fixCommand string,
	inputs []glippyreport.LintTextInput,
) ([]byte, error) {
	options, err := humanReporterOptions(reporter, color)
	if err != nil {
		return nil, err
	}
	options.FixCommand = fixCommand
	return glippyreport.RenderLintTextWith(inputs, options)
}

func renderPackageLintText(
	reporter glippyreport.Format,
	color bool,
	fixCommand string,
	inputs []glippyreport.LintTextInput,
	packageDiagnostics []analysis.PackageDiagnostic,
	sourceProblems []analysis.PackageSourceProblem,
) ([]byte, error) {
	options, err := humanReporterOptions(reporter, color)
	if err != nil {
		return nil, err
	}
	options.FixCommand = fixCommand
	return glippyreport.RenderPackageLintTextWith(
		inputs,
		packageDiagnostics,
		sourceProblems,
		options,
	)
}

func renderLintFixText(
	reporter glippyreport.Format,
	color bool,
	inputs []glippyreport.LintFixTextInput,
) ([]byte, error) {
	options, err := humanReporterOptions(reporter, color)
	if err != nil {
		return nil, err
	}
	return glippyreport.RenderLintFixTextWith(inputs, options)
}
