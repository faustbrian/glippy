package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"unicode"

	"golang.org/x/tools/go/types/typeutil"
)

// comparedOperands returns the two operands of an == or != comparison or of
// a bytes.Equal, bytes.EqualFold, or strings.EqualFold call.
func comparedOperands(info *types.Info, node ast.Node) (ast.Expr, ast.Expr, bool) {
	switch current := node.(type) {
	case *ast.BinaryExpr:
		if current.Op == token.EQL || current.Op == token.NEQ {
			return current.X, current.Y, true
		}
	case *ast.CallExpr:
		function, _ := typeutil.Callee(info, current).(*types.Func)
		if function == nil || function.Pkg() == nil || len(current.Args) != 2 {
			return nil, nil, false
		}
		switch function.Pkg().Path() + "." + function.Name() {
		case "bytes.Equal", "bytes.EqualFold", "strings.EqualFold":
			return current.Args[0], current.Args[1], true
		}
	}
	return nil, nil, false
}

type timingUnsafeMACCompareRule struct{}

// NewTimingUnsafeMACCompareRule constructs the rule for HMAC values compared
// in variable time.
func NewTimingUnsafeMACCompareRule() Rule {
	return timingUnsafeMACCompareRule{}
}

func (timingUnsafeMACCompareRule) Metadata() Metadata {
	return securityMetadata(
		"timing-unsafe-mac-compare",
		"detects HMAC values compared with ==, bytes.Equal, or strings.EqualFold",
		"== and bytes.Equal stop at the first differing byte, so the time a comparison takes tells an attacker how many leading bytes of a guessed MAC were right. Repeating the guess byte by byte recovers a valid MAC for any message without the key. Compare MACs with hmac.Equal or subtle.ConstantTimeCompare, which take the same time whatever the input.",
		[]NodeKind{NodeBinaryExpr, NodeCallExpr},
		[]string{
			"An operand counts as a MAC when it is the Sum of a hash created with crypto/hmac.New in the same function, possibly through local variables, string or byte slice conversions, and hex or base64 encoding.",
			"Values from other functions, fields, and parameters are not followed; see the opt-in timing-unsafe-secret-compare for a name-based check.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Compare MACs in constant time",
			Incorrect: "if !bytes.Equal(mac.Sum(nil), received) {",
			Correct: "if !hmac.Equal(mac.Sum(nil), received) {",
		},
	)
}

func (timingUnsafeMACCompareRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"timing-unsafe-mac-compare requires a comparison and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	left, right, ok := comparedOperands(ctx.Info(), node)
	if !ok {
		return nil, nil
	}
	body := enclosingFunctionBody(ctx.Syntax(), node)
	if body == nil ||
		!isMACValue(ctx.Info(), body, left, 0) && !isMACValue(ctx.Info(), body, right, 0) {
		return nil, nil
	}
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "timing-unsafe-mac-compare",
			Message: "an HMAC is compared in variable time, which leaks how many bytes matched",
			Range: range_,
			Help: "compare with hmac.Equal or subtle.ConstantTimeCompare",
		},
	}, nil
}

// isMACValue reports whether expression is the Sum of an HMAC created in
// body, possibly converted, encoded, or stored in a local variable first.
func isMACValue(info *types.Info, body *ast.BlockStmt, expression ast.Expr, depth int) bool {
	if depth > 6 {
		return false
	}
	switch current := ast.Unparen(expression).(type) {
	case *ast.CallExpr:
		if info.Types[current.Fun].IsType() && len(current.Args) == 1 {
			return isMACValue(info, body, current.Args[0], depth + 1)
		}
		selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr)
		if !ok {
			return false
		}
		if selector.Sel.Name == "Sum" {
			base, ok := ast.Unparen(selector.X).(*ast.Ident)
			return ok &&
				assignedFrom(
					info,
					body,
					info.Uses[base],
					func(value ast.Expr) bool {
						call, ok := ast.Unparen(value).(*ast.CallExpr)
						if !ok {
							return false
						}
						function, _ := typeutil.Callee(
							info,
							call,
						).(*types.Func)
						return function != nil &&
							function.Pkg() != nil &&
							function.Pkg().Path() == "crypto/hmac" &&
							function.Name() == "New"
					},
				)
		}
		function, _ := typeutil.Callee(info, current).(*types.Func)
		if function == nil || function.Pkg() == nil || len(current.Args) != 1 {
			return false
		}
		switch function.Pkg().Path() {
		case "encoding/hex", "encoding/base64", "encoding/base32":
			if strings.HasPrefix(function.Name(), "EncodeToString") {
				return isMACValue(info, body, current.Args[0], depth + 1)
			}
		}
	case *ast.Ident:
		object := info.Uses[current]
		return assignedFrom(
			info,
			body,
			object,
			func(value ast.Expr) bool {
				return isMACValue(info, body, value, depth + 1)
			},
		)
	}
	return false
}

// assignedFrom reports whether object is a local variable of body that is
// assigned at least once, with every single-value assignment matching.
func assignedFrom(
	info *types.Info,
	body *ast.BlockStmt,
	object types.Object,
	matches func(ast.Expr) bool,
) bool {
	variable, ok := object.(*types.Var)
	if !ok || variable.Pos() < body.Pos() || variable.Pos() > body.End() {
		return false
	}
	assigned := false
	all := true
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch statement := node.(type) {
			case *ast.AssignStmt:
				for index, target := range statement.Lhs {
					identifier, ok := ast.Unparen(target).(*ast.Ident)
					if !ok || info.ObjectOf(identifier) != object {
						continue
					}
					assigned = true
					var value ast.Expr
					if len(statement.Lhs) == len(statement.Rhs) {
						value = statement.Rhs[index]
					} else if len(statement.Rhs) == 1 && index == 0 {
						value = statement.Rhs[0]
					}
					if value == nil ||
						statement.Tok != token.ASSIGN &&
							statement.Tok != token.DEFINE ||
						!matches(value) {
						all = false
					}
				}
			case *ast.ValueSpec:
				for index, name := range statement.Names {
					if info.Defs[name] != object {
						continue
					}
					if len(statement.Values) == len(statement.Names) {
						assigned = true
						if !matches(statement.Values[index]) {
							all = false
						}
					}
				}
			}
			return true
		},
	)
	return assigned && all
}

type timingUnsafeSecretCompareRule struct{}

// NewTimingUnsafeSecretCompareRule constructs the restriction rule for values
// named like secrets compared in variable time.
func NewTimingUnsafeSecretCompareRule() Rule {
	return timingUnsafeSecretCompareRule{}
}

func (timingUnsafeSecretCompareRule) Metadata() Metadata {
	metadata := securityMetadata(
		"timing-unsafe-secret-compare",
		"detects values named like secrets compared with ==, bytes.Equal, or strings.EqualFold",
		"Comparing a token, password, API key, signature, or MAC with == or bytes.Equal takes longer the more leading bytes match, which lets an attacker recover the expected value byte by byte. This restriction rule finds such comparisons by name: an operand whose variable, field, or method name contains token, secret, password, passwd, signature, hmac, mac, csrf, otp, or apikey, compared with another non-constant value. Names are a heuristic, so the rule is opt-in; the suspicious timing-unsafe-mac-compare reports HMAC sums without names. Compare secrets with subtle.ConstantTimeCompare or hmac.Equal.",
		[]NodeKind{NodeBinaryExpr, NodeCallExpr},
		[]string{
			"Comparisons with a constant, such as token == \"\" or kind == \"bearer\", are presence or type checks and are not reported, nor are normalization checks that compare a value with a transformation of itself, such as strings.TrimSpace(token) == token or a decode and re-encode round trip through a local variable.",
			"Only operands of string or byte slice type are reported.",
			"Name words are split at camel case, digits, and underscores, so tokenCount matches and stockenization does not; a secret held under another name is not seen, and a non-secret named like one, such as a lexer token, is reported.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Compare tokens in constant time",
			Incorrect: "if presented == session.CSRFToken {",
			Correct: "if subtle.ConstantTimeCompare([]byte(presented), []byte(session.CSRFToken)) == 1 {",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

var secretNameWords = map[string]bool{
	"token": true,
	"secret": true,
	"password": true,
	"passwd": true,
	"signature": true,
	"hmac": true,
	"mac": true,
	"csrf": true,
	"otp": true,
	"apikey": true,
}

func (timingUnsafeSecretCompareRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"timing-unsafe-secret-compare requires a comparison and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	left, right, ok := comparedOperands(info, node)
	if !ok ||
		info.Types[ast.Unparen(left)].Value != nil ||
		info.Types[ast.Unparen(right)].Value != nil ||
		info.Types[ast.Unparen(left)].IsNil() ||
		info.Types[ast.Unparen(right)].IsNil() {
		return nil, nil
	}
	if !isSecretOperand(info, left) && !isSecretOperand(info, right) {
		return nil, nil
	}
	body := enclosingFunctionBody(ctx.Syntax(), node)
	if derivesFrom(info, body, left, right) || derivesFrom(info, body, right, left) {
		return nil, nil
	}
	range_, err := ctx.Range(node)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "timing-unsafe-secret-compare",
			Message: "a value named like a secret is compared in variable time, which leaks how many bytes matched",
			Range: range_,
			Help: "compare with subtle.ConstantTimeCompare or hmac.Equal",
		},
	}, nil
}

func isSecretOperand(info *types.Info, expression ast.Expr) bool {
	expression = ast.Unparen(expression)
	if call, ok := expression.(*ast.CallExpr);
		ok && info.Types[call.Fun].IsType() && len(call.Args) == 1 {
		expression = ast.Unparen(call.Args[0])
	}
	type_ := info.TypeOf(expression)
	if type_ == nil || !isStringType(type_) && !isByteSliceType(type_) {
		return false
	}
	var name string
	switch current := expression.(type) {
	case *ast.Ident:
		name = current.Name
	case *ast.SelectorExpr:
		name = current.Sel.Name
	case *ast.CallExpr:
		if selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr); ok {
			name = selector.Sel.Name
		}
	}
	words := nameWords(name)
	for index, word := range words {
		if secretNameWords[word] {
			return true
		}
		if word == "api" && index + 1 < len(words) && words[index + 1] == "key" {
			return true
		}
	}
	return false
}

// nameWords splits an identifier into lower-case words at camel case,
// digit, and underscore boundaries; a run of capitals stays one word.
func nameWords(name string) []string {
	words := make([]string, 0, 4)
	runes := []rune(name)
	start := 0
	flush := func(end int) {
		if end > start {
			words = append(words, strings.ToLower(string(runes[start:end])))
		}
		start = end
	}
	for index := 0; index < len(runes); index++ {
		current := runes[index]
		if current == '_' || unicode.IsDigit(current) {
			flush(index)
			start = index + 1
			continue
		}
		if index > start && unicode.IsUpper(current) {
			previousLower := unicode.IsLower(runes[index - 1])
			nextLower := index + 1 < len(runes) && unicode.IsLower(runes[index + 1])
			if previousLower || unicode.IsUpper(runes[index - 1]) && nextLower {
				flush(index)
			}
		}
	}
	flush(len(runes))
	return words
}

type fixedAEADNonceRule struct{}

// NewFixedAEADNonceRule constructs the rule for AEAD encryption with a nonce
// that never changes.
func NewFixedAEADNonceRule() Rule {
	return fixedAEADNonceRule{}
}

func (fixedAEADNonceRule) Metadata() Metadata {
	return securityMetadata(
		"fixed-aead-nonce",
		"detects AEAD encryption with a constant, zero, or package-level nonce",
		"An AEAD such as AES-GCM or ChaCha20-Poly1305 must never encrypt two messages under one key with the same nonce. Reusing a GCM nonce reveals the XOR of the two plaintexts and lets an attacker recover the authentication key and forge messages. A nonce written as a literal, made with make and never filled, or kept in a package-level variable is the same for every message. Fill a fresh nonce from crypto/rand for every Seal, or use a counter that never repeats under the key.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only the nonce argument of Seal on crypto/cipher.AEAD is checked. It is reported when it is a composite literal, a conversion of a constant, a package-level variable, or a local variable assigned only from make or a composite literal that the function never passes to another call, copies into, writes an element of, or reassigns.",
			"A nonce taken from a parameter, a field, or a slice of another buffer is not followed.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Draw a fresh nonce for every message",
			Incorrect: "nonce := make([]byte, aead.NonceSize())\nsealed := aead.Seal(nil, nonce, plaintext, nil)",
			Correct: "nonce := make([]byte, aead.NonceSize())\nif _, err := rand.Read(nonce); err != nil {\n\treturn nil, err\n}\nsealed := aead.Seal(nil, nonce, plaintext, nil)",
		},
	)
}

func (fixedAEADNonceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"fixed-aead-nonce requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) || len(call.Args) != 4 {
		return nil, nil
	}
	info := ctx.Info()
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Seal" {
		return nil, nil
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return nil, nil
	}
	named, _ := types.Unalias(selection.Recv()).(*types.Named)
	if named == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "crypto/cipher" ||
		named.Obj().Name() != "AEAD" {
		return nil, nil
	}
	nonce := ast.Unparen(call.Args[1])
	if !fixedNonce(info, enclosingFunctionBody(ctx.Syntax(), call), call, nonce) {
		return nil, nil
	}
	range_, err := ctx.Range(nonce)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "fixed-aead-nonce",
			Message: "the AEAD nonce is the same for every message, which breaks the encryption's secrecy and integrity",
			Range: range_,
			Help: "fill a fresh nonce from crypto/rand for every Seal, or use a counter that never repeats under the key",
		},
	}, nil
}

func fixedNonce(info *types.Info, body *ast.BlockStmt, seal *ast.CallExpr, nonce ast.Expr) bool {
	switch current := nonce.(type) {
	case *ast.CompositeLit:
		return true
	case *ast.CallExpr:
		return info.Types[current.Fun].IsType() &&
			len(current.Args) == 1 &&
			info.Types[current.Args[0]].Value != nil
	case *ast.Ident:
		variable, ok := info.Uses[current].(*types.Var)
		if !ok {
			return false
		}
		if variable.Parent() == variable.Pkg().Scope() {
			return true
		}
		if body == nil {
			return false
		}
		return assignedFrom(
			info,
			body,
			variable,
			func(value ast.Expr) bool {
				switch value := ast.Unparen(value).(type) {
				case *ast.CompositeLit:
					return true
				case *ast.CallExpr:
					identifier, ok := ast.Unparen(value.Fun).(*ast.Ident)
					builtin, isBuiltin := info.Uses[identifier].(*types.Builtin)
					return ok && isBuiltin && builtin.Name() == "make"
				}
				return false
			},
		) &&
			!nonceFilled(info, body, seal, variable)
	}
	return false
}

// nonceFilled reports whether body passes nonce to a call other than seal,
// copies into it, writes one of its elements, or slices it into another
// variable.
func nonceFilled(info *types.Info, body *ast.BlockStmt, seal *ast.CallExpr, nonce *types.Var) bool {
	refers := func(expression ast.Expr) bool {
		found := false
		ast.Inspect(
			expression,
			func(node ast.Node) bool {
				if identifier, ok := node.(*ast.Ident);
					ok && info.Uses[identifier] == nonce {
					found = true
				}
				return !found
			},
		)
		return found
	}
	filled := false
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			if filled {
				return false
			}
			switch current := node.(type) {
			case *ast.CallExpr:
				if current == seal || info.Types[current.Fun].IsType() {
					return true
				}
				if identifier, ok := ast.Unparen(current.Fun).(*ast.Ident); ok {
					if builtin, ok := info.Uses[identifier].(*types.Builtin);
						ok && builtin.Name() != "copy" {
						return true
					}
				}
				for _, argument := range current.Args {
					if refers(argument) {
						filled = true
					}
				}
			case *ast.AssignStmt:
				for _, target := range current.Lhs {
					if index, ok := ast.Unparen(target).(*ast.IndexExpr);
						ok && refers(index.X) {
						filled = true
					}
				}
				for _, value := range current.Rhs {
					if slice, ok := ast.Unparen(value).(*ast.SliceExpr);
						ok && refers(slice.X) {
						filled = true
					}
				}
			case *ast.RangeStmt:
				if current.Value == nil && refers(current.X) {
					return true
				}
			}
			return true
		},
	)
	return filled
}

// derivesFrom reports whether expression mentions a variable that other
// names, directly or through one local assignment, so the comparison checks
// a value against a transformation of itself.
func derivesFrom(info *types.Info, body *ast.BlockStmt, expression, other ast.Expr) bool {
	identifier, ok := ast.Unparen(other).(*ast.Ident)
	if !ok {
		if selector, isSelector := ast.Unparen(other).(*ast.SelectorExpr); isSelector {
			return containsExpression(info, expression, selector)
		}
		return false
	}
	target := info.Uses[identifier]
	if target == nil {
		return false
	}
	mentions := func(node ast.Node) bool {
		found := false
		ast.Inspect(
			node,
			func(inner ast.Node) bool {
				if name, ok := inner.(*ast.Ident); ok && info.Uses[name] == target {
					found = true
				}
				return !found
			},
		)
		return found
	}
	if mentions(expression) {
		return true
	}
	if body == nil {
		return false
	}
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			name, ok := node.(*ast.Ident)
			if !ok || found {
				return !found
			}
			variable, ok := info.Uses[name].(*types.Var)
			if !ok || variable == target {
				return true
			}
			ast.Inspect(
				body,
				func(inner ast.Node) bool {
					assignment, ok := inner.(*ast.AssignStmt)
					if !ok || found {
						return !found
					}
					for _, left := range assignment.Lhs {
						if assigned, ok := ast.Unparen(left).(*ast.Ident);
							ok && info.ObjectOf(assigned) == variable {
							for _, value := range assignment.Rhs {
								if mentions(value) {
									found = true
								}
							}
						}
					}
					return !found
				},
			)
			return !found
		},
	)
	return found
}

// containsExpression reports whether expression contains a selector with
// the same text and objects as selector.
func containsExpression(info *types.Info, expression ast.Expr, selector *ast.SelectorExpr) bool {
	base, ok := ast.Unparen(selector.X).(*ast.Ident)
	if !ok {
		return false
	}
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			candidate, ok := node.(*ast.SelectorExpr)
			if !ok || found {
				return !found
			}
			candidateBase, ok := ast.Unparen(candidate.X).(*ast.Ident)
			if ok &&
				candidate != selector &&
				candidate.Sel.Name == selector.Sel.Name &&
				info.Uses[candidateBase] == info.Uses[base] {
				found = true
			}
			return !found
		},
	)
	return found
}
