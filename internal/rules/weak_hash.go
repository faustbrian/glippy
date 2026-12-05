package rules

import (
	"fmt"
	"go/ast"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// weakHashFunction returns "MD5" or "SHA-1" when expression refers to the
// New or Sum function of crypto/md5 or crypto/sha1, and "" otherwise.
func weakHashFunction(info *types.Info, expression ast.Expr) string {
	var identifier *ast.Ident
	switch current := ast.Unparen(expression).(type) {
	case *ast.SelectorExpr:
		identifier = current.Sel
	case *ast.Ident:
		identifier = current
	default:
		return ""
	}
	function, _ := info.Uses[identifier].(*types.Func)
	if function == nil || function.Pkg() == nil {
		return ""
	}
	if function.Name() != "New" && function.Name() != "Sum" {
		return ""
	}
	switch function.Pkg().Path() {
	case "crypto/md5":
		return "MD5"
	case "crypto/sha1":
		return "SHA-1"
	}
	return ""
}

type weakHashRule struct{}

// NewWeakHashRule constructs the restriction rule for every use of MD5 and
// SHA-1.
func NewWeakHashRule() Rule {
	return weakHashRule{}
}

func (weakHashRule) Metadata() Metadata {
	metadata := securityMetadata(
		"weak-hash",
		"detects uses of the MD5 and SHA-1 hash functions",
		"MD5 and SHA-1 are broken for collision resistance: an attacker can make two inputs with the same digest, so neither may protect signatures, certificates, integrity checks against an attacker, or passwords. They remain fine for checksums that only detect accidental corruption and for protocols that require them, and a call site does not say which use it is. This restriction rule reports every reference to md5.New, md5.Sum, sha1.New, and sha1.Sum so that each use is reviewed and suppressed with its reason, as gosec does with G401, G501, and G505. The suspicious rule weak-hmac reports the narrow case of MD5 or SHA-1 passed directly to hmac.New.",
		[]NodeKind{NodeSelectorExpr},
		[]string{
			"Only qualified references to New and Sum of crypto/md5 and crypto/sha1 are reported; dot imports and the Size and BlockSize constants are not.",
			"Interoperability uses, such as the MD5 content checksums of storage APIs, the SHA-1 HMAC that RFC 4226 and RFC 6238 require for HOTP and TOTP, and the SHA-1 prefixes of the Have I Been Pwned range API, are reported and need a suppression with the reason.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Hash with SHA-256",
			Incorrect: "digest := md5.Sum(data)",
			Correct: "digest := sha256.Sum256(data)",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
}

func (weakHashRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	selector, ok := node.(*ast.SelectorExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"weak-hash requires a selector expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	if _, qualified := ctx.Info().Uses[selector.Sel].(*types.Func);
		!qualified || ctx.Info().Selections[selector] != nil {
		return nil, nil
	}
	name := weakHashFunction(ctx.Info(), selector)
	if name == "" {
		return nil, nil
	}
	range_, err := ctx.Range(selector)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "weak-hash",
			Message: name +
				" is broken for collision resistance and must not protect secrets or integrity",
			Range: range_,
			Help: "use SHA-256 or stronger, or suppress with the protocol that requires " +
				name,
		},
	}, nil
}

type weakHMACRule struct{}

// NewWeakHMACRule constructs the rule for HMACs built on MD5 or SHA-1.
func NewWeakHMACRule() Rule {
	return weakHMACRule{}
}

func (weakHMACRule) Metadata() Metadata {
	return securityMetadata(
		"weak-hmac",
		"detects HMACs built directly on MD5 or SHA-1",
		"hmac.New(md5.New, key) and hmac.New(sha1.New, key) build a message authentication code on a hash that is broken for collision resistance. HMAC's construction keeps HMAC-SHA1 unforgeable in practice today, but NIST SP 800-131A and most current protocols require SHA-256 or stronger for new MACs, and a new MAC on MD5 or SHA-1 is almost always a choice that was not deliberate. Use sha256.New. Where a protocol fixes the hash, as RFC 4226 and RFC 6238 do for HOTP and TOTP, suppress with the reason.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only crypto/hmac.New whose hash argument is md5.New or sha1.New, or a function literal that returns md5.New() or sha1.New(), is reported; a hash constructor passed through a variable or a parameter is not.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Build the MAC on SHA-256",
			Incorrect: "mac := hmac.New(sha1.New, key)",
			Correct: "mac := hmac.New(sha256.New, key)",
		},
	)
}

func (weakHMACRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf("weak-hmac requires a call expression and type information")
	}
	if isTestSourceFile(ctx) || len(call.Args) != 2 {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil ||
		function.Pkg() == nil ||
		function.Pkg().Path() != "crypto/hmac" ||
		function.Name() != "New" {
		return nil, nil
	}
	argument := ast.Unparen(call.Args[0])
	name := ""
	if weakHashFunction(info, argument) != "" {
		name = weakHashFunction(info, argument)
		if selector, ok := argument.(*ast.SelectorExpr); !ok || selector.Sel.Name != "New" {
			name = ""
		}
	} else if literal, ok := argument.(*ast.FuncLit); ok && len(literal.Body.List) == 1 {
		if result, ok := literal.Body.List[0].(*ast.ReturnStmt);
			ok && len(result.Results) == 1 {
			if inner, ok := ast.Unparen(result.Results[0]).(*ast.CallExpr);
				ok && len(inner.Args) == 0 {
				if selector, ok := ast.Unparen(inner.Fun).(*ast.SelectorExpr);
					ok && selector.Sel.Name == "New" {
					name = weakHashFunction(info, selector)
				}
			}
		}
	}
	if name == "" {
		return nil, nil
	}
	range_, err := ctx.Range(argument)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "weak-hmac",
			Message: "the HMAC is built on " +
				name +
				"; new MACs need SHA-256 or stronger",
			Range: range_,
			Help: "use sha256.New, or suppress with the protocol that requires " + name,
		},
	}, nil
}
