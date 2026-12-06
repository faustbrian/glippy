package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type freshErrorComparisonRule struct{}

// NewFreshErrorComparisonRule constructs the rule for == and != against an
// error value that was just created and so cannot equal anything else.
func NewFreshErrorComparisonRule() Rule {
	return freshErrorComparisonRule{}
}

func (freshErrorComparisonRule) Metadata() Metadata {
	return Metadata{
		ID: "fresh-error-comparison",
		Summary: "detects == and != against an error created by fmt.Errorf, errors.New or errors.Join just before",
		Documentation: "fmt.Errorf and errors.New return a new error value on every call, and errors.Join returns a new one whenever any of its errors is not nil. Comparing such a value with == or != therefore never matches another error: err == fmt.Errorf(\"lookup: %w\", ErrNotFound) is always false, even when err wraps ErrNotFound, and fmt.Errorf(...) != nil is always true. The comparison was meant to be errors.Is against the sentinel, or the check is dead. The rule reports a comparison, or a switch case, whose operand is such a call, or a local variable declared from one and used only in comparisons.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetCorrectness},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"errors.Join counts only when one of its arguments is itself a call to fmt.Errorf or errors.New, because errors.Join of nil errors returns nil.",
			"A local variable counts only when it is declared from the call by := or var, within one top-level function or package-level function literal including the function literals inside it, and is used nowhere but in == and != comparisons and switch tags and cases, also inside a function literal that captures it: a variable passed to a call, stored, returned, assigned or addressed anywhere, including in a closure, may come back as the same value, as in a test that injects an error and checks that it is returned unchanged. A variable compared with itself is not reported.",
			"No fix is offered, because whether errors.Is against a sentinel or removing the check is right depends on the intent.",
		},
		Examples: []Example{
			{
				Title: "Match the wrapped sentinel",
				Incorrect: "if err == fmt.Errorf(\"lookup: %w\", ErrNotFound) {\n\treturn nil\n}",
				Correct: "if errors.Is(err, ErrNotFound) {\n\treturn nil\n}",
			},
		},
	}
}

func (freshErrorComparisonRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("fresh-error-comparison requires type information")
	}
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("fresh-error-comparison requires a file")
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	report := func(at ast.Node, operand ast.Expr, outcome string) error {
		range_, err := ctx.Range(at)
		if err != nil {
			return err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "fresh-error-comparison",
				Message: fmt.Sprintf(
					"%s is a new error value, so this comparison is always %s",
					types.ExprString(operand),
					outcome,
				),
				Range: range_,
				Help: "use errors.Is with the sentinel the error wraps, or remove the check",
			},
		)
		return nil
	}
	var failure error
	errorFunctionScopes(
		info,
		file,
		func(scope errorFunctionScope) {
			if failure != nil {
				return
			}
			body := scope.body
			fresh := freshErrorLocals(info, body)
			isFresh := func(expression ast.Expr) bool {
				expression = ast.Unparen(expression)
				if call, ok := expression.(*ast.CallExpr); ok {
					return freshErrorCall(info, call)
				}
				identifier, ok := expression.(*ast.Ident)
				return ok && fresh[info.Uses[identifier]]
			}
			ast.Inspect(
				body,
				func(node ast.Node) bool {
					if failure != nil {
						return false
					}
					switch node := node.(type) {
					case *ast.BinaryExpr:
						if node.Op != token.EQL && node.Op != token.NEQ {
							return true
						}
						for _, pair := range
							[][2]ast.Expr{
								{node.X, node.Y},
								{node.Y, node.X},
							} {
							if !isFresh(pair[0]) ||
								sameErrorIdentifier(
									info,
									pair[0],
									pair[1],
								) {
								continue
							}
							outcome := "false"
							if node.Op == token.NEQ {
								outcome = "true"
							}
							failure = report(node, pair[0], outcome)
							break
						}
					case *ast.SwitchStmt:
						if node.Tag == nil {
							return true
						}
						for _, statement := range node.Body.List {
							for _, expression := range
								statement.(*ast.CaseClause).List {
								if failure == nil &&
									(isFresh(expression) &&
										!sameErrorIdentifier(
											info,
											expression,
											node.Tag,
										) ||
										isFresh(node.Tag) &&
											!sameErrorIdentifier(
												info,
												node.Tag,
												expression,
											)) {
									operand := expression
									if !isFresh(expression) {
										operand = node.Tag
									}
									failure = report(
										expression,
										operand,
										"false",
									)
								}
							}
						}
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

// freshErrorCall reports whether call returns a new non-nil error value:
// fmt.Errorf, errors.New, or errors.Join with such a call among its
// arguments.
func freshErrorCall(info *types.Info, call *ast.CallExpr) bool {
	object := restrictionCallObject(info, call)
	if exactPackageFunction(object, "fmt", "Errorf") ||
		exactPackageFunction(object, "errors", "New") {
		return true
	}
	if !exactPackageFunction(object, "errors", "Join") {
		return false
	}
	for _, argument := range call.Args {
		if inner, ok := ast.Unparen(argument).(*ast.CallExpr);
			ok && freshErrorCall(info, inner) {
			return true
		}
	}
	return false
}

// freshErrorLocals returns the local variables in body declared once from a
// fresh error call and never assigned again or addressed.
func freshErrorLocals(info *types.Info, body *ast.BlockStmt) map[types.Object]bool {
	declared := make(map[types.Object]bool)
	changed := make(map[types.Object]bool)
	declare := func(name *ast.Ident, value ast.Expr) {
		call, ok := ast.Unparen(value).(*ast.CallExpr)
		if object := info.Defs[name]; object != nil && ok && freshErrorCall(info, call) {
			declared[object] = true
		}
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.AssignStmt:
				for index, target := range node.Lhs {
					identifier, ok := target.(*ast.Ident)
					if !ok {
						continue
					}
					if node.Tok == token.DEFINE &&
						len(node.Lhs) == len(node.Rhs) &&
						info.Defs[identifier] != nil {
						declare(identifier, node.Rhs[index])
						continue
					}
					if object := info.Uses[identifier]; object != nil {
						changed[object] = true
					}
				}
			case *ast.ValueSpec:
				for index, name := range node.Names {
					if len(node.Values) == len(node.Names) {
						declare(name, node.Values[index])
					}
				}
			case *ast.UnaryExpr:
				if identifier, ok := ast.Unparen(node.X).(*ast.Ident);
					ok && node.Op == token.AND {
					changed[info.Uses[identifier]] = true
				}
			case *ast.RangeStmt:
				for _, target := range []ast.Expr{node.Key, node.Value} {
					if identifier, ok := target.(*ast.Ident); ok {
						changed[info.Uses[identifier]] = true
					}
				}
			}
			return true
		},
	)
	// A variable used anywhere but in a comparison may reach code that
	// returns or stores the same value, which then compares equal.
	var stack []ast.Node
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if node == nil {
				stack = stack[:len(stack) - 1]
				return true
			}
			if identifier, ok := node.(*ast.Ident);
				ok &&
					declared[info.Uses[identifier]] &&
					!comparedOnly(stack, identifier) {
				changed[info.Uses[identifier]] = true
			}
			stack = append(stack, node)
			return true
		},
	)
	fresh := make(map[types.Object]bool)
	for object := range declared {
		if !changed[object] {
			fresh[object] = true
		}
	}
	return fresh
}

// sameErrorIdentifier reports whether both expressions name the same object.
func sameErrorIdentifier(info *types.Info, left, right ast.Expr) bool {
	leftIdentifier, leftOK := ast.Unparen(left).(*ast.Ident)
	rightIdentifier, rightOK := ast.Unparen(right).(*ast.Ident)
	return leftOK &&
		rightOK &&
		info.Uses[leftIdentifier] != nil &&
		info.Uses[leftIdentifier] == info.Uses[rightIdentifier]
}

// comparedOnly reports whether identifier, enclosed by stack with its
// innermost node last, is an operand of == or !=, a switch tag, or a case
// expression of a switch with a tag.
func comparedOnly(stack []ast.Node, identifier *ast.Ident) bool {
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.BinaryExpr:
		return parent.Op == token.EQL || parent.Op == token.NEQ
	case *ast.SwitchStmt:
		return parent.Tag == ast.Expr(identifier)
	case *ast.CaseClause:
		statement, _ := stack[len(stack) - 3].(*ast.SwitchStmt)
		return statement != nil && statement.Tag != nil
	}
	return false
}
