package rulecatalog_test

import (
	"testing"
)

func TestWeakHashReportsMD5AndSHA1References(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto"
	"crypto/hmac"
	digest "crypto/md5"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/x509"
	"hash"
)

func sums(data []byte, key *rsa.PrivateKey) {
	_ = digest.Sum(data)
	_ = sha1.Sum(data)
	var constructor func() hash.Hash = digest.New
	_ = constructor
	_ = hmac.New(sha1.New, data)
	_ = sha1.Size
	_ = crypto.SHA1.New()
	method := crypto.MD5.New
	_ = method
	_, _ = key.Sign(nil, data, crypto.MD5SHA1)
	_ = x509.SHA1WithRSA
	_ = x509.ECDSAWithSHA1
}
`
	result := runSecurityRule(t, "weak-hash", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"weak-hash",
		"weak-hash",
		[]string{
			"digest.Sum",
			"sha1.Sum",
			"digest.New",
			"sha1.New",
			"crypto.SHA1",
			"crypto.MD5",
			"crypto.MD5SHA1",
			"x509.SHA1WithRSA",
			"x509.ECDSAWithSHA1",
		},
	)
	want := []string{
		"MD5",
		"SHA-1",
		"MD5",
		"SHA-1",
		"SHA-1",
		"MD5",
		"MD5+SHA-1",
		"SHA-1",
		"SHA-1",
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			want[index] +
				" is broken for collision resistance and must not protect signatures, integrity, or passwords" ||
			diagnostic.Help !=
				"use SHA-256 or stronger, or suppress with the protocol that fixes " +
					want[index] {
			t.Fatalf("weak-hash diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestWeakHashIgnoresStrongHashesDotImportsAndTests(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"weak-hash",
		map[string]string{
			"sample.go": `package sample

import (
	"crypto"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
)

type local struct{}

func (local) Sum([]byte) [20]byte { return [20]byte{} }

func sums(data []byte) int {
	_ = sha256.Sum256(data)
	_ = local{}.Sum(data)
	_ = crypto.SHA256.New()
	_ = x509.SHA256WithRSA
	return sha1.Size + sha1.BlockSize
}
`,
			"dot.go": "package sample\n\nimport . \"crypto/md5\"\n\nfunc dotted(data []byte) [16]byte { return Sum(data) }\n",
			"sample_test.go": "package sample\n\nimport (\n\t\"crypto/md5\"\n\t\"testing\"\n)\n\nfunc TestSum(t *testing.T) { _ = md5.Sum(nil) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("weak-hash near misses = %#v", file.Diagnostics)
		}
	}
}

func TestWeakHMACReportsMD5AndSHA1Constructors(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/sha1"
	"hash"
)

func macs(key []byte) {
	_ = hmac.New(sha1.New, key)
	_ = hmac.New(md5.New, key)
	_ = hmac.New(func() hash.Hash { return sha1.New() }, key)
}
`
	result := runSecurityRule(t, "weak-hmac", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"weak-hmac",
		"weak-hmac",
		[]string{"sha1.New", "md5.New", "func() hash.Hash { return sha1.New() }"},
	)
	want := []string{"SHA-1", "MD5", "SHA-1"}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			"the HMAC is built on " +
				want[index] +
				"; this codebase requires SHA-256 or stronger for MACs" ||
			diagnostic.Help !=
				"use sha256.New, or suppress with the protocol that fixes " +
					want[index] {
			t.Fatalf("weak-hmac diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestWeakHMACIgnoresStrongAndIndirectHashes(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"weak-hmac",
		map[string]string{
			"sample.go": `package sample

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"hash"
)

func macs(key []byte, algorithm string) {
	_ = hmac.New(sha256.New, key)
	constructor := sha256.New
	if algorithm == "SHA1" {
		constructor = sha1.New
	}
	_ = hmac.New(constructor, key)
	_ = hmac.New(func() hash.Hash { return sha256.New() }, key)
	_ = hmac.Equal(key, key)
}
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"crypto/hmac\"\n\t\"crypto/sha1\"\n\t\"testing\"\n)\n\nfunc TestTOTP(t *testing.T) { _ = hmac.New(sha1.New, nil) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("weak-hmac near misses = %#v", file.Diagnostics)
		}
	}
}

func TestWeakSignatureHashReportsSHA1Signing(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/rsa"
)

func sign(key *rsa.PrivateKey, ecKey *ecdsa.PrivateKey, signer crypto.Signer, digest []byte) {
	_, _ = rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA1, digest)
	_, _ = rsa.SignPSS(rand.Reader, key, crypto.MD5, digest, nil)
	_, _ = signer.Sign(rand.Reader, digest, crypto.MD5SHA1)
	_, _ = key.Sign(rand.Reader, digest, &rsa.PSSOptions{Hash: crypto.SHA1})
	_, _ = ecKey.Sign(rand.Reader, digest, crypto.SHA1)
	_, _ = rsa.SignPSS(rand.Reader, key, crypto.SHA256, digest, &rsa.PSSOptions{Hash: crypto.SHA1})
}
`
	result := runSecurityRule(t, "weak-signature-hash", map[string]string{"sample.go": input})
	want := []struct {
		text, name string
	}{
		{"crypto.SHA1", "SHA-1"},
		{"crypto.MD5", "MD5"},
		{"crypto.MD5SHA1", "MD5+SHA-1"},
		{"crypto.SHA1", "SHA-1"},
		{"crypto.SHA1", "SHA-1"},
		{"crypto.SHA1", "SHA-1"},
	}
	diagnostics := result.Files[0].Diagnostics
	if len(diagnostics) != len(want) {
		t.Fatalf("weak-signature-hash diagnostics = %#v", diagnostics)
	}
	for index, diagnostic := range diagnostics {
		if input[diagnostic.Range.Start:diagnostic.Range.End] != want[index].text ||
			diagnostic.MessageKey != "weak-signature-hash" ||
			diagnostic.Message !=
				"the signature is generated over a " +
					want[index].name +
					" digest, whose collisions let an attacker reuse it on another document" ||
			diagnostic.Help != "sign SHA-256 or stronger digests" {
			t.Fatalf("weak-signature-hash diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestWeakSignatureHashIgnoresStrongHashesAndVerification(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"weak-signature-hash",
		map[string]string{
			"sample.go": `package sample

import (
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"io"
)

func sign(key *rsa.PrivateKey, edKey ed25519.PrivateKey, digest []byte, chosen crypto.Hash) {
	_, _ = rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest)
	_, _ = rsa.SignPKCS1v15(rand.Reader, key, chosen, digest)
	_, _ = key.Sign(rand.Reader, digest, &rsa.PSSOptions{Hash: crypto.SHA512})
	_, _ = edKey.Sign(rand.Reader, digest, crypto.Hash(0))
	_ = rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA1, digest, nil)
	_, _ = rsa.SignPSS(rand.Reader, key, crypto.SHA1, digest, &rsa.PSSOptions{Hash: crypto.SHA256})
	_, _ = notSigner{}.Sign(rand.Reader, digest, crypto.SHA1)
}

type notSigner struct{}

func (notSigner) Sign(io.Reader, []byte, crypto.SignerOpts) ([]byte, error) { return nil, nil }
`,
			"sample_test.go": "package sample\n\nimport (\n\t\"crypto\"\n\t\"crypto/rand\"\n\t\"crypto/rsa\"\n)\n\nfunc signTest(key *rsa.PrivateKey) { _, _ = rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA1, nil) }\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("weak-signature-hash near misses = %#v", file.Diagnostics)
		}
	}
}
