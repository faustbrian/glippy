package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/types"
	"strings"
)

type sprintfForConversionRule struct{}

const callConversionFunctionFix = "call-conversion-function"

// NewSprintfForConversionRule constructs the rule that reports fmt calls
// formatting one integer, boolean or byte value that a strconv or
// encoding/hex function converts directly.
func NewSprintfForConversionRule() Rule {
	return sprintfForConversionRule{}
}

func (sprintfForConversionRule) Metadata() Metadata {
	return Metadata{
		ID: "sprintf-for-conversion",
		Summary: "detects fmt calls that format one value a strconv or hex function converts directly",
		Documentation: "fmt.Sprintf with one directive and one argument, and fmt.Sprint with one argument, parse the format and box the value into an interface before formatting it. For a value of a predeclared integer or boolean type, or a byte slice or array formatted as hex, a strconv or encoding/hex function produces the same text without that work: strconv.Itoa, strconv.FormatInt or strconv.FormatUint for %d and %v, strconv.FormatUint with base 16 for %x of an unsigned integer, strconv.FormatBool for %t and %v, and hex.EncodeToString for %x of bytes. The rule follows the integer-format, bool-format and hex-format checks of perfsprint v0.10.1.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetPerformance},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: callConversionFunctionFix,
				Description: "replace the fmt call with the strconv or encoding/hex function",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"Only the standard library fmt.Sprintf with one constant directive and one argument, and fmt.Sprint with one argument, are checked; a directive with flags, a width or a precision, and an explicit argument index other than [1], is left alone.",
			"Only values whose type is a predeclared integer or boolean type, or an unnamed byte slice or array, are reported; a defined type can implement fmt.Stringer or fmt.Formatter, which fmt would call, so it is left alone, as is uintptr.",
			"%x of a signed integer and %X are left alone, as perfsprint does; fmt.Sprintf with %s or %v of a string is reported by unnecessary-sprintf.",
			"The fix for an array is offered only when the array is a variable, which hex.EncodeToString can slice; it is withheld when the strconv or hex package name is shadowed or bound to another package, and when it would remove comments.",
		},
		Examples: []Example{
			{
				Title: "Convert an integer directly",
				Incorrect: `label := fmt.Sprintf("%d", count)`,
				Correct: "label := strconv.Itoa(count)",
			},
			{
				Title: "Encode bytes as hex directly",
				Incorrect: `digest := fmt.Sprintf("%x", data)`,
				Correct: "digest := hex.EncodeToString(data)",
			},
		},
	}
}

// conversionFunction describes the direct conversion for one formatted value:
// the function's package, its name, and how the value is written as its
// argument.
type conversionFunction struct {
	packagePath string
	packageName string
	name string
	// wrap is the conversion around the value, such as "int", or empty.
	wrap string
	// suffix follows the value inside the call, such as ", 10".
	suffix string
	// slice reports that the value is an array that must be sliced.
	slice bool
}

func (sprintfForConversionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("sprintf-for-conversion requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("sprintf-for-conversion requires complete type information")
	}
	verb, value, found := singleValueFormat(ctx.Info(), call)
	if !found {
		return nil, nil
	}
	conversion, found := directConversion(verb, ctx.Info().TypeOf(value))
	if !found {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	qualified := conversion.packageName + "." + conversion.name
	finding := Finding{
		MessageKey: "formatting-conversion",
		Message: "formatting one value with fmt is slower than " + qualified,
		Range: range_,
		Help: "call " + qualified + " instead",
	}
	if conversion.slice && !isVariable(ctx.Info(), value) {
		return []Finding{finding}, nil
	}
	valueRange, err := ctx.Range(value)
	if err != nil {
		return nil, err
	}
	if commentsOutsideRetainedRange(ctx.File().Comments(), range_, valueRange) {
		finding.WithheldFixes = []WithheldFix{
			{
				Name: callConversionFunctionFix,
				Reason: FixWithheldComments,
				Message: "replacing this formatting call would remove comments",
			},
		}
		return []Finding{finding}, nil
	}
	name, bound := importedPackageName(
		ctx,
		ctx.Syntax(),
		call.Pos(),
		conversion.packagePath,
		conversion.packageName,
	)
	if !bound {
		return []Finding{finding}, nil
	}
	argument, _ := ctx.File().Slice(valueRange)
	switch {
	case conversion.wrap != "":
		argument = conversion.wrap + "(" + argument + ")"
	case conversion.slice:
		argument += "[:]"
	}
	finding.Fixes = []Fix{
		{
			Name: callConversionFunctionFix,
			Safety: FixSuggestion,
			Edits: []Edit{
				{
					Range: range_,
					NewText: name +
						"." +
						conversion.name +
						"(" +
						argument +
						conversion.suffix +
						")",
				},
			},
			RequiredImports: []ImportRequirement{
				{Path: conversion.packagePath, Name: name},
			},
		},
	}
	return []Finding{finding}, nil
}

// singleValueFormat returns the verb and argument of fmt.Sprintf with one
// constant directive and one argument, or of fmt.Sprint with one argument,
// which formats it as %v. A leading explicit index [1] is dropped.
func singleValueFormat(info *types.Info, call *ast.CallExpr) (string, ast.Expr, bool) {
	if call.Ellipsis.IsValid() {
		return "", nil, false
	}
	if len(call.Args) == 1 && isStandardFunction(info, call.Fun, "fmt", "Sprint") {
		return "%v", call.Args[0], true
	}
	if len(call.Args) != 2 || !isStandardFunction(info, call.Fun, "fmt", "Sprintf") {
		return "", nil, false
	}
	format := info.Types[call.Args[0]].Value
	if format == nil || format.Kind() != constant.String {
		return "", nil, false
	}
	verb := constant.StringVal(format)
	if strings.HasPrefix(verb, "%[1]") {
		verb = "%" + verb[len("%[1]"):]
	}
	return verb, call.Args[1], true
}

// directConversion returns the strconv or encoding/hex function that formats
// a value of type_ as verb does.
func directConversion(verb string, type_ types.Type) (conversionFunction, bool) {
	strconvFunction := func(name, wrap, suffix string) (conversionFunction, bool) {
		return conversionFunction{
			packagePath: "strconv",
			packageName: "strconv",
			name: name,
			wrap: wrap,
			suffix: suffix,
		}, true
	}
	integerVerb := verb == "%d" || verb == "%v"
	base := ", 10"
	if verb == "%x" {
		base = ", 16"
	}
	switch {
	case isPredeclared(type_, types.Int) && integerVerb:
		return strconvFunction("Itoa", "", "")
	case isPredeclared(type_, types.Int8, types.Int16, types.Int32) && integerVerb:
		return strconvFunction("Itoa", "int", "")
	case isPredeclared(type_, types.Int64) && integerVerb:
		return strconvFunction("FormatInt", "", ", 10")
	case isPredeclared(type_, types.Uint, types.Uint8, types.Uint16, types.Uint32) &&
		(integerVerb || verb == "%x"):
		return strconvFunction("FormatUint", "uint64", base)
	case isPredeclared(type_, types.Uint64) && (integerVerb || verb == "%x"):
		return strconvFunction("FormatUint", "", base)
	case isPredeclared(type_, types.Bool) && (verb == "%t" || verb == "%v"):
		return strconvFunction("FormatBool", "", "")
	}
	if verb != "%x" {
		return conversionFunction{}, false
	}
	hex := conversionFunction{
		packagePath: "encoding/hex",
		packageName: "hex",
		name: "EncodeToString",
	}
	switch bytes := types.Unalias(type_).(type) {
	case *types.Slice:
		return hex, isPredeclared(bytes.Elem(), types.Uint8)
	case *types.Array:
		hex.slice = true
		return hex, isPredeclared(bytes.Elem(), types.Uint8)
	default:
		return conversionFunction{}, false
	}
}

// isPredeclared reports whether type_ is one of the predeclared basic types
// of kinds, directly or through an alias, so it has no methods of its own.
func isPredeclared(type_ types.Type, kinds ...types.BasicKind) bool {
	for _, kind := range kinds {
		if types.Identical(type_, types.Typ[kind]) {
			return true
		}
	}
	return false
}

// isVariable reports whether expression names a variable, which is
// addressable and can therefore be sliced.
func isVariable(info *types.Info, expression ast.Expr) bool {
	identifier, ok := ast.Unparen(expression).(*ast.Ident)
	if !ok {
		return false
	}
	_, variable := info.ObjectOf(identifier).(*types.Var)
	return variable
}
