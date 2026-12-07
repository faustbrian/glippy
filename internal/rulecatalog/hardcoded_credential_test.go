package rulecatalog_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/faustbrian/glippy/internal/rulecatalog"
	"github.com/faustbrian/glippy/internal/rules"
)

// The credential formats are split so this file holds no complete secret
// that a repository scanner would flag.
const (
	exampleAccessKey = "AKIA" + "IOSFODNN7EXAMPLE"
	exampleGitHubToken = "ghp_" + "0123456789abcdefghijklmnopqrstuvwxyz"
	examplePrivateKey = "-----BEGIN RSA " + "PRIVATE KEY-----"
	exampleProjectKey = "sk-proj-" + "Ab3dEf6hIj9kLm2nOp5qRs8tUv1wXy4z"
	exampleVendorToken = "sk-ant-api03-" + "Ab3dEf6hIj9kLm2nOp5qRs8t"
	examplePaymentKey = "sk_test_" + "4eC39HqLyjWDarjtT1zdp7dc"
	exampleLetterSecret = "kQzVxWpLmN" + "bHgTrEaYcDsFuJ"
	exampleOtherLetterSecret = "hTqWzKbX" + "mPvNrLsD"
)

func TestHardcodedCredentialReportsNamedSecretsAndFormats(t *testing.T) {
	t.Parallel()

	input := `package sample

type config struct {
	Password string
	Host string
}

func credentials(input string) {
	password := "Xk9#mQ2$vL7pR4wZ"
	_ = password
	var client config
	client.Password = "Hy7Jk2Lm9Qw4Er6T"
	if input == "Zq8Wv3Lm9Ty2Kp5R" || input != "plain" {
	}
	var secret string
	if "Bn4Vc7Xz1Lk8Jh5G" == secret {
	}
	_ = config{Password: "Mn3Bv6Cx9Za2Sd5F", Host: "Mn3Bv6Cx9Za2Sd5F"}
	_ = map[string]string{"db_password": "Rt5Yu8Io1Pa4Sd7F", "host": "Rt5Yu8Io1Pa4Sd7F"}
	_ = "` +
		exampleAccessKey +
		`"
	region := "` +
		exampleAccessKey +
		`"
	_ = region
	_ = map[string]string{"key": "` +
		exampleGitHubToken +
		`"}
	apiSecret := "` +
		exampleLetterSecret +
		`"
	privateToken := "` +
		exampleOtherLetterSecret +
		`"
	apiKey := "` +
		exampleProjectKey +
		`"
	vendorToken := "` +
		exampleVendorToken +
		`"
	secretKey := "` +
		examplePaymentKey +
		`"
	_, _, _, _ = privateToken, apiKey, vendorToken, secretKey
	tokenFrame := "tk9Wv3Lm\x00Zq8Ty2Kp"
	secretAcronym := "ABCDEfGHIJKLMNOP"
	secretBytes := "Qw7\nRt5Yu8\tIo1Pa4"
	_, _, _ = tokenFrame, secretAcronym, secretBytes
	clientSecret := "dGhpcyBpcyBhIHNlY3JldCBrZXk="
	userPassword := "Xk9#mQ2$vL"
	_, _, _ = apiSecret, clientSecret, userPassword
	dsn := "postgres://app:Hunter2Hunter2@db:5432/app"
	_ = dsn
	_ = examplePem == "` +
		examplePrivateKey +
		`"
}

const apiToken = "tk_9f8a7b6c5d4e3f2a"

var examplePem string
`
	result := runSecurityRule(t, "hardcoded-credential", map[string]string{"sample.go": input})
	assertRuleRanges(
		t,
		input,
		result,
		"hardcoded-credential",
		"hardcoded-credential",
		[]string{
			`"Xk9#mQ2$vL7pR4wZ"`,
			`"Hy7Jk2Lm9Qw4Er6T"`,
			`"Bn4Vc7Xz1Lk8Jh5G"`,
			`"Mn3Bv6Cx9Za2Sd5F"`,
			`"Rt5Yu8Io1Pa4Sd7F"`,
			`"` + exampleAccessKey + `"`,
			`"` + exampleAccessKey + `"`,
			`"` + exampleGitHubToken + `"`,
			`"` + exampleLetterSecret + `"`,
			`"` + exampleOtherLetterSecret + `"`,
			`"` + exampleProjectKey + `"`,
			`"` + exampleVendorToken + `"`,
			`"` + examplePaymentKey + `"`,
			`"tk9Wv3Lm\x00Zq8Ty2Kp"`,
			`"ABCDEfGHIJKLMNOP"`,
			`"Qw7\nRt5Yu8\tIo1Pa4"`,
			`"dGhpcyBpcyBhIHNlY3JldCBrZXk="`,
			`"Xk9#mQ2$vL"`,
			`"postgres://app:Hunter2Hunter2@db:5432/app"`,
			`"` + examplePrivateKey + `"`,
			`"tk_9f8a7b6c5d4e3f2a"`,
		},
	)
	want := []string{
		`"password" looks like a hardcoded credential`,
		`"Password" looks like a hardcoded credential`,
		`"secret" looks like a hardcoded credential`,
		`"Password" looks like a hardcoded credential`,
		`"db_password" looks like a hardcoded credential`,
		"the string literal looks like a hardcoded AWS access key",
		"the string literal looks like a hardcoded AWS access key",
		"the string literal looks like a hardcoded GitHub personal access token",
		`"apiSecret" looks like a hardcoded credential`,
		`"privateToken" looks like a hardcoded credential`,
		`"apiKey" looks like a hardcoded credential`,
		`"vendorToken" looks like a hardcoded credential`,
		`"secretKey" looks like a hardcoded credential`,
		`"tokenFrame" looks like a hardcoded credential`,
		`"secretAcronym" looks like a hardcoded credential`,
		`"secretBytes" looks like a hardcoded credential`,
		`"clientSecret" looks like a hardcoded credential`,
		`"userPassword" looks like a hardcoded credential`,
		"the string literal looks like a hardcoded password in URL",
		"the string literal looks like a hardcoded RSA private key",
		`"apiToken" looks like a hardcoded credential`,
	}
	for index, diagnostic := range result.Files[0].Diagnostics {
		if diagnostic.Message != want[index] {
			t.Fatalf(
				"hardcoded-credential diagnostic %d = %q",
				index,
				diagnostic.Message,
			)
		}
	}
}

func TestHardcodedCredentialIgnoresWeakValuesOtherNamesAndTests(t *testing.T) {
	t.Parallel()

	result := runSecurityRule(
		t,
		"hardcoded-credential",
		map[string]string{
			"sample.go": `package sample

import "os"

type config struct{ Password string }

func credentials(input string, values map[string]string) {
	password := "changeme"
	token := "aaaaaaaaaaaaaaaaaaaa"
	pwd := "short"
	tokenHeader := "X-CSRF-Token"
	tokenName := "TokenURL"
	secretKind := "SCIMManagedUsersSearchBearer"
	credentialField := "externalId"
	passwordPhrase := "CorrectHorseBattery"
	tokenURN := "urn:oasis:names:tc:SAML:2.0:cm:bearer"
	tokenHeaderVersion := "sso-tokens-v1"
	tokenHeaderFrame := "sso-tokens-v1\x00"
	_ = tokenHeaderFrame
	_ = tokenHeaderVersion
	_, _, _, _, _ = tokenName, secretKind, credentialField, passwordPhrase, tokenURN
	secretSchema := "example.vault.credentials.v1"
	passwordQuery := "SELECT id FROM users WHERE password_hash = $1"
	pin := "1234567890123456"
	_, _, _, _ = tokenHeader, secretSchema, passwordQuery, pin
	secret := os.Getenv("SECRET")
	name := "Xk9#mQ2$vL7pR4wZ"
	first, second := "Xk9#mQ2$vL7pR4wZ", "plain"
	token, passwordHash := values["a"], values["b"]
	_, _, _, _, _, _, _, _ = password, token, pwd, secret, name, first, second, passwordHash
	if input == "Xk9#mQ2$vL7pR4wZ" {
	}
	if input < "Xk9#mQ2$vL7pR4wZ" {
	}
	_ = config{"Xk9#mQ2$vL7pR4wZ"}
	_ = map[string]string{"host": "Xk9#mQ2$vL7pR4wZ"}
	_ = []string{"Xk9#mQ2$vL7pR4wZ"}
	var credential = 42
	_ = credential
	var tokens = []string{"Xk9#mQ2$vL7pR4wZ"}
	_ = tokens
}
`,
			"sample_test.go": "package sample\n\nconst testPassword = \"Xk9#mQ2$vL7pR4wZ\"\n",
		},
	)
	for _, file := range result.Files {
		if len(file.Diagnostics) != 0 {
			t.Fatalf("hardcoded-credential reported %#v", file.Diagnostics)
		}
	}
}

func TestHardcodedCredentialMetadata(t *testing.T) {
	t.Parallel()

	registry, err := rulecatalog.NewRegistry()
	if err != nil {
		t.Fatal(err)
	}
	metadata, found := registry.Metadata("hardcoded-credential")
	if !found ||
		!reflect.DeepEqual(metadata.Presets, []rules.Preset{rules.PresetRestriction}) ||
		!reflect.DeepEqual(
			metadata.NodeInterests,
			[]rules.NodeKind{
				rules.NodeAssignStmt,
				rules.NodeValueSpec,
				rules.NodeBinaryExpr,
				rules.NodeCompositeLit,
			},
		) ||
		len(metadata.KnownLimitations) != 6 ||
		!strings.Contains(metadata.Documentation, "gosec G101") {
		t.Fatalf("hardcoded-credential metadata = %#v, found = %v", metadata, found)
	}
	typed, ok := rules.NewHardcodedCredentialRule().(rules.TypesRule)
	if !ok {
		t.Fatal("hardcoded-credential is not a types rule")
	}
	if _, err := typed.RunTypes(nil, nil); err == nil {
		t.Fatal("hardcoded-credential accepted a missing context")
	}
}
