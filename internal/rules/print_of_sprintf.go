package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"strings"
)

type printOfSprintfRule struct{}

const printOfSprintfFix = "use-format-variant"

// printOfSprintfOutput classifies how a print function writes the single
// string it receives, compared with the formatting variant that replaces it.
type printOfSprintfOutput int

const (
	// printOfSprintfVerbatim functions write the string unchanged, as the
	// formatting variant writes its formatted text.
	printOfSprintfVerbatim printOfSprintfOutput = iota
	// printOfSprintfAddsNewline functions always append a newline, to the
	// output and, for Panicln, to the panic value, which the formatting
	// variant does not.
	printOfSprintfAddsNewline
	// printOfSprintfEndsLine functions append a newline, and their
	// formatting variant appends one only when the text does not already
	// end with one.
	printOfSprintfEndsLine
)

// printOfSprintfTarget is one print function or method with a formatting
// variant.
type printOfSprintfTarget struct {
	alternative string
	output printOfSprintfOutput
	// literalFormat limits reports to a Sprintf format written as a string
	// literal, as Staticcheck does for the fmt functions that add a newline.
	literalFormat bool
	// textIndex is the position of the text argument.
	textIndex int
}

// printOfSprintfFunctions maps the package functions Staticcheck's S1038
// covers to their formatting variants.
var printOfSprintfFunctions = map[string]map[string]printOfSprintfTarget{
	"fmt": {
		"Print": {alternative: "Printf"},
		"Sprint": {alternative: "Sprintf"},
		"Fprint": {alternative: "Fprintf", textIndex: 1},
		"Println": {
			alternative: "Printf",
			output: printOfSprintfAddsNewline,
			literalFormat: true,
		},
		"Sprintln": {
			alternative: "Sprintf",
			output: printOfSprintfAddsNewline,
			literalFormat: true,
		},
		"Fprintln": {
			alternative: "Fprintf",
			output: printOfSprintfAddsNewline,
			literalFormat: true,
			textIndex: 1,
		},
	},
	"log": {
		"Fatal": {alternative: "Fatalf"},
		"Panic": {alternative: "Panicf"},
		"Print": {alternative: "Printf"},
		"Fatalln": {alternative: "Fatalf", output: printOfSprintfEndsLine},
		"Panicln": {alternative: "Panicf", output: printOfSprintfAddsNewline},
		"Println": {alternative: "Printf", output: printOfSprintfEndsLine},
	},
}

// printOfSprintfMethods maps the methods Staticcheck's S1038 covers, by
// their full name, to their formatting variants.
var printOfSprintfMethods = map[string]printOfSprintfTarget{
	"(*testing.common).Error": {alternative: "Errorf", output: printOfSprintfEndsLine},
	"(testing.TB).Error": {alternative: "Errorf", output: printOfSprintfEndsLine},
	"(*testing.common).Fatal": {alternative: "Fatalf", output: printOfSprintfEndsLine},
	"(testing.TB).Fatal": {alternative: "Fatalf", output: printOfSprintfEndsLine},
	"(*testing.common).Log": {alternative: "Logf", output: printOfSprintfEndsLine},
	"(testing.TB).Log": {alternative: "Logf", output: printOfSprintfEndsLine},
	"(*testing.common).Skip": {alternative: "Skipf", output: printOfSprintfEndsLine},
	"(testing.TB).Skip": {alternative: "Skipf", output: printOfSprintfEndsLine},
	"(*log.Logger).Fatal": {alternative: "Fatalf"},
	"(*log.Logger).Fatalln": {alternative: "Fatalf", output: printOfSprintfEndsLine},
	"(*log.Logger).Panic": {alternative: "Panicf"},
	"(*log.Logger).Panicln": {alternative: "Panicf", output: printOfSprintfAddsNewline},
	"(*log.Logger).Print": {alternative: "Printf"},
	"(*log.Logger).Println": {alternative: "Printf", output: printOfSprintfEndsLine},
}

// NewPrintOfSprintfRule constructs the rule for print calls whose only text
// argument is a fmt.Sprintf call.
func NewPrintOfSprintfRule() Rule {
	return printOfSprintfRule{}
}

func (printOfSprintfRule) Metadata() Metadata {
	return Metadata{
		ID: "print-of-sprintf",
		Summary: "detects print calls that only pass on the result of fmt.Sprintf",
		Documentation: "fmt.Print, log.Println, t.Error, and similar functions have a variant such as fmt.Printf, log.Printf, or t.Errorf that takes a format and its arguments. Formatting the text with fmt.Sprintf first and passing the result to the plain function builds an extra string and hides the format from tools such as vet's printf check. This is Staticcheck's S1038.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle, CategoryPerformance},
		Fixes: []FixMetadata{
			{
				Name: printOfSprintfFix,
				Description: "call the formatting variant with the format and arguments of fmt.Sprintf",
				Safety: FixSafe,
			},
		},
		KnownLimitations: []string{
			"Only the functions and methods Staticcheck's S1038 covers are reported: fmt.Print, Sprint, Fprint and their ln forms, the log package and *log.Logger Print, Fatal, Panic and their ln forms, and the Error, Fatal, Log, and Skip methods of the testing types and testing.TB. A method is reported only when its formatting variant comes from the same type, so a type that embeds *testing.T and overrides one of the two is left alone.",
			"fmt.Println, Sprintln, and Fprintln are reported only when the format is a string literal, as in Staticcheck, because the caller of an outside format cannot know whether it already ends with a newline.",
			"The ln forms add a newline that the formatting variant does not, and log.Println, log.Fatalln, and the testing methods add one only when the text lacks it. The fix keeps the output identical: where the newline matters it appends \\n to the format, which needs an interpreted string literal format that uses every argument and has no explicit argument index. For log and testing, the format stays unchanged when its text cannot end with a newline: it ends in literal text other than a newline, or its last directive formats a number or boolean with a verb other than %c, or quotes or hex-encodes a string. In any other case the diagnostic has no fix.",
			"The fix replaces calls through testing.TB with the formatting method of the same interface; an implementation that embeds testing.TB and overrides only one of the two methods would see a different method called.",
			"Two side effects outside the printed text can change. A logger whose output is io.Discard skips formatting in the variant, so String, Error, or Format methods of the arguments no longer run. A testing method called on *testing.F inside a fuzz target panics with a message that names the method, which then names the formatting variant.",
			"A diagnostic has no automatic fix when the fix would remove a comment, or when the function is reached through a dot import where its formatting variant does not name the same package's function at the call. When unnecessary-sprintf or unnecessary-format also reports the inner fmt.Sprintf call, the two fixes overlap and the fix coordinator applies neither.",
		},
		Examples: []Example{
			{
				Title: "Call the formatting variant",
				Incorrect: "t.Error(fmt.Sprintf(\"got %d, want %d\", got, want))",
				Correct: "t.Errorf(\"got %d, want %d\", got, want)",
			},
		},
	}
}

func (printOfSprintfRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("print-of-sprintf requires a call expression")
	}
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("print-of-sprintf requires type information")
	}
	target, found := printOfSprintfCallTarget(ctx.Info(), call)
	if !found || len(call.Args) != target.textIndex + 1 {
		return nil, nil
	}
	argument := call.Args[target.textIndex]
	inner, isCall := ast.Unparen(argument).(*ast.CallExpr)
	if !isCall || !isStandardFunction(ctx.Info(), inner.Fun, "fmt", "Sprintf") {
		return nil, nil
	}
	formatLiteral, isLiteral := ast.Unparen(inner.Args[0]).(*ast.BasicLit)
	if target.literalFormat && (!isLiteral || formatLiteral.Kind != token.STRING) {
		return nil, nil
	}
	callRange, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	selector, _ := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	name := target.alternative
	if selector != nil {
		receiverRange, err := ctx.Range(selector.X)
		if err != nil {
			return nil, err
		}
		receiver, _ := ctx.File().Slice(receiverRange)
		name = receiver + "." + target.alternative
	}
	finding := Finding{
		MessageKey: "print-of-sprintf",
		Message: "use " + name + " instead of formatting the text with fmt.Sprintf first",
		Range: callRange,
		Help: "pass the format and its arguments to " + name,
	}
	// The function's name is renamed in place: the selector of a qualified
	// call, or the bare name through a dot import when the formatting
	// variant is reachable under its own name there.
	var variant *ast.Ident
	switch function := ast.Unparen(call.Fun).(type) {
	case *ast.SelectorExpr:
		variant = function.Sel
	case *ast.Ident:
		called, _ := ctx.Info().ObjectOf(function).(*types.Func)
		if called != nil &&
			called.Pkg() != nil &&
			dotImportedFunction(
				ctx,
				function.Pos(),
				called.Pkg().Path(),
				target.alternative,
			) {
			variant = function
		}
	}
	if variant == nil {
		return []Finding{finding}, nil
	}
	appendNewline, fixable := printOfSprintfNewline(ctx.Info(), target, inner)
	if !fixable {
		return []Finding{finding}, nil
	}
	keptBefore, err := ctx.PositionRange(call.Pos(), argument.Pos())
	if err != nil {
		return nil, err
	}
	keptArguments, err := ctx.PositionRange(inner.Lparen + 1, inner.Rparen)
	if err != nil {
		return nil, err
	}
	keptAfter, err := ctx.PositionRange(call.Rparen, call.End())
	if err != nil {
		return nil, err
	}
	if commentsOutsideRetainedRanges(
		ctx.File().Comments(),
		callRange,
		keptBefore,
		keptArguments,
		keptAfter,
	) {
		finding.WithheldFixes = commentWithheldFix(
			printOfSprintfFix,
			"removing the fmt.Sprintf call would remove comments",
		)
		return []Finding{finding}, nil
	}
	nameRange, err := ctx.Range(variant)
	if err != nil {
		return nil, err
	}
	openRange, err := ctx.PositionRange(argument.Pos(), inner.Lparen + 1)
	if err != nil {
		return nil, err
	}
	closeRange, err := ctx.PositionRange(inner.Rparen, call.Rparen)
	if err != nil {
		return nil, err
	}
	edits := []Edit{
		{Range: nameRange, NewText: target.alternative},
		{Range: openRange, NewText: ""},
	}
	if appendNewline {
		quoteRange, err := ctx.PositionRange(formatLiteral.End() - 1, formatLiteral.End())
		if err != nil {
			return nil, err
		}
		edits = append(edits, Edit{Range: quoteRange, NewText: `\n"`})
	}
	edits = append(edits, Edit{Range: closeRange, NewText: ""})
	finding.Fixes = []Fix{{Name: printOfSprintfFix, Safety: FixSafe, Edits: edits}}
	return []Finding{finding}, nil
}

// printOfSprintfCallTarget finds the formatting variant of the called
// function or method and the index of its text argument.
func printOfSprintfCallTarget(info *types.Info, call *ast.CallExpr) (printOfSprintfTarget, bool) {
	selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if isSelector {
		if selection := info.Selections[selector]; selection != nil {
			return printOfSprintfMethodTarget(info, selector, selection)
		}
	}
	for packagePath, functions := range printOfSprintfFunctions {
		for name, target := range functions {
			if isStandardFunction(info, call.Fun, packagePath, name) {
				return target, true
			}
		}
	}
	return printOfSprintfTarget{}, false
}

func printOfSprintfMethodTarget(
	info *types.Info,
	selector *ast.SelectorExpr,
	selection *types.Selection,
) (printOfSprintfTarget, bool) {
	method, isMethod := selection.Obj().(*types.Func)
	if !isMethod || selection.Kind() != types.MethodVal {
		return printOfSprintfTarget{}, false
	}
	target, found := printOfSprintfMethods[method.FullName()]
	if !found {
		return printOfSprintfTarget{}, false
	}
	// The formatting variant must come from the same type as the method,
	// so an embedding type that overrides either one is not reported.
	receiver := info.Types[selector.X]
	alternative, _, _ := types.LookupFieldOrMethod(
		receiver.Type,
		receiver.Addressable(),
		nil,
		target.alternative,
	)
	variant, isFunction := alternative.(*types.Func)
	owner := strings.TrimSuffix(method.FullName(), method.Name())
	if !isFunction || variant.FullName() != owner + target.alternative {
		return printOfSprintfTarget{}, false
	}
	return target, true
}

// printOfSprintfNewline decides how the fix keeps the output identical:
// whether it appends a newline to the format, and whether a fix exists.
func printOfSprintfNewline(
	info *types.Info,
	target printOfSprintfTarget,
	inner *ast.CallExpr,
) (bool, bool) {
	if target.output == printOfSprintfVerbatim {
		return false, true
	}
	value := info.Types[inner.Args[0]].Value
	if value == nil || value.Kind() != constant.String {
		return false, false
	}
	format := constant.StringVal(value)
	if target.output == printOfSprintfEndsLine &&
		printOfSprintfWithoutFinalNewline(info, inner, format) {
		return false, true
	}
	literal, isLiteral := ast.Unparen(inner.Args[0]).(*ast.BasicLit)
	if !isLiteral ||
		literal.Kind != token.STRING ||
		literal.Value[0] != '"' ||
		inner.Ellipsis.IsValid() ||
		!newlineAppendable(format, len(inner.Args) - 1) {
		return false, false
	}
	return true, true
}

// printOfSprintfWithoutFinalNewline reports whether fmt.Sprintf can never
// return text that ends with a newline for these arguments. That holds when
// the format ends in literal text other than a newline, or when its last
// directive formats a value whose text cannot end with one. Unused and
// missing arguments do not matter, because fmt reports them in text that ends
// with a closing parenthesis.
func printOfSprintfWithoutFinalNewline(info *types.Info, inner *ast.CallExpr, format string) bool {
	shape := scanFormat(format)
	if !shape.known {
		return false
	}
	if !shape.endsWithArgument {
		return !shape.endsWithNewline
	}
	if inner.Ellipsis.IsValid() {
		return false
	}
	if shape.operands >= len(inner.Args) {
		return true
	}
	basic, isBasic := types.Unalias(info.TypeOf(inner.Args[shape.operands])).(*types.Basic)
	switch {
	case shape.lastVerb == 'T':
		return true
	case !isBasic:
		return false
	case basic.Info() & types.IsString != 0:
		return strings.ContainsRune("qxX", shape.lastVerb)
	default:
		return shape.lastVerb != 'c'
	}
}
