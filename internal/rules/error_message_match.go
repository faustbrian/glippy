package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type errorMessageMatchRule struct{}

// NewErrorMessageMatchRule constructs the rule for tests that identify an
// error by its message text.
func NewErrorMessageMatchRule() Rule {
	return errorMessageMatchRule{}
}

// errorMessageMatchFunctions lists the strings functions whose use on an
// error message identifies the error by its text.
var errorMessageMatchFunctions = []string{"Contains", "EqualFold", "HasPrefix", "HasSuffix"}

func (errorMessageMatchRule) Metadata() Metadata {
	return Metadata{
		ID: "error-message-match",
		Summary: "detects tests that identify an error by comparing or searching its message",
		Documentation: "An error message is written for people and changes freely: a reworded message, added context from a new wrap, or a dependency update silently breaks a test that compares err.Error() with expected text, and a test that searches the text with strings.Contains can pass for the wrong error. The Google style guide asks tests to check error semantics with errors.Is and errors.As, and Dave Cheney warns against inspecting the output of err.Error(). The rule reports err.Error() calls on error interface values in _test.go files when they are compared with == or !=, used as a switch tag, passed to strings.EqualFold, or passed to a negated strings.Contains, HasPrefix, or HasSuffix call, the shape of a test that fails unless the message matches. The Google guide permits checking that a message from the package under test has a property, such as naming a parameter; such a check looks the same and needs a reasoned suppression.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPedantic},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{
			NodeBinaryExpr,
			NodeUnaryExpr,
			NodeCallExpr,
			NodeSwitchStmt,
		},
		Categories: []Category{CategoryStyle, CategoryMaintainability},
		KnownLimitations: []string{
			"Only _test.go files are checked; production code that must match a third-party error with no sentinel or type is out of scope.",
			"Only Error calls on values whose static type is an interface are reported, so a test of a concrete error type's Error method is not.",
			"A strings.Contains, HasPrefix, or HasSuffix call counts only when negated, with ! or compared with false, as in if !strings.Contains(err.Error(), \"x\"), so a redaction test that fails when the message does contain a secret is not reported; strings.EqualFold counts like ==.",
			"A property check on a message from the package under test, which the Google style guide permits, is reported and needs a reasoned suppression.",
			"A comparison with the empty string, which checks that a message exists rather than which error it is, is not reported, and a comparison of two Error() calls is reported once.",
			"A test that checks the message in addition to errors.Is, to pin an exact message format, is reported like any other and needs a reasoned suppression.",
			"Assertion helpers, such as testify's EqualError and Contains, and messages stored in a variable before comparison are not recognized.",
			"No fix is offered because the matching sentinel or error type, if one exists, is a program decision.",
		},
		Examples: []Example{
			{
				Title: "Check the error with errors.Is",
				Incorrect: "if err == nil || err.Error() != \"not found\" { t.Fatalf(\"err = %v\", err) }",
				Correct: "if !errors.Is(err, ErrNotFound) { t.Fatalf(\"err = %v, want ErrNotFound\", err) }",
			},
		},
	}
}

func (errorMessageMatchRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("error-message-match requires type information")
	}
	if !strings.HasSuffix(ctx.File().Path(), "_test.go") {
		return nil, nil
	}
	info := ctx.Info()
	var candidates []ast.Expr
	var use string
	switch value := node.(type) {
	case *ast.BinaryExpr:
		if value.Op != token.EQL && value.Op != token.NEQ {
			return nil, nil
		}
		if operand, negated, ok := comparedWithBool(info, value); ok {
			if !negated {
				return nil, nil
			}
			matched, arguments := searchedMessageCall(info, operand)
			if matched == "" {
				return nil, nil
			}
			candidates = arguments
			use = "strings." + matched + " on"
			break
		}
		if emptyStringConstant(info, value.X) || emptyStringConstant(info, value.Y) {
			return nil, nil
		}
		candidates = []ast.Expr{value.X, value.Y}
		use = "comparing"
	case *ast.UnaryExpr:
		if value.Op != token.NOT {
			return nil, nil
		}
		matched, arguments := searchedMessageCall(info, value.X)
		if matched == "" {
			return nil, nil
		}
		candidates = arguments
		use = "strings." + matched + " on"
	case *ast.CallExpr:
		if !exactPackageFunction(
			restrictionCallObject(info, value),
			"strings",
			"EqualFold",
		) {
			return nil, nil
		}
		candidates = value.Args
		use = "strings.EqualFold on"
	case *ast.SwitchStmt:
		candidates = []ast.Expr{value.Tag}
		use = "switching on"
	default:
		return nil, fmt.Errorf("error-message-match received unsupported node %T", node)
	}
	for _, candidate := range candidates {
		call := errorInterfaceMessage(info, candidate)
		if call == nil {
			continue
		}
		range_, err := ctx.Range(call)
		if err != nil {
			return nil, err
		}
		return []Finding{
			{
				MessageKey: "error-message-match",
				Message: fmt.Sprintf(
					"test identifies an error by %s its message",
					use,
				),
				Range: range_,
				Help: "check the error with errors.Is against a sentinel or errors.As against an error type",
			},
		}, nil
	}
	return nil, nil
}

// searchedMessageCall returns the matched strings function and the call's
// arguments when the expression is a strings.Contains, HasPrefix, or
// HasSuffix call; EqualFold is handled as an equality wherever it appears.
func searchedMessageCall(info *types.Info, expression ast.Expr) (string, []ast.Expr) {
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil {
		return "", nil
	}
	object := restrictionCallObject(info, call)
	for _, name := range errorMessageMatchFunctions {
		if exactPackageFunction(object, "strings", name) {
			return name, call.Args
		}
	}
	return "", nil
}

// comparedWithBool reports whether the comparison has a boolean constant
// operand and, if so, returns the other operand and whether the comparison
// negates it, as == false and != true do.
func comparedWithBool(info *types.Info, comparison *ast.BinaryExpr) (ast.Expr, bool, bool) {
	operands := [2]ast.Expr{comparison.X, comparison.Y}
	for index, operand := range operands {
		value := info.Types[operand].Value
		if value == nil || value.Kind() != constant.Bool {
			continue
		}
		truth := constant.BoolVal(value)
		negated := comparison.Op == token.EQL && !truth ||
			comparison.Op == token.NEQ && truth
		return operands[1 - index], negated, true
	}
	return nil, false, false
}

func emptyStringConstant(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	return value != nil && value.Kind() == constant.String && constant.StringVal(value) == ""
}

// errorInterfaceMessage returns the expression when it is an Error() call on
// a value whose static type is an interface that implements error.
func errorInterfaceMessage(info *types.Info, expression ast.Expr) *ast.CallExpr {
	if expression == nil {
		return nil
	}
	call, _ := ast.Unparen(expression).(*ast.CallExpr)
	if call == nil || len(call.Args) != 0 {
		return nil
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if selector == nil || selector.Sel.Name != "Error" {
		return nil
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return nil
	}
	receiver := info.TypeOf(selector.X)
	if receiver == nil || !types.IsInterface(receiver) || !isErrorType(receiver) {
		return nil
	}
	if _, isTypeParameter := types.Unalias(receiver).(*types.TypeParam); isTypeParameter {
		return nil
	}
	return call
}
