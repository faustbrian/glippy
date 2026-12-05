package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

type mathRandTokenRule struct{}

// NewMathRandTokenRule constructs the rule for strings assembled from
// characters that math/rand picks.
func NewMathRandTokenRule() Rule {
	return mathRandTokenRule{}
}

func (mathRandTokenRule) Metadata() Metadata {
	return securityMetadata(
		"math-rand-token",
		"detects characters picked with math/rand, which makes the generated string predictable",
		"Indexing a string or byte or rune slice with a math/rand number, as in letters[rand.Intn(len(letters))], is how random tokens, passwords, and identifiers are usually assembled. math/rand is not a cryptographic generator: its output can be predicted from earlier values or a guessed seed, so a token built this way can be guessed. Use crypto/rand, for example rand.Text() or rand.Read with an encoding. gosec reports math/rand use as G404, without telling a token apart from jitter or sampling; this rule reports only the character pick.",
		[]NodeKind{NodeIndexExpr},
		[]string{
			"Only an index that is a direct call of a bounded math/rand or math/rand/v2 function or Rand method, optionally taken modulo a length, is reported; a random number stored in a variable first is not followed.",
			"The indexed value must be a string or a slice or array of bytes or runes; picking from a slice of other values, such as servers for load balancing, is not reported.",
			"Random bytes filled by (*math/rand.Rand).Read or math/rand/v2's (*ChaCha8).Read are not reported; the package function math/rand.Read is deprecated, and deprecated-identifier-use reports it.",
			"Test files are not reported, because tests often build random fixture strings.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Generate tokens with crypto/rand",
			Incorrect: "token[i] = letters[rand.Intn(len(letters))]",
			Correct: "token := rand.Text() // crypto/rand",
		},
	)
}

func (mathRandTokenRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	index, ok := node.(*ast.IndexExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"math-rand-token requires an index expression and type information",
		)
	}
	if isTestSourceFile(ctx) || !isCharacterSequence(ctx.Info().TypeOf(index.X)) {
		return nil, nil
	}
	random := ast.Unparen(index.Index)
	if conversion, ok := random.(*ast.CallExpr);
		ok && len(conversion.Args) == 1 && ctx.Info().Types[conversion.Fun].IsType() {
		random = ast.Unparen(conversion.Args[0])
	}
	if remainder, ok := random.(*ast.BinaryExpr); ok && remainder.Op == token.REM {
		random = ast.Unparen(remainder.X)
	}
	call, ok := random.(*ast.CallExpr)
	if !ok || !isMathRandNumber(ctx.Info(), call) {
		return nil, nil
	}
	range_, err := ctx.Range(index)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "math-rand-character",
			Message: "a character is picked with math/rand, so the generated string can be predicted",
			Range: range_,
			Help: "build tokens and passwords with crypto/rand, for example crypto/rand.Text",
		},
	}, nil
}

func isCharacterSequence(type_ types.Type) bool {
	if type_ == nil {
		return false
	}
	if pointer, ok := type_.Underlying().(*types.Pointer); ok {
		type_ = pointer.Elem()
	}
	var element types.Type
	switch current := type_.Underlying().(type) {
	case *types.Basic:
		return current.Info() & types.IsString != 0
	case *types.Slice:
		element = current.Elem()
	case *types.Array:
		element = current.Elem()
	default:
		return false
	}
	basic, ok := element.Underlying().(*types.Basic)
	return ok && (basic.Kind() == types.Byte || basic.Kind() == types.Rune)
}

func isMathRandNumber(info *types.Info, call *ast.CallExpr) bool {
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return false
	}
	path := function.Pkg().Path()
	if path != "math/rand" && path != "math/rand/v2" {
		return false
	}
	result := info.TypeOf(call)
	if result == nil {
		return false
	}
	basic, ok := result.Underlying().(*types.Basic)
	return ok && basic.Info() & types.IsInteger != 0
}
