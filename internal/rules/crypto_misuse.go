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
			"An operand counts as a MAC when it is the Sum of a hash created with crypto/hmac.New in the same function, possibly through local variables, string or byte slice conversions, and hex, base64, or base32 encoding.",
			"A comparison with a constant or nil is not reported, nor one where both operands are HMAC sums, as in double-HMAC verification, whose timing reveals nothing about the key.",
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
	info := ctx.Info()
	for _, operand := range []ast.Expr{left, right} {
		typed := info.Types[ast.Unparen(operand)]
		if typed.Value != nil || typed.IsNil() {
			return nil, nil
		}
	}
	body := enclosingFunctionBody(ctx.Syntax(), node)
	if body == nil {
		return nil, nil
	}
	leftMAC, rightMAC := isMACValue(info, body, left, 0), isMACValue(info, body, right, 0)
	if leftMAC == rightMAC {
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
			"Name words are split at camel case, digits, and underscores, so tokenCount matches and stockenization does not; a secret held under another name is not seen, and a non-secret named like one, such as a lexer token or a macAddr network address, is reported.",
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

type fixedAEADNonceRule struct {
	local bool
}

// NewFixedAEADNonceRule constructs the rule for AEAD encryption that reuses
// a fixed nonce under one key.
func NewFixedAEADNonceRule() Rule {
	return fixedAEADNonceRule{}
}

// NewFixedAEADNonceLocalRule constructs the restriction rule for a fixed
// nonce used with an AEAD built in the same function.
func NewFixedAEADNonceLocalRule() Rule {
	return fixedAEADNonceRule{local: true}
}

func (rule fixedAEADNonceRule) Metadata() Metadata {
	shared := []string{
		"Only the nonce argument of Seal on crypto/cipher.AEAD is checked. A nonce is fixed when it is a composite literal of constants, a conversion of a constant, a package-level variable that no function in the package passes to a call, copies into, writes an element of, increments, or reassigns, or a local variable assigned only from make or a composite literal that its function treats the same way. Seal and Open on an AEAD do not count as filling it.",
		"A nonce taken from a parameter or a field is not followed, and a nonce that is sliced into another variable counts as filled, so a fixed nonce reached through a slice is missed.",
		"Test files are not reported.",
		"Generated files and packages with type errors are excluded.",
	}
	if rule.local {
		metadata := securityMetadata(
			"fixed-aead-nonce-local",
			"detects a fixed nonce used with an AEAD built in the same function",
			"An AEAD such as AES-GCM or ChaCha20-Poly1305 must never encrypt two messages under one key with the same nonce. When the AEAD is built in the same function and seals once with a fixed nonce, the code is safe only if its key is used for exactly one message, as with age's per-file keys or HPKE-style one-shot keys; reusing the key with that nonce reveals the XOR of the plaintexts and, for GCM, the authentication key. AES-GCM-SIV tolerates a repeated nonce but is not in the standard library. This restriction rule reports these single-use cases so a codebase can review each key's lifetime; the suspicious fixed-aead-nonce reports the cases where reuse is provable.",
			[]NodeKind{NodeCallExpr},
			shared,
			Example{
				Title: "Draw a fresh nonce unless the key is single-use",
				Incorrect: "aead, _ := chacha20poly1305.New(key)\nsealed := aead.Seal(nil, make([]byte, aead.NonceSize()), plaintext, nil)",
				Correct: "// The key is derived for this one file and never reused.\naead, _ := chacha20poly1305.New(fileKey)\nsealed := aead.Seal(nil, make([]byte, aead.NonceSize()), plaintext, nil)",
			},
		)
		metadata.Presets = []Preset{PresetRestriction}
		return metadata
	}
	return securityMetadata(
		"fixed-aead-nonce",
		"detects AEAD encryption that reuses a fixed nonce under one key",
		"An AEAD such as AES-GCM or ChaCha20-Poly1305 must never encrypt two messages under one key with the same nonce. Reusing a GCM nonce reveals the XOR of the two plaintexts and lets an attacker recover the authentication key and forge messages. This rule reports a fixed nonce (a literal, a zero nonce made with make and never filled, or an unchanging package-level variable) when the key provably seals more than one message with it: the AEAD lives beyond the call, as a field, a package-level variable, or a parameter, or the same nonce reaches Seal in a loop or in more than one Seal. Fill a fresh nonce from crypto/rand for every Seal, or use a counter that never repeats under the key. A fixed nonce with an AEAD built in the same function for a single-use key is left to the opt-in fixed-aead-nonce-local.",
		[]NodeKind{NodeCallExpr},
		shared,
		Example{
			Title: "Draw a fresh nonce for every message",
			Incorrect: "nonce := make([]byte, s.aead.NonceSize())\nsealed := s.aead.Seal(nil, nonce, plaintext, nil)",
			Correct: "nonce := make([]byte, s.aead.NonceSize())\nif _, err := rand.Read(nonce); err != nil {\n\treturn nil, err\n}\nsealed := s.aead.Seal(nil, nonce, plaintext, nil)",
		},
	)
}

func (rule fixedAEADNonceRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a call expression and type information",
			rule.Metadata().ID,
		)
	}
	if isTestSourceFile(ctx) || !isAEADMethod(ctx.Info(), call, "Seal") || len(call.Args) != 4 {
		return nil, nil
	}
	info := ctx.Info()
	body := enclosingFunctionBody(ctx.Syntax(), call)
	nonce := ast.Unparen(call.Args[1])
	if !fixedNonce(ctx, body, nonce) {
		return nil, nil
	}
	reason := aeadReuse(info, body, call, nonce)
	if rule.local != (reason == "") {
		return nil, nil
	}
	range_, err := ctx.Range(nonce)
	if err != nil {
		return nil, err
	}
	if rule.local {
		return []Finding{
			{
				MessageKey: "fixed-aead-nonce-local",
				Message: "the AEAD nonce is fixed, which is safe only if this key encrypts exactly one message",
				Range: range_,
				Help: "fill a fresh nonce from crypto/rand, or document why the key is used once",
			},
		}, nil
	}
	return []Finding{
		{
			MessageKey: "fixed-aead-nonce",
			Message: "the AEAD nonce never changes and " +
				reason +
				", so messages reuse it under one key",
			Range: range_,
			Help: "fill a fresh nonce from crypto/rand for every Seal, or use a counter that never repeats under the key",
		},
	}, nil
}

// isAEADMethod reports whether call invokes the named method of
// crypto/cipher.AEAD.
func isAEADMethod(info *types.Info, call *ast.CallExpr, name string) bool {
	selector, ok := ast.Unparen(call.Fun).(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != name {
		return false
	}
	selection := info.Selections[selector]
	if selection == nil || selection.Kind() != types.MethodVal {
		return false
	}
	named, _ := types.Unalias(selection.Recv()).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "crypto/cipher" &&
		named.Obj().Name() == "AEAD"
}

// aeadReuse returns why the key provably seals more than one message with
// the nonce, or "" when the AEAD is local to the function and seals once.
func aeadReuse(info *types.Info, body *ast.BlockStmt, seal *ast.CallExpr, nonce ast.Expr) string {
	selector := ast.Unparen(seal.Fun).(*ast.SelectorExpr)
	receiver, isIdentifier := ast.Unparen(selector.X).(*ast.Ident)
	local := false
	if isIdentifier && body != nil {
		if variable, ok := info.Uses[receiver].(*types.Var);
			ok && variable.Pos() >= body.Pos() && variable.Pos() <= body.End() {
			local = true
		}
	}
	if !local {
		return "the AEAD outlives this call"
	}
	if body == nil {
		return ""
	}
	inLoop := false
	seals := 0
	var nonceObject types.Object
	if identifier, ok := nonce.(*ast.Ident); ok {
		nonceObject = info.Uses[identifier]
	}
	ast.Inspect(
		body,
		func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.ForStmt, *ast.RangeStmt:
				if current.Pos() <= seal.Pos() && seal.End() <= current.End() {
					inLoop = true
				}
			case *ast.CallExpr:
				if !isAEADMethod(info, current, "Seal") || len(current.Args) != 4 {
					return true
				}
				if identifier, ok := ast.Unparen(current.Args[1]).(*ast.Ident);
					ok &&
						nonceObject != nil &&
						info.Uses[identifier] == nonceObject {
					seals++
				}
			}
			return true
		},
	)
	switch {
	case inLoop:
		return "Seal runs in a loop"
	case seals > 1:
		return "more than one Seal uses it"
	}
	return ""
}

func fixedNonce(ctx *TypesContext, body *ast.BlockStmt, nonce ast.Expr) bool {
	info := ctx.Info()
	switch current := nonce.(type) {
	case *ast.CompositeLit:
		return constantElements(info, current)
	case *ast.CallExpr:
		return info.Types[current.Fun].IsType() &&
			len(current.Args) == 1 &&
			info.Types[current.Args[0]].Value != nil
	case *ast.Ident:
		variable, ok := info.Uses[current].(*types.Var)
		if !ok {
			return false
		}
		if variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope() {
			syntax := ctx.PackageSyntax()
			if syntax == nil {
				return false
			}
			for index := range syntax.Len() {
				if nonceFilled(info, syntax.At(index), variable) {
					return false
				}
			}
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
					return constantElements(info, value)
				case *ast.CallExpr:
					identifier, ok := ast.Unparen(value.Fun).(*ast.Ident)
					builtin, isBuiltin := info.Uses[identifier].(*types.Builtin)
					return ok && isBuiltin && builtin.Name() == "make"
				}
				return false
			},
		) &&
			!nonceFilled(info, body, variable)
	}
	return false
}

func constantElements(info *types.Info, literal *ast.CompositeLit) bool {
	for _, element := range literal.Elts {
		if pair, ok := element.(*ast.KeyValueExpr); ok {
			element = pair.Value
		}
		if info.Types[element].Value == nil {
			return false
		}
	}
	return true
}

// nonceFilled reports whether root passes nonce to a call other than an
// AEAD Seal or Open, copies into it, writes or increments one of its
// elements, reassigns it, or slices it into another variable.
func nonceFilled(info *types.Info, root ast.Node, nonce *types.Var) bool {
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
		root,
		func(node ast.Node) bool {
			if filled {
				return false
			}
			switch current := node.(type) {
			case *ast.CallExpr:
				if info.Types[current.Fun].IsType() ||
					isAEADMethod(info, current, "Seal") ||
					isAEADMethod(info, current, "Open") {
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
			case *ast.IncDecStmt:
				filled = refers(current.X)
			case *ast.AssignStmt:
				for _, target := range current.Lhs {
					switch target := ast.Unparen(target).(type) {
					case *ast.IndexExpr:
						if refers(target.X) {
							filled = true
						}
					case *ast.Ident:
						if info.Uses[target] == nonce {
							filled = true
						}
					}
				}
				for _, value := range current.Rhs {
					if slice, ok := ast.Unparen(value).(*ast.SliceExpr);
						ok && refers(slice.X) {
						filled = true
					}
				}
			}
			return !filled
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
