package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

type typeSwitchReassertionRule struct{}

const typeSwitchReassertionFix = "bind-type-switch-value"

// NewTypeSwitchReassertionRule constructs the rule for type switches that do
// not bind their value but assert it again inside their cases.
func NewTypeSwitchReassertionRule() Rule {
	return typeSwitchReassertionRule{}
}

func (typeSwitchReassertionRule) Metadata() Metadata {
	return Metadata{
		ID: "type-switch-reassertion",
		Summary: "detects type switch cases that assert the switched value to the case type again",
		Documentation: "A type switch can bind its value with switch x := x.(type), and inside a case that lists exactly one type the bound variable already has that type. Without the binding, cases repeat the assertion as x.(T), which restates the case and would panic if the case and the assertion drifted apart. This is Staticcheck's S1034.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeTypeSwitchStmt},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: typeSwitchReassertionFix,
				Description: "bind the switched value and use it instead of the repeated assertions",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only switches without an initializer or binding whose value is an identifier, possibly parenthesized, are reported, as in Staticcheck; the repeated assertions must name the identifier without parentheses.",
			"A case that lists exactly one type is reported only when every type assertion in it asserts the switched identifier to that type; a case that also asserts another value or another type is left alone, as in Staticcheck.",
			"No fix is offered when any case has such an unrelated assertion, when a case that lists one type uses the value other than as the operand of a reported assertion, when a reported assertion is in comma-ok form, when a case body declares the switched name at its top level, which the binding would then redeclare, or when an assertion would lose a comment.",
			"No fix is offered when the switched value is a package-level variable, a named result, or a variable that is assigned or has its address taken anywhere in the file, because the bound copy could then differ from the variable.",
		},
		Examples: []Example{
			{
				Title: "Bind the switched value",
				Incorrect: "switch value.(type) {\ncase int:\n\tuse(value.(int))\n}",
				Correct: "switch value := value.(type) {\ncase int:\n\tuse(value)\n}",
			},
		},
	}
}

func (typeSwitchReassertionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	statement, ok := node.(*ast.TypeSwitchStmt)
	if !ok {
		return nil, fmt.Errorf("type-switch-reassertion requires a type switch statement")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("type-switch-reassertion requires type information")
	}
	guard, _ := statement.Assign.(*ast.ExprStmt)
	if statement.Init != nil || guard == nil {
		return nil, nil
	}
	assertion := guard.X.(*ast.TypeAssertExpr)
	identifier, _ := ast.Unparen(assertion.X).(*ast.Ident)
	if identifier == nil {
		return nil, nil
	}
	info := ctx.Info()
	value, isVariable := info.ObjectOf(identifier).(*types.Var)
	if !isVariable {
		return nil, fmt.Errorf(
			"type-switch-reassertion operand %s is not a variable",
			identifier.Name,
		)
	}
	scan := scanTypeSwitchClauses(info, statement, value)
	if len(scan.offenders) == 0 {
		return nil, nil
	}
	nodes := []ast.Node{assertion}
	for _, offender := range scan.offenders {
		nodes = append(nodes, offender, offender.X)
	}
	ranges, err := nodeRanges(ctx, nodes...)
	if err != nil {
		return nil, err
	}
	assertionRange := ranges[0]
	finding := Finding{
		MessageKey: "type-switch-reassertion",
		Message: "assigning the result of this type assertion to a variable (switch " +
			identifier.Name +
			" := " +
			identifier.Name +
			".(type)) could eliminate type assertions in switch cases",
		Range: assertionRange,
		Help: "bind the value with switch " +
			identifier.Name +
			" := " +
			identifier.Name +
			".(type) and use it in the cases",
	}
	edits := []Edit{
		{
			Range: source.Range{Start: assertionRange.Start, End: assertionRange.Start},
			NewText: identifier.Name + " := ",
		},
	}
	fixable := scan.fixable &&
		!clauseDeclares(info, statement, identifier.Name) &&
		!reassignableValue(info, ctx.Syntax(), ctx.Package(), value)
	commented := false
	for index := range scan.offenders {
		range_, operandRange := ranges[1 + 2 * index], ranges[2 + 2 * index]
		finding.Related = append(
			finding.Related,
			Related{Range: range_, Message: "could eliminate this type assertion"},
		)
		if commentsOutsideRetainedRange(ctx.File().Comments(), range_, operandRange) {
			commented = true
		}
		edits = append(edits, Edit{Range: range_, NewText: identifier.Name})
	}
	switch {
	case !fixable:
	case commented:
		finding.WithheldFixes = commentWithheldFix(
			typeSwitchReassertionFix,
			"removing the repeated type assertions would remove comments",
		)
	default:
		finding.Fixes = []Fix{
			{Name: typeSwitchReassertionFix, Safety: FixSafe, Edits: edits},
		}
	}
	return []Finding{finding}, nil
}

// typeSwitchClauses is the result of scanning a type switch's clauses for
// assertions that repeat the case type.
type typeSwitchClauses struct {
	offenders []*ast.TypeAssertExpr
	fixable bool
}

// scanTypeSwitchClauses follows Staticcheck S1034: in every case that lists
// exactly one type, each type assertion must assert the switched value to
// that type. A case with any other assertion contributes no offenders and
// prevents the fix. The fix is also prevented when a case that lists one
// type uses the value outside a reported assertion, because the binding
// changes the value's type there, and when an offender is in comma-ok form.
func scanTypeSwitchClauses(
	info *types.Info,
	statement *ast.TypeSwitchStmt,
	value *types.Var,
) typeSwitchClauses {
	result := typeSwitchClauses{fixable: true}
	for _, element := range statement.Body.List {
		clause := element.(*ast.CaseClause)
		if len(clause.List) != 1 {
			continue
		}
		caseType := info.TypeOf(clause.List[0])
		singleType := !isUntypedNil(caseType)
		unrelated := false
		var offenders []*ast.TypeAssertExpr
		operands := map[*ast.Ident]bool{}
		commaOk := false
		ast.Inspect(
			clause,
			func(current ast.Node) bool {
				switch node := current.(type) {
				case *ast.AssignStmt:
					commaOk = commaOk ||
						commaOkAssertionOf(node.Lhs, node.Rhs, value, info)
				case *ast.ValueSpec:
					commaOk = commaOk ||
						commaOkAssertionOf(
							namesAsExpressions(node.Names),
							node.Values,
							value,
							info,
						)
				case *ast.TypeAssertExpr:
					operand, _ := node.X.(*ast.Ident)
					if operand == nil ||
						info.ObjectOf(operand) != value ||
						node.Type == nil ||
						!types.Identical(caseType, info.TypeOf(node.Type)) {
						unrelated = true
						return false
					}
					offenders = append(offenders, node)
					operands[operand] = true
				case *ast.Ident:
					if singleType &&
						!operands[node] &&
						info.Uses[node] == value {
						result.fixable = false
					}
				}
				return true
			},
		)
		if unrelated {
			result.fixable = false
			continue
		}
		if commaOk {
			result.fixable = false
		}
		result.offenders = append(result.offenders, offenders...)
	}
	return result
}

// commaOkAssertionOf reports whether a two-value assignment or declaration
// takes its values from one type assertion of the value.
func commaOkAssertionOf(left, right []ast.Expr, value *types.Var, info *types.Info) bool {
	if len(left) != 2 || len(right) != 1 {
		return false
	}
	assertion, _ := ast.Unparen(right[0]).(*ast.TypeAssertExpr)
	if assertion == nil {
		return false
	}
	operand, _ := assertion.X.(*ast.Ident)
	return operand != nil && info.ObjectOf(operand) == value
}

func namesAsExpressions(names []*ast.Ident) []ast.Expr {
	expressions := make([]ast.Expr, len(names))
	for index, name := range names {
		expressions[index] = name
	}
	return expressions
}

// reassignableValue reports whether a variable can hold a different value at
// different reads: a package-level variable, a named result, or a variable
// that the file assigns after its declaration or whose address it takes.
func reassignableValue(
	info *types.Info,
	file *ast.File,
	package_ *types.Package,
	value *types.Var,
) bool {
	if package_ == nil || value.Parent() == package_.Scope() {
		return true
	}
	written := false
	isValue := func(expression ast.Expr) bool {
		identifier, _ := ast.Unparen(expression).(*ast.Ident)
		return identifier != nil && info.Uses[identifier] == value
	}
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			switch node := current.(type) {
			case *ast.AssignStmt:
				for _, left := range node.Lhs {
					written = written || isValue(left)
				}
			case *ast.RangeStmt:
				written = written ||
					node.Tok == token.ASSIGN &&
						(isValue(node.Key) || isValue(node.Value))
			case *ast.UnaryExpr:
				written = written || node.Op == token.AND && isValue(node.X)
			case *ast.FuncType:
				if node.Results != nil {
					for _, field := range node.Results.List {
						for _, name := range field.Names {
							written = written ||
								info.Defs[name] == value
						}
					}
				}
			}
			return !written
		},
	)
	return written
}

// clauseDeclares reports whether a case body declares the name at its top
// level, or its scope is unknown. Go declares a type switch binding in each
// case's own block, so such a declaration would redeclare the binding.
func clauseDeclares(info *types.Info, statement *ast.TypeSwitchStmt, name string) bool {
	for _, clause := range statement.Body.List {
		scope := info.Scopes[clause]
		if scope == nil || scope.Lookup(name) != nil {
			return true
		}
	}
	return false
}
