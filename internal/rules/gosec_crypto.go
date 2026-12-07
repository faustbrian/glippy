package rules

import (
	"crypto/tls"
	"fmt"
	"go/ast"
	"go/constant"
	"go/token"
	"go/types"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/tools/go/ast/astutil"
	"golang.org/x/tools/go/types/typeutil"
)

// minimumRSAKeyBits is the smallest RSA modulus NIST SP 800-131A Rev. 2
// accepts for new keys, and the bound gosec G403 checks.
const minimumRSAKeyBits = 2048

type weakRSAKeyRule struct{}

// NewWeakRSAKeyRule constructs the rule for RSA keys generated with fewer
// than 2048 bits.
func NewWeakRSAKeyRule() Rule {
	return weakRSAKeyRule{}
}

func (weakRSAKeyRule) Metadata() Metadata {
	return securityMetadata(
		"weak-rsa-key",
		"detects RSA keys generated with fewer than 2048 bits",
		"NIST SP 800-131A Rev. 2 disallows RSA keys shorter than 2048 bits for generating signatures and for key establishment, because moduli of 1024 bits are within reach of a well-funded attacker. Go 1.24 refuses keys below 1024 bits unless GODEBUG rsa1024min=0 is set, but still generates 1024-bit keys. This rule reports rsa.GenerateKey and rsa.GenerateMultiPrimeKey called with a constant size below 2048 bits, as gosec does with G403.",
		[]NodeKind{NodeCallExpr},
		[]string{
			"Only a constant size is checked, including a named constant; a size held in a variable or read from configuration is not.",
			"gosec G403 checks rsa.GenerateKey with an integer literal; this rule also checks named constants and rsa.GenerateMultiPrimeKey.",
			"Test files are not reported, because tests often generate small keys for speed.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Generate a 2048-bit key",
			Incorrect: "key, err := rsa.GenerateKey(rand.Reader, 1024)",
			Correct: "key, err := rsa.GenerateKey(rand.Reader, 2048)",
		},
	)
}

func (weakRSAKeyRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	call, ok := node.(*ast.CallExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"weak-rsa-key requires a call expression and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	function, _ := typeutil.Callee(info, call).(*types.Func)
	if function == nil || function.Pkg() == nil || function.Pkg().Path() != "crypto/rsa" {
		return nil, nil
	}
	var size ast.Expr
	switch {
	case function.Name() == "GenerateKey" && len(call.Args) == 2:
		size = call.Args[1]
	case function.Name() == "GenerateMultiPrimeKey" && len(call.Args) == 3:
		size = call.Args[2]
	default:
		return nil, nil
	}
	value := info.Types[size].Value
	if value == nil || value.Kind() != constant.Int {
		return nil, nil
	}
	bits, exact := constant.Int64Val(value)
	if !exact || bits >= minimumRSAKeyBits {
		return nil, nil
	}
	range_, err := ctx.Range(size)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: "weak-rsa-key",
			Message: fmt.Sprintf(
				"the RSA key has %d bits; keys need at least %d bits",
				bits,
				minimumRSAKeyBits,
			),
			Range: range_,
			Help: "generate keys of at least 2048 bits, or 3072 bits for use beyond 2030",
		},
	}, nil
}

// brokenPrimitive describes a cipher or hash whose package-level reference
// a rule reports, and the message and help for it.
type brokenPrimitive struct {
	name string
	message string
	help string
}

const (
	brokenCipherMessage = " is a broken cipher and must not protect data"
	brokenHashMessage = " is a broken hash and must not protect integrity, signatures, or passwords"
	legacyHashMessage = " is a legacy hash with an 80-bit collision bound and must not protect new integrity checks or signatures"
)

var (
	desPrimitive = brokenPrimitive{
		"DES",
		brokenCipherMessage,
		"use AES-GCM through crypto/aes and crypto/cipher",
	}
	tripleDESPrimitive = brokenPrimitive{
		"Triple DES",
		brokenCipherMessage,
		"use AES-GCM through crypto/aes and crypto/cipher",
	}
	rc4Primitive = brokenPrimitive{
		"RC4",
		brokenCipherMessage,
		"use AES-GCM or ChaCha20-Poly1305",
	}
	md4Primitive = brokenPrimitive{"MD4", brokenHashMessage, "use SHA-256 or stronger"}
	ripemd160Primitive = brokenPrimitive{
		"RIPEMD-160",
		legacyHashMessage,
		"use SHA-256 or stronger",
	}
)

var weakCipherFunctions = map[string]map[string]brokenPrimitive{
	"crypto/des": {"NewCipher": desPrimitive, "NewTripleDESCipher": tripleDESPrimitive},
	"crypto/rc4": {"NewCipher": rc4Primitive},
}

// weakLegacyHashObjects are the MD4 and RIPEMD-160 constructors of
// golang.org/x/crypto and their crypto.Hash identifiers.
var weakLegacyHashObjects = map[string]map[string]brokenPrimitive{
	"golang.org/x/crypto/md4": {"New": md4Primitive},
	"golang.org/x/crypto/ripemd160": {"New": ripemd160Primitive},
	"crypto": {"MD4": md4Primitive, "RIPEMD160": ripemd160Primitive},
}

// brokenPrimitiveReference returns the primitive that selector names when it
// is a package-qualified reference to one of the listed functions or
// constants.
func brokenPrimitiveReference(
	info *types.Info,
	selector *ast.SelectorExpr,
	objects map[string]map[string]brokenPrimitive,
) (brokenPrimitive, bool) {
	object := info.Uses[selector.Sel]
	switch object.(type) {
	case *types.Func, *types.Const:
	default:
		return brokenPrimitive{}, false
	}
	if object.Pkg() == nil || info.Selections[selector] != nil {
		return brokenPrimitive{}, false
	}
	primitive, found := objects[object.Pkg().Path()][object.Name()]
	return primitive, found
}

type weakCipherRule struct{}

// NewWeakCipherRule constructs the rule for the DES, Triple DES and RC4
// ciphers.
func NewWeakCipherRule() Rule {
	return weakCipherRule{}
}

func (weakCipherRule) Metadata() Metadata {
	return securityMetadata(
		"weak-cipher",
		"detects uses of the DES, Triple DES and RC4 ciphers",
		"DES has a 56-bit key that can be searched exhaustively, Triple DES has a 64-bit block that Sweet32 attacks exploit after a few dozen gigabytes, and NIST SP 800-131A Rev. 2 disallowed it for encryption after 2023, and RC4's keystream is biased enough that RFC 7465 prohibits it in TLS. This rule reports every package-qualified reference to des.NewCipher, des.NewTripleDESCipher, and rc4.NewCipher, called or used as a value, as gosec does with G405. Encrypt with AES-GCM or ChaCha20-Poly1305; where a legacy protocol fixes one of these ciphers, suppress with the protocol's name.",
		[]NodeKind{NodeSelectorExpr},
		[]string{
			"Only package-qualified references are reported; a dot import of crypto/des or crypto/rc4 is not, nor is an import with no reference. The restriction rule weak-crypto-import reports the import itself, as gosec G502 and G503 do.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Encrypt with AES-GCM",
			Incorrect: "block, err := des.NewTripleDESCipher(key)",
			Correct: "block, err := aes.NewCipher(key)",
		},
	)
}

func (weakCipherRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return reportBrokenPrimitive(ctx, node, "weak-cipher", weakCipherFunctions)
}

type weakLegacyHashRule struct{}

// NewWeakLegacyHashRule constructs the rule for the MD4 and RIPEMD-160 hash
// functions.
func NewWeakLegacyHashRule() Rule {
	return weakLegacyHashRule{}
}

func (weakLegacyHashRule) Metadata() Metadata {
	return securityMetadata(
		"weak-legacy-hash",
		"detects uses of the MD4 and RIPEMD-160 hash functions",
		"MD4 is broken for collision and preimage resistance, and RIPEMD-160, though not broken, has only an 80-bit collision bound; golang.org/x/crypto deprecates both packages and says they are kept only for compatibility with legacy systems. This rule reports every package-qualified reference to md4.New and ripemd160.New from golang.org/x/crypto, called or used as a value, as gosec does with G406, and to the crypto.MD4 and crypto.RIPEMD160 hash identifiers used to hash: as the receiver of New or HashFunc, or as a crypto.Hash argument. Hash with SHA-256 or stronger; where a legacy format fixes one of these hashes, such as NTLM or Bitcoin addresses, suppress with the format's name.",
		[]NodeKind{NodeSelectorExpr},
		[]string{
			"Only package-qualified references are reported; a dot import is not, nor is an import with no reference. The restriction rule weak-crypto-import reports the import itself, as gosec G506 and G507 do.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Hash with SHA-256",
			Incorrect: "digest := md4.New()",
			Correct: "digest := sha256.New()",
		},
	)
}

func (weakLegacyHashRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	return reportBrokenPrimitive(ctx, node, "weak-legacy-hash", weakLegacyHashObjects)
}

// usesHashConstant reports whether a crypto.Hash constant is used to hash:
// as the receiver of New or HashFunc, or as a crypto.Hash argument. A
// comparison such as h == crypto.MD4, which rejects the hash, is not a use.
func usesHashConstant(ctx *TypesContext, selector *ast.SelectorExpr) bool {
	// The path always ends at the file, so the selector has a parent.
	path, _ := astutil.PathEnclosingInterval(ctx.Syntax(), selector.Pos(), selector.End())
	index := 1
	for {
		if _, paren := path[index].(*ast.ParenExpr); !paren {
			break
		}
		index++
	}
	switch parent := path[index].(type) {
	case *ast.SelectorExpr:
		return parent.Sel.Name == "New" || parent.Sel.Name == "HashFunc"
	case *ast.CallExpr:
		signature, _ := ctx.Info().TypeOf(parent.Fun).(*types.Signature)
		if signature == nil {
			return false
		}
		for position, argument := range parent.Args {
			if ast.Unparen(argument) != selector ||
				position >= signature.Params().Len() {
				continue
			}
			return isNamedReceiver(
				signature.Params().At(position).Type(),
				"crypto",
				"Hash",
			)
		}
	}
	return false
}

func reportBrokenPrimitive(
	ctx *TypesContext,
	node ast.Node,
	ruleID string,
	objects map[string]map[string]brokenPrimitive,
) ([]Finding, error) {
	selector, ok := node.(*ast.SelectorExpr)
	if !ok || ctx == nil || ctx.Info() == nil {
		return nil, fmt.Errorf(
			"%s requires a selector expression and type information",
			ruleID,
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	primitive, found := brokenPrimitiveReference(ctx.Info(), selector, objects)
	if !found {
		return nil, nil
	}
	if _, isConstant := ctx.Info().Uses[selector.Sel].(*types.Const);
		isConstant && !usesHashConstant(ctx, selector) {
		return nil, nil
	}
	range_, err := ctx.Range(selector)
	if err != nil {
		return nil, err
	}
	return []Finding{
		{
			MessageKey: ruleID,
			Message: primitive.name + primitive.message,
			Range: range_,
			Help: primitive.help +
				", or suppress with the protocol that fixes " +
				primitive.name,
		},
	}, nil
}

// weakCryptoImports maps each package whose import gosec blocks to the
// primitive it provides and its gosec ID.
var weakCryptoImports = map[string]struct {
	name, gosecID string
}{
	"crypto/des": {"DES and Triple DES", "G502"},
	"crypto/rc4": {"RC4", "G503"},
	"golang.org/x/crypto/md4": {"MD4", "G506"},
	"golang.org/x/crypto/ripemd160": {"RIPEMD-160", "G507"},
}

type weakCryptoImportRule struct{}

// NewWeakCryptoImportRule constructs the restriction rule for imports of the
// DES, RC4, MD4 and RIPEMD-160 packages.
func NewWeakCryptoImportRule() Rule {
	return weakCryptoImportRule{}
}

func (weakCryptoImportRule) Metadata() Metadata {
	metadata := securityMetadata(
		"weak-crypto-import",
		"detects imports of the DES, RC4, MD4 and RIPEMD-160 packages",
		"crypto/des, crypto/rc4, golang.org/x/crypto/md4, and golang.org/x/crypto/ripemd160 provide only broken primitives. This restriction rule reports every import of them, including blank and dot imports, so that a codebase can keep the remaining legacy uses in reviewed, suppressed places, as gosec does with G502, G503, G506, and G507. The suspicious rules weak-cipher and weak-legacy-hash report the references themselves.",
		[]NodeKind{NodeFile},
		[]string{
			"gosec G504 also blocks net/http/cgi, for the httpoxy flaw (CVE-2016-5386) of Go before 1.6.3; Go has ignored the Proxy request header since then and Glippy supports only Go 1.25 and later, so that import is not reported.",
			"deprecated-identifier-use also reports imports of the deprecated golang.org/x/crypto md4 and ripemd160 packages, so a codebase that enables both rules sees those imports twice.",
			"Test files are not reported.",
			"Generated files are excluded.",
		},
		Example{
			Title: "Import a current primitive",
			Incorrect: "import \"crypto/des\"",
			Correct: "import \"crypto/aes\"",
		},
	)
	metadata.Presets = []Preset{PresetRestriction}
	metadata.Requirement = RequireSyntax
	return metadata
}

func (weakCryptoImportRule) RunSyntax(ctx *Context, node ast.Node) ([]Finding, error) {
	file, ok := node.(*ast.File)
	if !ok || ctx == nil {
		return nil, fmt.Errorf("weak-crypto-import requires a file")
	}
	if ctx.File() != nil && strings.HasSuffix(filepath.Base(ctx.File().Path()), "_test.go") {
		return nil, nil
	}
	findings := make([]Finding, 0)
	for _, specification := range file.Imports {
		// A path that does not unquote is empty and matches nothing.
		path, _ := strconv.Unquote(specification.Path.Value)
		weak, found := weakCryptoImports[path]
		if !found {
			continue
		}
		range_, err := ctx.Range(specification)
		if err != nil {
			return nil, err
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "weak-crypto-import",
				Message: fmt.Sprintf(
					"%s provides only %s, which is broken",
					path,
					weak.name,
				),
				Range: range_,
				Help: "use a current primitive, or suppress with the protocol that fixes " +
					weak.name,
			},
		)
	}
	return findings, nil
}

// minimumTLSVersion is TLS 1.2, the oldest version RFC 8996 and NIST SP
// 800-52 Rev. 2 still allow.
const minimumTLSVersion = 0x0303

var tlsVersionNames = map[int64]string{0x0300: "SSL 3.0", 0x0301: "TLS 1.0", 0x0302: "TLS 1.1"}

type tlsWeakVersionRule struct{}

// NewTLSWeakVersionRule constructs the rule for tls.Config values that allow
// or cap at TLS versions older than 1.2.
func NewTLSWeakVersionRule() Rule {
	return tlsWeakVersionRule{}
}

func (tlsWeakVersionRule) Metadata() Metadata {
	return securityMetadata(
		"tls-weak-version",
		"detects tls.Config values that allow TLS versions older than 1.2",
		"RFC 8996 deprecates TLS 1.0 and 1.1, and NIST SP 800-52 Rev. 2 requires TLS 1.2 or later. Since Go 1.22 a tls.Config without MinVersion negotiates TLS 1.2 or later on both sides, so the old versions come back only when MinVersion is set below TLS 1.2, or when MaxVersion caps the connection below it. This rule reports a constant MinVersion or MaxVersion below tls.VersionTLS12 in a tls.Config literal or a field assignment, as gosec does with G402.",
		[]NodeKind{NodeCompositeLit, NodeAssignStmt},
		[]string{
			"Only a constant version is checked, including a named constant; a version held in a variable or chosen at run time is not, while gosec G402 also follows a variable's initializer.",
			"A zero version is not reported, because it selects Go's defaults. gosec G402 also reports a MaxVersion of TLS 1.2, which disables TLS 1.3 but is not a weakness; this rule does not.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Leave the minimum at TLS 1.2",
			Incorrect: "config := &tls.Config{MinVersion: tls.VersionTLS10}",
			Correct: "config := &tls.Config{MinVersion: tls.VersionTLS12}",
		},
	)
}

func (tlsWeakVersionRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"tls-weak-version requires a composite literal or assignment and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, field := range tlsConfigFields(info, node, "MinVersion", "MaxVersion") {
		value := info.Types[field.value].Value
		if value == nil || value.Kind() != constant.Int {
			continue
		}
		version, exact := constant.Int64Val(value)
		if !exact || version == 0 || version >= minimumTLSVersion {
			continue
		}
		name, known := tlsVersionNames[version]
		if !known {
			name = fmt.Sprintf("version %#04x", version)
		}
		range_, err := ctx.Range(field.value)
		if err != nil {
			return nil, err
		}
		message := "the TLS configuration allows " + name + ", which is deprecated"
		if field.name == "MaxVersion" {
			message = "the TLS configuration caps connections at " +
				name +
				", which is deprecated"
		}
		findings = append(
			findings,
			Finding{
				MessageKey: "tls-weak-version",
				Message: message,
				Range: range_,
				Help: "remove the setting to use Go's defaults, or set tls.VersionTLS12 or later",
			},
		)
	}
	return findings, nil
}

// intermediateCipherSuites are the TLS 1.2 cipher suites of Mozilla's
// intermediate configuration, which gosec G402 accepts, and the TLS 1.3
// suites.
var intermediateCipherSuites = map[string]bool{
	"TLS_AES_128_GCM_SHA256": true,
	"TLS_AES_256_GCM_SHA384": true,
	"TLS_CHACHA20_POLY1305_SHA256": true,
	"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256": true,
	"TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256": true,
	"TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384": true,
	"TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384": true,
	"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305": true,
	"TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256": true,
	"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305": true,
	"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256": true,
	"TLS_DHE_RSA_WITH_AES_128_GCM_SHA256": true,
	"TLS_DHE_RSA_WITH_AES_256_GCM_SHA384": true,
}

type tlsWeakCipherSuiteRule struct{}

// NewTLSWeakCipherSuiteRule constructs the rule for tls.Config cipher suite
// lists that name suites outside Mozilla's intermediate configuration.
func NewTLSWeakCipherSuiteRule() Rule {
	return tlsWeakCipherSuiteRule{}
}

func (tlsWeakCipherSuiteRule) Metadata() Metadata {
	return securityMetadata(
		"tls-weak-cipher-suite",
		"detects tls.Config cipher suite lists with suites outside Mozilla's intermediate configuration",
		"Go's default TLS 1.2 cipher suites are already safe, so a CipherSuites list only adds risk when it names a suite without forward secrecy, such as RSA key exchange, or a CBC, RC4, or Triple DES suite, which padding-oracle, bias, and Sweet32 attacks target. This rule reports each constant cipher suite ID in a CipherSuites composite literal of a tls.Config literal or field assignment that is not in Mozilla's intermediate configuration: the ECDHE and DHE suites with AES-GCM or ChaCha20-Poly1305, and the TLS 1.3 suites. gosec reports the same list as G402.",
		[]NodeKind{NodeCompositeLit, NodeAssignStmt},
		[]string{
			"Only constant elements, such as crypto/tls constants, named constants, and integer literals, of a composite literal assigned to CipherSuites are checked; a list built elsewhere, held in a variable, or returned by a function is not, nor is an ID crypto/tls does not know.",
			"Test files are not reported.",
			"Generated files and packages with type errors are excluded.",
		},
		Example{
			Title: "Keep forward-secret AEAD suites",
			Incorrect: "config := &tls.Config{CipherSuites: []uint16{tls.TLS_RSA_WITH_AES_128_CBC_SHA}}",
			Correct: "config := &tls.Config{CipherSuites: []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256}}",
		},
	)
}

func (tlsWeakCipherSuiteRule) RunTypes(ctx *TypesContext, node ast.Node) ([]Finding, error) {
	if ctx == nil || ctx.Info() == nil || node == nil {
		return nil, fmt.Errorf(
			"tls-weak-cipher-suite requires a composite literal or assignment and type information",
		)
	}
	if isTestSourceFile(ctx) {
		return nil, nil
	}
	info := ctx.Info()
	findings := make([]Finding, 0)
	for _, field := range tlsConfigFields(info, node, "CipherSuites") {
		list, ok := ast.Unparen(field.value).(*ast.CompositeLit)
		if !ok {
			continue
		}
		for _, element := range list.Elts {
			if pair, ok := element.(*ast.KeyValueExpr); ok {
				element = pair.Value
			}
			name := cipherSuiteName(info, element)
			if name == "" || intermediateCipherSuites[name] {
				continue
			}
			range_, err := ctx.Range(element)
			if err != nil {
				return nil, err
			}
			findings = append(
				findings,
				Finding{
					MessageKey: "tls-weak-cipher-suite",
					Message: name +
						" lacks forward secrecy or uses a broken cipher or mode",
					Range: range_,
					Help: "remove the suite, or remove CipherSuites to use Go's defaults",
				},
			)
		}
	}
	return findings, nil
}

// cipherSuiteName returns the crypto/tls name of the cipher suite a
// constant expression denotes, or "" for a non-constant expression or an ID
// crypto/tls does not know.
func cipherSuiteName(info *types.Info, expression ast.Expr) string {
	value := info.Types[ast.Unparen(expression)].Value
	if value == nil || value.Kind() != constant.Int {
		return ""
	}
	// CipherSuites is a []uint16, so a constant element fits in 16 bits.
	id, _ := constant.Uint64Val(value)
	name := tls.CipherSuiteName(uint16(id))
	if strings.HasPrefix(name, "0x") {
		return ""
	}
	return name
}

// tlsConfigField is one field value a tls.Config literal or assignment sets.
type tlsConfigField struct {
	name string
	value ast.Expr
}

// tlsConfigFields returns the values node sets for the named tls.Config
// fields: the keyed elements of a tls.Config composite literal, or the
// right-hand sides of plain assignments to those fields.
func tlsConfigFields(info *types.Info, node ast.Node, names ...string) []tlsConfigField {
	wanted := func(name string) bool {
		for _, candidate := range names {
			if candidate == name {
				return true
			}
		}
		return false
	}
	var fields []tlsConfigField
	switch node := node.(type) {
	case *ast.CompositeLit:
		if !isTLSConfigType(info.TypeOf(node)) {
			return nil
		}
		// tls.Config has unexported fields, so its literals are always keyed.
		for _, element := range node.Elts {
			pair := element.(*ast.KeyValueExpr)
			if key, ok := pair.Key.(*ast.Ident); ok && wanted(key.Name) {
				fields = append(fields, tlsConfigField{key.Name, pair.Value})
			}
		}
	case *ast.AssignStmt:
		if node.Tok != token.ASSIGN || len(node.Lhs) != len(node.Rhs) {
			return nil
		}
		for index, target := range node.Lhs {
			selector, ok := ast.Unparen(target).(*ast.SelectorExpr)
			if ok &&
				wanted(selector.Sel.Name) &&
				isTLSConfigField(info, selector, selector.Sel.Name) {
				fields = append(
					fields,
					tlsConfigField{selector.Sel.Name, node.Rhs[index]},
				)
			}
		}
	}
	return fields
}
