package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"regexp"

	"golang.org/x/tools/go/types/typeutil"
)

const variadicAnySliceNotSpreadID = "variadic-any-slice-not-spread"

// formattingFunctionName matches the print, format and logging method
// names that asasalint excludes, whatever their receiver.
var formattingFunctionName = regexp.MustCompile(
	`^(Print|Fprint|Sprint|Fatal|Panic|Error|Warn|Warning|Info|Debug|Log)(|f|ln)$`,
)

// formattingPackages are the packages whose variadic functions format their
// arguments, so a slice passed as one value is printed as intended.
var formattingPackages = map[string]bool{
	"fmt": true,
	"log": true,
	"log/slog": true,
	"testing": true,
}

type variadicAnySliceNotSpreadRule struct{}

// NewVariadicAnySliceNotSpreadRule constructs the rule for a []any passed
// without ... to a ...any parameter that is forwarded to another call.
func NewVariadicAnySliceNotSpreadRule() Rule {
	return variadicAnySliceNotSpreadRule{}
}

func (variadicAnySliceNotSpreadRule) Metadata() Metadata {
	return Metadata{
		ID: variadicAnySliceNotSpreadID,
		Summary: "detects a []any passed without ... to a ...any parameter that is forwarded",
		Documentation: "A []any passed to a ...any parameter without ... becomes a single argument, so the function receives a one-element slice holding the whole slice. When the function forwards its arguments with args... to another call, that call sees one value instead of the elements the caller collected, which is almost never intended. This rule reports such a call when the callee is declared in the same package and spreads its variadic parameter into a call that is not a print, format or logging function, or into a log/slog function or method that reads key-value pairs, directly or through another such function in the package. The argument must have exactly type []any and be the only variadic argument, as in asasalint.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetSuspicious},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryCorrectness, CategorySuspicious},
		KnownLimitations: []string{
			"Only callees declared in the analysed package are followed, because their bodies show whether the arguments are forwarded; asasalint also reports callees in other packages, whose use of a single []any value may be intended.",
			"A forward into fmt, log or testing, into any function or method named like Print, Printf, Println, Sprint, Fatal, Panic, Error, Warn, Warning, Info, Debug or Log with an f or ln suffix, or into a function whose name ends in f and whose parameter before the variadic one is a string, is not counted, because printing the slice as one value may be intended; printf-arguments checks formatted calls.",
			"A forward into a log/slog function or method that reads key-value pairs, such as slog.Info or Logger.With, counts even though its name looks like a logging function, because slog logs a nested slice in key position as !BADKEY.",
			"A forward through a function value or an interface method with another name counts; a forward that only stores or indexes the arguments does not.",
			"A named slice type, or an argument whose type is only assignable to []any, is not reported, as in asasalint.",
			"No fix is offered, because adding ... changes the call's meaning.",
		},
		Examples: []Example{
			{
				Title: "Spread the collected arguments",
				Incorrect: "func query(sql string, args ...any) error { return db.Exec(sql, args...) }\n\nfunc save(values []any) error { return query(insert, values) }",
				Correct: "func query(sql string, args ...any) error { return db.Exec(sql, args...) }\n\nfunc save(values []any) error { return query(insert, values...) }",
			},
		},
	}
}

func (variadicAnySliceNotSpreadRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("%s requires type information", variadicAnySliceNotSpreadID)
	}
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("%s requires a call expression", variadicAnySliceNotSpreadID)
	}
	if call.Ellipsis.IsValid() || len(call.Args) == 0 {
		return nil, nil
	}
	info := ctx.Info()
	callee := typeutil.StaticCallee(info, call)
	if callee == nil {
		return nil, nil
	}
	signature, _ := callee.Type().(*types.Signature)
	if signature == nil ||
		!signature.Variadic() ||
		signature.Params().Len() != len(call.Args) ||
		!unnamedAnySlice(signature.Params().At(signature.Params().Len() - 1).Type()) {
		return nil, nil
	}
	argument := call.Args[len(call.Args) - 1]
	if !unnamedAnySlice(info.TypeOf(argument)) ||
		!forwardsVariadic(
			info,
			ctx.PackageSyntax(),
			callee.Origin(),
			make(map[*types.Func]bool),
		) {
		return nil, nil
	}
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	text := types.ExprString(argument)
	return []Finding{
		{
			MessageKey: variadicAnySliceNotSpreadID,
			Message: fmt.Sprintf(
				"%s passes the []any %s as one value to its ...any parameter, which it forwards to another call",
				callee.Name(),
				text,
			),
			Range: range_,
			Help: fmt.Sprintf("spread the slice with %s...", text),
		},
	}, nil
}

// unnamedAnySlice reports whether t is the unnamed slice type []any.
func unnamedAnySlice(t types.Type) bool {
	slice, _ := types.Unalias(t).(*types.Slice)
	if slice == nil {
		return false
	}
	element, _ := types.Unalias(slice.Elem()).(*types.Interface)
	return element != nil && element.Empty()
}

// forwardsVariadic reports whether function, declared in the package,
// spreads its variadic parameter into a call that is not a formatting
// function, directly or through another such function of the package.
func forwardsVariadic(
	info *types.Info,
	files *PackageSyntax,
	function *types.Func,
	visited map[*types.Func]bool,
) bool {
	if visited[function] {
		return false
	}
	visited[function] = true
	declaration := functionDeclaration(info, files, function)
	if declaration == nil || declaration.Body == nil {
		return false
	}
	parameters := declaration.Type.Params.List
	names := parameters[len(parameters) - 1].Names
	if len(names) == 0 {
		return false
	}
	parameter := info.Defs[names[len(names) - 1]]
	forwarded := false
	ast.Inspect(
		declaration.Body,
		func(current ast.Node) bool {
			call, isCall := current.(*ast.CallExpr)
			if forwarded ||
				!isCall ||
				call.Ellipsis == token.NoPos ||
				len(call.Args) == 0 {
				return !forwarded
			}
			last, _ := ast.Unparen(call.Args[len(call.Args) - 1]).(*ast.Ident)
			if last == nil || info.Uses[last] != parameter {
				return true
			}
			forwarded = forwardTargetCounts(info, files, call, visited)
			return !forwarded
		},
	)
	return forwarded
}

// formatStringFunction reports whether function looks like a printf
// wrapper: its name ends in f and its parameter before the variadic one is
// a string, such as Wrapf(err error, format string, args ...any).
func formatStringFunction(function *types.Func) bool {
	signature, _ := function.Type().(*types.Signature)
	name := function.Name()
	if signature == nil ||
		!signature.Variadic() ||
		signature.Params().Len() < 2 ||
		name[len(name) - 1] != 'f' {
		return false
	}
	format := signature.Params().At(signature.Params().Len() - 2).Type()
	basic, _ := format.Underlying().(*types.Basic)
	return basic != nil && basic.Kind() == types.String
}

// forwardTargetCounts reports whether a call that spreads a forwarded
// variadic parameter passes it on to something other than a formatting
// function.
func forwardTargetCounts(
	info *types.Info,
	files *PackageSyntax,
	call *ast.CallExpr,
	visited map[*types.Func]bool,
) bool {
	if builtinCall(info, call, "append") {
		return true
	}
	target, _ := typeutil.Callee(info, call).(*types.Func)
	if target == nil {
		return true
	}
	if _, keyValues := slogArgumentStart[target.Origin().FullName()]; keyValues {
		// slog reads its variadic arguments as key-value pairs, so a nested
		// slice in key position is logged as !BADKEY.
		return true
	}
	if target.Pkg() != nil && formattingPackages[target.Pkg().Path()] ||
		formattingFunctionName.MatchString(target.Name()) ||
		formatStringFunction(target) {
		return false
	}
	if functionDeclaration(info, files, target.Origin()) != nil {
		return forwardsVariadic(info, files, target.Origin(), visited)
	}
	return true
}
