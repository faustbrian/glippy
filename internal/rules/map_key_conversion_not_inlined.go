package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/ssa"
)

type mapKeyConversionNotInlinedRule struct{}

// NewMapKeyConversionNotInlinedRule constructs the rule for byte slice to
// string conversions that are stored before being used only as map keys.
func NewMapKeyConversionNotInlinedRule() Rule {
	return mapKeyConversionNotInlinedRule{}
}

func (mapKeyConversionNotInlinedRule) Metadata() Metadata {
	return Metadata{
		ID: "map-key-conversion-not-inlined",
		Summary: "detects byte slice to string conversions stored in a variable that is only used to read a map",
		Documentation: "Converting a byte slice to a string copies the bytes, which usually allocates. The compiler skips that copy when the conversion is written directly as the key of a map read, m[string(b)], because the string cannot outlive the lookup. Storing the conversion first, k := string(b) followed by m[k], loses that optimization, so the stored form costs a copy that the inline form does not, even when the key is used several times. The rule reports a conversion to string from a byte slice, or from a type parameter whose type set holds one, when every use of the result is a map read, including a comma-ok read, indexed by a plain variable. Any other use, such as a map write, a delete, a comparison, a call argument, a closure capture, or a value merged with another at a branch, needs the string itself, so the conversion is not reported. This is Staticcheck's SA6001.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireSSA,
		Categories: []Category{CategoryPerformance},
		KnownLimitations: []string{
			"Inlining the conversion reads the byte slice at each lookup, so the suggestion assumes the slice is not changed between the conversion and the lookups; the rule does not check that, as in Staticcheck.",
			"Only conversions to the predeclared string type are reported; a conversion to a named string type used as a map key is not, as in Staticcheck.",
			"A slice of uint8 written without the byte alias is reported, while Staticcheck reports only slices whose element is written as byte or a type defined from it.",
			"Package-level variable initializers are not checked.",
			"No fix is offered because moving the conversion into each lookup changes behavior if the byte slice changes in between.",
		},
		Examples: []Example{
			{
				Title: "Convert in the map index",
				Incorrect: "key := string(name)\ncount := counts[key]",
				Correct: "count := counts[string(name)]",
			},
		},
	}
}

func (mapKeyConversionNotInlinedRule) RequiresSSADebug() {}

func (mapKeyConversionNotInlinedRule) RunSSA(ctx *SSAContext) ([]Finding, error) {
	if ctx == nil || ctx.Function() == nil || ctx.Syntax() == nil {
		return nil, fmt.Errorf(
			"map-key-conversion-not-inlined requires a complete SSA context",
		)
	}
	findings := make([]Finding, 0)
	for _, block := range ctx.Function().Blocks {
		for _, instruction := range block.Instrs {
			conversion := byteSliceStringConversion(instruction)
			if conversion == nil || !onlyPlainMapKeyReads(ctx.Syntax(), conversion) {
				continue
			}
			var site ast.Node
			for _, referrer := range *conversion.Referrers() {
				reference, _ := referrer.(*ssa.DebugRef)
				if reference == nil {
					continue
				}
				call, _ := ast.Unparen(reference.Expr).(*ast.CallExpr)
				if call != nil {
					site = call
				}
			}
			range_, err := ctx.Range(site)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "map-key-conversion-not-inlined",
					Message: "m[string(key)] would be more efficient than k := string(key); m[k]",
					Range: range_,
					Help: "write the conversion in each map index so the compiler can skip the copy",
				},
			)
		}
	}
	return findings, nil
}

// byteSliceStringConversion returns the instruction's value when it converts
// a byte slice, or a type parameter whose type set holds one, to the
// predeclared string type.
func byteSliceStringConversion(instruction ssa.Instruction) ssa.Value {
	var value ssa.Value
	var from types.Type
	switch conversion := instruction.(type) {
	case *ssa.Convert:
		value, from = conversion, conversion.X.Type()
	case *ssa.MultiConvert:
		value, from = conversion, conversion.X.Type()
	default:
		return nil
	}
	if value.Type() != types.Typ[types.String] || !typeSetHoldsByteSlice(from) {
		return nil
	}
	return value
}

// onlyPlainMapKeyReads reports whether the value has at least one use and
// every use is a map read whose index expression is a plain identifier.
func onlyPlainMapKeyReads(syntax ast.Node, value ssa.Value) bool {
	reads := 0
	for _, referrer := range *value.Referrers() {
		if _, debug := referrer.(*ssa.DebugRef); debug {
			continue
		}
		lookup, _ := referrer.(*ssa.Lookup)
		if lookup == nil || lookup.Index != value {
			return false
		}
		index, _ := nodeAtPosition(syntax, lookup.Pos()).(*ast.IndexExpr)
		var key ast.Expr
		if index != nil {
			key = index.Index
		}
		if _, plain := key.(*ast.Ident); !plain {
			return false
		}
		reads++
	}
	return reads > 0
}

// typeSetHoldsByteSlice reports whether the type is a byte slice or a type
// parameter whose type set includes one.
func typeSetHoldsByteSlice(type_ types.Type) bool {
	parameter, ok := type_.(*types.TypeParam)
	if !ok {
		return isByteSliceType(type_)
	}
	return interfaceAdmitsByteSlice(parameter.Constraint().Underlying().(*types.Interface))
}

// interfaceAdmitsByteSlice reports whether every type element of the
// constraint admits a byte slice. Methods do not restrict the element types,
// and a comparable type set never holds a slice.
func interfaceAdmitsByteSlice(constraint *types.Interface) bool {
	if constraint.IsComparable() {
		return false
	}
	for index := range constraint.NumEmbeddeds() {
		if !elementAdmitsByteSlice(constraint.EmbeddedType(index)) {
			return false
		}
	}
	return true
}

func elementAdmitsByteSlice(element types.Type) bool {
	if union, ok := element.(*types.Union); ok {
		for index := range union.Len() {
			if elementAdmitsByteSlice(union.Term(index).Type()) {
				return true
			}
		}
		return false
	}
	if constraint, ok := element.Underlying().(*types.Interface); ok {
		return interfaceAdmitsByteSlice(constraint)
	}
	return isByteSliceType(element)
}

func isByteSliceType(type_ types.Type) bool {
	slice, ok := type_.Underlying().(*types.Slice)
	if !ok {
		return false
	}
	element, ok := slice.Elem().Underlying().(*types.Basic)
	return ok && element.Kind() == types.Uint8
}
