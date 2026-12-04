package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

type structLiteralConversionRule struct{}

const structLiteralConversionFix = "convert-struct-value"

// NewStructLiteralConversionRule constructs the rule for struct literals
// that copy every field of a value whose struct type has identical fields.
func NewStructLiteralConversionRule() Rule {
	return structLiteralConversionRule{}
}

func (structLiteralConversionRule) Metadata() Metadata {
	return Metadata{
		ID: "struct-literal-conversion",
		Summary: "detects struct literals that copy every field of a value of another struct type with identical fields",
		Documentation: "Two struct types whose fields have the same names, types, and order, ignoring tags, convert to each other directly. A composite literal that copies every field of one such value into the other type spells that conversion out field by field, and a field later added to both types must also be added to the literal. This is Staticcheck's S1016.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeFile},
		Categories: []Category{CategoryStyle, CategoryComplexity},
		Fixes: []FixMetadata{
			{
				Name: structLiteralConversionFix,
				Description: "replace the struct literal with a conversion of the copied value",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"The copied value must be a variable named by an identifier whose type is a defined struct type or an alias of one; fields copied from a pointer, a call, or a nested selector are not reported.",
			"Both struct types must be declared in the same package, because types in different packages that match only by coincidence can stop matching when one of them gains a field.",
			"Literals whose address is taken, such as &T{v.a, v.b}, are not reported because a conversion cannot be addressed; Staticcheck also reports the form wrapped in parentheses, &(T{v.a, v.b}).",
			"Literals with an elided type inside another composite literal are not reported.",
			"A copy into the same type is not reported even when one side names it through an alias; Staticcheck reports that form.",
			"A diagnostic has no automatic fix when replacing the literal would discard a comment.",
		},
		Examples: []Example{
			{
				Title: "Convert the value instead of copying its fields",
				Incorrect: "response := Response{ID: record.ID, Name: record.Name}",
				Correct: "response := Response(record)",
			},
		},
	}
}

func (structLiteralConversionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok {
		return nil, fmt.Errorf("struct-literal-conversion requires a file")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("struct-literal-conversion requires type information")
	}
	addressed := make(map[*ast.CompositeLit]bool)
	findings := make([]Finding, 0)
	var walkErr error
	ast.Inspect(
		file,
		func(current ast.Node) bool {
			if walkErr != nil {
				return false
			}
			switch current := current.(type) {
			case *ast.UnaryExpr:
				if literal, isLiteral := ast.Unparen(current.X).(*ast.CompositeLit);
					isLiteral && current.Op == token.AND {
					addressed[literal] = true
				}
			case *ast.CompositeLit:
				if addressed[current] {
					return true
				}
				finding, found, err := structLiteralConversionFinding(ctx, current)
				if err != nil {
					walkErr = err
					return false
				}
				if found {
					findings = append(findings, finding)
				}
			}
			return true
		},
	)
	if walkErr != nil {
		return nil, walkErr
	}
	return findings, nil
}

func structLiteralConversionFinding(
	ctx *TypesContext,
	literal *ast.CompositeLit,
) (Finding, bool, error) {
	info := ctx.Info()
	conversion, found := structLiteralConversionSource(info, literal)
	if !found {
		return Finding{}, false, nil
	}
	literalRange, err := ctx.Range(literal)
	if err != nil {
		return Finding{}, false, err
	}
	typeSource, _ := ctx.File().Slice(
		nestedSourceRange(literalRange, literal.Pos(), literal.Type),
	)
	qualifier := func(package_ *types.Package) string {
		if package_ == ctx.Package() {
			return ""
		}
		return package_.Name()
	}
	replacement := typeSource + "(" + conversion.source.Name + ")"
	finding := Finding{
		MessageKey: "struct-literal-conversion",
		Message: fmt.Sprintf(
			"struct literal copies every field of %s (type %s) into %s",
			conversion.source.Name,
			types.TypeString(conversion.sourceType, qualifier),
			types.TypeString(conversion.targetType, qualifier),
		),
		Range: literalRange,
		Help: "convert the value with " + replacement,
	}
	if commentsOutsideRetainedRanges(ctx.File().Comments(), literalRange) {
		finding.WithheldFixes = commentWithheldFix(
			structLiteralConversionFix,
			"replacing the struct literal would remove comments",
		)
		return finding, true, nil
	}
	finding.Fixes = []Fix{
		{
			Name: structLiteralConversionFix,
			Safety: FixSafe,
			Edits: []Edit{{Range: literalRange, NewText: replacement}},
		},
	}
	return finding, true, nil
}

type structLiteralConversion struct {
	source *ast.Ident
	sourceType types.Type
	targetType types.Type
}

// structLiteralConversionSource reports the variable whose fields the
// literal copies when every field of the literal's struct type is set, in
// order or by key, from the same-named field of one variable whose type is a
// different defined struct type of the same package with identical fields.
func structLiteralConversionSource(
	info *types.Info,
	literal *ast.CompositeLit,
) (structLiteralConversion, bool) {
	none := structLiteralConversion{}
	if literal.Type == nil || len(literal.Elts) == 0 {
		return none, false
	}
	targetType := info.TypeOf(literal.Type)
	targetNamed := structLiteralNamedType(targetType)
	if targetNamed == nil {
		return none, false
	}
	targetStruct, isStruct := targetType.Underlying().(*types.Struct)
	if !isStruct || targetStruct.NumFields() != len(literal.Elts) {
		return none, false
	}
	var source *ast.Ident
	var sourceObject types.Object
	for index, element := range literal.Elts {
		fieldName := targetStruct.Field(index).Name()
		value := element
		if keyed, isKeyed := element.(*ast.KeyValueExpr); isKeyed {
			fieldName = types.ExprString(keyed.Key)
			value = keyed.Value
		}
		selector, isSelector := value.(*ast.SelectorExpr)
		if !isSelector || selector.Sel.Name != fieldName {
			return none, false
		}
		identifier, isIdentifier := selector.X.(*ast.Ident)
		if !isIdentifier {
			return none, false
		}
		object, isVariable := info.ObjectOf(identifier).(*types.Var)
		if !isVariable || source != nil && types.Object(object) != sourceObject {
			return none, false
		}
		source, sourceObject = identifier, object
	}
	sourceType := sourceObject.Type()
	sourceNamed := structLiteralNamedType(sourceType)
	if sourceNamed == nil ||
		sourceNamed.Obj().Pkg() != targetNamed.Obj().Pkg() ||
		types.Identical(sourceType, targetType) {
		return none, false
	}
	sourceStruct, isStruct := sourceType.Underlying().(*types.Struct)
	if !isStruct || !types.IdenticalIgnoreTags(targetStruct, sourceStruct) {
		return none, false
	}
	return structLiteralConversion{
		source: source,
		sourceType: sourceType,
		targetType: targetType,
	}, true
}

// nestedSourceRange maps a node inside an already mapped outer node, which
// starts at outerStart, to its source range by its offset from that start.
func nestedSourceRange(outer source.Range, outerStart token.Pos, node ast.Node) source.Range {
	return source.Range{
		Start: outer.Start + int(node.Pos() - outerStart),
		End: outer.Start + int(node.End() - outerStart),
	}
}

// structLiteralNamedType returns the defined type a type names directly or
// through an alias, or nil for every other type.
func structLiteralNamedType(type_ types.Type) *types.Named {
	named, _ := types.Unalias(type_).(*types.Named)
	return named
}
