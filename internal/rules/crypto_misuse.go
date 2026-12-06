package rules

import (
	"fmt"
	"go/ast"
	"go/token"
	"go/types"
	"strings"
	"unicode"

	"golang.org/x/tools/go/ast/astutil"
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
	words := identifierWords(name)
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

// identifierWords splits an identifier into lower-case words at camel case,
// digit, and underscore boundaries; a run of capitals stays one word.
func identifierWords(name string) []string {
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
		"Only the nonce argument of Seal on crypto/cipher.AEAD is checked. A nonce is fixed when it is a composite literal of constants, a conversion of a constant, make, a package-level variable that no function in the package passes to a call, calls a method on, copies into, writes or increments an element of, reassigns, or reads into another assignment, or a local variable assigned only from make or a composite literal that its function treats the same way. Seal and Open on an AEAD do not count as filling it.",
		"A nonce taken from a parameter or a field is not followed, and any assignment that reads the nonce counts as filling it, so a fixed nonce copied or sliced into another variable is missed.",
		"A one-shot wrapper struct received as a parameter or method receiver, whose AEAD field seals a single message, is reported by fixed-aead-nonce through the field and needs a suppression; one built in the function, including one used inside a closure there, goes to fixed-aead-nonce-local.",
		"A Seal in a loop is reported by fixed-aead-nonce only when it sits in the loop body, not in a for statement's init or a range expression, which run once, and only when its plaintext or additional data can change between iterations: a Seal of nil, a constant, or a variable declared outside the loop that the loop neither assigns, writes an element of, nor passes to another call produces the same ciphertext each time and leaks nothing, so it goes to fixed-aead-nonce-local. A receiver that the loop assigns, takes the address of, or calls a pointer method on counts as changed.",
		"A Seal in a loop is not reported by fixed-aead-nonce when its statement list, or one enclosing it inside the loop, ends in a return, a goto, a panic, or a break or labeled continue that leaves the loop, since it then seals at most once per entry to the loop; such a Seal and every Seal that two calls on one AEAD in a function make with fixed nonces go to fixed-aead-nonce-local, because branches, early returns, and reassigned receivers decide whether both run.",
		"Test files are not reported.",
		"Generated files and packages with type errors are excluded.",
	}
	if rule.local {
		metadata := securityMetadata(
			"fixed-aead-nonce-local",
			"detects a fixed nonce used with an AEAD built in the same function",
			"An AEAD such as AES-GCM or ChaCha20-Poly1305 must never encrypt two messages under one key with the same nonce. When the AEAD is built in the same function and seals once with a fixed nonce, the code is safe only if its key is used for exactly one message, as with age's per-file keys or HPKE-style one-shot keys; reusing the key with that nonce reveals the XOR of the plaintexts and, for GCM, the authentication key. AES-GCM-SIV tolerates a repeated nonce but is not in the standard library. This restriction rule reports these cases, including an AEAD that seals twice with fixed nonces in one function, so a codebase can review each key's lifetime; the suspicious fixed-aead-nonce reports the cases where reuse is provable.",
			[]NodeKind{NodeCallExpr},
			shared,
			Example{
				Title: "Draw a fresh nonce unless the key is single-use",
				Incorrect: "aead, _ := chacha20poly1305.New(key)\nsealed := aead.Seal(nil, make([]byte, aead.NonceSize()), plaintext, nil)",
				Correct: "aead, _ := chacha20poly1305.New(fileKey)\nnonce := make([]byte, aead.NonceSize())\nif _, err := rand.Read(nonce); err != nil {\n\treturn nil, err\n}\nsealed := aead.Seal(nil, nonce, plaintext, nil)",
			},
		)
		metadata.Presets = []Preset{PresetRestriction}
		return metadata
	}
	return securityMetadata(
		"fixed-aead-nonce",
		"detects AEAD encryption that reuses a fixed nonce under one key",
		"An AEAD such as AES-GCM or ChaCha20-Poly1305 must never encrypt two messages under one key with the same nonce. Reusing a GCM nonce reveals the XOR of the two plaintexts and lets an attacker recover the authentication key and forge messages. This rule reports a fixed nonce (a literal, a zero nonce made with make and never filled, or an unchanging package-level variable) when the key provably seals more than one message with it: the AEAD is a field of a value from outside the function or a package-level variable, or the Seal runs, without leaving the loop after it, in a loop over an AEAD declared and assigned outside the loop. Fill a fresh nonce from crypto/rand for every Seal, or use a counter that never repeats under the key. A fixed nonce with an AEAD from a parameter, a call result, or a local value, which may hold a single-use key, is left to the opt-in fixed-aead-nonce-local.",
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
	body := enclosingFunctionBody(ctx.Syntax(), call)
	nonce := ast.Unparen(call.Args[1])
	if !fixedNonce(ctx, body, nonce) {
		return nil, nil
	}
	reason := aeadReuse(ctx, body, call)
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
// a fixed nonce, or "" when it may seal only one: the receiver is a field
// of a value that is not local to the enclosing function declaration, or a
// package-level variable; or the Seal runs, without leaving the loop after
// it, in a loop over a receiver declared and assigned only outside it.
func aeadReuse(ctx *TypesContext, body *ast.BlockStmt, seal *ast.CallExpr) string {
	info := ctx.Info()
	receiver := ast.Unparen(ast.Unparen(seal.Fun).(*ast.SelectorExpr).X)
	declaration := enclosingDeclarationBody(ctx.Syntax(), seal)
	local := func(identifier *ast.Ident) bool {
		variable, ok := info.Uses[identifier].(*types.Var)
		return ok &&
			declaration != nil &&
			variable.Pos() >= declaration.Pos() &&
			variable.Pos() <= declaration.End()
	}
	switch current := receiver.(type) {
	case *ast.SelectorExpr:
		if root := chainRootIdentifier(current); root != nil && !local(root) {
			if _, isPackage := info.Uses[root].(*types.PkgName); isPackage {
				return "the AEAD is a package-level variable"
			}
			return "the AEAD is a field that outlives this call"
		}
	case *ast.Ident:
		if variable, ok := info.Uses[current].(*types.Var);
			ok && variable.Pkg() != nil && variable.Parent() == variable.Pkg().Scope() {
			return "the AEAD is a package-level variable"
		}
	}
	if body == nil {
		return ""
	}
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), seal.Pos(), seal.End())
	var loop ast.Node
	for _, node := range path {
		var loopBody *ast.BlockStmt
		switch current := node.(type) {
		case *ast.ForStmt:
			loopBody = current.Body
		case *ast.RangeStmt:
			loopBody = current.Body
		}
		if loop == nil &&
			loopBody != nil &&
			nodeSpans(body, node) &&
			nodeSpans(loopBody, seal) {
			loop = node
		}
	}
	if loop == nil ||
		leavesLoopAfter(path, loop) ||
		unchangedInLoop(info, seal.Args[2], loop, seal) &&
			unchangedInLoop(info, seal.Args[3], loop, seal) {
		return ""
	}
	root := chainRootIdentifier(receiver)
	if root == nil {
		return ""
	}
	object := info.Uses[root]
	if object == nil || nodeSpans(loop, object) {
		return ""
	}
	if changedInLoop(info, object, loop, nil) {
		return ""
	}
	return "Seal runs in a loop over the same AEAD"
}

// changedInLoop reports whether loop assigns object or a field chain rooted
// at it, takes its address, calls a pointer method on it, or, unless the
// call is skip, passes it to a call or writes one of its elements.
func changedInLoop(info *types.Info, object types.Object, loop ast.Node, skip *ast.CallExpr) bool {
	rooted := func(expression ast.Expr) bool {
		base := chainRootIdentifier(expression)
		return base != nil && info.ObjectOf(base) == object
	}
	changed := false
	ast.Inspect(
		loop,
		func(node ast.Node) bool {
			if changed {
				return false
			}
			switch current := node.(type) {
			case *ast.AssignStmt:
				for _, target := range current.Lhs {
					if index, ok := ast.Unparen(target).(*ast.IndexExpr);
						ok && skip != nil {
						target = index.X
					}
					if rooted(target) {
						changed = true
					}
				}
			case *ast.RangeStmt:
				if current.Tok == token.ASSIGN {
					for _, target := range
						[]ast.Expr{current.Key, current.Value} {
						if target != nil && rooted(target) {
							changed = true
						}
					}
				}
			case *ast.IncDecStmt:
				if index, ok := ast.Unparen(current.X).(*ast.IndexExpr);
					ok && skip != nil {
					changed = rooted(index.X)
				}
			case *ast.UnaryExpr:
				changed = current.Op == token.AND && rooted(current.X)
			case *ast.CallExpr:
				if current == skip || info.Types[current.Fun].IsType() {
					return true
				}
				if identifier, ok := ast.Unparen(current.Fun).(*ast.Ident); ok {
					if builtin, ok := info.Uses[identifier].(*types.Builtin);
						ok &&
							(builtin.Name() == "len" ||
								builtin.Name() == "cap") {
						return true
					}
				}
				if selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr);
					ok {
					if selection := info.Selections[selector];
						selection != nil &&
							selection.Kind() == types.MethodVal &&
							rooted(selector.X) {
						if _, pointer := selection.Obj().(*types.Func).
							Signature().
							Recv().
							Type().(*types.Pointer);
							pointer {
							changed = true
						}
					}
				}
				if skip != nil {
					for _, argument := range current.Args {
						if rooted(argument) {
							changed = true
						}
					}
				}
			}
			return !changed
		},
	)
	return changed
}

// unchangedInLoop reports whether a Seal plaintext or additional-data
// argument is the same on every iteration of loop: nil, a constant, or a
// variable declared outside the loop that the loop does not assign, write
// an element of, or pass to a call other than the Seal, len, or cap.
func unchangedInLoop(info *types.Info, argument ast.Expr, loop ast.Node, seal *ast.CallExpr) bool {
	argument = ast.Unparen(argument)
	if info.Types[argument].IsNil() || info.Types[argument].Value != nil {
		return true
	}
	identifier, ok := argument.(*ast.Ident)
	if !ok {
		return false
	}
	variable, ok := info.Uses[identifier].(*types.Var)
	if !ok || nodeSpans(loop, variable) {
		return false
	}
	return !changedInLoop(info, variable, loop, seal)
}

// enclosingDeclarationBody returns the body of the function declaration in
// file that contains node, so a local of the declaration stays local inside
// its function literals, or for a function literal outside any declaration
// the body of the outermost such literal.
func enclosingDeclarationBody(file *ast.File, node ast.Node) *ast.BlockStmt {
	for _, declaration := range file.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if ok && function.Body != nil && nodeSpans(function.Body, node) {
			return function.Body
		}
	}
	path, _ := astutil.PathEnclosingInterval(file, node.Pos(), node.End())
	var outermost *ast.BlockStmt
	for _, candidate := range path {
		if literal, ok := candidate.(*ast.FuncLit); ok {
			outermost = literal.Body
		}
	}
	return outermost
}

// leavesLoopAfter reports whether a statement list on path, from the
// innermost one holding the Seal up to the body of loop, ends in a
// statement that leaves loop: a return, a goto, a panic call, or a break or
// labeled continue whose target is loop or encloses it.
func leavesLoopAfter(path []ast.Node, loop ast.Node) bool {
	leaves := false
	for index := 0; !leaves && path[index] != loop; index++ {
		var list []ast.Stmt
		switch current := path[index].(type) {
		case *ast.BlockStmt:
			list = current.List
		case *ast.CaseClause:
			list = current.Body
		case *ast.CommClause:
			list = current.Body
		default:
			continue
		}
		switch last := list[len(list) - 1].(type) {
		case *ast.ReturnStmt:
			leaves = true
		case *ast.ExprStmt:
			call, _ := last.X.(*ast.CallExpr)
			leaves = call != nil && isPanicCall(call)
		case *ast.BranchStmt:
			leaves = branchLeaves(last, path[index + 1:], loop)
		}
	}
	return leaves
}

// branchLeaves reports whether a branch statement whose enclosing nodes,
// innermost first, are outer leaves loop. A list on the path to a Seal
// always holds the Seal, so the branch's target is among outer.
func branchLeaves(branch *ast.BranchStmt, outer []ast.Node, loop ast.Node) bool {
	switch branch.Tok {
	case token.GOTO:
		return true
	case token.FALLTHROUGH:
		return false
	}
	var target ast.Node
	for _, node := range outer {
		if target != nil {
			break
		}
		switch current := node.(type) {
		case *ast.LabeledStmt:
			if branch.Label != nil && current.Label.Name == branch.Label.Name {
				target = current
			}
		case *ast.SwitchStmt, *ast.TypeSwitchStmt, *ast.SelectStmt:
			if branch.Label == nil && branch.Tok == token.BREAK {
				target = node
			}
		case *ast.ForStmt, *ast.RangeStmt:
			if branch.Label == nil {
				target = node
			}
		}
	}
	if labeled, ok := target.(*ast.LabeledStmt); ok {
		return branch.Tok == token.BREAK && labeled.Stmt == loop ||
			labeled.Stmt != loop && nodeSpans(labeled, loop)
	}
	return branch.Tok == token.BREAK && target == loop
}

// isPanicCall reports whether call calls panic.
func isPanicCall(call *ast.CallExpr) bool {
	identifier, ok := ast.Unparen(call.Fun).(*ast.Ident)
	return ok && identifier.Name == "panic"
}

// chainRootIdentifier returns the identifier a selector chain starts from.
func chainRootIdentifier(expression ast.Expr) *ast.Ident {
	for {
		switch current := ast.Unparen(expression).(type) {
		case *ast.Ident:
			return current
		case *ast.SelectorExpr:
			expression = current.X
		case *ast.StarExpr:
			expression = current.X
		default:
			return nil
		}
	}
}

// nodeSpans reports whether outer spans the position of inner.
func nodeSpans(
	outer ast.Node,
	inner interface {
		Pos() token.Pos
	},
) bool {
	return outer != nil && outer.Pos() <= inner.Pos() && inner.Pos() < outer.End()
}

func fixedNonce(ctx *TypesContext, body *ast.BlockStmt, nonce ast.Expr) bool {
	info := ctx.Info()
	switch current := nonce.(type) {
	case *ast.CompositeLit:
		return constantElements(info, current)
	case *ast.CallExpr:
		if identifier, ok := ast.Unparen(current.Fun).(*ast.Ident); ok {
			if builtin, ok := info.Uses[identifier].(*types.Builtin);
				ok && builtin.Name() == "make" {
				return true
			}
		}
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
// AEAD Seal or Open, calls a method on it, copies into it, writes or
// increments one of its elements, reassigns it, or reads it into another
// variable through an assignment or a var declaration.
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
				if selector, ok := ast.Unparen(current.Fun).(*ast.SelectorExpr);
					ok && refers(selector.X) {
					filled = true
					return false
				}
				if identifier, ok := ast.Unparen(current.Fun).(*ast.Ident); ok {
					if builtin, ok := info.Uses[identifier].(*types.Builtin);
						ok && builtin.Name() != "copy" {
						return true
					}
				}
				for _, argument := range current.Args {
					if refersOutsideAEAD(info, argument, nonce) {
						filled = true
					}
				}
			case *ast.IncDecStmt:
				filled = refers(current.X)
			case *ast.ValueSpec:
				for _, value := range current.Values {
					if refersOutsideAEAD(info, value, nonce) {
						filled = true
					}
				}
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
					if refersOutsideAEAD(info, value, nonce) {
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

// refersOutsideAEAD reports whether expression mentions nonce other than as
// an argument of an AEAD Seal or Open call.
func refersOutsideAEAD(info *types.Info, expression ast.Expr, nonce *types.Var) bool {
	found := false
	ast.Inspect(
		expression,
		func(node ast.Node) bool {
			if found {
				return false
			}
			if call, ok := node.(*ast.CallExpr);
				ok &&
					(isAEADMethod(info, call, "Seal") ||
						isAEADMethod(info, call, "Open")) {
				return false
			}
			if identifier, ok := node.(*ast.Ident);
				ok && info.Uses[identifier] == nonce {
				found = true
			}
			return !found
		},
	)
	return found
}
