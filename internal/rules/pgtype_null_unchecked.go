package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
)

type pgtypeNullUncheckedRule struct{}

const pgtypePackagePath = "github.com/jackc/pgx/v5/pgtype"

// NewPGTypeNullUncheckedRule constructs the rule that reports pgtype value
// reads without a Valid check.
func NewPGTypeNullUncheckedRule() Rule {
	return pgtypeNullUncheckedRule{}
}

func (pgtypeNullUncheckedRule) Metadata() Metadata {
	return Metadata{
		ID: "pgtype-null-unchecked",
		Summary: "detects pgtype value reads without a Valid check",
		Documentation: "pgx v5 scans SQL NULL into a pgtype value such as pgtype.Text, pgtype.Int8 or pgtype.Timestamptz by setting Valid to false and leaving the value field at its zero value. Reading Text.String, Int8.Int64, Timestamptz.Time or a similar field without consulting Valid turns NULL into an empty string, zero or the zero time without a trace. This rule reports a read of any field other than Valid on a pgtype struct that has a Valid field, when the same value's Valid field is not referenced earlier in the function, the value was not passed whole to a call such as a validation helper earlier in the function, and the value was not built from a literal there.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetRestriction},
		MinimumGoVersion: "1.25",
		Requirement: RequireControlFlow,
		Categories: []Category{CategoryCorrectness},
		KnownLimitations: []string{
			"Any reference to the value's Valid field earlier in the function, or any earlier call that receives the whole value, counts as a check, whether or not it guards the read; this is a textual approximation of dominance that prefers missed reads over noise.",
			"Values are identified by identifier and field-selector paths such as row.Name; reads through calls, index expressions or other dynamic paths are not followed, and a parenthesized path such as (r).Name.String does not match a check of r.Name.Valid.",
			"Function literals are checked on their own, so a Valid check outside a closure does not cover a read inside it.",
			"A column that the schema declares NOT NULL never scans as NULL, but the rule cannot see the schema, so such reads report; that is why the rule is opt-in.",
			"Writes, address-of operands such as &value.String passed to Scan, and values built from a composite literal in the function are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Examples: []Example{
			{
				Title: "Check Valid before reading the value",
				Incorrect: "name := row.Nickname.String",
				Correct: "name := \"\"\nif row.Nickname.Valid {\n\tname = row.Nickname.String\n}",
			},
		},
	}
}

type pgtypeRead struct {
	selector *ast.SelectorExpr
	path string
	root types.Object
}

func (pgtypeNullUncheckedRule) RunControlFlow(ctx *ControlFlowContext) ([]Finding, error) {
	if ctx == nil || ctx.Body() == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"pgtype-null-unchecked requires a complete control-flow context",
		)
	}
	info := ctx.Info()
	reads := make([]pgtypeRead, 0)
	checks := make(map[string][]token.Pos)
	literalRoots := make(map[types.Object]bool)
	ast.PreorderStack(
		ctx.Body(),
		nil,
		func(node ast.Node, stack []ast.Node) bool {
			switch node := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CallExpr:
				for _, argument := range node.Args {
					argument = ast.Unparen(argument)
					if stableValuePath(argument) &&
						pgtypeNullableType(info.TypeOf(argument)) {
						path := types.ExprString(argument)
						checks[path] = append(checks[path], node.Pos())
					}
				}
			case *ast.AssignStmt:
				recordLiteralRoots(info, node.Lhs, node.Rhs, literalRoots)
			case *ast.ValueSpec:
				names := make([]ast.Expr, len(node.Names))
				for index, name := range node.Names {
					names[index] = name
				}
				recordLiteralRoots(info, names, node.Values, literalRoots)
			case *ast.SelectorExpr:
				base := ast.Unparen(node.X)
				if !pgtypeNullableValue(info, node) || !stableValuePath(base) {
					return true
				}
				path := types.ExprString(base)
				if node.Sel.Name == "Valid" {
					checks[path] = append(checks[path], node.Pos())
				} else if !pgtypeWriteOrAddress(node, stack) {
					reads = append(
						reads,
						pgtypeRead{
							selector: node,
							path: path,
							root: expressionRootObject(info, base),
						},
					)
				}
			}
			return true
		},
	)
	findings := make([]Finding, 0)
	for _, read := range reads {
		if literalRoots[read.root] ||
			checkedBefore(checks[read.path], read.selector.Pos()) {
			continue
		}
		range_, err := ctx.Range(read.selector)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "pgtype-null-unchecked",
				Message: fmt.Sprintf(
					"%s is read without checking %s.Valid, so NULL reads as the zero value",
					types.ExprString(read.selector),
					read.path,
				),
				Range: range_,
				Help: "check Valid first, or scan into a pointer or a non-null Go type when the column is NOT NULL",
			},
		)
	}
	return findings, nil
}

// pgtypeNullableValue reports whether selector selects a field of a pgtype
// struct that has a bool Valid field.
func pgtypeNullableValue(info *types.Info, selector *ast.SelectorExpr) bool {
	selection := info.Selections[selector]
	return selection != nil &&
		selection.Kind() == types.FieldVal &&
		pgtypeNullableType(selection.Recv())
}

// pgtypeNullableType reports whether type_, or the type it points to, is a
// pgtype struct with a bool Valid field.
func pgtypeNullableType(type_ types.Type) bool {
	if pointer, isPointer := types.Unalias(type_).(*types.Pointer); isPointer {
		type_ = pointer.Elem()
	}
	named, _ := types.Unalias(type_).(*types.Named)
	if named == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != pgtypePackagePath {
		return false
	}
	valid, _, _ := types.LookupFieldOrMethod(named, false, named.Obj().Pkg(), "Valid")
	field, isField := valid.(*types.Var)
	return isField && field.IsField() && types.Identical(field.Type(), types.Typ[types.Bool])
}

// stableValuePath reports whether expression is an identifier or a chain of
// field selections rooted at one.
func stableValuePath(expression ast.Expr) bool {
	switch expression := ast.Unparen(expression).(type) {
	case *ast.Ident:
		return true
	case *ast.SelectorExpr:
		return stableValuePath(expression.X)
	default:
		return false
	}
}

// pgtypeWriteOrAddress reports whether the selected field is assigned or
// has its address taken, as when it is passed to Scan.
func pgtypeWriteOrAddress(selector *ast.SelectorExpr, stack []ast.Node) bool {
	switch parent := stack[len(stack) - 1].(type) {
	case *ast.UnaryExpr:
		return parent.Op == token.AND
	case *ast.AssignStmt:
		for _, target := range parent.Lhs {
			if target == selector {
				return true
			}
		}
	case *ast.IncDecStmt:
		return true
	}
	return false
}

// recordLiteralRoots marks variables assigned a composite literal, whose
// Valid field is visible at the assignment.
func recordLiteralRoots(info *types.Info, targets, values []ast.Expr, roots map[types.Object]bool) {
	if len(targets) != len(values) {
		return
	}
	for index, value := range values {
		value = ast.Unparen(value)
		if unary, address := value.(*ast.UnaryExpr); address && unary.Op == token.AND {
			value = unary.X
		}
		if _, literal := value.(*ast.CompositeLit); literal {
			roots[expressionRootObject(info, targets[index])] = true
		}
	}
}

func checkedBefore(checks []token.Pos, position token.Pos) bool {
	for _, check := range checks {
		if check < position {
			return true
		}
	}
	return false
}
