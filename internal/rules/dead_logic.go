package rules

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"math"
	"strings"

	"github.com/faustbrian/glippy/internal/source"
)

type ineffectiveCopyRule struct{}

type doubleNegationRule struct{}

type pointlessIntegerRoundingRule struct{}

type benchmarkNAssignmentRule struct{}

type partiallyTypedConstGroupRule struct{}

const (
	useSingleNegationFix = "use-single-negation"
	typeEveryConstantFix = "type-every-constant"
)

// NewIneffectiveCopyRule constructs the rule for &*x and *&x, which do not
// copy x.
func NewIneffectiveCopyRule() Rule {
	return ineffectiveCopyRule{}
}

// NewDoubleNegationRule constructs the rule for a boolean negated twice.
func NewDoubleNegationRule() Rule {
	return doubleNegationRule{}
}

// NewPointlessIntegerRoundingRule constructs the rule for math rounding and
// classification functions applied to a converted integer.
func NewPointlessIntegerRoundingRule() Rule {
	return pointlessIntegerRoundingRule{}
}

// NewBenchmarkNAssignmentRule constructs the rule for assignments to
// testing.B.N.
func NewBenchmarkNAssignmentRule() Rule {
	return benchmarkNAssignmentRule{}
}

// NewPartiallyTypedConstGroupRule constructs the rule for constant groups in
// which only the first constant has an explicit type.
func NewPartiallyTypedConstGroupRule() Rule {
	return partiallyTypedConstGroupRule{}
}

func (ineffectiveCopyRule) Metadata() Metadata {
	return Metadata{
		ID: "ineffective-copy",
		Summary: "detects &*x and *&x, which do not copy x",
		Documentation: "Taking the address of a dereference, &*x, or dereferencing an address, *&x, gives back x itself. Code written this way usually meant to copy the pointed-to value, which needs an explicit copy such as v := *x; p := &v. Staticcheck reports the same mistake as SA4001.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeUnaryExpr, NodeStarExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"&*x on an identifier that cgo generates, starting with _Cvar_ or _Cfunc_, is not reported.",
		},
		Examples: []Example{
			{
				Title: "Copy the value explicitly",
				Incorrect: "copied := &*original",
				Correct: "value := *original\ncopied := &value",
			},
		},
	}
}

func (ineffectiveCopyRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	if ctx == nil {
		return nil, fmt.Errorf("ineffective-copy requires a syntax context")
	}
	message := ""
	switch expression := node.(type) {
	case *ast.UnaryExpr:
		star, ok := ast.Unparen(expression.X).(*ast.StarExpr)
		if expression.Op == token.AND &&
			ok &&
			!cgoGeneratedIdentifier(ast.Unparen(star.X)) {
			message = "&*x is x itself, so it does not copy x"
		}
	case *ast.StarExpr:
		address, ok := ast.Unparen(expression.X).(*ast.UnaryExpr)
		if ok && address.Op == token.AND {
			message = "*&x is x itself, so it does not copy x"
		}
	default:
		return nil, fmt.Errorf("ineffective-copy requires a unary or star expression")
	}
	if message == "" {
		return nil, nil
	}
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "ineffective-copy",
			Message: message,
			Range: range_,
			Help: "write x, or copy the value explicitly with v := *x and use &v",
		},
	}, nil
}

func cgoGeneratedIdentifier(expression ast.Expr) bool {
	identifier, ok := expression.(*ast.Ident)
	return ok &&
		(strings.HasPrefix(identifier.Name, "_Cvar_") &&
			len(identifier.Name) > len("_Cvar_") ||
			strings.HasPrefix(identifier.Name, "_Cfunc_") &&
				len(identifier.Name) > len("_Cfunc_"))
}

func (doubleNegationRule) Metadata() Metadata {
	return Metadata{
		ID: "double-negation",
		Summary: "detects a boolean negated twice",
		Documentation: "!!b is b, so the second negation does nothing. It is usually a typo for a single negation or a leftover from editing a condition. Staticcheck reports the same mistake as SA4013.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireSyntax,
		NodeInterests: []NodeKind{NodeUnaryExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		Fixes: []FixMetadata{
			{
				Name: useSingleNegationFix,
				Description: "keep one negation",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only two directly nested ! operators are reported, with or without parentheses between them.",
			"The fix keeps one negation; removing both may be what was meant, so it is a suggestion. No fix is offered when a comment sits between the two operators.",
		},
		Examples: []Example{
			{Title: "Negate once", Incorrect: "if !!ready {", Correct: "if !ready {"},
		},
	}
}

func (doubleNegationRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	outer, ok := node.(*ast.UnaryExpr)
	if !ok || ctx == nil {
		return nil, fmt.Errorf(
			"double-negation requires a unary expression and a syntax context",
		)
	}
	inner, ok := ast.Unparen(outer.X).(*ast.UnaryExpr)
	if outer.Op != token.NOT || !ok || inner.Op != token.NOT {
		return nil, nil
	}
	outerRange, err := ctx.Range(outer)
	if err != nil {
		return nil, err
	}
	innerRange, err := ctx.Range(inner)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: "double-negation",
		Message: "negating a boolean twice has no effect",
		Range: outerRange,
		Help: "keep one negation, or remove both",
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), outerRange, innerRange) {
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: useSingleNegationFix,
			Safety: FixSuggestion,
			Edits: []Edit{
				{
					Range: outerRange,
					NewText: string(
						ctx.File().Bytes()[innerRange.Start:innerRange.End],
					),
				},
			},
		},
	}
	return []Finding{finding}, nil
}

func (pointlessIntegerRoundingRule) Metadata() Metadata {
	return Metadata{
		ID: "pointless-integer-rounding",
		Summary: "detects math rounding and NaN or infinity checks on a converted integer",
		Documentation: "A float converted from an integer is already whole and finite, so math.Ceil, math.Floor, and math.Trunc return it unchanged and math.IsNaN and math.IsInf return false. The call is either dead code or a sign that the value was meant to be computed in floating point. Staticcheck reports the same mistake as SA4015.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a conversion written directly as the first argument is reported; a converted value stored in a variable first is not, while Staticcheck follows it.",
			"A constant conversion such as float64(3) is not reported.",
			"A type parameter counts as an integer only when every term of its constraint, including terms of embedded constraints, is an integer type.",
			"A converted division of two basic integer types, as in math.Ceil(float64(a / b)), is left to integer-division-before-conversion, which reports the division itself; a division of type parameters or an exact constant quotient is still reported here.",
		},
		Examples: []Example{
			{
				Title: "Drop the rounding of a whole number",
				Incorrect: "seconds := math.Ceil(float64(count))",
				Correct: "seconds := float64(count)",
			},
		},
	}
}

func (pointlessIntegerRoundingRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"pointless-integer-rounding requires a call expression and type information",
		)
	}
	function := directStandardFunction(ctx.Info(), call.Fun, "math")
	if function == nil || len(call.Args) == 0 {
		return nil, nil
	}
	switch function.Name() {
	case "Ceil", "Floor", "Trunc", "IsNaN", "IsInf":
	default:
		return nil, nil
	}
	conversion, ok := ast.Unparen(call.Args[0]).(*ast.CallExpr)
	if !ok ||
		len(conversion.Args) != 1 ||
		!ctx.Info().Types[conversion.Fun].IsType() ||
		ctx.Info().Types[conversion].Value != nil ||
		integerDivision(ctx.Info(), conversion.Args[0]) ||
		!integerTypeSet(ctx.Info().TypeOf(conversion.Args[0])) {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "pointless-integer-rounding",
			Message: fmt.Sprintf(
				"calling math.%s on a converted integer is pointless",
				function.Name(),
			),
			Range: range_,
			Help: "convert the operands before dividing, or drop the call",
		},
	}, nil
}

// integerDivision reports whether the expression is a division that
// integer-division-before-conversion reports when it is converted: both
// operands are basic integer types and the quotient is not an exact constant.
func integerDivision(info *types.Info, expression ast.Expr) bool {
	division, ok := ast.Unparen(expression).(*ast.BinaryExpr)
	return ok &&
		division.Op == token.QUO &&
		isIntegerBasicType(info.TypeOf(division.X)) &&
		isIntegerBasicType(info.TypeOf(division.Y)) &&
		!exactConstantIntegerDivision(info, division)
}

// integerTypeSet reports whether every type in the type's type set is an
// integer type.
func integerTypeSet(value types.Type) bool {
	parameter, ok := value.(*types.TypeParam)
	if !ok {
		basic, ok := value.Underlying().(*types.Basic)
		return ok && basic.Info() & types.IsInteger != 0
	}
	terms := constraintTerms(parameter.Constraint().Underlying().(*types.Interface))
	for _, term := range terms {
		basic, ok := term.Underlying().(*types.Basic)
		if !ok || basic.Info() & types.IsInteger == 0 {
			return false
		}
	}
	return len(terms) > 0
}

// constraintTerms returns the types named by a constraint's unions and
// embedded types, following embedded interfaces. Every term counts, which
// over-approximates the intersection the type set really is.
func constraintTerms(constraint *types.Interface) []types.Type {
	terms := make([]types.Type, 0)
	for embedded := range constraint.EmbeddedTypes() {
		union, ok := embedded.(*types.Union)
		if !ok {
			union = types.NewUnion([]*types.Term{types.NewTerm(false, embedded)})
		}
		for index := range union.Len() {
			term := union.Term(index).Type()
			if nested, ok := term.Underlying().(*types.Interface); ok {
				terms = append(terms, constraintTerms(nested)...)
				continue
			}
			terms = append(terms, term)
		}
	}
	return terms
}

func (benchmarkNAssignmentRule) Metadata() Metadata {
	return Metadata{
		ID: "benchmark-n-assignment",
		Summary: "detects assignments to testing.B.N",
		Documentation: "The testing package sets b.N to the number of iterations it wants and reads it back to compute the time per operation. Assigning to b.N changes the iteration count behind its back and makes the reported numbers wrong. Staticcheck reports the same mistake as SA3001.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeAssignStmt},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only a plain assignment b.N = value with one operand on each side is reported; b.N++ and b.N += value are not, as in Staticcheck.",
		},
		Examples: []Example{
			{
				Title: "Loop over b.N without changing it",
				Incorrect: "b.N = 1000\nfor i := 0; i < b.N; i++ {",
				Correct: "for b.Loop() {",
			},
		},
	}
}

func (benchmarkNAssignmentRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	assignment, ok := node.(*ast.AssignStmt)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"benchmark-n-assignment requires an assignment and type information",
		)
	}
	if assignment.Tok != token.ASSIGN || len(assignment.Lhs) != 1 || len(assignment.Rhs) != 1 {
		return nil, nil
	}
	selector, ok := ast.Unparen(assignment.Lhs[0]).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "N" || !pointerToTestingB(ctx.Info().TypeOf(selector.X)) {
		return nil, nil
	}
	range_, err := ctx.Range(assignment)
	if err != nil {
		return nil, err
	}
	content := ctx.File().Bytes()
	selectorRange, err := ctx.Range(selector)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "benchmark-n-assignment",
			Message: "should not assign to " +
				string(content[selectorRange.Start:selectorRange.End]),
			Range: range_,
			Help: "let the testing package set b.N, and use b.Loop or a loop up to b.N",
		},
	}, nil
}

func pointerToTestingB(value types.Type) bool {
	pointer, ok := types.Unalias(value).(*types.Pointer)
	if !ok {
		return false
	}
	named, ok := types.Unalias(pointer.Elem()).(*types.Named)
	return ok &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "testing" &&
		named.Obj().Name() == "B"
}

func (partiallyTypedConstGroupRule) Metadata() Metadata {
	return Metadata{
		ID: "partially-typed-const-group",
		Summary: "detects constant groups in which only the first constant has an explicit type",
		Documentation: "In a constant group, a type written on the first constant does not carry over to later constants that have their own values; they stay untyped. A group such as const ( A Kind = 1; B = 2 ) usually means every constant to have type Kind, and B silently does not. Staticcheck reports the same mistake as SA9004.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeGenDecl},
		Categories: []Category{CategorySuspicious},
		Fixes: []FixMetadata{
			{
				Name: typeEveryConstantFix,
				Description: "write the first constant's type on every constant in the group",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Constants separated by a blank line or a comment line form separate groups, as in Staticcheck.",
			"A group is reported only when every constant, the first included, is a single name with a literal value, optionally behind a unary operator, that converts to the first constant's type; a computed value such as 1000 * Nanosecond or iota may be typed already or deliberate.",
			"The fix is offered only when every later value fits the first constant's type, using the 32-bit range for int, uint, and uintptr.",
		},
		Examples: []Example{
			{
				Title: "Type every constant",
				Incorrect: "const (\n\tRed Color = 1\n\tGreen = 2\n)",
				Correct: "const (\n\tRed Color = 1\n\tGreen Color = 2\n)",
			},
		},
	}
}

func (partiallyTypedConstGroupRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	declaration, ok := node.(*ast.GenDecl)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"partially-typed-const-group requires a declaration and type information",
		)
	}
	if declaration.Tok != token.CONST || !declaration.Lparen.IsValid() {
		return nil, nil
	}
	groups, err := constantGroups(ctx, declaration.Specs)
	if err != nil {
		return nil, err
	}
	findings := make([]Finding, 0)
	for _, group := range groups {
		finding, found, err := partiallyTypedGroup(ctx, group)
		if err != nil {
			return nil, err
		}
		if found {
			findings = append(findings, finding)
		}
	}
	return findings, nil
}

// constantGroups splits specifications into runs on consecutive lines, as
// Staticcheck's GroupSpecs does.
func constantGroups(ctx *TypesContext, specifications []ast.Spec) ([][]*ast.ValueSpec, error) {
	content := ctx.File().Bytes()
	groups := make([][]*ast.ValueSpec, 0)
	previousEnd := -1
	for _, specification := range specifications {
		value := specification.(*ast.ValueSpec)
		range_, err := ctx.Range(value)
		if err != nil {
			return nil, err
		}
		if previousEnd < 0 ||
			bytes.Count(content[previousEnd:range_.Start], []byte("\n")) != 1 {
			groups = append(groups, nil)
		}
		groups[len(groups) - 1] = append(groups[len(groups) - 1], value)
		previousEnd = range_.End
	}
	return groups, nil
}

func partiallyTypedGroup(ctx *TypesContext, group []*ast.ValueSpec) (Finding, bool, error) {
	if len(group) < 2 || group[0].Type == nil {
		return Finding{}, false, nil
	}
	info := ctx.Info()
	firstType := info.TypeOf(group[0].Values[0])
	for index, specification := range group {
		if index > 0 && specification.Type != nil ||
			len(specification.Names) != 1 ||
			len(specification.Values) != 1 ||
			!literalConstantValue(specification.Values[0]) ||
			!types.ConvertibleTo(info.TypeOf(specification.Values[0]), firstType) {
			return Finding{}, false, nil
		}
	}
	firstRange, err := ctx.Range(group[0])
	if err != nil {
		return Finding{}, false, err
	}
	finding := Finding{
		MessageKey: "partially-typed-const-group",
		Message: "only the first constant in this group has an explicit type",
		Range: firstRange,
		Help: "write the type on every constant, or separate the constants that should stay untyped",
	}
	target, ok := firstType.Underlying().(*types.Basic)
	for _, specification := range group[1:] {
		if !ok || !constantFitsBasic(info.Types[specification.Values[0]].Value, target) {
			return finding, true, nil
		}
	}
	typeRange, err := ctx.Range(group[0].Type)
	if err != nil {
		return Finding{}, false, err
	}
	typeText := string(ctx.File().Bytes()[typeRange.Start:typeRange.End])
	edits := make([]Edit, 0, len(group) - 1)
	for _, specification := range group[1:] {
		nameRange, err := ctx.Range(specification.Names[0])
		if err != nil {
			return Finding{}, false, err
		}
		edits = append(
			edits,
			Edit{
				Range: source.Range{Start: nameRange.End, End: nameRange.End},
				NewText: " " + typeText,
			},
		)
	}
	finding.Fixes = []Fix{{Name: typeEveryConstantFix, Safety: FixSuggestion, Edits: edits}}
	return finding, true, nil
}

// constantFitsBasic reports whether an untyped constant can be declared with
// the basic type, so that writing the type on its declaration compiles.
// Platform-sized integers use the 32-bit range, which fits every target.
func constantFitsBasic(value constant.Value, target *types.Basic) bool {
	flags := target.Info()
	switch {
	case flags & types.IsString != 0:
		return value.Kind() == constant.String
	case flags & types.IsInteger != 0:
		integer := constant.ToInt(value)
		minimum, maximum := portableIntegerRange(target)
		return integer.Kind() == constant.Int &&
			!constant.Compare(integer, token.LSS, minimum) &&
			!constant.Compare(integer, token.GTR, maximum)
	case flags & types.IsFloat != 0:
		return value.Kind() == constant.Int || value.Kind() == constant.Float
	default:
		return flags & types.IsComplex != 0 && value.Kind() != constant.String
	}
}

func portableIntegerRange(target *types.Basic) (constant.Value, constant.Value) {
	switch target.Kind() {
	case types.Int:
		return constant.MakeInt64(math.MinInt32), constant.MakeInt64(math.MaxInt32)
	case types.Uint, types.Uintptr:
		return constant.MakeUint64(0), constant.MakeUint64(math.MaxUint32)
	}
	minimum, maximum, _ := integerTypeExtremes(target)
	return minimum, maximum
}

// literalConstantValue reports whether the value is a basic literal, possibly
// behind a unary operator, which is untyped by itself.
func literalConstantValue(value ast.Expr) bool {
	if unary, ok := value.(*ast.UnaryExpr); ok {
		value = unary.X
	}
	_, ok := value.(*ast.BasicLit)
	return ok
}
