package rules

import (
	"fmt"
	"go/ast"
	"go/types"
	"strings"
)

type errorTypeAssertionRule struct{}

// NewErrorTypeAssertionRule constructs the rule for type assertions and type
// switches on an error instead of errors.As.
func NewErrorTypeAssertionRule() Rule {
	return errorTypeAssertionRule{}
}

func (errorTypeAssertionRule) Metadata() Metadata {
	return Metadata{
		ID: "error-type-assertion",
		Summary: "detects type assertions and type switches on an error instead of errors.As",
		Documentation: "err.(*NotFoundError), and a type switch on err with case *NotFoundError, see only the outermost error. As soon as any layer wraps it with fmt.Errorf(\"...: %w\", err), the assertion fails and the code silently takes the generic error path. errors.As follows the wrapping chain and the error's own As method. This is the type assertion check of go-errorlint.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"The asserted value must have the static type error, and the asserted type must implement error. Assertions and cases of the type error itself, which match any non-nil error, are not reported either. Assertions to interfaces without an Error method, such as interface{ Timeout() bool }, check a behavior of the outermost error and are not reported; assertions to error interfaces such as net.Error are, because errors.As accepts an interface target too.",
			"Test files are not checked: a test that asserts an error's type fails loudly when wrapping is added, and many tests check on purpose that an error is returned unwrapped.",
			"Assertions inside an Is(error) bool or As(any) bool method, including function literals in it, are not reported, because those methods implement errors.Is and errors.As.",
			"No fix is offered: errors.As needs a target variable, and turning a type switch into a chain of errors.As calls changes which case wins when several match.",
		},
		Examples: []Example{
			{
				Title: "Match wrapped errors with errors.As",
				Incorrect: "if notFound, ok := err.(*NotFoundError); ok {\n\treturn notFound.ID\n}",
				Correct: "var notFound *NotFoundError\nif errors.As(err, &notFound) {\n\treturn notFound.ID\n}",
			},
		},
	}
}

func (errorTypeAssertionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("error-type-assertion requires a file and type information")
	}
	if strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	var failure error
	report := func(expression ast.Expr, key, message string) {
		if failure != nil {
			return
		}
		range_, err := ctx.Range(expression)
		if err != nil {
			failure = err
			return
		}
		findings = append(
			findings,
			Finding{
				MessageKey: key,
				Message: message,
				Range: range_,
				Help: "use errors.As with a target of the asserted type",
			},
		)
	}
	errorFunctionScopes(
		info,
		file,
		func(scope errorFunctionScope) {
			if scope.errorMethod {
				return
			}
			ast.Inspect(
				scope.body,
				func(node ast.Node) bool {
					switch node := node.(type) {
					case *ast.TypeAssertExpr:
						if node.Type != nil &&
							hasErrorInterfaceType(info, node.X) &&
							isErrorType(info.TypeOf(node.Type)) &&
							!types.Identical(
								info.TypeOf(node.Type),
								errorInterfaceType(),
							) {
							report(
								node,
								"error-type-assertion",
								"type assertion on an error misses wrapped errors",
							)
						}
					case *ast.TypeSwitchStmt:
						// The guard's x.(type) has no Type, so the walk below
						// does not report it as an ordinary assertion.
						checkErrorTypeSwitch(info, node, report)
					}
					return true
				},
			)
		},
	)
	if failure != nil {
		return nil, failure
	}
	return findings, nil
}

// checkErrorTypeSwitch reports each case type of a type switch on an error
// that implements error.
func checkErrorTypeSwitch(
	info *types.Info,
	statement *ast.TypeSwitchStmt,
	report func(ast.Expr, string, string),
) {
	assertion := typeSwitchAssertion(statement)
	if assertion == nil || !hasErrorInterfaceType(info, assertion.X) {
		return
	}
	for _, clause := range statement.Body.List {
		clause, ok := clause.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, expression := range clause.List {
			type_ := info.TypeOf(expression)
			if type_ == nil ||
				isUntypedNil(type_) ||
				!isErrorType(type_) ||
				types.Identical(type_, errorInterfaceType()) {
				continue
			}
			report(
				expression,
				"error-type-switch-case",
				"type switch case on an error misses wrapped errors",
			)
		}
	}
}

func typeSwitchAssertion(statement *ast.TypeSwitchStmt) *ast.TypeAssertExpr {
	var expression ast.Expr
	switch assign := statement.Assign.(type) {
	case *ast.AssignStmt:
		if len(assign.Rhs) == 1 {
			expression = assign.Rhs[0]
		}
	case *ast.ExprStmt:
		expression = assign.X
	}
	assertion, _ := ast.Unparen(expression).(*ast.TypeAssertExpr)
	return assertion
}
