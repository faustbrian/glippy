package rulecatalog_test

import (
	"reflect"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

func TestTimingUnsafeMACCompareReportsHMACSums(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

func verify(key, message, received []byte, header string) bool {
	mac := hmac.New(sha256.New, key)
	mac.Write(message)
	expected := mac.Sum(nil)
	if bytes.Equal(expected, received) {
		return true
	}
	if string(mac.Sum(nil)) == string(received) {
		return true
	}
	encoded := hex.EncodeToString(expected)
	return strings.EqualFold(header, encoded)
}
`
	result := runSecurityRule(
		t,
		"timing-unsafe-mac-compare",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"timing-unsafe-mac-compare",
		"timing-unsafe-mac-compare",
		[]string{
			"bytes.Equal(expected, received)",
			"string(mac.Sum(nil)) == string(received)",
			"strings.EqualFold(header, encoded)",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"an HMAC is compared in variable time, which leaks how many bytes matched" ||
			diagnostic.Help != "compare with hmac.Equal or subtle.ConstantTimeCompare" {
			t.Fatalf("timing-unsafe-mac-compare diagnostic = %#v", diagnostic)
		}
	}
}

func TestTimingUnsafeMACCompareIgnoresConstantTimeAndPlainHashes(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"timing-unsafe-mac-compare",
		map[string]string{
			"sample.go": `package sample

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
)

func verify(key, message, received, stored []byte) bool {
	mac := hmac.New(sha256.New, key)
	mac.Write(message)
	expected := mac.Sum(nil)
	digest := sha256.Sum256(message)
	plain := sha256.New()
	return hmac.Equal(expected, received) &&
		subtle.ConstantTimeCompare(expected, received) == 1 &&
		bytes.Equal(digest[:], stored) &&
		bytes.Equal(plain.Sum(nil), stored) &&
		len(expected) == len(received) &&
		bytes.Equal(expected, nil) &&
		string(expected) != ""
}

func doubleHMAC(key, message, received []byte) bool {
	verifierKey := make([]byte, 32)
	expected := hmac.New(sha256.New, key)
	expected.Write(message)
	left := hmac.New(sha256.New, verifierKey)
	left.Write(expected.Sum(nil))
	right := hmac.New(sha256.New, verifierKey)
	right.Write(received)
	return bytes.Equal(left.Sum(nil), right.Sum(nil))
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"bytes\"\n\t\"crypto/hmac\"\n\t\"crypto/sha256\"\n)\n\nfunc check(key []byte) bool {\n\tmac := hmac.New(sha256.New, key)\n\treturn bytes.Equal(mac.Sum(nil), key)\n}\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("timing-unsafe-mac-compare near misses = %#v", file.Diagnostics)
		}
	}
}

func TestTimingUnsafeSecretCompareReportsSecretNames(t *testing.T) {
	t.Parallel()

	input := `package sample

import "bytes"

type session struct{ CSRFToken string }

type key struct{ APIKey []byte }

func check(presented string, s session, k key, given []byte, otpCode string, expectedOTP string) bool {
	return presented == s.CSRFToken ||
		bytes.Equal(given, k.APIKey) ||
		otpCode != expectedOTP
}
`
	result := runSecurityRule(
		t,
		"timing-unsafe-secret-compare",
		map[string]string{"sample.go": input},
	)
	assertRuleRanges(
		t,
		input,
		result,
		"timing-unsafe-secret-compare",
		"timing-unsafe-secret-compare",
		[]string{
			"presented == s.CSRFToken",
			"bytes.Equal(given, k.APIKey)",
			"otpCode != expectedOTP",
		},
	)
	for _, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"a value named like a secret is compared in variable time, which leaks how many bytes matched" ||
			diagnostic.Help != "compare with subtle.ConstantTimeCompare or hmac.Equal" {
			t.Fatalf("timing-unsafe-secret-compare diagnostic = %#v", diagnostic)
		}
	}
}

func TestTimingUnsafeSecretCompareIgnoresPresenceAndOtherNames(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"timing-unsafe-secret-compare",
		map[string]string{
			"sample.go": `package sample

import "strings"

type credentials struct {
	Token     string
	TokenType string
	Machine   string
}

func check(c credentials, other credentials, stockName string, name string, count int, tokenCount int) bool {
	return c.Token == "" ||
		c.TokenType == "bearer" ||
		c.Machine == other.Machine ||
		stockName == name ||
		tokenCount == count
}

type request struct{ OwnerToken string }

func normalized(r request, signatureText string) bool {
	signature := []byte(strings.TrimSpace(signatureText))
	return strings.TrimSpace(r.OwnerToken) == r.OwnerToken &&
		string(signature) == signatureText
}
`,
			"sample_test.go": "package sample\n\nfunc same(token, other string) bool { return token == other }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("timing-unsafe-secret-compare near misses = %#v", file.Diagnostics)
		}
	}
}

func TestFixedAEADNonceReportsProvableReuse(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/aes"
	"crypto/cipher"
)

var packageNonce = make([]byte, 12)

type sealer struct{ aead cipher.AEAD }

func zero(aead cipher.AEAD, plaintext []byte) []byte {
	nonce := make([]byte, aead.NonceSize())
	return aead.Seal(nil, nonce, plaintext, nil)
}

func literal(s sealer, plaintext []byte) []byte {
	return s.aead.Seal(nil, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}, plaintext, nil)
}

func constant(aead cipher.AEAD, plaintext []byte) []byte {
	return aead.Seal(nil, []byte("fixed-nonce!"), plaintext, nil)
}

func shared(aead cipher.AEAD, plaintext []byte) []byte {
	return aead.Seal(nil, packageNonce, plaintext, nil)
}

func looped(key []byte, messages [][]byte) [][]byte {
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	nonce := make([]byte, aead.NonceSize())
	sealed := make([][]byte, 0, len(messages))
	for _, message := range messages {
		sealed = append(sealed, aead.Seal(nil, nonce, message, nil))
	}
	return sealed
}

func twice(key, first, second []byte) ([]byte, []byte) {
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	nonce := make([]byte, aead.NonceSize())
	return aead.Seal(nil, nonce, first, nil), aead.Seal(nil, nonce, second, nil)
}
`
	result := runSecurityRule(t, "fixed-aead-nonce", map[string]string{"sample.go": input})
	want := []struct {
		text, reason string
	}{
		{"nonce", "the AEAD outlives this call"},
		{"[]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}", "the AEAD outlives this call"},
		{"[]byte(\"fixed-nonce!\")", "the AEAD outlives this call"},
		{"packageNonce", "the AEAD outlives this call"},
		{"nonce", "Seal runs in a loop"},
		{"nonce", "more than one Seal uses it"},
		{"nonce", "more than one Seal uses it"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("fixed-aead-nonce diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if input[diagnostic.Range.Start:diagnostic.Range.End] != want[index].text ||
			diagnostic.MessageKey != "fixed-aead-nonce" ||
			diagnostic.Message !=
				"the AEAD nonce never changes and " +
					want[index].reason +
					", so messages reuse it under one key" ||
			diagnostic.Help !=
				"fill a fresh nonce from crypto/rand for every Seal, or use a counter that never repeats under the key" {
			t.Fatalf("fixed-aead-nonce diagnostic %d = %#v", index, diagnostic)
		}
	}
}

const aeadNearMisses = `package sample

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"io"
	"sync"

	"golang.org/x/crypto/chacha20poly1305"
)

var (
	counterLock  sync.Mutex
	counterNonce = make([]byte, 12)
)

func random(aead cipher.AEAD, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nonce, nonce, plaintext, nil), nil
}

func readFull(aead cipher.AEAD, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return aead.Seal(nil, nonce, plaintext, nil), nil
}

func counter(aead cipher.AEAD, plaintext []byte, sequence uint64) []byte {
	nonce := make([]byte, aead.NonceSize())
	binary.BigEndian.PutUint64(nonce[4:], sequence)
	return aead.Seal(nil, nonce, plaintext, nil)
}

func incremented(aead cipher.AEAD, messages [][]byte) [][]byte {
	nonce := make([]byte, aead.NonceSize())
	sealed := make([][]byte, 0, len(messages))
	for _, message := range messages {
		nonce[len(nonce)-1]++
		sealed = append(sealed, aead.Seal(nil, nonce, message, nil))
	}
	return sealed
}

func advance() {
	counterLock.Lock()
	defer counterLock.Unlock()
	binary.BigEndian.PutUint64(counterNonce[4:], binary.BigEndian.Uint64(counterNonce[4:])+1)
}

func mutexCounter(aead cipher.AEAD, plaintext []byte) []byte {
	advance()
	return aead.Seal(nil, counterNonce, plaintext, nil)
}

func copied(aead cipher.AEAD, plaintext, source []byte) []byte {
	nonce := make([]byte, aead.NonceSize())
	copy(nonce, source)
	return aead.Seal(nil, nonce, plaintext, nil)
}

func parameter(aead cipher.AEAD, nonce, plaintext []byte) []byte {
	return aead.Seal(nil, nonce, plaintext, nil)
}

func variableLiteral(aead cipher.AEAD, value byte, plaintext []byte) []byte {
	return aead.Seal(nil, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, value}, plaintext, nil)
}

func singleUse(fileKey, plaintext []byte) ([]byte, error) {
	aead, err := chacha20poly1305.New(fileKey)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, chacha20poly1305.NonceSize)
	return aead.Seal(nil, nonce, plaintext, nil), nil
}
`

func TestFixedAEADNonceIgnoresFreshCounterAndSingleUseNonces(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(t, "fixed-aead-nonce", aeadFixture(aeadNearMisses))
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("fixed-aead-nonce near misses = %#v", file.Diagnostics)
		}
	}
}

func TestFixedAEADNonceLocalReportsSingleUseKeys(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(t, "fixed-aead-nonce-local", aeadFixture(aeadNearMisses))
	var diagnostics []string
	for _, file := range result.Files {
		for _, diagnostic := range file.Diagnostics {
			diagnostics = append(
				diagnostics,
				diagnostic.Message + " | " + diagnostic.Help,
			)
		}
	}
	if len(diagnostics) != 1 ||
		diagnostics[0] !=
			"the AEAD nonce is fixed, which is safe only if this key encrypts exactly one message | fill a fresh nonce from crypto/rand, or document why the key is used once" {
		t.Fatalf("fixed-aead-nonce-local diagnostics = %q", diagnostics)
	}
}

// aeadFixture adds a stub golang.org/x/crypto module so fixtures can build a
// ChaCha20-Poly1305 AEAD without a network dependency.
func aeadFixture(source string) map[string]string {
	return map[string]string{
		"sample.go": source,
		"sample_test.go": "package sample\n\nimport \"crypto/cipher\"\n\nfunc sealTest(aead cipher.AEAD) []byte { return aead.Seal(nil, make([]byte, 12), nil, nil) }\n",
		"go.mod": "module example.com/security\n\ngo 1.25.0\n\nrequire golang.org/x/crypto v0.0.0\n\nreplace golang.org/x/crypto => ./x/crypto\n",
		"x/crypto/go.mod": "module golang.org/x/crypto\n\ngo 1.25.0\n",
		"x/crypto/chacha20poly1305/chacha.go": "package chacha20poly1305\n\nimport \"crypto/cipher\"\n\nconst NonceSize = 12\n\nfunc New(key []byte) (cipher.AEAD, error) { return nil, nil }\n",
	}
}

func TestCryptoMisuseMetadata(t *testing.T) {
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
				"timing-unsafe-mac-compare",
				[]rules.NodeKind{rules.NodeBinaryExpr, rules.NodeCallExpr},
				rules.PresetSuspicious,
				5,
			},
			{
				"timing-unsafe-secret-compare",
				[]rules.NodeKind{rules.NodeBinaryExpr, rules.NodeCallExpr},
				rules.PresetRestriction,
				5,
			},
			{
				"fixed-aead-nonce",
				[]rules.NodeKind{rules.NodeCallExpr},
				rules.PresetSuspicious,
				4,
			},
			{
				"fixed-aead-nonce-local",
				[]rules.NodeKind{rules.NodeCallExpr},
				rules.PresetRestriction,
				4,
			},
		} {
		metadata, found := registry.Metadata(test.id)
		if !found ||
			!reflect.DeepEqual(metadata.Presets, []rules.Preset{test.preset}) ||
			!reflect.DeepEqual(metadata.NodeInterests, test.interests) ||
			!reflect.DeepEqual(
				metadata.Categories,
				[]rules.Category{rules.CategorySafety, rules.CategorySuspicious},
			) ||
			len(metadata.KnownLimitations) != test.limitations {
			t.Fatalf("%s metadata = %#v, found = %v", test.id, metadata, found)
		}
	}
	for _, rule := range
		[]rules.Rule{
			rules.NewTimingUnsafeMACCompareRule(),
			rules.NewTimingUnsafeSecretCompareRule(),
			rules.NewFixedAEADNonceRule(),
			rules.NewFixedAEADNonceLocalRule(),
		} {
		typed, ok := rule.(rules.TypesRule)
		if !ok {
			t.Fatalf("%s is not a types rule", rule.Metadata().ID)
		}
		if _, err := typed.RunTypes(nil, nil); err == nil {
			t.Fatalf("%s accepted a missing context", rule.Metadata().ID)
		}
	}
}
