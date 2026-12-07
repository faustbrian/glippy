package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"github.com/faustbrian/glippy/internal/source"
)

const (
	wrapperFunctionID = "wrapper-function"
	wrapperFunctionFix = "use-wrapper-function"
	wrapperFunctionHandlerFix = "use-not-found-handler"
)

type wrapperFunctionRule struct{}

// NewWrapperFunctionRule constructs the rule for standard library calls
// that a dedicated wrapper function already spells.
func NewWrapperFunctionRule() Rule {
	return wrapperFunctionRule{}
}

func (wrapperFunctionRule) Metadata() Metadata {
	return Metadata{
		ID: wrapperFunctionID,
		Summary: "detects standard library calls that a dedicated wrapper already expresses",
		Documentation: "Several standard library functions exist only to name a common argument: WaitGroup.Done is Add(-1), Buffer.Reset is Truncate(0), strings.Split is SplitN with -1, strings.ReplaceAll is Replace with -1, strings.ToTitle is Map(unicode.ToTitle, s), the bytes equivalents of those and of ToUpper and ToLower, http.NotFoundHandler is HandlerFunc(http.NotFound), and draw.Draw is DrawMask with a nil mask. Calling the wrapper says what the code means without a magic argument. The rule reports the long form and offers a fix that calls the wrapper. This is gocritic's wrapperFunc.",
		DefaultSeverity: SeverityWarn,
		Presets: []Preset{PresetStyle},
		MinimumGoVersion: "1.25",
		Requirement: RequireTypes,
		NodeInterests: []NodeKind{NodeCallExpr},
		Categories: []Category{CategoryStyle},
		Fixes: []FixMetadata{
			{
				Name: wrapperFunctionFix,
				Description: "call the dedicated wrapper function",
				Safety: FixSafe,
			},
			{
				Name: wrapperFunctionHandlerFix,
				Description: "call http.NotFoundHandler, which returns an http.Handler",
				Safety: FixSuggestion,
			},
		},
		KnownLimitations: []string{
			"gocritic's Index comparisons that test for a match are left to index-for-contains, and its strings.Cut suggestions to the modernize rule's stringscut analyzer, which reports only the forms whose rewrite keeps the behavior.",
			"The count argument must be the constant -1, as in gocritic, although any negative count means all.",
			"bytes.SplitN with -1 is reported for any arguments; gocritic's pattern only matches the literal bytes.SplitN(b, []byte(\".\"), -1).",
			"WaitGroup.Add(-1) and Buffer.Truncate(0) are reported when the receiver expression is a sync.WaitGroup or bytes.Buffer or a pointer to one; gocritic matches only the value type. A call promoted from an embedded field is not reported, because the outer type may define its own Done or Reset.",
			"The http.NotFoundHandler fix, use-not-found-handler, is a suggestion, because it returns an http.Handler rather than an http.HandlerFunc and can change the type of the expression.",
			"No fix is offered when the edited range contains a comment.",
		},
		Examples: []Example{
			{
				Title: "Call the wrapper",
				Incorrect: "parts := strings.SplitN(line, \",\", -1)\nwg.Add(-1)",
				Correct: "parts := strings.Split(line, \",\")\nwg.Done()",
			},
		},
	}
}

// wrapperRewrite is one recognised long form: the wrapper to call and the
// edits, in token positions, that turn the call into it.
type wrapperRewrite struct {
	name string
	wrapper string
	edits []positionEdit
	safety FixSafety
}

// positionEdit replaces the source between two token positions.
type positionEdit struct {
	start token.Pos
	end token.Pos
	text string
}

func (wrapperFunctionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok {
		return nil, fmt.Errorf("%s requires a call expression", wrapperFunctionID)
	}
	if ctx == nil || ctx.Info() == nil || ctx.File() == nil {
		return nil, fmt.Errorf("%s requires type information", wrapperFunctionID)
	}
	rewrite, found := wrapperRewriteFor(ctx.Info(), call)
	if !found {
		return nil, nil
	}
	range_, err := ctx.Range(call)
	if err != nil {
		return nil, err
	}
	finding := Finding{
		MessageKey: wrapperFunctionID,
		Message: "use " + rewrite.wrapper + " instead of the long form",
		Range: range_,
		Help: "call " + rewrite.wrapper,
	}
	// Offsets within one file are linear in token positions.
	edits := make([]Edit, 0, len(rewrite.edits))
	for _, edit := range rewrite.edits {
		edits = append(
			edits,
			Edit{
				Range: source.Range{
					Start: range_.Start + int(edit.start - call.Pos()),
					End: range_.Start + int(edit.end - call.Pos()),
				},
				NewText: edit.text,
			},
		)
	}
	for _, edit := range edits {
		if rangeContainsComment(ctx.File().Comments(), edit.Range) {
			finding.WithheldFixes = commentWithheldFix(
				rewrite.name,
				"rewriting the call would remove comments",
			)
			return []Finding{finding}, nil
		}
	}
	finding.Fixes = []Fix{{Name: rewrite.name, Safety: rewrite.safety, Edits: edits}}
	return []Finding{finding}, nil
}

func wrapperRewriteFor(info *types.Info, call *ast.CallExpr) (wrapperRewrite, bool) {
	if rewrite, found := notFoundHandlerRewrite(info, call); found {
		return rewrite, true
	}
	function := staticCalleeFunc(info, call)
	selector, isSelector := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if function == nil || function.Pkg() == nil || !isSelector {
		return wrapperRewrite{}, false
	}
	path := function.Pkg().Path()
	signature, _ := function.Type().(*types.Signature)
	if receiver := signature.Recv(); receiver != nil {
		switch {
		case path == "sync" &&
			function.Name() == "Add" &&
			isNamedReceiver(info.TypeOf(selector.X), "sync", "WaitGroup") &&
			constantArgument(info, call.Args[0], -1):
			return renameAndDrop(
				call,
				selector,
				"Done",
				"WaitGroup.Done",
				call.Args[0].Pos(),
				call.Args[0].End(),
			), true
		case path == "bytes" &&
			function.Name() == "Truncate" &&
			isNamedReceiver(info.TypeOf(selector.X), "bytes", "Buffer") &&
			constantArgument(info, call.Args[0], 0):
			return renameAndDrop(
				call,
				selector,
				"Reset",
				"Buffer.Reset",
				call.Args[0].Pos(),
				call.Args[0].End(),
			), true
		}
		return wrapperRewrite{}, false
	}
	qualifier := map[string]string{
		"strings": "strings",
		"bytes": "bytes",
		"image/draw": "draw",
	}[path]
	if qualifier == "" {
		return wrapperRewrite{}, false
	}
	switch {
	case function.Name() == "SplitN" &&
		len(call.Args) == 3 &&
		constantArgument(info, call.Args[2], -1):
		return renameAndDrop(
			call,
			selector,
			"Split",
			qualifier + ".Split",
			call.Args[1].End(),
			call.Args[2].End(),
		), true
	case function.Name() == "Replace" &&
		len(call.Args) == 4 &&
		constantArgument(info, call.Args[3], -1):
		return renameAndDrop(
			call,
			selector,
			"ReplaceAll",
			qualifier + ".ReplaceAll",
			call.Args[2].End(),
			call.Args[3].End(),
		), true
	case function.Name() == "Map" && len(call.Args) == 2:
		mapper := staticFunctionValue(info, call.Args[0])
		if mapper == nil || mapper.Pkg().Path() != "unicode" {
			return wrapperRewrite{}, false
		}
		if mapper.Name() == "ToTitle" ||
			path == "bytes" &&
				(mapper.Name() == "ToUpper" || mapper.Name() == "ToLower") {
			return renameAndDrop(
				call,
				selector,
				mapper.Name(),
				qualifier + "." + mapper.Name(),
				call.Args[0].Pos(),
				call.Args[1].Pos(),
			), true
		}
	case function.Name() == "DrawMask" &&
		len(call.Args) == 7 &&
		nilMaskAndZeroPoint(info, call.Args[4], call.Args[5]):
		return renameAndDrop(
			call,
			selector,
			"Draw",
			"draw.Draw",
			call.Args[3].End(),
			call.Args[5].End(),
		), true
	}
	return wrapperRewrite{}, false
}

// notFoundHandlerRewrite matches the conversion http.HandlerFunc(http.NotFound).
func notFoundHandlerRewrite(info *types.Info, call *ast.CallExpr) (wrapperRewrite, bool) {
	conversion := info.Types[call.Fun]
	if !conversion.IsType() ||
		len(call.Args) != 1 ||
		!namedTypeIs(conversion.Type, "net/http", "HandlerFunc") {
		return wrapperRewrite{}, false
	}
	handler := staticFunctionValue(info, call.Args[0])
	if handler == nil || handler.Pkg().Path() != "net/http" || handler.Name() != "NotFound" {
		return wrapperRewrite{}, false
	}
	// staticFunctionValue only resolves a package-qualified identifier.
	qualifier := ast.Unparen(call.Args[0]).(*ast.SelectorExpr).X.(*ast.Ident)
	return wrapperRewrite{
		name: wrapperFunctionHandlerFix,
		wrapper: "http.NotFoundHandler",
		safety: FixSuggestion,
		edits: []positionEdit{
			{
				start: call.Pos(),
				end: call.End(),
				text: qualifier.Name + ".NotFoundHandler()",
			},
		},
	}, true
}

// staticFunctionValue returns the package-level function that a qualified
// identifier such as unicode.ToTitle names, or nil.
func staticFunctionValue(info *types.Info, expression ast.Expr) *types.Func {
	selector, isSelector := ast.Unparen(expression).(*ast.SelectorExpr)
	if !isSelector {
		return nil
	}
	qualifier, isIdentifier := selector.X.(*ast.Ident)
	if !isIdentifier {
		return nil
	}
	if _, isPackage := info.ObjectOf(qualifier).(*types.PkgName); !isPackage {
		return nil
	}
	function, _ := info.ObjectOf(selector.Sel).(*types.Func)
	return function
}

// constantArgument reports whether argument is the integer constant want.
func constantArgument(info *types.Info, argument ast.Expr, want int64) bool {
	value := info.Types[argument].Value
	if value == nil || value.Kind() != constant.Int {
		return false
	}
	got, exact := constant.Int64Val(value)
	return exact && got == want
}

// nilMaskAndZeroPoint reports whether mask is the untyped nil and point is
// the composite literal image.Point{}.
func nilMaskAndZeroPoint(info *types.Info, mask, point ast.Expr) bool {
	literal, isLiteral := ast.Unparen(point).(*ast.CompositeLit)
	return info.Types[mask].IsNil() &&
		isLiteral &&
		len(literal.Elts) == 0 &&
		namedTypeIs(info.TypeOf(literal), "image", "Point")
}

// renameAndDrop renames the called selector and removes the source between
// start and end, which holds the arguments the wrapper does not take.
func renameAndDrop(
	call *ast.CallExpr,
	selector *ast.SelectorExpr,
	name string,
	wrapper string,
	start token.Pos,
	end token.Pos,
) wrapperRewrite {
	return wrapperRewrite{
		name: wrapperFunctionFix,
		wrapper: wrapper,
		safety: FixSafe,
		edits: []positionEdit{
			{start: selector.Sel.Pos(), end: selector.Sel.End(), text: name},
			{start: start, end: end},
		},
	}
}
