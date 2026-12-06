package rulecatalog_test

import (
	"path/filepath"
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

var shared cipher.AEAD

type sealer struct{ aead cipher.AEAD }

func field(s sealer, plaintext []byte) []byte {
	return s.aead.Seal(nil, make([]byte, 12), plaintext, nil)
}

func literal(s *sealer, plaintext []byte) []byte {
	return s.aead.Seal(nil, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}, plaintext, nil)
}

func packageAEAD(plaintext []byte) []byte {
	return shared.Seal(nil, []byte("fixed-nonce!"), plaintext, nil)
}

func packageNonceField(s sealer, plaintext []byte) []byte {
	return s.aead.Seal(nil, packageNonce, plaintext, nil)
}

func openThenSeal(s sealer, ciphertext, plaintext []byte) []byte {
	nonce := make([]byte, 12)
	_, _ = s.aead.Open(nil, nonce, ciphertext, nil)
	return s.aead.Seal(nil, nonce, plaintext, nil)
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

type request struct{ aead cipher.AEAD }

func (r *request) seal(plaintext []byte) []byte {
	return r.aead.Seal(nil, make([]byte, 12), plaintext, nil)
}

func switchBreak(aead cipher.AEAD, messages [][]byte, mode int) [][]byte {
	nonce := make([]byte, 12)
	var out [][]byte
	for _, message := range messages {
		switch mode {
		case 1:
			out = append(out, aead.Seal(nil, nonce, message, nil))
			break
		}
	}
	return out
}

func continued(aead cipher.AEAD, messages [][]byte, done chan struct{}) [][]byte {
	nonce := make([]byte, 12)
	var out [][]byte
	for _, message := range messages {
		if len(message) == 0 {
			out = append(out, aead.Seal(nil, nonce, message, nil))
			continue
		}
		if len(message) == 1 {
			out = append(out, aead.Seal(nil, nonce, message, nil))
			<-done
		}
		out = append(out, aead.Seal(nil, nonce, message, nil))
		println(len(out))
	}
	return out
}

type sink interface{ Write([]byte) (int, error) }

func streamed(aead cipher.AEAD, messages [][]byte, out sink) {
	nonce := make([]byte, 12)
	for _, message := range messages {
		_, _ = out.Write(aead.Seal(nil, nonce, message, nil))
	}
}

func assignedMessage(aead cipher.AEAD, messages [][]byte) [][]byte {
	nonce := make([]byte, 12)
	var message []byte
	var out [][]byte
	for _, message = range messages {
		out = append(out, aead.Seal(nil, nonce, message, nil))
	}
	return out
}

func fallen(aead cipher.AEAD, messages [][]byte, mode int) [][]byte {
	nonce := make([]byte, 12)
	var out [][]byte
	for _, message := range messages {
		switch mode {
		case 1:
			out = append(out, aead.Seal(nil, nonce, message, nil))
			fallthrough
		default:
		}
	}
	return out
}
`
	result := runSecurityRule(t, "fixed-aead-nonce", aeadFixture(input))
	want := []struct {
		text, reason string
	}{
		{"make([]byte, 12)", "the AEAD is a field that outlives this call"},
		{
			"[]byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 1}",
			"the AEAD is a field that outlives this call",
		},
		{"[]byte(\"fixed-nonce!\")", "the AEAD is a package-level variable"},
		{"packageNonce", "the AEAD is a field that outlives this call"},
		{"nonce", "the AEAD is a field that outlives this call"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
		{"make([]byte, 12)", "the AEAD is a field that outlives this call"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
		{"nonce", "Seal runs in a loop over the same AEAD"},
	}
	var diagnostics []rules.Diagnostic
	for _, file := range result.Files {
		if filepath.Base(file.Path) == "sample.go" {
			diagnostics = file.Diagnostics
		}
	}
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
			t.Fatalf(
				"fixed-aead-nonce diagnostic %d = %q %#v",
				index,
				input[diagnostic.Range.Start:diagnostic.Range.End],
				diagnostic,
			)
		}
	}
}

const aeadFilledNonces = `package sample

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"io"
	"sync"
)

type sealer struct{ aead cipher.AEAD }

var (
	counterLock  sync.Mutex
	counterNonce = make([]byte, 12)
)

func random(s sealer, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plaintext, nil), nil
}

func readFull(s sealer, plaintext []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nil, nonce, plaintext, nil), nil
}

func counter(s sealer, plaintext []byte, sequence uint64) []byte {
	nonce := make([]byte, s.aead.NonceSize())
	binary.BigEndian.PutUint64(nonce[4:], sequence)
	return s.aead.Seal(nil, nonce, plaintext, nil)
}

func incremented(s sealer, messages [][]byte) [][]byte {
	nonce := make([]byte, s.aead.NonceSize())
	sealed := make([][]byte, 0, len(messages))
	for _, message := range messages {
		nonce[len(nonce)-1]++
		sealed = append(sealed, s.aead.Seal(nil, nonce, message, nil))
	}
	return sealed
}

func advance() {
	counterLock.Lock()
	defer counterLock.Unlock()
	binary.BigEndian.PutUint64(counterNonce[4:], binary.BigEndian.Uint64(counterNonce[4:])+1)
}

func mutexCounter(s sealer, plaintext []byte) []byte {
	advance()
	return s.aead.Seal(nil, counterNonce, plaintext, nil)
}

func copied(s sealer, plaintext, source []byte) []byte {
	nonce := make([]byte, s.aead.NonceSize())
	copy(nonce, source)
	return s.aead.Seal(nil, nonce, plaintext, nil)
}

type nonceSource struct{ value []byte }

func (n nonceSource) fill([]byte) {}

func methodFilled(s sealer, source nonceSource, plaintext []byte) []byte {
	nonce := make([]byte, 12)
	source.fill(nonce)
	return s.aead.Seal(nil, nonce, plaintext, nil)
}

func aliased(s sealer, plaintext []byte) []byte {
	nonce := make([]byte, 12)
	view := nonce
	_, _ = rand.Read(view)
	return s.aead.Seal(nil, nonce, plaintext, nil)
}

func parameter(s sealer, nonce, plaintext []byte) []byte {
	return s.aead.Seal(nil, nonce, plaintext, nil)
}

func variableLiteral(s sealer, value byte, plaintext []byte) []byte {
	return s.aead.Seal(nil, []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, value}, plaintext, nil)
}

func otherFileNonce(s sealer, plaintext []byte) []byte {
	return s.aead.Seal(nil, fileNonce, plaintext, nil)
}

func aliasedVar(s sealer, plaintext []byte) []byte {
	nonce := make([]byte, 12)
	var view = nonce
	_, _ = rand.Read(view)
	return s.aead.Seal(nil, nonce, plaintext, nil)
}

type nonceBuf []byte

func (n nonceBuf) fill() {}

func methodOnNonce(s sealer, plaintext []byte) []byte {
	nonce := make(nonceBuf, 12)
	nonce.fill()
	return s.aead.Seal(nil, nonce, plaintext, nil)
}
`

const aeadOtherFile = `package sample

import "crypto/rand"

var fileNonce = make([]byte, 12)

func init() {
	if _, err := rand.Read(fileNonce); err != nil {
		panic(err)
	}
}
`

const aeadSingleUse = `package sample

import (
	"crypto/aes"
	"crypto/cipher"

	"golang.org/x/crypto/chacha20poly1305"
)

func zero(aead cipher.AEAD, plaintext []byte) []byte {
	nonce := make([]byte, aead.NonceSize())
	return aead.Seal(nil, nonce, plaintext, nil)
}

func wrap(aead cipher.AEAD, fileKey []byte) []byte {
	return aead.Seal(nil, make([]byte, chacha20poly1305.NonceSize), fileKey, nil)
}

func recipients(wrapKeys [][]byte, fileKey []byte) [][]byte {
	stanzas := make([][]byte, 0, len(wrapKeys))
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for _, wrapKey := range wrapKeys {
		aead, _ := chacha20poly1305.New(wrapKey)
		stanzas = append(stanzas, aead.Seal(nil, nonce, fileKey, nil))
	}
	return stanzas
}

func twoKeys(first, second, plaintext []byte) ([]byte, []byte) {
	nonce := make([]byte, chacha20poly1305.NonceSize)
	one, _ := chacha20poly1305.New(first)
	two, _ := chacha20poly1305.New(second)
	return one.Seal(nil, nonce, plaintext, nil), two.Seal(nil, nonce, plaintext, nil)
}

func exclusive(key, plaintext []byte, compact bool) []byte {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	if compact {
		return aead.Seal(nil, nonce, plaintext[:1], nil)
	} else {
		return aead.Seal(nil, nonce, plaintext, nil)
	}
}

func mustGCM(key []byte) cipher.AEAD {
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	return aead
}

func called(key, plaintext []byte) []byte {
	return mustGCM(key).Seal(nil, make([]byte, 12), plaintext, nil)
}

type box struct{ aead cipher.AEAD }

func localBox(key, plaintext []byte) []byte {
	b := box{aead: mustGCM(key)}
	return b.aead.Seal(nil, make([]byte, 12), plaintext, nil)
}

func singleUse(fileKey, plaintext []byte) ([]byte, error) {
	aead, err := chacha20poly1305.New(fileKey)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, chacha20poly1305.NonceSize)
	return aead.Seal(nil, nonce, plaintext, nil), nil
}

func twoNonces(key, first, second []byte) ([]byte, []byte) {
	aead := mustGCM(key)
	n1 := make([]byte, aead.NonceSize())
	n2 := make([]byte, aead.NonceSize())
	one := aead.Seal(nil, n1, first, nil)
	two := aead.Seal(nil, n2, second, nil)
	return one, two
}

func switched(key, plaintext []byte, mode int) []byte {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	switch mode {
	case 1:
		return aead.Seal(nil, nonce, plaintext, nil)
	default:
		return aead.Seal(nil, nonce, plaintext[:1], nil)
	}
}

func localBoxClosure(key, plaintext []byte) []byte {
	b := box{aead: mustGCM(key)}
	seal := func() []byte { return b.aead.Seal(nil, make([]byte, 12), plaintext, nil) }
	return seal()
}

func sealFor(key, fileKey []byte, ids []string, want string) []byte {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for _, id := range ids {
		if id == want {
			return aead.Seal(nil, nonce, fileKey, nil)
		}
	}
	return nil
}

func sealBreak(key, fileKey []byte, ids []string) (out []byte) {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for range ids {
		out = aead.Seal(nil, nonce, fileKey, nil)
		break
	}
	return out
}

func sealPanic(key, fileKey []byte, ids []string) (out []byte) {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for range ids {
		out = aead.Seal(nil, nonce, fileKey, nil)
		panic(out)
	}
	return out
}

func sealGoto(key, fileKey []byte, ids []string) (out []byte) {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for range ids {
		out = aead.Seal(nil, nonce, fileKey, nil)
		goto done
	}
done:
	return out
}

func sealLabeled(key, fileKey []byte, groups [][]string) (out []byte) {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
outer:
	for range groups {
		for range 2 {
			out = aead.Seal(nil, nonce, fileKey, nil)
			break outer
		}
	}
	return out
}

func sealContinueOuter(key, fileKey []byte, groups [][]string) (out [][]byte) {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
outer:
	for range groups {
		for range 2 {
			out = append(out, aead.Seal(nil, nonce, fileKey, nil))
			continue outer
		}
	}
	return out
}

type writer interface{ Write([]byte) (int, error) }

func broadcast(key, message []byte, conns []writer) {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for _, c := range conns {
		_, _ = c.Write(aead.Seal(nil, nonce, message, nil))
	}
}

func broadcastLogged(key, message []byte, conns []writer, log func(int)) {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for _, c := range conns {
		log(len(message))
		_, _ = c.Write(aead.Seal(nil, nonce, (message), nil))
	}
}

func eachKey(aeads []cipher.AEAD, message []byte) [][]byte {
	var aead cipher.AEAD
	nonce := make([]byte, 12)
	var out [][]byte
	for _, aead = range aeads {
		out = append(out, aead.Seal(nil, nonce, message, nil))
	}
	return out
}

var sealOne = func(key, message []byte) []byte {
	b := box{aead: mustGCM(key)}
	return b.aead.Seal(nil, make([]byte, 12), message, nil)
}

func sealInHeaders(key, message []byte) int {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	count := 0
	for out := aead.Seal(nil, nonce, message, nil); len(out) > 0; out = out[1:] {
		count++
	}
	for range aead.Seal(nil, nonce, message, nil) {
		count++
	}
	return count
}

type stepper struct{ aead cipher.AEAD }

func (s *stepper) step() {}

func stepped(key []byte, messages [][]byte) [][]byte {
	s := stepper{aead: mustGCM(key)}
	nonce := make([]byte, 12)
	var out [][]byte
	for _, message := range messages {
		out = append(out, s.aead.Seal(nil, nonce, message, nil))
		s.step()
	}
	return out
}

func rekey(*cipher.AEAD) {}

func addressed(key []byte, messages [][]byte) [][]byte {
	aead := mustGCM(key)
	nonce := make([]byte, 12)
	var out [][]byte
	for _, message := range messages {
		out = append(out, aead.Seal(nil, nonce, message, nil))
		rekey(&aead)
	}
	return out
}

func earlyReturn(key, plaintext []byte, compact bool) []byte {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	if compact {
		return aead.Seal(nil, nonce, plaintext[:1], nil)
	}
	return aead.Seal(nil, nonce, plaintext, nil)
}

func reassignedReceiver(first, second, plaintext []byte) ([]byte, []byte) {
	nonce := make([]byte, chacha20poly1305.NonceSize)
	aead, _ := chacha20poly1305.New(first)
	one := aead.Seal(nil, nonce, plaintext, nil)
	aead, _ = chacha20poly1305.New(second)
	two := aead.Seal(nil, nonce, plaintext, nil)
	return one, two
}

func sealSelect(key, fileKey []byte, done chan struct{}) []byte {
	aead, _ := chacha20poly1305.New(key)
	nonce := make([]byte, chacha20poly1305.NonceSize)
	for {
		select {
		case <-done:
			return aead.Seal(nil, nonce, fileKey, nil)
		}
	}
}
`

func TestFixedAEADNonceIgnoresFilledNonces(t *testing.T) {
	t.Parallel()

	for _, rule := range []string{"fixed-aead-nonce", "fixed-aead-nonce-local"} {
		files := aeadFixture(aeadFilledNonces)
		files["other.go"] = aeadOtherFile
		result := runSecurityRule(t, rule, files)
		for _, file := range result.Files {
			if len(file.Diagnostics) != 0 {
				t.Fatalf(
					"%s filled nonces in %s = %#v",
					rule,
					file.Path,
					file.Diagnostics,
				)
			}
		}
	}
}

func TestFixedAEADNonceLeavesSingleUseKeysToTheLocalRule(t *testing.T) {
	t.Parallel()

	suspicious := runSecurityRule(t, "fixed-aead-nonce", aeadFixture(aeadSingleUse))
	for _, file := range suspicious.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("fixed-aead-nonce single-use near misses = %#v", file.Diagnostics)
		}
	}
	local := runSecurityRule(t, "fixed-aead-nonce-local", aeadFixture(aeadSingleUse))
	count := 0
	for _, file := range local.Files {
		for _, diagnostic := range file.Diagnostics {
			count++
			if diagnostic.Message !=
				"the AEAD nonce is fixed, which is safe only if this key encrypts exactly one message" ||
				diagnostic.Help !=
					"fill a fresh nonce from crypto/rand, or document why the key is used once" {
				t.Fatalf("fixed-aead-nonce-local diagnostic = %#v", diagnostic)
			}
		}
	}
	if count != 34 {
		t.Fatalf("fixed-aead-nonce-local findings = %d, want 34", count)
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
				7,
			},
			{
				"fixed-aead-nonce-local",
				[]rules.NodeKind{rules.NodeCallExpr},
				rules.PresetRestriction,
				7,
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
