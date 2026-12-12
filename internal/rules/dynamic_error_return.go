package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

const dynamicErrorReturnID = "dynamic-error-return"

type dynamicErrorReturnRule struct{}

// NewDynamicErrorReturnRule constructs the rule for errors created inline
// in the returns of exported functions.
func NewDynamicErrorReturnRule() Rule {
	return dynamicErrorReturnRule{}
}

func (dynamicErrorReturnRule) Metadata() Metadata {
	return Metadata{
		ID: dynamicErrorReturnID,
		Summary: "detects errors created inline in the returns of exported functions",
		Documentation: "An exported function that returns errors.New(\"not found\") or fmt.Errorf(\"no user %d\", id) gives callers no stable value to match: errors.Is fails, and callers end up comparing error strings, which breaks when the wording changes. A package-level sentinel such as ErrNotFound, returned directly or wrapped with fmt.Errorf(\"...: %w\", ErrNotFound), or an error type, lets callers decide. Many packages return descriptive errors that no caller needs to tell apart, so the rule is in the restriction preset. It is adapted from golangci-lint's err113 dynamic-error check, narrowed to returns of exported functions. The rule reports, outside _test.go files and main packages, in the body of an exported function or of an exported method of an exported type, outside nested function literals, a return operand that is a call to errors.New or to fmt.Errorf whose constant format has no %w verb.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFuncDecl},
		Categories: []Category{CategoryMaintainability},
		KnownLimitations: []string{
			"Only an error that is itself a return operand is reported; an error assigned to a variable first, created in an unexported helper, returned from a function literal, or created inside a return operand, such as fmt.Errorf(\"load: %w\", errors.New(\"boom\")) or errors.Join, is not.",
			"Exported methods of unexported types are not checked, although an exported constructor may return one behind an interface.",
			"fmt.Errorf with a format that is not a constant, or that fmt cannot parse, or a call that spreads its arguments, is not reported, since it may wrap.",
			"_test.go files are not checked, since the errors of test fakes are no API that callers match against.",
			"err113 also reports dynamic errors outside returns and in unexported functions, and comparisons with ==, which sentinel-error-comparison covers; those are not ported here.",
			"No fix is offered, because naming the sentinel or error type is an API decision.",
		},
		Examples: []Example{
			{
				Title: "Return a sentinel callers can match",
				Incorrect: "func Find(id int) (*User, error) {\n\treturn nil, errors.New(\"user not found\")\n}",
				Correct: "var ErrNotFound = errors.New(\"user not found\")\n\nfunc Find(id int) (*User, error) {\n\treturn nil, ErrNotFound\n}",
			},
		},
	}
}

func (dynamicErrorReturnRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, _ := node.(*ast.FuncDecl)
	if declaration == nil || ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf(
			"%s requires a function declaration and type information",
			dynamicErrorReturnID,
		)
	}
	// A test file's exported fakes, and a main package, which nothing
	// imports, are no API callers match against.
	function, _ := ctx.Info().Defs[declaration.Name].(*types.Func)
	if declaration.Body == nil ||
		function == nil ||
		!exportedAPIFunction(function) ||
		ctx.Package() == nil ||
		ctx.Package().Name() == "main" ||
		isTestFilePath(ctx.File().Path()) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var findingErr error
	ast.Inspect(
		declaration.Body,
		func(node ast.Node) bool {
			switch value := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.ReturnStmt:
				for _, result := range value.Results {
					call, _ := ast.Unparen(result).(*ast.CallExpr)
					if call == nil ||
						!dynamicErrorCall(info, call) ||
						findingErr != nil {
						continue
					}
					range_, err := ctx.Range(call)
					if err != nil {
						findingErr = err
						return false
					}
					findings = append(
						findings,
						Finding{
							MessageKey: dynamicErrorReturnID,
							Message: fmt.Sprintf(
								"%s returns an error created inline, which callers cannot match with errors.Is",
								declaration.Name.Name,
							),
							Range: range_,
							Help: "declare a package-level sentinel such as ErrNotFound and return it, wrap one with fmt.Errorf(\"...: %w\", ErrNotFound), or return an error type",
						},
					)
				}
			}
			return true
		},
	)
	return findings, findingErr
}

// dynamicErrorCall reports whether a call creates a new error value that
// wraps nothing: errors.New, or fmt.Errorf with a constant format without
// a %w verb.
func dynamicErrorCall(info *types.Info, call *ast.CallExpr) bool {
	function := typeutil.StaticCallee(info, call)
	if function == nil || function.Pkg() == nil || len(call.Args) == 0 {
		return false
	}
	switch function.Pkg().Path() + "." + function.Name() {
	case "errors.New":
		return true
	case "fmt.Errorf":
		// fmt.Errorf(format, parts...) may pass an error to %w.
		if call.Ellipsis.IsValid() {
			return false
		}
		format := info.Types[call.Args[0]].Value
		if format == nil || format.Kind() != constant.String {
			return false
		}
		directives, ok := formatDirectives(constant.StringVal(format))
		if !ok {
			return false
		}
		for _, directive := range directives {
			if directive.verb == 'w' && directive.argument < len(call.Args) - 1 {
				return false
			}
		}
		return true
	}
	return false
}
