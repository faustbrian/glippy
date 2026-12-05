package rules

import (
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"

	"golang.org/x/tools/go/types/typeutil"
)

// weakHashFunction returns "MD5" or "SHA-1" when selector names the New or
// Sum function of crypto/md5 or crypto/sha1, and "" otherwise.
func weakHashFunction(info *types.Info, selector *ast.SelectorExpr) string {
	function, _ := info.Uses[selector.Sel].(*types.Func)
	if function == nil || function.Pkg() == nil || info.Selections[selector] != nil {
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

var weakCryptoHashes = map[string]string{"MD5": "MD5", "SHA1": "SHA-1", "MD5SHA1": "MD5+SHA-1"}

var weakX509Algorithms = map[string]string{
	"MD5WithRSA": "MD5",
	"SHA1WithRSA": "SHA-1",
	"DSAWithSHA1": "SHA-1",
	"ECDSAWithSHA1": "SHA-1",
}

// weakHashConstant returns the hash name when selector names crypto.MD5,
// crypto.SHA1, crypto.MD5SHA1, or an x509 signature algorithm built on MD5
// or SHA-1, and "" otherwise.
func weakHashConstant(info *types.Info, selector *ast.SelectorExpr) string {
	object, _ := info.Uses[selector.Sel].(*types.Const)
	if object == nil || object.Pkg() == nil || info.Selections[selector] != nil {
		return ""
	}
	switch object.Pkg().Path() {
	case "crypto":
		return weakCryptoHashes[object.Name()]
	case "crypto/x509":
		return weakX509Algorithms[object.Name()]
	}
	return ""
}

// weakCryptoHashValue returns the hash name when expression is a constant
// crypto.Hash equal to crypto.MD5, crypto.SHA1, or crypto.MD5SHA1.
func weakCryptoHashValue(info *types.Info, expression ast.Expr) string {
	typed := info.Types[ast.Unparen(expression)]
	named, _ := types.Unalias(typed.Type).(*types.Named)
	if typed.Value == nil ||
		named == nil ||
		named.Obj().Pkg() == nil ||
		named.Obj().Pkg().Path() != "crypto" ||
		named.Obj().Name() != "Hash" {
		return ""
	}
	for name, label := range weakCryptoHashes {
		weak, _ := named.Obj().Pkg().Scope().Lookup(name).(*types.Const)
		if weak != nil && constant.Compare(typed.Value, token.EQL, weak.Val()) {
			return label
		}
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
		"MD5 and SHA-1 are broken for collision resistance: an attacker can make two inputs with the same digest, so neither may protect signatures, certificates, or integrity checks against an attacker. Like every fast hash they are also unfit for passwords, which need a slow password hash such as Argon2id or bcrypt. They remain fine for checksums that only detect accidental corruption and for protocols that fix them, and a reference does not say which use it is. This restriction rule reports every reference to md5.New, md5.Sum, sha1.New, and sha1.Sum, to the crypto.MD5, crypto.SHA1, and crypto.MD5SHA1 hash identifiers, and to the x509 MD5WithRSA, SHA1WithRSA, DSAWithSHA1, and ECDSAWithSHA1 signature algorithms, so that each use is reviewed and suppressed with its reason, as gosec does with G401. The suspicious rule weak-signature-hash reports the narrow case of signing with these hashes.",
		[]NodeKind{NodeSelectorExpr},
		[]string{
			"Only package-qualified references are reported; a dot import of crypto/md5, crypto/sha1, crypto, or crypto/x509 is not, nor are the Size and BlockSize constants or an import with no reference. gosec G501 and G505 report the import itself.",
			"Interoperability uses, such as the MD5 content checksums of storage APIs, SHA-1 HMAC for HOTP and TOTP, whose RFC 6238 default is SHA-1, and the SHA-1 prefixes of the Have I Been Pwned range API, are reported and need a suppression with the reason.",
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
	name := weakHashFunction(ctx.Info(), selector)
	if name == "" {
		name = weakHashConstant(ctx.Info(), selector)
	}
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
				" is broken for collision resistance and must not protect signatures, integrity, or passwords",
			Range: range_,
			Help: "use SHA-256 or stronger, or suppress with the protocol that fixes " +
				name,
		},
	}, nil
}

type weakHMACRule struct{}

// NewWeakHMACRule constructs the restriction rule for HMACs built on MD5 or
// SHA-1.
func NewWeakHMACRule() Rule {
	return weakHMACRule{}
}

func (weakHMACRule) Metadata() Metadata {
	metadata := securityMetadata(
		"weak-hmac",
		"detects HMACs built directly on MD5 or SHA-1",
		"hmac.New(md5.New, key) and hmac.New(sha1.New, key) build a message authentication code on a hash that is broken for collision resistance. HMAC does not rely on collision resistance, so these MACs are not broken: NIST SP 800-131A Rev. 2, the current revision, rates HMAC with SHA-1 and a key of at least 112 bits acceptable, and RFC 6151 says HMAC-MD5 is not urgently at risk. NIST has proposed phasing SHA-1 out by 2030 and the Rev. 3 initial public draft follows that direction, so this restriction rule lets a codebase that wants SHA-256 or stronger for every new MAC find the remaining ones. Where a protocol fixes the hash, as HOTP does and TOTP does by default, suppress with the reason.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only crypto/hmac.New whose hash argument is md5.New or sha1.New, or a function literal that only returns md5.New() or sha1.New(), is reported; a hash constructor passed through a variable, a parameter, a wrapper function, or a dot import is not.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Build the MAC on SHA-256",
			Incorrect: "mac := hmac.New(sha1.New, key)",
			Correct: "mac := hmac.New(sha256.New, key)",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	return metadata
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
	constructor, _ := argument.(*ast.SelectorExpr)
	if literal, ok := argument.(*ast.FuncLit); ok && len(literal.Body.List) == 1 {
		if result, ok := literal.Body.List[0].(*ast.ReturnStmt);
			ok && len(result.Results) == 1 {
			if inner, ok := ast.Unparen(result.Results[0]).(*ast.CallExpr);
				ok && len(inner.Args) == 0 {
				constructor, _ = ast.Unparen(inner.Fun).(*ast.SelectorExpr)
			}
		}
	}
	if constructor == nil || constructor.Sel.Name != "New" {
		return nil, nil
	}
	name := weakHashFunction(info, constructor)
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
				"; this codebase requires SHA-256 or stronger for MACs",
			Range: range_,
			Help: "use sha256.New, or suppress with the protocol that fixes " + name,
		},
	}, nil
}

type weakSignatureHashRule struct{}

// NewWeakSignatureHashRule constructs the rule for digital signatures made
// over MD5 or SHA-1 digests.
func NewWeakSignatureHashRule() Rule {
	return weakSignatureHashRule{}
}

func (weakSignatureHashRule) Metadata() Metadata {
	return securityMetadata(
		"weak-signature-hash",
		"detects signatures generated over MD5 or SHA-1 digests",
		"A signature over an MD5 or SHA-1 digest is only as strong as the hash's collision resistance, which is broken: an attacker can prepare two documents with the same digest, get one signed, and present the signature on the other. NIST SP 800-131A Rev. 2 Table 8 lists SHA-1 for digital signature generation as \"Disallowed, except where specifically allowed by NIST protocol-specific guidance\", so a signature a legacy protocol mandates is still reported and its suppression must name the protocol. Sign with SHA-256 or stronger. Verifying an existing SHA-1 signature is legacy use that the standard still allows, so verification is not reported.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"The hash argument of crypto/rsa SignPKCS1v15 and SignPSS, where a constant non-zero Hash in SignPSS's rsa.PSSOptions literal overrides it as the function does, and the SignerOpts argument of a three-parameter Sign method whose last parameter is crypto.SignerOpts on a type that also has Public, as crypto.Signer requires, are checked, including an rsa.PSSOptions literal's Hash field; a hash held in a variable or chosen at run time is not.",
			"Signatures that a legacy protocol mandates, such as TLS 1.0 MD5SHA1 handshakes or OpenPGP and X.509 tooling that must produce SHA-1 signatures, are still reported; SP 800-131A allows them only \"where specifically allowed by NIST protocol-specific guidance\", so a suppression has to name that protocol.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Sign SHA-256 digests",
			Incorrect: "signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA1, digest[:])",
			Correct: "signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])",
		},
	)
}

func (weakSignatureHashRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"weak-signature-hash requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil {
		return nil, nil
	}
	signature, _ := function.Type().(*types.Signature)
	if signature == nil || len(call.Args) != signature.Params().Len() {
		return nil, nil
	}
	var hash ast.Expr
	switch {
	case function.Pkg().Path() == "crypto/rsa" &&
		signature.Recv() == nil &&
		(function.Name() == "SignPKCS1v15" || function.Name() == "SignPSS") &&
		len(call.Args) >= 3:
		hash = call.Args[2]
		if function.Name() == "SignPSS" && len(call.Args) == 5 {
			if override := signerOptsHash(info, call.Args[4]);
				override != nil && override != call.Args[4] {
				if value := info.Types[override].Value;
					value != nil && constant.Sign(value) != 0 {
					hash = override
				}
			}
		}
	case function.Name() == "Sign" &&
		signature.Recv() != nil &&
		signature.Params().Len() == 3 &&
		isSignerOptsType(signature.Params().At(2).Type()) &&
		implementsSigner(signature.Recv().Type()):
		hash = signerOptsHash(info, call.Args[2])
	}
	if hash == nil {
		return nil, nil
	}
	name := weakCryptoHashValue(info, hash)
	if name == "" {
		return nil, nil
	}
	range_, err := ctx.Range(hash)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "weak-signature-hash",
			Message: "the signature is generated over a " +
				name +
				" digest, whose collisions let an attacker reuse it on another document",
			Range: range_,
			Help: "sign SHA-256 or stronger digests",
		},
	}, nil
}

func isSignerOptsType(type_ types.Type) bool {
	named, _ := types.Unalias(type_).(*types.Named)
	return named != nil &&
		named.Obj().Pkg() != nil &&
		named.Obj().Pkg().Path() == "crypto" &&
		named.Obj().Name() == "SignerOpts"
}

// signerOptsHash returns the hash expression a SignerOpts argument names: the
// argument itself, or the Hash field of an rsa.PSSOptions literal.
func signerOptsHash(info *types.Info, argument ast.Expr) ast.Expr {
	expression := ast.Unparen(argument)
	if unary, ok := expression.(*ast.UnaryExpr); ok && unary.Op == token.AND {
		expression = ast.Unparen(unary.X)
	}
	literal, ok := expression.(*ast.CompositeLit)
	if !ok {
		return argument
	}
	for _, element := range literal.Elts {
		pair, ok := element.(*ast.KeyValueExpr)
		if !ok {
			continue
		}
		if key, ok := pair.Key.(*ast.Ident); ok && key.Name == "Hash" {
			return pair.Value
		}
	}
	return nil
}

// implementsSigner reports whether type_ has a Public method, as
// crypto.Signer requires alongside Sign.
func implementsSigner(type_ types.Type) bool {
	object, _, _ := types.LookupFieldOrMethod(type_, true, nil, "Public")
	function, ok := object.(*types.Func)
	return ok && function != nil
}
