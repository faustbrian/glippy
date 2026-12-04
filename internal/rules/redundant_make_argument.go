package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type redundantMakeArgumentRule struct{}

const redundantMakeArgumentFix = "remove-make-argument"

// NewRedundantMakeArgumentRule constructs the rule for make calls that pass
// a size argument equal to its default.
func NewRedundantMakeArgumentRule() Rule {
	return redundantMakeArgumentRule{}
}

func (redundantMakeArgumentRule) Metadata() Metadata {
	return Metadata{
		ID: "redundant-make-argument",
		Summary: "detects make calls that pass a size argument equal to its default",
		Documentation: "The make builtin has defaults for its size arguments: a channel is unbuffered unless a buffer size is given, and a slice's capacity is its length unless a capacity is given. make(chan T, 0) and make([]T, n, n) spell out those defaults, and the extra argument suggests a buffer or spare capacity that is not there. This is Staticcheck's S1019.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: redundantMakeArgumentFix,
				Description: "remove the size argument that equals make's default",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"A channel buffer size is reported only when it is written as an integer literal with the value zero; a named constant of zero may be platform-specific or a debugging value.",
			"A zero size hint for a map is not reported, matching Staticcheck.",
			"A slice capacity is reported only when it is written the same way as the length and both are free of side effects: identifiers, literals, field and package selectors, indexing, slicing, type assertions, dereferences, operators other than channel receives, conversions, and len, cap, min, and max calls. Staticcheck also reports repeated function calls such as make([]T, f(), f()) and receives such as make([]T, <-ch, <-ch), whose two evaluations can return different values, and sizes such as function literals that Glippy does not compare.",
			"A diagnostic has no automatic fix when removing the argument would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Leave out the default capacity",
				Incorrect: "buffer := make([]byte, size, size)",
				Correct: "buffer := make([]byte, size)",
			},
			{
				Title: "Leave out the default channel buffer size",
				Incorrect: "done := make(chan struct{}, 0)",
				Correct: "done := make(chan struct{})",
			},
		},
	}
}

func (redundantMakeArgumentRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("redundant-make-argument requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("redundant-make-argument requires type information")
	}
	info := ctx.Info()
	function, isIdentifier := ast.Unparen(call.Fun).(*ast.Ident)
	if !isIdentifier {
		return nil, nil
	}
	builtin, isBuiltin := info.Uses[function].(*types.Builtin)
	if !isBuiltin || builtin.Name() != "make" {
		return nil, nil
	}
	switch {
	case len(call.Args) == 2 &&
		zeroSizeLiteral(info, call.Args[1]) &&
		channelCoreType(info.TypeOf(call.Args[0])):
		return redundantMakeArgumentFinding(
			ctx,
			call,
			"a zero buffer size is the default for make with a channel type",
		)
	case len(call.Args) == 3 && repeatableSameExpression(info, call.Args[1], call.Args[2]):
		return redundantMakeArgumentFinding(
			ctx,
			call,
			"a capacity equal to the length is the default for make with a slice type",
		)
	default:
		return nil, nil
	}
}

// redundantMakeArgumentFinding reports the call's last argument and removes
// it together with the comma that separates it from the argument before.
func redundantMakeArgumentFinding(
	ctx *TypesContext,
	call *ast.CallExpr,
	message string,
) ([]Finding, error) {
	callRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	last := len(call.Args) - 1
	removedRange := nestedSourceRange(callRange, call.Pos(), call.Args[last])
	removedRange.Start = callRange.Start + int(call.Args[last - 1].End() - call.Pos())
	kept := make([]string, 0, last)
	for _, argument := range call.Args[:last] {
		text, _ := ctx.File().Slice(nestedSourceRange(callRange, call.Pos(), argument))
		lines := strings.Split(text, "\n")
		for index, line := range lines {
			lines[index] = strings.TrimSpace(line)
		}
		kept = append(kept, strings.Join(lines, " "))
	}
	finding := Finding{
		MessageKey: "redundant-make-argument",
		Message: message,
		Range: nestedSourceRange(callRange, call.Pos(), call.Args[last]),
		Help: "use make(" + strings.Join(kept, ", ") + ")",
	}
	if commentsOutsideRetainedRanges(ctx.File().Comments(), removedRange) {
		finding.WithheldFixes = commentWithheldFix(
			redundantMakeArgumentFix,
			"removing the argument would remove comments",
		)
		return []Finding{finding}, nil
	}
	finding.Fixes = []Fix{
		{
			Name: redundantMakeArgumentFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: removedRange, NewText: ""}},
		},
	}
	return []Finding{finding}, nil
}

// zeroSizeLiteral reports whether an expression is an integer literal,
// optionally signed or parenthesized, whose value is zero.
func zeroSizeLiteral(info *types.Info, expression ast.Expr) bool {
	value := info.Types[expression].Value
	if value == nil || value.Kind() != constant.Int || constant.Sign(value) != 0 {
		return false
	}
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.BasicLit:
			return current.Kind == token.INT
		case *ast.UnaryExpr:
			if current.Op != token.ADD && current.Op != token.SUB {
				return false
			}
			expression = current.X
		default:
			return false
		}
	}
}

// channelCoreType reports whether a type is a channel, or a type parameter
// whose constraint has type terms that all have channel underlying types.
func channelCoreType(type_ types.Type) bool {
	if parameter, isParameter := types.Unalias(type_).(*types.TypeParam); isParameter {
		terms, channels := channelConstraintTerms(parameter.Constraint())
		return terms > 0 && channels
	}
	_, isChannel := type_.Underlying().(*types.Chan)
	return isChannel
}

// channelConstraintTerms counts a constraint's type terms, including those of
// embedded interfaces, and reports whether every term has a channel
// underlying type. A type parameter's constraint is always an interface.
func channelConstraintTerms(constraint types.Type) (int, bool) {
	count := 0
	for embedded := range constraint.Underlying().(*types.Interface).EmbeddedTypes() {
		terms := []types.Type{embedded}
		if union, isUnion := embedded.(*types.Union); isUnion {
			terms = terms[:0]
			for term := range union.Terms() {
				terms = append(terms, term.Type())
			}
		}
		for _, term := range terms {
			if _, isInterface := term.Underlying().(*types.Interface); isInterface {
				nested, channels := channelConstraintTerms(term)
				if !channels {
					return count, false
				}
				count += nested
				continue
			}
			if _, isChannel := term.Underlying().(*types.Chan); !isChannel {
				return count, false
			}
			count++
		}
	}
	return count, true
}

// repeatableSameExpression reports whether two expressions are spelled the
// same, ignoring parentheses, refer to the same objects, and can be
// evaluated once instead of twice without changing the program: they call
// only conversions and the len, cap, min, and max builtins and receive from
// no channel. Type assertions, indexing, slicing, and dereferences can
// panic, but the first evaluation panics in exactly the same case.
func repeatableSameExpression(info *types.Info, first, second ast.Expr) bool {
	first, second = ast.Unparen(first), ast.Unparen(second)
	switch left := first.(type) {
	case *ast.Ident:
		right, ok := second.(*ast.Ident)
		return ok &&
			info.ObjectOf(left) != nil &&
			info.ObjectOf(left) == info.ObjectOf(right)
	case *ast.BasicLit:
		right, ok := second.(*ast.BasicLit)
		return ok && left.Kind == right.Kind && left.Value == right.Value
	case *ast.SelectorExpr:
		right, ok := second.(*ast.SelectorExpr)
		return ok &&
			repeatableSameExpression(info, left.Sel, right.Sel) &&
			repeatableSameExpression(info, left.X, right.X)
	case *ast.StarExpr:
		right, ok := second.(*ast.StarExpr)
		return ok && repeatableSameExpression(info, left.X, right.X)
	case *ast.UnaryExpr:
		right, ok := second.(*ast.UnaryExpr)
		return ok &&
			left.Op == right.Op &&
			left.Op != token.ARROW &&
			repeatableSameExpression(info, left.X, right.X)
	case *ast.BinaryExpr:
		right, ok := second.(*ast.BinaryExpr)
		return ok &&
			left.Op == right.Op &&
			repeatableSameExpression(info, left.X, right.X) &&
			repeatableSameExpression(info, left.Y, right.Y)
	case *ast.IndexExpr:
		right, ok := second.(*ast.IndexExpr)
		return ok &&
			repeatableSameExpression(info, left.X, right.X) &&
			repeatableSameExpression(info, left.Index, right.Index)
	case *ast.SliceExpr:
		right, ok := second.(*ast.SliceExpr)
		return ok &&
			left.Slice3 == right.Slice3 &&
			repeatableSameExpression(info, left.X, right.X) &&
			repeatableSameOptional(info, left.Low, right.Low) &&
			repeatableSameOptional(info, left.High, right.High) &&
			repeatableSameOptional(info, left.Max, right.Max)
	case *ast.TypeAssertExpr:
		right, ok := second.(*ast.TypeAssertExpr)
		return ok &&
			left.Type != nil &&
			right.Type != nil &&
			types.Identical(info.TypeOf(left.Type), info.TypeOf(right.Type)) &&
			repeatableSameExpression(info, left.X, right.X)
	case *ast.CallExpr:
		right, ok := second.(*ast.CallExpr)
		if !ok ||
			!repeatableCallee(info, left.Fun) ||
			!repeatableSameExpression(info, left.Fun, right.Fun) ||
			len(left.Args) != len(right.Args) ||
			left.Ellipsis.IsValid() ||
			right.Ellipsis.IsValid() {
			return false
		}
		for index := range left.Args {
			if !repeatableSameExpression(info, left.Args[index], right.Args[index]) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

// repeatableSameOptional compares optional slice indexes, which match when
// both are absent or both are the same repeatable expression.
func repeatableSameOptional(info *types.Info, first, second ast.Expr) bool {
	if first == nil || second == nil {
		return first == second
	}
	return repeatableSameExpression(info, first, second)
}

// repeatableCallee reports whether a call's function is a type, which makes
// the call a conversion, or one of the side-effect-free builtins len, cap,
// min, and max.
func repeatableCallee(info *types.Info, function ast.Expr) bool {
	if info.Types[function].IsType() {
		return true
	}
	identifier, ok := ast.Unparen(function).(*ast.Ident)
	if !ok {
		return false
	}
	builtin, ok := info.Uses[identifier].(*types.Builtin)
	if !ok {
		return false
	}
	switch builtin.Name() {
	case "len", "cap", "min", "max":
		return true
	default:
		return false
	}
}
