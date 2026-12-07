package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
)

const regexpCompileConstantID = "regexp-compile-constant"

type regexpCompileConstantRule struct{}

// NewRegexpCompileConstantRule constructs the rule for regexp.Compile calls
// whose pattern is a constant.
func NewRegexpCompileConstantRule() Rule {
	return regexpCompileConstantRule{}
}

func (regexpCompileConstantRule) Metadata() Metadata {
	return Metadata{
		ID: regexpCompileConstantID,
		Summary: "detects regexp.Compile of a constant pattern",
		Documentation: "regexp.Compile and regexp.CompilePOSIX return an error for a pattern that does not parse. When the pattern is a constant, that error can only come from a bug in the source, and it either fails every run or never. regexp.MustCompile and regexp.MustCompilePOSIX state that, usually in a package-level variable that compiles once at start-up, and drop the error handling that can never run. This is gocritic's regexpMust.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		KnownLimitations: []string{
			"Only the package functions regexp.Compile and regexp.CompilePOSIX are reported, with any constant string pattern, including a named constant or a concatenation of constants.",
			"No fix is offered, because MustCompile panics where Compile returned an error, so the caller's error handling has to be removed by hand.",
		},
		Examples: []Example{
			{
				Title: "Compile a constant pattern with MustCompile",
				Incorrect: "re, err := regexp.Compile(`^[0-9]+$`)\nif err != nil {\n\treturn err\n}",
				Correct: "var digits = regexp.MustCompile(`^[0-9]+$`)",
			},
		},
	}
}

func (regexpCompileConstantRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("%s requires a call expression", regexpCompileConstantID)
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", regexpCompileConstantID)
	}
	function := staticCalleeFunc(ctx.Info(), call)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "regexp" ||
		len(call.Args) != 1 {
		return nil, nil
	}
	var replacement string
	switch function.Name() {
	case "Compile":
		replacement = "MustCompile"
	case "CompilePOSIX":
		replacement = "MustCompilePOSIX"
	default:
		return nil, nil
	}
	if value := ctx.Info().Types[call.Args[0]].Value;
		value == nil || value.Kind() != constant.String {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: regexpCompileConstantID,
			Message: fmt.Sprintf(
				"regexp.%s of a constant pattern can only fail because of a bug; use regexp.%s",
				function.Name(),
				replacement,
			),
			Range: range_,
			Help: fmt.Sprintf(
				"compile the pattern once with regexp.%s, usually in a package-level variable",
				replacement,
			),
		},
	}, nil
}
