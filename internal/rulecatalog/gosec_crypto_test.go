package rulecatalog_test

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/analysis"
	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
	"github.com/faustbrian/glippy/internal/source"
)

// legacyCryptoFixture adds a stub golang.org/x/crypto module with the md4 and
// ripemd160 packages so fixtures build without a network dependency.
func legacyCryptoFixture(source string) map[string]string {
	return map[string]string{
		"sample.go": source,
		"go.mod": "module example.com/security\n\ngo 1.25.0\n\nrequire golang.org/x/crypto v0.0.0\n\nreplace golang.org/x/crypto => ./x/crypto\n",
		"x/crypto/go.mod": "module golang.org/x/crypto\n\ngo 1.25.0\n",
		"x/crypto/md4/md4.go": "package md4\n\nimport \"hash\"\n\nconst Size = 16\n\nfunc New() hash.Hash { return nil }\n",
		"x/crypto/ripemd160/ripemd160.go": "package ripemd160\n\nimport \"hash\"\n\nconst Size = 20\n\nfunc New() hash.Hash { return nil }\n",
	}
}

func TestWeakRSAKeyReportsSmallConstantSizes(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/rand"
	"crypto/rsa"
)

const legacyBits = 1536

func keys(bits int) {
	_, _ = rsa.GenerateKey(rand.Reader, 1024)
	_, _ = rsa.GenerateKey(rand.Reader, legacyBits)
	_, _ = rsa.GenerateMultiPrimeKey(rand.Reader, 3, 2047)
	_, _ = rsa.GenerateKey(rand.Reader, 2048)
	_, _ = rsa.GenerateKey(rand.Reader, 4096)
	_, _ = rsa.GenerateKey(rand.Reader, bits)
	_, _ = rsa.GenerateMultiPrimeKey(rand.Reader, 2, 3072)
	_ = (&rsa.PrivateKey{}).Validate()
	_ = helper(512)
}

func helper(bits int) int { return bits }
`
	result := runSecurityRule(t, "weak-rsa-key", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"weak-rsa-key",
		"weak-rsa-key",
		[]string{"1024", "legacyBits", "2047"},
	)
	if message := result.Files[0].Diagnostics[1].Message;
		message != "the RSA key has 1536 bits; keys need at least 2048 bits" {
		t.Fatalf("weak-rsa-key message = %q", message)
	}
}

func TestWeakCipherReportsDESTripleDESAndRC4(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/aes"
	"crypto/des"
	legacy "crypto/rc4"
)

func ciphers(key []byte) {
	_, _ = des.NewCipher(key)
	_, _ = des.NewTripleDESCipher(key)
	_, _ = legacy.NewCipher(key)
	constructor := des.NewCipher
	_ = constructor
	_ = des.BlockSize
	var _ des.KeySizeError
	_, _ = aes.NewCipher(key)
}
`
	result := runSecurityRule(t, "weak-cipher", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"weak-cipher",
		"weak-cipher",
		[]string{
			"des.NewCipher",
			"des.NewTripleDESCipher",
			"legacy.NewCipher",
			"des.NewCipher",
		},
	)
	want := []string{"DES", "Triple DES", "RC4", "DES"}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			want[index] + " is a broken cipher and must not protect data" {
			t.Fatalf("weak-cipher diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestWeakCipherIgnoresDotImportsAndTests(t *testing.T) {
	t.Parallel()

	input := `package sample

import . "crypto/rc4"

func cipher(key []byte) { _, _ = NewCipher(key) }
`
	result := runSecurityRule(
		t,
		"weak-cipher",
		map[string]string{
			"sample.go": input,
			"sample_test.go": "package sample\n\nimport \"crypto/des\"\n\nfunc testCipher() { _, _ = des.NewCipher(nil) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("weak-cipher reported %#v", file.Diagnostics)
		}
	}
}

func TestWeakLegacyHashReportsMD4AndRIPEMD160(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto"
	"crypto/sha256"

	"golang.org/x/crypto/md4"
	"golang.org/x/crypto/ripemd160"
)

func hashes() {
	_ = md4.New()
	_ = ripemd160.New()
	_ = md4.Size
	_ = sha256.New()
	_ = crypto.MD4.New()
	_ = (crypto.MD4).HashFunc()
	useHash(crypto.RIPEMD160)
	_ = crypto.RIPEMD160.Available()
	_ = crypto.SHA256.New()
	var h crypto.Hash
	if h == crypto.MD4 || h == crypto.RIPEMD160 {
	}
	describe(crypto.MD4)
	_ = []crypto.Hash{crypto.RIPEMD160}
	_ = crypto.Hash(crypto.MD4)
	logHashes(crypto.SHA256, crypto.MD4)
	useTwo(crypto.SHA256, crypto.RIPEMD160)
}

func useHash(hash crypto.Hash) {}

func useTwo(first, second crypto.Hash) {}

func logHashes(hashes ...crypto.Hash) {}

func describe(value any) {}
`
	result := runSecurityRule(t, "weak-legacy-hash", legacyCryptoFixture(input))
	want := []string{
		"md4.New",
		"ripemd160.New",
		"crypto.MD4",
		"crypto.MD4",
		"crypto.RIPEMD160",
		"crypto.RIPEMD160",
	}
	if len(result.Files) != 1 || len(result.Files[0].Diagnostics) != len(want) {
		t.Fatalf("weak-legacy-hash result = %#v", result)
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if text := input[diagnostic.Range.Start:diagnostic.Range.End];
			text != want[index] || diagnostic.MessageKey != "weak-legacy-hash" {
			t.Fatalf("weak-legacy-hash diagnostic %d = %q", index, text)
		}
	}
	if message := result.Files[0].Diagnostics[1].Message;
		message !=
			"RIPEMD-160 is a legacy hash with an 80-bit collision bound and must not protect new integrity checks or signatures" {
		t.Fatalf("weak-legacy-hash message = %q", message)
	}
}

func TestWeakCryptoImportReportsEveryImportForm(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/aes"
	_ "crypto/des"
	. "crypto/rc4"
	"net/http/cgi"

	weak "golang.org/x/crypto/md4"
	"golang.org/x/crypto/ripemd160"
)

var (
	_ = aes.BlockSize
	_ = NewCipher
	_ = cgi.Handler{}
	_ = weak.Size
	_ = ripemd160.Size
)
`
	result := analysis.PackageResult{
		Files: []analysis.Result{runWeakCryptoImport(t, "sample.go", input)},
	}
	assertRuleRanges(
		t,
		input,
		result,
		"weak-crypto-import",
		"weak-crypto-import",
		[]string{
			"_ \"crypto/des\"",
			". \"crypto/rc4\"",
			"weak \"golang.org/x/crypto/md4\"",
			"\"golang.org/x/crypto/ripemd160\"",
		},
	)
	if message := result.Files[0].Diagnostics[0].Message;
		message != "crypto/des provides only DES and Triple DES, which is broken" {
		t.Fatalf("weak-crypto-import message = %q", message)
	}
}

func TestTLSWeakVersionReportsLowConstantVersions(t *testing.T) {
	t.Parallel()

	input := `package sample

import "crypto/tls"

const legacyMinimum = tls.VersionTLS11

func configs(version uint16) {
	_ = &tls.Config{MinVersion: tls.VersionTLS10}
	_ = tls.Config{MinVersion: legacyMinimum, MaxVersion: tls.VersionSSL30}
	_ = &tls.Config{MaxVersion: 0x0302}
	var config tls.Config
	config.MinVersion = tls.VersionTLS10
	config.MaxVersion, config.MinVersion = tls.VersionTLS13, tls.VersionTLS11
	_ = &tls.Config{MinVersion: 0}
	_ = &tls.Config{MinVersion: tls.VersionTLS12, MaxVersion: tls.VersionTLS12}
	_ = &tls.Config{MinVersion: tls.VersionTLS13, MaxVersion: 0, ServerName: "example.com"}
	_ = &tls.Config{MinVersion: version}
	config.MinVersion = version
	config.MinVersion += 1
}
`
	result := runSecurityRule(t, "tls-weak-version", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"tls-weak-version",
		"tls-weak-version",
		[]string{
			"tls.VersionTLS10",
			"legacyMinimum",
			"tls.VersionSSL30",
			"0x0302",
			"tls.VersionTLS10",
			"tls.VersionTLS11",
		},
	)
	want := []string{
		"the TLS configuration allows TLS 1.0, which is deprecated",
		"the TLS configuration allows TLS 1.1, which is deprecated",
		"the TLS configuration caps connections at SSL 3.0, which is deprecated",
		"the TLS configuration caps connections at TLS 1.1, which is deprecated",
		"the TLS configuration allows TLS 1.0, which is deprecated",
		"the TLS configuration allows TLS 1.1, which is deprecated",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] {
			t.Fatalf("tls-weak-version diagnostic %d = %q", index, diagnostic.Message)
		}
	}
}

func TestTLSWeakVersionNamesUnknownVersions(t *testing.T) {
	t.Parallel()

	input := `package sample

import "crypto/tls"

var config = &tls.Config{MinVersion: 0x0200}
`
	result := runSecurityRule(t, "tls-weak-version", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"tls-weak-version",
		"tls-weak-version",
		[]string{"0x0200"},
	)
	if message := result.Files[0].Diagnostics[0].Message;
		message != "the TLS configuration allows version 0x0200, which is deprecated" {
		t.Fatalf("tls-weak-version message = %q", message)
	}
}

func TestTLSWeakCipherSuiteReportsSuitesOutsideIntermediate(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/tls"
	. "crypto/tls"
)

const legacySuite = tls.TLS_RSA_WITH_AES_256_CBC_SHA

func configs(suites []uint16, suite uint16) {
	_ = &tls.Config{
		CipherSuites: []uint16{
			tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			(tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA),
			3: TLS_RSA_WITH_RC4_128_SHA,
			suite,
			0x0005,
			legacySuite,
			0xfefe,
			0x1301,
		},
	}
	var config tls.Config
	config.CipherSuites = []uint16{tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA, tls.TLS_AES_128_GCM_SHA256}
	_ = &tls.Config{CipherSuites: suites}
	_ = &tls.Config{CipherSuites: []uint16{tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256}}
	_ = []uint16{tls.TLS_RSA_WITH_AES_128_CBC_SHA}
}
`
	result := runSecurityRule(t, "tls-weak-cipher-suite", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"tls-weak-cipher-suite",
		"tls-weak-cipher-suite",
		[]string{
			"tls.TLS_RSA_WITH_AES_128_GCM_SHA256",
			"(tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA)",
			"TLS_RSA_WITH_RC4_128_SHA",
			"0x0005",
			"legacySuite",
			"tls.TLS_RSA_WITH_3DES_EDE_CBC_SHA",
		},
	)
	if message := result.Files[0].Diagnostics[0].Message;
		message !=
			"TLS_RSA_WITH_AES_128_GCM_SHA256 lacks forward secrecy or uses a broken cipher or mode" {
		t.Fatalf("tls-weak-cipher-suite message = %q", message)
	}
}

func TestTLSRulesIgnoreTests(t *testing.T) {
	t.Parallel()

	for _, id := range []string{"tls-weak-cipher-suite", "tls-weak-version", "weak-rsa-key"} {
		result := runSecurityRule(
			t,
			id,
			map[string]string{
				"sample.go": "package sample\n",
				"sample_test.go": "package sample\n\nimport (\n\t\"crypto/des\"\n\t\"crypto/rand\"\n\t\"crypto/rsa\"\n\t\"crypto/tls\"\n)\n\nvar _ = des.BlockSize\n\nvar testConfig = &tls.Config{MinVersion: tls.VersionTLS10, CipherSuites: []uint16{tls.TLS_RSA_WITH_RC4_128_SHA}}\n\nfunc testKey() { _, _ = rsa.GenerateKey(rand.Reader, 512) }\n",
			},
		)
		for _, file := range result.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf("%s reported %#v", id, file.Diagnostics)
			}
		}
	}
}

func TestWeakCryptoImportIgnoresTests(t *testing.T) {
	t.Parallel()

	result := runWeakCryptoImport(
		t,
		"sample_test.go",
		"package sample\n\nimport _ \"crypto/des\"\n",
	)
	if len(result.Diagnostics) != 0 {
		t.Fatalf("weak-crypto-import reported %#v", result.Diagnostics)
	}
}

// runWeakCryptoImport runs the syntax-tier weak-crypto-import rule on one
// file.
func runWeakCryptoImport(t *testing.T, name, input string) analysis.Result {
	t.Helper()
	file, err := source.Load(name, []byte(input))
	if err != nil {
		t.Fatal(err)
	}
	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	result, err := runFixtureFile(
		context.Background(),
		file,
		registry,
		analysis.RunOptions{
			Presets: []rules.Preset{},
			Overrides: map[string]rules.Severity{
				"weak-crypto-import": rules.SeverityWarn,
			},
			SourceGoVersion: "go1.25",
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestGosecCryptoMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range
		[]struct {
			id string
			interests []rules.NodeKind
			preset rules.Preset
			limitations int
		}{
			{
				"weak-rsa-key",
				[]rules.NodeKind{rules.NodeCallExpr},
				rules.PresetSuspicious,
				4,
			},
			{
				"weak-cipher",
				[]rules.NodeKind{rules.NodeSelectorExpr},
				rules.PresetSuspicious,
				3,
			},
			{
				"weak-legacy-hash",
				[]rules.NodeKind{rules.NodeSelectorExpr},
				rules.PresetSuspicious,
				3,
			},
			{
				"weak-crypto-import",
				[]rules.NodeKind{rules.NodeFile},
				rules.PresetRestriction,
				4,
			},
			{
				"tls-weak-version",
				[]rules.NodeKind{rules.NodeCompositeLit, rules.NodeAssignStmt},
				rules.PresetSuspicious,
				4,
			},
			{
				"tls-weak-cipher-suite",
				[]rules.NodeKind{rules.NodeCompositeLit, rules.NodeAssignStmt},
				rules.PresetSuspicious,
				3,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			len(metadata.KnownLimitations) != test.limitations ||
			!strings.Contains(metadata.Documentation, "gosec") {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewWeakRSAKeyRule(),
			rules.NewWeakCipherRule(),
			rules.NewWeakLegacyHashRule(),
			rules.NewTLSWeakVersionRule(),
			rules.NewTLSWeakCipherSuiteRule(),
		} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
	importRule, ok := rules.NewWeakCryptoImportRule().(rules.SyntaxRule)
	if !ok || importRule.Metadata().Requirement != rules.RequireSyntax {
		t.Fatal("weak-crypto-import is not a syntax rule")
	}
	if _, err := importRule.RunSyntax(nil, nil); err == nil {
		t.Fatal("weak-crypto-import accepted a missing context")
	}
}
