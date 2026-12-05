package rulecatalog_test

import (
	"testing"
)

func TestWeakHashReportsMD5AndSHA1References(t *testing.T) {
	t.Parallel()

	input := `package sample

import (
	"crypto/hmac"
	digest "crypto/md5"
	"crypto/sha1"
	"hash"
)

func sums(data []byte) {
	_ = digest.Sum(data)
	_ = sha1.Sum(data)
	var constructor func() hash.Hash = digest.New
	_ = constructor
	_ = hmac.New(sha1.New, data)
	_ = sha1.Size
}
`
	result := runSecurityRule(t, "weak-hash", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"weak-hash",
		"weak-hash",
		[]string{"digest.Sum", "sha1.Sum", "digest.New", "sha1.New"},
	)
	want := []string{"MD5", "SHA-1", "MD5", "SHA-1"}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message !=
			want[index] +
				" is broken for collision resistance and must not protect secrets or integrity" ||
			diagnostic.Help !=
				"use SHA-256 or stronger, or suppress with the protocol that requires " +
					want[index] {
			t.Fatalf("weak-hash diagnostic %d = %#v", index, diagnostic)
		}
	}
}

func TestWeakHashIgnoresStrongHashesAndTests(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"weak-hash",
		map[string]string{
			"sample.go": `package sample

import (
	"crypto/sha256"
	"crypto/sha1"
)

type local struct{}

func (local) Sum([]byte) [20]byte { return [20]byte{} }

func sums(data []byte) int {
	_ = sha256.Sum256(data)
	_ = local{}.Sum(data)
	return sha1.Size + sha1.BlockSize
}
`,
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
				"; new MACs need SHA-256 or stronger" ||
			diagnostic.Help !=
				"use sha256.New, or suppress with the protocol that requires " +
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
